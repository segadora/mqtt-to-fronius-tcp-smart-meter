// UI wiring for the plug picker. All DOM glue lives here; the pure
// logic sits in js/z2m-devices.js, js/z2m-ws.js, js/compose-gen.js and
// js/compose-parse.js.

import { classifyDevices, collectExposeNames } from "./js/z2m-devices.js";
import { connectZ2m } from "./js/z2m-ws.js";
import { buildCompose, allocateFresh } from "./js/compose-gen.js";
import { parseExistingCompose, extractUsed, extractNetwork, mergePlugs, incIp, detectNumbered } from "./js/compose-parse.js";

const $ = (id) => document.getElementById(id);
const els = {
  url: $("z2m-url"),
  token: $("z2m-token"),
  connect: $("connect-btn"),
  status: $("status"),
  deviceList: $("device-list"),
  manualName: $("manual-name"),
  manualAdd: $("manual-add"),
  manualCount: $("manual-count"),
  paste: $("paste-compose"),
  pasteReport: $("paste-report"),
  generate: $("generate-btn"),
  outputError: $("output-error"),
  output: $("output"),
  outputActions: $("output-actions"),
  copy: $("copy-btn"),
  download: $("download-btn"),
};
const settings = {
  baseTopic: $("set-base-topic"),
  broker: $("set-broker"),
  username: $("set-username"),
  password: $("set-password"),
  frequency: $("set-frequency"),
  unitStart: $("set-unit-start"),
  subnet: $("set-subnet"),
  gateway: $("set-gateway"),
  ipStart: $("set-ip-start"),
  parent: $("set-parent"),
  image: $("set-image"),
};

// ---- state ------------------------------------------------------------

let handle = null; // Z2M connection, from connectZ2m
let meteringDevices = []; // {friendly_name, exposes} from bridge/devices
let othersDevices = [];
let manualPlugs = []; // [{friendly_name}]
let pastedText = null; // last non-empty paste, kept for mergePlugs
let pastedFriendlyNames = new Set(); // plugs the pasted file already meters

// ---- helpers ----------------------------------------------------------

const badges = (exposeNames) =>
  ["voltage", "current", "power", "energy"]
    .filter((n) => exposeNames.has(n))
    .map((n) => `<span class="badge">${n}</span>`)
    .join(" ");

function setStatus(message, cls = "") {
  els.status.textContent = message;
  els.status.className = `status ${cls}`.trim();
}

function readSettings() {
  return {
    image: settings.image.value.trim(),
    baseTopic: settings.baseTopic.value.trim() || "zigbee2mqtt",
    broker: settings.broker.value.trim(),
    usernamePrefix: settings.username.value.trim(),
    passwordPrefix: settings.password.value,
    frequency: Number(settings.frequency.value),
    parentIface: settings.parent.value.trim(),
    subnet: settings.subnet.value.trim(),
    gateway: settings.gateway.value.trim(),
    unitIdStart: Math.max(1, Number.parseInt(settings.unitStart.value, 10) || 1),
    ipStart: settings.ipStart.value.trim(),
  };
}

function selectedPlugNames() {
  const checked = [...els.deviceList.querySelectorAll("input[type=checkbox]:checked")].map(
    (box) => box.dataset.friendlyName,
  );
  // Manual entry and live devices can overlap; a duplicate name would
  // emit a compose with a duplicate mapping key, which docker compose
  // refuses to parse.
  return [...new Set([...checked, ...manualPlugs.map((p) => p.friendly_name)])];
}

const IPV4_RE = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/;
function isIp(value) {
  const m = IPV4_RE.exec(value.trim());
  return m && [...m.slice(1)].every((octet) => Number(octet) <= 255);
}
function isCidr(value) {
  const [addr, prefix] = value.trim().split("/");
  return isIp(addr || "") && Number(prefix) >= 8 && Number(prefix) <= 32;
}

// validateSettings returns the problems with the settings form, for
// inline display ahead of any generation attempt.
function validateSettings() {
  const cfg = readSettings();
  const problems = [];
  if (!cfg.broker) problems.push("MQTT broker address is required (section 2).");
  if (!isCidr(cfg.subnet)) problems.push(`"${cfg.subnet || "empty"}" is not a subnet in a.b.c.d/prefix form.`);
  if (!isIp(cfg.gateway)) problems.push(`"${cfg.gateway || "empty"}" is not a valid gateway IP.`);
  if (!isIp(cfg.ipStart)) problems.push(`"${cfg.ipStart || "empty"}" is not a valid first container IP.`);
  if (!cfg.parentIface) problems.push("The macvlan parent interface is required (e.g. eth0 — see `ip a` on the Docker host).");
  return [cfg, problems];
}

// ---- connect ----------------------------------------------------------

const CONNECT_TIMEOUT_MS = 20000;
let connectWatcher = null;

function resetConnectButton() {
  els.connect.disabled = false;
  els.connect.textContent = handle ? "Disconnect" : "Connect";
}

