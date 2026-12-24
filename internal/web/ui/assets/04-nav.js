async function refreshSectionPane(rawUrl) {
  if (!sectionPane || !rawUrl) return;
  sectionAbort?.abort();
  const controller = new AbortController();
  sectionAbort = controller;
  sectionPane.setAttribute("aria-busy", "true");
  try {
    const res = await api(withRefreshParam(rawUrl), { signal: controller.signal });
    const html = await res.text();
    if (sectionAbort !== controller) return;
    sectionPane.innerHTML = html;
    loadLazyPartials(sectionPane, null);
  } catch (err) {
    if (err.name === "AbortError" || sectionAbort !== controller) return;
    showToast("failed", err.message || "Could not refresh view", false, true);
  } finally {
    if (sectionAbort === controller) {
      sectionPane.removeAttribute("aria-busy");
      sectionAbort = null;
    }
  }
}

function refreshActiveView(args) {
  if (isStructuralMutation(args)) {
    if (outputDialog?.open) {
      pendingReload = true;
      return;
    }
    location.assign(refreshURL());
    return;
  }
  if (detailPane) {
    const url = activePartialUrl();
    if (url) {
      loadDetailPartial(withRefreshParam(url));
      return;
    }
  }
  if (sectionPane?.dataset.refreshUrl) {
    refreshSectionPane(sectionPane.dataset.refreshUrl);
    return;
  }
  if (location.pathname === "/backups") {
    refreshSectionPane("/partials/backups" + location.search);
    return;
  }
  if (location.pathname === "/cloud") {
    refreshSectionPane("/partials/cloud" + location.search);
  }
}

function setMasterCurrent(link) {
  for (const item of document.querySelectorAll("[data-master-item]")) {
    if (item === link) item.setAttribute("aria-current", "true");
    else item.removeAttribute("aria-current");
  }
  pageServer = link.dataset.itemServer || "";
  pageApp = link.dataset.itemApp || "";
  root.dataset.pageServer = pageServer;
  root.dataset.pageApp = pageApp;
}

function showDetailLoading(link) {
  if (!detailPane || !link) return;
  const name = link.dataset.itemName || link.dataset.itemApp || link.dataset.itemServer || "details";
  const meta = link.dataset.itemMeta || (link.dataset.itemApp ? link.dataset.itemServer || "" : "");
  const card = document.createElement("section");
  card.className = "moin-card";
  card.dataset.loadingCard = "1";
  const head = document.createElement("div");
  head.className = "moin-card-head";
  const heading = document.createElement("h2");
  heading.className = "moin-heading";
  heading.textContent = name;
  head.appendChild(heading);
  if (meta) {
    const metaEl = document.createElement("span");
    metaEl.className = "moin-small moin-muted";
    metaEl.textContent = meta;
    head.appendChild(metaEl);
  }
  const row = document.createElement("div");
  row.className = "moin-row";
  row.dataset.gap = "2";
  const dot = document.createElement("i");
  dot.className = "moin-dot";
  dot.dataset.state = "running";
  const label = document.createElement("span");
  label.className = "moin-small moin-muted";
  label.textContent = "Loading " + name + "…";
  row.append(dot, label);
  card.append(head, row);
  detailPane.replaceChildren(card);
}

function showDetailError(container, message) {
  if (!container) return;
  const notice = document.createElement("div");
  notice.className = "moin-notice";
  notice.dataset.state = "failed";
  notice.dataset.errorNotice = "1";
  notice.setAttribute("role", "status");
  const dot = document.createElement("i");
  dot.className = "moin-dot";
  dot.dataset.state = "failed";
  const text = document.createElement("div");
  text.className = "moin-notice-text";
  const strong = document.createElement("strong");
  strong.textContent = message || "Could not load details.";
  const hint = document.createElement("span");
  hint.className = "moin-small moin-muted";
  hint.textContent = "Click the item or tab again to retry.";
  text.append(strong, hint);
  notice.append(dot, text);
  container.replaceChildren(notice);
}

