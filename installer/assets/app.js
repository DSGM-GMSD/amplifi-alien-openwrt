"use strict";

const TOKEN = document.querySelector('meta[name="alien-token"]').content;
const workspace = document.getElementById("workspace");
const stepsNav = document.getElementById("steps");
const logsEl = document.getElementById("logs");
const modalRoot = document.getElementById("modal-root");
const toastEl = document.getElementById("toast");

let S = null;
let currentStep = null;
let lastSignature = "";
let lastStepsKey = "";
let lastLogsKey = "";
let factsKey = "";
let deviceKey = "";
let actionError = "";
let localBusy = false;
let toastTimer = null;
let pollBusy = false;

const drafts = {
  mode: "install",
  host: "192.168.170.1",
  pc_ip: "",
  password: "",
  consent: false,
  backup_path: "",
  extras: null,
  temp_unit: "c",
  day_brightness: 100,
  night_mode: false,
  night_start: "23:00",
  night_end: "07:00",
  timezone: "",
  root_password: "",
  root_password_confirm: "",
  wifi_enable: true,
  wifi_band_mode: "combined",
  wifi_ssid: "",
  wifi_ssid_5g: "",
  wifi_ssid_24g: "",
  wifi_security: "sae-mixed",
  wifi_key: "",
  wifi_country: "",
  confirm: "",
  imageFile: null,
};
let defaultsApplied = false;

const ICON = {
  check: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.2 10.3l3.6 3.6 8-8.2"/></svg>',
  checkSmall: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.5 10.5l3.2 3.2 7.8-7.8"/></svg>',
  shield: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10 2.4l5.7 2v4.4c0 3.4-2.3 5.8-5.7 7-3.4-1.2-5.7-3.6-5.7-7V4.4l5.7-2z"/></svg>',
  download: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10 3v9M6.5 8.8L10 12.3l3.5-3.5M4 15.8h12"/></svg>',
  restore: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.3 6.5A6.7 6.7 0 1 1 3.7 11"/><path d="M3.5 3.5v3.4h3.4"/></svg>',
  alert: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10 3.2l7 12.1H3L10 3.2z"/><path d="M10 8v3.4M10 13.7v.1"/></svg>',
  info: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="10" cy="10" r="7"/><path d="M10 9.2v4M10 6.6v.1"/></svg>',
  terminal: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2.8" y="4" width="14.4" height="12" rx="2"/><path d="M6 8l2.4 2L6 12M10.5 12h3.5"/></svg>',
  lock: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="4.5" y="9" width="11" height="8" rx="1.6"/><path d="M7 9V6.7a3 3 0 0 1 6 0V9"/></svg>',
};

function esc(value) {
  return String(value ?? "").replace(/[&<>"']/g, (ch) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[ch]));
}

function fmtBytes(n) {
  if (typeof n !== "number" || Number.isNaN(n)) return "—";
  if (n >= 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
  if (n >= 1024) return `${(n / 1024).toFixed(0)} KB`;
  return `${n} B`;
}

function shortHash(value, len = 12) {
  if (!value) return "—";
  return value.length > len ? `${value.slice(0, len)}...` : value;
}

async function api(path, body) {
  const response = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Alien-Token": TOKEN },
    body: JSON.stringify(body || {}),
  });
  let data = null;
  try { data = await response.json(); } catch (_err) { /* ignore */ }
  if (!response.ok || !data || data.ok === false) {
    throw new Error((data && data.error) || `Request failed (${response.status})`);
  }
  return data;
}

function showToast(message, duration = 3400) {
  toastEl.textContent = message;
  toastEl.dataset.show = "true";
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { toastEl.dataset.show = "false"; }, duration);
}

function requestNotifications() {
  try {
    if ("Notification" in window && Notification.permission === "default") {
      Notification.requestPermission();
    }
  } catch (_err) { /* ignore */ }
}

function notify(title, body) {
  try {
    if ("Notification" in window && Notification.permission === "granted") {
      new Notification(title, { body });
    }
  } catch (_err) { /* ignore */ }
}

let notifiedTask = "";

function handleTaskFinished(prev, next) {
  const before = prev && prev.task;
  const now = next.task;
  if (!now || !before || before.name !== now.name) return;
  if (before.state !== "running" || now.state === "running") return;
  const key = [next.mode, now.name, now.state, next.restore.verified, next.install.verified].join("|");
  if (key === notifiedTask) return;
  notifiedTask = key;
  const messages = {
    install: ["OpenWrt installed", "The router answered as OpenWrt after the reboot."],
    restore: ["Stock 4.0.8 restored", "The router answered as stock 4.0.8 after the reboot."],
    "post-install": ["Extras installed", "The selected extras finished installing."],
  };
  const fallback = now.name === "install" ? "Install" : (now.name === "restore" ? "Restore" : "Task");
  if (now.state === "done") {
    const [title, body] = messages[now.name] || [`${fallback} finished`, "The task finished."];
    showToast(`${title}. ${body}`, 9000);
    notify(title, body);
  } else {
    const detail = now.error || "The task failed.";
    showToast(`${fallback} needs attention: ${detail}`, 9000);
    notify(`${fallback} needs attention`, detail);
  }
}

function currentStepObj() {
  if (!S) return null;
  return S.steps.find((s) => s.id === currentStep) || S.steps[0] || null;
}

function stepUnlocked(id) {
  const step = S && S.steps.find((s) => s.id === id);
  return Boolean(step && step.state !== "locked");
}

function goStep(id) {
  if (!stepUnlocked(id)) return;
  actionError = "";
  if (id === currentStep) {
    renderWorkspace();
    return;
  }
  currentStep = id;
  renderWorkspace();
  updateChrome();
  window.scrollTo(0, 0);
}

/* --------------------------------------------------------------- state sync */
async function loadState(initial = false) {
  try {
    const response = await fetch("/api/state");
    if (!response.ok) return;
    const data = await response.json();
    if (!data.ok) return;
    applyState(data.state, initial);
  } catch (_err) { /* keep the last good state */ }
}

function applyState(next, force = false) {
  if (!next) return;
  const prev = S;
  S = next;
  handleTaskFinished(prev, S);
  if (!defaultsApplied) {
    drafts.mode = S.mode;
    drafts.host = S.connection.host || drafts.host;
    drafts.pc_ip = S.connection.pc_ip || drafts.pc_ip;
    const st = S.setup || {};
    drafts.temp_unit = st.temp_unit === "f" ? "f" : "c";
    const dayBrightness = Number(st.day_brightness);
    drafts.day_brightness = Number.isFinite(dayBrightness) ? Math.max(0, Math.min(100, Math.round(dayBrightness))) : 100;
    drafts.night_mode = st.night_mode === true;
    drafts.night_start = st.night_start || "23:00";
    drafts.night_end = st.night_end || "07:00";
    drafts.timezone = st.timezone || defaultTimeZone();
    drafts.wifi_enable = st.wifi_enable !== false;
    drafts.wifi_band_mode = st.wifi_band_mode === "separate" ? "separate" : "combined";
    drafts.wifi_ssid = st.wifi_ssid || "";
    drafts.wifi_ssid_5g = st.wifi_ssid_5g || "";
    drafts.wifi_ssid_24g = st.wifi_ssid_24g || "";
    drafts.wifi_security = ["sae-mixed", "sae", "psk2"].includes(st.wifi_security) ? st.wifi_security : "sae-mixed";
    drafts.wifi_country = st.wifi_country || detectCountry();
    defaultsApplied = true;
  }
  if (force && S.mode && drafts.mode !== S.mode) drafts.mode = S.mode;
  if (S.connection.host) drafts.host = S.connection.host;
  if (S.connection.pc_ip) drafts.pc_ip = S.connection.pc_ip;
  if (S.backup.path) drafts.backup_path = S.backup.path;
  else if (!drafts.backup_path) drafts.backup_path = S.meta.default_backup_dir;

  if (currentStep === null) {
    const active = S.steps.find((s) => s.state === "current");
    currentStep = active ? active.id : "overview";
  }
  if (!S.steps.some((s) => s.id === currentStep) || !stepUnlocked(currentStep)) {
    const active = S.steps.find((s) => s.state === "current") || S.steps.find((s) => s.state !== "locked");
    if (active) currentStep = active.id;
  }
  if (S.install.completed && currentStep === "install") currentStep = "finish";
  if (S.restore.completed && currentStep === "restore") currentStep = "finish";

  updateChrome();
  const signature = [
    currentStep, S.mode, S.busy, S.task ? S.task.state : "", S.task ? S.task.name : "",
    S.error || "", S.connection.checked, S.connection.connected, S.connection.is_root,
    S.root.done, S.backup.done, S.image.ready, S.image.error || "",
    S.extras.selected.join(","), S.extras.saved, S.setup ? S.setup.saved : false,
    S.install.completed,
    S.install.failed, S.restore.completed, S.finish.post_installed.join(","),
    (S.finish.applied || []).join(","),
    S.finish.post_error || "", S.connection.error || "", S.mode_chosen,
    S.install.verified, S.restore.verified,
    S.host_network && S.host_network.static_ip ? "static-ip" : "",
    S.task ? S.task.phase : "", S.task ? S.task.message || "" : "",
  ].join("|");
  if (force || signature !== lastSignature) {
    renderWorkspace();
    lastSignature = signature;
  }
}

