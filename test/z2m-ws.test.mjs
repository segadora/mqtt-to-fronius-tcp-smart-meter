import { test } from "node:test";
import assert from "node:assert/strict";
import { normalizeZ2mUrl, connectZ2m } from "../public/js/z2m-ws.js";

// Minimal fake WebSocket: constructor records the url, instance gets
// onopen/onmessage/onclose handlers assigned by the client, and
// emit() lets tests fire the browser-style events.
class FakeWebSocket {
  constructor(url) {
    this.url = url;
    this.closedWith = null;
    FakeWebSocket.instances.push(this);
  }
  close() {
    this.closeCalled = true;
  }
  emit(type, event) {
    this[`on${type}`]?.(event);
  }
  textFrame(data) {
    this.emit("message", { data });
  }
  open() {
    this.emit("open", {});
  }
  closeEvent(code, reason) {
    this.closedWith = { code, reason };
    this.emit("close", { code, reason });
  }
}
FakeWebSocket.instances = [];

function lastFake() {
  return FakeWebSocket.instances.at(-1);
}

test("normalizeZ2mUrl variants", () => {
  assert.equal(normalizeZ2mUrl("https://z2m.mithjem.dev"), "wss://z2m.mithjem.dev/api");
  assert.equal(normalizeZ2mUrl("https://z2m.mithjem.dev/"), "wss://z2m.mithjem.dev/api");
  assert.equal(normalizeZ2mUrl("wss://host:8443"), "wss://host:8443/api");
  assert.equal(normalizeZ2mUrl("https://host/zigbee2mqtt"), "wss://host/zigbee2mqtt/api");
  assert.equal(normalizeZ2mUrl("wss://host/api"), "wss://host/api");
  assert.equal(normalizeZ2mUrl("ws://host"), "ws://host/api");
});

test("retained bridge/devices arrives without any request", () => {
  FakeWebSocket.instances = [];
  const got = [];
  connectZ2m(
    { url: "https://z2m.mithjem.dev", token: "", WebSocketImpl: FakeWebSocket },
    { onDevices: (payload) => got.push(payload), onState: () => {}, onError: () => {} },
  );
  lastFake().open();
  lastFake().textFrame(JSON.stringify({ topic: "bridge/devices", payload: [{ friendly_name: "plug" }] }));
  assert.deepEqual(got, [[{ friendly_name: "plug" }]]);
  assert.equal(lastFake().sent, undefined); // nothing was ever sent by the client
});

test("device state frames route to onState", () => {
  FakeWebSocket.instances = [];
  const got = [];
  connectZ2m(
    { url: "wss://host/api", token: "", WebSocketImpl: FakeWebSocket },
    { onDevices: () => {}, onState: (topic, payload) => got.push([topic, payload]), onError: () => {} },
  );
  lastFake().open();
  lastFake().textFrame(JSON.stringify({ topic: "network_power_plug", payload: { power: 191 } }));
  assert.deepEqual(got, [["network_power_plug", { power: 191 }]]);
});

test("token goes in the query string, empty token does not", () => {
  FakeWebSocket.instances = [];
  connectZ2m(
    { url: "https://host", token: "secret", WebSocketImpl: FakeWebSocket },
    { onDevices: () => {}, onState: () => {}, onError: () => {} },
  );
  assert.match(lastFake().url, /\?token=secret$/);

  FakeWebSocket.instances = [];
  connectZ2m(
    { url: "https://host", token: "", WebSocketImpl: FakeWebSocket },
    { onDevices: () => {}, onState: () => {}, onError: () => {} },
  );
  assert.ok(!lastFake().url.includes("?"));
});

test("4401 close surfaces a token-specific error", () => {
  FakeWebSocket.instances = [];
  const errors = [];
  connectZ2m(
    { url: "https://host", token: "wrong", WebSocketImpl: FakeWebSocket },
    { onDevices: () => {}, onState: () => {}, onError: (e) => errors.push(e) },
  );
  lastFake().closeEvent(4401, "Unauthorized");
  assert.equal(errors.length, 1);
  assert.match(errors[0].message, /token/);
  assert.match(errors[0].message, /4401/);
});

test("non-JSON frames are skipped without throwing or routing", () => {
  FakeWebSocket.instances = [];
  const routed = [];
  assert.doesNotThrow(() => {
    connectZ2m(
      { url: "wss://host/api", token: "", WebSocketImpl: FakeWebSocket },
      { onDevices: () => routed.push("devices"), onState: () => routed.push("state"), onError: () => routed.push("error") },
    );
    lastFake().open();
    lastFake().textFrame("not json");
  });
  assert.deepEqual(routed, []);
});

test("socket errors never echo the auth token", () => {
  FakeWebSocket.instances = [];
  const errors = [];
  connectZ2m(
    { url: "https://host", token: "hunter2", WebSocketImpl: FakeWebSocket },
    { onDevices: () => {}, onState: () => {}, onError: (e) => errors.push(e) },
  );
  lastFake().emit("error", new Error("boom"));
  assert.equal(errors.length, 1);
  assert.ok(!errors[0].message.includes("hunter2"), "error message must not contain the token");
  assert.match(errors[0].message, /api/);
});

test("handle.close() closes the socket", () => {
  FakeWebSocket.instances = [];
  const handle = connectZ2m(
    { url: "wss://host/api", token: "", WebSocketImpl: FakeWebSocket },
    { onDevices: () => {}, onState: () => {}, onError: () => {} },
  );
  handle.close();
  assert.equal(lastFake().closeCalled, true);
});