function loadLazyPartials(container, signal) {
  if (!container) return;
  const targets = [...container.querySelectorAll("[data-lazy-partial]")];
  for (const el of targets) {
    if (el.dataset.lazyStarted === "1") continue;
    const url = el.dataset.lazyPartial;
    if (!url) continue;
    el.dataset.lazyStarted = "1";
    api(url, signal ? { signal } : {})
      .then((res) => res.text())
      .then((html) => {
        if (signal?.aborted || !el.isConnected) return;
        if (detailPane?.contains(el)) detailLoadFailed = false;
        const tpl = document.createElement("template");
        tpl.innerHTML = html;
        el.replaceWith(tpl.content);
      })
      .catch((err) => {
        if (err.name === "AbortError" || signal?.aborted || !el.isConnected) return;
        if (detailPane?.contains(el)) detailLoadFailed = true;
        const text = el.querySelector(".moin-muted");
        if (text) text.textContent = err.message || "Could not load.";
        const dot = el.querySelector(".moin-dot");
        if (dot) dot.dataset.state = "failed";
      });
  }
}

function syncMasterFromDetail() {
  if (!detailPane) return;
  const active = document.querySelector('[data-master-item][aria-current="true"]');
  if (!active) return;
  const appHead = detailPane.querySelector("[data-app-state]");
  if (appHead) {
    const dot = active.querySelector("[data-item-dot]");
    if (dot && appHead.dataset.appState) {
      dot.dataset.state = appHead.dataset.appState;
    }
    const tag = active.querySelector("[data-pending-tag]");
    if (tag) {
      const label = appHead.dataset.pendingLabel || "";
      tag.textContent = label;
      tag.title = appHead.dataset.pendingSummary || "";
      tag.hidden = !label;
    }
    const deployEl = active.querySelector("[data-app-deploy]") || active.querySelector(".moin-sidebar-link-meta");
    if (deployEl && "appDeploy" in appHead.dataset) {
      const deploy = appHead.dataset.appDeploy || "";
      deployEl.textContent = deploy;
      deployEl.hidden = !deploy;
    }
    return;
  }
  const serverHead = detailPane.querySelector("[data-server-state]");
  if (serverHead) {
    const dot = active.querySelector("[data-item-dot]");
    if (dot && serverHead.dataset.serverState) {
      dot.dataset.state = serverHead.dataset.serverState;
    }
    const cloudEl = active.querySelector("[data-server-cloud]");
    if (cloudEl) cloudEl.hidden = serverHead.dataset.serverCloud !== "true";
    const tailnetEl = active.querySelector("[data-server-tailnet]");
    if (tailnetEl) tailnetEl.hidden = serverHead.dataset.serverTailnet !== "true";
    const sshEl = active.querySelector("[data-server-ssh]");
    if (sshEl) sshEl.hidden = serverHead.dataset.serverSsh !== "true";
  }
}

function clearDetailLoadingTimer() {
  if (detailLoadingTimer) {
    clearTimeout(detailLoadingTimer);
    detailLoadingTimer = null;
  }
}

async function loadDetailPartial(url, options = {}) {
  if (!detailPane || !url) return;
  detailAbort?.abort();
  detailLazyAbort?.abort();
  detailLazyAbort = null;
  clearDetailLoadingTimer();
  const controller = new AbortController();
  detailAbort = controller;
  detailPane.setAttribute("aria-busy", "true");
  let showedLoading = false;
  if (options.loadingLink) {
    detailLoadingTimer = setTimeout(() => {
      if (detailAbort === controller) {
        showedLoading = true;
        showDetailLoading(options.loadingLink);
      }
    }, 120);
  }
  try {
    const res = await api(url, { signal: controller.signal });
    const html = await res.text();
    if (detailAbort !== controller) return;
    clearDetailLoadingTimer();
    detailLoadFailed = false;
    detailPane.innerHTML = html;
    syncMasterFromDetail();
    detailLazyAbort = new AbortController();
    loadLazyPartials(detailPane, detailLazyAbort.signal);
    if (options.focusDetail) {
      focusFirstDetailAction();
    }
  } catch (err) {
    if (err.name === "AbortError" || detailAbort !== controller) return;
    clearDetailLoadingTimer();
    detailLoadFailed = true;
    const msg = err.message || "Could not load details";
    if (showedLoading || detailPane.querySelector("[data-loading-card], [data-error-notice]")) {
      showDetailError(detailPane, msg);
    }
    showToast("failed", msg, false, true);
  } finally {
    if (detailAbort === controller) {
      clearDetailLoadingTimer();
      detailPane.removeAttribute("aria-busy");
      detailAbort = null;
    }
  }
}

