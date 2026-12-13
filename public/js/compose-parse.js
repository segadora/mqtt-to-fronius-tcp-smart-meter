// Paste-and-extend: parse a user's current docker-compose.yml,
// recognize this project's meter services by their env schema, and
// merge newly selected plugs into the document without touching
// anything else.
//
// The merger continues the pasted file's own numbering: a file whose
// meters are named meter1..meter4 with per-meter users mqttuser1..4
// gets meter5 / mqttuser5 / sunspec-mqtt-bridge5. Numbering is
// detected per value series (`detectNumbered`); when a series can't
// be detected the merger falls back (generic meterN name, the first
// meter's credentials, slug-based client id with -2 suffixing).
//
// Round-trip note: parsing + dumping YAML through js-yaml expands
// anchors/aliases into plain keys, so a merged file no longer uses
// `<<: *meter` aliases. The output stays valid Compose; the existing
// services keep every value their anchors supplied, and the
// x-meter/x-mqtt keys survive as plain (now unused) top-level keys.

import { load, dump } from "../vendor/js-yaml.mjs";
import { buildMeterService, slugify } from "./compose-gen.js";

const METER_ENV_KEYS = ["VOLTAGE_L1_TOPIC", "POWER_L1_TOPIC", "ENERGY_IMPORT_TOPIC"];

// isMeterService reports whether a service object is one of this
// program's meter containers (its known env schema).
function isMeterService(service) {
  const env = service?.environment;
  if (!env || typeof env !== "object") return false;
  return Boolean(env.METER_NAME) && METER_ENV_KEYS.some((k) => env[k]);
}

// parseExistingCompose loads the YAML and collects the meter services.
// Invalid YAML comes back as {doc: null, meters: [], errors: [...]}.
export function parseExistingCompose(text) {
  let doc;
  try {
    doc = load(text);
  } catch (err) {
    return { doc: null, meters: [], errors: [String(err.message ?? err)] };
  }
  if (!doc || typeof doc !== "object") {
    return { doc: null, meters: [], errors: ["The pasted file is not a YAML mapping."] };
  }
  if (typeof doc.services !== "undefined" && doc.services === null) {
    return { doc: null, meters: [], errors: ["The pasted file has no services mapping."] };
  }

  const meters = [];
  for (const [serviceName, service] of Object.entries(doc.services ?? {})) {
    if (!isMeterService(service)) continue;
    const env = service.environment;
    const networkEntry = Object.entries(service.networks ?? {})[0];
    const powerTopic = env.POWER_L1_TOPIC ?? env.VOLTAGE_L1_TOPIC ?? env.ENERGY_IMPORT_TOPIC ?? "";
    // The z2m device name is the topic minus its base topic prefix
    // ("zigbee2mqtt/network_power_plug" -> "network_power_plug").
    const friendlyNameTopic = powerTopic.split("/").slice(1).join("/");
    meters.push({
      serviceName,
      name: env.METER_NAME,
      unitId: Number.parseInt(env.METER_UNIT_ID, 10) || null,
      ip: networkEntry?.[1]?.ipv4_address ?? null,
      network: networkEntry?.[0] ?? null,
      friendlyNameTopic,
      // everything the picker's settings form (step 2) can be
      // pre-filled from: broker, this meter's credentials, the image,
      // and the z2m base topic derived from the configured topic
      baseTopic: powerTopic.endsWith(`/${friendlyNameTopic}`)
        ? powerTopic.slice(0, powerTopic.length - friendlyNameTopic.length - 1)
        : "",
      broker: env.MQTT_BROKER ?? "",
      username: env.MQTT_USERNAME ?? "",
      password: env.MQTT_PASSWORD ?? "",
      image: service.image ?? "",
    });
  }
  return { doc, meters, errors: [] };
}

// extractNetwork reads the macvlan block the existing meters use, for
// pre-filling the settings form. Missing pieces come back as "".
export function extractNetwork(doc, meters) {
  const network = meters[0]?.network ?? "lan";
  const block = doc?.networks?.[network] ?? {};
  const ipam = block.ipam?.config?.[0] ?? {};
  return {
    network,
    parentIface: block.driver_opts?.parent ?? "",
    subnet: ipam.subnet ?? "",
    gateway: ipam.gateway ?? "",
  };
}

