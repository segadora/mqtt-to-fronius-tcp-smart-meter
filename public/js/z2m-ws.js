// Client for the Zigbee2MQTT frontend WebSocket API.
//
// The frontend endpoint ("the same API as MQTT, but wrapped in a
// WebSocket") needs no client-side protocol work: on connect the
// server replays every retained bridge message (bridge/devices,
// bridge/info, ...) plus the current state of every device as
// {topic, payload} JSON text frames, and keeps pushing every later
// MQTT publish/state change. The token, when the instance has
// auth_token set, goes in the query string; a wrong one makes the
// server close the socket with code 4401.

// normalizeZ2mUrl turns whatever the user typed into a connectable
// WebSocket endpoint ending in /api.
export function normalizeZ2mUrl(input) {
  let url = input.trim().replace(/\/+$/, "");
  if (!/^[a-z]+:\/\//i.test(url)) url = `https://${url}`;
  url = url.replace(/^https:/i, "wss:").replace(/^http:/i, "ws:");
  if (!url.endsWith("/api")) url += "/api";
  return url;
}

// connectZ2m opens the socket and routes the server's frames to
// handlers.onDevices (the bridge device list) and handlers.onState
// (everything else). Returns {close}. WebSocketImpl is injectable so
// tests can drive the event API without a real socket.
export function connectZ2m({ url, token, WebSocketImpl = WebSocket }, handlers) {
  let wsUrl = normalizeZ2mUrl(url);
  if (token) wsUrl += `?token=${encodeURIComponent(token)}`;

  const ws = new WebSocketImpl(wsUrl);

  // Error text can end up in screenshots and issue reports; the full
  // URL carries the token, so it is always shown redacted.
  const displayUrl = normalizeZ2mUrl(url);
  const onError = (err) => handlers.onError?.(err);

  ws.onmessage = (event) => {
    let message;
    try {
      message = JSON.parse(event.data);
    } catch {
      return; // not JSON - not for us
    }
    if (message.topic === "bridge/devices") handlers.onDevices?.(message.payload);
    else handlers.onState?.(message.topic, message.payload);
  };

  ws.onerror = () => onError(new Error(`WebSocket error connecting to ${displayUrl}`));

  ws.onclose = (event) => {
    if (event.code === 4401) {
      onError(new Error(
        `Zigbee2MQTT rejected the connection (close code 4401): wrong or missing auth token. ` +
        `Set the same token your Z2M frontend uses under frontend.auth_token.`,
      ));
    } else if (event.code && event.code !== 1000) {
      onError(new Error(`WebSocket closed unexpectedly (code ${event.code}): ${event.reason || "no reason given"}`));
    }
  };

  return {
    close: () => ws.close(),
    socket: ws,
  };
}