function showSubTabLoading(label) {
  const body = detailPane?.querySelector("[data-subtab-body]");
  if (!body) return;
  const card = document.createElement("section");
  card.className = "moin-card";
  card.dataset.loadingCard = "1";
  const head = document.createElement("div");
  head.className = "moin-card-head";
  const heading = document.createElement("h2");
  heading.className = "moin-heading";
  heading.textContent = label || "Loading";
  head.appendChild(heading);
  const row = document.createElement("div");
  row.className = "moin-row";
  row.dataset.gap = "2";
  const dot = document.createElement("i");
  dot.className = "moin-dot";
  dot.dataset.state = "running";
  const text = document.createElement("span");
  text.className = "moin-small moin-muted";
  text.textContent = "Loading " + (label || "details").toLowerCase() + "…";
  row.append(dot, text);
  card.append(head, row);
  body.replaceChildren(card);
}

async function loadSubTabBody(url, label) {
  if (!detailPane || !url) return;
  const body = detailPane.querySelector("[data-subtab-body]");
  if (!body) {
    loadDetailPartial(url);
    return;
  }
  detailAbort?.abort();
  detailLazyAbort?.abort();
  detailLazyAbort = null;
  clearDetailLoadingTimer();
  const controller = new AbortController();
  detailAbort = controller;
  body.setAttribute("aria-busy", "true");
  let showedLoading = false;
  if (label) {
    detailLoadingTimer = setTimeout(() => {
      if (detailAbort === controller) {
        showedLoading = true;
        showSubTabLoading(label);
      }
    }, 120);
  }
  try {
    const res = await api(withBodyParam(url), { signal: controller.signal });
    const html = await res.text();
    if (detailAbort !== controller) return;
    clearDetailLoadingTimer();
    detailLoadFailed = false;
    body.innerHTML = html;
    detailLazyAbort = new AbortController();
    loadLazyPartials(body, detailLazyAbort.signal);
  } catch (err) {
    if (err.name === "AbortError" || detailAbort !== controller) return;
    clearDetailLoadingTimer();
    detailLoadFailed = true;
    const msg = err.message || "Could not load section";
    if (showedLoading || body.querySelector("[data-loading-card], [data-error-notice]") || label) {
      showDetailError(body, msg);
    }
    showToast("failed", msg, false, true);
  } finally {
    if (detailAbort === controller) {
      clearDetailLoadingTimer();
      body.removeAttribute("aria-busy");
      detailAbort = null;
    }
  }
}

function setSubTabCurrent(tab) {
  pageSubTab = tab || "overview";
  if (detailPane) detailPane.dataset.activeTab = pageSubTab;
  for (const el of document.querySelectorAll("[data-subtab]")) {
    if (el.dataset.subtab === pageSubTab) el.setAttribute("aria-current", "page");
    else el.removeAttribute("aria-current");
  }
}