// extractUsed collects everything a new plug service must not collide
// with: unit ids, macvlan IPs, service names, MQTT topics, and
// existing MQTT client ids.
export function extractUsed(doc, meters) {
  const used = {
    unitIds: new Set(),
    ips: new Set(),
    serviceNames: new Set(),
    containerNames: new Set(),
    topics: new Set(),
    clientIds: new Set(),
    usernames: new Set(),
    passwords: new Set(),
  };
  for (const meter of meters) {
    if (meter.unitId != null) used.unitIds.add(meter.unitId);
    if (meter.ip) used.ips.add(meter.ip);
    used.serviceNames.add(meter.serviceName);
  }
  for (const [serviceName, service] of Object.entries(doc.services ?? {})) {
    used.serviceNames.add(serviceName);
    if (service?.container_name) used.containerNames.add(service.container_name);
    const env = service?.environment ?? {};
    if (env.MQTT_CLIENT_ID) used.clientIds.add(env.MQTT_CLIENT_ID);
    if (env.MQTT_USERNAME) used.usernames.add(env.MQTT_USERNAME);
    if (env.MQTT_PASSWORD) used.passwords.add(env.MQTT_PASSWORD);
    for (const key of Object.keys(env)) {
      if (key.endsWith("_TOPIC")) used.topics.add(env[key]);
    }
    for (const network of Object.values(service?.networks ?? {})) {
      if (network?.ipv4_address) used.ips.add(network.ipv4_address);
    }
  }
  return used;
}

// detectNumbered recognizes a "<prefix><number>" series: every value
// must share one prefix and end in optional digits (an unnumbered
// value counts as number 1 - the real files' first client id is
// "sunspec-mqtt-bridge", then bridge2, bridge3...). Returns
// {prefix, next, unnumberedOnly} where unnumberedOnly marks a single
// value with no digits - that shape can be a shared identity
// ("meter_user") as easily as the first of a series, so callers
// decide. Returns null when the values don't form a series at all
// (mixed prefixes, non-numeric suffixes like "bridge-a", or too few
// values for minCount).
export function detectNumbered(values, minCount = 1) {
  if (!Array.isArray(values) || values.length < minCount) return null;
  let prefix = null;
  let max = 0;
  for (const value of values) {
    const match = /^(.*?)(\d*)$/.exec(value ?? "");
    if (!match) return null;
    const [ , base, digits ] = match;
    if (prefix === null) prefix = base;
    else if (prefix !== base) return null;
    const number = digits === "" ? 1 : Number(digits);
    if (number > max) max = number;
  }
  const unnumberedOnly = values.length === 1 && values[0] !== undefined && !/\d$/.test(values[0]);
  return { prefix, next: `${prefix}${max + 1}`, unnumberedOnly };
}

// nextFree picks the first value from start (inclusive) that passes
// isFree, as a number.
function nextFree(start, isFree) {
  let candidate = Number(start);
  while (!isFree(candidate)) candidate += 1;
  return candidate;
}

// allocateName returns `name` or the first `name-2`, `name-3`, ... not
// in the used set.
function allocateName(name, usedSet) {
  if (!usedSet.has(name)) return name;
  for (let n = 2; ; n += 1) {
    const candidate = `${name}-${n}`;
    if (!usedSet.has(candidate)) return candidate;
  }
}

// ipToInt converts a dotted IPv4 address to its unsigned 32-bit
// integer form (>>> 0 - addresses >= 128.0.0.0 are negative in JS's
// signed bitwise world otherwise).
function ipToInt(ip) {
  return (ip.split(".").reduce((acc, octet) => (acc << 8) + Number(octet), 0)) >>> 0;
}

// incIp bumps the last octet of a dotted IPv4 address.
export function incIp(ip) {
  const parts = ip.split(".").map(Number);
  parts[3] += 1;
  return parts.join(".");
}

