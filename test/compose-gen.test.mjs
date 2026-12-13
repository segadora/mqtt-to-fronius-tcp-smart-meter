import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "../public/vendor/js-yaml.mjs";
import { slugify, buildMeterService, buildCompose, allocateFresh } from "../public/js/compose-gen.js";

// Mirror of the owner's real production file (see the plan's spec).
const SETTINGS = {
  image: "ghcr.io/segadora/mqtt-to-fronius-tcp-smart-meter:latest",
  baseTopic: "zigbee2mqtt",
  broker: "tcp://192.168.1.10:1883",
  usernamePrefix: "mqttuser",
  passwordPrefix: "mqttuser",
  frequency: 50,
  parentIface: "eth0",
  subnet: "192.168.50.0/28",
  gateway: "192.168.50.1",
};

const ENV_KEYS = [
  "MQTT_BROKER", "MQTT_CLIENT_ID", "MQTT_USERNAME", "MQTT_PASSWORD",
  "SERVER_HOST", "SERVER_PORT", "METER_NAME", "METER_UNIT_ID",
  "METER_PHASE_MODE", "METER_FREQUENCY",
  "VOLTAGE_L1_TOPIC", "VOLTAGE_L1_JSON_KEY",
  "CURRENT_L1_TOPIC", "CURRENT_L1_JSON_KEY",
  "POWER_L1_TOPIC", "POWER_L1_JSON_KEY",
  "ENERGY_IMPORT_TOPIC", "ENERGY_IMPORT_JSON_KEY", "ENERGY_IMPORT_MULTIPLIER",
];

test("buildMeterService emits the real file's env schema in order", () => {
  const { environment: env, networks } = buildMeterService(
    { friendly_name: "network_power_plug" },
    {
      unitId: 3, ipAddress: "192.168.50.9", clientId: "sunspec-mqtt-bridge",
      username: "mqttuser1", password: "mqttuser1",
      baseTopic: "zigbee2mqtt", broker: "tcp://192.168.1.10:1883",
      serverHost: "0.0.0.0", frequency: 50,
    },
  );
  assert.deepEqual(Object.keys(env), ENV_KEYS);
  assert.equal(env.MQTT_BROKER, "tcp://192.168.1.10:1883");
  assert.equal(env.MQTT_CLIENT_ID, "sunspec-mqtt-bridge");
  assert.equal(env.MQTT_USERNAME, "mqttuser1");
  assert.equal(env.MQTT_PASSWORD, "mqttuser1");
  assert.equal(env.SERVER_HOST, "0.0.0.0");
  assert.equal(env.SERVER_PORT, "502");
  assert.equal(env.METER_NAME, "network_power_plug");
  assert.equal(env.METER_UNIT_ID, "3");
  assert.equal(env.METER_PHASE_MODE, "single_phase");
  assert.equal(env.METER_FREQUENCY, "50");
  assert.equal(env.VOLTAGE_L1_TOPIC, "zigbee2mqtt/network_power_plug");
  assert.equal(env.VOLTAGE_L1_JSON_KEY, "voltage");
  assert.equal(env.CURRENT_L1_JSON_KEY, "current");
  assert.equal(env.POWER_L1_JSON_KEY, "power");
  assert.equal(env.ENERGY_IMPORT_JSON_KEY, "energy");
  assert.equal(env.ENERGY_IMPORT_MULTIPLIER, "1000");
  assert.deepEqual(networks, { lan: { ipv4_address: "192.168.50.9" } });
});

test("buildMeterService omits unset username/password keys", () => {
  const { environment: env } = buildMeterService(
    { friendly_name: "p" },
    { unitId: 1, ipAddress: "192.168.50.9", clientId: "c", username: "", password: "",
      baseTopic: "zigbee2mqtt", broker: "tcp://b:1883", serverHost: "0.0.0.0", frequency: 50 },
  );
  assert.ok(!("MQTT_USERNAME" in env));
  assert.ok(!("MQTT_PASSWORD" in env));
});

