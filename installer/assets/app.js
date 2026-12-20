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
  host: "192.168.1.1",
  pc_ip: "192.168.1.50",
  password: "",
  consent: false,
  backup_path: "",
  extras: null,
  confirm: "",
  root_password: "",
  post_host: "192.168.1.1",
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

function showToast(message) {
  toastEl.textContent = message;
  toastEl.dataset.show = "true";
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { toastEl.dataset.show = "false"; }, 3400);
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
  S = next;
  if (!defaultsApplied) {
    drafts.mode = S.mode;
    drafts.host = S.connection.host || drafts.host;
    drafts.pc_ip = S.connection.pc_ip || drafts.pc_ip;
    defaultsApplied = true;
  }
  if (force && S.mode && drafts.mode !== S.mode) drafts.mode = S.mode;
  if (S.connection.host) drafts.host = S.connection.host;
  if (S.connection.pc_ip) drafts.pc_ip = S.connection.pc_ip;
  if (S.backup.path) drafts.backup_path = S.backup.path;
  else if (!drafts.backup_path) drafts.backup_path = S.meta.default_backup_dir;
  if (!drafts.post_host) drafts.post_host = "192.168.1.1";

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
    S.extras.selected.join(","), S.extras.saved, S.install.completed,
    S.install.failed, S.restore.completed, S.finish.post_installed.join(","),
    S.finish.post_error || "", S.connection.error || "", S.mode_chosen,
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
    label.textContent = "Not connected";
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
  let statusText = "Not connected";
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
  const link = S.connection.connected ? S.connection.host : "Not connected";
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
  const names = {
    root: "Preparing root access on stock 4.0.8",
    backup: "Saving the configuration backup",
    install: "Writing OpenWrt to the new UBI volumes",
    restore: "Swapping the slots back to stock 4.0.8",
    "post-install": "Installing the selected extras",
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
      <li>${ICON.check}<span>${isInstall ? "A computer on a LAN port with access to the router admin password." : "A computer on a LAN port with the OpenWrt root password."}</span></li>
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
    <div class="panel">
      <div class="field-row">
        <div class="field">
          <label class="label" for="host">Router IP</label>
          <input class="input" id="host" type="text" inputmode="decimal" autocomplete="off" spellcheck="false" data-draft="host" value="${esc(drafts.host)}">
        </div>
        <div class="field">
          <label class="label" for="pc-ip">Computer LAN IP</label>
          <input class="input" id="pc-ip" type="text" inputmode="decimal" autocomplete="off" spellcheck="false" data-draft="pc_ip" value="${esc(drafts.pc_ip)}">
          <p class="helper">Used only for the stock root step.</p>
        </div>
      </div>
      <div class="field">
        <label class="label" for="password">${passwordLabel}</label>
        <input class="input" id="password" type="password" autocomplete="off" data-draft="password" value="${esc(drafts.password)}" placeholder="${S.demo ? "Not needed in demo mode" : ""}">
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
  const deps = S.meta.dependencies.filter((d) => d.id === "paramiko" || d.id === "iperf3" || d.id === "openssl");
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
  return options.filter((o) => o.default && o.status === "installable").map((o) => o.id);
}

function chosenExtras() {
  if (drafts.extras !== null) return drafts.extras;
  if (S && S.extras && S.extras.saved) return S.extras.selected || [];
  return defaultExtras();
}