function selectSubTabLink(link, push) {
  const subtabUrl = link.dataset.subtabUrl;
  const tab = link.dataset.subtab || "overview";
  if (!subtabUrl) return;
  if (tab === pageSubTab && !detailAbort && !detailLoadFailed) return;
  setSubTabCurrent(tab);
  if (push) {
    const nextUrl = new URL(location.href);
    nextUrl.searchParams.set("tab", tab);
    nextUrl.searchParams.delete("refresh");
    history.pushState(
      { partialUrl: subtabUrl, server: pageServer, app: pageApp, tab },
      "",
      nextUrl.pathname + nextUrl.search,
    );
  }
  loadSubTabBody(subtabUrl, tab === "overview" ? "" : link.textContent?.trim());
}

function selectPartialLink(link, push, options = {}) {
  const partialUrl = link.dataset.partialUrl;
  if (!partialUrl) return false;
  const nextServer = link.dataset.itemServer || "";
  const nextApp = link.dataset.itemApp || "";
  if (
    nextServer === pageServer &&
    nextApp === pageApp &&
    pageSubTab === "overview" &&
    !detailAbort &&
    !detailLoadFailed
  ) {
    if (options.focusDetail) focusFirstDetailAction();
    return false;
  }
  const overviewUrl = withTabParam(partialUrl, "overview");
  setMasterCurrent(link);
  setSubTabCurrent("overview");
  if (link.dataset.itemName) {
    document.title = link.dataset.itemName + " · " + binName;
  }
  if (push) {
    history.pushState(
      { partialUrl: overviewUrl, server: pageServer, app: pageApp, tab: "overview" },
      "",
      link.getAttribute("href"),
    );
  }
  loadDetailPartial(overviewUrl, { loadingLink: link, focusDetail: Boolean(options.focusDetail) });
  return true;
}

function findMasterLink(server, app) {
  return [...document.querySelectorAll("a[data-partial-url]")].find(
    (el) => (el.dataset.itemServer || "") === (server || "") && (el.dataset.itemApp || "") === (app || ""),
  );
}

function resolvePopstateTarget(state) {
  if (state?.partialUrl) {
    return {
      partialUrl: state.partialUrl,
      server: state.server || "",
      app: state.app || "",
      tab: state.tab || "overview",
      link: findMasterLink(state.server, state.app),
    };
  }
  const params = new URLSearchParams(location.search);
  const tab = params.get("tab") || "overview";
  const queryServer = params.get("server") || "";
  const queryApp = params.get("app") || "";
  const queryMatch = queryServer || queryApp ? findMasterLink(queryServer, queryApp) : null;
  const pathMatch = [...document.querySelectorAll("a[data-partial-url]")].find(
    (el) => el.getAttribute("href") === location.pathname,
  );
  const link = queryMatch || pathMatch || document.querySelector("a[data-partial-url]");
  if (!link) return null;
  return {
    partialUrl: withTabParam(link.dataset.partialUrl, tab),
    server: link.dataset.itemServer || "",
    app: link.dataset.itemApp || "",
    tab,
    link,
  };
}

document.addEventListener("input", (event) => {
  const masterFilter = event.target.closest("[data-master-filter]");
  if (!masterFilter) return;
  const q = masterFilter.value.trim().toLowerCase();
  for (const item of document.querySelectorAll("[data-master-item]")) {
    const hay = (item.dataset.search || item.textContent || "").toLowerCase();
    item.hidden = Boolean(q && !hay.includes(q));
  }
  for (const group of document.querySelectorAll("[data-master-group]")) {
    const items = [...group.querySelectorAll("[data-master-item]")];
    if (items.length === 0) continue;
    group.hidden = items.every((el) => el.hidden);
  }
});

const catalogSearch = document.querySelector("[data-catalog-search]");
const catalogSort = document.querySelector("[data-catalog-sort]");
const catalogGrouped = document.querySelector("[data-catalog-grouped]");
const catalogFlat = document.querySelector("[data-catalog-flat]");
const catalogFlatList = document.querySelector("[data-catalog-flat-list]");
const catalogEmpty = document.querySelector("[data-catalog-empty]");
let activeCatalogCat = "";

