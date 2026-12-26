let activeQuestionId = "";

function setOutputState(state, text, reads = false) {
  if (!outputDialog) return;
  if (outputDot) outputDot.dataset.state = state;
  if (outputState) outputState.textContent = text;
  const running = state === "running";
  if (outputCancel) {
    outputCancel.disabled = false;
    outputCancel.hidden = !running || reads;
  }
  if (outputReload) outputReload.hidden = running || reads || state === "failed";
}

function openOutputModal(title, state, text, reads = false) {
  if (!outputDialog) return;
  if (outputTitle) outputTitle.textContent = title || "Output";
  setOutputState(state, text, reads);
  if (!outputDialog.open) outputDialog.showModal();
}

function shouldAutoScroll() {
  const joined = (activeRunArgs || []).join(" ");
  return joined.includes("--follow") || joined.includes("--watch") || !activeRunReads;
}

const MAX_OUTPUT_LINES = 10000;

function appendLine(line) {
  if (!outputLog) return;
  const prefix = outputLog.childNodes.length > 0 ? "\n" : "";
  outputLog.appendChild(document.createTextNode(prefix + line));
  while (outputLog.childNodes.length > MAX_OUTPUT_LINES) {
    outputLog.removeChild(outputLog.firstChild);
    if (outputLog.firstChild && outputLog.firstChild.nodeValue?.startsWith("\n")) {
      outputLog.firstChild.nodeValue = outputLog.firstChild.nodeValue.slice(1);
    }
  }
  if (shouldAutoScroll()) outputLog.scrollTop = outputLog.scrollHeight;
  const askPre = askDialog?.open ? askBody?.querySelector("[data-ask-output]") : null;
  if (askPre) {
    askPre.textContent += (askPre.textContent ? "\n" : "") + line;
    const askWrap = askPre.closest("[data-ask-output-wrap]");
    if (askWrap) askWrap.hidden = !askPre.textContent.trim();
    askPre.scrollTop = askPre.scrollHeight;
  }
}

function closeStream() {
  if (stream) {
    stream.close();
    stream = null;
  }
}

function resumeSavedChangeRun() {
  if (!savedChangeRun) return false;
  const saved = savedChangeRun;
  savedChangeRun = null;
  connectRun(saved.id, saved.line, saved.args, false);
  return true;
}

function dismissOutputDialog() {
  const wasReading = activeRunReads && Boolean(activeRunId);
  if (wasReading) {
    const runId = activeRunId;
    cancelledRunId = runId;
    activeRunId = "";
    activeRunReads = false;
    activeRunLine = "";
    activeRunArgs = [];
    api("/api/runs/" + encodeURIComponent(runId) + "/cancel", { method: "POST" }).catch(() => {});
    closeStream();
  }
  if (outputDialog?.open) outputDialog.close();
  if (savedChangeRun && (wasReading || !activeRunId)) {
    resumeSavedChangeRun();
    return;
  }
  if (wasReading) {
    sessionStorage.removeItem("moin-web-run");
  }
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
  if (reads && !activeRunReads && activeRunId && activeRunId !== id) {
    savedChangeRun = {
      id: activeRunId,
      line: activeRunLine || outputTitle?.textContent || "Running",
      args: activeRunArgs,
    };
  } else if (!reads) {
    savedChangeRun = null;
  }
  if (activeRunReads && activeRunId && activeRunId !== id) {
    const oldRunId = activeRunId;
    api("/api/runs/" + encodeURIComponent(oldRunId) + "/cancel", { method: "POST" }).catch(() => {});
  }
  closeStream();
  const runId = id;
  activeRunId = id;
  activeRunReads = Boolean(reads);
  activeRunLine = line || "Running";
  activeRunArgs = args;
  activeRunModal = args.length === 0 || isOutputHeavy(args);
  activeQuestionId = "";
  sessionStorage.setItem("moin-web-run", savedChangeRun ? savedChangeRun.id : id);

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
    if (snap.line) activeRunLine = snap.line;
    if (Array.isArray(snap.args)) activeRunArgs = snap.args;
    if (outputTitle) outputTitle.textContent = snap.line;
    if (outputLog) {
      outputLog.textContent = (snap.lines || []).join("\n");
      outputLog.scrollTop = shouldAutoScroll() ? outputLog.scrollHeight : 0;
    }
    const askPre = askDialog?.open ? askBody?.querySelector("[data-ask-output]") : null;
    if (askPre) {
      const text = (snap.lines || []).join("\n").trim();
      askPre.textContent = text;
      const askWrap = askPre.closest("[data-ask-output-wrap]");
      if (askWrap) askWrap.hidden = !text;
      askPre.scrollTop = askPre.scrollHeight;
    }
    if (snap.ended) {
      finishRun(snap.err, snap.took_ms, activeRunReads, snap.lines || [], snap.line, runId);
    } else {
      setOutputState("running", "running", activeRunReads);
      if (!activeRunModal) {
        const lastLine = (snap.lines || []).filter((l) => l.trim()).pop()?.trim();
        showToast("running", lastLine || activeRunLine || "Running...", true, false);
      }
      if (snap.pending) {
        showQuestion(snap.pending, snap.pending_id || "");
      } else {
        activeQuestionId = "";
        if (askDialog?.open) askDialog.close();
      }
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
    if (data.question) showQuestion(data.question, data.question_id || data.id || "");
  });

  es.addEventListener("question_clear", () => {
    if (stream !== es) return;
    activeQuestionId = "";
    if (askDialog?.open) askDialog.close();
  });

  es.addEventListener("ended", (event) => {
    if (stream !== es) return;
    const data = JSON.parse(event.data);
    const lines = (outputLog?.textContent || "").split("\n").filter(Boolean);
    finishRun(data.err, data.took_ms, activeRunReads, lines, outputTitle?.textContent || "", runId);
  });

  es.onerror = () => {
    if (stream !== es) return;
    if (es.readyState !== EventSource.CLOSED) {
      setOutputState("running", "Reconnecting...", activeRunReads);
      if (!activeRunModal) {
        showToast("running", "Reconnecting...", true, false);
      }
      return;
    }
    const wasReads = activeRunReads;
    closeStream();
    if (savedChangeRun) {
      sessionStorage.setItem("moin-web-run", savedChangeRun.id);
    } else {
      sessionStorage.removeItem("moin-web-run");
    }
    autoConfirmRunId = "";
    activeRunId = "";
    activeRunReads = false;
    activeRunLine = "";
    activeRunArgs = [];
    activeQuestionId = "";
    if (askDialog?.open) askDialog.close();
    const msg = "Connection lost. Reload the page.";
    setOutputState("failed", msg, wasReads);
    if (outputReload) outputReload.hidden = false;
    appendLine("✗ " + msg);
    showToast("failed", msg, true, false);
  };
}