async function pollState() {
  if (pollBusy || localBusy) return;
  pollBusy = true;
  try { await loadState(); } finally { pollBusy = false; }
}

function updateChrome() {
  if (!S) return;
  document.getElementById("demo-flag").hidden = !S.demo;
  document.getElementById("rail-note").textContent = S.demo
    ? "Demo mode is on. Every action is simulated."
    : "Developer preview. Not published yet.";
  const pill = document.getElementById("conn-pill");
  const label = document.getElementById("conn-label");
  if (S.connection.connected) {
    pill.dataset.on = "true";
    const stateLabel = S.connection.platform === "openwrt"
      ? `OpenWrt ${S.connection.firmware || ""}`.trim()
      : `Stock ${S.connection.firmware || ""}`.trim();
    label.textContent = stateLabel;
  } else {
    pill.dataset.on = "false";
    label.textContent = S.connection.checked ? "Check failed" : "Not checked yet";
  }
  const step = currentStepObj();
  document.getElementById("page-kicker").textContent = step ? step.label : "Setup";
  renderSteps();
  updateDevicePanel();
  renderLogs();
}

function renderSteps() {
  if (!S) return;
  const key = JSON.stringify(S.steps) + "|" + currentStep;
  if (key === lastStepsKey) return;
  lastStepsKey = key;
  stepsNav.innerHTML = S.steps.map((step, index) => {
    const done = step.state === "done";
    const disabled = step.state === "locked";
    const active = step.id === currentStep;
    return `<button class="step-btn" type="button" data-step="${esc(step.id)}"
      data-state="${esc(step.state)}" ${disabled ? "disabled" : ""}
      ${active ? 'aria-current="true"' : ""}>
      <span class="step-num">${done ? ICON.checkSmall : index + 1}</span>
      <span class="step-label">${esc(step.label)}</span>
    </button>`;
  }).join("");
}

stepsNav.addEventListener("click", (event) => {
  const button = event.target.closest("button[data-step]");
  if (button && !button.disabled) goStep(button.dataset.step);
});

function updateDevicePanel() {
  if (!S) return;
  const status = document.getElementById("device-status");
  let statusText = S.connection.checked ? "Not found" : "Waiting for check";
  if (!S.demo) {
    if (S.install.completed) statusText = "OpenWrt";
    else if (S.restore.completed) statusText = "Stock";
    else if (S.busy) statusText = "Working";
    else if (S.connection.connected) statusText = S.connection.platform === "openwrt" ? "OpenWrt" : "Stock 4.0.8";
  } else {
    if (S.install.completed) statusText = "OpenWrt (demo)";
    else if (S.restore.completed) statusText = "Stock (demo)";
    else if (S.busy) statusText = "Working";
    else if (S.connection.connected) statusText = S.connection.platform === "openwrt" ? "OpenWrt (demo)" : "Stock 4.0.8 (demo)";
  }
  status.textContent = statusText;

  const dKey = S.steps.map((s) => s.state).join("") + "|" + S.mode + "|" + S.demo;
  if (dKey !== deviceKey) {
    deviceKey = dKey;
    document.getElementById("device-visual").innerHTML = deviceSvg(S.steps);
  }

  const model = S.connection.model || "—";
  const firmware = S.connection.firmware || "—";
  const link = S.connection.connected ? S.connection.host : "—";
  const fKey = `${model}|${firmware}|${link}`;
  if (fKey !== factsKey) {
    factsKey = fKey;
    document.getElementById("facts").innerHTML = `
      <div class="fact"><dt>Model</dt><dd>${esc(model)}</dd></div>
      <div class="fact"><dt>Firmware</dt><dd>${esc(firmware)}</dd></div>
      <div class="fact"><dt>Link</dt><dd>${esc(link)}</dd></div>`;
  }
}

function renderLogs() {
  if (!S) return;
  const logs = S.logs || [];
  const key = logs.length ? `${logs.length}|${logs[logs.length - 1].time}|${logs[logs.length - 1].text}` : "empty";
  if (key === lastLogsKey) return;
  lastLogsKey = key;
  const nearBottom = logsEl.scrollHeight - logsEl.scrollTop - logsEl.clientHeight < 48;
  if (!logs.length) {
    logsEl.innerHTML = '<p class="log-empty">Steps and router responses appear here.</p>';
    return;
  }
  logsEl.innerHTML = logs.map((line) => `
    <div class="log-line" data-level="${esc(line.level)}">
      <span class="log-time">${esc(line.time)}</span>
      <span class="log-text">${esc(line.text)}</span>
    </div>`).join("");
  if (nearBottom) logsEl.scrollTop = logsEl.scrollHeight;
}

document.getElementById("copy-log").addEventListener("click", async () => {
  if (!S || !S.logs || !S.logs.length) {
    showToast("There is no log to copy yet");
    return;
  }
  const text = S.logs.map((line) => `[${line.time}] ${line.level}: ${line.text}`).join("\n");
  try {
    await navigator.clipboard.writeText(text);
    showToast("Activity log copied");
  } catch (_err) {
    showToast("Could not copy the log");
  }
});

function deviceSvg(steps) {
  const total = Math.max(steps.length, 1);
  const cx = 130;
  const rx = 64;
  const ry = 20;
  const topY = 52;
  const bottomY = 244;
  const bars = [10, 16, 22, 14, 24, 18, 26, 15];
  const screenBars = bars.map((h, i) => `<rect x="${(7 + i * 4.1).toFixed(1)}" y="${66 - h}" width="2.4" height="${h}" rx="1"/>`).join("");
  return `<svg viewBox="0 0 260 296" role="img" aria-label="AmpliFi Alien router">
    <defs>
      <linearGradient id="alien-body" x1="0" y1="0" x2="1" y2="0">
        <stop offset="0" stop-color="#2b3d33"/>
        <stop offset="0.18" stop-color="#48624f"/>
        <stop offset="0.46" stop-color="#3a5143"/>
        <stop offset="0.78" stop-color="#2b3d33"/>
        <stop offset="1" stop-color="#1a2620"/>
      </linearGradient>
      <linearGradient id="alien-top" x1="0" y1="0" x2="0.8" y2="1">
        <stop offset="0" stop-color="#4c6756"/>
        <stop offset="1" stop-color="#2c4035"/>
      </linearGradient>
      <linearGradient id="alien-screen" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0" stop-color="#0a110e"/>
        <stop offset="1" stop-color="#15231c"/>
      </linearGradient>
    </defs>
    <ellipse cx="130" cy="274" rx="82" ry="7" fill="#0b110e" opacity="0.65"/>
    <path d="M65 245 A 65 20 0 0 0 195 245 L195 253 A 61 19 0 0 1 65 253 Z" fill="#18241e" stroke="#2c3e34" stroke-width="1"/>
    <path d="M66 52 L66 244 A 64 20 0 0 0 194 244 L194 52 Z" fill="url(#alien-body)" stroke="#4f6c5a" stroke-width="1.3" stroke-linejoin="round"/>
    <path d="M65 244 A 65 20 0 0 0 195 244" fill="none" stroke="#6fe39a" stroke-width="10" stroke-linecap="round" opacity="0.16"/>
    <path d="M65 244 A 65 20 0 0 0 195 244" fill="none" stroke="#6fe39a" stroke-width="4.8" stroke-linecap="round"/>
    <path d="M83 74 L83 228" fill="none" stroke="#5d7b68" stroke-width="1.4" opacity="0.3"/>
    <ellipse cx="130" cy="52" rx="64" ry="20" fill="url(#alien-top)" stroke="#6b8975" stroke-width="1.3"/>
    <ellipse cx="130" cy="52" rx="57" ry="17.6" fill="none" stroke="#4a6453" stroke-width="0.9"/>
    <ellipse cx="130" cy="52" rx="44" ry="13.4" fill="none" stroke="#3e5647" stroke-width="0.7"/>
    <g transform="matrix(0.94 0.22 0 1 82 91)">
      <rect x="0" y="0" width="40" height="116" rx="20" fill="url(#alien-screen)" stroke="#2a3f34" stroke-width="1.3"/>
      <circle cx="9" cy="16" r="2.2" fill="#6fe39a"/>
      <rect x="15" y="14.6" width="17" height="2.2" rx="1" fill="#66796e"/>
      <rect x="8" y="26" width="24" height="2.2" rx="1" fill="#3a4b41"/>
      <g fill="#6fe39a">${screenBars}</g>
      <line x1="7" y1="67" x2="37" y2="67" stroke="#2c3f35" stroke-width="0.9"/>
      <rect x="7" y="76" width="16" height="2.2" rx="1" fill="#52655a"/>
      <rect x="7" y="86" width="23" height="2.2" rx="1" fill="#37483e"/>
      <rect x="7" y="96" width="19" height="2.2" rx="1" fill="#37483e"/>
      <circle cx="20" cy="107" r="2.6" fill="none" stroke="#52655a" stroke-width="0.9"/>
    </g>
  </svg>`;
}

/* -------------------------------------------------------------- workspace UI */
function taskLine() {
  if (!S.busy) return "";
  if (S.task && S.task.message && (S.task.phase === "verify" || S.task.phase === "post-install")) {
    return `<div class="task-line" id="task-line"><span class="spinner" aria-hidden="true"></span><span>${esc(S.task.message)}</span></div>`;
  }
  const names = {
    root: "Preparing root access on stock 4.0.8",
    backup: "Saving the configuration backup",
    install: "Writing OpenWrt to the new UBI volumes",
    restore: "Swapping the slots back to stock 4.0.8",
    "post-install": "Applying extras and settings",
  };
  const label = names[S.task && S.task.name] || "Working";
  return `<div class="task-line" id="task-line"><span class="spinner" aria-hidden="true"></span><span>${esc(label)}. Watch the activity log.</span></div>`;
}

