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

function lastSummaryLine(lines, fallback) {
  for (let i = lines.length - 1; i >= 0; i--) {
    const line = lines[i].trim();
    if (line.startsWith("✓ ") || line.startsWith("✗ ")) return line.slice(2);
  }
  return fallback || "Done";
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
  cancel.textContent = cancelLabel;
  cancel.addEventListener("click", onCancel);
  foot.appendChild(cancel);
  if (submitLabel) {
    const submit = document.createElement("button");
    submit.type = "submit";
    submit.className = "moin-button";
    submit.dataset.kind = danger ? "danger" : "primary";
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