function updateCatalog() {
  if (!catalogGrouped || !catalogFlat || !catalogFlatList) return;
  const q = (catalogSearch?.value || "").trim().toLowerCase();
  const sort = catalogSort?.value || "category";
  const items = [...catalogGrouped.querySelectorAll("[data-catalog-item]")];
  const matched = [];

  for (const item of items) {
    const catOk = !activeCatalogCat || item.dataset.category === activeCatalogCat;
    const qOk = !q || (item.dataset.search || "").includes(q);
    const show = catOk && qOk;
    item.hidden = !show;
    if (show) matched.push(item);
  }

  for (const group of catalogGrouped.querySelectorAll("[data-catalog-group]")) {
    const hasVisible = [...group.querySelectorAll("[data-catalog-item]")].some((el) => !el.hidden);
    group.hidden = !hasVisible;
  }

  const empty = matched.length === 0;
  if (catalogEmpty) catalogEmpty.hidden = !empty;

  if (sort === "category" || empty) {
    catalogGrouped.hidden = empty;
    catalogFlat.hidden = true;
    return;
  }

  matched.sort((a, b) => {
    const cmp = (a.dataset.name || "").localeCompare(b.dataset.name || "");
    return sort === "za" ? -cmp : cmp;
  });
  catalogFlatList.textContent = "";
  for (const item of matched) {
    const clone = item.cloneNode(true);
    clone.hidden = false;
    const note = clone.querySelector(".moin-item-note");
    if (note && item.dataset.category) {
      note.textContent = item.dataset.category + " · " + note.textContent;
    }
    catalogFlatList.appendChild(clone);
  }
  catalogGrouped.hidden = true;
  catalogFlat.hidden = false;
}

catalogSearch?.addEventListener("input", updateCatalog);
catalogSort?.addEventListener("change", updateCatalog);

