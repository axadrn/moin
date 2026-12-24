function normalizeFlagName(name) {
  const clean = (name || "").trim().replace(/^-+/, "");
  return clean ? "--" + clean : "";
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
    if (field.value === "true" || field.value === "1") box.checked = true;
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
      throw { field: el, msg: "- is for a pipe. Name a file instead." };
    }
    args.push(flag, val);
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
  const first = formFields.querySelector('input:not([type="checkbox"]), select, input[type="checkbox"]');
  if (first) setTimeout(() => first.focus(), 0);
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
  if (askDialog?.open || confirmDialog?.open || simpleConfirmDialog?.open || quitDialog?.open) {
    return;
  }
  await loadCommands();
  if (formDialog?.open) formDialog.close();
  if (shortcutsDialog?.open) shortcutsDialog.close();
  paletteSearch.value = "";
  renderPaletteList("");
  if (!paletteDialog.open) paletteDialog.showModal();
  paletteSearch.focus();
}

formFields?.addEventListener("input", updateFormPreview);
formFields?.addEventListener("change", updateFormPreview);
formDialog?.addEventListener("close", clearSecretFields);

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

for (const dialog of [
  formDialog,
  confirmDialog,
  simpleConfirmDialog,
  outputDialog,
  paletteDialog,
  shortcutsDialog,
  askDialog,
  quitDialog,
]) {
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
