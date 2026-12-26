const root = document.querySelector("[data-web-csrf]");
if (!root) return;

if (location.search.includes("refresh=1")) {
  const clean = new URL(location.href);
  clean.searchParams.delete("refresh");
  history.replaceState(null, "", clean.pathname + clean.search);
}

const csrf = root.dataset.webCsrf;
let pageServer = root.dataset.pageServer || "";
let pageApp = root.dataset.pageApp || "";
const binName = root.dataset.binaryName || "moin";
const detailPane = document.getElementById("detail-pane");
const sectionPane = document.getElementById("section-pane");
let pageSubTab =
  detailPane?.dataset.activeTab ||
  new URLSearchParams(location.search).get("tab") ||
  "overview";

let detailAbort = null;
let detailLazyAbort = null;
let detailLoadingTimer = null;
let detailLoadFailed = false;
let sectionAbort = null;

const toastEl = document.getElementById("web-toast");
const toastDot = toastEl?.querySelector("[data-toast-dot]");
const toastText = document.getElementById("web-toast-text");
const toastDetails = toastEl?.querySelector("[data-toast-details]");

const outputDialog = document.getElementById("output-dialog");
const outputTitle = document.getElementById("output-dialog-title");
const outputDot = outputDialog?.querySelector("[data-output-dot]");
const outputState = document.getElementById("output-state");
const outputLog = document.getElementById("output-log");
const outputCancel = outputDialog?.querySelector("[data-output-cancel]");
const outputReload = outputDialog?.querySelector("[data-output-reload]");

const formDialog = document.getElementById("form-dialog");
const formTitle = document.getElementById("form-dialog-title");
const actionForm = document.getElementById("action-form");
const formNote = document.getElementById("form-note");
const formContext = document.getElementById("form-context");
const formFields = document.getElementById("form-fields");
const formPreviewWrap = document.getElementById("form-preview-wrap");
const formPreview = document.getElementById("form-preview");
const formError = document.getElementById("form-error");
const formBack = document.getElementById("form-back");
const formSubmit = document.getElementById("form-submit");

const confirmDialog = document.getElementById("confirm-dialog");
const confirmTitle = document.getElementById("confirm-dialog-title");
const confirmForm = confirmDialog?.querySelector("[data-confirm-form]");
const confirmNote = confirmDialog?.querySelector("[data-confirm-note]");
const confirmPreviewWrap = confirmDialog?.querySelector("[data-confirm-preview-wrap]");
const confirmPreview = confirmDialog?.querySelector("[data-confirm-preview]");
const confirmCode = confirmDialog?.querySelector("[data-confirm-code]");
const confirmInput = confirmDialog?.querySelector("[data-confirm-input]");
const confirmError = confirmDialog?.querySelector("[data-confirm-error]");
const confirmSubmit = confirmDialog?.querySelector("[data-confirm-submit]");

const simpleConfirmDialog = document.getElementById("simple-confirm-dialog");
const simpleConfirmTitle = document.getElementById("simple-confirm-dialog-title");
const simpleConfirmForm = simpleConfirmDialog?.querySelector("[data-simple-confirm-form]");
const simpleConfirmNote = simpleConfirmDialog?.querySelector("[data-simple-confirm-note]");
const simpleConfirmPreviewWrap = simpleConfirmDialog?.querySelector("[data-simple-confirm-preview-wrap]");
const simpleConfirmPreview = simpleConfirmDialog?.querySelector("[data-simple-confirm-preview]");
const simpleConfirmError = simpleConfirmDialog?.querySelector("[data-simple-confirm-error]");
const simpleConfirmSubmit = simpleConfirmDialog?.querySelector("[data-simple-confirm-submit]");

const paletteDialog = document.getElementById("palette-dialog");
const paletteSearch = document.getElementById("palette-search");
const paletteList = document.getElementById("palette-list");

const shortcutsDialog = document.getElementById("shortcuts-dialog");

const askDialog = document.getElementById("ask-dialog");
const askTitle = document.getElementById("ask-dialog-title");
const askBody = document.getElementById("ask-body");
const quitDialog = document.getElementById("quit-dialog");

const allDialogs = [
  formDialog,
  confirmDialog,
  simpleConfirmDialog,
  outputDialog,
  paletteDialog,
  shortcutsDialog,
  askDialog,
  quitDialog,
];

let commands = null;
let activeRunId = root.dataset.activeRun || sessionStorage.getItem("moin-web-run") || "";
let activeRunReads = false;
let activeRunLine = "";
let activeRunArgs = [];
let activeRunModal = true;
let savedChangeRun = null;
let autoConfirmRunId = "";
let cancelledRunId = "";
let pendingReload = false;
let pendingReloadUrl = "";
let stream = null;
let activeModal = null;
let activeConfirm = null;
let activeSimpleConfirm = null;
let toastTimer = null;