function stopConnectWatcher() {
  if (connectWatcher) {
    clearTimeout(connectWatcher.timeoutId);
    clearInterval(connectWatcher.intervalId);
    connectWatcher = null;
  }
}

els.connect.addEventListener("click", () => {
  if (handle) {
    handle.close();
    handle = null;
    resetConnectButton();
    setStatus("Disconnected.");
    return;
  }
  const url = els.url.value.trim();
  if (!url) {
    setStatus("Enter your Zigbee2MQTT address first.", "error");
    return;
  }
  setStatus(`Connecting to ${url} …`);
  els.connect.disabled = true;
  try {
    handle = connectZ2m(
      { url, token: els.token.value.trim(), WebSocketImpl: WebSocket },
      {
        onDevices: (rawDevices) => {
          stopConnectWatcher();
          const { metering, others } = classifyDevices(rawDevices);
          meteringDevices = metering;
          othersDevices = others;
          renderDevices();
          resetConnectButton();
          setStatus(`Connected — ${metering.length} of ${metering.length + others.length} devices meter power.`, "ok");
        },
        onState: (topic, payload) => updateWatts(topic, payload),
        onError: (err) => {
          // A failed connect must leave the page ready to retry:
          // drop the dead handle and re-enable the button.
          handle = null;
          stopConnectWatcher();
          resetConnectButton();
          setStatus(err.message, "error");
        },
      },
    );
  } catch (err) {
    // Malformed URL etc. throws synchronously from the WebSocket
    // constructor - keep the button alive and show why.
    handle = null;
    resetConnectButton();
    setStatus(`Could not start the connection: ${err.message}`, "error");
    return;
  }

  // Wait until the socket is open (or dead); a host that silently
  // drops the handshake must not leave the button disabled forever.
  const startedAt = Date.now();
  connectWatcher = {
    timeoutId: setTimeout(() => {
      if (!handle) return;
      handle.close();
      handle = null;
      resetConnectButton();
      setStatus(`Connecting to ${url} timed out after ${CONNECT_TIMEOUT_MS / 1000}s. Check the address and that Z2M's frontend is reachable.`, "error");
    }, CONNECT_TIMEOUT_MS),
    intervalId: setInterval(() => {
      if (!handle) {
        stopConnectWatcher();
        return;
      }
      const state = handle.socket.readyState;
      if (state === 1) {
        stopConnectWatcher();
        resetConnectButton();
        setStatus("Connected — waiting for the device list …", "ok");
      } else if (state === 3 || Date.now() - startedAt > CONNECT_TIMEOUT_MS) {
        stopConnectWatcher();
        handle.close();
        handle = null;
        resetConnectButton();
      }
    }, 100),
  };
});

// ---- device list ------------------------------------------------------

function renderDevices() {
  if (!meteringDevices.length) {
    els.deviceList.innerHTML = `<p class="hint">Connected, but no device here meters power.</p>`;
    return;
  }
  const rows = meteringDevices
    .map((device) => {
      const exposeNames = collectExposeNames(device);
      return `
      <tr>
        <td><input type="checkbox" data-friendly-name="${escapeHtml(device.friendly_name)}"></td>
        <td class="name">${escapeHtml(device.friendly_name)}</td>
        <td>${badges(exposeNames)}</td>
        <td class="watts" data-watts="${escapeHtml(device.friendly_name)}"></td>
      </tr>`;
    })
    .join("");

  els.deviceList.innerHTML = `
    <table class="device-table">
      <thead>
        <tr><th></th><th>Plug</th><th>Measures</th><th>Now</th></tr>
      </thead>
      <tbody>${rows}</tbody>
    </table>`;
  syncPreselection();
}

// Plugs already configured in the pasted compose are preselected.
function syncPreselection() {
  if (!pastedFriendlyNames.size) return;
  for (const box of els.deviceList.querySelectorAll("input[type=checkbox]")) {
    if (pastedFriendlyNames.has(box.dataset.friendlyName)) box.checked = true;
  }
}

function escapeHtml(text) {
  return String(text).replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
}

function updateWatts(topic, payload) {
  const cell = els.deviceList.querySelector(`[data-watts="${CSS.escape(topic)}"]`);
  if (cell && payload && typeof payload.power === "number") {
    cell.textContent = `${payload.power} W`;
  }
}

// ---- manual plugs -----------------------------------------------------

els.manualAdd.addEventListener("click", () => {
  const name = els.manualName.value.trim();
  if (!name) return;
  const knownDevices = new Set([...meteringDevices, ...othersDevices].map((d) => d.friendly_name));
  if (knownDevices.has(name) || manualPlugs.some((p) => p.friendly_name === name)) {
    els.manualCount.textContent = `${name} is already on the list.`;
    return;
  }
  manualPlugs.push({ friendly_name: name });
  els.manualName.value = "";
  els.manualCount.textContent = `Manual plugs: ${manualPlugs.map((p) => p.friendly_name).join(", ")}`;
});
els.manualName.addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    els.manualAdd.click();
  }
});

// ---- paste ------------------------------------------------------------

