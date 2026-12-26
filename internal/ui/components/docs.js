const initDocsDrawer = () => {
  const docsBackdrop = document.querySelector(".moin-docs-backdrop");
  const docsOpeners = [...document.querySelectorAll("[data-docs-open]")];
  if (!docsBackdrop || docsOpeners.length === 0) return;
  let openDrawer = null;
  let opener = null;
  const closeDrawer = (restoreFocus) => {
    if (!openDrawer) return;
    openDrawer.removeAttribute("data-open");
    docsBackdrop.removeAttribute("data-open");
    docsBackdrop.hidden = true;
    for (const btn of docsOpeners) btn.setAttribute("aria-expanded", "false");
    document.body.style.overflow = "";
    if (restoreFocus && opener) opener.focus();
    openDrawer = null;
    opener = null;
  };
  const showDrawer = (id, btn) => {
    const el = document.getElementById(id);
    if (!el) return;
    if (openDrawer && openDrawer !== el) openDrawer.removeAttribute("data-open");
    openDrawer = el;
    opener = btn;
    el.setAttribute("data-open", "");
    docsBackdrop.hidden = false;
    void docsBackdrop.offsetWidth;
    if (openDrawer === el) docsBackdrop.setAttribute("data-open", "");
    btn.setAttribute("aria-expanded", "true");
    document.body.style.overflow = "hidden";
  };
  for (const btn of docsOpeners) {
    btn.addEventListener("click", () => showDrawer(btn.dataset.docsOpen, btn));
  }
  for (const el of document.querySelectorAll("[data-docs-close]")) {
    el.addEventListener("click", () => closeDrawer(true));
  }
  document.getElementById("docs-nav")?.addEventListener("click", (event) => {
    if (event.target.closest("a") && openDrawer) closeDrawer(false);
  });
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && openDrawer) closeDrawer(true);
  });
  matchMedia("(min-width: 64rem)").addEventListener("change", (event) => {
    if (event.matches) closeDrawer(false);
  });
};

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", initDocsDrawer);
} else {
  initDocsDrawer();
}