document.addEventListener("click", async (event) => {
  const snapPill = event.target.closest("[data-snap-filter]");
  if (snapPill) {
    const filter = snapPill.dataset.snapFilter || "all";
    for (const el of document.querySelectorAll("[data-snap-filter]")) {
      el.setAttribute("aria-pressed", el === snapPill ? "true" : "false");
    }
    let visible = 0;
    for (const row of document.querySelectorAll("[data-snap-row]")) {
      const target = row.dataset.snapTarget || "";
      const show = filter === "all" || target === filter || target === "both";
      row.hidden = !show;
      if (show) visible++;
    }
    const snapEmpty = document.querySelector("[data-snap-empty]");
    if (snapEmpty) snapEmpty.hidden = visible > 0;
    return;
  }

  const catPill = event.target.closest("[data-catalog-cat]");
  if (catPill) {
    activeCatalogCat = catPill.dataset.catalogCat || "";
    for (const el of document.querySelectorAll("[data-catalog-cat]")) {
      el.setAttribute("aria-pressed", el === catPill ? "true" : "false");
    }
    updateCatalog();
    return;
  }

  if (event.target.closest("[data-open-palette]")) {
    openPalette();
    return;
  }
  if (event.target.closest("[data-output-copy]")) {
    copyText(outputLog?.textContent || "", event.target.closest("[data-output-copy]"));
    return;
  }
  if (event.target.closest("[data-toast-details]")) {
    if (outputDialog && !outputDialog.open) outputDialog.showModal();
    return;
  }
  if (event.target.closest("[data-toast-close]")) {
    if (toastEl) toastEl.hidden = true;
    return;
  }
  const modalBtn = event.target.closest("[data-open-modal]");
  if (modalBtn) {
    const spec = JSON.parse(modalBtn.dataset.openModal);
    openActionModal(spec, false);
    return;
  }
  const confirmBtn = event.target.closest("[data-confirm-modal]");
  if (confirmBtn) {
    const spec = JSON.parse(confirmBtn.dataset.confirmModal);
    openConfirmModal(spec);
    return;
  }
  const refreshLink = event.target.closest('a[href="?refresh=1"]');
  if (refreshLink && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
    event.preventDefault();
    location.assign(refreshURL());
    return;
  }
  const subTabLink = event.target.closest("a[data-subtab-url]");
  if (
    subTabLink &&
    detailPane?.dataset.partialSwap === "true" &&
    !event.defaultPrevented &&
    event.button === 0 &&
    !event.metaKey &&
    !event.ctrlKey &&
    !event.shiftKey &&
    !event.altKey
  ) {
    event.preventDefault();
    selectSubTabLink(subTabLink, true);
    return;
  }
  const partialLink = event.target.closest("a[data-partial-url]");
  if (
    partialLink &&
    detailPane?.dataset.partialSwap === "true" &&
    !event.defaultPrevented &&
    event.button === 0 &&
    !event.metaKey &&
    !event.ctrlKey &&
    !event.shiftKey &&
    !event.altKey
  ) {
    event.preventDefault();
    selectPartialLink(partialLink, true);
    return;
  }
  const dialogClose = event.target.closest("[data-dialog-close]");
  if (dialogClose) {
    const dialog = dialogClose.closest("dialog");
    if (dialog === outputDialog) {
      dismissOutputDialog();
      return;
    }
    if (dialog === askDialog && activeRunId) {
      sendAnswer({ stopped: true });
    }
    dialog?.close();
    return;
  }
  const runBtn = event.target.closest("[data-run-args]");
  if (runBtn) {
    const args = JSON.parse(runBtn.dataset.runArgs);
    startRun(args);
    return;
  }
  if (event.target.closest("[data-output-reload]")) {
    location.assign(refreshURL());
    return;
  }
  if (event.target.closest("[data-output-cancel]") && activeRunId) {
    cancelledRunId = activeRunId;
    try {
      await api("/api/runs/" + encodeURIComponent(activeRunId) + "/cancel", { method: "POST" });
    } catch {}
    return;
  }
  if (event.target.closest("[data-stop-web]")) {
    if (quitDialog && !quitDialog.open) {
      quitDialog.showModal();
    }
    return;
  }
  if (event.target.closest("[data-confirm-quit]")) {
    if (quitDialog?.open) quitDialog.close();
    try {
      await api("/api/stop", { method: "POST" });
    } catch {}
    closeStream();
    sessionStorage.removeItem("moin-web-run");
    document.body.textContent = "";
    const main = document.createElement("main");
    main.className = "moin-page moin-content";
    const p = document.createElement("p");
    p.className = "moin-lead moin-center";
    p.textContent = "Stopped. Close this tab.";
    main.appendChild(p);
    document.body.appendChild(main);
  }
});

window.addEventListener("popstate", (event) => {
  if (detailPane?.dataset.partialSwap !== "true") return;
  const target = resolvePopstateTarget(event.state);
  if (!target) return;
  const sameItem =
    target.server === pageServer &&
    target.app === pageApp &&
    Boolean(detailPane.querySelector("[data-subtab-body]"));
  if (sameItem) {
    setSubTabCurrent(target.tab);
    loadSubTabBody(target.partialUrl, "");
    return;
  }
  if (target.link) {
    setMasterCurrent(target.link);
    if (target.link.dataset.itemName) {
      document.title = target.link.dataset.itemName + " · " + binName;
    }
  }
  setSubTabCurrent(target.tab);
  loadDetailPartial(target.partialUrl);
});

if (detailPane?.dataset.partialSwap === "true") {
  const initialUrl = activePartialUrl();
  if (initialUrl) {
    history.replaceState(
      { partialUrl: initialUrl, server: pageServer, app: pageApp, tab: pageSubTab },
      "",
      location.pathname + location.search,
    );
  }
  detailLazyAbort = new AbortController();
  loadLazyPartials(detailPane, detailLazyAbort.signal);
}
loadLazyPartials(document, null);

if (activeRunId) {
  connectRun(activeRunId, root.dataset.activeLine || "Running", []);
}
