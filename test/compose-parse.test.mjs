import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "../public/vendor/js-yaml.mjs";
import { parseExistingCompose, extractUsed, extractNetwork, mergePlugs, detectNumbered } from "../public/js/compose-parse.js";

// The repo's docker-compose.example.yml, verbatim - the shape users
// most likely paste. Two meters, per-meter users, real style.
const EXAMPLE_FIXTURE = `networks:
  lan:
    driver: macvlan
    driver_opts:
      parent: eth0         # matches your host's real interface (from \`ip a\`)
    ipam:
      config:
        - subnet: 192.168.15.0/24
          gateway: 192.168.15.1

services:
  meter1:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://192.168.1.10:1883"
      MQTT_CLIENT_ID: "sunspec-mqtt-bridge"
      MQTT_USERNAME: "mqttuser1"
      MQTT_PASSWORD: "mqttuser1"
      SERVER_HOST: "0.0.0.0"
      SERVER_PORT: "502"
      METER_NAME: "Network Plug"
      METER_UNIT_ID: "3"
      METER_PHASE_MODE: "single_phase"
      METER_FREQUENCY: "50"
      VOLTAGE_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      VOLTAGE_L1_JSON_KEY: "voltage"
      CURRENT_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      CURRENT_L1_JSON_KEY: "current"
      POWER_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      POWER_L1_JSON_KEY: "power"
      ENERGY_IMPORT_TOPIC: "zigbee2mqtt/network_power_plug"
      ENERGY_IMPORT_JSON_KEY: "energy"
      ENERGY_IMPORT_MULTIPLIER: "1000"
    networks:
      lan:
        ipv4_address: 192.168.15.201
  meter2:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://192.168.1.10:1883"
      MQTT_CLIENT_ID: "sunspec-mqtt-bridge2"
      MQTT_USERNAME: "mqttuser2"
      MQTT_PASSWORD: "mqttuser2"
      SERVER_HOST: "0.0.0.0"
      SERVER_PORT: "502"
      METER_NAME: "Whole Home"
      METER_UNIT_ID: "4"
      METER_PHASE_MODE: "three_phase"
      METER_FREQUENCY: "50"
      VOLTAGE_L1_TOPIC: "homeassistant/sensor/grid_voltage_l1/state"
      VOLTAGE_L2_TOPIC: "homeassistant/sensor/grid_voltage_l2/state"
      VOLTAGE_L3_TOPIC: "homeassistant/sensor/grid_voltage_l3/state"
      CURRENT_L1_TOPIC: "homeassistant/sensor/grid_current_l1/state"
      CURRENT_L2_TOPIC: "homeassistant/sensor/grid_current_l2/state"
      CURRENT_L3_TOPIC: "homeassistant/sensor/grid_current_l3/state"
      POWER_L1_TOPIC: "homeassistant/sensor/grid_power_l1/state"
      POWER_L2_TOPIC: "homeassistant/sensor/grid_power_l2/state"
      POWER_L3_TOPIC: "homeassistant/sensor/grid_power_l3/state"
      ENERGY_IMPORT_TOPIC: "homeassistant/sensor/grid_energy_import/state"
      ENERGY_EXPORT_TOPIC: "homeassistant/sensor/grid_energy_export/state"
    networks:
      lan:
        ipv4_address: 192.168.15.202
`;