// isReservedIp reports whether an address is the subnet's network or
// broadcast address (last octet .0 / .255 for the /24s macvlan setups
// like this project's examples use). Docker would accept neither as a
// static container address, and an incremented next address past .255
// would silently leave the subnet entirely.
const isReservedIp = (ip) => {
  const last = Number(ip.split(".")[3]);
  return last === 0 || last === 255;
};

// mergePlugs parses the pasted compose, allocates non-colliding
// unit ids / names / ips / client ids / credentials for each new plug,
// and dumps the merged document. Plugs the pasted file already meters
// are skipped (reported in `skipped`) rather than added a second time.
export function mergePlugs({ text, plugs, settings }) {
  const { doc, meters, errors } = parseExistingCompose(text);
  if (!doc) return { yaml: null, added: [], skipped: [], errors };

  const used = extractUsed(doc, meters);

  // New services join the network the first existing meter uses; a
  // compose with no meters yet gets one created from the settings.
  const networkName = meters[0]?.network ?? "lan";
  if (!doc.networks) doc.networks = {};
  if (!doc.networks[networkName]) {
    doc.networks[networkName] = {
      driver: "macvlan",
      driver_opts: { parent: settings.parentIface },
      ipam: { config: [{ subnet: settings.subnet, gateway: settings.gateway }] },
    };
  }

  // Numbering continuation, per series:
  // - service names need >=2 values to count as a series (a lone
  //   "unit-3" or "meter1" can be a one-off name);
  // - credentials and client ids continue even from a single numbered
  //   value: reusing a numbered user for a different meter would
  //   recreate the shared-user setup the per-meter scheme exists to
  //   avoid.
  const nameSeries = detectNumbered(meters.map((m) => m.serviceName), 2);
  const userSeries = detectNumbered([...used.usernames]);
  const passSeries = detectNumbered([...used.passwords]);
  // Client ids only continue the project's own scheme
  // ("sunspec-mqtt-bridge", "sunspec-mqtt-bridge2", ...); arbitrary
  // names like "bridge-alpha" fall back to the slug-based id.
  const clientDetected = detectNumbered([...used.clientIds]);
  const clientSeries = clientDetected && clientDetected.prefix === "sunspec-mqtt-bridge" ? clientDetected : null;
  const firstCreds = meters.length ? meterEnv(meters[0], doc) : null;
  // A single unnumbered username/password ("meter_user") can be a
  // shared identity - reuse it rather than minting "meter_user2".
  const credSeries = (series) => (series && !series.unnumberedOnly ? series : null);

  // The subnet's last host address bounds IP allocation: a candidate
  // past it is the broadcast address or outside the subnet entirely.
  // The network the new services join is authoritative - when the
  // pasted file already defines it, its subnet and gateway win over
  // the settings form (which may still hold its defaults).
  const netIpam = doc.networks[networkName]?.ipam?.config?.[0] ?? {};
  const subnet = netIpam.subnet || settings.subnet;
  const gateway = netIpam.gateway || settings.gateway;
  const [subnetAddr, prefixStr] = String(subnet || "").split("/");
  const prefix = Number(prefixStr);
  const subnetSize = Number.isInteger(prefix) && prefix >= 0 && prefix <= 32 ? 2 ** (32 - prefix) : null;
  const subnetBase = subnetSize && subnetAddr ? (ipToInt(subnetAddr) & ~(subnetSize - 1)) >>> 0 : null;
  const lastHostInt = subnetBase !== null ? subnetBase + subnetSize - 2 : null;

  doc.services ??= {};
  const added = [];
  const skipped = [];
  let ip = settings.ipStart;
  let meterOrdinal = meters.length;

  for (const plug of plugs) {
    const topic = `${settings.baseTopic}/${plug.friendly_name}`;
    if (used.topics.has(topic)) {
      skipped.push({ friendly_name: plug.friendly_name, reason: "already configured in the pasted compose" });
      continue;
    }
    used.topics.add(topic);

    // Unit id: first free from unitIdStart (SunSpec range 1..247).
    const unitId = nextFree(settings.unitIdStart, (n) => !used.unitIds.has(n) && n <= 247);
    used.unitIds.add(unitId);

    // IP: sequential from ipStart, skipping used addresses, the
    // subnet's gateway and its network/broadcast addresses - and
    // refusing to walk past the subnet's last host.
    for (;;) {
      if (lastHostInt !== null && ipToInt(ip) > lastHostInt) {
        return {
          yaml: null,
          added: [],
          skipped: [],
          errors: [
            `No free container IP left in ${subnet} (next candidate ${ip} is the ` +
              `broadcast address or outside the subnet). Raise "First container IP" or widen the subnet.`,
          ],
        };
      }
      if (!used.ips.has(ip) && ip !== gateway && !isReservedIp(ip)) break;
      ip = incIp(ip);
    }
    const ipAddress = ip;
    used.ips.add(ipAddress);

    meterOrdinal += 1;

    // Service key: continue the series, else generic meterN.
    const serviceName = allocateName(
      nameSeries ? nameSeries.next : `meter${meterOrdinal}`,
      used.serviceNames,
    );
    used.serviceNames.add(serviceName);
    if (nameSeries) advance(nameSeries);

    // Credentials: continue the series (unless it's a single
    // unnumbered identity), else reuse the first meter's pair, else
    // the settings prefixes numbered per meter.
    const userS = credSeries(userSeries);
    const passS = credSeries(passSeries);
    const username = userS ? userS.next
      : firstCreds?.username
        ?? (settings.usernamePrefix ? `${settings.usernamePrefix}${meterOrdinal}` : "");
    const password = passS ? passS.next
      : firstCreds?.password
        ?? (settings.passwordPrefix ? `${settings.passwordPrefix}${meterOrdinal}` : "");
    if (username) used.usernames.add(username);
    if (password) used.passwords.add(password);
    if (userS) advance(userS);
    if (passS) advance(passS);

    // Client id: continue the series, else - with no existing meters -
    // the fresh numbering scheme, else slug-based fallback.
    const clientId = clientSeries
      ? allocateName(clientSeries.next, used.clientIds)
      : !meters.length
        ? (meterOrdinal === 1 ? "sunspec-mqtt-bridge" : `sunspec-mqtt-bridge${meterOrdinal}`)
        : allocateName(`sunspec-mqtt-bridge-${slugify(plug.friendly_name)}`, used.clientIds);
    used.clientIds.add(clientId);
    if (clientSeries) advance(clientSeries);

    const service = buildMeterService(
      { friendly_name: plug.friendly_name },
      {
        unitId,
        ipAddress,
        clientId,
        username,
        password,
        baseTopic: settings.baseTopic,
        broker: settings.broker,
        serverHost: "0.0.0.0",
        frequency: settings.frequency,
      },
    );
    // Round-tripping dropped the anchors, so the merged service must
    // carry image and restart itself - without them docker compose
    // rejects the whole project. Key order mirrors the real file.
    const mergedService = {
      image: settings.image,
      restart: "unless-stopped",
      environment: service.environment,
      networks: { [networkName]: { ipv4_address: ipAddress } },
    };

    doc.services[serviceName] = mergedService;
    added.push({
      friendlyName: plug.friendly_name,
      serviceName,
      unitId,
      ipAddress,
    });
  }

  if (ip.split(".")[3] > 255) {
    return {
      yaml: null,
      added: [],
      skipped: [],
      errors: [
        `Ran past the end of the subnet allocating container IPs (next candidate ${ip}). ` +
          `Lower "First container IP" or widen the subnet.`,
      ],
    };
  }

  return { yaml: dump(doc, { lineWidth: -1 }), added, skipped, errors: [] };
}

// advance mutates a detectNumbered result so a later plug in the same
// merge continues the series from the value just taken.
function advance(series) {
  const max = Number(series.next.slice(series.prefix.length));
  series.next = `${series.prefix}${max + 1}`;
}

// meterEnv looks up the environment of a meter's service in doc.
function meterEnv(meter, doc) {
  const env = doc.services?.[meter.serviceName]?.environment ?? {};
  return { username: env.MQTT_USERNAME ?? "", password: env.MQTT_PASSWORD ?? "" };
}
