const paletteShortcutLabel = isMacPlatform() ? "⌘K" : "Ctrl+K";
for (const el of document.querySelectorAll("[data-palette-kbd]")) {
  el.textContent = paletteShortcutLabel;
}

function visibleMasterItems() {
  return [...document.querySelectorAll("[data-master-item]")].filter(
    (el) => !el.hidden && !el.closest("[hidden]"),
  );
}

function activeMasterItem() {
  const items = visibleMasterItems();
  if (items.length === 0) return null;
  return (
    items.find((el) => el.getAttribute("aria-current") === "true" || el.getAttribute("aria-pressed") === "true") ||
    items[0]
  );
}

function moveMasterSelection(delta) {
  const items = visibleMasterItems();
  if (items.length === 0) return;
  let idx = items.indexOf(document.activeElement);
  if (idx < 0) {
    idx = items.findIndex(
      (el) => el.getAttribute("aria-current") === "true" || el.getAttribute("aria-pressed") === "true",
    );
  }
  const next = idx < 0 ? 0 : Math.min(Math.max(idx + delta, 0), items.length - 1);
  items[next].focus();
}

function detailActionElements() {
  const pane = activeDetailPane();
  if (!pane) return [];
  return [...pane.querySelectorAll("button, a[href]")]
    .filter((el) => !el.hidden && !el.disabled && !el.closest("[hidden]") && !el.hasAttribute("data-subtab"));
}

function focusFirstDetailAction() {
  const first = detailActionElements()[0];
  if (first) first.focus();
  return Boolean(first);
}

function moveDetailFocus(delta) {
  const actions = detailActionElements();
  if (actions.length === 0) return;
  const idx = actions.indexOf(document.activeElement);
  const next = idx < 0 ? 0 : Math.min(Math.max(idx + delta, 0), actions.length - 1);
  actions[next].focus();
}

function shiftSubTab(delta) {
  const tabs = [...document.querySelectorAll("a[data-subtab-url]")];
  if (tabs.length === 0) return false;
  let idx = tabs.findIndex((el) => el.getAttribute("aria-current") === "page");
  if (idx < 0) idx = 0;
  const next = (idx + delta + tabs.length) % tabs.length;
  if (detailPane?.dataset.partialSwap === "true") {
    selectSubTabLink(tabs[next], true);
  } else {
    location.assign(tabs[next].getAttribute("href"));
  }
  return true;
}

function focusFilterInput() {
  const input =
    document.querySelector("[data-master-filter]") ||
    document.querySelector("[data-catalog-search]");
  if (!input) return false;
  input.focus();
  input.select?.();
  return true;
}

function openContextDocs() {
  const pane = activeDetailPane();
  const link =
    pane?.querySelector("[data-context-docs]") ||
    document.querySelector("main [data-context-docs]") ||
    document.querySelector("[data-context-docs]");
  const url = link?.getAttribute("href");
  if (!url) return false;
  window.open(url, "_blank", "noopener");
  return true;
}

document.addEventListener("keydown", (event) => {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
    event.preventDefault();
    if (paletteDialog?.open) {
      paletteDialog.close();
      return;
    }
    if (askDialog?.open || confirmDialog?.open || simpleConfirmDialog?.open || quitDialog?.open) {
      return;
    }
    if (shortcutsDialog?.open) {
      shortcutsDialog.close();
    }
    openPalette();
    return;
  }

  if (event.key === "Escape") {
    if (anyModalOpen()) {
      if (outputDialog?.open) {
        event.preventDefault();
        dismissOutputDialog();
      } else if (shortcutsDialog?.open) {
        event.preventDefault();
        shortcutsDialog.close();
      }
      return;
    }
    const filterEl = event.target?.closest?.("[data-master-filter], [data-catalog-search]");
    if (filterEl) {
      event.preventDefault();
      if (filterEl.value) {
        filterEl.value = "";
        filterEl.dispatchEvent(new Event("input", { bubbles: true }));
      }
      filterEl.blur();
      return;
    }
    if (isTyping(event.target)) {
      event.target.blur();
      return;
    }
    const pane = activeDetailPane();
    if (pane && pane.contains(document.activeElement)) {
      const current = activeMasterItem();
      if (current) {
        event.preventDefault();
        current.focus();
      }
    }
    return;
  }

  if (event.metaKey || event.ctrlKey || event.altKey) return;
  if (isTyping(event.target)) return;

  if (event.key === "?" && shortcutsDialog?.open) {
    event.preventDefault();
    shortcutsDialog.close();
    return;
  }

  if (anyModalOpen()) return;

  if (event.key === "/") {
    if (focusFilterInput()) event.preventDefault();
    return;
  }

  if (event.key === "?") {
    event.preventDefault();
    if (shortcutsDialog) {
      shortcutsDialog.showModal();
    }
    return;
  }

  if (event.key === "D") {
    if (openContextDocs()) event.preventDefault();
    return;
  }

  if (event.key === "q") {
    const quitTrigger = document.querySelector("[data-stop-web]");
    if (quitTrigger) {
      event.preventDefault();
      quitTrigger.click();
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

  if (event.key === "ArrowRight" || event.key === "l" || event.key === "]") {
    if (shiftSubTab(1)) event.preventDefault();
    return;
  }

  if (event.key === "ArrowLeft" || event.key === "h" || event.key === "[") {
    if (shiftSubTab(-1)) event.preventDefault();
    return;
  }

  if (event.key === "ArrowDown" || event.key === "j") {
    event.preventDefault();
    const pane = activeDetailPane();
    if (pane && pane.contains(document.activeElement)) {
      moveDetailFocus(1);
    } else {
      moveMasterSelection(1);
    }
    return;
  }

  if (event.key === "ArrowUp" || event.key === "k") {
    event.preventDefault();
    const pane = activeDetailPane();
    if (pane && pane.contains(document.activeElement)) {
      moveDetailFocus(-1);
    } else {
      moveMasterSelection(-1);
    }
    return;
  }

  if (event.key === "Enter") {
    const masterItem = document.activeElement?.closest?.("[data-master-item]");
    if (masterItem) {
      if (masterItem.dataset.partialUrl && detailPane?.dataset.partialSwap === "true") {
        event.preventDefault();
        selectPartialLink(masterItem, true, { focusDetail: true });
      } else if (masterItem.hasAttribute("data-catalog-cat")) {
        event.preventDefault();
        masterItem.click();
        focusFirstDetailAction();
      } else if (masterItem.getAttribute("aria-current") === "true") {
        event.preventDefault();
        focusFirstDetailAction();
      }
      return;
    }
    if (!activeDetailPane()?.contains(document.activeElement)) {
      if (focusFirstDetailAction()) {
        event.preventDefault();
      }
    }
  }
});