// The owner's real production file (meter1..meter4, per-meter users
// mqttuser1..4, client ids sunspec-mqtt-bridge / bridge2..4, unit ids
// 3..6, IPs 192.168.50.9..12). The primary shape the merger must extend.
const OWNER_FIXTURE = `networks:
  lan:
    driver: macvlan
    driver_opts:
      parent: eth0         # matches your host's real interface (from \`ip a\`)
    ipam:
      config:
        - subnet: 192.168.50.0/28
          gateway: 192.168.50.1
          ip_range: 192.168.50.0/28   # reserve a small block for Docker

services:
  meter1:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://192.168.1.10:1883"
      MQTT_CLIENT_ID: "sunspec-mqtt-bridge"
      MQTT_USERNAME: "mqttuser1"
      MQTT_PASSWORD: "mqttuser1"
      SERVER_HOST: "0.0.0.0"
      SERVER_PORT: "502"
      METER_NAME: "Network Plug"
      METER_UNIT_ID: "3"
      METER_PHASE_MODE: "single_phase"
      METER_FREQUENCY: "50"
      VOLTAGE_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      VOLTAGE_L1_JSON_KEY: "voltage"
      CURRENT_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      CURRENT_L1_JSON_KEY: "current"
      POWER_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      POWER_L1_JSON_KEY: "power"
      ENERGY_IMPORT_TOPIC: "zigbee2mqtt/network_power_plug"
      ENERGY_IMPORT_JSON_KEY: "energy"
      ENERGY_IMPORT_MULTIPLIER: "1000"
    networks:
      lan:
        ipv4_address: 192.168.50.9

  meter2:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://192.168.1.10:1883"
      MQTT_CLIENT_ID: "sunspec-mqtt-bridge2"
      MQTT_USERNAME: "mqttuser2"
      MQTT_PASSWORD: "mqttuser2"
      SERVER_HOST: "0.0.0.0"
      SERVER_PORT: "502"
      METER_NAME: "Affugter"
      METER_UNIT_ID: "4"
      METER_PHASE_MODE: "single_phase"
      METER_FREQUENCY: "50"
      VOLTAGE_L1_TOPIC: "zigbee2mqtt/dehumidifier_power_plug"
      VOLTAGE_L1_JSON_KEY: "voltage"
      CURRENT_L1_TOPIC: "zigbee2mqtt/dehumidifier_power_plug"
      CURRENT_L1_JSON_KEY: "current"
      POWER_L1_TOPIC: "zigbee2mqtt/dehumidifier_power_plug"
      POWER_L1_JSON_KEY: "power"
      ENERGY_IMPORT_TOPIC: "zigbee2mqtt/dehumidifier_power_plug"
      ENERGY_IMPORT_JSON_KEY: "energy"
      ENERGY_IMPORT_MULTIPLIER: "1000"
    networks:
      lan:
        ipv4_address: 192.168.50.10

  meter3:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://192.168.1.10:1883"
      MQTT_CLIENT_ID: "sunspec-mqtt-bridge3"
      MQTT_USERNAME: "mqttuser3"
      MQTT_PASSWORD: "mqttuser3"
      SERVER_HOST: "0.0.0.0"
      SERVER_PORT: "502"
      METER_NAME: "Drikkevare køleskab og fryser"
      METER_UNIT_ID: "5"
      METER_PHASE_MODE: "single_phase"
      METER_FREQUENCY: "50"
      VOLTAGE_L1_TOPIC: "zigbee2mqtt/carport_cooled_supplies_plug"
      VOLTAGE_L1_JSON_KEY: "voltage"
      CURRENT_L1_TOPIC: "zigbee2mqtt/carport_cooled_supplies_plug"
      CURRENT_L1_JSON_KEY: "current"
      POWER_L1_TOPIC: "zigbee2mqtt/carport_cooled_supplies_plug"
      POWER_L1_JSON_KEY: "power"
      ENERGY_IMPORT_TOPIC: "zigbee2mqtt/carport_cooled_supplies_plug"
      ENERGY_IMPORT_JSON_KEY: "energy"
      ENERGY_IMPORT_MULTIPLIER: "1000"
    networks:
      lan:
        ipv4_address: 192.168.50.11

  meter4:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://192.168.1.10:1883"
      MQTT_CLIENT_ID: "sunspec-mqtt-bridge4"
      MQTT_USERNAME: "mqttuser4"
      MQTT_PASSWORD: "mqttuser4"
      SERVER_HOST: "0.0.0.0"
      SERVER_PORT: "502"
      METER_NAME: "Køleskab"
      METER_UNIT_ID: "6"
      METER_PHASE_MODE: "single_phase"
      METER_FREQUENCY: "50"
      VOLTAGE_L1_TOPIC: "zigbee2mqtt/kitchen_fridge_power_plug"
      VOLTAGE_L1_JSON_KEY: "voltage"
      CURRENT_L1_TOPIC: "zigbee2mqtt/kitchen_fridge_power_plug"
      CURRENT_L1_JSON_KEY: "current"
      POWER_L1_TOPIC: "zigbee2mqtt/kitchen_fridge_power_plug"
      POWER_L1_JSON_KEY: "power"
      ENERGY_IMPORT_TOPIC: "zigbee2mqtt/kitchen_fridge_power_plug"
      ENERGY_IMPORT_JSON_KEY: "energy"
      ENERGY_IMPORT_MULTIPLIER: "1000"
    networks:
      lan:
        ipv4_address: 192.168.50.12
`;