function errorBox(message) {
  if (!message) return "";
  return `<div class="status-box failed" role="alert">
    <span class="status-icon">${ICON.alert}</span>
    <div><p class="status-title">Could not complete this step</p><p>${esc(message)}</p></div>
  </div>`;
}

function hostNetworkWarning() {
  const h = S && S.host_network;
  if (!h || !h.static_ip) return "";
  const iface = h.interface ? ` (${h.interface})` : "";
  const address = h.ipv4 ? ` ${h.ipv4}` : "";
  return `<div class="callout danger" role="alert"><strong>Static IP address on this computer.</strong> The active network adapter${esc(iface)} uses a manual address${esc(address)}. Stock 4.0.8 and OpenWrt use different subnets (192.168.170.1 and 192.168.1.1). After the reboot this computer can lose the connection to the router and the Internet. Set the adapter to automatic (DHCP) before you install or restore. If you must keep a static address, add one in the new subnet after the change.</div>`;
}

function stepError(taskName) {
  if (actionError) return actionError;
  if (S.task && S.task.state === "failed" && S.task.name === taskName) {
    return S.task.error || "";
  }
  return "";
}

function renderWorkspace() {
  if (!S) {
    workspace.innerHTML = "";
    return;
  }
  const renderers = {
    overview: renderOverview,
    connect: renderConnect,
    root: renderRoot,
    prepare: renderPrepare,
    extras: renderExtras,
    setup: renderSetup,
    install: renderInstall,
    restore: renderRestore,
    finish: renderFinish,
  };
  const renderer = renderers[currentStep] || renderOverview;
  workspace.innerHTML = `<div class="workspace-inner">${renderer()}</div>`;
  syncButtons();
}

function renderOverview() {
  const isInstall = drafts.mode === "install";
  return `
    <h1>OpenWrt for the AmpliFi Alien</h1>
    <p class="lede">Install OpenWrt on an AFi-ALN-R from stock 4.0.8 without opening the router. The stock firmware stays in flash as a fallback.</p>
    ${hostNetworkWarning()}

    <fieldset class="mode-picker">
      <legend>Choose a task</legend>
      <label class="mode-card">
        <input type="radio" name="mode" data-draft="mode" value="install" ${isInstall ? "checked" : ""}>
        <span class="mode-card-body">
          <span class="mode-title">${ICON.download} Install OpenWrt</span>
          <span class="mode-desc">Create new UBI slots, write OpenWrt and keep stock 4.0.8 for rollback.</span>
        </span>
      </label>
      <label class="mode-card">
        <input type="radio" name="mode" data-draft="mode" value="restore" ${!isInstall ? "checked" : ""}>
        <span class="mode-card-body">
          <span class="mode-title">${ICON.restore} Restore stock 4.0.8</span>
          <span class="mode-desc">Swap the slots back from OpenWrt to the stock volumes already in flash.</span>
        </span>
      </label>
    </fieldset>

    <h2>Before you start</h2>
    <ul class="checks">
      <li>${ICON.check}<span>${isInstall ? "A Ubiquiti AmpliFi Alien Router, model AFi-ALN-R, on stock firmware 4.0.8." : "A Ubiquiti AmpliFi Alien Router, model AFi-ALN-R, already running OpenWrt with the stock slots in flash."}</span></li>
      <li>${ICON.check}<span>${isInstall ? "A computer on a LAN port and the router admin password. This is not the Wi-Fi password." : "A computer on a LAN port and the OpenWrt root password you set after install."}</span></li>
      <li>${ICON.check}<span>${isInstall ? "Ethernet only for the install. Wi-Fi drops during the router reboot." : "The stock firmware does not need to be reinstalled. The installer swaps the saved slots."}</span></li>
      <li>${ICON.check}<span>Keep the router powered during writes. Do not unplug it until it boots again.</span></li>
    </ul>

    <div class="callout"><strong>Community preview.</strong> This is not an official OpenWrt release. Read the install guide in <span class="mono">docs/install-openwrt.md</span> and keep a backup before you write to flash.</div>
    ${errorBox(actionError)}
    <div class="actions">
      <button class="btn btn-primary" type="button" data-action="mode-continue">${isInstall ? "Continue with install" : "Continue with restore"}</button>
    </div>`;
}

function renderConnect() {
  const c = S.connection;
  const restore = S.mode === "restore";
  const passwordLabel = restore ? "OpenWrt root password" : "Admin password";
  const connected = c.checked && c.connected;
  const canContinue = connected && c.compatible && (restore ? (c.platform === "openwrt" && c.is_root) : true);
  const detectedOpenWrt = connected && !restore && c.platform === "openwrt";
  const detectedStock = connected && restore && c.platform === "stock";
  const switchTarget = detectedOpenWrt ? "restore" : (detectedStock ? "install" : "");
  const switchLabel = detectedOpenWrt ? "Switch to Restore stock 4.0.8" : "Switch to Install OpenWrt";
  let result = "";
  if (connected) {
    const sshText = c.ssh_ready
      ? (c.is_root ? `Root SSH ready (${c.ssh_user || "root"})` : "SSH ready, not root")
      : "Port 22 closed. The root step opens it.";
    const warnings = (c.warnings || []).map((w) => `<p class="helper">${esc(w)}</p>`).join("");
    result = `<div class="status-box success" aria-label="Connection result">
      <span class="status-icon">${ICON.check}</span>
      <div class="min0">
        <p class="status-title">${esc(c.distro || "Router found")}</p>
        <dl class="kv mt-10">
          <dt>Model</dt><dd>${esc(c.model || "Pending root check")}</dd>
          <dt>Firmware</dt><dd>${esc(c.firmware || "—")}</dd>
          <dt>Computer access</dt><dd>${esc(sshText)}</dd>
          <dt>Free in /tmp</dt><dd>${c.tmp_free_kb ? esc(fmtBytes(c.tmp_free_kb * 1024)) : "Not checked"}</dd>
        </dl>
        ${warnings}
      </div>
    </div>`;
  }
  const suggestion = detectedOpenWrt
    ? `<div class="callout info"><strong>OpenWrt detected.</strong> This router already runs OpenWrt. Stock firmware is not required for restore: the installer swaps the slots back to the stock volumes kept in flash.</div>`
    : (detectedStock ? `<div class="callout info"><strong>Stock 4.0.8 detected.</strong> There is nothing to restore. Switch to Install OpenWrt to write OpenWrt to new slots.</div>` : "");
  return `
    <h1>Connect to the router</h1>
    <p class="lede">Use a LAN port. ${restore ? "Sign in to OpenWrt with the root password you set after install. Stock firmware is not required for restore." : "The installer checks stock 4.0.8 and finds out whether root SSH is already open. If OpenWrt is already running, it offers Restore stock 4.0.8."}</p>
    ${hostNetworkWarning()}
    <div class="panel">
      <div class="field-row">
        <div class="field">
          <label class="label" for="host">Router IP</label>
          <input class="input" id="host" type="text" inputmode="decimal" autocomplete="off" spellcheck="false" data-draft="host" value="${esc(drafts.host)}">
        </div>
        <div class="field">
          <label class="label" for="pc-ip">Computer LAN IP</label>
          <input class="input" id="pc-ip" type="text" inputmode="decimal" autocomplete="off" spellcheck="false" data-draft="pc_ip" value="${esc(drafts.pc_ip)}" placeholder="Detected automatically">
          <p class="helper">Used only for the stock root step. Found automatically on Connect; change it if needed.</p>
        </div>
      </div>
      <div class="field">
        <label class="label" for="password">${passwordLabel}</label>
        <input class="input" id="password" type="password" autocomplete="off" data-draft="password" value="${esc(drafts.password)}" placeholder="${S.demo ? "Not needed in demo mode" : ""}">
        ${restore
          ? `<p class="helper">Use the OpenWrt root password you set after the install. It is not the Wi-Fi password.</p>
             <p class="helper">If you forgot it, hold the reset button on the router for about 10 seconds while the router is on, then release it. OpenWrt returns to default settings and the root password is empty again. The stock slots stay in flash. Do not hold it for 30 seconds or more: the router then enters recovery mode.</p>`
          : `<p class="helper">Use the router admin password: the password you created in the AmpliFi setup for the router web interface or the Android app. You can also change it there later. It is not the Wi-Fi password.</p>
             <p class="helper">Stock 4.0.8 has no default admin password. If you forgot it, hold the reset button on the router for about 10 seconds while the router is on, then release it. The router starts the first-time setup at <span class="mono">192.168.170.1</span> and asks you to create a new admin password. This erases the stock settings, including the Wi-Fi name and password. Do not hold it for 30 seconds or more: the router then enters recovery mode.</p>`}
        <p class="helper">Kept in memory for this session. Never saved to disk or included in logs.</p>
      </div>
      ${result}
      ${suggestion}
      ${errorBox(actionError || ((c.checked && c.error && !c.connected) ? c.error : ""))}
      ${taskLine()}
      <div class="actions">
        ${switchTarget ? `<button class="btn btn-primary" type="button" data-action="switch-mode" data-mode="${switchTarget}" ${S.busy || localBusy ? "disabled" : ""}>${switchLabel}</button>` : ""}
        <button class="btn ${switchTarget || canContinue ? "btn-secondary" : "btn-primary"}" type="button" data-action="probe" ${S.busy || localBusy ? "disabled" : ""}>${ICON.shield} Connect and check</button>
        ${switchTarget ? "" : `<button class="btn ${canContinue ? "btn-primary" : "btn-secondary"}" type="button" data-action="goto" data-target="${restore ? "restore" : "root"}" ${canContinue && !S.busy ? "" : "disabled"}>${restore ? "Continue" : "Continue to root access"}</button>`}
      </div>
      <div id="connect-spinner">${localBusy ? '<div class="task-line"><span class="spinner"></span><span>Checking the router.</span></div>' : ""}</div>
    </div>
    ${S.mode === "restore" ? `<p class="small">Restore mode needs OpenWrt running on the router. Stock volumes kernel_stock and rootfs_stock must exist.</p>` : ""}`;
}

