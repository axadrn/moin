(() => {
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
  let pageSubTab = detailPane?.dataset.activeTab || new URLSearchParams(location.search).get("tab") || "overview";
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
  const outputCopy = outputDialog?.querySelector("[data-output-copy]");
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

  let commands = null;
  let activeRunId = root.dataset.activeRun || sessionStorage.getItem("moin-web-run") || "";
  let activeRunReads = false;
  let activeRunArgs = [];
  let activeRunModal = true;
  let autoConfirmRunId = "";
  let cancelledRunId = "";
  let pendingReload = false;
  let stream = null;
  let activeModal = null;
  let activeConfirm = null;
  let activeSimpleConfirm = null;
  let toastTimer = null;

  const tabPaths = ["/", "/servers", "/backups", "/catalog", "/cloud"];

  function quoteArg(arg) {
    if (arg === "" || /[\s"'\\$`]/.test(arg)) {
      return "'" + arg.replace(/'/g, "'\\''") + "'";
    }
    return arg;
  }

  function shellLine(args) {
    return [binName, ...(args || [])].map(quoteArg).join(" ");
  }

  function isOutputHeavy(args) {
    const joined = (args || []).slice(0, 2).join(" ");
    const heavy = new Set([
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
      "server update",
      "server secure",
      "backup restore",
      "backup confirm",
      "backup download",
    ]);
    return heavy.has(joined);
  }

  function isStructuralMutation(args) {
    const joined = (args || []).slice(0, 2).join(" ");
    return new Set([
      "app rm",
      "app deploy",
      "server add",
      "server rm",
    ]).has(joined);
  }

  async function copyText(text, btn) {
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      return;
    }
    if (!btn) return;
    const prev = btn.textContent;
    btn.textContent = "Copied";
    clearTimeout(btn.copyTimer);
    btn.copyTimer = setTimeout(() => {
      btn.textContent = prev;
    }, 1200);
  }

  async function api(path, options = {}) {
    const headers = Object.assign({}, options.headers || {});
    if ((options.method || "GET") === "POST") {
      headers["X-Moin-Web"] = csrf;
      if (options.body && !headers["Content-Type"]) {
        headers["Content-Type"] = "application/json";
      }
    }
    const res = await fetch(path, Object.assign({}, options, { headers }));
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

  function setOutputState(state, text, reads = false) {
    if (!outputDialog) return;
    if (outputDot) outputDot.dataset.state = state;
    if (outputState) outputState.textContent = text;
    const running = state === "running";
    if (outputCancel) outputCancel.hidden = !running || reads;
    if (outputReload) outputReload.hidden = running || reads || state === "failed";
  }

  function openOutputModal(title, state, text, reads = false) {
    if (!outputDialog) return;
    if (outputTitle) outputTitle.textContent = title || "Output";
    setOutputState(state, text, reads);
    if (!outputDialog.open) outputDialog.showModal();
  }

  function shouldAutoScroll() {
    return (activeRunArgs || []).join(" ").includes("--follow") || !activeRunReads;
  }

  function appendLine(line) {
    if (!outputLog) return;
    outputLog.textContent += (outputLog.textContent ? "\n" : "") + line;
    if (shouldAutoScroll()) outputLog.scrollTop = outputLog.scrollHeight;
  }

  function closeStream() {
    if (stream) {
      stream.close();
      stream = null;
    }
  }

  function dismissOutputDialog() {
    if (activeRunReads && activeRunId) {
      const runId = activeRunId;
      cancelledRunId = runId;
      activeRunId = "";
      activeRunReads = false;
      closeStream();
      sessionStorage.removeItem("moin-web-run");
      api("/api/runs/" + encodeURIComponent(runId) + "/cancel", { method: "POST" }).catch(() => {});
    }
    if (outputDialog?.open) outputDialog.close();
    if (pendingReload) {
      pendingReload = false;
      location.assign(refreshURL());
    }
  }

  function connectRun(id, line, args = [], reads = false) {
    closeStream();
    const runId = id;
    activeRunId = id;
    activeRunReads = Boolean(reads);
    activeRunArgs = args;
    activeRunModal = args.length === 0 || isOutputHeavy(args);
    sessionStorage.setItem("moin-web-run", id);

    if (outputLog) outputLog.textContent = "";
    if (outputTitle) outputTitle.textContent = line || "Running";
    setOutputState("running", "running", activeRunReads);

    if (activeRunModal) {
      openOutputModal(line || "Running", "running", "running", activeRunReads);
    } else {
      showToast("running", line || "Running…", true, false);
    }

    const es = new EventSource("/api/runs/" + encodeURIComponent(id) + "/events");
    stream = es;

    es.addEventListener("snapshot", (event) => {
      if (stream !== es) return;
      const snap = JSON.parse(event.data);
      activeRunReads = Boolean(snap.reads);
      if (outputTitle) outputTitle.textContent = snap.line;
      if (outputLog) {
        outputLog.textContent = (snap.lines || []).join("\n");
        outputLog.scrollTop = shouldAutoScroll() ? outputLog.scrollHeight : 0;
      }
      if (snap.ended) {
        finishRun(snap.err, snap.took_ms, activeRunReads, snap.lines || [], snap.line, runId);
      } else {
        setOutputState("running", "running", activeRunReads);
        if (snap.pending) showQuestion(snap.pending);
      }
    });

    es.addEventListener("output", (event) => {
      if (stream !== es) return;
      const data = JSON.parse(event.data);
      appendLine(data.line);
      if (!activeRunModal && toastText && data.line.trim()) {
        toastText.textContent = data.line.trim();
      }
    });

    es.addEventListener("question", (event) => {
      if (stream !== es) return;
      const data = JSON.parse(event.data);
      if (data.question) showQuestion(data.question);
    });

    es.addEventListener("question_clear", () => {
      if (stream !== es) return;
      if (askDialog?.open) askDialog.close();
    });

    es.addEventListener("ended", (event) => {
      if (stream !== es) return;
      const data = JSON.parse(event.data);
      const lines = (outputLog?.textContent || "").split("\n").filter(Boolean);
      finishRun(data.err, data.took_ms, activeRunReads, lines, outputTitle?.textContent || "", runId);
    });

    es.onerror = () => {
      if (stream === es) closeStream();
    };
  }

  function lastSummaryLine(lines, fallback) {
    for (let i = lines.length - 1; i >= 0; i--) {
      const line = lines[i].trim();
      if (line.startsWith("✓ ") || line.startsWith("✗ ")) return line.slice(2);
    }
    return fallback || "Done";
  }

  function refreshURL() {
    const url = new URL(location.href);
    url.searchParams.set("refresh", "1");
    return url.pathname + url.search;
  }

  function withRefreshParam(rawUrl) {
    const url = new URL(rawUrl, location.origin);
    url.searchParams.set("refresh", "1");
    return url.pathname + url.search;
  }

  function withTabParam(rawUrl, tab) {
    const url = new URL(rawUrl, location.origin);
    url.searchParams.set("tab", tab || "overview");
    return url.pathname + url.search;
  }

  function withBodyParam(rawUrl) {
    const url = new URL(rawUrl, location.origin);
    url.searchParams.set("body", "1");
    return url.pathname + url.search;
  }

  function activePartialUrl() {
    const tab = detailPane?.dataset.activeTab || pageSubTab || "overview";
    const active = document.querySelector("[data-master-item][aria-current=\"true\"][data-partial-url]");
    if (active?.dataset.partialUrl) return withTabParam(active.dataset.partialUrl, tab);
    if (pageServer && pageApp) {
      return withTabParam(
        "/partials/apps/" + encodeURIComponent(pageServer) + "/" + encodeURIComponent(pageApp),
        tab,
      );
    }
    if (pageServer) {
      return withTabParam("/partials/servers/" + encodeURIComponent(pageServer), tab);
    }
    return "";
  }

  async function refreshSectionPane(rawUrl) {
    if (!sectionPane || !rawUrl) return;
    sectionAbort?.abort();
    const controller = new AbortController();
    sectionAbort = controller;
    sectionPane.setAttribute("aria-busy", "true");
    try {
      const res = await api(withRefreshParam(rawUrl), { signal: controller.signal });
      const html = await res.text();
      if (sectionAbort !== controller) return;
      sectionPane.innerHTML = html;
      loadLazyPartials(sectionPane, null);
    } catch (err) {
      if (err.name === "AbortError" || sectionAbort !== controller) return;
      showToast("failed", err.message || "Could not refresh view", false, true);
    } finally {
      if (sectionAbort === controller) {
        sectionPane.removeAttribute("aria-busy");
        sectionAbort = null;
      }
    }
  }

  function refreshActiveView(args) {
    if (isStructuralMutation(args)) {
      if (outputDialog?.open) {
        pendingReload = true;
        return;
      }
      location.assign(refreshURL());
      return;
    }
    if (detailPane) {
      const url = activePartialUrl();
      if (url) {
        loadDetailPartial(withRefreshParam(url));
        return;
      }
    }
    if (sectionPane?.dataset.refreshUrl) {
      refreshSectionPane(sectionPane.dataset.refreshUrl);
      return;
    }
    if (location.pathname === "/backups") {
      refreshSectionPane("/partials/backups" + location.search);
      return;
    }
    if (location.pathname === "/cloud") {
      refreshSectionPane("/partials/cloud" + location.search);
    }
  }

  function finishRun(errText, tookMs, reads, lines, lineTitle, runId = "") {
    const args = activeRunArgs;
    closeStream();
    sessionStorage.removeItem("moin-web-run");
    autoConfirmRunId = "";
    activeRunId = "";
    activeRunReads = false;
    activeRunArgs = [];
    if (askDialog?.open) askDialog.close();
    const took = tookMs ? " · " + (tookMs / 1000).toFixed(1) + "s" : "";

    if (runId && runId === cancelledRunId) {
      cancelledRunId = "";
      setOutputState("idle", "cancelled" + took, reads);
      showToast("idle", "Cancelled", false, true);
      return;
    }

    if (errText) {
      setOutputState("failed", "failed" + took, reads);
      appendLine("✗ " + errText);
      showToast("failed", errText, true, false);
      if (!outputDialog?.open) openOutputModal(lineTitle || "Failed", "failed", "failed" + took, reads);
      return;
    }

    setOutputState("live", "done" + took, reads);
    const summary = lastSummaryLine(lines, "Done" + took);
    showToast("live", summary, true, true);
    if (!reads) {
      refreshActiveView(args);
    }
  }

  async function startRun(args, autoConfirm = false, inputs = []) {
    try {
      const payload = inputs && inputs.length > 0 ? { args, inputs } : { args };
      const res = await api("/api/run", {
        method: "POST",
        body: JSON.stringify(payload),
      });
      const snap = await res.json();
      autoConfirmRunId = autoConfirm ? snap.id : "";
      if (paletteDialog?.open) paletteDialog.close();
      if (formDialog?.open) formDialog.close();
      if (confirmDialog?.open) confirmDialog.close();
      if (simpleConfirmDialog?.open) simpleConfirmDialog.close();
      connectRun(snap.id, snap.line, args, Boolean(snap.reads));
    } catch (err) {
      if (formDialog?.open && formError) {
        formError.textContent = err.message;
        formError.hidden = false;
        return;
      }
      if (confirmDialog?.open && confirmError) {
        confirmError.textContent = err.message;
        confirmError.hidden = false;
        return;
      }
      if (simpleConfirmDialog?.open && simpleConfirmError) {
        simpleConfirmError.textContent = err.message;
        simpleConfirmError.hidden = false;
        return;
      }
      if (outputLog) outputLog.textContent = "✗ " + err.message;
      openOutputModal(shellLine(args), "failed", "failed", true);
      showToast("failed", err.message, true, false);
    }
  }

  async function sendAnswer(answer) {
    if (!activeRunId) return;
    try {
      await api("/api/runs/" + encodeURIComponent(activeRunId) + "/answer", {
        method: "POST",
        body: JSON.stringify(answer),
      });
      if (askDialog?.open) askDialog.close();
    } catch (err) {
      appendLine("✗ " + err.message);
    }
  }

  function dialogFoot(cancelLabel, submitLabel, onCancel, danger = false) {
    const foot = document.createElement("div");
    foot.className = "moin-dialog-foot";
    const cancel = document.createElement("button");
    cancel.type = "button";
    cancel.className = "moin-button";
    cancel.dataset.quiet = "";
    cancel.dataset.compact = "";
    cancel.textContent = cancelLabel;
    cancel.addEventListener("click", onCancel);
    foot.appendChild(cancel);
    if (submitLabel) {
      const submit = document.createElement("button");
      submit.type = "submit";
      submit.className = "moin-button";
      submit.dataset.kind = danger ? "danger" : "primary";
      submit.dataset.compact = "";
      submit.textContent = submitLabel;
      foot.appendChild(submit);
    }
    return foot;
  }

  function showQuestion(q) {
    if (!askDialog || !askBody || !askTitle) return;
    if (q.confirm && autoConfirmRunId && activeRunId === autoConfirmRunId) {
      autoConfirmRunId = "";
      sendAnswer({ yes: true });
      return;
    }

    askBody.textContent = "";

    if (q.picker) {
      askTitle.textContent = "Choose";
      const desc = document.createElement("p");
      desc.className = "moin-dialog-desc";
      desc.textContent = q.picker.Question || "Pick one option to continue.";
      const list = document.createElement("div");
      list.className = "moin-dialog-list";
      (q.picker.Choices || []).forEach((choice, idx) => {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "moin-option";
        const name = document.createElement("span");
        name.textContent = choice.Name;
        btn.appendChild(name);
        if (choice.Hint) {
          const hint = document.createElement("span");
          hint.className = "moin-muted moin-small";
          hint.textContent = choice.Hint;
          btn.appendChild(hint);
        }
        btn.addEventListener("click", () => sendAnswer({ picked: idx + 1 }));
        list.appendChild(btn);
      });
      const foot = dialogFoot("Cancel", "", () => sendAnswer({ stopped: true }));
      askBody.append(desc, list, foot);
    } else if (q.input) {
      askTitle.textContent = q.input.Hidden ? "Enter secret" : "Enter value";
      const form = document.createElement("form");
      form.className = "moin-stack";
      form.dataset.gap = "4";
      const field = document.createElement("div");
      field.className = "moin-field";
      const desc = document.createElement("p");
      desc.className = "moin-dialog-desc";
      desc.textContent = q.input.Question || "Enter a value to continue.";
      const input = document.createElement("input");
      input.className = "moin-input";
      input.type = q.input.Hidden ? "password" : "text";
      input.value = q.input.Value || "";
      input.autocomplete = q.input.Hidden ? "new-password" : "off";
      field.append(desc, input);
      const foot = dialogFoot("Cancel", "Continue", () => sendAnswer({ stopped: true }));
      form.append(field, foot);
      form.addEventListener("submit", (event) => {
        event.preventDefault();
        sendAnswer({ text: input.value });
      });
      askBody.appendChild(form);
      setTimeout(() => input.focus(), 0);
    } else if (q.confirm) {
      askTitle.textContent = "Confirm";
      const form = document.createElement("form");
      form.className = "moin-stack";
      form.dataset.gap = "4";
      const desc = document.createElement("p");
      desc.className = "moin-dialog-desc";
      desc.textContent = q.confirm.Question || "Are you sure you want to continue?";
      const foot = dialogFoot("Cancel", "Confirm", () => sendAnswer({ yes: false }));
      form.append(desc, foot);
      form.addEventListener("submit", (event) => {
        event.preventDefault();
        sendAnswer({ yes: true });
      });
      askBody.appendChild(form);
    }

    if (!askDialog.open) askDialog.showModal();
  }

  function renderField(field, index) {
    const id = "modal-field-" + index;
    if (field.kind === "checkbox") {
      const label = document.createElement("label");
      label.className = "moin-check";
      const box = document.createElement("input");
      box.type = "checkbox";
      box.id = id;
      box.dataset.flagName = field.flag || "";
      box.dataset.flagBool = "1";
      const text = document.createElement("span");
      text.textContent = field.label;
      label.append(box, text);
      return label;
    }

    const wrap = document.createElement("div");
    wrap.className = "moin-field";
    const label = document.createElement("label");
    label.className = "moin-label";
    label.htmlFor = id;
    label.textContent = field.label;
    wrap.appendChild(label);

    let control;
    if (field.kind === "select") {
      control = document.createElement("select");
      control.className = "moin-select";
      for (const optVal of field.options || []) {
        const opt = document.createElement("option");
        opt.value = optVal;
        opt.textContent = optVal === "" ? "default (on / keep)" : optVal;
        control.appendChild(opt);
      }
      if (field.value) control.value = field.value;
    } else {
      control = document.createElement("input");
      control.className = "moin-input";
      control.type = field.kind === "password" ? "password" : "text";
      control.autocomplete = field.kind === "password" ? "new-password" : "off";
      if (field.placeholder) control.placeholder = field.placeholder;
      if (field.value) control.value = field.value;
    }
    control.id = id;
    control.dataset.fieldLabel = field.label;
    if (field.name) control.dataset.fieldName = field.name;
    if (field.required) control.required = true;
    if (field.secret) {
      control.dataset.secretField = "1";
      if (field.match_field) control.dataset.matchField = field.match_field;
    } else if (field.flag) {
      control.dataset.flagName = field.flag;
    } else {
      control.dataset.askField = "1";
    }
    if (field.split) control.dataset.askSplit = "1";
    wrap.appendChild(control);

    if (field.hint) {
      const hint = document.createElement("p");
      hint.className = "moin-hint";
      hint.textContent = field.hint;
      wrap.appendChild(hint);
    }
    return wrap;
  }

  function buildFormArgs(strict = false) {
    if (!activeModal || !formFields) return [];
    const args = [...(activeModal.command || [])];
    const extras = [];
    let split = false;

    for (const el of formFields.querySelectorAll("[data-ask-field]")) {
      const val = el.value.trim();
      if (strict && el.required && !val) {
        throw { field: el, msg: (el.dataset.fieldLabel || "Field") + " is required." };
      }
      if (!val) continue;
      if (el.dataset.askSplit === "1") {
        split = true;
        extras.push(...val.split(/\s+/));
      } else {
        extras.push(val);
      }
    }

    if (!split) args.push(...extras);
    if (activeModal.fixed) args.push(...activeModal.fixed);

    for (const el of formFields.querySelectorAll("[data-flag-name]")) {
      const name = el.dataset.flagName;
      if (!name) continue;
      if (el.dataset.flagBool === "1") {
        if (el.checked) args.push("--" + name);
        continue;
      }
      const val = el.value.trim();
      if (strict && el.required && !val) {
        throw { field: el, msg: (el.dataset.fieldLabel || name) + " is required." };
      }
      if (!val) continue;
      if (strict && val === "-") {
        throw { field: el, msg: "- is for a pipe. Name a file instead." };
      }
      args.push("--" + name, val);
    }

    if (split) args.push("--", ...extras);
    return args;
  }

  function buildFormInputs(strict = false) {
    if (!activeModal || !formFields) return [];
    const fileInput = formFields.querySelector('[data-flag-name="file"]');
    const hasFile = Boolean(fileInput && fileInput.value.trim());
    const isEnvSet =
      Array.isArray(activeModal.command) &&
      activeModal.command[0] === "env" &&
      activeModal.command[1] === "set";

    const inputs = [];
    const named = new Map();
    for (const el of formFields.querySelectorAll("[data-field-name]")) {
      named.set(el.dataset.fieldName, el.value);
    }

    if (strict && isEnvSet && !hasFile) {
      const nameEl = formFields.querySelector("[data-ask-field]");
      if (nameEl && !nameEl.value.trim()) {
        throw { field: nameEl, msg: (nameEl.dataset.fieldLabel || "Variable name") + " is required." };
      }
    }

    for (const el of formFields.querySelectorAll("[data-secret-field]")) {
      const val = el.value;
      if (strict && isEnvSet && hasFile) {
        continue;
      }
      if (strict && (el.required || (isEnvSet && !hasFile)) && val === "") {
        throw { field: el, msg: (el.dataset.fieldLabel || "Secret") + " is required." };
      }
      if (strict && el.dataset.matchField) {
        const expected = named.get(el.dataset.matchField);
        if (val !== expected) {
          throw { field: el, msg: "The two passwords do not match." };
        }
      }
      if (val !== "" || !isEnvSet) {
        inputs.push(val);
      }
    }
    return inputs;
  }

  function clearSecretFields() {
    if (!formFields) return;
    for (const el of formFields.querySelectorAll("[data-secret-field]")) {
      el.value = "";
    }
  }

  function updateFormPreview() {
    if (!formPreview || !formPreviewWrap || !activeModal) return;
    const args = buildFormArgs(false);
    formPreview.textContent = shellLine(args);
    formPreviewWrap.hidden = false;
  }

  function openActionModal(spec, fromPalette = false) {
    if (!formDialog || !formTitle || !formFields) return;
    activeModal = spec;
    formTitle.textContent = spec.title || "Action";
    if (formNote) {
      formNote.textContent = spec.note || "";
      formNote.hidden = !spec.note;
    }
    if (formContext) {
      formContext.textContent = spec.context || "";
      formContext.hidden = !spec.context;
    }
    if (formError) {
      formError.textContent = "";
      formError.hidden = true;
    }
    if (formBack) formBack.hidden = !fromPalette;
    if (formSubmit) {
      formSubmit.textContent = spec.submit || "Run";
      formSubmit.dataset.kind = spec.danger ? "danger" : "primary";
      formSubmit.disabled = Boolean(spec.confirm);
    }

    formFields.textContent = "";
    (spec.fields || []).forEach((field, idx) => {
      formFields.appendChild(renderField(field, idx));
    });

    if (spec.confirm) {
      const wrap = document.createElement("div");
      wrap.className = "moin-field";
      const header = document.createElement("div");
      header.className = "moin-row";
      header.dataset.between = "";
      header.dataset.gap = "2";
      const label = document.createElement("label");
      label.className = "moin-label moin-grow moin-break";
      label.htmlFor = "modal-confirm-inline";
      label.append("Type ");
      const code = document.createElement("code");
      code.id = "modal-confirm-inline-code";
      code.className = "moin-mono moin-strong";
      code.textContent = spec.confirm;
      label.append(code, " to confirm");
      const copyBtn = document.createElement("button");
      copyBtn.type = "button";
      copyBtn.className = "moin-copy";
      copyBtn.dataset.copy = "";
      copyBtn.dataset.copyTarget = "#modal-confirm-inline-code";
      copyBtn.setAttribute("aria-label", "Copy confirmation text");
      const copyIcon = document.createElement("i");
      copyIcon.className = "moin-icon moin-icon-copy";
      copyBtn.appendChild(copyIcon);
      const input = document.createElement("input");
      input.id = "modal-confirm-inline";
      input.className = "moin-input";
      input.type = "text";
      input.autocomplete = "off";
      input.spellcheck = false;
      input.addEventListener("input", () => {
        if (formSubmit) formSubmit.disabled = input.value !== spec.confirm;
      });
      header.append(label, copyBtn);
      wrap.append(header, input);
      formFields.appendChild(wrap);
    }

    updateFormPreview();
    if (paletteDialog?.open) paletteDialog.close();
    if (!formDialog.open) formDialog.showModal();
    const first = formFields.querySelector("input, select");
    if (first) setTimeout(() => first.focus(), 0);
  }

  formFields?.addEventListener("input", updateFormPreview);
  formFields?.addEventListener("change", updateFormPreview);
  formDialog?.addEventListener("close", clearSecretFields);

  function openConfirmModal(spec) {
    if (spec.tier === "simple" || !spec.match) {
      openSimpleConfirmModal(spec);
      return;
    }
    if (!confirmDialog || !confirmTitle || !confirmInput || !confirmSubmit) return;
    activeConfirm = spec;
    confirmTitle.textContent = spec.title || "Confirm";
    if (confirmNote) confirmNote.textContent = spec.note || "";
    if (confirmCode) confirmCode.textContent = spec.match || "";
    if (confirmPreview && confirmPreviewWrap) {
      confirmPreview.textContent = shellLine(spec.args || []);
      confirmPreviewWrap.hidden = false;
    }
    if (confirmError) {
      confirmError.textContent = "";
      confirmError.hidden = true;
    }
    confirmInput.value = "";
    confirmSubmit.textContent = spec.submit || "Delete";
    confirmSubmit.dataset.kind = spec.danger === false ? "primary" : "danger";
    confirmSubmit.disabled = true;
    if (!confirmDialog.open) confirmDialog.showModal();
    setTimeout(() => confirmInput.focus(), 0);
  }

  function openSimpleConfirmModal(spec) {
    if (!simpleConfirmDialog || !simpleConfirmTitle || !simpleConfirmSubmit) return;
    activeSimpleConfirm = spec;
    simpleConfirmTitle.textContent = spec.title || "Confirm";
    if (simpleConfirmNote) simpleConfirmNote.textContent = spec.note || "";
    if (simpleConfirmPreview && simpleConfirmPreviewWrap) {
      simpleConfirmPreview.textContent = shellLine(spec.args || []);
      simpleConfirmPreviewWrap.hidden = false;
    }
    if (simpleConfirmError) {
      simpleConfirmError.textContent = "";
      simpleConfirmError.hidden = true;
    }
    simpleConfirmSubmit.textContent = spec.submit || "Confirm";
    simpleConfirmSubmit.dataset.kind = spec.danger ? "danger" : "primary";
    if (!simpleConfirmDialog.open) simpleConfirmDialog.showModal();
    setTimeout(() => simpleConfirmSubmit.focus(), 0);
  }

  confirmInput?.addEventListener("input", () => {
    if (!confirmSubmit || !activeConfirm) return;
    confirmSubmit.disabled = confirmInput.value !== activeConfirm.match;
  });

  confirmForm?.addEventListener("submit", (event) => {
    event.preventDefault();
    if (!activeConfirm || confirmInput?.value !== activeConfirm.match) return;
    startRun(activeConfirm.args, true);
  });

  simpleConfirmForm?.addEventListener("submit", (event) => {
    event.preventDefault();
    if (!activeSimpleConfirm) return;
    startRun(activeSimpleConfirm.args, true);
  });

  async function loadCommands() {
    if (commands) return commands;
    const res = await api("/api/commands");
    commands = await res.json();
    return commands;
  }

  function commandLabel(cmd) {
    return (cmd.words || []).join(" ") || "overview";
  }

  function commandModalFromCLI(cmd) {
    const label = commandLabel(cmd);
    const fields = [];
    for (const ask of cmd.asks || []) {
      fields.push({
        label: ask.question,
        value: ask.value || "",
        split: Boolean(ask.split),
      });
    }
    for (const flag of cmd.flags || []) {
      if (!flag.value) {
        fields.push({
          label: "--" + flag.name + (flag.does ? " — " + flag.does : ""),
          flag: flag.name,
          kind: "checkbox",
        });
        continue;
      }
      let value = "";
      if (flag.name === "server" && pageServer) value = pageServer;
      if (flag.name === "app" && pageApp) value = pageApp;
      fields.push({
        label: flag.name,
        placeholder: flag.value,
        value,
        hint: flag.does || "",
        flag: flag.name,
      });
    }
    return {
      title: label,
      note: cmd.does || "",
      submit: "Run",
      command: cmd.words || [],
      fields,
    };
  }

  function renderPaletteList(query) {
    if (!paletteList || !commands) return;
    paletteList.textContent = "";
    const q = (query || "").trim().toLowerCase();
    for (const cmd of commands) {
      const label = commandLabel(cmd);
      if (q && !label.toLowerCase().includes(q) && !(cmd.does || "").toLowerCase().includes(q)) {
        continue;
      }
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "moin-option";
      const name = document.createElement("span");
      name.className = "moin-mono moin-strong";
      name.textContent = label;
      const does = document.createElement("span");
      does.className = "moin-muted moin-small moin-truncate";
      does.textContent = cmd.does || "";
      btn.append(name, does);
      btn.addEventListener("click", () => openActionModal(commandModalFromCLI(cmd), true));
      paletteList.appendChild(btn);
    }
  }

  async function openPalette() {
    if (!paletteDialog) return;
    await loadCommands();
    if (formDialog?.open) formDialog.close();
    paletteSearch.value = "";
    renderPaletteList("");
    if (!paletteDialog.open) paletteDialog.showModal();
    paletteSearch.focus();
  }

  formBack?.addEventListener("click", () => {
    if (formDialog?.open) formDialog.close();
    openPalette();
  });

  actionForm?.addEventListener("submit", (event) => {
    event.preventDefault();
    if (!activeModal) return;
    if (activeModal.confirm) {
      const inlineConfirm = document.getElementById("modal-confirm-inline");
      if (!inlineConfirm || inlineConfirm.value !== activeModal.confirm) return;
    }
    let args;
    let inputs;
    try {
      args = buildFormArgs(true);
      inputs = buildFormInputs(true);
    } catch (err) {
      formError.textContent = err.msg;
      formError.hidden = false;
      err.field?.focus();
      return;
    }
    clearSecretFields();
    startRun(args, Boolean(activeModal.confirm), inputs);
  });

  paletteSearch?.addEventListener("input", () => renderPaletteList(paletteSearch.value));

  document.addEventListener("input", (event) => {
    const masterFilter = event.target.closest("[data-master-filter]");
    if (!masterFilter) return;
    const q = masterFilter.value.trim().toLowerCase();
    for (const item of document.querySelectorAll("[data-master-item]")) {
      const hay = (item.dataset.search || item.textContent || "").toLowerCase();
      item.hidden = Boolean(q && !hay.includes(q));
    }
    for (const group of document.querySelectorAll("[data-master-group]")) {
      const items = [...group.querySelectorAll("[data-master-item]")];
      if (items.length === 0) continue;
      group.hidden = items.every((el) => el.hidden);
    }
  });

  document.addEventListener("click", (event) => {
    const pill = event.target.closest("[data-snap-filter]");
    if (!pill) return;
    const filter = pill.dataset.snapFilter || "all";
    for (const el of document.querySelectorAll("[data-snap-filter]")) {
      el.setAttribute("aria-pressed", el === pill ? "true" : "false");
    }
    let visible = 0;
    for (const row of document.querySelectorAll("[data-snap-row]")) {
      const target = row.dataset.snapTarget || "";
      const show = filter === "all" || target === filter || target === "both";
      row.hidden = !show;
      if (show) visible++;
    }
    const snapEmpty = document.querySelector("[data-snap-empty]");
    if (snapEmpty) snapEmpty.hidden = visible > 0;
  });

  const catalogSearch = document.querySelector("[data-catalog-search]");
  const catalogSort = document.querySelector("[data-catalog-sort]");
  const catalogGrouped = document.querySelector("[data-catalog-grouped]");
  const catalogFlat = document.querySelector("[data-catalog-flat]");
  const catalogFlatList = document.querySelector("[data-catalog-flat-list]");
  const catalogEmpty = document.querySelector("[data-catalog-empty]");
  let activeCatalogCat = "";

  function updateCatalog() {
    if (!catalogGrouped || !catalogFlat || !catalogFlatList) return;
    const q = (catalogSearch?.value || "").trim().toLowerCase();
    const sort = catalogSort?.value || "category";
    const items = [...catalogGrouped.querySelectorAll("[data-catalog-item]")];
    const matched = [];

    for (const item of items) {
      const catOk = !activeCatalogCat || item.dataset.category === activeCatalogCat;
      const qOk = !q || (item.dataset.search || "").includes(q);
      const show = catOk && qOk;
      item.hidden = !show;
      if (show) matched.push(item);
    }

    for (const group of catalogGrouped.querySelectorAll("[data-catalog-group]")) {
      const hasVisible = [...group.querySelectorAll("[data-catalog-item]")].some((el) => !el.hidden);
      group.hidden = !hasVisible;
    }

    const empty = matched.length === 0;
    if (catalogEmpty) catalogEmpty.hidden = !empty;

    if (sort === "category" || empty) {
      catalogGrouped.hidden = empty;
      catalogFlat.hidden = true;
      return;
    }

    matched.sort((a, b) => {
      const cmp = (a.dataset.name || "").localeCompare(b.dataset.name || "");
      return sort === "za" ? -cmp : cmp;
    });
    catalogFlatList.textContent = "";
    for (const item of matched) {
      const clone = item.cloneNode(true);
      clone.hidden = false;
      const note = clone.querySelector(".moin-item-note");
      if (note && item.dataset.category) {
        note.textContent = item.dataset.category + " · " + note.textContent;
      }
      catalogFlatList.appendChild(clone);
    }
    catalogGrouped.hidden = true;
    catalogFlat.hidden = false;
  }

  catalogSearch?.addEventListener("input", updateCatalog);
  catalogSort?.addEventListener("change", updateCatalog);
  document.addEventListener("click", (event) => {
    const pill = event.target.closest("[data-catalog-cat]");
    if (!pill) return;
    activeCatalogCat = pill.dataset.catalogCat || "";
    for (const el of document.querySelectorAll("[data-catalog-cat]")) {
      el.setAttribute("aria-pressed", el === pill ? "true" : "false");
    }
    updateCatalog();
  });

  for (const dialog of [formDialog, confirmDialog, simpleConfirmDialog, outputDialog, paletteDialog, shortcutsDialog, askDialog, quitDialog]) {
    dialog?.addEventListener("click", (event) => {
      if (event.target !== dialog) return;
      if (dialog === outputDialog) {
        dismissOutputDialog();
        return;
      }
      if (dialog === askDialog && activeRunId) {
        sendAnswer({ stopped: true });
      }
      dialog.close();
    });
  }

  outputDialog?.addEventListener("cancel", (event) => {
    event.preventDefault();
    dismissOutputDialog();
  });

  askDialog?.addEventListener("cancel", () => {
    if (activeRunId) {
      sendAnswer({ stopped: true });
    }
  });

  function isTyping(target) {
    if (!target) return false;
    const tag = target.tagName;
    return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || target.isContentEditable;
  }

  function anyModalOpen() {
    return [formDialog, confirmDialog, simpleConfirmDialog, outputDialog, paletteDialog, shortcutsDialog, askDialog, quitDialog].some((d) => d?.open);
  }

  function moveMasterSelection(delta) {
    const items = [...document.querySelectorAll("[data-master-item]")].filter((el) => !el.hidden && !el.closest("[hidden]"));
    if (items.length === 0) return;
    let idx = items.indexOf(document.activeElement);
    if (idx < 0) {
      idx = items.findIndex((el) => el.getAttribute("aria-current") === "true" || el.getAttribute("aria-pressed") === "true");
    }
    const next = idx < 0 ? 0 : Math.min(Math.max(idx + delta, 0), items.length - 1);
    items[next].focus();
  }

  document.addEventListener("keydown", (event) => {
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
      event.preventDefault();
      openPalette();
      return;
    }
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    if (isTyping(event.target) || anyModalOpen()) {
      if (event.key === "Escape" && shortcutsDialog?.open) shortcutsDialog.close();
      return;
    }
    if (event.key === "?") {
      event.preventDefault();
      if (shortcutsDialog) {
        if (shortcutsDialog.open) shortcutsDialog.close();
        else shortcutsDialog.showModal();
      }
      return;
    }
    if (event.key >= "1" && event.key <= "5") {
      const target = tabPaths[Number(event.key) - 1];
      if (target) {
        event.preventDefault();
        location.assign(target);
      }
      return;
    }
    if (event.key === "ArrowDown") {
      event.preventDefault();
      moveMasterSelection(1);
      return;
    }
    if (event.key === "ArrowUp") {
      event.preventDefault();
      moveMasterSelection(-1);
    }
  });

  document.addEventListener("click", async (event) => {
    if (event.target.closest("[data-open-palette]")) {
      openPalette();
      return;
    }
    if (event.target.closest("[data-output-copy]")) {
      copyText(outputLog?.textContent || "", event.target.closest("[data-output-copy]"));
      return;
    }
    if (event.target.closest("[data-toast-details]")) {
      if (outputDialog && !outputDialog.open) outputDialog.showModal();
      return;
    }
    if (event.target.closest("[data-toast-close]")) {
      if (toastEl) toastEl.hidden = true;
      return;
    }
    const modalBtn = event.target.closest("[data-open-modal]");
    if (modalBtn) {
      const spec = JSON.parse(modalBtn.dataset.openModal);
      openActionModal(spec, false);
      return;
    }
    const confirmBtn = event.target.closest("[data-confirm-modal]");
    if (confirmBtn) {
      const spec = JSON.parse(confirmBtn.dataset.confirmModal);
      openConfirmModal(spec);
      return;
    }
    const refreshLink = event.target.closest("a[href=\"?refresh=1\"]");
    if (refreshLink && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
      event.preventDefault();
      location.assign(refreshURL());
      return;
    }
    const subTabLink = event.target.closest("a[data-subtab-url]");
    if (
      subTabLink &&
      detailPane?.dataset.partialSwap === "true" &&
      !event.defaultPrevented &&
      event.button === 0 &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.shiftKey &&
      !event.altKey
    ) {
      event.preventDefault();
      selectSubTabLink(subTabLink, true);
      return;
    }
    const partialLink = event.target.closest("a[data-partial-url]");
    if (
      partialLink &&
      detailPane?.dataset.partialSwap === "true" &&
      !event.defaultPrevented &&
      event.button === 0 &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.shiftKey &&
      !event.altKey
    ) {
      event.preventDefault();
      selectPartialLink(partialLink, true);
      return;
    }
    const dialogClose = event.target.closest("[data-dialog-close]");
    if (dialogClose) {
      const dialog = dialogClose.closest("dialog");
      if (dialog === outputDialog) {
        dismissOutputDialog();
        return;
      }
      if (dialog === askDialog && activeRunId) {
        sendAnswer({ stopped: true });
      }
      dialog?.close();
      return;
    }
    const runBtn = event.target.closest("[data-run-args]");
    if (runBtn) {
      const args = JSON.parse(runBtn.dataset.runArgs);
      startRun(args);
      return;
    }
    if (event.target.closest("[data-output-reload]")) {
      location.assign(refreshURL());
      return;
    }
    if (event.target.closest("[data-output-cancel]") && activeRunId) {
      cancelledRunId = activeRunId;
      try {
        await api("/api/runs/" + encodeURIComponent(activeRunId) + "/cancel", { method: "POST" });
      } catch {}
      return;
    }
    if (event.target.closest("[data-stop-web]")) {
      if (quitDialog && !quitDialog.open) {
        quitDialog.showModal();
      }
      return;
    }
    if (event.target.closest("[data-confirm-quit]")) {
      if (quitDialog?.open) quitDialog.close();
      try {
        await api("/api/stop", { method: "POST" });
      } catch {}
      closeStream();
      sessionStorage.removeItem("moin-web-run");
      document.body.textContent = "";
      const main = document.createElement("main");
      main.className = "moin-page moin-content";
      const p = document.createElement("p");
      p.className = "moin-lead moin-center";
      p.textContent = "Stopped. Close this tab.";
      main.appendChild(p);
      document.body.appendChild(main);
    }
  });

  function setMasterCurrent(link) {
    for (const item of document.querySelectorAll("[data-master-item]")) {
      if (item === link) item.setAttribute("aria-current", "true");
      else item.removeAttribute("aria-current");
    }
    pageServer = link.dataset.itemServer || "";
    pageApp = link.dataset.itemApp || "";
    root.dataset.pageServer = pageServer;
    root.dataset.pageApp = pageApp;
  }

  function showDetailLoading(link) {
    if (!detailPane || !link) return;
    const name = link.dataset.itemName || link.dataset.itemApp || link.dataset.itemServer || "details";
    const meta = link.dataset.itemMeta || (link.dataset.itemApp ? link.dataset.itemServer || "" : "");
    const card = document.createElement("section");
    card.className = "moin-card";
    card.dataset.loadingCard = "1";
    const head = document.createElement("div");
    head.className = "moin-card-head";
    const heading = document.createElement("h2");
    heading.className = "moin-heading";
    heading.textContent = name;
    head.appendChild(heading);
    if (meta) {
      const metaEl = document.createElement("span");
      metaEl.className = "moin-small moin-muted";
      metaEl.textContent = meta;
      head.appendChild(metaEl);
    }
    const row = document.createElement("div");
    row.className = "moin-row";
    row.dataset.gap = "2";
    const dot = document.createElement("i");
    dot.className = "moin-dot";
    dot.dataset.state = "running";
    const label = document.createElement("span");
    label.className = "moin-small moin-muted";
    label.textContent = "Loading " + name + "…";
    row.append(dot, label);
    card.append(head, row);
    detailPane.replaceChildren(card);
  }

  function showDetailError(container, message) {
    if (!container) return;
    const notice = document.createElement("div");
    notice.className = "moin-notice";
    notice.dataset.state = "failed";
    notice.dataset.errorNotice = "1";
    notice.setAttribute("role", "status");
    const dot = document.createElement("i");
    dot.className = "moin-dot";
    dot.dataset.state = "failed";
    const text = document.createElement("div");
    text.className = "moin-notice-text";
    const strong = document.createElement("strong");
    strong.textContent = message || "Could not load details.";
    const hint = document.createElement("span");
    hint.className = "moin-small moin-muted";
    hint.textContent = "Click the item or tab again to retry.";
    text.append(strong, hint);
    notice.append(dot, text);
    container.replaceChildren(notice);
  }

  function loadLazyPartials(container, signal) {
    if (!container) return;
    const targets = [...container.querySelectorAll("[data-lazy-partial]")];
    for (const el of targets) {
      if (el.dataset.lazyStarted === "1") continue;
      const url = el.dataset.lazyPartial;
      if (!url) continue;
      el.dataset.lazyStarted = "1";
      api(url, signal ? { signal } : {})
        .then((res) => res.text())
        .then((html) => {
          if (signal?.aborted || !el.isConnected) return;
          if (detailPane?.contains(el)) detailLoadFailed = false;
          const tpl = document.createElement("template");
          tpl.innerHTML = html;
          el.replaceWith(tpl.content);
        })
        .catch((err) => {
          if (err.name === "AbortError" || signal?.aborted || !el.isConnected) return;
          if (detailPane?.contains(el)) detailLoadFailed = true;
          const text = el.querySelector(".moin-muted");
          if (text) text.textContent = err.message || "Could not load.";
          const dot = el.querySelector(".moin-dot");
          if (dot) dot.dataset.state = "failed";
        });
    }
  }

  function syncMasterFromDetail() {
    if (!detailPane) return;
    const active = document.querySelector("[data-master-item][aria-current=\"true\"]");
    if (!active) return;
    const appHead = detailPane.querySelector("[data-app-state]");
    if (appHead) {
      const dot = active.querySelector("[data-item-dot]");
      if (dot && appHead.dataset.appState) {
        dot.dataset.state = appHead.dataset.appState;
      }
      const tag = active.querySelector("[data-pending-tag]");
      if (tag) {
        const label = appHead.dataset.pendingLabel || "";
        tag.textContent = label;
        tag.title = appHead.dataset.pendingSummary || "";
        tag.hidden = !label;
      }
      const deployEl = active.querySelector("[data-app-deploy]") || active.querySelector(".moin-master-meta");
      if (deployEl && "appDeploy" in appHead.dataset) {
        const deploy = appHead.dataset.appDeploy || "";
        deployEl.textContent = deploy;
        deployEl.hidden = !deploy;
      }
      return;
    }
    const serverHead = detailPane.querySelector("[data-server-state]");
    if (serverHead) {
      const dot = active.querySelector("[data-item-dot]");
      if (dot && serverHead.dataset.serverState) {
        dot.dataset.state = serverHead.dataset.serverState;
      }
      const cloudEl = active.querySelector("[data-server-cloud]");
      if (cloudEl) cloudEl.hidden = serverHead.dataset.serverCloud !== "true";
      const tailnetEl = active.querySelector("[data-server-tailnet]");
      if (tailnetEl) tailnetEl.hidden = serverHead.dataset.serverTailnet !== "true";
      const sshEl = active.querySelector("[data-server-ssh]");
      if (sshEl) sshEl.hidden = serverHead.dataset.serverSsh !== "true";
    }
  }

  function clearDetailLoadingTimer() {
    if (detailLoadingTimer) {
      clearTimeout(detailLoadingTimer);
      detailLoadingTimer = null;
    }
  }

  async function loadDetailPartial(url, options = {}) {
    if (!detailPane || !url) return;
    detailAbort?.abort();
    detailLazyAbort?.abort();
    detailLazyAbort = null;
    clearDetailLoadingTimer();
    const controller = new AbortController();
    detailAbort = controller;
    detailPane.setAttribute("aria-busy", "true");
    let showedLoading = false;
    if (options.loadingLink) {
      detailLoadingTimer = setTimeout(() => {
        if (detailAbort === controller) {
          showedLoading = true;
          showDetailLoading(options.loadingLink);
        }
      }, 120);
    }
    try {
      const res = await api(url, { signal: controller.signal });
      const html = await res.text();
      if (detailAbort !== controller) return;
      clearDetailLoadingTimer();
      detailLoadFailed = false;
      detailPane.innerHTML = html;
      syncMasterFromDetail();
      detailLazyAbort = new AbortController();
      loadLazyPartials(detailPane, detailLazyAbort.signal);
    } catch (err) {
      if (err.name === "AbortError" || detailAbort !== controller) return;
      clearDetailLoadingTimer();
      detailLoadFailed = true;
      const msg = err.message || "Could not load details";
      if (showedLoading || detailPane.querySelector("[data-loading-card], [data-error-notice]")) {
        showDetailError(detailPane, msg);
      }
      showToast("failed", msg, false, true);
    } finally {
      if (detailAbort === controller) {
        clearDetailLoadingTimer();
        detailPane.removeAttribute("aria-busy");
        detailAbort = null;
      }
    }
  }

  async function loadSubTabBody(url, label) {
    if (!detailPane || !url) return;
    const body = detailPane.querySelector("[data-subtab-body]");
    if (!body) {
      loadDetailPartial(url);
      return;
    }
    detailAbort?.abort();
    detailLazyAbort?.abort();
    detailLazyAbort = null;
    clearDetailLoadingTimer();
    const controller = new AbortController();
    detailAbort = controller;
    body.setAttribute("aria-busy", "true");
    let showedLoading = false;
    if (label) {
      detailLoadingTimer = setTimeout(() => {
        if (detailAbort === controller) {
          showedLoading = true;
          showSubTabLoading(label);
        }
      }, 120);
    }
    try {
      const res = await api(withBodyParam(url), { signal: controller.signal });
      const html = await res.text();
      if (detailAbort !== controller) return;
      clearDetailLoadingTimer();
      detailLoadFailed = false;
      body.innerHTML = html;
      detailLazyAbort = new AbortController();
      loadLazyPartials(body, detailLazyAbort.signal);
    } catch (err) {
      if (err.name === "AbortError" || detailAbort !== controller) return;
      clearDetailLoadingTimer();
      detailLoadFailed = true;
      const msg = err.message || "Could not load section";
      if (showedLoading || body.querySelector("[data-loading-card], [data-error-notice]") || label) {
        showDetailError(body, msg);
      }
      showToast("failed", msg, false, true);
    } finally {
      if (detailAbort === controller) {
        clearDetailLoadingTimer();
        body.removeAttribute("aria-busy");
        detailAbort = null;
      }
    }
  }

  function setSubTabCurrent(tab) {
    pageSubTab = tab || "overview";
    if (detailPane) detailPane.dataset.activeTab = pageSubTab;
    for (const el of document.querySelectorAll("[data-subtab]")) {
      if (el.dataset.subtab === pageSubTab) el.setAttribute("aria-current", "page");
      else el.removeAttribute("aria-current");
    }
  }

  function showSubTabLoading(label) {
    const body = detailPane?.querySelector("[data-subtab-body]");
    if (!body) return;
    const card = document.createElement("section");
    card.className = "moin-card";
    card.dataset.loadingCard = "1";
    const head = document.createElement("div");
    head.className = "moin-card-head";
    const heading = document.createElement("h2");
    heading.className = "moin-heading";
    heading.textContent = label || "Loading";
    head.appendChild(heading);
    const row = document.createElement("div");
    row.className = "moin-row";
    row.dataset.gap = "2";
    const dot = document.createElement("i");
    dot.className = "moin-dot";
    dot.dataset.state = "running";
    const text = document.createElement("span");
    text.className = "moin-small moin-muted";
    text.textContent = "Loading " + (label || "details").toLowerCase() + "…";
    row.append(dot, text);
    card.append(head, row);
    body.replaceChildren(card);
  }

  function selectSubTabLink(link, push) {
    const subtabUrl = link.dataset.subtabUrl;
    const tab = link.dataset.subtab || "overview";
    if (!subtabUrl) return;
    if (tab === pageSubTab && !detailAbort && !detailLoadFailed) return;
    setSubTabCurrent(tab);
    if (push) {
      const nextUrl = new URL(location.href);
      nextUrl.searchParams.set("tab", tab);
      nextUrl.searchParams.delete("refresh");
      history.pushState(
        { partialUrl: subtabUrl, server: pageServer, app: pageApp, tab },
        "",
        nextUrl.pathname + nextUrl.search,
      );
    }
    loadSubTabBody(subtabUrl, tab === "overview" ? "" : link.textContent?.trim());
  }

  function selectPartialLink(link, push) {
    const partialUrl = link.dataset.partialUrl;
    if (!partialUrl) return;
    const nextServer = link.dataset.itemServer || "";
    const nextApp = link.dataset.itemApp || "";
    if (nextServer === pageServer && nextApp === pageApp && pageSubTab === "overview" && !detailAbort && !detailLoadFailed) {
      return;
    }
    const overviewUrl = withTabParam(partialUrl, "overview");
    setMasterCurrent(link);
    setSubTabCurrent("overview");
    if (link.dataset.itemName) {
      document.title = link.dataset.itemName + " · " + binName;
    }
    if (push) {
      history.pushState(
        { partialUrl: overviewUrl, server: pageServer, app: pageApp, tab: "overview" },
        "",
        link.getAttribute("href"),
      );
    }
    loadDetailPartial(overviewUrl, { loadingLink: link });
  }

  function findMasterLink(server, app) {
    return [...document.querySelectorAll("a[data-partial-url]")].find(
      (el) => (el.dataset.itemServer || "") === (server || "") && (el.dataset.itemApp || "") === (app || ""),
    );
  }

  function resolvePopstateTarget(state) {
    if (state?.partialUrl) {
      return {
        partialUrl: state.partialUrl,
        server: state.server || "",
        app: state.app || "",
        tab: state.tab || "overview",
        link: findMasterLink(state.server, state.app),
      };
    }
    const params = new URLSearchParams(location.search);
    const tab = params.get("tab") || "overview";
    const queryServer = params.get("server") || "";
    const queryApp = params.get("app") || "";
    const queryMatch = queryServer || queryApp ? findMasterLink(queryServer, queryApp) : null;
    const pathMatch = [...document.querySelectorAll("a[data-partial-url]")].find(
      (el) => el.getAttribute("href") === location.pathname,
    );
    const link = queryMatch || pathMatch || document.querySelector("a[data-partial-url]");
    if (!link) return null;
    return {
      partialUrl: withTabParam(link.dataset.partialUrl, tab),
      server: link.dataset.itemServer || "",
      app: link.dataset.itemApp || "",
      tab,
      link,
    };
  }

  window.addEventListener("popstate", (event) => {
    if (detailPane?.dataset.partialSwap !== "true") return;
    const target = resolvePopstateTarget(event.state);
    if (!target) return;
    const sameItem =
      target.server === pageServer &&
      target.app === pageApp &&
      Boolean(detailPane.querySelector("[data-subtab-body]"));
    if (sameItem) {
      setSubTabCurrent(target.tab);
      loadSubTabBody(target.partialUrl, "");
      return;
    }
    if (target.link) {
      setMasterCurrent(target.link);
      if (target.link.dataset.itemName) {
        document.title = target.link.dataset.itemName + " · " + binName;
      }
    }
    setSubTabCurrent(target.tab);
    loadDetailPartial(target.partialUrl);
  });

  if (detailPane?.dataset.partialSwap === "true") {
    const initialUrl = activePartialUrl();
    if (initialUrl) {
      history.replaceState(
        { partialUrl: initialUrl, server: pageServer, app: pageApp, tab: pageSubTab },
        "",
        location.pathname + location.search,
      );
    }
    detailLazyAbort = new AbortController();
    loadLazyPartials(detailPane, detailLazyAbort.signal);
  }
  loadLazyPartials(document, null);

  if (activeRunId) {
    connectRun(activeRunId, root.dataset.activeLine || "Running", []);
  }
})();
