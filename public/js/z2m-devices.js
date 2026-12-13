// Pure helpers for classifying devices from a Zigbee2MQTT
// `bridge/devices` payload (also delivered as a retained WebSocket
// message right after connecting to the frontend API).
//
// Real payload shape (Z2M 2.x): the expose list lives under
// `definition.exposes`, and mains-powered smart plugs are Zigbee
// routers (`type: "Router"`), not EndDevices. The legacy flat
// `exposes` shape is still accepted.

// collectExposeNames walks a device's exposes and collects every
// feature name it can find, including names nested under a feature's
// own `features` list (Z2M nests e.g. the individual readings of a
// switch-with-metering expose that way).
export function collectExposeNames(device) {
  const names = new Set();
  const walk = (features) => {
    if (!Array.isArray(features)) return;
    for (const expose of features) {
      // Nameless exposes (e.g. a bare `{type: "switch"}`) are still
      // collected under their type so the caller sees the whole
      // capability list.
      names.add(expose?.name ?? expose?.type);
      if (expose?.features) walk(expose.features);
    }
  };
  walk(device?.exposes ?? device?.definition?.exposes);
  return names;
}

// isMeteringDevice reports whether the device can measure real power
// - only those can become meter inputs.
export function isMeteringDevice(device) {
  return collectExposeNames(device).has("power");
}

// classifyDevices splits a raw bridge/devices payload into the plugs
// the picker is about (routers/EndDevices that report power) and the
// rest. Coordinator and Group entries are dropped entirely; disabled
// devices too (they never publish state, so a meter fed from one
// would just report zeros).
export function classifyDevices(rawDevices) {
  const metering = [];
  const others = [];
  for (const device of rawDevices ?? []) {
    if (!device || device.disabled === true) continue;
    if (device.type === "Coordinator" || device.type === "Group") continue;
    if (isMeteringDevice(device)) metering.push(device);
    else others.push(device);
  }
  return { metering, others };
}