function renderRoot() {
  const done = S.root.done && S.connection.is_root;
  const deps = S.meta.dependencies || [];
  const depList = S.demo
    ? `<div class="callout info">Demo mode skips computer tools and does not run the root method.</div>`
    : `<ul class="checks">${deps.map((d) => `<li data-ok="${d.ok}">${d.ok ? ICON.check : ICON.alert}<span>${esc(d.label)} ${d.ok ? "ready" : "missing"}. ${esc(d.detail)}</span></li>`).join("")}</ul>`;
  if (done) {
    return `
      <h1>Root access is ready</h1>
      <p class="lede">SSH is open on the router as a root user. The next step saves a configuration backup and verifies the OpenWrt image.</p>
      <div class="status-box">
        <span class="status-icon">${ICON.check}</span>
        <div>
          <p class="status-title">Stock 4.0.8 reported AFi-ALN-R</p>
          <p class="small">User ${esc(S.connection.ssh_user || "ubnt")} at ${esc(S.connection.host)}. The root method is temporary; the installer restores the stock update URL.</p>
        </div>
      </div>
      ${errorBox(stepError("root"))}
      <div class="actions">
        <button class="btn btn-primary" type="button" data-action="goto" data-target="prepare">Continue to backup</button>
      </div>`;
  }
  return `
    <h1>Get root access on stock 4.0.8</h1>
    <p class="lede">Stock 4.0.8 does not expose root SSH. The installer uses the local method from amplifi-alien-root: it changes the update URL through the admin service, triggers a root script on the router and opens SSH for user ubnt (UID 0).</p>
    <div class="panel">
      <h2>Requirements on this computer</h2>
      ${depList}
      ${!S.demo && S.meta.platform === "Windows" ? `<div class="callout info"><strong>Windows may ask for permission.</strong> If a security or firewall window appears for iperf3, choose Allow (or More info, then Run anyway). The root step needs iperf3 to read files from the router.</div>` : ""}
      <p class="helper">The router admin password from Connect is used. The computer LAN IP is ${esc(S.connection.pc_ip || drafts.pc_ip)}; change it on Connect if needed.</p>
      <label class="check-line" for="consent">
        <input id="consent" type="checkbox" data-draft="consent" ${drafts.consent ? "checked" : ""} ${S.busy ? "disabled" : ""}>
        <span>I own this router and allow a temporary root method on stock 4.0.8.</span>
      </label>
      <div class="callout"><strong>What changes on the router.</strong> The payload writes the SSH flag in prst/misc and edits /etc/config/dhcp in RAM. SSH stays enabled until you clear the flag or reset stock. Nothing is written to NAND in this step.</div>
      ${errorBox(stepError("root"))}
      ${taskLine()}
      <div class="actions">
        <button class="btn btn-primary" type="button" data-action="root" id="root-btn" ${S.busy || localBusy ? "disabled" : ""}>Get root access</button>
        <button class="btn btn-secondary" type="button" data-action="goto" data-target="connect">Back to Connect</button>
      </div>
    </div>`;
}

function renderPrepare() {
  const b = S.backup;
  const img = S.image;
  let backupResult = "";
  if (b.done) {
    const files = (b.files || []).map((f) => `<div class="fact"><dt>${esc(f.name)}</dt><dd>${esc(fmtBytes(f.bytes))} ${f.sha256 === "simulated" ? "(simulated)" : shortHash(f.sha256, 10)}</dd></div>`).join("");
    backupResult = `<div class="status-box">
      <span class="status-icon">${ICON.check}</span>
      <div class="min0">
        <p class="status-title">Backup saved${b.simulated ? " (simulated)" : ""}</p>
        <p class="small mono path-line">${esc(b.path)}</p>
        <div class="facts-mini">${files}</div>
      </div>
    </div>`;
  }
  let imageBody = "";
  if (img.ready) {
    imageBody = `<div class="status-box">
      <span class="status-icon">${ICON.check}</span>
      <div class="min0">
        <p class="status-title">Image verified${S.demo ? " (simulated)" : ""}</p>
        <dl class="kv mt-10">
          <dt>Release</dt><dd>${esc(img.release ? img.release.version : "")}</dd>
          <dt>Kernel</dt><dd>${esc(img.release ? img.release.kernel : "")}</dd>
          <dt>File</dt><dd class="mono">${esc(img.filename || "")}</dd>
          <dt>SHA-256</dt><dd class="mono">${esc(img.sha256 || "")}</dd>
        </dl>
      </div>
    </div>`;
  } else {
    imageBody = `<p class="helper mb-12">No verified image is loaded. Choose the sysupgrade file for this release.</p>
      <div class="upload-row">
        <input id="image-file" type="file" accept=".bin,.tar,application/octet-stream" data-draft="image_file" ${S.busy ? "disabled" : ""}>
        <button class="btn btn-secondary" type="button" data-action="upload" id="upload-btn" ${S.busy || localBusy ? "disabled" : ""}>Upload and verify</button>
      </div>`;
  }
  const canContinue = b.done && img.ready;
  return `
    <h1>Back up and verify the image</h1>
    <p class="lede">Save the router configuration first. Then make sure the image matches the exact release and hashes in the installer manifest.</p>
    <div class="panel">
      <div class="panel-head"><h2>Configuration backup</h2><span class="panel-step">cfg and cfg2</span></div>
      <div class="field">
        <label class="label" for="backup-path">Backup folder</label>
        <input class="input mono" id="backup-path" type="text" spellcheck="false" data-draft="backup_path" value="${esc(drafts.backup_path)}" ${S.busy || b.done ? "disabled" : ""}>
        <p class="helper">Private. It contains Wi-Fi keys and router settings. Do not share it or commit it.</p>
      </div>
      ${backupResult}
      ${!b.done ? `<div class="actions mt-8"><button class="btn btn-primary" type="button" data-action="backup" ${S.busy ? "disabled" : ""}>Save backup</button></div>` : ""}
    </div>
    <div class="panel">
      <div class="panel-head"><h2>OpenWrt image</h2><span class="panel-step">${esc(S.meta.release.name)}</span></div>
      ${imageBody}
      ${img.error ? `<p class="field-error">${esc(img.error)}</p>` : ""}
      <p class="helper">${esc(S.meta.release.notes)}</p>
    </div>
    ${errorBox(stepError("backup"))}
    ${taskLine()}
    <div class="actions">
      <button class="btn btn-primary" type="button" data-action="goto" data-target="extras" ${canContinue && !S.busy ? "" : "disabled"}>Continue to extras</button>
      <button class="btn btn-secondary" type="button" data-action="goto" data-target="root">Back to Root access</button>
    </div>`;
}

function defaultExtras() {
  const options = (S && S.extras && S.extras.options) || [];
  return options.filter((o) => o.status === "included" || (o.default && o.status === "installable")).map((o) => o.id);
}

function chosenExtras() {
  if (drafts.extras !== null) return drafts.extras;
  if (S && S.extras && S.extras.saved) return S.extras.selected || [];
  return defaultExtras();
}

function timeZoneList() {
  return Array.isArray(window.TIME_ZONES) ? window.TIME_ZONES : [];
}

