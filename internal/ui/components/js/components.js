document.addEventListener("click", (event) => {
  if (!event.target.closest("[data-mode-toggle]")) return;
  const dark = !document.documentElement.classList.contains("dark");
  try {
    localStorage.setItem("moin-mode", dark ? "dark" : "light");
  } catch {}
  window.applyMode(dark ? "dark" : "light");
});

document.addEventListener("click", async (event) => {
  const button = event.target.closest("[data-copy]");
  if (!button) return;
  const target = button.dataset.copyTarget && document.querySelector(button.dataset.copyTarget);
  try {
    await navigator.clipboard.writeText(target ? target.textContent.trim() : button.dataset.copy);
  } catch {
    return;
  }
  button.dataset.copied = "";
  clearTimeout(button.copyTimer);
  button.copyTimer = setTimeout(() => delete button.dataset.copied, 1400);
});
