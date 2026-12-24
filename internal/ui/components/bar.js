const initMobileNav = () => {
  const toggles = [...document.querySelectorAll("[data-nav-toggle]")];
  if (toggles.length === 0) return;
  const setOpen = (btn, open) => {
    const target = document.getElementById(btn.dataset.navToggle);
    if (!target) return;
    target.hidden = !open;
    btn.setAttribute("aria-expanded", open ? "true" : "false");
  };
  for (const btn of toggles) {
    const target = document.getElementById(btn.dataset.navToggle);
    if (!target) continue;
    btn.addEventListener("click", () => {
      setOpen(btn, target.hidden);
    });
    target.addEventListener("click", (event) => {
      if (event.target.closest("a")) setOpen(btn, false);
    });
  }
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    for (const btn of toggles) setOpen(btn, false);
  });
  const mq = matchMedia("(min-width: 48rem)");
  mq.addEventListener("change", (event) => {
    if (!event.matches) return;
    for (const btn of toggles) setOpen(btn, false);
  });
};

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", initMobileNav);
} else {
  initMobileNav();
}