function defaultTimeZone() {
  const zones = timeZoneList();
  let detected = "";
  try { detected = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch (_err) { /* ignore */ }
  if (detected && zones.includes(detected)) return detected;
  if (zones.includes("Etc/UTC")) return "Etc/UTC";
  if (zones.includes("Etc/GMT")) return "Etc/GMT";
  return zones[0] || "";
}

function timeZoneSelect(selected) {
  const zones = timeZoneList();
  if (!zones.includes(selected)) selected = defaultTimeZone();
  const groups = new Map();
  for (const zone of zones) {
    const slash = zone.indexOf("/");
    const group = slash > 0 ? zone.slice(0, slash) : "Other";
    if (!groups.has(group)) groups.set(group, []);
    groups.get(group).push(zone);
  }
  return Array.from(groups.entries()).map(([group, names]) =>
    `<optgroup label="${esc(group)}">${names.map((zone) => {
      const label = (group === "Other" ? zone : zone.slice(group.length + 1)).replace(/_/g, " ");
      return `<option value="${esc(zone)}" ${zone === selected ? "selected" : ""}>${esc(label)}</option>`;
    }).join("")}</optgroup>`
  ).join("");
}

function screenSettingsFields() {
  const unit = drafts.temp_unit === "f" ? "f" : "c";
  const night = drafts.night_mode === true;
  const dayBrightness = drafts.day_brightness === "" || drafts.day_brightness == null ? 100 : drafts.day_brightness;
  return `
    <div class="field-row">
      <div class="field">
        <label class="label" for="temp-unit">Screen temperature unit</label>
        <select class="input" id="temp-unit" data-draft="temp_unit">
          <option value="f" ${unit === "f" ? "selected" : ""}>Fahrenheit</option>
          <option value="c" ${unit === "c" ? "selected" : ""}>Celsius</option>
        </select>
      </div>
      <div class="field">
        <label class="label" for="timezone">Router time zone</label>
        <select class="input" id="timezone" data-draft="timezone">${timeZoneSelect(drafts.timezone)}</select>
      </div>
    </div>
    <p class="helper">The installer sets the router time zone after the reboot. The screen clock uses it. The temperature unit applies to the screen extras.</p>
    <div class="field mt-14">
      <label class="label" for="day-brightness">Screen brightness outside night hours (%)</label>
      <input class="input" id="day-brightness" type="number" min="0" max="100" step="1" data-draft="day_brightness" value="${esc(dayBrightness)}" ${S.busy ? "disabled" : ""}>
      <p class="helper">0 turns the backlight off and 100 is the maximum. Night hours always use 0. You can also change this value with the brightness slider on the screen.</p>
    </div>
    <label class="check-line mt-14" for="night-mode">
      <input id="night-mode" type="checkbox" data-draft="night_mode" ${night ? "checked" : ""} ${S.busy ? "disabled" : ""}>
      <span>Turn off the screen at night</span>
    </label>
    ${night ? `<div class="field-row mt-14">
      <div class="field">
        <label class="label" for="night-start">Screen off at</label>
        <input class="input" id="night-start" type="time" data-draft="night_start" value="${esc(drafts.night_start || "23:00")}" ${S.busy ? "disabled" : ""}>
      </div>
      <div class="field">
        <label class="label" for="night-end">Screen on at</label>
        <input class="input" id="night-end" type="time" data-draft="night_end" value="${esc(drafts.night_end || "07:00")}" ${S.busy ? "disabled" : ""}>
      </div>
    </div>
    <p class="helper">Uses the router local time. If the start time is later than the end time, the screen stays off overnight. This applies when the screen extras are selected.</p>` : ""}`;
}

function renderExtras() {
  const options = S.extras.options || [];
  const selected = new Set(chosenExtras());
  const rows = options.map((opt) => {
    if (opt.status === "included") {
      const removable = Array.isArray(opt.removable) ? opt.removable : [];
      return `<label class="extra-row" for="extra-${esc(opt.id)}">
        <input id="extra-${esc(opt.id)}" type="checkbox" data-draft="extra:${esc(opt.id)}" ${selected.has(opt.id) ? "checked" : ""} ${S.busy ? "disabled" : ""}>
        <span>
          <span class="extra-title">${esc(opt.label)} <span class="badge">In this image</span></span>
          <span class="extra-desc">${esc(opt.description)}</span>
          ${removable.length ? `<span class="extra-missing">Uncheck to remove after first boot: ${esc(removable.join(", "))}</span>` : ""}
        </span>
      </label>`;
    }
    if (opt.status === "needs-image") {
      return `<div class="extra-row">
        <span class="extra-icon off">${ICON.lock}</span>
        <div>
          <div class="extra-title">${esc(opt.label)} <span class="badge">Needs a custom image</span></div>
          <p class="extra-desc">${esc(opt.description)}</p>
        </div>
      </div>`;
    }
    return `<label class="extra-row" for="extra-${esc(opt.id)}">
      <input id="extra-${esc(opt.id)}" type="checkbox" data-draft="extra:${esc(opt.id)}" ${selected.has(opt.id) ? "checked" : ""} ${S.busy ? "disabled" : ""}>
      <span>
        <span class="extra-title">${esc(opt.label)} <span class="badge">After first boot</span></span>
        <span class="extra-desc">${esc(opt.description)}</span>
        <span class="extra-missing">Adds: ${esc(opt.missing.join(", "))}</span>
      </span>
    </label>`;
  }).join("");
  return `
    <h1>Choose extras</h1>
    <p class="lede">Extras already in the image are checked; uncheck one to remove it after the first boot. Other selected extras are installed after the reboot.</p>
    <div class="panel">
      <div class="extra-list">${rows}</div>
    </div>
    <p class="small">Extras installed with apk live in the overlay and are lost on sysupgrade. Unchecked image packages are removed with apk after the first boot; a sysupgrade to a new image restores them. Continue to Settings to choose the screen unit, time zone, root password and Wi-Fi.</p>
    ${errorBox(actionError)}
    <div class="actions">
      <button class="btn btn-primary" type="button" data-action="extras-save" ${S.busy ? "disabled" : ""}>Save extras and continue</button>
      <button class="btn btn-secondary" type="button" data-action="goto" data-target="prepare">Back to Backup and image</button>
    </div>`;
}

function detectCountry() {
  try {
    const lang = (navigator.languages && navigator.languages[0]) || navigator.language || "";
    const match = String(lang).match(/-([A-Za-z]{2})$/);
    if (match) return match[1].toUpperCase();
  } catch (_err) { /* ignore */ }
  return "";
}

function resetSetupDrafts() {
  drafts.temp_unit = "c";
  drafts.day_brightness = 100;
  drafts.night_mode = false;
  drafts.night_start = "23:00";
  drafts.night_end = "07:00";
  drafts.timezone = defaultTimeZone();
  drafts.root_password = "";
  drafts.root_password_confirm = "";
  drafts.wifi_enable = true;
  drafts.wifi_band_mode = "combined";
  drafts.wifi_ssid = "";
  drafts.wifi_ssid_5g = "";
  drafts.wifi_ssid_24g = "";
  drafts.wifi_security = "sae-mixed";
  drafts.wifi_key = "";
  drafts.wifi_country = detectCountry();
}

function securityLabel(value) {
  if (value === "sae") return "WPA3 only";
  if (value === "psk2") return "WPA2 only";
  return "WPA2 + WPA3 mixed";
}

function setupSummary() {
  const st = S.setup || {};
  if (!st.saved) return "Not saved yet";
  const items = [];
  items.push(`Screen: ${st.temp_unit === "f" ? "Fahrenheit" : "Celsius"}`);
  items.push(`Day brightness: ${st.day_brightness == null ? 100 : st.day_brightness}%`);
  if (st.night_mode) items.push(`Screen off at night: ${st.night_start || "23:00"} to ${st.night_end || "07:00"}`);
  items.push(`Time zone: ${st.timezone || "router default"}`);
  items.push("Root password: set");
  if (st.wifi_enable) {
    const country = st.wifi_country ? `, ${st.wifi_country}` : "";
    if (st.wifi_band_mode === "separate") {
      items.push(`Wi-Fi: ${st.wifi_ssid_24g} (2.4 GHz) and ${st.wifi_ssid_5g} (5 GHz), ${securityLabel(st.wifi_security)}${country}`);
    } else {
      items.push(`Wi-Fi: ${st.wifi_ssid} (2.4 + 5 GHz), ${securityLabel(st.wifi_security)}${country}`);
    }
  } else {
    items.push("Wi-Fi: off");
  }
  return items.join(" · ");
}

function renderSetup() {
  const st = S.setup || {};
  const bandMode = drafts.wifi_band_mode === "separate" ? "separate" : "combined";
  const security = ["sae-mixed", "sae", "psk2"].includes(drafts.wifi_security) ? drafts.wifi_security : "sae-mixed";
  const wifiEnabled = drafts.wifi_enable !== false;
  const savedPw = Boolean(st.saved && st.has_root_password);
  const savedKey = Boolean(st.saved && st.has_wifi_key);
  const ssidFields = bandMode === "separate"
    ? `<div class="field-row">
        <div class="field">
          <label class="label" for="wifi-ssid-24g">2.4 GHz Wi-Fi name</label>
          <input class="input" id="wifi-ssid-24g" type="text" maxlength="32" data-draft="wifi_ssid_24g" value="${esc(drafts.wifi_ssid_24g)}" placeholder="My Wi-Fi 2.4 GHz" ${S.busy ? "disabled" : ""}>
        </div>
        <div class="field">
          <label class="label" for="wifi-ssid-5g">5 GHz Wi-Fi name</label>
          <input class="input" id="wifi-ssid-5g" type="text" maxlength="32" data-draft="wifi_ssid_5g" value="${esc(drafts.wifi_ssid_5g)}" placeholder="My Wi-Fi 5 GHz" ${S.busy ? "disabled" : ""}>
        </div>
      </div>`
    : `<div class="field">
        <label class="label" for="wifi-ssid">Wi-Fi name</label>
        <input class="input" id="wifi-ssid" type="text" maxlength="32" data-draft="wifi_ssid" value="${esc(drafts.wifi_ssid)}" placeholder="My Wi-Fi" ${S.busy ? "disabled" : ""}>
      </div>`;
  return `
    <h1>Router settings</h1>
    <p class="lede">These settings are applied automatically after OpenWrt starts. You do not need to open LuCI after the install.</p>
    <div class="panel">
      <div class="panel-head"><h2>Screen and clock</h2><span class="panel-step">After first boot</span></div>
      ${screenSettingsFields()}
    </div>
    <div class="panel section-gap">
      <div class="panel-head"><h2>Router access</h2><span class="panel-step">After first boot</span></div>
      <div class="field-row">
        <div class="field">
          <label class="label" for="setup-root-password">OpenWrt root password</label>
          <input class="input" id="setup-root-password" type="password" autocomplete="new-password" data-draft="root_password" value="${esc(drafts.root_password)}" placeholder="${savedPw ? "Saved. Leave blank to keep it." : "At least 8 characters"}" ${S.busy ? "disabled" : ""}>
        </div>
        <div class="field">
          <label class="label" for="setup-root-password-confirm">Confirm root password</label>
          <input class="input" id="setup-root-password-confirm" type="password" autocomplete="new-password" data-draft="root_password_confirm" value="${esc(drafts.root_password_confirm)}" placeholder="${savedPw ? "Repeat the new password" : "Repeat the password"}" ${S.busy ? "disabled" : ""}>
        </div>
      </div>
      <p class="helper">The installer sets this password through LuCI at <span class="mono">http://192.168.1.1</span> after the reboot. Use it for LuCI and SSH as <span class="mono">root</span>.</p>
      <div class="callout"><strong>If you forget the root password:</strong> hold the reset button on the router for at least 5 seconds while the router is on, then release it. OpenWrt erases the configuration (Wi-Fi, root password and these settings) and returns to defaults with an empty root password. Stock 4.0.8 stays in flash and is not touched.</div>
    </div>
    <div class="panel section-gap">
      <div class="panel-head"><h2>Wi-Fi</h2><span class="panel-step">After first boot</span></div>
      <label class="check-line" for="wifi-enable">
        <input id="wifi-enable" type="checkbox" data-draft="wifi_enable" ${wifiEnabled ? "checked" : ""} ${S.busy ? "disabled" : ""}>
        <span>Set up Wi-Fi after the install</span>
      </label>
      ${wifiEnabled ? `
      <div class="field-row mt-14">
        <div class="field">
          <label class="label" for="wifi-band-mode">Wi-Fi bands</label>
          <select class="input" id="wifi-band-mode" data-draft="wifi_band_mode" ${S.busy ? "disabled" : ""}>
            <option value="combined" ${bandMode === "combined" ? "selected" : ""}>One name for 2.4 and 5 GHz</option>
            <option value="separate" ${bandMode === "separate" ? "selected" : ""}>Separate names for 2.4 and 5 GHz</option>
          </select>
        </div>
        <div class="field">
          <label class="label" for="wifi-security">Wi-Fi security</label>
          <select class="input" id="wifi-security" data-draft="wifi_security" ${S.busy ? "disabled" : ""}>
            <option value="sae-mixed" ${security === "sae-mixed" ? "selected" : ""}>WPA2 + WPA3 mixed (recommended)</option>
            <option value="sae" ${security === "sae" ? "selected" : ""}>WPA3 only</option>
            <option value="psk2" ${security === "psk2" ? "selected" : ""}>WPA2 only (older devices)</option>
          </select>
        </div>
      </div>
      <p class="helper">WPA2 + WPA3 mixed works with old and new devices. WPA3 only is stronger, but older devices may not connect. WPA2 only is for older devices.</p>
      ${ssidFields}
      <div class="field mt-14">
        <label class="label" for="wifi-key">Wi-Fi password</label>
        <input class="input" id="wifi-key" type="password" autocomplete="new-password" data-draft="wifi_key" value="${esc(drafts.wifi_key)}" placeholder="${savedKey ? "Saved. Leave blank to keep it." : "8 to 63 characters"}" ${S.busy ? "disabled" : ""}>
      </div>
      <div class="field mt-14">
        <label class="label" for="wifi-country">Wi-Fi country code (optional)</label>
        <input class="input mono" id="wifi-country" type="text" maxlength="2" data-draft="wifi_country" value="${esc(drafts.wifi_country)}" placeholder="MX" ${S.busy ? "disabled" : ""}>
        <p class="helper">Two letters, for example MX or US. It sets the channels and transmit power that your country allows. Leave empty to keep the router default.</p>
      </div>
      <p class="helper">5 GHz uses the main 5 GHz radio (HE80). The second 5 GHz radio (QCA9984) stays off.</p>
      ` : `<p class="helper">Wi-Fi access points stay off. You can configure them later in LuCI.</p>`}
    </div>
    ${errorBox(actionError)}
    <div class="actions">
      <button class="btn btn-primary" type="button" data-action="setup-save" ${S.busy ? "disabled" : ""}>Save settings and continue</button>
      <button class="btn btn-secondary" type="button" data-action="goto" data-target="extras" ${S.busy ? "disabled" : ""}>Back to Extras</button>
    </div>`;
}

function selectedExtraLabels() {
  const options = S.extras.options || [];
  const selected = S.extras.selected || [];
  const labels = selected.map((id) => options.find((o) => o.id === id)).filter((o) => o && o.status === "installable").map((o) => o.label);
  return labels.length ? labels.join(", ") : "None after first boot";
}

function removedExtraLabels() {
  const options = S.extras.options || [];
  const selected = new Set(S.extras.selected || []);
  return options.filter((o) => o.status === "included" && !selected.has(o.id)).map((o) => o.label);
}

function renderInstall() {
  const img = S.image;
  return `
    <h1>Review and install</h1>
    <p class="lede">Check the details below. The installer writes OpenWrt to new UBI volumes, verifies both hashes, then renames the slots so the next boot uses OpenWrt. After the reboot it applies your extras and settings automatically.</p>
    ${hostNetworkWarning()}
    <div class="panel">
      <dl class="kv">
        <dt>Router</dt><dd>${esc(S.connection.host)} (stock 4.0.8, ${esc(S.connection.model || "AFi-ALN-R")})</dd>
        <dt>Image</dt><dd>${esc(img.filename || "")}<br><span class="mono">${esc(shortHash(img.sha256, 20))}</span></dd>
        <dt>Backup</dt><dd class="mono">${esc(S.backup.path || "—")}</dd>
        <dt>Extras after boot</dt><dd>${esc(selectedExtraLabels())}</dd>
        <dt>Removed from image</dt><dd>${esc(removedExtraLabels().join(", ") || "None")}</dd>
        <dt>Settings after boot</dt><dd>${esc(setupSummary())}</dd>
      </dl>
    </div>
    <h2>What the installer does</h2>
    <ol class="checks ordered-checks">
      <li>Cuts <span class="mono">kernel</span> and <span class="mono">root</span> from the verified sysupgrade tar and uploads both to RAM.</li>
      <li>Creates <span class="mono">kernel_ow</span>, <span class="mono">rootfs_ow</span> and <span class="mono">rootfs_data</span>, writes them and checks the hashes read back from flash.</li>
      <li>Renames the slots, keeping stock as <span class="mono">kernel_stock</span> and <span class="mono">rootfs_stock</span>, then reboots.</li>
      <li>After the reboot, sets the root password through LuCI, installs the selected extras, removes unchecked image extras, and applies the time zone, screen unit and night schedule, Wi-Fi and country code.</li>
    </ol>
    <div class="callout danger"><strong>Do not cut power during the write.</strong> A power loss or a failed slot rename can leave the router unbootable. Stock stays in flash for rollback, but recovery may need Ethernet and, in some cases, UART.</div>
    <div class="field mt-18">
      <label class="label" for="confirm-install">Type INSTALL to enable the button</label>
      <input class="input mono" id="confirm-install" type="text" autocomplete="off" spellcheck="false" data-draft="confirm" value="${esc(drafts.confirm)}" placeholder="INSTALL" ${S.busy ? "disabled" : ""}>
    </div>
    ${errorBox(stepError("install"))}
    ${taskLine()}
    <div class="actions">
      <button class="btn btn-primary" type="button" data-action="install-request" id="install-btn" ${S.busy || localBusy || drafts.confirm.trim() !== "INSTALL" ? "disabled" : ""}>Write OpenWrt and reboot</button>
      <button class="btn btn-secondary" type="button" data-action="goto" data-target="setup" ${S.busy ? "disabled" : ""}>Back to Settings</button>
    </div>`;
}

function renderRestore() {
  const names = (S.connection.volumes || []).map((v) => v.name);
  const hasStock = names.includes("kernel_stock") && names.includes("rootfs_stock");
  return `
    <h1>Restore stock 4.0.8</h1>
    <p class="lede">Swap the active OpenWrt slots with the stock volumes kept in flash. The stock configuration in cfg and cfg2 returns as it was before the install.</p>
    ${hostNetworkWarning()}
    <div class="panel">
      <dl class="kv">
        <dt>Router</dt><dd>${esc(S.connection.host)}</dd>
        <dt>Active now</dt><dd>${esc(S.connection.distro || "OpenWrt")}</dd>
        <dt>Stock slots</dt><dd>${hasStock ? "kernel_stock and rootfs_stock found" : "Not found in the volume list"}</dd>
      </dl>
    </div>
    <div class="callout"><strong>OpenWrt stays in flash.</strong> The swap keeps OpenWrt as kernel_ow/rootfs_ow and its overlay in rootfs_data. Do not remove them if you may return to OpenWrt.</div>
    <div class="field mt-18">
      <label class="label" for="confirm-restore">Type RESTORE to enable the button</label>
      <input class="input mono" id="confirm-restore" type="text" autocomplete="off" spellcheck="false" data-draft="confirm" value="${esc(drafts.confirm)}" placeholder="RESTORE" ${S.busy ? "disabled" : ""}>
    </div>
    ${errorBox(stepError("restore"))}
    ${taskLine()}
    <div class="actions">
      <button class="btn btn-primary" type="button" data-action="restore-request" id="restore-btn" ${S.busy || localBusy || drafts.confirm.trim() !== "RESTORE" ? "disabled" : ""}>Restore stock and reboot</button>
      <button class="btn btn-secondary" type="button" data-action="goto" data-target="connect" ${S.busy ? "disabled" : ""}>Back to Connect</button>
    </div>`;
}

function renderFinish() {
  if (S.mode === "restore") {
    const verified = S.restore.verified;
    const heading = verified === true ? "Stock 4.0.8 is back"
      : verified === false ? "Restore could not be confirmed"
      : S.busy ? "Waiting for stock 4.0.8" : "Stock 4.0.8 is starting";
    const lede = verified === true ? "The router answered as stock 4.0.8 after the reboot."
      : verified === false ? "The slots were swapped, but the router did not answer as stock 4.0.8 at 192.168.170.1 yet."
      : "The router is rebooting into stock firmware. This takes 1-2 minutes.";
    const resultBox = verified === true
      ? `<div class="status-box success" role="status"><span class="status-icon">${ICON.check}</span><div><p class="status-title">Restore successful</p><p>${esc(S.restore.verify_message || "")}</p></div></div>`
      : verified === false
      ? `<div class="status-box failed" role="alert"><span class="status-icon">${ICON.alert}</span><div><p class="status-title">Restore not confirmed</p><p>${esc(S.restore.verify_message || "")}</p></div></div>`
      : "";
    return `
      <h1>${heading}</h1>
      <p class="lede">${lede}</p>
      ${resultBox}
      ${taskLine()}
      <div class="panel">
        <h2>What to expect</h2>
        <ul class="checks">
          <li>${ICON.check}<span>Stock starts at <span class="mono">192.168.170.1</span> or the LAN IP you configured before.</span></li>
          <li>${ICON.check}<span>cfg and cfg2 are back as they were before OpenWrt. Wi-Fi and admin passwords are the stock ones.</span></li>
          <li>${ICON.check}<span>If you forgot the stock admin password, hold the reset button for about 10 seconds while the router is on, then release it. Stock starts the first-time setup again and asks for a new admin password. Wi-Fi settings return to default. Do not hold it for 30 seconds or more: the router then enters recovery mode.</span></li>
          <li>${ICON.check}<span>OpenWrt remains in kernel_ow and rootfs_ow. Keep them if you want to return.</span></li>
        </ul>
      </div>
      ${errorBox(actionError)}
      <div class="actions"><button class="btn btn-secondary" type="button" data-action="mode-restart">Start another task</button></div>`;
  }
  const st = S.setup || {};
  const applied = S.finish.applied || [];
  const postError = S.finish.post_error || "";
  const afterBootLabels = selectedExtraLabels();
  const removedLabels = removedExtraLabels();
  const selectedNote = (afterBootLabels === "None after first boot"
    ? "No extras were selected for after first boot."
    : `Selected for after first boot: ${afterBootLabels}.`)
    + (removedLabels.length ? ` Removed from image: ${removedLabels.join(", ")}.` : "");
  const verified = S.install.verified;
  const installBox = S.demo ? "" : verified === true
    ? `<div class="status-box success" role="status"><span class="status-icon">${ICON.check}</span><div><p class="status-title">Install successful</p><p>${esc(S.install.verify_message || "")}</p></div></div>`
    : verified === false
    ? `<div class="status-box failed" role="alert"><span class="status-icon">${ICON.alert}</span><div><p class="status-title">Install not confirmed</p><p>${esc(S.install.verify_message || "")}</p></div></div>`
    : "";
  const installHeading = S.demo ? "Installation simulated"
    : verified === true ? "OpenWrt is up"
    : verified === false ? "Install could not be confirmed"
    : "OpenWrt is installed";
  const installLede = S.demo ? "This was a demo. No router was changed."
    : verified === true ? "The router answered as OpenWrt after the reboot. OpenWrt runs at 192.168.1.1."
    : verified === false ? "The slots were swapped, but the router did not answer as OpenWrt at 192.168.1.1 yet."
    : "The router is rebooting. Wait 1-2 minutes, then connect a LAN port.";
  const appliedBox = applied.length
    ? `<div class="panel section-gap">
        <div class="panel-head"><h2>Setup applied</h2><span class="panel-step">After first boot</span></div>
        <ul class="checks">
          ${applied.map((item) => `<li>${ICON.check}<span>${esc(item)}</span></li>`).join("")}
        </ul>
      </div>` : "";
  const postPanel = postError
    ? `<div class="status-box failed section-gap" role="alert"><span class="status-icon">${ICON.alert}</span><div><p class="status-title">Extras and settings were not fully applied</p><p>${esc(postError)}</p><p class="small">Check that the router answers at 192.168.1.1, then use Apply setup again. You do not need to reinstall.</p></div></div>`
    : "";
  const wifiNote = st.wifi_enable
    ? (st.wifi_band_mode === "separate"
      ? `The Wi-Fi networks are <span class="mono">${esc(st.wifi_ssid_24g)}</span> (2.4 GHz) and <span class="mono">${esc(st.wifi_ssid_5g)}</span> (5 GHz).`
      : `The Wi-Fi network is <span class="mono">${esc(st.wifi_ssid)}</span> (2.4 and 5 GHz).`)
    : "Wi-Fi stays off until you configure it in LuCI.";
  const retryClass = postError || !applied.length ? "btn-primary" : "btn-secondary";
  return `
    <h1>${installHeading}</h1>
    <p class="lede">${installLede}</p>
    ${installBox}
    ${taskLine()}
    ${postPanel}
    ${appliedBox}
    <div class="panel section-gap">
      <h2>Next steps</h2>
      <ul class="checks">
        <li>${ICON.check}<span>Connect a computer to any LAN port and open <span class="mono">http://192.168.1.1</span>.</span></li>
        <li>${ICON.check}<span>${wifiNote} Join it with the Wi-Fi password you chose in Settings.</span></li>
        <li>${ICON.check}<span>Log in to LuCI or SSH as <span class="mono">root</span> with the password you chose in Settings.</span></li>
        <li>${ICON.check}<span><strong>If you forget the root password:</strong> hold the reset button for at least 5 seconds while the router is on, then release it. OpenWrt erases the configuration (Wi-Fi, root password and settings) and returns to defaults with an empty root password. Stock 4.0.8 stays in flash and is not touched.</span></li>
        <li>${ICON.check}<span>Stock 4.0.8 stays in flash as kernel_stock and rootfs_stock for rollback.</span></li>
      </ul>
      <p class="small mt-14">${esc(selectedNote)}</p>
    </div>
    ${errorBox(stepError("post-install"))}
    <div class="actions">
      <button class="btn ${retryClass}" type="button" data-action="post-install" ${S.busy ? "disabled" : ""}>Apply setup again</button>
      <button class="btn btn-secondary" type="button" data-action="mode-restart" ${S.busy ? "disabled" : ""}>Start another task</button>
    </div>`;
}

/* ---------------------------------------------------------------- actions */
workspace.addEventListener("input", (event) => {
  const type = event.target.type;
  if (type === "checkbox" || type === "radio" || type === "file") return;
  handleDraftEvent(event);
});
workspace.addEventListener("change", (event) => {
  const type = event.target.type;
  if (type !== "checkbox" && type !== "radio" && type !== "file") return;
  handleDraftEvent(event);
});

function handleDraftEvent(event) {
  const target = event.target;
  const key = target.dataset ? target.dataset.draft : null;
  if (!key) return;
  if (key === "extra" || key.startsWith("extra:")) {
    const id = key.split(":")[1];
    const set = new Set(chosenExtras());
    if (target.checked) set.add(id); else set.delete(id);
    drafts.extras = Array.from(set);
  } else if (key === "image_file") {
    drafts.imageFile = target.files && target.files[0] ? target.files[0] : null;
  } else if (key === "mode") {
    drafts.mode = target.value;
    if (currentStep === "overview") {
      renderWorkspace();
    }
  } else if (target.type === "checkbox") {
    drafts[key] = target.checked;
  } else {
    drafts[key] = target.value;
  }
  if (currentStep === "setup" && (key === "wifi_enable" || key === "wifi_band_mode" || key === "night_mode")) {
    if (key === "wifi_band_mode" && drafts.wifi_band_mode === "separate") {
      if (!drafts.wifi_ssid_5g) drafts.wifi_ssid_5g = drafts.wifi_ssid || "";
      if (!drafts.wifi_ssid_24g) drafts.wifi_ssid_24g = drafts.wifi_ssid || "";
    } else if (key === "wifi_band_mode") {
      if (!drafts.wifi_ssid) drafts.wifi_ssid = drafts.wifi_ssid_5g || drafts.wifi_ssid_24g || "";
    }
    renderWorkspace();
  }
  syncButtons();
}

function syncButtons() {
  const rootBtn = document.getElementById("root-btn");
  if (rootBtn) rootBtn.disabled = S.busy || localBusy || !drafts.consent;
  const installBtn = document.getElementById("install-btn");
  if (installBtn) installBtn.disabled = S.busy || localBusy || drafts.confirm.trim() !== "INSTALL";
  const restoreBtn = document.getElementById("restore-btn");
  if (restoreBtn) restoreBtn.disabled = S.busy || localBusy || drafts.confirm.trim() !== "RESTORE";
  const uploadBtn = document.getElementById("upload-btn");
  if (uploadBtn) uploadBtn.disabled = S.busy || localBusy || !drafts.imageFile;
}

workspace.addEventListener("click", async (event) => {
  const button = event.target.closest("button[data-action]");
  if (!button || button.disabled) return;
  const action = button.dataset.action;
  if (action === "goto") {
    goStep(button.dataset.target);
    return;
  }
  if (action === "mode-continue") {
    await runAction("/api/mode", { mode: drafts.mode }, () => {
      currentStep = "connect";
      actionError = "";
    });
    return;
  }
  if (action === "probe") {
    localBusy = true;
    actionError = "";
    renderWorkspace();
    updateChrome();
    try {
      await runAction("/api/probe", {
        host: drafts.host, pc_ip: drafts.pc_ip, password: drafts.password,
      });
    } finally {
      localBusy = false;
      renderWorkspace();
      updateChrome();
    }
    return;
  }
  if (action === "switch-mode") {
    await switchMode(button.dataset.mode);
    return;
  }
  if (action === "root") {
    await runAction("/api/root", { consent: drafts.consent, pc_ip: drafts.pc_ip });
    return;
  }
  if (action === "backup") {
    await runAction("/api/backup", { path: drafts.backup_path });
    return;
  }
  if (action === "upload") {
    await uploadImage();
    return;
  }
  if (action === "extras-save") {
    await runAction("/api/extras", { selected: chosenExtras() }, () => {
      currentStep = "setup";
      actionError = "";
    });
    return;
  }
  if (action === "setup-save") {
    const brightnessRaw = String(drafts.day_brightness ?? "").trim();
    const dayBrightness = Number(brightnessRaw === "" ? 100 : brightnessRaw);
    if (!Number.isInteger(dayBrightness) || dayBrightness < 0 || dayBrightness > 100) {
      actionError = "Day screen brightness must be a whole number from 0 to 100";
      renderWorkspace();
      showToast(actionError);
      return;
    }
    if (drafts.night_mode) {
      const timeRe = /^(?:[01]\d|2[0-3]):[0-5]\d$/;
      const start = String(drafts.night_start || "").trim();
      const end = String(drafts.night_end || "").trim();
      if (!timeRe.test(start) || !timeRe.test(end)) {
        actionError = "Night screen times must use HH:MM (for example 23:00)";
        renderWorkspace();
        showToast(actionError);
        return;
      }
      if (start === end) {
        actionError = "Night screen start and end times must be different";
        renderWorkspace();
        showToast(actionError);
        return;
      }
    }
    if (drafts.root_password || drafts.root_password_confirm) {
      if (drafts.root_password.length < 8) {
        actionError = "The root password must have at least 8 characters";
        renderWorkspace();
        showToast(actionError);
        return;
      }
      if (drafts.root_password !== drafts.root_password_confirm) {
        actionError = "The root password confirmation does not match";
        renderWorkspace();
        showToast(actionError);
        return;
      }
    }
    await runAction("/api/setup", {
      temp_unit: drafts.temp_unit,
      day_brightness: dayBrightness,
      night_mode: Boolean(drafts.night_mode),
      night_start: drafts.night_start,
      night_end: drafts.night_end,
      timezone: drafts.timezone,
      root_password: drafts.root_password,
      wifi_enable: drafts.wifi_enable,
      wifi_band_mode: drafts.wifi_band_mode,
      wifi_ssid: drafts.wifi_ssid,
      wifi_ssid_5g: drafts.wifi_ssid_5g,
      wifi_ssid_24g: drafts.wifi_ssid_24g,
      wifi_security: drafts.wifi_security,
      wifi_key: drafts.wifi_key,
      wifi_country: drafts.wifi_country,
    }, () => {
      currentStep = "install";
      actionError = "";
      drafts.root_password = "";
      drafts.root_password_confirm = "";
      drafts.wifi_key = "";
    });
    return;
  }
  if (action === "install-request") {
    openInstallModal();
    return;
  }
  if (action === "restore-request") {
    openRestoreModal();
    return;
  }
  if (action === "post-install") {
    await runAction("/api/post-install", { host: "192.168.1.1" });
    return;
  }
  if (action === "mode-restart") {
    drafts.confirm = "";
    drafts.consent = false;
    drafts.extras = null;
    resetSetupDrafts();
    drafts.backup_path = "";
    drafts.imageFile = null;
    drafts.password = "";
    actionError = "";
    await runAction("/api/reset", {}, () => { currentStep = "overview"; });
    return;
  }
});

async function switchMode(mode) {
  actionError = "";
  try {
    const data = await api("/api/mode", { mode });
    drafts.mode = mode;
    drafts.host = "";
    drafts.pc_ip = "";
    drafts.extras = null;
    resetSetupDrafts();
    drafts.confirm = "";
    currentStep = "connect";
    applyState(data.state, true);
    if (drafts.password || S.demo) {
      localBusy = true;
      renderWorkspace();
      updateChrome();
      try {
        const probe = await api("/api/probe", {
          host: drafts.host, pc_ip: drafts.pc_ip, password: drafts.password,
        });
        applyState(probe.state, true);
      } finally {
        localBusy = false;
        renderWorkspace();
        updateChrome();
      }
    }
  } catch (err) {
    actionError = err.message || "Could not switch mode";
    renderWorkspace();
    showToast(actionError);
  }
}

async function runAction(path, body, afterSuccess) {
  actionError = "";
  try {
    const data = await api(path, body);
    if (afterSuccess) afterSuccess();
    applyState(data.state, true);
  } catch (err) {
    actionError = err.message || "Request failed";
    renderWorkspace();
    showToast(actionError);
  }
}

async function uploadImage() {
  if (!drafts.imageFile) {
    showToast("Choose a sysupgrade image first");
    return;
  }
  localBusy = true;
  actionError = "";
  renderWorkspace();
  try {
    const response = await fetch("/api/image/upload", {
      method: "POST",
      headers: {
        "Content-Type": "application/octet-stream",
        "X-Alien-Token": TOKEN,
        "X-Filename": drafts.imageFile.name,
      },
      body: drafts.imageFile,
    });
    let data = null;
    try { data = await response.json(); } catch (_err) { /* ignore */ }
    if (!response.ok || !data || data.ok === false) {
      throw new Error((data && data.error) || `Upload failed (${response.status})`);
    }
    drafts.imageFile = null;
    applyState(data.state, true);
    showToast("Image uploaded and verified");
  } catch (err) {
    actionError = err.message || "Upload failed";
    showToast(actionError);
  } finally {
    localBusy = false;
    renderWorkspace();
  }
}

/* ----------------------------------------------------------------- modal */
function closeModal() {
  modalRoot.innerHTML = "";
  document.removeEventListener("keydown", modalKeydown);
}

function modalKeydown(event) {
  if (event.key === "Escape") closeModal();
}

function openModal({ title, body, confirmLabel, onConfirm }) {
  modalRoot.innerHTML = `
    <div class="modal-backdrop" data-modal-backdrop>
      <div class="modal" role="dialog" aria-modal="true" aria-labelledby="modal-title">
        <h2 id="modal-title">${esc(title)}</h2>
        <div>${body}</div>
        <div class="actions">
          <button class="btn btn-secondary" type="button" data-modal-cancel>Cancel</button>
          <button class="btn btn-primary" type="button" data-modal-confirm>${esc(confirmLabel)}</button>
        </div>
      </div>
    </div>`;
  const cancel = modalRoot.querySelector("[data-modal-cancel]");
  const confirm = modalRoot.querySelector("[data-modal-confirm]");
  cancel.focus();
  cancel.addEventListener("click", closeModal);
  modalRoot.querySelector("[data-modal-backdrop]").addEventListener("click", (event) => {
    if (event.target.hasAttribute("data-modal-backdrop")) closeModal();
  });
  confirm.addEventListener("click", () => {
    closeModal();
    onConfirm();
  });
  document.addEventListener("keydown", modalKeydown);
}

function openInstallModal() {
  const body = `<p>This writes the new UBI volumes and reboots <span class="mono">${esc(S.connection.host)}</span> into OpenWrt.</p>
    <p>Stock 4.0.8 stays in flash as kernel_stock and rootfs_stock. Do not cut power until the router boots again.</p>`;
  openModal({
    title: "Write OpenWrt and reboot?",
    body,
    confirmLabel: "Write and reboot",
    onConfirm: () => {
      requestNotifications();
      runAction("/api/install", { confirm: "INSTALL" });
    },
  });
}

function openRestoreModal() {
  const body = `<p>This swaps the slots and reboots <span class="mono">${esc(S.connection.host)}</span> into stock 4.0.8.</p>
    <p>OpenWrt stays in kernel_ow and rootfs_ow. The router returns to the stock IP and configuration.</p>`;
  openModal({
    title: "Restore stock 4.0.8?",
    body,
    confirmLabel: "Restore and reboot",
    onConfirm: () => {
      requestNotifications();
      runAction("/api/restore", { confirm: "RESTORE" });
    },
  });
}

/* ------------------------------------------------------------------ boot */
loadState(true);
setInterval(pollState, 750);