test("buildCompose: meterN services, no anchors, no container_name, per-meter creds", () => {
  const out = buildCompose({
    plugs: allocateFresh(
      [{ friendly_name: "network_power_plug" }, { friendly_name: "kitchen_fridge_power_plug" }],
      { unitIdStart: 3, ipStart: "192.168.50.9" },
    ),
    settings: SETTINGS,
  });
  const doc = load(out);
  assert.ok(doc.services.meter1);
  assert.ok(doc.services.meter2);
  assert.ok(!doc.services["network-power-plug"], "services are named meterN, not slugs");
  assert.equal(doc["x-meter"], undefined, "no anchors in the real style");
  assert.equal(doc["x-mqtt"], undefined);
  assert.equal(doc.services.meter1.container_name, undefined, "no container_name key");
  assert.equal(doc.services.meter1.image, SETTINGS.image);
  assert.equal(doc.services.meter1.restart, "unless-stopped");

  const env1 = doc.services.meter1.environment;
  assert.equal(env1.MQTT_CLIENT_ID, "sunspec-mqtt-bridge", "first client id unnumbered");
  assert.equal(env1.MQTT_USERNAME, "mqttuser1");
  assert.equal(env1.MQTT_PASSWORD, "mqttuser1");
  assert.equal(env1.METER_UNIT_ID, "3");

  const env2 = doc.services.meter2.environment;
  assert.equal(env2.MQTT_CLIENT_ID, "sunspec-mqtt-bridge2", "later client ids numbered");
  assert.equal(env2.MQTT_USERNAME, "mqttuser2");
  assert.equal(env2.MQTT_PASSWORD, "mqttuser2");
  assert.equal(env2.METER_UNIT_ID, "4");

  assert.equal(doc.services.meter1.networks.lan.ipv4_address, "192.168.50.9");
  assert.equal(doc.services.meter2.networks.lan.ipv4_address, "192.168.50.10");
  assert.equal(doc.networks.lan.driver, "macvlan");
  assert.equal(doc.networks.lan.driver_opts.parent, "eth0");
  assert.equal(doc.networks.lan.ipam.config[0].subnet, "192.168.50.0/28");
  assert.equal(doc.networks.lan.ipam.config[0].gateway, "192.168.50.1");
});

test("buildCompose: empty prefixes omit both credential keys", () => {
  const out = buildCompose({
    plugs: allocateFresh([{ friendly_name: "p" }], { unitIdStart: 1, ipStart: "192.168.50.9" }),
    settings: { ...SETTINGS, usernamePrefix: "", passwordPrefix: "" },
  });
  const env = load(out).services.meter1.environment;
  assert.ok(!("MQTT_USERNAME" in env));
  assert.ok(!("MQTT_PASSWORD" in env));
});

test("buildCompose: frequency 60 and spaced friendly_name pass through", () => {
  const out = buildCompose({
    plugs: allocateFresh([{ friendly_name: "Living Room Plug" }], { unitIdStart: 1, ipStart: "192.168.50.9" }),
    settings: { ...SETTINGS, frequency: 60 },
  });
  const env = load(out).services.meter1.environment;
  assert.equal(env.METER_FREQUENCY, "60");
  assert.equal(env.METER_NAME, "Living Room Plug");
  assert.equal(env.POWER_L1_TOPIC, "zigbee2mqtt/Living Room Plug");
});

test("allocateFresh unchanged: first plug gets start values exactly", () => {
  const plugs = allocateFresh(
    [{ friendly_name: "a" }, { friendly_name: "b" }],
    { unitIdStart: 3, ipStart: "192.168.50.9" },
  );
  assert.deepEqual(
    plugs.map((p) => [p.unitId, p.ipAddress]),
    [[3, "192.168.50.9"], [4, "192.168.50.10"]],
  );
});

test("slugify still exported and slug-shaped", () => {
  assert.equal(slugify("network power_plug!"), "network-power-plug-");
});
