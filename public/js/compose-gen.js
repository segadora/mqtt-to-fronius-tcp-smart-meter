// Compose generation for the meter containers, in the style the
// project's real deployments use: no anchors, no container_name,
// services named meter1..meterN, and per-meter MQTT credentials
// (`<prefix><n>` for both username and password) - each meter needs
// its own MQTT user on the broker, typically for per-meter ACLs.

// slugify makes a Docker-safe name out of a friendly_name: lowercase,
// anything outside [a-z0-9-] becomes '-', repeated separators
// collapse, surrounding whitespace is trimmed.
export function slugify(name) {
  return name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/-+/g, "-");
}

// buildMeterService returns the service object for one meter. The env
// keys and values are exactly what this program's envconfig reads, in
// the order the real deployment file lists them. username/password
// are this meter's own MQTT credentials; empty/absent means the keys
// are omitted entirely.
export function buildMeterService(plug, opts) {
  const topic = `${opts.baseTopic}/${plug.friendly_name}`;
  // In the real file's key order; unset credentials drop out entirely.
  const env = Object.fromEntries(
    [
      ["MQTT_BROKER", opts.broker],
      ["MQTT_CLIENT_ID", opts.clientId],
      ["MQTT_USERNAME", opts.username],
      ["MQTT_PASSWORD", opts.password],
      ["SERVER_HOST", opts.serverHost || "0.0.0.0"],
      ["SERVER_PORT", "502"],
      ["METER_NAME", plug.friendly_name],
      ["METER_UNIT_ID", String(opts.unitId)],
      ["METER_PHASE_MODE", "single_phase"],
      ["METER_FREQUENCY", String(opts.frequency)],
      ["VOLTAGE_L1_TOPIC", topic],
      ["VOLTAGE_L1_JSON_KEY", "voltage"],
      ["CURRENT_L1_TOPIC", topic],
      ["CURRENT_L1_JSON_KEY", "current"],
      ["POWER_L1_TOPIC", topic],
      ["POWER_L1_JSON_KEY", "power"],
      ["ENERGY_IMPORT_TOPIC", topic],
      ["ENERGY_IMPORT_JSON_KEY", "energy"],
      ["ENERGY_IMPORT_MULTIPLIER", "1000"],
    ].filter(([, v]) => v !== undefined && v !== ""),
  );

  return {
    environment: env,
    networks: { lan: { ipv4_address: opts.ipAddress } },
  };
}

function incLocalIp(ip) {
  const parts = ip.split(".").map(Number);
  parts[3] += 1;
  return parts.join(".");
}

// allocateFresh assigns unit ids and macvlan IPs to plugs in a fresh
// (non-merged) compose: the first plug gets unitIdStart/ipStart
// exactly as configured, later ones continue from there.
export function allocateFresh(plugs, { unitIdStart, ipStart }) {
  let unitId = unitIdStart;
  let ip = ipStart;
  return plugs.map((plug) => {
    const assigned = { ...plug, unitId: unitId++, ipAddress: ip };
    ip = incLocalIp(ip);
    return assigned;
  });
}

// --- tiny deterministic YAML emitter ---------------------------------
// The output must look like the hand-written real deployment file
// (block style, quoted env values, stable key order), so emission is
// hand-rolled rather than js-yaml.dump.

const q = (v) => `'${String(v).replace(/'/g, "''")}'`;

function emitEnv(env, indent) {
  const pad = " ".repeat(indent);
  return Object.entries(env)
    .map(([k, v]) => `${pad}${k}: ${q(v)}`)
    .join("\n");
}

// buildCompose emits the whole compose file as a string. `plugs`
// carry {friendly_name, unitId, ipAddress} (see allocateFresh);
// `settings` is the settings form (see app.js). Extending a pasted
// compose is compose-parse.js's mergePlugs - it can't reuse this
// emitter because a merge must round-trip the pasted document's
// content.
export function buildCompose({ plugs, settings }) {
  const lines = [];

  lines.push("networks:");
  lines.push("  lan:");
  lines.push("    driver: macvlan");
  lines.push("    driver_opts:");
  lines.push(`      parent: ${q(settings.parentIface)} # matches your host's real interface (from \`ip a\`)`);
  lines.push("    ipam:");
  lines.push("      config:");
  lines.push(`        - subnet: ${q(settings.subnet)}`);
  lines.push(`          gateway: ${q(settings.gateway)}`);
  lines.push("");
  lines.push("services:");

  plugs.forEach((plug, index) => {
    const n = index + 1;
    const clientId = index === 0 ? "sunspec-mqtt-bridge" : `sunspec-mqtt-bridge${n}`;
    const service = buildMeterService(plug, {
      ...settings,
      unitId: plug.unitId,
      ipAddress: plug.ipAddress,
      clientId,
      username: settings.usernamePrefix ? `${settings.usernamePrefix}${n}` : "",
      password: settings.passwordPrefix ? `${settings.passwordPrefix}${n}` : "",
    });
    lines.push(`  meter${n}:`);
    lines.push(`    image: ${q(settings.image)}`);
    lines.push("    restart: unless-stopped");
    lines.push("    environment:");
    lines.push(emitEnv(service.environment, 6));
    lines.push("    networks:");
    lines.push("      lan:");
    lines.push(`        ipv4_address: ${q(plug.ipAddress)}`);
    lines.push("");
  });

  return lines.join("\n").trimEnd() + "\n";
}