// The old anchor-style example (single meter, "unit-3" service name)
// kept for the fallback paths the owner's file doesn't exercise.
const LEGACY_FIXTURE = `networks:
  lan:
    driver: macvlan
    driver_opts:
      parent: eth0
    ipam:
      config:
        - subnet: 192.168.15.0/24
          gateway: 192.168.15.1

x-meter: &meter
  image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
  restart: unless-stopped

x-mqtt: &mqtt
  MQTT_BROKER: "tcp://192.168.1.10:1883"
  MQTT_USERNAME: "mqttuser1"
  MQTT_PASSWORD: "mqttuser1"
  SERVER_PORT: "502"

services:
  unit-3:
    <<: *meter
    environment:
      <<: *mqtt
      MQTT_CLIENT_ID: "sunspec-mqtt-bridge"
      METER_NAME: "Network Plug"
      METER_UNIT_ID: "3"
      METER_PHASE_MODE: "single_phase"
      METER_FREQUENCY: "50"
      VOLTAGE_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      VOLTAGE_L1_JSON_KEY: "voltage"
      CURRENT_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      CURRENT_L1_JSON_KEY: "current"
      POWER_L1_TOPIC: "zigbee2mqtt/network_power_plug"
      POWER_L1_JSON_KEY: "power"
      ENERGY_IMPORT_TOPIC: "zigbee2mqtt/network_power_plug"
      ENERGY_IMPORT_JSON_KEY: "energy"
      ENERGY_IMPORT_MULTIPLIER: "1000"
    networks:
      lan:
        ipv4_address: 192.168.15.201
`;

const OWNER_SETTINGS = {
  image: "ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest",
  baseTopic: "zigbee2mqtt",
  broker: "tcp://192.168.1.10:1883",
  usernamePrefix: "mqttuser",
  passwordPrefix: "mqttuser",
  frequency: 50,
  parentIface: "eth0",
  subnet: "192.168.50.0/28",
  gateway: "192.168.50.1",
  unitIdStart: 7, // what the UI auto-suggests after parsing: max(3..6)+1
  ipStart: "192.168.50.13", // ditto: next free after .9..12
};

// --- detectNumbered ---------------------------------------------------

test("detectNumbered continues a plain series", () => {
  assert.deepEqual(detectNumbered(["meter1", "meter2", "meter3", "meter4"]), {
    prefix: "meter",
    next: "meter5",
    unnumberedOnly: false,
  });
});

test("detectNumbered gaps: next is max+1, never count+1", () => {
  assert.deepEqual(detectNumbered(["meter3", "meter9"]), { prefix: "meter", next: "meter10", unnumberedOnly: false });
});

test("detectNumbered unnumbered first value counts as 1", () => {
  assert.deepEqual(detectNumbered(["sunspec-mqtt-bridge", "sunspec-mqtt-bridge2"]), {
    prefix: "sunspec-mqtt-bridge",
    next: "sunspec-mqtt-bridge3",
    unnumberedOnly: false,
  });
  assert.deepEqual(detectNumbered(["sunspec-mqtt-bridge"]), {
    prefix: "sunspec-mqtt-bridge",
    next: "sunspec-mqtt-bridge2",
    unnumberedOnly: true,
  });
});

