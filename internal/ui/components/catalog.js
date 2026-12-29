const initCatalog = () => {
  const root = document.querySelector("[data-catalog]");
  if (!root) return;
  const search = root.querySelector("[data-catalog-search]");
  const categories = [...root.querySelectorAll("[data-catalog-cat]")];
  const groups = [...root.querySelectorAll("[data-catalog-group]")];
  const empty = root.querySelector("[data-catalog-empty]");
  let active = "";

  const update = () => {
    const words = search.value.toLowerCase().split(/\s+/).filter(Boolean);
    for (const group of groups) {
      const items = [...group.querySelectorAll("[data-catalog-item]")];
      for (const item of items) {
        const text = item.dataset.search.toLowerCase();
        item.hidden = !words.every((word) => text.includes(word));
      }
      const picked = !active || group.dataset.catalogGroup === active;
      group.hidden = !picked || items.every((item) => item.hidden);
    }
    empty.hidden = groups.some((group) => !group.hidden);
  };

  for (const category of categories) {
    category.addEventListener("click", () => {
      active = category.dataset.catalogCat;
      for (const other of categories) other.setAttribute("aria-pressed", String(other === category));
      update();
    });
  }
  search.addEventListener("input", update);
  update();
};

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", initCatalog);
} else {
  initCatalog();
}
