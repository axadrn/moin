let activeModalMode = "";

function normalizeFlagName(name) {
  const clean = (name || "").trim().replace(/^-+/, "");
  return clean ? "--" + clean : "";
}

function shellWords(text, strict = false) {
  const words = [];
  let word = "";
  let quote = "";
  let started = false;
  let escaped = false;
  for (const ch of text) {
    if (escaped) {
      if (quote === '"' && !'"\\$`'.includes(ch)) word += "\\";
      word += ch;
      escaped = false;
    } else if (ch === "\\" && quote !== "'") {
      escaped = true;
      started = true;
    } else if (quote && ch === quote) {
      quote = "";
    } else if (quote) {
      word += ch;
    } else if (ch === "'" || ch === '"') {
      quote = ch;
      started = true;
    } else if (ch === " " || ch === "\t" || ch === "\n" || ch === "\r") {
      if (started) {
        words.push(word);
        word = "";
        started = false;
      }
    } else {
      word += ch;
      started = true;
    }
  }
  if (strict && (quote || escaped)) {
    throw new Error("Close the open quote: " + text);
  }
  if (started) {
    words.push(word);
  }
  return words;
}

function renderField(field, index) {
  const id = "modal-field-" + index;
  if (field.kind === "checkbox") {
    const label = document.createElement("label");
    label.className = "moin-check";
    if (field.mode) label.dataset.fieldMode = field.mode;
    const box = document.createElement("input");
    box.type = "checkbox";
    box.id = id;
    box.dataset.flagName = field.flag || "";
    box.dataset.flagBool = "1";
    if (field.value === "true" || field.value === "1") box.checked = true;
    const text = document.createElement("span");
    text.textContent = field.label;
    label.append(box, text);
    return label;
  }

  const wrap = document.createElement("div");
  wrap.className = "moin-field";
  if (field.mode) wrap.dataset.fieldMode = field.mode;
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
      opt.textContent = optVal === "" ? "Leave as is" : optVal;
      control.appendChild(opt);
    }
    if (field.value) control.value = field.value;
  } else if (field.kind === "textarea") {
    control = document.createElement("textarea");
    control.className = "moin-textarea";
    control.rows = 8;
    control.autocomplete = "off";
    control.spellcheck = false;
    control.setAttribute("autocorrect", "off");
    control.setAttribute("autocapitalize", "off");
    if (field.placeholder) control.placeholder = field.placeholder;
    if (field.value) control.value = field.value;
  } else {
    control = document.createElement("input");
    control.className = "moin-input";
    control.type = field.kind === "password" ? "password" : "text";
    control.autocomplete = field.kind === "password" ? "new-password" : "off";
    if (field.secret || field.kind === "password") {
      control.spellcheck = false;
      control.setAttribute("autocorrect", "off");
      control.setAttribute("autocapitalize", "off");
    }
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

function isFieldActive(el) {
  const mode = el.closest("[data-field-mode]")?.dataset.fieldMode || "";
  return !mode || !activeModalMode || mode === activeModalMode;
}

function isEnvSetModal() {
  return (
    Array.isArray(activeModal?.command) &&
    activeModal.command[0] === "env" &&
    activeModal.command[1] === "set"
  );
}

function clearFormError() {
  if (!formError || formError.hidden) return;
  formError.textContent = "";
  formError.hidden = true;
}

function renderModeSwitch(modes) {
  const bar = document.createElement("div");
  bar.className = "moin-mode-switch";
  bar.setAttribute("role", "tablist");
  bar.setAttribute("aria-label", "Input mode");
  modes.forEach((mode, idx) => {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "moin-mode-btn";
    btn.setAttribute("role", "tab");
    btn.dataset.modeSwitch = mode.id;
    const selected = mode.id === activeModalMode;
    btn.setAttribute("aria-selected", selected ? "true" : "false");
    btn.tabIndex = selected ? 0 : -1;
    btn.textContent = mode.label;
    btn.addEventListener("click", () => applyModalMode(mode.id, true));
    btn.addEventListener("keydown", (event) => {
      if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
      event.preventDefault();
      const step = event.key === "ArrowRight" ? 1 : -1;
      const next = modes[(idx + step + modes.length) % modes.length];
      applyModalMode(next.id, false);
      bar.querySelector('[data-mode-switch="' + next.id + '"]')?.focus();
    });
    bar.appendChild(btn);
  });
  return bar;
}

function applyModalMode(modeId, focusField = false) {
  activeModalMode = modeId;
  if (!formFields) return;
  for (const btn of formFields.querySelectorAll("[data-mode-switch]")) {
    const selected = btn.dataset.modeSwitch === modeId;
    btn.setAttribute("aria-selected", selected ? "true" : "false");
    btn.tabIndex = selected ? 0 : -1;
  }
  for (const wrap of formFields.querySelectorAll("[data-field-mode]")) {
    const active = wrap.dataset.fieldMode === modeId;
    wrap.hidden = !active;
    for (const ctrl of wrap.querySelectorAll("input, select, textarea")) {
      ctrl.disabled = !active;
    }
  }
  clearFormError();
  updateFormPreview();
  if (focusField) {
    const first = formFields.querySelector(
      '[data-field-mode="' + modeId + '"] :is(input, textarea, select):not(:disabled)',
    );
    if (first) first.focus();
  }
}

function buildBulkEnvArgs(strict) {
  const bulkEl = formFields.querySelector('[data-field-name="bulk_env"]');
  const fileEl = formFields.querySelector('[data-flag-name="file"]');
  const hasBulk = Boolean(bulkEl && bulkEl.value.trim());
  const fileVal = fileEl ? fileEl.value.trim() : "";
  if (strict) {
    if (fileVal === "-") {
      throw { field: fileEl, msg: "Paste your .env lines above or enter a file path (not -)." };
    }
    if (hasBulk && fileVal) {
      throw { field: fileEl, msg: "Use pasted .env lines or a file path, not both." };
    }
    if (!hasBulk && !fileVal) {
      throw { field: bulkEl || fileEl, msg: "Paste .env lines or enter a .env file path." };
    }
  }
  const args = [...(activeModal.command || [])];
  args.push("--file", hasBulk || !fileVal ? "-" : fileVal);
  if (activeModal.fixed) args.push(...activeModal.fixed);
  return args;
}

function buildFormArgs(strict = false) {
  if (!activeModal || !formFields) return [];
  if (isEnvSetModal() && activeModalMode === "bulk") {
    return buildBulkEnvArgs(strict);
  }
  const isEnvSet = isEnvSetModal();
  const args = [...(activeModal.command || [])];
  const extras = [];
  let split = false;

  for (const el of formFields.querySelectorAll("[data-ask-field]")) {
    if (!isFieldActive(el)) continue;
    const val = el.value.trim();
    if (strict && el.required && !val) {
      throw { field: el, msg: (el.dataset.fieldLabel || "Field") + " is required." };
    }
    if (!val) continue;
    if (isEnvSet && val.includes("=")) {
      if (strict) {
        throw {
          field: el,
          msg: "Enter only the variable name here, or switch to Bulk .env to paste KEY=value lines.",
        };
      }
      continue;
    }
    if (el.dataset.askSplit === "1") {
      split = true;
      try {
        extras.push(...shellWords(val, strict));
      } catch (err) {
        throw { field: el, msg: err.message };
      }
    } else {
      extras.push(val);
    }
  }

  if (!split) args.push(...extras);
  if (activeModal.fixed) args.push(...activeModal.fixed);

  for (const el of formFields.querySelectorAll("[data-flag-name]")) {
    if (!isFieldActive(el)) continue;
    const flag = normalizeFlagName(el.dataset.flagName);
    if (!flag) continue;
    if (el.dataset.flagBool === "1") {
      if (el.checked) args.push(flag);
      continue;
    }
    const val = el.value.trim();
    if (strict && el.required && !val) {
      throw { field: el, msg: (el.dataset.fieldLabel || el.dataset.flagName) + " is required." };
    }
    if (!val) continue;
    if (strict && val === "-") {
      throw { field: el, msg: "Enter a file path instead of -." };
    }
    args.push(flag, val);
  }

  if (split) args.push("--", ...extras);
  return args;
}

function buildFormInputs(strict = false) {
  if (!activeModal || !formFields) return [];
  const isEnvSet = isEnvSetModal();
  if (isEnvSet && activeModalMode === "bulk") {
    const bulkEl = formFields.querySelector('[data-field-name="bulk_env"]');
    if (bulkEl && bulkEl.value.trim()) {
      return [bulkEl.value];
    }
    return [];
  }

  const fileInput = formFields.querySelector('[data-flag-name="file"]');
  const hasFile = Boolean(fileInput && isFieldActive(fileInput) && fileInput.value.trim());

  const inputs = [];
  const named = new Map();
  for (const el of formFields.querySelectorAll("[data-field-name]")) {
    if (!isFieldActive(el)) continue;
    named.set(el.dataset.fieldName, el.value);
  }

  if (strict && isEnvSet && !hasFile) {
    for (const nameEl of formFields.querySelectorAll("[data-ask-field]")) {
      if (!isFieldActive(nameEl)) continue;
      if (!nameEl.value.trim()) {
        throw { field: nameEl, msg: (nameEl.dataset.fieldLabel || "Variable name") + " is required." };
      }
    }
  }

  for (const el of formFields.querySelectorAll("[data-secret-field]")) {
    if (!isFieldActive(el)) continue;
    const val = el.value;
    if (strict && isEnvSet && hasFile) {
      continue;
    }
    if (strict && (el.required || (isEnvSet && !hasFile)) && val === "") {
      throw { field: el, msg: (el.dataset.fieldLabel || "Secret") + " is required." };
    }
    if (strict && el.dataset.matchField && val !== named.get(el.dataset.matchField)) {
      throw { field: el, msg: "Passwords do not match." };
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

function clearFormFields() {
  clearSecretFields();
  if (!formFields || formDialog?.open) return;
  for (const el of formFields.querySelectorAll("input, textarea")) {
    el.value = "";
  }
  formFields.textContent = "";
  activeModalMode = "";
}

function updateFormPreview() {
  if (!formPreview || !formPreviewWrap || !activeModal) return;
  formPreview.textContent = shellLine(buildFormArgs(false));
  formPreviewWrap.hidden = false;
}

function renderInlineConfirm(matchText) {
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
  code.textContent = matchText;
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
    if (formSubmit) formSubmit.disabled = input.value !== matchText;
  });
  header.append(label, copyBtn);
  wrap.append(header, input);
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
  activeModalMode = Array.isArray(spec.modes) && spec.modes.length > 0 ? spec.modes[0].id : "";
  if (activeModalMode) {
    formFields.appendChild(renderModeSwitch(spec.modes));
  }
  (spec.fields || []).forEach((field, idx) => {
    formFields.appendChild(renderField(field, idx));
  });
  if (spec.confirm) {
    formFields.appendChild(renderInlineConfirm(spec.confirm));
  }

  if (activeModalMode) {
    applyModalMode(activeModalMode, false);
  } else {
    updateFormPreview();
  }
  if (paletteDialog?.open) paletteDialog.close();
  if (!formDialog.open) formDialog.showModal();
  const first = formFields.querySelector(
    'input:not([type="checkbox"]):not(:disabled), textarea:not(:disabled), select:not(:disabled), input[type="checkbox"]:not(:disabled)',
  );
  if (first) first.focus();
}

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
  confirmInput.focus();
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
  simpleConfirmSubmit.disabled = false;
  if (!simpleConfirmDialog.open) simpleConfirmDialog.showModal();
  simpleConfirmSubmit.focus();
}

let submittingModal = false;

function isBlockingDialogOpen() {
  return Boolean(askDialog?.open || confirmDialog?.open || simpleConfirmDialog?.open || quitDialog?.open);
}

async function submitModalRun(submitBtn, args, autoConfirm = false, inputs = []) {
  if (submittingModal) return;
  submittingModal = true;
  if (submitBtn) submitBtn.disabled = true;
  try {
    await startRun(args, autoConfirm, inputs);
  } finally {
    submittingModal = false;
    if (submitBtn) {
      if (submitBtn === confirmSubmit) {
        submitBtn.disabled = !activeConfirm || confirmInput?.value !== activeConfirm.match;
      } else if (submitBtn === formSubmit && activeModal?.confirm) {
        const inlineConfirm = document.getElementById("modal-confirm-inline");
        submitBtn.disabled = !inlineConfirm || inlineConfirm.value !== activeModal.confirm;
      } else {
        submitBtn.disabled = false;
      }
    }
  }
}

async function loadCommands() {
  if (commands) return commands;
  const res = await api("/api/commands");
  const parsed = await res.json();
  commands = Array.isArray(parsed) ? parsed : [];
  return commands;
}

function commandLabel(cmd) {
  return (cmd.words || []).join(" ") || "overview";
}

function commandModalFromCLI(cmd) {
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
        label: "--" + flag.name + (flag.does ? " · " + flag.does : ""),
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
    title: commandLabel(cmd),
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
  if (paletteList.childElementCount === 0) {
    const empty = document.createElement("p");
    empty.className = "moin-empty";
    empty.textContent = "Nothing found";
    paletteList.appendChild(empty);
  }
}

async function openPalette() {
  if (!paletteDialog) return;
  if (isBlockingDialogOpen()) return;
  try {
    await loadCommands();
  } catch (err) {
    showToast("failed", err.message || "Could not load commands.", false, true);
    return;
  }
  if (isBlockingDialogOpen()) return;
  if (formDialog?.open) formDialog.close();
  if (shortcutsDialog?.open) shortcutsDialog.close();
  paletteSearch.value = "";
  renderPaletteList("");
  if (!paletteDialog.open) paletteDialog.showModal();
  paletteSearch.focus();
}

formFields?.addEventListener("input", () => {
  clearFormError();
  updateFormPreview();
});
formFields?.addEventListener("change", () => {
  clearFormError();
  updateFormPreview();
});
formDialog?.addEventListener("close", clearFormFields);

confirmInput?.addEventListener("input", () => {
  if (!confirmSubmit || !activeConfirm) return;
  confirmSubmit.disabled = confirmInput.value !== activeConfirm.match;
});

confirmForm?.addEventListener("submit", (event) => {
  event.preventDefault();
  if (submittingModal || !activeConfirm || confirmInput?.value !== activeConfirm.match) return;
  submitModalRun(confirmSubmit, activeConfirm.args, true);
});

simpleConfirmForm?.addEventListener("submit", (event) => {
  event.preventDefault();
  if (submittingModal || !activeSimpleConfirm) return;
  submitModalRun(simpleConfirmSubmit, activeSimpleConfirm.args, true);
});

formBack?.addEventListener("click", () => {
  if (formDialog?.open) formDialog.close();
  openPalette();
});

actionForm?.addEventListener("submit", (event) => {
  event.preventDefault();
  if (submittingModal || !activeModal) return;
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
  submitModalRun(formSubmit, args, Boolean(activeModal.confirm), inputs);
});

paletteSearch?.addEventListener("input", () => renderPaletteList(paletteSearch.value));

for (const dialog of allDialogs) {
  dialog?.addEventListener("click", (event) => {
    if (event.target === dialog) closeDialog(dialog);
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

askDialog?.addEventListener("close", () => {
  if (!askBody || askDialog.open) return;
  for (const el of askBody.querySelectorAll("input, textarea")) {
    el.value = "";
  }
  askBody.textContent = "";
});