test("detectNumbered returns null on mixed prefixes and non-numeric variance", () => {
  assert.equal(detectNumbered(["a1", "b2"]), null);
  assert.equal(detectNumbered(["bridge-a", "bridge-b"]), null);
});

test("detectNumbered: a single unnumbered value is flagged, not rejected", () => {
  // "meter_user" could be a shared identity or the first of a series;
  // detectNumbered reports the shape, the caller decides.
  assert.deepEqual(detectNumbered(["meter_user"]), {
    prefix: "meter_user",
    next: "meter_user2",
    unnumberedOnly: true,
  });
  assert.deepEqual(detectNumbered(["mqttuser1"]), {
    prefix: "mqttuser",
    next: "mqttuser2",
    unnumberedOnly: false,
  });
});

test("detectNumbered honours the minimum-count floor", () => {
  assert.equal(detectNumbered(["meter1"], 2), null, "a single name is not enough to call it a series");
  assert.deepEqual(detectNumbered(["meter1", "meter2"], 2), {
    prefix: "meter",
    next: "meter3",
    unnumberedOnly: false,
  });
});

// --- parseExistingCompose / extractUsed -------------------------------

test("parseExistingCompose finds all four real meters", () => {
  const { doc, meters, errors } = parseExistingCompose(OWNER_FIXTURE);
  assert.deepEqual(errors, []);
  assert.equal(meters.length, 4);
  assert.equal(meters[0].serviceName, "meter1");
  assert.equal(meters[0].name, "Network Plug");
  assert.equal(meters[0].unitId, 3);
  assert.equal(meters[0].ip, "192.168.50.9");
  assert.equal(meters[0].friendlyNameTopic, "network_power_plug");
  assert.equal(meters[2].name, "Drikkevare køleskab og fryser", "Danish name passes through");
  assert.equal(meters[3].ip, "192.168.50.12");
  assert.ok(doc);
});

test("parseExistingCompose exposes what the settings form needs", () => {
  const { doc, meters, errors } = parseExistingCompose(OWNER_FIXTURE);
  assert.deepEqual(errors, []);
  const m1 = meters[0];
  assert.equal(m1.broker, "tcp://192.168.1.10:1883");
  assert.equal(m1.username, "mqttuser1");
  assert.equal(m1.password, "mqttuser1");
  assert.equal(m1.image, "ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest");
  assert.equal(m1.baseTopic, "zigbee2mqtt");
  // multi-segment base topic derives correctly too
  const haFixture = `services:
  wholehome:
    image: x
    environment:
      MQTT_BROKER: "tcp://b:1883"
      METER_NAME: "Whole Home"
      METER_UNIT_ID: "4"
      VOLTAGE_L1_TOPIC: "homeassistant/sensor/grid_voltage_l1/state"
      POWER_L1_TOPIC: "homeassistant/sensor/grid_power_l1/state"
`;
  const { meters: haMeters } = parseExistingCompose(haFixture);
  assert.equal(haMeters[0].baseTopic, "homeassistant");
  assert.equal(haMeters[0].friendlyNameTopic, "sensor/grid_power_l1/state");
});

test("extractNetwork reads the macvlan block", () => {
  const { doc, meters } = parseExistingCompose(OWNER_FIXTURE);
  assert.deepEqual(extractNetwork(doc, meters), {
    network: "lan",
    parentIface: "eth0",
    subnet: "192.168.50.0/28",
    gateway: "192.168.50.1",
  });
  // compose without a network block -> empty fields, not a throw
  const plain = parseExistingCompose("services:\n  nginx:\n    image: nginx\n");
  assert.deepEqual(extractNetwork(plain.doc, plain.meters), {
    network: "lan",
    parentIface: "",
    subnet: "",
    gateway: "",
  });
});

test("extractUsed on the real file", () => {
  const { doc, meters } = parseExistingCompose(OWNER_FIXTURE);
  const used = extractUsed(doc, meters);
  assert.deepEqual([...used.unitIds].sort(), [3, 4, 5, 6]);
  assert.ok(used.ips.has("192.168.50.9") && used.ips.has("192.168.50.12"));
  assert.ok(used.serviceNames.has("meter3"));
  assert.ok(used.clientIds.has("sunspec-mqtt-bridge"));
  assert.ok(used.topics.has("zigbee2mqtt/dehumidifier_power_plug"));
});