els.paste.addEventListener("input", () => {
  const text = els.paste.value;
  if (!text.trim()) {
    pastedText = null;
    pastedFriendlyNames = new Set();
    els.pasteReport.textContent = "";
    els.pasteReport.className = "status";
    return;
  }
  pastedText = text;
  const { doc, meters, errors } = parseExistingCompose(text);
  if (errors.length) {
    els.pasteReport.textContent = `Could not parse that as YAML: ${errors[0]}`;
    els.pasteReport.className = "status error";
    return;
  }
  if (!meters.length) {
    pastedFriendlyNames = new Set();
    els.pasteReport.textContent = "Parsed, but no meter services found — new plugs will be added around whatever is there.";
    els.pasteReport.className = "status ok";
    return;
  }

  // Preselect the plugs this file already meters.
  pastedFriendlyNames = new Set(meters.map((m) => m.friendlyNameTopic).filter(Boolean));
  syncPreselection();

  // Fill step 2 from the file itself.
  const used = extractUsed(doc, meters);
  const net = extractNetwork(doc, meters);
  settings.broker.value = meters[0].broker || settings.broker.value;
  settings.baseTopic.value = meters[0].baseTopic || settings.baseTopic.value;
  if (net.subnet) settings.subnet.value = net.subnet;
  if (net.gateway) settings.gateway.value = net.gateway;
  if (net.parentIface) settings.parent.value = net.parentIface;
  if (meters[0].image) settings.image.value = meters[0].image;
  const userPrefix = detectNumbered(meters.map((m) => m.username).filter(Boolean));
  const passPrefix = detectNumbered(meters.map((m) => m.password).filter(Boolean));
  // A single unnumbered identity is a shared user, not a series - don't
  // invent a prefix from it.
  if (userPrefix && !userPrefix.unnumberedOnly) settings.username.value = userPrefix.prefix;
  if (passPrefix && !passPrefix.unnumberedOnly) settings.password.value = passPrefix.prefix;
  if (used.unitIds.size) settings.unitStart.value = Math.max(...used.unitIds) + 1;
  const ips = [...used.ips].map((ip) => ip.split(".").map(Number));
  if (ips.length) {
    const maxIp = ips.reduce((a, b) => (b[3] > a[3] ? b : a)).join(".");
    settings.ipStart.value = incIp(maxIp);
  }

  const summary = meters
    .map((m) => `${m.name} (unit ${m.unitId}${m.ip ? `, ${m.ip}` : ""})`)
    .join(", ");
  const preselected = [...els.deviceList.querySelectorAll("input[type=checkbox]:checked")]
    .map((box) => box.dataset.friendlyName)
    .filter((name) => pastedFriendlyNames.has(name));
  const preselectNote = preselected.length
    ? ` Preselected from your devices: ${preselected.join(", ")}.`
    : "";
  els.pasteReport.textContent =
    `Found ${meters.length} meter${meters.length === 1 ? "" : "s"}: ${summary}. ` +
    `Step 2 is filled from the file; these are kept as-is and new plugs continue the numbering.${preselectNote}`;
  els.pasteReport.className = "status ok";
});

// ---- generate ---------------------------------------------------------

els.generate.addEventListener("click", () => {
  els.outputError.textContent = "";
  const names = selectedPlugNames();
  if (!names.length) {
    els.outputError.textContent = "Select at least one plug (or add one by hand) first.";
    return;
  }
  const [cfg, problems] = validateSettings();
  if (problems.length) {
    els.outputError.textContent = problems.join(" ");
    return;
  }

  let yaml;
  if (pastedText) {
    const result = mergePlugs({
      text: pastedText,
      plugs: names.map((friendly_name) => ({ friendly_name })),
      settings: cfg,
    });
    if (result.errors.length) {
      // A bad paste must not touch the previous output: show why and
      // keep whatever was generated before.
      els.outputError.textContent = `Could not use the pasted compose: ${result.errors[0]}`;
      return;
    }
    yaml = result.yaml;
    if (result.skipped.length) {
      els.outputError.textContent =
        `Not added (already configured in the pasted compose): ` +
        result.skipped.map((s) => s.friendly_name).join(", ");
    }
  } else {
    yaml = buildCompose({
      plugs: allocateFresh(names.map((friendly_name) => ({ friendly_name })), {
        unitIdStart: cfg.unitIdStart,
        ipStart: cfg.ipStart,
      }),
      settings: cfg,
    });
  }

  els.output.textContent = yaml;
  els.output.hidden = false;
  els.outputActions.hidden = false;
});

els.copy.addEventListener("click", async () => {
  await navigator.clipboard.writeText(els.output.textContent);
  els.copy.textContent = "Copied!";
  setTimeout(() => (els.copy.textContent = "Copy"), 1500);
});

els.download.addEventListener("click", () => {
  const blob = new Blob([els.output.textContent], { type: "text/yaml" });
  const link = document.createElement("a");
  link.href = URL.createObjectURL(blob);
  link.download = "docker-compose.yml";
  link.click();
  URL.revokeObjectURL(link.href);
});
