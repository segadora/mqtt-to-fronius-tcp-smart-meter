import { test } from "node:test";
import assert from "node:assert/strict";
import { collectExposeNames, isMeteringDevice, classifyDevices } from "../public/js/z2m-devices.js";

// Real `bridge/devices` payload shape (zigbee2mqtt 2.x): exposes live
// under `definition.exposes`, and mains-powered smart plugs are Zigbee
// routers, so `type` is "Router" - not "EndDevice".
const plug = {
  ieee_address: "0x00158d0005c8a1aa",
  type: "Router",
  friendly_name: "network_power_plug",
  disabled: false,
  definition: {
    model: "ZNCZ04LM",
    vendor: "Tuya",
    description: "Smart plug",
    exposes: [
      { type: "switch", name: "switch" },
      { type: "numeric", name: "power" },
      { type: "numeric", name: "energy" },
      { type: "numeric", name: "voltage" },
      { type: "numeric", name: "current" },
    ],
  },
};

// no power anywhere -> not metering (battery EndDevice)
const bulb = {
  type: "EndDevice",
  friendly_name: "bulb",
  disabled: false,
  definition: {
    exposes: [{ type: "light", features: [{ type: "enum", name: "brightness" }] }],
  },
};

// coordinator and groups are not devices the picker lists
const coordinator = { type: "Coordinator", friendly_name: "Coordinator", definition: { exposes: [] } };
const group = { type: "Group", friendly_name: "lights_group", definition: undefined };

// disabled devices never publish state - never selectable
const disabledPlug = { ...plug, friendly_name: "disconnected_plug", disabled: true };

test("collectExposeNames reads definition.exposes and walks nested features", () => {
  assert.deepEqual(
    collectExposeNames(plug),
    new Set(["switch", "power", "energy", "voltage", "current"]),
  );
  // nested form still walks
  const nested = { definition: { exposes: [{ type: "switch", features: [{ name: "power" }] }] } };
  assert.deepEqual(collectExposeNames(nested), new Set(["switch", "power"]));
  // legacy flat shape still supported
  assert.deepEqual(collectExposeNames({ exposes: [{ name: "power" }] }), new Set(["power"]));
});

test("isMeteringDevice true for a plug, false for a bulb", () => {
  assert.equal(isMeteringDevice(plug), true);
  assert.equal(isMeteringDevice(bulb), false);
});

test("classifyDevices: routers and end devices listed, coordinator/group/disabled dropped", () => {
  const { metering, others } = classifyDevices([plug, bulb, coordinator, group, disabledPlug]);
  assert.deepEqual(metering, [plug]);
  assert.deepEqual(others, [bulb]);
});
