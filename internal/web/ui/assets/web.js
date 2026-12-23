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

  const paletteDialog = document.getElementById("palette-dialog");
  const paletteSearch = document.getElementById("palette-search");
  const paletteList = document.getElementById("palette-list");
  const commandForm = document.getElementById("command-form");
  const commandFormTitle = document.getElementById("command-form-title");
  const commandFormFields = document.getElementById("command-form-fields");
  const commandFormError = document.getElementById("command-form-error");
  const commandFormBack = document.getElementById("command-form-back");

  const askDialog = document.getElementById("ask-dialog");
  const askBody = document.getElementById("ask-body");

  let commands = null;
  let activeRunId = root.dataset.activeRun || sessionStorage.getItem("moin-web-run") || "";
  let activeRunReads = false;
  let stream = null;
  let selectedCommand = null;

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
    consoleEl.scrollIntoView({ behavior: "smooth", block: "nearest" });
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
      if (stream === es) {
        closeStream();
      }
    };
  }

  function isQuietOutput(lines) {
    return lines.every((line) => line === "" || line.startsWith("→ ") || line.startsWith("✓ "));
  }

  function finishRun(errText, tookMs, reads, lines) {
    closeStream();
    sessionStorage.removeItem("moin-web-run");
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

  async function startRun(args) {
    try {
      const res = await api("/api/run", {
        method: "POST",
        body: JSON.stringify({ args }),
      });
      const snap = await res.json();
      connectRun(snap.id, snap.line);
      if (paletteDialog?.open) paletteDialog.close();
    } catch (err) {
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

  function showQuestion(q) {
    if (!askDialog || !askBody) return;
    askBody.textContent = "";
    const titleEl = document.getElementById("ask-dialog-title");

    if (q.picker) {
      titleEl.textContent = q.picker.Question || "Choose";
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
      const stopBtn = document.createElement("button");
      stopBtn.type = "button";
      stopBtn.className = "moin-button";
      stopBtn.textContent = "Cancel";
      stopBtn.addEventListener("click", () => sendAnswer({ stopped: true }));
      askBody.append(list, stopBtn);
    } else if (q.input) {
      titleEl.textContent = q.input.Question || "Input";
      const form = document.createElement("form");
      form.className = "moin-stack";
      form.dataset.gap = "3";
      const input = document.createElement("input");
      input.className = "moin-input";
      input.type = q.input.Hidden ? "password" : "text";
      input.value = q.input.Value || "";
      input.autocomplete = q.input.Hidden ? "new-password" : "off";
      const row = document.createElement("div");
      row.className = "moin-row";
      row.dataset.end = "";
      row.dataset.gap = "2";
      const cancel = document.createElement("button");
      cancel.type = "button";
      cancel.className = "moin-button";
      cancel.textContent = "Cancel";
      cancel.addEventListener("click", () => sendAnswer({ stopped: true }));
      const submit = document.createElement("button");
      submit.type = "submit";
      submit.className = "moin-button";
      submit.dataset.kind = "primary";
      submit.textContent = "Submit";
      row.append(cancel, submit);
      form.append(input, row);
      form.addEventListener("submit", (event) => {
        event.preventDefault();
        sendAnswer({ text: input.value });
      });
      askBody.appendChild(form);
      setTimeout(() => input.focus(), 0);
    } else if (q.confirm) {
      titleEl.textContent = q.confirm.Question || "Confirm";
      const row = document.createElement("div");
      row.className = "moin-row";
      row.dataset.end = "";
      row.dataset.gap = "2";
      const no = document.createElement("button");
      no.type = "button";
      no.className = "moin-button";
      no.textContent = "No";
      no.addEventListener("click", () => sendAnswer({ yes: false }));
      const yes = document.createElement("button");
      yes.type = "button";
      yes.className = "moin-button";
      yes.dataset.kind = "primary";
      yes.textContent = "Yes";
      yes.addEventListener("click", () => sendAnswer({ yes: true }));
      row.append(no, yes);
      askBody.appendChild(row);
    }

    if (!askDialog.open) askDialog.showModal();
  }

  async function loadCommands() {
    if (commands) return commands;
    const res = await api("/api/commands");
    commands = await res.json();
    return commands;
  }

  function commandLabel(cmd) {
    return (cmd.words || []).join(" ") || "overview";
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
      does.className = "moin-muted moin-small";
      does.textContent = cmd.does || "";
      btn.append(name, does);
      btn.addEventListener("click", () => openCommandForm(cmd));
      paletteList.appendChild(btn);
    }
  }

  function openCommandForm(cmd, presetFlags = {}) {
    selectedCommand = cmd;
    paletteSearch.hidden = true;
    paletteList.hidden = true;
    commandForm.hidden = false;
    commandFormTitle.textContent = commandLabel(cmd);
    commandFormError.hidden = true;
    commandFormError.textContent = "";
    commandFormFields.textContent = "";

    for (const ask of cmd.asks || []) {
      const wrap = document.createElement("label");
      wrap.className = "moin-dialog-field";
      const span = document.createElement("span");
      span.className = "moin-small moin-muted";
      span.textContent = ask.question;
      const input = document.createElement("input");
      input.className = "moin-input";
      input.type = "text";
      input.value = ask.value || "";
      input.dataset.askSplit = ask.split ? "1" : "";
      input.dataset.askField = "1";
      wrap.append(span, input);
      commandFormFields.appendChild(wrap);
    }

    for (const flag of cmd.flags || []) {
      if (!flag.value) {
        const label = document.createElement("label");
        label.className = "moin-row";
        label.dataset.gap = "2";
        const box = document.createElement("input");
        box.type = "checkbox";
        box.dataset.flagName = flag.name;
        box.dataset.flagBool = "1";
        if (presetFlags[flag.name] === "true") box.checked = true;
        const text = document.createElement("span");
        text.className = "moin-text";
        text.textContent = "--" + flag.name + (flag.does ? " · " + flag.does : "");
        label.append(box, text);
        commandFormFields.appendChild(label);
        continue;
      }
      const wrap = document.createElement("label");
      wrap.className = "moin-dialog-field";
      const span = document.createElement("span");
      span.className = "moin-small moin-muted";
      span.textContent = "--" + flag.name + " " + flag.value + (flag.does ? " · " + flag.does : "");
      const input = document.createElement("input");
      input.className = "moin-input";
      input.type = "text";
      input.dataset.flagName = flag.name;
      if (presetFlags[flag.name]) {
        input.value = presetFlags[flag.name];
      } else if (flag.name === "server" && pageServer) {
        input.value = pageServer;
      } else if (flag.name === "app" && pageApp) {
        input.value = pageApp;
      }
      wrap.append(span, input);
      commandFormFields.appendChild(wrap);
    }
  }

  function showPaletteSearch() {
    selectedCommand = null;
    commandForm.hidden = true;
    paletteSearch.hidden = false;
    paletteList.hidden = false;
    paletteSearch.focus();
  }

  async function openPalette() {
    if (!paletteDialog) return;
    await loadCommands();
    showPaletteSearch();
    paletteSearch.value = "";
    renderPaletteList("");
    if (!paletteDialog.open) paletteDialog.showModal();
    paletteSearch.focus();
  }

  async function openCommandByName(name, presetFlags = {}) {
    if (!paletteDialog) return;
    await loadCommands();
    const match = commands.find((cmd) => commandLabel(cmd) === name);
    if (!match) {
      openPalette();
      return;
    }
    openCommandForm(match, presetFlags);
    if (!paletteDialog.open) paletteDialog.showModal();
  }

  askDialog?.addEventListener("cancel", () => {
    if (activeRunId) {
      sendAnswer({ stopped: true });
    }
  });

  commandFormBack?.addEventListener("click", showPaletteSearch);

  commandForm?.addEventListener("submit", (event) => {
    event.preventDefault();
    if (!selectedCommand) return;
    const args = [...(selectedCommand.words || [])];
    const extras = [];
    let split = false;
    for (const input of commandFormFields.querySelectorAll("[data-ask-field]")) {
      const val = input.value.trim();
      if (!val) continue;
      if (input.dataset.askSplit === "1") {
        split = true;
        extras.push(...val.split(/\s+/));
      } else {
        extras.push(val);
      }
    }
    if (!split) args.push(...extras);
    for (const el of commandFormFields.querySelectorAll("[data-flag-name]")) {
      const name = el.dataset.flagName;
      if (el.dataset.flagBool === "1") {
        if (el.checked) args.push("--" + name);
        continue;
      }
      const val = el.value.trim();
      if (!val) continue;
      if (val === "-") {
        commandFormError.textContent = "- is for a pipe. Name a file instead.";
        commandFormError.hidden = false;
        return;
      }
      args.push("--" + name, val);
    }
    if (split) args.push("--", ...extras);
    startRun(args);
  });

  paletteSearch?.addEventListener("input", () => renderPaletteList(paletteSearch.value));

  const catalogFilter = document.querySelector("[data-catalog-filter]");
  catalogFilter?.addEventListener("input", () => {
    const q = catalogFilter.value.trim().toLowerCase();
    for (const row of document.querySelectorAll("[data-catalog-row]")) {
      const hay = (row.dataset.catalogRow || "").toLowerCase();
      row.hidden = q !== "" && !hay.includes(q);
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
    const cmdBtn = event.target.closest("[data-open-command]");
    if (cmdBtn) {
      let presetFlags = {};
      if (cmdBtn.dataset.openFlags) {
        try {
          presetFlags = JSON.parse(cmdBtn.dataset.openFlags);
        } catch {}
      }
      openCommandByName(cmdBtn.dataset.openCommand, presetFlags);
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