const tabPaths = ["/", "/servers", "/backups", "/catalog", "/cloud"];

const heavyCommands = new Set([
  "app logs",
  "app compose",
  "app sql",
  "app exec",
  "app deploy",
  "app history",
  "app update",
  "app restart",
  "app start",
  "app stop",
  "server add",
  "server create",
  "server update",
  "server secure",
  "backup set",
  "backup restore",
  "backup confirm",
  "backup download",
  "follow add",
  "alert add",
  "cloud connect",
  "cloud heartbeat",
  "preview add",
]);

const structuralCommands = new Set([
  "app rm",
  "app deploy",
  "server add",
  "server create",
  "server rm",
  "preview rm",
]);

function isMacPlatform() {
  const plat = navigator.userAgentData?.platform || navigator.platform || navigator.userAgent || "";
  return /mac/i.test(plat);
}

function quoteArg(arg) {
  if (!/^[A-Za-z0-9_@%+=:,.\/-]+$/.test(arg)) {
    return "'" + arg.replace(/'/g, "'\\''") + "'";
  }
  return arg;
}

function shellLine(args) {
  return [binName, ...(args || [])].map(quoteArg).join(" ");
}

function isOutputHeavy(args) {
  const list = args || [];
  return list[0] === "top" || heavyCommands.has(list.slice(0, 2).join(" "));
}

function isStructuralMutation(args) {
  return structuralCommands.has((args || []).slice(0, 2).join(" "));
}

async function copyText(text, btn) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    showToast("failed", "Could not copy.", false, true);
    return;
  }
  if (!btn) return;
  if (!("copyLabel" in btn.dataset)) btn.dataset.copyLabel = btn.textContent;
  btn.textContent = "Copied";
  clearTimeout(btn.copyTimer);
  btn.copyTimer = setTimeout(() => {
    btn.textContent = btn.dataset.copyLabel;
  }, 1200);
}

async function api(path, options = {}) {
  const headers = { ...(options.headers || {}) };
  if ((options.method || "GET") === "POST") {
    headers["X-Moin-Web"] = csrf;
    if (options.body && !headers["Content-Type"]) {
      headers["Content-Type"] = "application/json";
    }
  }
  const res = await fetch(path, { ...options, headers });
  if (!res.ok) {
    const text = await res.text();
    let msg = text.trim();
    try {
      const parsed = JSON.parse(text);
      if (parsed.error) msg = parsed.error;
    } catch {}
    throw new Error(msg || res.statusText);
  }
  return res;
}

function showToast(state, text, showDetails = false, autoHide = false) {
  if (!toastEl || !toastText) return;
  clearTimeout(toastTimer);
  if (toastDot) toastDot.dataset.state = state;
  toastText.textContent = text;
  if (toastDetails) toastDetails.hidden = !showDetails;
  toastEl.hidden = false;
  if (autoHide) {
    toastTimer = setTimeout(() => {
      toastEl.hidden = true;
    }, 4500);
  }
}

function withParam(rawUrl, key, value) {
  const url = new URL(rawUrl, location.origin);
  url.searchParams.set(key, value);
  return url.pathname + url.search;
}

function refreshURL() {
  if (pendingReloadUrl) {
    const target = pendingReloadUrl;
    pendingReloadUrl = "";
    return target;
  }
  return withParam(location.href, "refresh", "1");
}

function activePartialUrl() {
  const tab = detailPane?.dataset.activeTab || pageSubTab || "overview";
  const active = document.querySelector('[data-master-item][aria-current="true"][data-partial-url]');
  if (active?.dataset.partialUrl) return withParam(active.dataset.partialUrl, "tab", tab);
  if (pageServer && pageApp) {
    return withParam(
      "/partials/apps/" + encodeURIComponent(pageServer) + "/" + encodeURIComponent(pageApp),
      "tab",
      tab,
    );
  }
  if (pageServer && location.pathname.startsWith("/servers")) {
    return withParam("/partials/servers/" + encodeURIComponent(pageServer), "tab", tab);
  }
  return "";
}

function isTyping(target) {
  if (!target) return false;
  const tag = target.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || target.isContentEditable;
}

function activeDetailPane() {
  return document.getElementById("detail-pane") || document.querySelector(".moin-detail");
}

function anyModalOpen() {
  return allDialogs.some((d) => d?.open);
}

function closeDialog(dialog) {
  if (!dialog) return;
  if (dialog === outputDialog) {
    dismissOutputDialog();
    return;
  }
  if (dialog === askDialog && activeRunId) {
    sendAnswer({ stopped: true });
  }
  dialog.close();
}