function finishRun(errText, tookMs, reads, lines, lineTitle, runId = "") {
  const args = activeRunArgs;
  closeStream();
  if (savedChangeRun && reads) {
    sessionStorage.setItem("moin-web-run", savedChangeRun.id);
  } else {
    sessionStorage.removeItem("moin-web-run");
  }
  autoConfirmRunId = "";
  activeRunId = "";
  activeRunReads = false;
  activeRunLine = "";
  activeRunArgs = [];
  activeQuestionId = "";
  if (askDialog?.open) askDialog.close();
  const took = tookMs ? " · " + (tookMs / 1000).toFixed(1) + "s" : "";

  const wasCancelled = Boolean(runId && runId === cancelledRunId);
  if (wasCancelled) cancelledRunId = "";
  if (wasCancelled && errText) {
    if (!reads) {
      setOutputState("idle", "stopped watching" + took, reads);
      showToast("idle", "Stopped watching. It may still finish on the server.", true, true);
      refreshActiveView(args);
    } else {
      setOutputState("idle", "cancelled" + took, reads);
      showToast("idle", "Cancelled", false, true);
      if (savedChangeRun && !outputDialog?.open) {
        resumeSavedChangeRun();
      }
    }
    return;
  }

  if (errText) {
    setOutputState("failed", "failed" + took, reads);
    appendLine("✗ " + errText);
    showToast("failed", errText, true, false);
    if (!outputDialog?.open) openOutputModal(lineTitle || "Failed", "failed", "failed" + took, reads);
    return;
  }

  setOutputState("done", "done" + took, reads);
  const summary = lastSummaryLine(lines, "Done" + took);
  showToast("done", summary, true, true);
  if (!reads) {
    refreshActiveView(args);
  } else if (savedChangeRun && !outputDialog?.open) {
    resumeSavedChangeRun();
  }
}

async function startRun(args, autoConfirm = false, inputs = []) {
  try {
    const payload = inputs.length > 0 ? { args, inputs } : { args };
    const res = await api("/api/run", {
      method: "POST",
      body: JSON.stringify(payload),
    });
    const snap = await res.json();
    autoConfirmRunId = autoConfirm ? snap.id : "";
    for (const d of [paletteDialog, formDialog, confirmDialog, simpleConfirmDialog]) {
      if (d?.open) d.close();
    }
    connectRun(snap.id, snap.line, args, Boolean(snap.reads));
  } catch (err) {
    for (const [dialog, errorEl] of [
      [formDialog, formError],
      [confirmDialog, confirmError],
      [simpleConfirmDialog, simpleConfirmError],
    ]) {
      if (dialog?.open && errorEl) {
        errorEl.textContent = err.message;
        errorEl.hidden = false;
        return;
      }
    }
    if (activeRunId) {
      showToast("failed", err.message, true, true);
      return;
    }
    if (outputLog) outputLog.textContent = "✗ " + err.message;
    openOutputModal(shellLine(args), "failed", "failed", true);
    showToast("failed", err.message, true, false);
  }
}

