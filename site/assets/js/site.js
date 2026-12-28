const killPage = document.querySelector("[data-kill]");
const killMoney = (cents) => new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" }).format(cents / 100);
const killHasPlaceholder = (cmd) => cmd.includes("<") && cmd.includes(">");
document.addEventListener("change", (event) => {
  if (!killPage || !event.target.closest("[data-kill]")) return;
  const seats = Number(killPage.querySelector("[name=seats]:checked")?.value || 1);
  const connectCmd = killPage.dataset.killConnect || "";
  let total = 0;
  let ticked = 0;
  const commands = [];
  let needsConnect = false;
  for (const bill of killPage.querySelectorAll("[data-bill]")) {
    const cents = Number(bill.dataset.cents) * (bill.hasAttribute("data-per-seat") ? seats : 1);
    bill.closest(".moin-tick").lastElementChild.textContent = killMoney(cents);
    const swap = document.getElementById("swap-" + bill.dataset.bill);
    swap.hidden = !bill.checked;
    swap.querySelector("[data-year-back]").textContent = killMoney(cents * 12).replace(/\.00$/, "") + " a year back";
    if (!bill.checked) continue;
    ticked++;
    total += cents;
    const cmd = swap.dataset.command;
    if (swap.hasAttribute("data-cloud") && cmd !== connectCmd) needsConnect = true;
    if (!killHasPlaceholder(cmd) && !commands.includes(cmd)) commands.push(cmd);
  }
  if (needsConnect && connectCmd) {
    const at = commands.indexOf(connectCmd);
    if (at !== -1) commands.splice(at, 1);
    commands.unshift(connectCmd);
  }
  for (const el of document.querySelectorAll("[data-kill-total]")) el.textContent = killMoney(total);
  for (const el of document.querySelectorAll("[data-kill-year]")) el.textContent = killMoney(total * 12);
  const empty = killPage.querySelector("[data-kill-empty]");
  if (empty) empty.textContent = ticked ? "" : "Tick a bill to see its command.";
  const all = killPage.querySelector("[data-kill-all]");
  all.dataset.copy = commands.join(" && \\\n");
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