function renderExtras() {
  const options = S.extras.options || [];
  const selected = new Set(chosenExtras());
  const rows = options.map((opt) => {
    if (opt.status === "included") {
      return `<div class="extra-row">
        <span class="extra-icon">${ICON.check}</span>
        <div>
          <div class="extra-title">${esc(opt.label)} <span class="badge">In this image</span></div>
          <p class="extra-desc">${esc(opt.description)}</p>
        </div>
      </div>`;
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
    <p class="lede">Optional packages for use after the first boot. LuCI and the screen packages are selected by default. You can change this later from Finish.</p>
    <div class="panel">
      <div class="extra-list">${rows}</div>
    </div>
    <p class="small">Extras installed with apk live in the overlay and are lost on sysupgrade. Packages already in the image stay across upgrades.</p>
    ${errorBox(actionError)}
    <div class="actions">
      <button class="btn btn-primary" type="button" data-action="extras-save" ${S.busy ? "disabled" : ""}>Save extras and continue</button>
      <button class="btn btn-secondary" type="button" data-action="goto" data-target="prepare">Back to Backup and image</button>
    </div>`;
}

function selectedExtraLabels() {
  const options = S.extras.options || [];
  const selected = S.extras.selected || [];
  if (!selected.length) return "None after first boot";
  return selected.map((id) => {
    const opt = options.find((o) => o.id === id);
    return opt ? opt.label : id;
  }).join(", ");
}

function renderInstall() {
  const img = S.image;
  const extrasMissing = (S.extras.options || []).filter(
    (o) => S.extras.selected.includes(o.id) && o.missing.length
  );
  return `
    <h1>Review and install</h1>
    <p class="lede">Check the details below. The installer writes OpenWrt to new UBI volumes, verifies both hashes, then renames the slots so the next boot uses OpenWrt.</p>
    <div class="panel">
      <dl class="kv">
        <dt>Router</dt><dd>${esc(S.connection.host)} (stock 4.0.8, ${esc(S.connection.model || "AFi-ALN-R")})</dd>
        <dt>Image</dt><dd>${esc(img.filename || "")}<br><span class="mono">${esc(shortHash(img.sha256, 20))}</span></dd>
        <dt>Backup</dt><dd class="mono">${esc(S.backup.path || "—")}</dd>
        <dt>Extras after boot</dt><dd>${esc(selectedExtraLabels())}</dd>
      </dl>
    </div>
    <h2>What the installer does</h2>
    <ol class="checks ordered-checks">
      <li>Cuts <span class="mono">kernel</span> and <span class="mono">root</span> from the verified sysupgrade tar and uploads both to RAM.</li>
      <li>Creates <span class="mono">kernel_ow</span>, <span class="mono">rootfs_ow</span> and <span class="mono">rootfs_data</span>, writes them and checks the hashes read back from flash.</li>
      <li>Renames the slots, keeping stock as <span class="mono">kernel_stock</span> and <span class="mono">rootfs_stock</span>, then reboots.</li>
    </ol>
    <div class="callout danger"><strong>Do not cut power during the write.</strong> A power loss or a failed slot rename can leave the router unbootable. Stock stays in flash for rollback, but recovery may need Ethernet and, in some cases, UART.</div>
    ${extrasMissing.length ? `<p class="small">After first boot the installer can add: ${esc(extrasMissing.map((o) => o.label).join(", "))}.</p>` : ""}
    <div class="field mt-18">
      <label class="label" for="confirm-install">Type INSTALL to enable the button</label>
      <input class="input mono" id="confirm-install" type="text" autocomplete="off" spellcheck="false" data-draft="confirm" value="${esc(drafts.confirm)}" placeholder="INSTALL" ${S.busy ? "disabled" : ""}>
    </div>
    ${errorBox(stepError("install"))}
    ${taskLine()}
    <div class="actions">
      <button class="btn btn-primary" type="button" data-action="install-request" id="install-btn" ${S.busy || localBusy || drafts.confirm.trim() !== "INSTALL" ? "disabled" : ""}>Write OpenWrt and reboot</button>
      <button class="btn btn-secondary" type="button" data-action="goto" data-target="extras" ${S.busy ? "disabled" : ""}>Back to Extras</button>
    </div>`;
}

function renderRestore() {
  const names = (S.connection.volumes || []).map((v) => v.name);
  const hasStock = names.includes("kernel_stock") && names.includes("rootfs_stock");
  return `
    <h1>Restore stock 4.0.8</h1>
    <p class="lede">Swap the active OpenWrt slots with the stock volumes kept in flash. The stock configuration in cfg and cfg2 returns as it was before the install.</p>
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
    return `
      <h1>Stock 4.0.8 is starting</h1>
      <p class="lede">The router is rebooting into stock firmware. This takes 1-2 minutes.</p>
      <div class="panel">
        <h2>What to expect</h2>
        <ul class="checks">
          <li>${ICON.check}<span>Stock starts at <span class="mono">192.168.170.1</span> or the LAN IP you configured before.</span></li>
          <li>${ICON.check}<span>cfg and cfg2 are back as they were before OpenWrt. Wi-Fi and admin passwords are the stock ones.</span></li>
          <li>${ICON.check}<span>OpenWrt remains in kernel_ow and rootfs_ow. Keep them if you want to return.</span></li>
        </ul>
      </div>
      ${errorBox(actionError)}
      <div class="actions"><button class="btn btn-secondary" type="button" data-action="mode-restart">Start another task</button></div>`;
  }
  const selected = S.extras.selected || [];
  const options = S.extras.options || [];
  const pending = options.filter((o) => selected.includes(o.id) && o.status === "installable");
  const extraSection = pending.length ? `
    <div class="panel section-gap">
      <div class="panel-head"><h2>Install selected extras</h2><span class="panel-step">After first boot</span></div>
      <p class="small">Set a root password on OpenWrt first, then install: ${esc(pending.map((o) => o.label).join(", "))}.</p>
      <div class="field-row">
        <div class="field">
          <label class="label" for="post-host">Router IP</label>
          <input class="input" id="post-host" type="text" data-draft="post_host" value="${esc(drafts.post_host)}">
        </div>
        <div class="field">
          <label class="label" for="root-password">OpenWrt root password</label>
          <input class="input" id="root-password" type="password" autocomplete="off" data-draft="root_password" value="${esc(drafts.root_password)}" placeholder="${S.demo ? "Not needed in demo mode" : ""}">
        </div>
      </div>
      ${(S.finish.post_installed || []).length ? `<div class="status-box"><span class="status-icon">${ICON.check}</span><div><p class="status-title">Extras installed</p><p class="small">${esc((S.finish.post_installed || []).join(", "))}</p></div></div>` : ""}
      ${S.finish.post_error ? `<p class="field-error">${esc(S.finish.post_error)}</p>` : ""}
      <div class="actions mt-8">
        <button class="btn btn-primary" type="button" data-action="post-install" ${S.busy ? "disabled" : ""}>Install selected extras</button>
      </div>
    </div>` : "";
  const selectedNote = selected.length
    ? `Selected for after first boot: ${selectedExtraLabels()}.`
    : "No extras were selected for after first boot.";
  return `
    <h1>${S.demo ? "Installation simulated" : "OpenWrt is installed"}</h1>
    <p class="lede">${S.demo ? "This was a demo. No router was changed." : "The router is rebooting. Wait 1-2 minutes, then connect a LAN port."}</p>
    <div class="panel">
      <h2>Next steps</h2>
      <ul class="checks">
        <li>${ICON.check}<span>Connect a computer to any LAN port and open <span class="mono">http://192.168.1.1</span>.</span></li>
        <li>${ICON.check}<span>Log in over SSH as <span class="mono">root</span> (empty password on first boot) and run <span class="mono">passwd</span>.</span></li>
        <li>${ICON.check}<span>Stock 4.0.8 stays in flash as kernel_stock and rootfs_stock for rollback.</span></li>
      </ul>
      <p class="small mt-14">${esc(selectedNote)}</p>
    </div>
    ${extraSection}
    ${taskLine()}
    ${errorBox(stepError("post-install"))}
    <div class="actions">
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
      currentStep = "install";
      actionError = "";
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
    const selected = (S.extras.selected || []).filter((id) => {
      const opt = (S.extras.options || []).find((o) => o.id === id);
      return opt && opt.missing.length && opt.status === "installable";
    });
    await runAction("/api/post-install", {
      host: drafts.post_host, password: drafts.root_password, selected,
    });
    return;
  }
  if (action === "mode-restart") {
    drafts.confirm = "";
    drafts.consent = false;
    drafts.root_password = "";
    drafts.extras = null;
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
    drafts.extras = null;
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
    onConfirm: () => runAction("/api/install", { confirm: "INSTALL" }),
  });
}

function openRestoreModal() {
  const body = `<p>This swaps the slots and reboots <span class="mono">${esc(S.connection.host)}</span> into stock 4.0.8.</p>
    <p>OpenWrt stays in kernel_ow and rootfs_ow. The router returns to the stock IP and configuration.</p>`;
  openModal({
    title: "Restore stock 4.0.8?",
    body,
    confirmLabel: "Restore and reboot",
    onConfirm: () => runAction("/api/restore", { confirm: "RESTORE" }),
  });
}

/* ------------------------------------------------------------------ boot */
loadState(true);
setInterval(pollState, 750);
