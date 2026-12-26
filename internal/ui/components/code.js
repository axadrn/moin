const copyFallback = (text, host) => {
  const previous = document.activeElement;
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.style.position = "fixed";
  area.style.top = "0";
  area.style.left = "0";
  area.style.width = "2em";
  area.style.height = "2em";
  area.style.padding = "0";
  area.style.border = "0";
  area.style.opacity = "0";
  area.style.fontSize = "16px";
  host.appendChild(area);
  try {
    area.focus({ preventScroll: true });
    area.select();
    area.setSelectionRange(0, text.length);
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    area.remove();
    if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
  }
};

const copyToClipboard = async (text, host) => {
  if (navigator.clipboard?.writeText && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {}
  }
  return copyFallback(text, host);
};

const copyTextFor = (button) => {
  const block = button.closest(".moin-code");
  if (button.dataset.copyTarget) {
    const target = block?.querySelector(button.dataset.copyTarget) || document.querySelector(button.dataset.copyTarget);
    if (target) return target.textContent.trim();
  }
  if (button.dataset.copy) return button.dataset.copy;
  const pre = block?.querySelector("pre");
  return pre ? pre.textContent.trim() : "";
};

document.addEventListener("click", async (event) => {
  const el = event.target instanceof Element ? event.target : event.target?.parentElement;
  const button = el?.closest("[data-copy]");
  if (!button) return;
  const text = copyTextFor(button);
  if (!text) return;
  const host = button.closest("dialog") || document.body;
  const ok = await copyToClipboard(text, host);
  if (!ok) return;
  button.dataset.copied = "";
  clearTimeout(button.copyTimer);
  button.copyTimer = setTimeout(() => delete button.dataset.copied, 1400);
});
