(() => {
  const root = document.querySelector("[data-web-csrf]");
  if (!root) return;
  if (location.search === "?refresh=1") {
    history.replaceState(null, "", location.pathname);
  }
  const csrf = root.dataset.webCsrf;
  const pageServer = root.dataset.pageServer || "";
  const pageApp = root.dataset.pageApp || "";

  const consoleEl = document.getElementById("web-console");
  const consoleTitle = consoleEl?.querySelector("[data-console-title]");
  const consoleDot = consoleEl?.querySelector("[data-console-dot]");
  const consoleState = consoleEl?.querySelector("[data-console-state]");
  const consoleBody = document.getElementById("web-console-body");
  const cancelBtn = consoleEl?.querySelector("[data-console-cancel]");
  const closeBtn = consoleEl?.querySelector("[data-console-close]");
  const reloadBtn = consoleEl?.querySelector("[data-console-reload]");

  const formDialog = document.getElementById("form-dialog");
  const formTitle = document.getElementById("form-dialog-title");
  const actionForm = document.getElementById("action-form");
  const formNote = document.getElementById("form-note");
  const formContext = document.getElementById("form-context");
  const formFields = document.getElementById("form-fields");
  const formError = document.getElementById("form-error");
  const formBack = document.getElementById("form-back");
  const formSubmit = document.getElementById("form-submit");

  const confirmDialog = document.getElementById("confirm-dialog");
  const confirmTitle = document.getElementById("confirm-dialog-title");
  const confirmForm = confirmDialog?.querySelector("[data-confirm-form]");
  const confirmNote = confirmDialog?.querySelector("[data-confirm-note]");
  const confirmCode = confirmDialog?.querySelector("[data-confirm-code]");
  const confirmInput = confirmDialog?.querySelector("[data-confirm-input]");
  const confirmError = confirmDialog?.querySelector("[data-confirm-error]");
  const confirmSubmit = confirmDialog?.querySelector("[data-confirm-submit]");

  const paletteDialog = document.getElementById("palette-dialog");
  const paletteSearch = document.getElementById("palette-search");
  const paletteList = document.getElementById("palette-list");

  const askDialog = document.getElementById("ask-dialog");
  const askTitle = document.getElementById("ask-dialog-title");
  const askBody = document.getElementById("ask-body");

  let commands = null;
  let activeRunId = root.dataset.activeRun || sessionStorage.getItem("moin-web-run") || "";
  let activeRunReads = false;
  let autoConfirmRunId = "";
  let stream = null;
  let activeModal = null;
  let activeConfirm = null;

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

  function setConsoleState(state, text, reads = false) {
    if (!consoleEl) return;
    consoleDot.dataset.state = state;
    consoleState.textContent = text;
    const running = state === "running";
    if (cancelBtn) cancelBtn.hidden = !running;
    if (closeBtn) closeBtn.hidden = running;
    if (reloadBtn) reloadBtn.hidden = running || reads || state === "failed";
  }

  function showConsole(title, state, text) {
    if (!consoleEl) return;
    consoleEl.hidden = false;
    consoleTitle.textContent = title;
    consoleBody.textContent = "";
    setConsoleState(state, text);
    const rect = consoleEl.getBoundingClientRect();
    if (rect.top < 0 || rect.top > window.innerHeight * 0.6) {
      consoleEl.scrollIntoView({ behavior: "smooth", block: "nearest" });
    }
  }

  function appendLine(line) {
    if (!consoleBody) return;
    consoleBody.textContent += (consoleBody.textContent ? "\n" : "") + line;
    consoleBody.scrollTop = consoleBody.scrollHeight;
  }

  function closeStream() {
    if (stream) {
      stream.close();
      stream = null;
    }
  }

  function connectRun(id, line) {
    closeStream();
    activeRunId = id;
    sessionStorage.setItem("moin-web-run", id);
    showConsole(line || "Running", "running", "running");

    const es = new EventSource("/api/runs/" + encodeURIComponent(id) + "/events");
    stream = es;

    es.addEventListener("snapshot", (event) => {
      const snap = JSON.parse(event.data);
      activeRunReads = Boolean(snap.reads);
      consoleTitle.textContent = snap.line;
      consoleBody.textContent = (snap.lines || []).join("\n");
      consoleBody.scrollTop = consoleBody.scrollHeight;
      if (snap.ended) {
        finishRun(snap.err, snap.took_ms, activeRunReads, snap.lines || []);
      } else {
        setConsoleState("running", "running", activeRunReads);
        if (snap.pending) showQuestion(snap.pending);
      }
    });

    es.addEventListener("output", (event) => {
      const data = JSON.parse(event.data);
      appendLine(data.line);
    });

    es.addEventListener("question", (event) => {
      const data = JSON.parse(event.data);
      if (data.question) showQuestion(data.question);
    });

    es.addEventListener("question_clear", () => {
      if (askDialog?.open) askDialog.close();
    });

    es.addEventListener("ended", (event) => {
      const data = JSON.parse(event.data);
      const lines = (consoleBody?.textContent || "").split("\n").filter(Boolean);
      finishRun(data.err, data.took_ms, activeRunReads, lines);
    });

    es.onerror = () => {
      if (stream === es) closeStream();
    };
  }

  function isQuietOutput(lines) {
    return lines.every((line) => line === "" || line.startsWith("→ ") || line.startsWith("✓ "));
  }

  function finishRun(errText, tookMs, reads, lines) {
    closeStream();
    sessionStorage.removeItem("moin-web-run");
    autoConfirmRunId = "";
    if (askDialog?.open) askDialog.close();
    const took = tookMs ? " · " + (tookMs / 1000).toFixed(1) + "s" : "";
    if (errText) {
      setConsoleState("failed", "failed" + took, reads);
      appendLine("✗ " + errText);
      return;
    }
    setConsoleState("live", "done" + took, reads);
    if (!reads && isQuietOutput(lines) && lines.length > 0) {
      setTimeout(() => location.assign(location.pathname + "?refresh=1"), 400);
    }
  }

  async function startRun(args, autoConfirm = false) {
    try {
      const res = await api("/api/run", {
        method: "POST",
        body: JSON.stringify({ args }),
      });
      const snap = await res.json();
      autoConfirmRunId = autoConfirm ? snap.id : "";
      connectRun(snap.id, snap.line);
      if (paletteDialog?.open) paletteDialog.close();
      if (formDialog?.open) formDialog.close();
      if (confirmDialog?.open) confirmDialog.close();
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
      showConsole(args.join(" "), "failed", "failed");
      appendLine("✗ " + err.message);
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
        opt.textContent = optVal;
        control.appendChild(opt);
      }
    } else {
      control = document.createElement("input");
      control.className = "moin-input";
      control.type = "text";
      control.autocomplete = "off";
      if (field.placeholder) control.placeholder = field.placeholder;
      if (field.value) control.value = field.value;
    }
    control.id = id;
    control.dataset.fieldLabel = field.label;
    if (field.required) control.required = true;
    if (field.flag) control.dataset.flagName = field.flag;
    if (!field.flag) control.dataset.askField = "1";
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
      const label = document.createElement("label");
      label.className = "moin-label";
      label.htmlFor = "modal-confirm-inline";
      label.append("Type ");
      const code = document.createElement("code");
      code.className = "moin-mono moin-strong";
      code.textContent = spec.confirm;
      label.append(code, " to confirm");
      const input = document.createElement("input");
      input.id = "modal-confirm-inline";
      input.className = "moin-input";
      input.type = "text";
      input.autocomplete = "off";
      input.spellcheck = false;
      input.addEventListener("input", () => {
        if (formSubmit) formSubmit.disabled = input.value !== spec.confirm;
      });
      wrap.append(label, input);
      formFields.appendChild(wrap);
    }

    if (paletteDialog?.open) paletteDialog.close();
    if (!formDialog.open) formDialog.showModal();
    const first = formFields.querySelector("input, select");
    if (first) setTimeout(() => first.focus(), 0);
  }

  function openConfirmModal(spec) {
    if (!confirmDialog || !confirmTitle || !confirmInput || !confirmSubmit) return;
    activeConfirm = spec;
    confirmTitle.textContent = spec.title || "Confirm";
    if (confirmNote) confirmNote.textContent = spec.note || "";
    if (confirmCode) confirmCode.textContent = spec.match || "";
    if (confirmError) {
      confirmError.textContent = "";
      confirmError.hidden = true;
    }
    confirmInput.value = "";
    confirmSubmit.textContent = spec.submit || "Delete";
    confirmSubmit.disabled = true;
    if (!confirmDialog.open) confirmDialog.showModal();
    setTimeout(() => confirmInput.focus(), 0);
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

    const args = [...(activeModal.command || [])];
    const extras = [];
    let split = false;

    for (const el of formFields.querySelectorAll("[data-ask-field]")) {
      const val = el.value.trim();
      if (el.required && !val) {
        formError.textContent = (el.dataset.fieldLabel || "Field") + " is required.";
        formError.hidden = false;
        el.focus();
        return;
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
      if (el.required && !val) {
        formError.textContent = (el.dataset.fieldLabel || name) + " is required.";
        formError.hidden = false;
        el.focus();
        return;
      }
      if (!val) continue;
      if (val === "-") {
        formError.textContent = "- is for a pipe. Name a file instead.";
        formError.hidden = false;
        return;
      }
      args.push("--" + name, val);
    }

    if (split) args.push("--", ...extras);
    startRun(args, Boolean(activeModal.confirm));
  });

  paletteSearch?.addEventListener("input", () => renderPaletteList(paletteSearch.value));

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

  for (const dialog of [formDialog, confirmDialog, paletteDialog, askDialog]) {
    dialog?.addEventListener("click", (event) => {
      if (event.target !== dialog) return;
      if (dialog === askDialog && activeRunId) {
        sendAnswer({ stopped: true });
      }
      dialog.close();
    });
  }

  askDialog?.addEventListener("cancel", () => {
    if (activeRunId) {
      sendAnswer({ stopped: true });
    }
  });

  document.addEventListener("keydown", (event) => {
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
      event.preventDefault();
      openPalette();
    }
  });

  document.addEventListener("click", async (event) => {
    if (event.target.closest("[data-open-palette]")) {
      openPalette();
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
    const dialogClose = event.target.closest("[data-dialog-close]");
    if (dialogClose) {
      const dialog = dialogClose.closest("dialog");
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
    if (event.target.closest("[data-console-reload]")) {
      location.assign(location.pathname + "?refresh=1");
      return;
    }
    if (event.target.closest("[data-console-cancel]") && activeRunId) {
      await api("/api/runs/" + encodeURIComponent(activeRunId) + "/cancel", { method: "POST" });
      return;
    }
    if (event.target.closest("[data-console-close]")) {
      if (consoleEl) consoleEl.hidden = true;
      sessionStorage.removeItem("moin-web-run");
      return;
    }
    if (event.target.closest("[data-stop-web]")) {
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

  if (activeRunId) {
    connectRun(activeRunId, "Running");
  }
})();