test("invalid YAML yields one error and a null doc", () => {
  const { doc, meters, errors } = parseExistingCompose("networks: [oops");
  assert.equal(doc, null);
  assert.deepEqual(meters, []);
  assert.equal(errors.length, 1);
});

test("valid YAML without meter services parses clean", () => {
  const { doc, meters, errors } = parseExistingCompose("services:\n  nginx:\n    image: nginx\n");
  assert.ok(doc);
  assert.deepEqual(meters, []);
  assert.deepEqual(errors, []);
});

// --- mergePlugs ---------------------------------------------------------

test("mergePlugs continues the shipped example's numbering", () => {
  const { doc, meters, errors } = parseExistingCompose(EXAMPLE_FIXTURE);
  assert.deepEqual(errors, []);
  assert.deepEqual(meters.map((m) => m.serviceName), ["meter1", "meter2"]);
  assert.deepEqual(meters.map((m) => m.unitId), [3, 4]);
  const { yaml, added, errors: mergeErrors } = mergePlugs({
    text: EXAMPLE_FIXTURE,
    plugs: [{ friendly_name: "kitchen_plug" }],
    settings: {
      ...OWNER_SETTINGS,
      subnet: "192.168.15.0/24",
      gateway: "192.168.15.1",
      unitIdStart: 5,
      ipStart: "192.168.15.203",
    },
  });
  assert.deepEqual(mergeErrors, []);
  assert.equal(added.length, 1);
  const docMerged = load(yaml);
  const added3 = docMerged.services.meter3;
  assert.ok(added3);
  assert.equal(added3.environment.MQTT_CLIENT_ID, "sunspec-mqtt-bridge3");
  assert.equal(added3.environment.MQTT_USERNAME, "mqttuser3");
  assert.equal(added3.environment.MQTT_PASSWORD, "mqttuser3");
  assert.equal(added3.environment.METER_UNIT_ID, "5");
  assert.equal(added3.networks.lan.ipv4_address, "192.168.15.203");
  assert.equal(added3.image, OWNER_SETTINGS.image);
});

test("mergePlugs continues the real file's numbering", () => {
  const { yaml, added, skipped, errors } = mergePlugs({
    text: OWNER_FIXTURE,
    plugs: [{ friendly_name: "kitchen_plug" }],
    settings: OWNER_SETTINGS,
  });
  assert.deepEqual(errors, []);
  assert.deepEqual(skipped, []);
  assert.equal(added.length, 1);
  const doc = load(yaml);
  const added5 = doc.services.meter5;
  assert.ok(added5);
  const env = added5.environment;
  assert.equal(env.MQTT_CLIENT_ID, "sunspec-mqtt-bridge5");
  assert.equal(env.MQTT_USERNAME, "mqttuser5");
  assert.equal(env.MQTT_PASSWORD, "mqttuser5");
  assert.equal(env.METER_UNIT_ID, "7");
  assert.equal(env.METER_NAME, "kitchen_plug");
  assert.equal(env.POWER_L1_TOPIC, "zigbee2mqtt/kitchen_plug");
  assert.equal(added5.networks.lan.ipv4_address, "192.168.50.13");
  // C2 regression guard: merged services must be valid compose alone
  assert.equal(added5.image, OWNER_SETTINGS.image);
  assert.equal(added5.restart, "unless-stopped");
  assert.equal(added5.container_name, undefined);
  // originals byte-for-value
  assert.equal(doc.services.meter1.environment.MQTT_USERNAME, "mqttuser1");
  assert.equal(doc.services.meter3.environment.METER_NAME, "Drikkevare køleskab og fryser");
  assert.equal(doc.networks.lan.driver_opts.parent, "eth0");
});