async function sendAnswer(answer) {
  if (!activeRunId || !activeQuestionId) return;
  const runId = activeRunId;
  const questionId = activeQuestionId;
  activeQuestionId = "";
  try {
    await api("/api/runs/" + encodeURIComponent(runId) + "/answer", {
      method: "POST",
      body: JSON.stringify({ ...answer, question_id: questionId }),
    });
  } catch (err) {
    if (activeRunId === runId && !activeQuestionId) {
      activeQuestionId = questionId;
    }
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

function renderAskOutput() {
  const text = (outputLog?.textContent || "").trim();
  const wrap = document.createElement("div");
  wrap.className = "moin-stack";
  wrap.dataset.gap = "2";
  wrap.dataset.askOutputWrap = "";
  wrap.hidden = !text;
  const head = document.createElement("div");
  head.className = "moin-row";
  head.dataset.between = "";
  head.dataset.gap = "2";
  const label = document.createElement("span");
  label.className = "moin-small moin-muted";
  label.textContent = "Command output";
  const copyBtn = document.createElement("button");
  copyBtn.type = "button";
  copyBtn.className = "moin-button";
  copyBtn.dataset.quiet = "";
  copyBtn.textContent = "Copy";
  const pre = document.createElement("pre");
  pre.className = "moin-output-log";
  pre.dataset.askOutput = "";
  pre.style.minHeight = "0";
  pre.style.maxHeight = "14rem";
  pre.textContent = text;
  copyBtn.addEventListener("click", () => copyText(pre.textContent, copyBtn));
  head.append(label, copyBtn);
  wrap.append(head, pre);
  return { wrap, pre };
}

function renderPickerQuestion(picker) {
  askTitle.textContent = "Choose";
  const desc = document.createElement("p");
  desc.className = "moin-dialog-desc";
  desc.textContent = picker.Question || "Pick one:";
  const list = document.createElement("div");
  list.className = "moin-dialog-list";
  (picker.Choices || []).forEach((choice, idx) => {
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
  askBody.append(desc, list, dialogFoot("Cancel", "", () => sendAnswer({ stopped: true })));
}

function renderInputQuestion(inputSpec) {
  askTitle.textContent = inputSpec.Hidden ? "Enter secret" : "Enter value";
  const form = document.createElement("form");
  form.className = "moin-stack";
  form.dataset.gap = "4";
  const field = document.createElement("div");
  field.className = "moin-field";
  const desc = document.createElement("p");
  desc.className = "moin-dialog-desc";
  desc.textContent = inputSpec.Question || "Enter a value:";
  let input;
  if (inputSpec.multiline) {
    input = document.createElement("textarea");
    input.className = "moin-textarea";
    input.rows = 8;
    input.autocomplete = "off";
    input.spellcheck = false;
    input.setAttribute("autocorrect", "off");
    input.setAttribute("autocapitalize", "off");
  } else {
    input = document.createElement("input");
    input.className = "moin-input";
    input.type = inputSpec.Hidden ? "password" : "text";
    input.autocomplete = inputSpec.Hidden ? "new-password" : "off";
    if (inputSpec.Hidden) {
      input.spellcheck = false;
      input.setAttribute("autocorrect", "off");
      input.setAttribute("autocapitalize", "off");
    }
  }
  input.value = inputSpec.Value || "";
  field.append(desc, input);
  form.append(
    field,
    dialogFoot("Cancel", "Continue", () => {
      input.value = "";
      sendAnswer({ stopped: true });
    }),
  );
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const val = input.value;
    input.value = "";
    sendAnswer({ text: val });
  });
  askBody.appendChild(form);
  return input;
}

function renderConfirmQuestion(confirmSpec) {
  askTitle.textContent = "Confirm";
  const form = document.createElement("form");
  form.className = "moin-stack";
  form.dataset.gap = "4";
  const desc = document.createElement("p");
  desc.className = "moin-dialog-desc";
  desc.textContent = confirmSpec.Question || "Continue?";
  form.append(desc, dialogFoot("Cancel", "Confirm", () => sendAnswer({ yes: false })));
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    sendAnswer({ yes: true });
  });
  askBody.appendChild(form);
}

function showQuestion(q, questionId = "") {
  if (!askDialog || !askBody || !askTitle) return;
  const nextId = questionId || q.id || "";
  if (nextId && nextId === activeQuestionId && askDialog.open) return;
  activeQuestionId = nextId;
  if (q.confirm && autoConfirmRunId && activeRunId === autoConfirmRunId) {
    autoConfirmRunId = "";
    sendAnswer({ yes: true });
    return;
  }

  askBody.textContent = "";
  const out = renderAskOutput();
  askBody.appendChild(out.wrap);

  let focusTarget = null;
  if (q.picker) {
    renderPickerQuestion(q.picker);
  } else if (q.input) {
    focusTarget = renderInputQuestion(q.input);
  } else if (q.confirm) {
    renderConfirmQuestion(q.confirm);
  }

  if (!askDialog.open) askDialog.showModal();
  if (focusTarget) focusTarget.focus();
  out.pre.scrollTop = out.pre.scrollHeight;
}
