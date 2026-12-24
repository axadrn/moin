const stillMotion = matchMedia("(prefers-reduced-motion: reduce)");
let marqueeRest = 0;
let marqueeDrag = null;
const restMarquee = () => (marqueeRest = performance.now() + 2000);

function driftMarquees() {
  for (const row of document.querySelectorAll("[data-marquee]")) {
    const half = row.scrollWidth / 2;
    let x = Math.abs(row.x - row.scrollLeft) < 1 ? row.x : row.scrollLeft;
    const busy = marqueeDrag || performance.now() < marqueeRest || row.matches(":hover, :focus-within");
    if (!busy) x += 0.45;
    if (x < 1) x += half;
    if (x >= half + 1) x -= half;
    row.x = x;
    row.scrollLeft = x;
  }
  requestAnimationFrame(driftMarquees);
}
if (!stillMotion.matches && document.querySelector("[data-marquee]")) requestAnimationFrame(driftMarquees);

for (const type of ["touchstart", "wheel"]) {
  document.addEventListener(type, (event) => event.target.closest?.("[data-marquee]") && restMarquee(), { passive: true });
}
document.addEventListener("pointerdown", (event) => {
  const row = event.target.closest("[data-marquee]");
  if (!row) return;
  restMarquee();
  delete row.dataset.dragged;
  if (event.pointerType === "mouse") marqueeDrag = { row, x: event.clientX, moved: 0 };
});
document.addEventListener("pointermove", (event) => {
  if (!marqueeDrag) return;
  const { row } = marqueeDrag;
  row.scrollLeft -= event.clientX - marqueeDrag.x;
  marqueeDrag.moved += Math.abs(event.clientX - marqueeDrag.x);
  marqueeDrag.x = event.clientX;
  if (marqueeDrag.moved > 5) row.dataset.dragging = "";
  restMarquee();
});
for (const type of ["pointerup", "pointercancel"]) {
  document.addEventListener(type, () => {
    if (!marqueeDrag) return;
    const { row } = marqueeDrag;
    if (row.dataset.dragging !== undefined) row.dataset.dragged = "";
    delete row.dataset.dragging;
    marqueeDrag = null;
    restMarquee();
  });
}

document.addEventListener("click", (event) => {
  const row = event.target.closest("[data-marquee][data-dragged]");
  if (!row) return;
  event.preventDefault();
  delete row.dataset.dragged;
}, true);
document.addEventListener("dragstart", (event) => event.target.closest?.("[data-marquee]") && event.preventDefault());

const killPage = document.querySelector("[data-kill]");
const killMoney = (cents) => new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" }).format(cents / 100);
document.addEventListener("change", (event) => {
  if (!killPage || !event.target.closest("[data-kill]")) return;
  const seats = Number(killPage.querySelector("[name=seats]:checked")?.value || 1);
  let total = 0;
  const commands = [];
  let bills = 0;
  for (const bill of killPage.querySelectorAll("[data-bill]")) {
    const cents = Number(bill.dataset.cents) * (bill.hasAttribute("data-per-seat") ? seats : 1);
    bill.closest(".moin-tick").lastElementChild.textContent = killMoney(cents);
    const swap = document.getElementById("swap-" + bill.dataset.bill);
    swap.hidden = !bill.checked;
    swap.querySelector("[data-year-back]").textContent = killMoney(cents * 12).replace(/\.00$/, "") + " a year back.";
    if (!bill.checked) continue;
    bills++;
    total += cents;
    if (!commands.includes(swap.dataset.command)) commands.push(swap.dataset.command);
  }
  for (const el of document.querySelectorAll("[data-kill-total]")) el.textContent = killMoney(total);
  killPage.querySelector("[data-kill-year]").textContent = killMoney(total * 12);
  const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;
  killPage.querySelector("[data-kill-count]").textContent = bills
    ? `${plural(bills, "bill")}. ${plural(commands.length, "command")}.`
    : "Tick a bill to see its command.";
  const all = killPage.querySelector("[data-kill-all]");
  all.dataset.copy = commands.join("\n");
  all.disabled = commands.length === 0;
});
const killDock = document.querySelector("[data-kill-dock]");
if (killPage && killDock && "IntersectionObserver" in window) {
  const seen = { bills: false, total: false, swaps: false };
  const watch = (el, name, options) =>
    new IntersectionObserver(([entry]) => {
      seen[name] = entry.isIntersecting;
      killDock.toggleAttribute("data-show", seen.bills && !seen.total && !seen.swaps);
    }, options).observe(el);
  watch(killPage.querySelector("[data-kill-bills]"), "bills", { rootMargin: "0px 0px -35% 0px" });
  watch(killPage.querySelector("[data-kill-sum]"), "total");
  watch(document.getElementById("swaps"), "swaps");
}

const catalogRoot = document.querySelector("[data-site-catalog]");
if (catalogRoot) {
  const searchInput = catalogRoot.querySelector("[data-site-catalog-search]");
  const catButtons = [...catalogRoot.querySelectorAll("[data-site-catalog-cat]")];
  const sections = [...catalogRoot.querySelectorAll("[data-site-catalog-section]")];
  const emptyState = catalogRoot.querySelector("[data-site-catalog-empty]");
  let activeCat = "";

  const filterCatalog = () => {
    const words = (searchInput?.value || "").trim().toLowerCase().split(/\s+/).filter(Boolean);
    let shown = 0;
    for (const section of sections) {
      const cat = section.dataset.siteCatalogSection || "";
      const catMatch = !activeCat || cat === activeCat;
      let visibleInSection = 0;
      for (const item of section.querySelectorAll("[data-site-catalog-item]")) {
        const text = item.dataset.search || "";
        const match = catMatch && words.every((word) => text.includes(word));
        item.hidden = !match;
        if (match) visibleInSection++;
      }
      section.hidden = visibleInSection === 0;
      shown += visibleInSection;
    }
    if (emptyState) emptyState.hidden = shown > 0;
  };

  for (const button of catButtons) {
    button.addEventListener("click", () => {
      activeCat = button.dataset.siteCatalogCat || "";
      for (const other of catButtons) {
        const on = other === button;
        if (on) other.setAttribute("aria-current", "true");
        else other.removeAttribute("aria-current");
        other.toggleAttribute("data-active", on);
      }
      filterCatalog();
    });
  }
  searchInput?.addEventListener("input", filterCatalog);
}