test("mergePlugs skips a plug the real file already meters", () => {
  const { added, skipped, errors } = mergePlugs({
    text: OWNER_FIXTURE,
    plugs: [{ friendly_name: "network_power_plug" }, { friendly_name: "kitchen_plug" }],
    settings: OWNER_SETTINGS,
  });
  assert.deepEqual(errors, []);
  assert.equal(added.length, 1);
  assert.deepEqual(skipped, [
    { friendly_name: "network_power_plug", reason: "already configured in the pasted compose" },
  ]);
});

test("mergePlugs refuses addresses past the subnet's broadcast", () => {
  const { yaml, added, errors } = mergePlugs({
    text: OWNER_FIXTURE,
    plugs: [{ friendly_name: "kitchen_plug" }],
    settings: { ...OWNER_SETTINGS, ipStart: "192.168.50.15" }, // broadcast of /28
  });
  assert.equal(yaml, null);
  assert.deepEqual(added, []);
  assert.equal(errors.length, 1);
  assert.match(errors[0], /IP|subnet|broadcast/i);
});

// The pasted file's network is the one the new services join, so its
// subnet bounds allocation even when the settings form says otherwise
// (a stale default 192.168.15.0/24 once let meter7 get the /28's
// broadcast .15 - docker: "Address already in use").
test("mergePlugs bounds IPs by the pasted network's subnet, not the settings'", () => {
  const { yaml, errors } = mergePlugs({
    text: OWNER_FIXTURE,
    plugs: [{ friendly_name: "a_plug" }, { friendly_name: "b_plug" }, { friendly_name: "c_plug" }],
    settings: { ...OWNER_SETTINGS, subnet: "192.168.15.0/24", gateway: "192.168.15.1" },
  });
  assert.equal(yaml, null);
  assert.equal(errors.length, 1);
  assert.match(errors[0], /192\.168\.50\.0\/28/);
});

test("mergePlugs on the legacy anchor file falls back where the shape ends", () => {
  const { yaml, added, errors } = mergePlugs({
    text: LEGACY_FIXTURE,
    plugs: [{ friendly_name: "kitchen_plug" }],
    settings: {
      ...OWNER_SETTINGS,
      subnet: "192.168.15.0/24",
      gateway: "192.168.15.1",
      unitIdStart: 5,
      ipStart: "192.168.15.201",
    },
  });
  assert.deepEqual(errors, []);
  assert.equal(added.length, 1);
  const doc = load(yaml);
  const added2 = doc.services.meter2; // single "unit-3" is not a series -> meter2
  assert.ok(added2);
  const env = added2.environment;
  // "mqttuser1" and "sunspec-mqtt-bridge" are numbered series -> continue
  assert.equal(env.MQTT_USERNAME, "mqttuser2");
  assert.equal(env.MQTT_PASSWORD, "mqttuser2");
  assert.equal(env.MQTT_CLIENT_ID, "sunspec-mqtt-bridge2");
  assert.equal(env.METER_UNIT_ID, "5");
  assert.equal(added2.networks.lan.ipv4_address, "192.168.15.202");
  assert.equal(added2.image, OWNER_SETTINGS.image);
});

test("mergePlugs reuses credentials when no numbered pattern exists", () => {
  const shared = `services:
  fridge:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://b:1883"
      MQTT_CLIENT_ID: "bridge-alpha"
      MQTT_USERNAME: "meter_user"
      MQTT_PASSWORD: "pw"
      SERVER_HOST: "0.0.0.0"
      SERVER_PORT: "502"
      METER_NAME: "Fridge"
      METER_UNIT_ID: "1"
      METER_PHASE_MODE: "single_phase"
      METER_FREQUENCY: "50"
      POWER_L1_TOPIC: "zigbee2mqtt/fridge"
      POWER_L1_JSON_KEY: "power"
    networks:
      lan:
        ipv4_address: 192.168.50.2
`;
  const { yaml, errors } = mergePlugs({
    text: shared,
    plugs: [{ friendly_name: "kitchen_plug" }],
    settings: { ...OWNER_SETTINGS, unitIdStart: 2, ipStart: "192.168.50.3" },
  });
  assert.deepEqual(errors, []);
  const doc = load(yaml);
  const added = doc.services.meter2; // "fridge" is not a series -> fallback name
  const env = added.environment;
  assert.equal(env.MQTT_USERNAME, "meter_user", "no series -> reuse first meter's user");
  assert.equal(env.MQTT_PASSWORD, "pw");
  // "bridge-alpha" has a non-numeric suffix -> not a series -> slug fallback
  assert.equal(env.MQTT_CLIENT_ID, "sunspec-mqtt-bridge-kitchen-plug");
});

