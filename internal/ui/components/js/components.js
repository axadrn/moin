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

const initTOC = () => {
  const pairs = [...document.querySelectorAll(".moin-toc-link")]
    .map((link) => {
      const id = decodeURIComponent((link.getAttribute("href") || "").replace(/^#/, ""));
      const target = id && document.getElementById(id);
      return target ? { id, link, target } : null;
    })
    .filter(Boolean);
  if (!pairs.length) return;
  const setActive = (id) => {
    for (const item of pairs) {
      if (item.id === id) item.link.setAttribute("aria-current", "location");
      else item.link.removeAttribute("aria-current");
    }
  };
  const visible = new Set();
  const update = () => {
    if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 4) {
      setActive(pairs[pairs.length - 1].id);
      return;
    }
    const shown = pairs.find((item) => visible.has(item.id));
    if (shown) {
      setActive(shown.id);
      return;
    }
    let current = pairs[0].id;
    for (const item of pairs) {
      if (item.target.getBoundingClientRect().top <= 120) current = item.id;
    }
    setActive(current);
  };
  const observer = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (entry.isIntersecting) visible.add(entry.target.id);
        else visible.delete(entry.target.id);
      }
      update();
    },
    { rootMargin: "-80px 0px -70% 0px", threshold: 0 },
  );
  for (const item of pairs) observer.observe(item.target);
  window.addEventListener("scroll", update, { passive: true });
  update();
};

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", initTOC);
} else {
  initTOC();
}