test("mergePlugs client-id fallback suffixes on collision", () => {
  const shared = `services:
  fridge:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://b:1883"
      MQTT_CLIENT_ID: "bridge-alpha"
      MQTT_USERNAME: "meter_user"
      MQTT_PASSWORD: "pw"
      SERVER_HOST: "0.0.0.0"
      SERVER_PORT: "502"
      METER_NAME: "Fridge"
      METER_UNIT_ID: "1"
      METER_PHASE_MODE: "single_phase"
      METER_FREQUENCY: "50"
      POWER_L1_TOPIC: "zigbee2mqtt/fridge"
      POWER_L1_JSON_KEY: "power"
    networks:
      lan:
        ipv4_address: 192.168.50.2
  sunspec-mqtt-bridge-kitchen-plug:
    image: ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest
    restart: unless-stopped
    environment:
      MQTT_BROKER: "tcp://b:1883"
      MQTT_CLIENT_ID: "sunspec-mqtt-bridge-kitchen-plug"
      MQTT_USERNAME: "meter_user"
      MQTT_PASSWORD: "pw"
      SERVER_HOST: "0.0.0.0"
      SERVER_PORT: "502"
      METER_NAME: "Kitchen"
      METER_UNIT_ID: "2"
      METER_PHASE_MODE: "single_phase"
      METER_FREQUENCY: "50"
      POWER_L1_TOPIC: "zigbee2mqtt/other_plug"
      POWER_L1_JSON_KEY: "power"
    networks:
      lan:
        ipv4_address: 192.168.50.3
`;
  const { yaml, errors } = mergePlugs({
    text: shared,
    plugs: [{ friendly_name: "kitchen_plug" }],
    settings: { ...OWNER_SETTINGS, unitIdStart: 3, ipStart: "192.168.50.4" },
  });
  assert.deepEqual(errors, []);
  const doc = load(yaml);
  const added = doc.services.meter3;
  assert.equal(added.environment.MQTT_CLIENT_ID, "sunspec-mqtt-bridge-kitchen-plug-2");
});

test("mergePlugs without existing meters uses the settings prefixes from 1", () => {
  const { yaml, errors } = mergePlugs({
    text: "services:\n  nginx:\n    image: nginx\n",
    plugs: [{ friendly_name: "kitchen_plug" }],
    settings: { ...OWNER_SETTINGS, ipStart: "192.168.50.9" },
  });
  assert.deepEqual(errors, []);
  const doc = load(yaml);
  const env = doc.services.meter1.environment;
  assert.equal(env.MQTT_USERNAME, "mqttuser1");
  assert.equal(env.MQTT_PASSWORD, "mqttuser1");
  assert.equal(env.MQTT_CLIENT_ID, "sunspec-mqtt-bridge");
  assert.equal(env.METER_UNIT_ID, "7");
  assert.equal(doc.networks.lan.driver, "macvlan"); // created from settings
  assert.ok(doc.services.nginx);
});

test("mergePlugs with empty prefixes emits no credential keys", () => {
  const { yaml } = mergePlugs({
    text: "services:\n  nginx:\n    image: nginx\n",
    plugs: [{ friendly_name: "kitchen_plug" }],
    settings: { ...OWNER_SETTINGS, usernamePrefix: "", passwordPrefix: "", ipStart: "192.168.50.9" },
  });
  const env = load(yaml).services.meter1.environment;
  assert.ok(!("MQTT_USERNAME" in env));
  assert.ok(!("MQTT_PASSWORD" in env));
});
