// RailSwitch dashboard. The server renders every fragment; this script
// only swaps them in from the event stream, and drives keys, dialogs,
// notifications, the palette filter and the color preview. A module
// (strict); its page-free logic is logic.js, tested by `node --test`.
import { fuzzy, target, hookLines, addTaskEdits, taskWay, pageQuery, termShown, termFront, termCloses, termFont, termFontKey, termID, settingsTab, noteFileName, cardPlan, controlKey, tidyQuestion } from "./logic.js";

const body = document.body;
const prefix = body.dataset.prefix;
const view = body.dataset.view || ""; // "", settings, settingsfile, images, library, editor, review, import, machine, notes, orchestrator or new
const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];
const sortStore = "railswitch.sort." + prefix;
const projectStore = "railswitch.project";
const tabStore = "railswitch.tab." + prefix + "."; // + the slug, in sessionStorage
const wtStore = "railswitch.wt." + prefix;
const daysStore = "railswitch.usagedays"; // the usage views' range (D187)

// recall and remember read and write this browser's local storage, which a
// private window or blocked site data makes throw: the page works without.
function recall(key) {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function remember(key, value) {
  try {
    localStorage.setItem(key, value);
  } catch {}
}
const noticeStore = "railswitch.notice";
const listStore = "railswitch.list"; // "hidden": folded into tabs (D313)
const sideList = matchMedia("(min-width:1600px)"); // app.css puts the list beside the worktree

// Events.

let es = null;
let retry = null;
let failures = 0;

function connect() {
  if (es) es.close();
  clearTimeout(retry);
  // The new page has a prefix only once Create starts its job.
  const q = new URLSearchParams({ p: body.dataset.prefix, w: body.dataset.sel || "", sort: body.dataset.sort || "name", days: body.dataset.days || "", view: view === "new" || view === "machine" || view === "import" || view === "welcome" ? "new" : view === "library" ? "library" : view ? "settings" : "" });
  es = new EventSource("/events?" + q);
  es.onopen = () => {
    failures = 0;
    connection("");
  };
  es.onmessage = (m) => handle(JSON.parse(m.data));
  es.onerror = () => {
    failures++;
    // The browser retries a dropped stream itself; a refused one is
    // closed, so try again later (after a restart, or a new login).
    if (es.readyState === EventSource.CLOSED) {
      fetch(location.pathname, { method: "HEAD", credentials: "same-origin" })
        .then((r) => connection(r.status === 401 ? "Logged out — run `railswitch dashboard` for a new link" : "Disconnected — retrying"))
        .catch(() => connection("Disconnected — retrying"));
      retry = setTimeout(connect, 3000);
    } else if (failures > 1) {
      connection("Disconnected — retrying");
    }
  };
}

// connection shows why the page is no longer live ("" hides it): what it
// shows may be stale.
function connection(text) {
  const c = $("#conn");
  c.textContent = text;
  c.hidden = !text;
}

function handle(ev) {
  if (ev.type === "html" || ev.type === "job") {
    swap(ev.id, ev.html);
    processJobs(false);
  } else if (ev.type === "notify") notify(ev);
}

// processJobs reloads the Requests tab when a recording's processing job
// starts or ends (D269): its row's status changes. seed only notes what
// the page shows now.
const processSeen = new Map(); // job element id to state
function processJobs(seed) {
  let changed = false;
  $$(".job[data-process]").forEach((j) => {
    if (processSeen.get(j.id) !== j.dataset.state) {
      processSeen.set(j.id, j.dataset.state);
      changed = true;
    }
  });
  if (changed && !seed && panelShown.startsWith("requests ")) loadPanel();
}

function swap(id, html) {
  const el = document.getElementById(id);
  if (!el) return;
  const t = document.createElement("template");
  t.innerHTML = html;
  const next = t.content.firstElementChild;
  if (!next) return;
  // Each job's output stays where the reader left it; one at its end
  // (or new) follows the new lines.
  const scroll = {};
  // Folds and menus the reader opened or closed stay so.
  const kept = {};
  $$("details[data-keep]", el).forEach((d) => (kept[d.dataset.keep] = d.open));
  $$(".out", el).forEach((o) => {
    const job = o.closest(".job");
    if (job) scroll[job.id] = o.scrollTop + o.clientHeight >= o.scrollHeight - 4 ? null : o.scrollTop;
  });
  // So does what they typed and did not send.
  const typed = $$("input[data-keep]", el).map((i) => [i.dataset.keep, i.value]);
  const across = el.scrollLeft; // the list as tabs
  const at = document.activeElement;
  const focused = el.contains(at) ? controlKey(at) : "";
  el.replaceWith(next);
  next.scrollLeft = across;
  $$("details[data-keep]", next).forEach((d) => {
    if (d.dataset.keep in kept) d.open = kept[d.dataset.keep];
  });
  for (const [key, value] of typed) {
    const i = $(`input[data-keep="${CSS.escape(key)}"]`, next);
    if (i) i.value = value;
  }
  $$(".out", next).forEach((o) => {
    const job = o.closest(".job");
    const top = job ? scroll[job.id] : null;
    o.scrollTop = top == null ? o.scrollHeight : top;
  });
  if (focused) $$("a, button, summary, input", next).find((x) => controlKey(x) === focused)?.focus({ preventScroll: true });
  afterSwap(id);
}

// markCurrent marks the header link of the page shown: the longest one the
// path is or lies under (a project's worktrees link covers its worktrees).
function markCurrent() {
  let best = null;
  for (const a of document.querySelectorAll("#header a.hb[href^='/']")) {
    a.removeAttribute("aria-current");
    const h = a.getAttribute("href");
    if ((location.pathname === h || location.pathname.startsWith(h + "/")) && (!best || h.length > best.getAttribute("href").length)) best = a;
  }
  if (best) best.setAttribute("aria-current", "page");
  // A page in a menu marks the menu too; Setup then says which it is.
  for (const d of $$("#header details.menu")) {
    const on = !!best && d.contains(best);
    $("summary", d).toggleAttribute("data-on", on);
    const name = $("[data-setup]", d);
    if (name) name.textContent = on ? best.textContent : "Setup";
  }
}

// headerHeight tells the CSS how tall the header is (it wraps in a narrow
// window): it stays at the top, and what sticks or scrolls into view
// below it keeps clear of it.
function headerHeight() {
  document.documentElement.style.setProperty("--hd-h", ($("#header")?.offsetHeight || 0) + "px");
}
addEventListener("resize", headerHeight);
headerHeight(); // every page, before its own start

function afterSwap(id) {
  if (id === "header") {
    headerHeight();
    markCurrent();
    const key = $("#orch-link")?.dataset.key || "";
    if (view === "orchestrator" && key !== orchKey) {
      loadCards();
      loadPanel(); // the requests sent to it
    }
    if (view === "orchestrator") showUnsaved();
    orchKey = key;
    // Worktrees returns to the worktree last shown (after markCurrent,
    // which matches the plain link).
    const last = prefix && recall(wtStore);
    for (const a of $$("#header a.hb")) if (last && a.getAttribute("href") === "/p/" + prefix) a.href = pageURL(last);
    const n = Number($("#header").dataset.need || 0);
    document.title = n ? `(${n}) RailSwitch` : "RailSwitch";
    const btn = $("[data-notify]");
    if (btn) btn.hidden = !("Notification" in window) || Notification.permission !== "default";
  } else if (id === "projects") {
    filterSwitcher();
  } else if (id === "list") {
    filterList();
    termsShown();
  } else if (id === "jobs") {
    showJob();
    [...watched.keys()].forEach(jobEnded);
  } else if (id === "detail") {
    const slug = $("#detail").dataset.slug || "";
    body.dataset.sel = slug;
    if (slug) remember(wtStore, slug);
    // The worktree shown may not be the URL's (it was removed): follow it.
    // A URL without one stays: a narrow window shows the list for it.
    if (slug && body.dataset.pane === "detail" && location.pathname + location.search !== pageURL(slug)) history.replaceState(null, "", pageURL(slug));
    showTab();
    termsShown(); // showTab returns early on a detail without tabs
    showUnsaved();
    // The Database tab's buttons need the worktree running (#255): it reads
    // its content again when the worktree shown starts or stops.
    const state = slug + ("stopped" in $("#detail").dataset ? " stopped" : " running");
    if (wtState && state !== wtState && wtState.startsWith(slug + " ") && panelShown === "database " + slug) loadPanel();
    wtState = state;
    // Its requests moved on: the Requests tab reads them again.
    const reqs = slug + " " + ($("#req-key")?.dataset.key || "");
    if (reqs !== reqShown && reqShown.startsWith(slug + " ") && panelShown === "requests " + slug) loadPanel();
    reqShown = reqs;
    if (slug && openIn?.slug === slug) {
      const btn = openIn.btn;
      openIn = focusOn = null;
      openTermPanel(btn);
    }
    if (slug && focusOn === slug) {
      focusOn = null;
      focusShownTerm();
    }
  }
}

// focusShownTerm gives the focus to the terminal panel shown, if any; one
// still loading (restored from the server) takes it once it's ready.
function focusShownTerm() {
  const p = $$("#terms .term-panel").find((p) => !p.hidden);
  if (!p) return;
  if (p.focusTerm) p.focusTerm();
  else p.focusWanted = true;
}

// The detail's tabs: Overview shows every card, another tab only its own
// (CSS, from body[data-tab]). Each worktree keeps its own for the browser
// tab's session (sessionStorage); one not yet shown opens on Overview.

function tabFor(slug) {
  try {
    return sessionStorage.getItem(tabStore + slug);
  } catch {
    return null;
  }
}
function keepTab(slug, tab) {
  try {
    sessionStorage.setItem(tabStore + slug, tab);
  } catch {}
}

function showTab(tab) {
  const tabs = $$("#detail [data-tab]");
  if (!tabs.length) return;
  const slug = $("#detail").dataset.slug || "";
  if (tab) keepTab(slug, tab);
  tab = tab || tabFor(slug) || "overview";
  if (!tabs.some((b) => b.dataset.tab === tab)) tab = "overview";
  body.dataset.tab = tab;
  tabs.forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.tab === tab)));
  termsShown();
  // The Whiteboard and Database tabs read their content each time they
  // are shown, not on each redraw of the detail (D218, #222).
  const shown = tabPanels[tab] ? tab + " " + slug : "";
  if (shown && shown !== panelShown) {
    panelShown = shown;
    loadPanel();
  }
  panelShown = shown;
}

// The tabs whose content is read from the server: the box, the path
// under the worktree's, and what the error names.
const tabPanels = {
  whiteboard: ["#board", "/whiteboard-panel", "The whiteboard"],
  database: ["#dbpanel", "/database-panel", "The database tab"],
  requests: ["#reqpanel", "/requests-panel", "The requests tab"],
  settings: ["#wtset", "/settings-panel", "The settings tab"],
};
let panelShown = ""; // "<tab> <worktree>" of the panel shown; "": none
let wtState = ""; // "<worktree> stopped|running" of the detail last shown
let reqShown = ""; // "<worktree> <key>" of the requests last shown

// panelBusy: a text being written or a recording playing in box, which a
// reload would lose; the next change or a form's job loads it instead.
function panelBusy(box) {
  return $$("textarea", box).some((t) => t.value !== t.defaultValue) || $$("video", box).some((v) => !v.paused);
}
async function loadPanel() {
  const want = panelShown;
  if (!want) return;
  const [tab, slug] = want.split(" ");
  const [sel, path, what] = tabPanels[tab];
  const box = $(sel);
  if (!box) return;
  let html;
  try {
    const r = await fetch("/p/" + encodeURIComponent(prefix) + "/" + encodeURIComponent(slug) + path, { credentials: "same-origin" });
    html = await r.text();
    if (!r.ok) throw new Error(html.trim() || r.statusText);
  } catch (e) {
    if (panelShown === want) box.textContent = what + " did not load: " + e.message;
    return;
  }
  if (panelShown !== want) return; // another is shown by now
  if ($(".req-panel", box)?.dataset.slug === slug && panelBusy(box)) return;
  box.innerHTML = html;
  if (tab === "settings") {
    startStaged();
    loadAgentConfig();
  }
  focusAnswer();
}

// loadAgentConfig reads the agent config into the Settings tab, after the
// rest: comparing takes longer (D331). url: another list than the one shown.
async function loadAgentConfig(url) {
  const box = $("#agentcfg");
  if (!box) return;
  if (url) box.dataset.url = url;
  const want = box.dataset.url;
  const r = await fetch(want, { credentials: "same-origin" }).catch(() => null);
  const text = r ? await r.text() : "the dashboard didn't answer";
  if (!box.isConnected || box.dataset.url !== want) return; // another is shown by now
  if (r?.ok) box.innerHTML = text;
  else $("p", box).textContent = "The agent config did not load: " + text.trim();
}
document.addEventListener("change", (e) => {
  const f = e.target.closest("#agentcfg .cfg-form");
  if (!f) return;
  const n = $$("input[name=item]:checked", f).length;
  const b = $("button[data-save]", f);
  b.disabled = n === 0;
  b.textContent = "Save " + n + (n === 1 ? " change" : " changes") + b.dataset.save;
});

// goWait shows where slug waits for the user: its Requests tab, with the
// answer box focused, or its Agent tab (D317).
let answerWanted = ""; // the worktree whose answer box takes the focus once it shows
function goWait(slug, tab) {
  if (slug === $("#detail")?.dataset.slug) {
    body.dataset.pane = "detail";
    showTab(tab);
  } else {
    keepTab(slug, tab);
    select(slug, true);
  }
  answerWanted = tab === "requests" ? slug : "";
  focusAnswer();
}
function focusAnswer() {
  if (!answerWanted || panelShown !== "requests " + answerWanted) return;
  const box = $(`#reqpanel .req-panel[data-slug="${CSS.escape(answerWanted)}"] .req-answer textarea`);
  if (!box) return;
  answerWanted = "";
  box.focus();
}

// The list's filter: a worktree shows while its name or branch holds the
// text; a group with none showing hides.

function filterList() {
  const f = $("#wt-filter");
  if (!f) return;
  const q = f.value.trim().toLowerCase();
  $$("#list tr[data-slug]").forEach((tr) => (tr.hidden = q !== "" && !tr.dataset.filter.toLowerCase().includes(q)));
  $$("#list tbody.grp").forEach((g) => (g.hidden = !$$("tr[data-slug]", g).some((tr) => !tr.hidden)));
}

// Notifications.

function notify(ev) {
  if (!("Notification" in window) || Notification.permission !== "granted") return;
  const n = new Notification(ev.title, { body: ev.body, tag: ev.tag, renotify: true });
  n.onclick = () => {
    window.focus();
    n.close();
    const [, , p, slug] = ev.url.split("/");
    if (p === prefix && slug) select(slug, true);
    else location.href = ev.url;
  };
}

// Selection: the URL follows; the stream restarts with the new worktree
// and sends its detail and jobs.

function pageURL(slug) {
  return "/p/" + encodeURIComponent(prefix) + "/" + encodeURIComponent(slug) + pageQuery(body.dataset.sort, body.dataset.days);
}

// focusOn is the worktree a click selected: when its detail arrives, its
// shown terminal takes the focus, as a click on a tab gives it (#251). ↑↓
// leaves it, so the keys stay in the list.
let focusOn = null;

// openIn is the terminal a row's button asks for (D309): it opens once that
// worktree's detail arrives. {slug, btn}, btn as openTermPanel takes it.
let openIn = null;

function select(slug, push) {
  $$("#list tr[data-slug]").forEach((tr) => tr.classList.toggle("sel", tr.dataset.slug === slug));
  body.dataset.sel = slug;
  focusOn = push ? slug : null;
  openIn = null; // another worktree was picked first
  answerWanted = "";
  hideToast(); // a "Running" toast is about the worktree left: its job is not in the next list
  // A click opens the detail (a narrow window shows one pane); ↑↓ doesn't.
  if (push) body.dataset.pane = "detail";
  // ↑↓ on the list keeps its URL, so Back returns to the list, not a detail.
  if (push || body.dataset.pane !== "list") history[push ? "pushState" : "replaceState"](null, "", pageURL(slug));
  connect();
}

function move(delta) {
  const rows = $$("#list tr[data-slug]:not([hidden])");
  if (!rows.length) return;
  let i = rows.findIndex((tr) => tr.classList.contains("sel"));
  i = Math.min(rows.length - 1, Math.max(0, i + delta));
  rows[i].scrollIntoView({ block: "nearest" });
  select(rows[i].dataset.slug, false);
}

// A #name on a page of sections is a move too: its section opens (hashchange).
window.addEventListener("popstate", () => $("[data-spanel]") || location.reload());

// Clicks.

document.addEventListener("click", (e) => {
  const t = e.target;
  const sortLink = t.closest("a[data-sort]");
  if (sortLink) {
    remember(sortStore, new URL(sortLink.href).searchParams.get("sort") || "name");
    return;
  }
  // The usage range (D187): kept in the URL and this browser, and the
  // stream restarts to send the usage views for it.
  const daysLink = t.closest("a[data-days]");
  if (daysLink && !e.ctrlKey && !e.metaKey && !e.shiftKey && e.button === 0) {
    e.preventDefault();
    body.dataset.days = daysLink.dataset.days;
    remember(daysStore, daysLink.dataset.days);
    history.replaceState(null, "", location.pathname + pageQuery(body.dataset.sort, body.dataset.days));
    connect();
    return;
  }
  // A worktree's segment of the usage chart opens its Agent tab.
  const usageWT = t.closest("#usage a[data-usage-wt]");
  if (usageWT && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
    e.preventDefault();
    keepTab(usageWT.dataset.usageWt, "agent");
    select(usageWT.dataset.usageWt, true);
    return;
  }
  // An open menu closes on a click outside it, or on one of its items.
  $$("details.menu[open]").forEach((d) => {
    if (!d.contains(t) || t.closest(".menu-pop a, .menu-pop button")) d.open = false;
  });
  // The list beside the worktree folds into tabs and back (D313); where it
  // only folds for a terminal, showing it leaves the terminal's tab.
  const listBtn = t.closest("[data-list]");
  if (listBtn) {
    const hide = listBtn.dataset.list === "hide";
    if (sideList.matches) {
      remember(listStore, hide ? "hidden" : "");
      termsShown();
      $(hide ? "[data-list=show]" : "[data-list=hide]")?.focus();
    } else showTab("overview");
    return;
  }
  if (t.closest("[data-skip]")) {
    e.preventDefault(); // a #hash of its own would reload the page (popstate)
    $(".d-acts :is(a, button:not(:disabled), summary)")?.focus();
    return;
  }
  if (t.closest("#palette [data-opens]")) $("#palette").close(); // the line then does what the same button does
  // What waits for you, in the header, on a row, in the head or the palette;
  // a page without the list follows the header's link.
  const wait = t.closest("[data-wait]");
  if (wait && $("#list") && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
    e.preventDefault();
    return goWait(wait.dataset.wait, wait.dataset.waitTab);
  }
  const goTab = t.closest("[data-goto-tab]");
  if (goTab) {
    e.preventDefault();
    showTab(goTab.dataset.gotoTab);
    return;
  }
  const tabBtn = t.closest("#detail [data-tab]");
  if (tabBtn) {
    showTab(tabBtn.dataset.tab);
    // A click on a tab, not a redraw, takes the focus to its terminal (#243).
    focusShownTerm();
    return;
  }
  const row = t.closest("#list tr[data-slug]");
  if (row && !t.closest("a.pr, .r-acts") && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
    e.preventDefault();
    select(row.dataset.slug, true);
    return;
  }
  const palTask = t.closest("#palette button[name=task]");
  if (palTask) {
    e.preventDefault(); // not the form's submit: runPaletteTask picks the way
    return runPaletteTask(palTask, e.shiftKey);
  }
  const termBtn = t.closest("[data-term]");
  if (termBtn) {
    const slug = termBtn.closest("#list tr[data-slug]")?.dataset.slug;
    if (!slug || slug === $("#detail")?.dataset.slug) return openTermPanel(termBtn);
    keepTab(slug, termBtn.dataset.termTab);
    select(slug, true);
    openIn = { slug, btn: { dataset: { ...termBtn.dataset } } };
    return;
  }
  if (t.closest("[data-palette]")) return openPalette();
  const sw = t.closest("[data-switch-url]");
  if (sw) return switchAgent(sw);
  const opener = t.closest("[data-open]");
  if (opener) return openDialog(opener.dataset.open);
  if (t.closest("button[data-colors]")) return openColors();
  if (t.closest("[data-colors-reset]")) return presetColors(t.closest("form"));
  if (t.closest("[data-notify]")) {
    Notification.requestPermission().then(() => afterSwap("header"));
    return;
  }
  // The Machine page's extension token (D257): read only when asked.
  const tokBtn = t.closest("[data-ext-token], [data-ext-token-new]");
  if (tokBtn) {
    const renew = tokBtn.hasAttribute("data-ext-token-new");
    if (renew && !confirm("Make a new extension token? The old one stops working at once: paste the new one into the extension's settings.")) return;
    fetch(renew ? tokBtn.dataset.extTokenNew : tokBtn.dataset.extToken, { method: renew ? "POST" : "GET", credentials: "same-origin" }).then(async (r) => {
      const text = (await r.text()).trim();
      if (!r.ok) return toast("The token did not load: " + (text || r.statusText), true);
      const box = $("#ext-token");
      box.textContent = text;
      box.hidden = false;
      $("[data-ext-copy]").hidden = false;
      if (renew) toast("New token made: paste it into the extension's settings", false);
    });
    return;
  }
  if (t.closest("[data-ext-copy]")) {
    navigator.clipboard.writeText($("#ext-token").textContent).then(() => toast("Token copied", false), () => toast("Copy did not work: select the token and copy it", true));
    return;
  }
  // The Whiteboard tab's Clear (D218): refused when the board was saved
  // since the tab read it.
  const clear = t.closest("[data-board-clear]");
  if (clear) {
    if (!confirm("Clear this worktree's whiteboard? The drawing is deleted.")) return;
    fetch(clear.dataset.boardClear, { method: "POST", credentials: "same-origin" }).then(async (r) => {
      if (!r.ok) return toast("The whiteboard was not cleared: " + ((await r.text()).trim() || r.statusText), true);
      loadPanel();
    }, (e) => toast("The whiteboard was not cleared: " + e.message, true));
    return;
  }
  // A row of the Terminals list goes to its terminal (#226): the
  // worktree's page, on the tab that shows it.
  const ttyRow = t.closest("tr[data-tty-go]");
  if (ttyRow && !t.closest("button")) {
    e.preventDefault();
    const d = ttyRow.dataset;
    try {
      sessionStorage.setItem("railswitch.tab." + d.prefix + "." + d.slug, d.tab);
    } catch {
      // storage off: the page opens on its usual tab
    }
    location.href = d.ttyGo;
    return;
  }
  const cfg = t.closest("a[data-agentcfg]");
  if (cfg) {
    e.preventDefault();
    loadAgentConfig(cfg.href);
    return;
  }
  const dlgLink = t.closest("a[data-dialog]");
  if (dlgLink) {
    e.preventDefault();
    loadDialog(dlgLink.dataset.dialog, dlgLink.href);
    return;
  }
  if (t.closest("[data-cancel]")) t.closest("dialog").close();
  if (!t.closest("#toast")) return;
  hideToast();
});

// A menu opens to the left of its button, or to the right when the left
// has no room (a button near the window's left edge).
document.addEventListener(
  "toggle",
  (e) => {
    const d = e.target;
    if (!(d instanceof HTMLDetailsElement) || !d.classList.contains("menu") || !d.open) return;
    const pop = $(".menu-pop", d);
    pop.classList.remove("rightward");
    if (pop.getBoundingClientRect().left < 8) pop.classList.add("rightward");
  },
  true,
);

function openDialog(id) {
  const d = document.getElementById(id);
  if (!d || d.open) return;
  d.showModal();
  const first = $("input:not([type=hidden])", d);
  if (first) first.focus();
  if (id === "switcher") filterSwitcher();
}

async function loadDialog(id, url) {
  const r = await fetch(url, { credentials: "same-origin" });
  const text = await r.text();
  if (!r.ok) return toast(text, true);
  const d = document.getElementById(id);
  d.innerHTML = text;
  if (!d.open) d.showModal();
  const first = $("input:not([type=hidden]):not([type=checkbox]), button", d);
  if (first) first.focus();
  return d;
}

// Forms: every form[data-post] is posted with fetch; the answer is a
// toast (202: started; else the server's message).

document.addEventListener("submit", (e) => {
  const f = e.target;
  if (f.classList.contains("colors-form")) {
    e.preventDefault();
    postColors(f, new URLSearchParams(new FormData(f)));
    return;
  }
  if (f.matches("form.pcard")) {
    e.preventDefault();
    if (e.submitter.dataset.confirm && !confirm(e.submitter.dataset.confirm)) return;
    postCard(f, e.submitter);
    return;
  }
  if (!f.matches("form[data-post]")) return;
  e.preventDefault();
  const by = e.submitter;
  // A button's own data-confirm (even "": ask nothing) wins over its form's.
  const ask = by && by.hasAttribute("data-confirm") ? by.dataset.confirm : f.dataset.confirm;
  if (ask && !confirm(ask)) return;
  const remove = f.classList.contains("remove");
  if (remove && f.elements.confirm && f.elements.confirm.value !== f.dataset.slug) {
    return toast("Type " + f.dataset.slug + " to confirm.", true);
  }
  post(f, new URLSearchParams(new FormData(f, by)), by && by.hasAttribute("formaction") ? by.formAction : f.action);
});

async function post(f, data, url = f.action) {
  const r = await fetch(url, {
    method: "POST", body: data, credentials: "same-origin", headers: { Accept: "application/json" },
  });
  if (r.ok) {
    const j = await r.json().catch(() => ({}));
    // A job the Database or Requests tab started rereads it when it ends (#222).
    // The agent config does too, while it shows.
    // A renamed worktree's page has a new address.
    const renamed = f.dataset.renamed && f.dataset.renamed + data.get("name");
    if (j.id) followJob(j, f.hasAttribute("data-show-job"), renamed ? (ok) => ok && location.assign(renamed) : f.closest("#dbpanel, #reqpanel, #newrequest") ? loadPanel : f.closest("#agentdefault, #agentcfg") ? configSaved : null);
    else toast(j.label ? "Started: " + j.label : "Done", false);
    if (f.closest("#reqpanel")) f.reset(); // sent: nothing to lose any more (panelBusy)
    if (f.hasAttribute("data-close")) {
      const d = f.closest("dialog");
      if (d) d.close();
      f.reset();
    }
  } else {
    toast((await r.text()).trim(), true);
  }
}

// configSaved reads the agent config shown and the count again,
// after a job that saved or took a config.
function configSaved() {
  const d = $("#agentdefault");
  if (d?.open) loadDialog("agentdefault", $(".agentdefault", d).dataset.url);
  loadAgentConfig();
  unsaved.at = 0;
  showUnsaved();
}

// showUnsaved says on the Agent card and the Settings tab, or the
// Orchestrator page, how many config changes aren't saved.
// Reading them takes a moment, so a redraw of the same worktree's card shows
// the last count for a minute.
const unsaved = { url: "", at: 0, n: "0" };
async function showUnsaved() {
  const el = $("[data-unsaved]");
  if (!el) return;
  const url = el.dataset.unsaved;
  const show = (el) => {
    const none = unsaved.n === "0";
    const tab = $("#detail [data-tab=settings]");
    if (!tab) return (el.textContent = none ? "" : unsaved.n + " unsaved config change" + (unsaved.n === "1" ? "" : "s"));
    el.textContent = none ? "see Settings" : unsaved.n + " unsaved change" + (unsaved.n === "1" ? "" : "s");
    if (none) delete tab.dataset.n;
    else tab.dataset.n = "· " + unsaved.n + " unsaved";
  };
  if (unsaved.url === url) {
    show(el);
    if (Date.now() - unsaved.at < 60000) return;
  } else unsaved.n = "0";
  unsaved.url = url;
  unsaved.at = Date.now();
  const r = await fetch(url, { credentials: "same-origin" }).catch(() => null);
  if (!r || !r.ok) return;
  const n = await r.text();
  if (unsaved.url !== url) return; // another worktree is shown by now
  unsaved.n = n;
  const now = $("[data-unsaved]");
  if (now) show(now);
}

// followJob says a started job is running until the jobs list shows it
// ended (a click on the toast hides it sooner), and with show scrolls to
// the job when it appears and when it ends: its output is what was asked for.
// then, if given, runs when it ends too.
function followJob(j, show, then) {
  toast("Running: " + j.label + ". You can keep working; its output is under Jobs.", false, true);
  if (show) reveal = j.id;
  watched.set(j.id, (state) => {
    // A dialog can cover the job's output: a failure gives the command's error.
    const last = document.querySelector("#job-" + CSS.escape(j.id) + " .out")?.textContent.trim().split("\n").at(-1) || "";
    const why = state !== "ok" && last.startsWith("railswitch: ") ? ". " + last.slice("railswitch: ".length) : "";
    toast(j.label + ": " + state + why, state !== "ok");
    if (then) then(state === "ok");
    if (show) document.getElementById("job-" + j.id)?.scrollIntoView({ block: "start" });
  });
  showJob();
  jobEnded(j.id); // it may have ended before this answer came
}

// showJob scrolls to the job followJob asked to show, once it is listed.
let reveal = null;
function showJob() {
  const el = reveal && document.getElementById("job-" + reveal);
  if (!el) return;
  reveal = null;
  el.scrollIntoView({ block: "start" });
}

// The toast is a popover: shown again each time, it goes on top of the
// top layer, above a modal dialog that is open (an error a dialog's form
// caused would otherwise sit behind it).
let toastTimer = null;
function toast(text, err, stay) {
  const t = $("#toast");
  t.textContent = text;
  t.classList.toggle("err", !!err);
  hideToast();
  t.showPopover();
  clearTimeout(toastTimer);
  if (!stay) toastTimer = setTimeout(hideToast, err ? 8000 : 3000);
}

function hideToast() {
  const t = $("#toast");
  if (t.matches(":popover-open")) t.hidePopover();
}

// Keys.

// Terminal panels (D149, D191): docked in #terms, outside the detail that
// SSE replaces, so switching tabs or worktrees keeps them; termsShown
// shows only the shown worktree's, an agent's on the Agent tab and the
// others on Terminals. A button with data-term-tab shows that tab first; a
// terminal already open is shown again, not opened twice. The ✕ ends the
// terminal's program; leaving the page doesn't (D205): the server keeps it
// running, and restoreTerms shows it again. again is such a terminal
// ({slug, seq}): its panel opens without taking the tab, the scroll or the focus.
async function openTermPanel(btn, again) {
  const dock = $("#terms");
  if (!dock) return;
  const key = termID(btn.dataset.term);
  const slug = again ? again.slug : $("#detail")?.dataset.slug || "";
  if (!again) {
    termFronts.set(slug, key);
    parked = parked.filter((p) => termID(p.dataset.term) !== key);
    if (btn.dataset.termTab) showTab(btn.dataset.termTab);
  }
  const open = $$(".term-panel", dock).find((p) => termID(p.dataset.termUrl) === key);
  if (open) {
    if (again) return;
    termsShown();
    open.scrollIntoView({ block: "nearest" });
    open.focusTerm?.();
    return;
  }
  const panel = document.createElement("section");
  panel.className = "term-panel";
  // Not data-term: a click in the panel would then open it again.
  panel.dataset.termUrl = btn.dataset.term;
  panel.dataset.slug = slug;
  panel.dataset.label = btn.dataset.termLabel || "terminal";
  panel.dataset.seq = again ? again.seq : ++termSeq;
  if ("termAgent" in btn.dataset) panel.dataset.agent = "";
  const head = document.createElement("header");
  // An agent's panel says its name; the others share the place, so theirs
  // switches between them (D311), filled by termsShown.
  const title = document.createElement("agent" in panel.dataset ? "b" : "nav");
  title.className = "term-tabs";
  if ("agent" in panel.dataset) title.textContent = panel.dataset.label;
  else title.setAttribute("aria-label", "Open terminals");
  const note = document.createElement("span");
  note.className = "muted";
  const nvim = new URL(btn.dataset.term, location.href).pathname.endsWith("/nvim");
  if (nvim) note.textContent = "Closing leaves nvim running";
  const full = document.createElement("button");
  full.type = "button";
  full.className = "ln";
  full.textContent = "Maximize";
  full.title = "Fill the window; Esc stays in the terminal (F11 then fills the screen)";
  const x = document.createElement("button");
  x.type = "button";
  x.className = "ln";
  x.textContent = "Close";
  x.title = nvim ? "Close this view; nvim keeps running" : "Close it: a shell or a task ends, a service agent keeps running";
  const host = document.createElement("div");
  head.append(title, note, full, x);
  panel.append(head, host);
  panel.setMax = (on) => {
    panel.classList.toggle("max", on);
    full.textContent = on ? "Restore" : "Maximize";
  };
  dock.append(panel);
  termsShown(); // now, not once its script has loaded: it measures the place it gets
  if (!again) panel.scrollIntoView({ block: "nearest" });
  let t = null;
  try {
    const { openTerminal } = await import("/static/term/term.js");
    // Its program ended: the panel goes (#224), unless termCloses keeps it.
    const onExit = (code, typed) => termCloses(btn.dataset.term, code, typed) && (panel.closeTerm(), true);
    t = openTerminal(host, btn.dataset.term, { quiet: !!again, onExit });
    panel.focusTerm = () => t.focus();
    if (panel.focusWanted) t.focus();
  } catch (err) {
    host.textContent = String(err.message || err);
  }
  // Fills the window, not the screen: the browser's fullscreen ends on Esc,
  // which vim needs. F11 (the browser's own) fills the screen and keeps Esc.
  full.addEventListener("click", () => {
    panel.setMax(!panel.classList.contains("max"));
    t?.focus();
  });
  panel.closeTerm = () => {
    t?.close();
    panel.remove();
    termsShown();
  };
  x.addEventListener("click", panel.closeTerm);
  termsShown();
}

// switchAgent stops the running agent (D176) and, once that job ends
// well, opens the other agent's terminal, which starts it: one agent runs
// per worktree.
function switchAgent(btn) {
  const { switchUrl, switchFrom, switchTerm, switchTo } = btn.dataset;
  if (!confirm("Stop " + switchFrom + " and start " + switchTo + "? " + switchFrom + "'s session ends; what it changed in the worktree stays.")) return;
  const slug = $("#detail")?.dataset.slug;
  startJob(switchUrl, new URLSearchParams({ agent: switchFrom }), (state) => {
    if (state !== "ok") return toast(switchFrom + " did not stop; " + switchTo + " was not started. Its output is under Jobs.", true);
    // Left for another worktree meanwhile: never start an agent unasked.
    if ($("#detail")?.dataset.slug !== slug) return toast(switchFrom + " stopped; start " + switchTo + " from its Agent card.", false);
    openTermPanel({ dataset: { term: switchTerm, termLabel: switchTo, termAgent: "", termTab: "agent" } });
  });
}

// parked are the terminals the server kept running from before this page
// loaded (D205) that aren't shown yet: each opens when its worktree and
// tab show, at that panel's size and not a hidden panel's.
let parked = []; // {slug, agent, seq, dataset}: openTermPanel's button, and termShown's panel
let termSeq = 0; // the order terminals were opened in, the switcher's
const termFronts = new Map(); // a worktree's terminal in front on its Terminals tab: slug → termID

// restoreTerms asks the server for the project's terminals and parks them.
async function restoreTerms() {
  if (!$("#terms") || !prefix) return;
  let rows;
  try {
    const r = await fetch("/p/" + encodeURIComponent(prefix) + "/ttys", { credentials: "same-origin" });
    if (!r.ok) return;
    rows = await r.json();
  } catch {
    return; // the dashboard went away: its button still opens them
  }
  for (const t of rows) {
    const agent = t.kind === "agent";
    parked.push({ slug: t.slug, agent, seq: ++termSeq, dataset: { term: t.url, termLabel: t.label, ...(agent ? { termAgent: "" } : {}) } });
  }
  termsShown();
}

// termsShown (D191, D205) shows the shown worktree's panels and hides the
// rest, which keep running: an agent's only on the Agent tab, where it
// takes the Agent card's place (CSS, from body[data-agent-term]), the
// others only on Terminals, one at a time with a switcher (D311). While one
// shows, the list folds into tabs (CSS, from body[data-fold]), except beside
// the worktree, where only its own button folds it (D313). A worktree gone from the list has its panels
// closed; each row counts its terminals, and the Terminals tab its own.
let foldedTo = ""; // the worktree whose tab was brought into sight
function termsShown() {
  const slug = $("#detail")?.dataset.slug || "";
  const tab = body.dataset.tab;
  const rows = $$("#list tr[data-slug]");
  const panels = $$("#terms .term-panel");
  if ($("#list")) {
    const live = new Set(rows.map((r) => r.dataset.slug));
    for (const p of panels) if (!live.has(p.dataset.slug)) p.closeTerm?.();
    parked = parked.filter((t) => live.has(t.slug));
  }
  const shells = [
    ...panels.filter((p) => p.isConnected).map((p) => ({ slug: p.dataset.slug, agent: "agent" in p.dataset, id: termID(p.dataset.termUrl), label: p.dataset.label, seq: +p.dataset.seq })),
    ...parked.map((t) => ({ slug: t.slug, agent: t.agent, id: termID(t.dataset.term), label: t.dataset.termLabel, seq: t.seq })),
  ].filter((t) => slug !== "" && t.slug === slug && !t.agent).sort((a, b) => a.seq - b.seq);
  const front = termFront(shells.map((t) => t.id), termFronts.get(slug));
  const due = parked.filter((t) => termShown(t, slug, tab) && (t.agent || termID(t.dataset.term) === front));
  parked = parked.filter((t) => !due.includes(t));
  for (const t of due) openTermPanel(t, t); // its panel is in the dock before this returns
  const left = $$("#terms .term-panel");
  for (const p of left) {
    const agent = "agent" in p.dataset;
    p.hidden = !termShown({ slug: p.dataset.slug, agent }, slug, tab) || (!agent && termID(p.dataset.termUrl) !== front);
    if (p.hidden) p.setMax(false);
    else if (!agent) termTabs($(".term-tabs", p), shells, front);
  }
  const shown = left.some((p) => !p.hidden);
  body.toggleAttribute("data-termed", shown);
  body.toggleAttribute("data-fold", sideList.matches ? recall(listStore) === "hidden" : shown);
  // Many tabs scroll sideways: the one shown comes into sight.
  const tabOf = body.hasAttribute("data-fold") ? slug : "";
  if (tabOf && tabOf !== foldedTo) rows.find((r) => r.dataset.slug === tabOf)?.scrollIntoView({ block: "nearest", inline: "nearest" });
  foldedTo = tabOf;
  const all = [...left.map((p) => ({ slug: p.dataset.slug, agent: "agent" in p.dataset })), ...parked];
  for (const r of rows) {
    const n = all.filter((t) => t.slug === r.dataset.slug).length;
    const a = $("a[data-row]", r); // CSS attr() reads the link's own attribute
    if (!a) continue;
    if (n) a.dataset.terms = n;
    else delete a.dataset.terms;
  }
  const mine = all.filter((t) => slug !== "" && t.slug === slug);
  const others = mine.filter((t) => !t.agent).length;
  const tb = $("#detail [data-tab=terminals]");
  if (tb && others) tb.dataset.n = others;
  else if (tb) delete tb.dataset.n;
  if (others) delete body.dataset.noTerms;
  else body.dataset.noTerms = "";
  if (mine.some((t) => t.agent)) body.dataset.agentTerm = "";
  else delete body.dataset.agentTerm;
}

// termTabs fills nav with a button per terminal of the worktree, front
// pressed; only when they changed, so a live update keeps the focus.
function termTabs(nav, terms, front) {
  const key = JSON.stringify([front, terms.map((t) => [t.id, t.label])]);
  if (nav.dataset.key === key) return;
  nav.dataset.key = key;
  nav.replaceChildren(...terms.map((t) => {
    const b = document.createElement("button");
    b.type = "button";
    b.textContent = t.label;
    b.setAttribute("aria-pressed", String(t.id === front));
    b.addEventListener("click", () => {
      const was = nav.closest(".term-panel");
      const max = was.classList.contains("max");
      termFronts.set(was.dataset.slug, t.id);
      termsShown();
      const now = $$("#terms .term-panel").find((p) => !p.hidden);
      now?.setMax(max);
      focusShownTerm();
    });
    return b;
  }));
}

// The keys that act on the worktree picked in the list (D317): each presses
// its row's own button, which is there at every width, hidden or not.
const rowKeys = { a: "app link", s: "shell", g: "agent", t: "test task" };
function rowKey(key) {
  const row = $("#list tr.sel");
  const btn = $(`[data-key="${key}"]`, row);
  if (btn) return btn.click();
  const off = row.classList.contains("off") && (key === "a" || key === "t");
  toast(off ? row.dataset.slug + " is stopped: start it first." : row.dataset.slug + " has no " + rowKeys[key] + ".", true);
}

document.addEventListener("keydown", (e) => {
  const d = $("dialog[open]");
  if (d && d.id === "palette") return paletteKey(e);
  // 1–9 jump while the filter is empty; after that they filter too.
  if (d && d.id === "switcher" && /^[1-9]$/.test(e.key) && !$("#switcher-filter").value) {
    e.preventDefault();
    const a = $(`#projects a[data-n="${e.key}"]`);
    if (a) location.href = a.href;
    return;
  }
  if (e.key === "Escape") {
    hideToast();
    const menu = !d && $("details.menu[open]");
    if (menu) {
      menu.open = false;
      $("summary", menu).focus();
    }
  }
  if (e.key === "Enter" && e.target.closest(".pcard input")) e.preventDefault(); // approving takes the button
  if (d || e.ctrlKey || e.metaKey || e.altKey || e.target.closest("input, textarea, select")) return;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    // Without a list, and on a control outside it, they scroll as usual.
    if (!$("#list") || (e.target.closest("a, button, summary, .menu") && !e.target.closest("#list [data-row]"))) return;
    e.preventDefault();
    move(e.key === "ArrowDown" ? 1 : -1);
  } else if (rowKeys[e.key] && !e.repeat && $("#list tr.sel")) {
    e.preventDefault();
    rowKey(e.key);
  } else if (e.key === "P" || e.key === "p") {
    e.preventDefault();
    openDialog("switcher");
  } else if (e.key === ":") {
    e.preventDefault();
    openPalette();
  }
});

// Switcher: typing filters projects and the worktrees of every project.

document.addEventListener("input", (e) => {
  if (e.target.id === "switcher-filter") filterSwitcher();
  else if (e.target.classList.contains("pal-filter")) filterPalette();
  else if (e.target.matches(".colors-form input[type=color]")) previewColors(e.target.form);
});

function filterSwitcher() {
  const input = $("#switcher-filter");
  const q = input ? input.value.trim().toLowerCase() : "";
  $$("#projects .proj-item").forEach((li) => {
    const own = li.dataset.filter.toLowerCase().includes(q);
    let any = false;
    $$(".wt-item", li).forEach((w) => {
      const hit = q !== "" && w.dataset.filter.toLowerCase().includes(q);
      w.hidden = !hit;
      any = any || hit;
    });
    li.hidden = !(own || any);
  });
}

// Command palette: the selected worktree's tasks and actions, the
// project's worktrees and pages. Enter runs the highlighted task in a
// terminal panel or as a job, as "in a terminal panel" says (ticked unless
// this browser last unticked it; a terminal_tasks task always in a
// terminal, D175), Shift+Enter in a desktop window; it posts an action
// and follows a link.

const termKey = "railswitch.palette.panel";

async function openPalette() {
  if (!prefix) return toast("No project.", true);
  const url = ($("#detail") && body.dataset.sel && $("#detail").dataset.tasks) || "/p/" + encodeURIComponent(prefix) + "/palette";
  const d = await loadDialog("palette", url);
  if (!d) return;
  $(".pal-filter", d).focus();
  filterPalette();
}

document.addEventListener("change", (e) => {
  if (!e.target.matches("#palette .pal-term") || e.target.disabled) return;
  remember(termKey, e.target.checked ? "1" : "0");
});

// palTermSync shows the box for the highlighted line: ticked and fixed for
// a terminal_tasks task, else this browser's choice.
function palTermSync() {
  const box = $("#palette .pal-term");
  if (!box) return;
  const it = $("#palette li.on button[name=task]");
  const fixed = !!it && it.hasAttribute("data-terminal");
  box.disabled = fixed;
  box.checked = fixed || recall(termKey) !== "0";
  $("#palette .pal-term-why").textContent = fixed
    ? "(always for this task: Settings → Tasks · Shift+Enter: a desktop window)"
    : "(off: a job, its output under Jobs · Shift+Enter: a desktop window)";
}

// runPaletteTask runs task button it: shift, a desktop window (task
// --new-term); a terminal_tasks task or a ticked box, a terminal panel in
// the page; else a job.
function runPaletteTask(it, shift) {
  const f = it.form;
  const name = it.value;
  const args = f.elements.args ? f.elements.args.value.trim() : "";
  const way = taskWay({ shift, terminal: it.hasAttribute("data-terminal"), panel: $(".pal-term", f).checked });
  if (way === "panel") {
    it.closest("dialog").close();
    const url = f.dataset.tty + "task?task=" + encodeURIComponent(name) + (args ? "&args=" + encodeURIComponent(args) : "");
    return openTermPanel({ dataset: { term: url, termLabel: args ? name + " " + args : name, termTab: "terminals" } });
  }
  const data = new URLSearchParams(new FormData(f));
  data.set("task", name);
  if (way === "window") data.set("term", "1");
  post(f, data);
}

function paletteItems() {
  return $$("#palette .pal-list li[data-filter], #palette .pal-list li.pal-new").filter((li) => !li.hidden);
}

function filterPalette() {
  const q = $("#palette .pal-filter").value.trim().toLowerCase();
  const list = $("#palette .pal-list");
  const lis = $$("li[data-filter]", list);
  lis.forEach((li, i) => {
    li.dataset.at ??= i; // the template's order, for ties and an empty filter
    li.score = fuzzy(q, li.dataset.filter.toLowerCase());
    li.hidden = li.score < 0;
  });
  lis.sort((a, b) => b.score - a.score || a.dataset.at - b.dataset.at);
  list.prepend(...lis); // best first; the lines without data-filter stay last
  // A name no task has: offer a new task by it on the Settings page, last
  // in the list (other lines may match it too); only with a worktree.
  const nw = $("#palette .pal-new");
  const name = $("#palette .pal-filter").value.trim();
  if (nw) nw.hidden = !name || $$("#palette button[name=task]").some((b) => b.value === name);
  const items = paletteItems();
  $$("#palette .pal-list li").forEach((li) => li.classList.remove("on"));
  if (items.length) items[0].classList.add("on");
  palTermSync();
  if (!nw) return;
  $("b", nw).textContent = name;
  $("a", nw).href = $("a", nw).dataset.base + "?task=" + encodeURIComponent(name) + "#tasks";
  const none = $("#palette .pal-none");
  if (none) none.hidden = !nw.hidden;
}

function paletteKey(e) {
  const items = paletteItems();
  let i = items.findIndex((li) => li.classList.contains("on"));
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    if (!items.length) return;
    items.forEach((li) => li.classList.remove("on"));
    i = Math.min(items.length - 1, Math.max(0, i + (e.key === "ArrowDown" ? 1 : -1)));
    items[i].classList.add("on");
    items[i].scrollIntoView({ block: "nearest" });
    palTermSync();
  } else if (e.key === "Enter" && e.target.closest("input")) {
    e.preventDefault();
    if (i < 0) return;
    const f = $("#palette form");
    const it = $(".pal-task", items[i]);
    if (it.tagName === "A" || it.hasAttribute("data-opens")) return it.click();
    if (it.hasAttribute("data-action")) return post(f, new URLSearchParams(), it.formAction);
    runPaletteTask(it, e.shiftKey);
  }
}

// Appearance (D334): the dialog shows the current mode. What it picks shows
// on the page at once, as /theme.css draws it, and is kept on Save.

const dark = matchMedia("(prefers-color-scheme: dark)");

async function openColors() {
  const d = await loadDialog("colors", "/colors");
  if (!d) return;
  openFonts(d);
  startColors(d);
}

function openFonts(d) {
  $$("[data-font]", d).forEach((i) => {
    try {
      i.value = localStorage.getItem(fontKey(i)) || "";
    } catch {
      // storage off: the box stays empty
    }
  });
}

// fontKey is where this browser keeps a font (#167): the terminals' by
// termFontKey, the page's and the code's by fonts.js.
function fontKey(i) {
  return i.dataset.font === "term" ? termFontKey : "railswitch." + i.dataset.font + ".font";
}

document.addEventListener("change", (e) => {
  const i = e.target;
  if (!i.matches("[data-font]")) return;
  const name = termFont(i.value);
  if (i.value.trim() && !name) return toast("A font name has letters, digits, spaces, - and _ only.", true);
  try {
    if (name) localStorage.setItem(fontKey(i), name);
    else localStorage.removeItem(fontKey(i));
  } catch {
    return toast("This browser keeps no settings: the font was not saved.", true);
  }
  useFonts();
  if (i.dataset.font === "term") toast("Terminals opened from now on use " + (name || "the usual fonts") + ".", false);
});

function startColors(d) {
  const mode = dark.matches ? "dark" : "light";
  $$(".colors-form", d).forEach((f) => {
    f.hidden = f.dataset.mode !== mode;
    f.dataset.base = new FormData(f).get("base") || "";
    colorChanges(f);
    if (!f.hidden) $("[name=base]:checked", f)?.focus();
  });
}

dark.addEventListener("change", () => {
  const d = $("#colors");
  if (!d || !d.open) return;
  clearPreview();
  startColors(d);
});

// A select that picks what its page shows (Images' worktree) loads it.
document.addEventListener("change", (e) => {
  if (e.target.matches("select[data-submit]")) e.target.form.submit();
});

// A select-all checkbox (the Requests tab's): ticks or clears its form's
// boxes named data-select-all, and shows mixed when only some are.
document.addEventListener("change", (e) => {
  const t = e.target;
  const f = t.form;
  if (!f || t.type !== "checkbox") return;
  const all = f.querySelector("[data-select-all]");
  if (!all) return;
  const boxes = [...f.elements].filter((b) => b.type === "checkbox" && b.name === all.dataset.selectAll);
  if (t === all) boxes.forEach((b) => (b.checked = all.checked));
  else if (t.name === all.dataset.selectAll) {
    const n = boxes.filter((b) => b.checked).length;
    all.checked = n === boxes.length;
    all.indeterminate = n > 0 && n < boxes.length;
  }
});

// A worktree pointed at in the usage chart or its legend stands out in both.
for (const ev of ["pointerover", "focusin", "pointerout", "focusout"]) {
  document.addEventListener(ev, (e) => {
    const a = e.target.closest?.("#usage [data-usage-wt]");
    if (!a) return;
    const on = ev === "pointerover" || ev === "focusin";
    $("#usage").classList.toggle("hl", on);
    $$("#usage [data-usage-wt]").forEach((x) => x.classList.toggle("on", on && x.dataset.usageWt === a.dataset.usageWt));
  });
}

// Another theme: its colors fill the fields; changed ones go, so it asks.
document.addEventListener("change", (e) => {
  if (!e.target.matches(".colors-form [name=base]")) return;
  const f = e.target.form;
  const was = $(`[name=base][value="${f.dataset.base}"]`, f);
  const changed = was ? colorChanges(f, was) : [];
  const name = e.target.parentElement.textContent.trim();
  if (changed.length && !confirm(`${name} replaces the colors you changed: ${changed.join(", ")}. Go on?`)) {
    was.checked = true;
    return;
  }
  f.dataset.base = e.target.value;
  presetColors(f);
});

// presetColors sets form f's fields to its theme's own colors.
function presetColors(f) {
  const own = JSON.parse($("[name=base]:checked", f).dataset.colors);
  $$("input[type=color]", f).forEach((i) => (i.value = own[i.name]));
  previewColors(f);
}

// colorChanges marks and names form f's colors that differ from theme's (its
// own when not given), and warns of text that is hard to read.
function colorChanges(f, theme = $("[name=base]:checked", f)) {
  const own = theme ? JSON.parse(theme.dataset.colors) : {};
  const at = {};
  const changed = [];
  $$("input[type=color]", f).forEach((i) => {
    at[i.name] = i;
    const differs = !!own[i.name] && own[i.name].toLowerCase() !== i.value.toLowerCase();
    i.parentElement.querySelector("span").hidden = !differs;
    if (differs) changed.push(i.dataset.name);
  });
  const warn = [];
  for (const [tok, i] of Object.entries(at)) {
    if (tok === "bg" || tok === "bg2") continue;
    const c = contrast(i.value, at.bg.value);
    if (c < 4.5) warn.push(`${i.dataset.name} is hard to read on the page: ${c.toFixed(1)}:1, and 4.5:1 is readable. You can still save it.`);
  }
  $(".cwarn", f).textContent = warn.join("\n");
  $("[data-colors-reset]", f).disabled = !changed.length;
  return changed;
}

async function postColors(f, data) {
  let r, text;
  try {
    r = await fetch(f.action, { method: "POST", body: data, credentials: "same-origin" });
    text = await r.text();
  } catch {
    return toast("The dashboard doesn't answer: the theme was not saved.", true);
  }
  if (!r.ok) return toast("The theme was not saved: " + text.trim(), true);
  const d = $("#colors");
  d.innerHTML = text;
  openFonts(d);
  startColors(d);
  clearPreview();
  toast("Theme saved", false);
}

// previewColors draws the page in form f's colors, not saved yet.
let previewTimer = 0;
function previewColors(f) {
  colorChanges(f);
  clearTimeout(previewTimer);
  previewTimer = setTimeout(() => {
    $("#theme").href = "/theme.css?" + new URLSearchParams(new FormData(f));
  }, 80);
}

function clearPreview() {
  clearTimeout(previewTimer);
  $("#theme").href = "/theme.css?t=" + Date.now();
}

document.addEventListener("close", (e) => {
  if (e.target.id === "colors") clearPreview();
}, true);

function luminance(hex) {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const v = parseInt(hex.substr(i, 2), 16) / 255;
    return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a, b) {
  const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}

// Settings: the staged edit list lives in sessionStorage (a reload keeps
// it). Every change posts the whole list to preview and swaps #staged for
// the server's answer; the sections show each control as staged.

const stagedStore = "rs-staged-" + prefix;
let staged = [];
let previewSeq = 0;
let restartWanted = false;
let stageShut = matchMedia("(max-width:800px)").matches; // the staged bar shows its title line only: a phone has no room for more
const watched = new Map(); // job id → called with (state, conflict) when it ends

function startSettings() {
  startStabs();
  startStaged();
  loadBlocked();
}

// startStaged shows what this tab has staged for the project: one list for
// the Settings page and every worktree's Settings tab (D328).
function startStaged() {
  try {
    const s = JSON.parse(sessionStorage.getItem(stagedStore) || "[]");
    staged = Array.isArray(s) ? s : [];
  } catch {
    staged = [];
  }
  syncLeft();
  if (staged.length || !$("#staged").hidden) preview();
}

// startChecks fills the machine checks box (D223) from doctor, after the
// page is drawn: doctor takes a few seconds. Check again reads it anew;
// Copy puts a fix on the clipboard. Nothing here runs a fix.
function startChecks() {
  const box = $("[data-checks]");
  if (!box) return;
  async function load() {
    let html;
    try {
      const r = await fetch("/machine/checks", { credentials: "same-origin" });
      html = await r.text();
      if (!r.ok) throw new Error(html.trim() || r.statusText);
    } catch (e) {
      // A restarting dashboard, say: the message, and a way to try again.
      const p = document.createElement("p");
      p.className = "red";
      p.textContent = "The checks did not load: " + e.message;
      const again = document.createElement("button");
      again.type = "button";
      again.className = "ln";
      again.dataset.checksAgain = "";
      again.textContent = "Check again";
      box.replaceChildren(p, again);
      return;
    }
    box.innerHTML = html; // the dashboard's own template, escaped
    // The section's heading on the Machine page says what came out.
    const sum = $("[data-stab=checks] .fold-sum");
    if (!sum) return;
    const said = $("p", box);
    sum.textContent = said.textContent.split(/[.:]/)[0];
    sum.classList.toggle("yellow", said.matches(".red"));
  }
  box.addEventListener("click", async (e) => {
    const again = e.target.closest("[data-checks-again]");
    if (again) {
      again.disabled = true;
      again.textContent = "Checking…";
      return load();
    }
    const copy = e.target.closest("[data-copy]");
    if (!copy) return;
    try {
      await navigator.clipboard.writeText(copy.dataset.copy);
      toast("Copied: " + copy.dataset.copy);
    } catch {
      toast("The browser refused the clipboard: select the text instead.", true);
    }
  });
  load();
}

// startStabs opens Settings or the Library on one of its sections: the
// open package's or template's, unless the address names another.
function startStabs() {
  let kept = "";
  try {
    kept = sessionStorage.getItem(stabStore) || "";
  } catch {}
  const row = $(".fold.cur > .fold-hd");
  if (row) kept = row.closest("[data-spanel]").dataset.spanel;
  const hash = location.hash.slice(1);
  showStab(settingsTab(hash, kept, $$("[data-spanel]").map((p) => p.dataset.spanel)));
  const named = hash && document.getElementById(hash);
  const at = row || (named && named.matches("[data-spanel]") ? $(".fold-hd[aria-expanded=true]") : named);
  if (at && at.getBoundingClientRect().top > innerHeight / 2) at.scrollIntoView();
  $("#lib-filter")?.addEventListener("input", (e) => {
    const q = e.target.value.trim().toLowerCase();
    $$("[data-spanel] :is(.fold, .lib-repo)").forEach((el) => (el.hidden = !(el.matches(".cur") || (el.querySelector(".fold-hd, h2").textContent).toLowerCase().includes(q))));
  });
}

// A link to another section of the page that is open (the header's Checks).
addEventListener("hashchange", () => {
  const to = $(`[data-spanel="${CSS.escape(location.hash.slice(1))}"]`);
  if (!to) return;
  showStab(to.dataset.spanel);
  $(".fold-hd[aria-expanded=true]")?.scrollIntoView({ block: "nearest" });
});

// showStab shows one section of the page ("": none), as the worktree's
// tabs do, and keeps it for the browser tab's session.
const stabStore = "rs-stab-" + view + "-" + prefix;
function showStab(tab) {
  try {
    sessionStorage.setItem(stabStore, tab);
  } catch {}
  $$("[data-stab]").forEach((b) => b.setAttribute(b.matches(".fold-hd") ? "aria-expanded" : "aria-pressed", String(b.dataset.stab === tab)));
  $$("[data-spanel]").forEach((p) => (p.hidden = p.dataset.spanel !== tab));
}

document.addEventListener("click", (e) => {
  const stab = e.target.closest("[data-stab]");
  if (stab) {
    // The heading stays under the pointer when a section above it closes.
    // Beside the open section (D315) a second click has nothing to fold.
    const top = stab.getBoundingClientRect().top;
    const close = stab.getAttribute("aria-expanded") === "true" && !sideList.matches;
    showStab(close ? "" : stab.dataset.stab);
    // The address no longer names the open one, so a reload keeps this one.
    if (location.hash) history.replaceState(history.state, "", location.pathname + location.search);
    if (stab.matches(".fold-hd")) scrollBy(0, stab.getBoundingClientRect().top - top);
  }
  const add = e.target.closest("[data-add]");
  if (add) {
    const card = document.getElementById(add.dataset.add);
    showStab(card.closest("[data-spanel]").dataset.spanel);
    card.scrollIntoView({ block: "nearest" });
    $("input:not([type=hidden])", card).focus();
  }
});

// allowPermanently stages each row's host into its list and opens it now
// where it can be (D243), so it works before any restart: the list reaches
// containers at their next start.
function allowPermanently(rows) {
  for (const row of rows) stage({ op: "firewall.allow.add", key: row.dataset.prof, value: row.dataset.host }, false);
  openLive(rows);
}

// openLive opens each row's host, until a restart, in the containers it is
// still blocked in: one job after another, since a worktree runs one at a
// time. The list is read again when the last ends, so it says what is open.
const opening = [];
let openingNow = false;
function openLive(rows) {
  for (const row of rows) {
    const b = $("[data-fw-live]", row);
    if (!b || b.disabled) continue;
    b.disabled = true;
    b.textContent = "Opening…";
    for (const url of row.dataset.live.split(" ")) opening.push({ url, host: row.dataset.host });
  }
  if (opening.length && !openingNow) openNext();
}

async function openNext() {
  const next = opening.shift();
  openingNow = !!next;
  if (!next) return loadBlocked();
  let started = false;
  try {
    started = await startJob(next.url, new URLSearchParams({ host: next.host, for: "restart" }), (state) => {
      toast(state === "ok" ? next.host + " is open until the container restarts." : next.host + " was not opened. Its output is under Jobs.", state !== "ok");
      openNext();
    });
  } catch {
    toast(next.host + " was not opened: the dashboard is not reachable.", true);
  }
  if (!started) openNext();
}

// loadBlocked swaps in the Firewall card's blocked list, which the server
// reads after the page: it inspects every container. Read again, it keeps
// the ticks and the keyboard's place.
async function loadBlocked() {
  const el = $("#fw-blocked[data-src]");
  if (!el) return;
  const key = (row) => row.dataset.prof + " " + row.dataset.host;
  try {
    const r = await fetch(el.dataset.src, { credentials: "same-origin" });
    if (!r.ok) throw new Error(r.status);
    const html = await r.text();
    const ticked = new Set($$(".fw-pick:checked", el).map((box) => key(box.closest(".fw-row"))));
    const at = el.contains(document.activeElement) && document.activeElement.getAttribute("aria-label");
    swap("fw-blocked", html);
    for (const row of $$(".fw-row[data-host]")) {
      const box = $(".fw-pick", row);
      if (box) box.checked = ticked.has(key(row));
    }
    syncPicks();
    const n = Number($("#fw-blocked").dataset.count || 0);
    const badge = $("#fw-count");
    badge.textContent = n + " to look at";
    badge.hidden = !n;
    syncLeft();
    if (at) $$("#fw-blocked [aria-label]").find((x) => x.getAttribute("aria-label") === at)?.focus({ preventScroll: true });
  } catch {
    el.textContent = "Couldn't read what the firewall blocked. Reload the page to try again.";
  }
}

function syncPicks() {
  const all = $("[data-fw-allow-selected]");
  if (all) all.disabled = !$(".fw-pick:checked");
}

// stage puts e in the list; back (the control is at its current value
// again) only takes the earlier edit of its target out.
function stage(e, back) {
  const t = target(e);
  staged = staged.filter((x) => target(x) !== t);
  if (!back) staged.push(e);
  stagedChanged();
}

// toggle stages e, or takes it out when that very edit is staged: a
// Remove button that reads Undo.
function toggle(e) {
  stage(e, stagedFor(target(e))?.op === e.op);
}

function stagedChanged() {
  try {
    sessionStorage.setItem(stagedStore, JSON.stringify(staged));
  } catch {
    // a private window: the list lives until the page goes
  }
  syncLeft();
  preview();
}

// envEdit is an env edit of a row's variable; no key: every service's, no
// worktree: the project's.
function envEdit(op, row, value) {
  return { op, worktree: row.dataset.worktree || undefined, key: row.dataset.service || undefined, name: row.dataset.name, value };
}

function stagedFor(t) {
  return staged.find((x) => target(x) === t);
}

// fwStaged is the edit staged for a row's host in its list, if any: an
// allow and a removal have the same target.
function fwStaged(row) {
  return stagedFor("fw " + row.dataset.prof + " " + row.dataset.host)?.op;
}

function syncLeft() {
  const fw = $("#firewall");
  if (fw) {
    const e = stagedFor("fwmode");
    const mode = e ? e.value : fw.dataset.mode;
    $$("input[name=fw-mode]", fw).forEach((r) => (r.checked = r.value === mode));
    $$("tr.fwhost", fw).forEach((row) => {
      const gone = fwStaged(row) === "firewall.allow.remove";
      row.classList.toggle("removed", gone);
      $("[data-fw-remove]", row).textContent = gone ? "Undo" : "Remove";
    });
    $$(".fw-row[data-host]", fw).forEach((row) => {
      const op = fwStaged(row);
      const allow = $("[data-fw-allow]", row);
      if (allow) {
        allow.hidden = op === "firewall.allow.add";
        allow.nextElementSibling.hidden = !allow.hidden;
      }
      const listed = $("[data-fw-listed]", row);
      if (listed) {
        listed.hidden = op === "firewall.allow.remove";
        listed.nextElementSibling.hidden = !listed.hidden;
      }
    });
  }
  $$(".sopt").forEach((row) => {
    const e = stagedFor(row.hasAttribute("data-pack") ? "pack" : "option " + row.dataset.key);
    $("select", row).value = e ? e.ref : row.dataset.ref;
    row.classList.toggle("staged", !!e);
  });
  $$("input.nvim-key").forEach((input) => {
    const e = stagedFor("nvim " + input.dataset.key);
    if (document.activeElement !== input) input.value = e ? e.value || "" : input.dataset.orig;
    input.classList.toggle("staged", !!e);
  });
  $$("tr.env").forEach((row) => {
    const e = stagedFor(target(envEdit("env.set", row)));
    const input = $(".env-value", row);
    if (document.activeElement !== input) input.value = e && e.op === "env.set" ? e.value : row.dataset.value;
    input.disabled = !!e && e.op === "env.unset";
    row.classList.toggle("staged", !!e && e.op === "env.set");
    row.classList.toggle("removed", !!e && e.op === "env.unset");
    $("[data-env-remove]", row).textContent = e && e.op === "env.unset" ? "Undo" : "Remove";
  });
  // A staged new variable shows in the table until Apply writes it.
  const envBody = $("#env-table tbody");
  if (envBody) {
    $$("tr.env-new", envBody).forEach((row) => row.remove());
    const known = new Set($$("tr.env", envBody).map((row) => target(envEdit("env.set", row))));
    const wt = envBody.closest("table").dataset.worktree || "";
    for (const e of staged) {
      if (e.op !== "env.set" || (e.worktree || "") !== wt || known.has(target(e))) continue;
      const row = document.createElement("tr");
      row.className = "env-new staged";
      row.dataset.name = e.name;
      row.dataset.service = e.key || "";
      row.dataset.worktree = wt;
      for (const text of [e.name, e.value, e.key || "every service"]) {
        const td = document.createElement("td");
        td.className = "mono";
        td.textContent = text;
        row.append(td);
      }
      const td = document.createElement("td");
      const undo = document.createElement("button");
      undo.type = "button";
      undo.className = "ln rm";
      undo.dataset.envUndo = "";
      td.className = "act";
      undo.textContent = "Undo";
      td.append(undo);
      row.append(td);
      envBody.append(row);
    }
    const none = $("tr.env-none", envBody);
    if (none) none.hidden = !!$("tr.env-new", envBody);
  }
  // A task row shows its staged command; struck through when it goes
  // (removed, or hidden: set to ""), highlighted when it changes or comes back.
  $$(".srow.task").forEach((row) => {
    const e = stagedFor("task " + row.dataset.name);
    const input = $(".task-cmd", row);
    const gone = !!e && ((e.op === "task.set" && e.value === "") || (e.op === "task.unset" && row.dataset.source !== "hidden"));
    if (input && document.activeElement !== input) input.value = e && e.op === "task.set" && e.value !== "" ? e.value : row.dataset.command;
    if (input) input.disabled = gone;
    const fe = stagedFor("fresh " + row.dataset.name);
    const box = $(".task-fresh", row);
    if (box) box.checked = fe ? fe.op === "task.fresh.add" : row.dataset.fresh === "true";
    const te = stagedFor("terminal " + row.dataset.name);
    const tbox = $(".task-terminal", row);
    if (tbox) tbox.checked = te ? te.op === "task.terminal.add" : row.dataset.terminal === "true";
    row.classList.toggle("staged", (!!e || !!fe || !!te) && !gone);
    row.classList.toggle("removed", gone);
  });
  $$("label.hook").forEach((box) => {
    const e = stagedFor("hooks " + box.dataset.list);
    const area = $(".hook-cmds", box);
    if (document.activeElement !== area) area.value = e ? (e.values || []).join("\n") : box.dataset.orig;
    box.classList.toggle("staged", !!e);
  });
  $$("label.tool-start-pick").forEach((box) => {
    const e = stagedFor("start " + box.dataset.service);
    $("select", box).value = e ? e.value : box.dataset.orig;
    box.classList.toggle("staged", !!e);
  });
  $$("label.agent-default-pick").forEach((box) => {
    const e = stagedFor("agent-default");
    $("select", box).value = e ? e.key : box.dataset.orig;
    box.classList.toggle("staged", !!e);
  });
  $$("label.agent-setup").forEach((box) => {
    const e = stagedFor("agent-setup " + box.dataset.agent);
    const area = $(".agent-setup-cmds", box);
    if (document.activeElement !== area) area.value = e ? (e.values || []).join("\n") : box.dataset.orig;
    box.classList.toggle("staged", !!e);
  });
  $$("tr.link").forEach((row) => {
    const e = stagedFor("show " + row.dataset.label);
    const box = $(".link-show", row);
    if (box) box.checked = e ? e.op === "link.show" : row.dataset.hidden !== "true";
    row.classList.toggle("staged", !!e);
    const gone = !!stagedFor("link.remove " + row.dataset.label);
    row.classList.toggle("removed", gone);
    const rm = $("[data-link-remove]", row);
    if (rm) rm.textContent = gone ? "Undo" : "Remove";
  });
}

// syncStage folds the staged bar's list, or not: an Install review stays
// open, so nobody ticks "I've read" with it out of sight.
function syncStage() {
  const review = !!$("#install-review");
  const shut = stageShut && !review;
  $("#staged").toggleAttribute("data-shut", shut);
  // What the keyboard moves to scrolls clear of the bar.
  const h = $("#staged").offsetHeight;
  document.documentElement.style.scrollPaddingBottom = h ? h + 24 + "px" : "";
  const b = $("[data-stage-toggle]");
  if (!b) return;
  b.disabled = review;
  b.setAttribute("aria-expanded", String(!shut));
}

async function preview() {
  const seq = ++previewSeq;
  const apply = $("#staged form[data-apply] .main");
  if (apply) apply.disabled = true; // its labels are for the list before this change
  let r;
  try {
    r = await fetch(body.dataset.preview, {
      method: "POST", body: JSON.stringify(staged), credentials: "same-origin", headers: { "Content-Type": "application/json" },
    });
  } catch {
    return toast("Preview failed: the dashboard is not reachable.", true);
  }
  const text = await r.text();
  if (seq !== previewSeq) return; // a newer preview is on its way
  if (!r.ok) return toast(text.trim(), true);
  swap("staged", text);
  syncStage();
  const restart = $("#staged input[name=restart]");
  if (restart) restart.checked = restartWanted;
}

// startJob posts a form that starts a job and calls done when the job
// ends, as the jobs fragment shows it; false when it didn't start.
async function startJob(url, data, done) {
  const r = await fetch(url, { method: "POST", body: data, credentials: "same-origin", headers: { Accept: "application/json" } });
  if (!r.ok) {
    toast((await r.text()).trim(), true);
    return false;
  }
  const j = await r.json();
  toast("Started: " + j.label, false);
  watched.set(j.id, done);
  jobEnded(j.id); // it may have ended before this answer came
  return true;
}

function jobEnded(id) {
  const done = watched.get(id);
  const el = document.getElementById("job-" + id);
  if (!done || !el || el.dataset.state === "running") return;
  watched.delete(id);
  // On a page of rows the jobs are under them, out of sight.
  if (el.dataset.state !== "ok" && $("main.sheet")) el.scrollIntoView({ block: "center" });
  done(el.dataset.state, el.hasAttribute("data-conflict"), el.dataset.exit);
}

function applied(state, conflict) {
  if (state === "ok") {
    staged = [];
    try {
      sessionStorage.removeItem(stagedStore);
    } catch {
      // nothing kept
    }
    // The worktree page keeps its terminals: only the tab is read again.
    if (view === "") loadPanel();
    else location.reload();
  } else if (conflict) {
    toast("project.toml changed since the preview. Look at the changes again before applying.", true);
    preview();
  } else {
    toast("Apply " + state + ": nothing was changed. Its output is " + (view === "" ? "on the Jobs tab." : "below."), true);
  }
}

function secretDone(state) {
  if (state === "ok") location.reload();
  else toast("The secret was not stored. Its output is below.", true);
}

function fileSaved(state, conflict) {
  if (state === "ok") location.reload();
  else if (conflict) $("#file-conflict").hidden = false;
  else toast("project.toml was not written. The output is below.", true);
}

// The project page's unset secrets: each one set leaves the card; Start
// waits for the last, and the card goes once the base worktree is up.
// Secret jobs are the project's, one at a time: the Set buttons wait.
if (view === "") {
  const setButtons = (card, on) => $$("form[data-secret-needed] button", card).forEach((b) => (b.disabled = !on));
  document.addEventListener("submit", async (e) => {
    const f = e.target;
    const card = f.closest("#secrets-needed");
    if (!card) return;
    e.preventDefault();
    const data = new URLSearchParams(new FormData(f));
    if (f.matches("form[data-secret-needed]")) {
      setButtons(card, false);
      const started = await startJob(f.action, data, (state) => {
        setButtons(card, true);
        if (state !== "ok") return toast("The secret was not stored. Its output is below.", true);
        f.closest("tr").remove();
        if ($("form[data-blocks]", card)) return;
        $$("[data-todo]", card).forEach((x) => (x.hidden = true));
        $("[data-done]", card).hidden = false;
        const start = $("form[data-start-base] button", card);
        if (start) start.disabled = false;
      });
      if (started) f.reset(); // the value leaves the page once the job has it
      else setButtons(card, true);
    } else if (f.matches("form[data-start-base]")) {
      const btn = $("button", f);
      btn.disabled = true;
      // The job is the base worktree's: its jobs list shows when it ends.
      if (body.dataset.sel !== f.dataset.base) select(f.dataset.base, true);
      const started = await startJob(f.action, data, (state) => {
        if (state === "ok") card.remove();
        else {
          toast("up " + state + ". Its output is below.", true);
          btn.disabled = false;
          $("[data-starting]", card).hidden = true;
        }
      });
      if (started) $("[data-starting]", card).hidden = false;
      else btn.disabled = false;
    }
  });
}

// A secret form's env variable is used, and needed, only with the env
// delivery.
function secretDelivery(f) {
  const env = f.elements.env;
  if (!env || !f.elements.delivery) return;
  const on = f.elements.delivery.value === "env";
  env.disabled = !on;
  env.required = on;
}

// secretClose closes a secret row's open panels except keep, resetting their
// forms: a typed value leaves the page.
function secretClose(row, keep) {
  for (const body of $$(".srow-body", row)) {
    if (body === keep) continue;
    for (const f of $$("form", body)) {
      f.reset();
      secretDelivery(f);
    }
    body.hidden = true;
  }
}

// Add buttons wait for their required fields.
function addReady(f) {
  $("button", f).disabled = $$("input[required]", f).some((i) => !i.value.trim());
}

if (view.startsWith("settings") || view === "") {
  document.addEventListener("click", (e) => {
    const t = e.target;
    // A secret's Set value and Edit open inside its row, one at a time.
    const secretSet = t.closest("[data-secret-set]");
    if (secretSet) {
      const row = secretSet.closest(".srow");
      const body = $("[data-secret-set-row]", row);
      secretClose(row, body);
      body.hidden = !body.hidden;
      if (!body.hidden) $("input[name=value]", body).focus();
      return;
    }
    if (t.closest("[data-secret-cancel]")) return secretClose(t.closest(".srow"));
    const secretEdit = t.closest("[data-secret-edit]");
    if (secretEdit) {
      const row = secretEdit.closest(".srow");
      const body = $("[data-secret-edit-row]", row);
      secretClose(row, body);
      body.hidden = !body.hidden;
      return;
    }
    if (t.closest("[data-secret-edit-cancel]")) return secretClose(t.closest(".srow"));
    if (t.closest("[data-fw-allow-selected]")) {
      const boxes = $$(".fw-pick:checked");
      allowPermanently(boxes.map((box) => box.closest(".fw-row")));
      boxes.forEach((box) => (box.checked = false));
      return syncPicks();
    }
    const fwUndo = t.closest("[data-fw-unstage]");
    if (fwUndo) {
      const row = fwUndo.closest(".fw-row");
      stage({ op: "firewall.allow.add", key: row.dataset.prof, value: row.dataset.host }, true);
      return $("[data-fw-allow]", row).focus(); // the button pressed is gone
    }
    if (t.closest("[data-discard]")) {
      if (staged.length > 1 && !confirm(`Discard ${staged.length} staged changes?`)) return;
      staged = [];
      return stagedChanged();
    }
    if (t.closest("[data-stage-toggle]")) {
      stageShut = !stageShut;
      return syncStage();
    }
    const undo = t.closest("[data-undo]");
    if (undo) {
      staged.splice(Number(undo.dataset.undo), 1);
      stagedChanged();
      return;
    }
    const envUndo = t.closest("[data-env-undo]");
    if (envUndo) {
      staged = staged.filter((x) => target(x) !== target(envEdit("env.set", envUndo.closest("tr"))));
      stagedChanged();
      return $("form[data-stage=env] input[name=name]").focus(); // the row, and its button, are gone
    }
    // Override fills the add form with the project's variable to change.
    const over = t.closest("[data-env-override]");
    if (over) {
      const f = $("form[data-stage=env]");
      f.elements.name.value = over.dataset.name;
      f.elements.value.value = over.dataset.value;
      f.elements.key.value = over.dataset.service;
      addReady(f);
      return f.elements.value.select();
    }
    const envRm = t.closest("[data-env-remove]");
    if (envRm) return toggle(envEdit("env.unset", envRm.closest("tr")));
    const fwRm = t.closest("[data-fw-remove]");
    if (fwRm) {
      const row = fwRm.closest("tr");
      return toggle({ op: "firewall.allow.remove", key: row.dataset.prof, value: row.dataset.host });
    }
    const fwAllow = t.closest("[data-fw-allow]");
    if (fwAllow) {
      const row = fwAllow.closest(".fw-row");
      allowPermanently([row]);
      return $("[data-fw-unstage]", row).focus(); // the button pressed is gone
    }
    const fwLive = t.closest("[data-fw-live]");
    if (fwLive) return openLive([fwLive.closest(".fw-row")]);
    // Hiding or removing a task takes it out of fresh_tasks and
    // terminal_tasks too: a name there with no task is a render error.
    const unfresh = (row) => {
      if (row.dataset.fresh === "true") stage({ op: "task.fresh.remove", name: row.dataset.name }, false);
      if (row.dataset.terminal === "true") stage({ op: "task.terminal.remove", name: row.dataset.name }, false);
    };
    const taskHide = t.closest("[data-task-hide]");
    if (taskHide) {
      unfresh(taskHide.closest(".task"));
      return stage({ op: "task.set", name: taskHide.closest(".task").dataset.name, value: "" }, false);
    }
    const taskRm = t.closest("[data-task-remove], [data-task-restore]");
    if (taskRm) {
      const row = taskRm.closest(".task");
      if (t.closest("[data-task-remove]") && !row.dataset.stock) unfresh(row); // back to the pack's keeps the task
      return stage({ op: "task.unset", name: row.dataset.name }, false);
    }
    const linkRm = t.closest("[data-link-remove]");
    if (linkRm) toggle({ op: "link.remove", label: linkRm.closest("tr").dataset.label });
  });

  document.addEventListener("change", (e) => {
    const t = e.target;
    const opt = t.closest(".sopt");
    if (t.name === "fw-mode") return stage({ op: "firewall.mode", value: t.value }, t.value === $("#firewall").dataset.mode);
    if (opt && opt.hasAttribute("data-pack")) return stage({ op: "pack", ref: t.value }, t.value === opt.dataset.ref);
    if (opt) return stage({ op: "option", key: opt.dataset.key, ref: t.value }, t.value === opt.dataset.ref);
    if (t.classList.contains("fw-pick")) return syncPicks();
    if (t.classList.contains("nvim-key")) {
      const v = t.value.trim();
      return stage({ op: "nvim.set", key: t.dataset.key, value: v }, v === t.dataset.orig);
    }
    if (t.classList.contains("env-value")) {
      const row = t.closest("tr");
      return stage(envEdit("env.set", row, t.value), t.value === row.dataset.value);
    }
    if (t.classList.contains("task-cmd")) {
      const row = t.closest(".task");
      // An emptied box is no edit: Hide or Remove says that.
      return stage({ op: "task.set", name: row.dataset.name, value: t.value.trim() }, t.value.trim() === row.dataset.command || !t.value.trim());
    }
    if (t.classList.contains("task-fresh")) {
      const row = t.closest(".task");
      return stage({ op: t.checked ? "task.fresh.add" : "task.fresh.remove", name: row.dataset.name }, t.checked === (row.dataset.fresh === "true"));
    }
    if (t.classList.contains("task-terminal")) {
      const row = t.closest(".task");
      return stage({ op: t.checked ? "task.terminal.add" : "task.terminal.remove", name: row.dataset.name }, t.checked === (row.dataset.terminal === "true"));
    }
    if (t.classList.contains("tool-start-sel")) {
      const box = t.closest("label");
      return stage({ op: "service.start", key: box.dataset.service, value: t.value }, t.value === box.dataset.orig);
    }
    if (t.classList.contains("agent-default-sel")) {
      const orig = t.closest("label").dataset.orig;
      return stage({ op: "agent.default", key: t.value || orig }, !t.value || t.value === orig);
    }
    if (t.classList.contains("agent-setup-cmds")) {
      const box = t.closest("label.agent-setup");
      const values = hookLines(t.value);
      return stage({ op: "agent.setup", key: box.dataset.agent, values: values }, values.join("\n") === hookLines(box.dataset.orig).join("\n"));
    }
    if (t.classList.contains("hook-cmds")) {
      const box = t.closest("label.hook");
      const values = hookLines(t.value);
      return stage({ op: "hooks.set", key: box.dataset.list, values: values }, values.join("\n") === hookLines(box.dataset.orig).join("\n"));
    }
    if (t.classList.contains("link-show")) {
      const row = t.closest("tr");
      return stage({ op: t.checked ? "link.show" : "link.hide", label: row.dataset.label }, t.checked === (row.dataset.hidden !== "true"));
    }
    if (t.name === "restart" && t.closest("#staged")) restartWanted = t.checked;
    // An Install review with flags: Apply waits for the tick.
    if (t.name === "ack" && t.closest("#staged")) {
      $("#staged form[data-apply] .main").disabled = $("#staged").hasAttribute("data-blocked") || !t.checked;
    }
  });

  $$("form.secret-fields").forEach(secretDelivery);
  document.addEventListener("change", (e) => {
    if (e.target.name === "delivery") secretDelivery(e.target.form);
  });

  document.addEventListener("input", (e) => {
    const f = e.target.closest("form[data-stage]");
    if (f) addReady(f);
  });

  document.addEventListener("submit", (e) => {
    const f = e.target;
    if (f.matches("form[data-stage]")) {
      e.preventDefault();
      const v = (n) => f.elements[n].value.trim();
      if (f.dataset.stage === "env") stage({ op: "env.set", worktree: f.elements.worktree?.value, key: v("key") || undefined, name: v("name"), value: f.elements.value.value }, false);
      else if (f.dataset.stage === "service") stage({ op: "option", key: v("key"), ref: f.elements.ref.value }, false);
      else if (f.dataset.stage === "task") {
        for (const ed of addTaskEdits(v("name"), v("value"), f.elements.fresh.checked, f.elements.terminal.checked)) stage(ed, false);
      }
      else if (f.dataset.stage === "fw") stage({ op: "firewall.allow.add", key: f.elements.key.value, value: v("value") }, false);
      else stage({ op: "link.add", label: v("label"), url: v("url") }, false);
      f.reset();
      addReady(f);
    } else if (f.matches("form[data-apply]")) {
      e.preventDefault();
      const data = new URLSearchParams(new FormData(f));
      data.set("edits", JSON.stringify(staged));
      startJob(f.action, data, applied);
    } else if (f.matches("form[data-job]")) {
      e.preventDefault();
      if (f.dataset.confirm && !confirm(f.dataset.confirm)) return;
      const data = new URLSearchParams(new FormData(f));
      if (f.dataset.job === "secret-edit" || f.dataset.job === "secret-rm") {
        const removing = f.dataset.job === "secret-rm";
        startJob(f.action, data, (state) => {
          if (state === "ok") location.reload();
          else if (removing) toast("The secret was not fully removed: reload to see what is left. Its output is below.", true);
          else toast("The secret was not changed. Its output is below.", true);
        });
      } else if (f.dataset.job === "file") {
        data.set("text", f.elements.text.value); // as typed: FormData would send CRLF
        $("#file-conflict").hidden = true;
        startJob(f.action, data, fileSaved);
      } else if (f.dataset.job.startsWith("template-")) {
        f.closest("dialog")?.close(); // the job's output is on the page under it
        startJob(f.action, data, (state) => {
          if (state === "ok") location.reload();
          else toast("It did not finish: " + state + ". The output is below.", true);
        });
      } else {
        f.reset(); // the value leaves the page at once
        secretDelivery(f);
        if (f.classList.contains("secret-set")) f.closest(".srow-body").hidden = true;
        startJob(f.action, data, secretDone);
      }
    }
  });
}

// Editor (a Containerfile or a package file): Save waits for the
// acknowledgement and, where Check is required, a passing Check of the
// text as it is now; an edit after Check turns Save off again.

function startEditor() {
  const f = $("#editor");
  if (!f) return;
  const text = f.elements.text;
  let passed = null; // the text the last passing Check judged
  let checkSeq = 0;

  function ready() {
    const save = $("[data-save]", f);
    if (!save) return;
    const ack = !f.hasAttribute("data-ack-required") || f.elements.ack.checked;
    const checked = !f.hasAttribute("data-check-required") || passed === text.value;
    save.disabled = !(ack && checked);
  }

  function edited() {
    const c = $("#check");
    if (passed !== null && passed !== text.value && c && !$("[data-stale]", c)) {
      c.removeAttribute("data-ok");
      const p = document.createElement("p");
      p.className = "yellow";
      p.dataset.stale = "";
      p.textContent = "Edited since this Check: check again before saving.";
      c.prepend(p);
    }
    ready();
  }

  async function check() {
    const seq = ++checkSeq;
    const sent = text.value;
    const btn = $("[data-check-run]", f);
    btn.disabled = true;
    let r;
    try {
      r = await fetch(f.dataset.check, {
        method: "POST", body: new URLSearchParams({ hash: f.elements.hash.value, text: sent }), credentials: "same-origin",
      });
    } catch {
      btn.disabled = false;
      return toast("Check failed: the dashboard is not reachable.", true);
    }
    const html = await r.text();
    btn.disabled = false;
    if (seq !== checkSeq) return; // a newer Check is on its way
    if (!r.ok) return toast(html.trim(), true);
    swap("check", html);
    passed = $("#check").hasAttribute("data-ok") ? sent : null;
    edited(); // typed while it ran
  }

  function saved(state, conflict, exit) {
    if (state === "ok") location.assign(location.pathname); // drops ?restart=failed
    else if (exit === "3") location.assign(location.pathname + "?restart=failed"); // written; restart failed
    else if (conflict) $("#ed-conflict").hidden = false;
    else toast("The file was not written. The output is below.", true);
  }

  text.addEventListener("input", edited);
  f.addEventListener("change", (e) => {
    const t = e.target;
    if (t.name === "ack") return ready();
    if (!t.matches("[data-load]") || !t.files.length) return;
    const file = t.files[0];
    t.value = "";
    if (file.size > 1 << 20) return toast("The file is larger than 1 MiB.", true);
    file.text().then((s) => {
      text.value = s;
      edited();
    });
  });
  f.addEventListener("click", (e) => {
    if (e.target.closest("[data-check-run]")) check();
  });
  f.addEventListener("submit", (e) => {
    e.preventDefault();
    const data = new URLSearchParams(new FormData(f));
    data.set("text", text.value); // as typed: FormData would send CRLF
    $("#ed-conflict").hidden = true;
    startJob(f.action, data, saved);
  });
  ready();
}

// Job forms of the images, library, editor and machine pages: an optional
// confirm, then the job; when it ends ok the page goes on to the file it
// made (data-next) or reloads.

// copiedVersion is the version a new package gets: the copied built-in's
// (pack eject keeps it), 1 for a blank one.
function copiedVersion(from) {
  const m = /@(\d+)$/.exec(from);
  return m ? m[1] : "1";
}

function jobNext(f) {
  const v = (n) => (f.elements[n] ? f.elements[n].value.trim() : "");
  switch (f.dataset.job) {
    case "new-addon":
      return f.dataset.next + v("name");
    case "new-package":
      return f.dataset.next + "local:" + v("name") + "@" + copiedVersion(v("from")) + "/" + (v("kind") === "option" ? "option.toml" : "pack.toml");
    case "delete":
      return f.dataset.next;
  }
  return "";
}

// Tidy's candidates come after the page: the read behind them is slow.
if (view === "tidy") {
  const el = $("#tidy-body[data-src]");
  fetch(el.dataset.src, { credentials: "same-origin" })
    .then(async (r) => {
      if (r.ok) swap("tidy-body", await r.text());
      else el.textContent = "The candidates could not be read: " + (await r.text()).trim();
    })
    .catch(() => (el.textContent = "The candidates could not be read: the dashboard did not answer. Reload to try again."));
}

// Branches (D227): the table comes after the page (the read asks GitHub
// for PRs); the filter and Could go only hide rows; each action is a job,
// and when it ends the table is read again, whatever the result: a
// delete of several branches can fail for some.
if (view === "branches") {
  const load = () => {
    const el = $("#branches-body");
    return fetch(el.dataset.src, { credentials: "same-origin" })
      .then(async (r) => {
        if (r.ok) {
          swap("branches-body", await r.text());
          filterBranches();
        } else el.textContent = "The branches could not be read: " + (await r.text()).trim();
      })
      .catch(() => (el.textContent = "The branches could not be read: the dashboard did not answer. Reload to try again."));
  };
  const filterBranches = () => {
    const q = ($("[data-branch-filter]")?.value || "").trim().toLowerCase();
    const only = $("[data-branch-could-go]")?.checked;
    for (const tr of $$(".br-table tbody tr[data-name]")) {
      tr.hidden = (q && !tr.dataset.name.toLowerCase().includes(q)) || (only && !tr.hasAttribute("data-could-go"));
    }
  };
  load();
  document.addEventListener("input", (e) => {
    if (e.target.matches("[data-branch-filter], [data-branch-could-go]")) filterBranches();
  });
  document.addEventListener("submit", (e) => {
    const f = e.target;
    if (!f.matches("form[data-branch-job]")) return;
    e.preventDefault();
    let msg = f.dataset.confirm || "";
    if (f.hasAttribute("data-branch-rm")) {
      const ticked = $$('input[form="branch-rm"][name="branch"]:checked');
      if (!ticked.length) return toast("Tick the branches to delete first.", true);
      const force = $('input[form="branch-rm"][name="force"]').checked;
      const remote = $('input[form="branch-rm"][name="remote"]').checked;
      const unmerged = ticked.filter((c) => c.hasAttribute("data-unmerged")).length;
      msg = "Delete " + ticked.length + " branch(es): " + ticked.map((c) => c.value).join(", ") + "?";
      if (remote) msg += " Their branches on origin go too, unless a PR is open on one.";
      const which = unmerged === ticked.length ? (unmerged === 1 ? "It isn't" : "None of them is") : unmerged === 1 ? "1 of them isn't" : unmerged + " of them aren't";
      if (unmerged && force) msg += " " + which + " merged: " + (unmerged === 1 ? "its commits go with it." : "their commits go with them.");
      else if (unmerged) msg += " " + which + " merged, and " + (unmerged === 1 ? "it stays" : "those stay") + " unless you tick Force.";
    }
    if (msg && !confirm(msg)) return;
    startJob(f.action, new URLSearchParams(new FormData(f, e.submitter)), (state) => {
      if (state !== "ok") toast("It did not finish: " + state + ". The output is below.", true);
      load();
    });
  });
}

if (view === "images" || view === "library" || view === "editor" || view === "machine" || view === "pr" || view === "tidy") {
  document.addEventListener("submit", (e) => {
    const f = e.target;
    if (f.matches("form[data-add-file]")) {
      e.preventDefault();
      location.href = f.dataset.base + f.elements.path.value.trim() + "?new=1";
      return;
    }
    if (!f.matches("form[data-job]")) return;
    e.preventDefault();
    const gone = $$("input[data-gone]:checked", f).map((x) => x.dataset.gone);
    const ask = gone.length ? tidyQuestion(gone) : f.dataset.confirm;
    if (ask && !confirm(ask)) return;
    const next = jobNext(f);
    startJob(f.action, new URLSearchParams(new FormData(f, e.submitter)), (state) => {
      if (state !== "ok") return toast("It did not finish: " + state + ". The output is below.", true);
      if (next) location.href = next;
      else location.reload();
    });
  });
}

// Review update: Accept waits for the acknowledgement of the flagged
// items. The job ending ok goes to the project page; so does a failed
// restart (exit 3: the update was accepted), with a notice. An import
// (view import) is the same form, going back to its data-next page.
if (view === "review" || view === "import") {
  const f = $("#accept");
  if (f) {
    const btn = $("[data-accept]", f);
    const ready = () => {
      btn.disabled = f.hasAttribute("data-ack-required") && !f.elements.ack.checked;
    };
    f.addEventListener("change", ready);
    f.addEventListener("submit", async (e) => {
      e.preventDefault();
      btn.disabled = true;
      const started = await startJob(f.action, new URLSearchParams(new FormData(f)), (state, _conflict, exit) => {
        if (state === "ok") return location.assign(f.dataset.next);
        if (exit === "3") {
          try {
            sessionStorage.setItem(noticeStore, "The update was accepted, but the restart failed. Its output is in the lock --accept job below.");
          } catch {
            // no notice kept
          }
          return location.assign(f.dataset.next);
        }
        toast("The update was not accepted: " + state + ". The output is below.", true);
        ready();
      });
      if (!started) ready();
    });
    ready();
  }
}

// New project: Read the repository posts repo and branch (with the
// picked pack, when one is picked) to /new/detect and swaps in the Pack
// card; Start from a template swaps in that template's questions instead
// (and Read waits until no template is picked); Next: review posts the
// whole form to /new/review and swaps in step 2; Create starts project
// new as a job of the new prefix and follows it on that prefix's stream.
// Any change after a review marks it stale and turns Create off until the
// next review.

function startNew() {
  const form = $("#new-form");
  const el = form.elements;
  let extras = []; // Add service rows, {key, ref}, kept across reads
  let reviewed = false;
  let dirAuto = true; // the folder follows the prefix until edited
  const autoDir = () => (el.prefix.value.trim() ? body.dataset.home + "/workspace/" + el.prefix.value.trim() : "");

  function ready() {
    const stack = $("#new-stack").dataset;
    $("[data-detect]", form).disabled = !el.repo.value.trim() || !!el.template.value;
    $("[data-review]", form).disabled = !((stack.pack || stack.template) && el.prefix.value.trim() && el.dir.value.trim());
    const add = $("[data-add-extra]", form);
    if (add) add.disabled = !$(".extra-key", form).value.trim();
  }

  function stale() {
    if (!reviewed) return;
    const note = $("#new-review [data-stale]");
    if (note) note.hidden = false;
    const create = $("#new-review form[data-create] button");
    if (create) create.disabled = true;
  }

  async function detect(withPack) {
    const data = new URLSearchParams({ repo: el.repo.value, branch: el.branch.value });
    if (withPack && el.pack) data.set("pack", el.pack.value);
    const err = $("#repo-error");
    const btn = $("[data-detect]", form);
    err.hidden = true;
    btn.disabled = true;
    btn.textContent = "Reading…";
    let r = null;
    try {
      r = await fetch("/new/detect", { method: "POST", body: data, credentials: "same-origin" });
    } catch {
      // shown below
    }
    btn.textContent = "Read the repository";
    const text = r ? (await r.text()).trim() : "The dashboard is not reachable.";
    if (r && r.ok) {
      swap("new-stack", text);
      if (!el.branch.value.trim()) el.branch.value = $("#new-stack").dataset.branch || "";
      renderExtras();
      warnings();
    } else {
      err.textContent = text;
      err.hidden = false;
    }
    stale();
    ready();
  }

  // The template's own tools and agents stand unless one is ticked here.
  async function pickTemplate() {
    const ref = el.template.value;
    let r = null;
    try {
      r = await fetch("/new/template", { method: "POST", body: new URLSearchParams({ template: ref }), credentials: "same-origin" });
    } catch {
      // shown below
    }
    const text = r ? (await r.text()).trim() : "The dashboard is not reachable.";
    if (r && r.ok) {
      swap("new-stack", text);
      extras = [];
      if (ref) $$("input[name=tool], input[name=agent]", form).forEach((c) => (c.checked = false));
      warnings();
    } else {
      toast(text, true);
    }
    stale();
    ready();
  }

  function slotChanged(row) {
    const checked = $("input[type=radio]:checked", row);
    const ref = checked ? checked.value : row.dataset.ref;
    const changed = ref !== row.dataset.ref;
    row.classList.toggle("staged", changed);
    const nw = $(".opt-new", row);
    nw.hidden = !changed;
    nw.textContent = changed ? "→ " + ref : "";
    $(".slot-label", row).textContent = changed
      ? "Changed by you · " + (row.dataset.source === "repo" ? "the repository suggests " : "the pack default is ") + row.dataset.ref
      : row.dataset.label;
    warnings();
  }

  function warnings() {
    const box = $("#new-warnings");
    box.replaceChildren();
    $$(".slot", form).forEach((row) => {
      const checked = $("input[type=radio]:checked", row);
      if (row.dataset.source !== "repo" || !checked || checked.value === row.dataset.ref) return;
      const p = document.createElement("p");
      p.className = "yellow";
      p.textContent = `${row.dataset.title}: you picked ${checked.value}, but the repository suggests ${row.dataset.ref}.`;
      box.append(p);
    });
    box.hidden = !box.children.length;
  }

  function renderExtras() {
    const box = $("#new-extras");
    if (!box) return;
    box.replaceChildren(...extras.map((x, i) => {
      const row = document.createElement("div");
      row.className = "opt";
      row.innerHTML = '<div class="opt-hd"><b></b> <span class="mono"></span> <span class="muted">extra</span><span class="sp"></span><button type="button" class="ln danger" data-extra-remove>Remove</button></div><input type="hidden" name="option">';
      $("b", row).textContent = x.key;
      $(".mono", row).textContent = x.ref;
      $("button", row).dataset.index = i;
      $("input", row).value = x.key + "=" + x.ref;
      return row;
    }));
  }

  function changed() {
    stale();
    ready();
  }

  form.addEventListener("input", (e) => {
    const t = e.target;
    if (t === el.prefix && dirAuto) el.dir.value = autoDir();
    if (t === el.dir) dirAuto = el.dir.value === "" || el.dir.value === autoDir();
    if (!t.classList.contains("extra-key")) return changed();
    ready();
  });

  form.addEventListener("change", (e) => {
    const t = e.target;
    if (t.matches("[data-repick]")) return detect(true);
    if (t.matches("[data-template]")) return pickTemplate();
    const row = t.closest(".slot");
    if (row && t.type === "radio") slotChanged(row);
    if (!t.classList.contains("extra-key") && !t.classList.contains("extra-ref")) changed();
  });

  form.addEventListener("click", (e) => {
    const t = e.target;
    if (t.closest("[data-detect]")) return detect(false);
    const change = t.closest("[data-change]");
    if (change) {
      const c = $(".choices", change.closest(".opt"));
      c.hidden = !c.hidden;
      return;
    }
    if (t.closest("[data-add-extra]")) {
      const key = $(".extra-key", form).value.trim();
      const ref = $(".extra-ref", form).value;
      if (!key || !ref) return;
      if (extras.some((x) => x.key === key) || $$(".slot", form).some((r) => r.dataset.key === key)) {
        return toast(key + " is already a service.", true);
      }
      extras.push({ key, ref });
      $(".extra-key", form).value = "";
      renderExtras();
      return changed();
    }
    const rm = t.closest("[data-extra-remove]");
    if (rm) {
      extras.splice(Number(rm.dataset.index), 1);
      renderExtras();
      changed();
    }
  });

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const btn = $("[data-review]", form);
    btn.disabled = true;
    let r = null;
    try {
      r = await fetch(form.action, { method: "POST", body: new URLSearchParams(new FormData(form)), credentials: "same-origin" });
    } catch {
      // shown below
    }
    const text = r ? (await r.text()).trim() : "The dashboard is not reachable.";
    if (r && r.ok) {
      swap("new-review", text);
      reviewed = true;
    } else {
      toast(text, true);
    }
    ready();
  });

  // An Install review with flags: Create waits for the tick (and for a
  // fresh review when step 1 changed).
  document.addEventListener("change", (e) => {
    const f = e.target.closest("form[data-create]");
    if (!f || e.target.name !== "ack") return;
    const note = $("#new-review [data-stale]");
    $("button", f).disabled = !e.target.checked || (note && !note.hidden);
  });

  document.addEventListener("submit", async (e) => {
    const f = e.target;
    if (!f.matches("form[data-create]")) return;
    e.preventDefault();
    const btn = $("button", f);
    const data = new URLSearchParams(new FormData(form));
    if (f.elements.up && f.elements.up.checked) data.set("up", "1");
    if (f.elements.accept_install) data.set("accept_install", f.elements.accept_install.value);
    if (f.elements.ack && f.elements.ack.checked) data.set("ack", "1");
    const p = el.prefix.value.trim();
    body.dataset.prefix = p;
    connect();
    btn.disabled = true;
    const started = await startJob(f.action, data, async (state, _conflict, exit) => {
      const page = "/p/" + encodeURIComponent(p);
      // Asking also reloads the dashboard's project list, so the page opens
      // even when the list was read moments before the project existed.
      // Exit 3: created, but up failed. The registry has the last word.
      let registered = exit === "3";
      try {
        const r = await fetch("/new/registered?prefix=" + encodeURIComponent(p), { credentials: "same-origin" });
        if (r.ok) registered = (await r.json()).registered;
      } catch {
        // the exit code decides
      }
      if (state === "ok") {
        location.href = page;
        return;
      }
      if (registered) {
        try {
          sessionStorage.setItem(noticeStore, "Project " + p + " was created, but up failed. Its output is in the project new job below.");
        } catch {
          // no notice kept
        }
        location.href = page;
        return;
      }
      toast("project new " + state + ". The form keeps your values; the job's output says what was left and how to remove it.", true);
      btn.disabled = false;
    });
    if (!started) btn.disabled = false;
  });

  // From the welcome page (D223): its template picked, or its repository read.
  if (el.template.value) pickTemplate();
  else if (el.repo.value.trim()) detect(false);
  ready();
}

// Notes (D155): Save posts the text with the hash it was opened at, and
// the CLI refuses it when the note changed since; the refusal stays shown
// and the text stays in the box.

// The notes search (D219): 250 ms after the last key, the list is the
// page's for ?q= (notes search); an empty box puts the full list back.
function searchNotes() {
  const box = $("#note-search");
  if (!box) return;
  let full = box.value.trim() ? null : $("#notes-list").cloneNode(true);
  let timer, seq = 0;
  box.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(async () => {
      const q = box.value.trim();
      const u = new URL(location.href);
      if (q) u.searchParams.set("q", q); else u.searchParams.delete("q");
      history.replaceState(history.state, "", u);
      const mine = ++seq;
      let list = !q && full?.cloneNode(true);
      if (!list) {
        const r = await fetch(location.pathname + (q ? "?" + new URLSearchParams({ q }) : ""), { credentials: "same-origin" });
        if (!r.ok) return;
        list = new DOMParser().parseFromString(await r.text(), "text/html").getElementById("notes-list");
      }
      if (mine !== seq || !list) return;
      // the open note's row stays marked
      const open = u.searchParams.get("n");
      for (const a of list.querySelectorAll("a")) {
        const h = new URL(a.href, location.href);
        a.closest("li").classList.toggle("cur", h.searchParams.get("n") === open);
      }
      if (!q) full = list.cloneNode(true);
      $("#notes-list").replaceWith(document.adoptNode(list));
    }, 250);
  });
}

function startNotes() {
  // one column: the opened note or suggestion is under the lists.
  if (matchMedia("(max-width:800px)").matches) $(".pane .editor")?.scrollIntoView();
  searchNotes();
  const f = $("#note");
  if (!f) return;
  const err = $("#note-err");
  const name = decodeURIComponent(f.action.split("/").pop());
  async function write(q, text) {
    const r = await fetch(f.action + "?" + new URLSearchParams(q), {
      method: "POST", body: text, credentials: "same-origin", headers: { "Content-Type": "text/plain; charset=utf-8" },
    });
    if (r.ok) return r;
    err.textContent = (await r.text()).trim();
    err.hidden = false;
    toast(err.textContent, true);
    return false;
  }
  // The title names the file: a changed one saves under the name it makes.
  const title = f.elements.title;
  const was = title.value;
  title.addEventListener("input", () => {
    $("#note-file").textContent = title.value.trim() === was ? name : noteFileName(title.value) || "needs a letter or a digit";
  });
  title.addEventListener("keydown", (e) => {
    if (e.key !== "Enter") return;
    e.preventDefault();
    f.elements.text.focus();
  });
  f.addEventListener("submit", async (e) => {
    e.preventDefault();
    const q = { "if-hash": f.dataset.hash };
    if (title.value.trim() !== was) q.as = title.value.trim();
    const r = await write(q, f.elements.text.value);
    if (r) location.href = f.dataset.back + "?n=" + encodeURIComponent(r.headers.get("X-Note-Name") || name);
  });
  $("[data-note-rm]", f)?.addEventListener("click", async () => {
    if (!confirm("Delete " + name + "?")) return;
    if (await write({ rm: "1", "if-hash": f.dataset.hash }, "")) location.href = f.dataset.back;
  });
}

// The Orchestrator page: its agent's terminal, which starts it, and the
// proposals' cards, read again when the header says one changed. Cards that
// wait for the user stay as and where they are (cardPlan); new ones go below.
let orchKey = $("#orch-link")?.dataset.key || "";
let cardsRead = 0;
let cardsMoved = 0; // when a click of the user's last moved cards up

async function startOrchestrator() {
  const host = $("#orch-term");
  try {
    const { openTerminal } = await import("/static/term/term.js");
    openTerminal(host, host.dataset.term); // leaving the page keeps it running (D205)
  } catch (err) {
    host.textContent = String(err.message || err);
  }
}

const cardOf = (c) => ({
  id: c.dataset.id, sig: c.dataset.sig, clicked: c.dataset.clicked || "",
  text: $$("[name=branch], [name=title], [name=text]", c).map((f) => f.value.replace(/\n$/, "")).join("\0") + // as the CLI keeps an edit
    "\0" + !!$("[name=follow_up]:checked", c),
});

async function loadCards() {
  const read = ++cardsRead;
  let html;
  try {
    const r = await fetch($("#orch-cards").dataset.url, { credentials: "same-origin" });
    html = await r.text();
    if (!r.ok) throw new Error(html.trim() || r.statusText);
  } catch (e) {
    toast("The proposals did not load: " + e.message, true);
    return;
  }
  if (read !== cardsRead) return; // a later read is on its way
  const t = document.createElement("template");
  t.innerHTML = html;
  for (const part of [".orch-state", ".orch-run", ".orch-done"]) $(part).replaceWith($(part, t.content));
  const list = $(".orch-open");
  const shown = new Map($$(".pcard", list).map((c) => [c.dataset.id, c]));
  const fresh = $$(".orch-open .pcard", t.content);
  const plan = cardPlan([...shown.values()].map(cardOf), fresh.map(cardOf));
  for (const [id, c] of shown) {
    if (plan[id] === "drop") cardLeaves(c);
    if (plan[id] === "gone") cardGone(c);
  }
  for (const c of fresh) {
    if (!shown.has(c.dataset.id)) list.append(c);
    else if (plan[c.dataset.id] === "swap") shown.get(c.dataset.id).replaceWith(c);
  }
  $(".orch-none").hidden = $$(".pcard", list).length > 0;
}

function cardLeaves(c) {
  c.remove();
  cardsMoved = performance.now();
}

// cardGone marks a card whose proposal waits no more. It stays, with what
// the user typed, until they dismiss it.
function cardGone(c) {
  if ("gone" in c.dataset) return;
  c.dataset.gone = "";
  const why = document.createElement("span"); // in the buttons' row: the card keeps its height
  why.className = "red";
  why.setAttribute("role", "status");
  why.textContent = "Replaced, withdrawn or handled elsewhere";
  const b = document.createElement("button");
  b.type = "button";
  b.className = "ln dim";
  b.textContent = "Dismiss";
  b.addEventListener("click", () => {
    cardLeaves(c);
    loadCards();
  });
  $(".btns", c).replaceChildren(b, why);
}

// cardSays shows why a card's button did nothing.
function cardSays(c, text) {
  const p = $(".perr", c);
  p.textContent = text;
  p.hidden = false;
}

async function postCard(f, by) {
  if (performance.now() - cardsMoved < 700) return; // a double click meant for the card above
  const data = new URLSearchParams(new FormData(f, by));
  const parts = $$("button, input, textarea", f);
  parts.forEach((b) => (b.disabled = true));
  f.dataset.clicked = "busy";
  let refused = "";
  try {
    const r = await fetch(by.formAction, { method: "POST", body: data, credentials: "same-origin", headers: { Accept: "application/json" } });
    if (!r.ok) refused = (await r.text()).trim() || r.statusText;
  } catch (e) {
    refused = e.message;
  }
  parts.forEach((b) => (b.disabled = false));
  if (refused) cardSays(f, refused);
  f.dataset.clicked = refused ? "refused" : "sent";
  await loadCards();
}

// Start: the remembered project and sort, then the stream.

(function start() {
  try {
    const notice = sessionStorage.getItem(noticeStore);
    if (notice) {
      sessionStorage.removeItem(noticeStore);
      toast(notice, true);
    }
  } catch {
    // no notice kept
  }
  if (view === "new") {
    afterSwap("header");
    startNew();
    return;
  }
  if (!prefix) return;
  if (view) {
    afterSwap("header");
    if (view === "settings") startSettings();
    if (view === "library" || view === "machine") startStabs();
    if (view === "editor") startEditor();
    if (view === "notes") startNotes();
    if (view === "orchestrator") {
      startOrchestrator();
      panelShown = "requests orchestrator";
      loadPanel().then(() => location.hash === "#requests" && $("#reqpanel").scrollIntoView()); // the extension's link
    }
    if (view === "welcome" || view === "machine") startChecks();
    connect();
    return;
  }
  const nav = performance.getEntriesByType("navigation")[0];
  const last = recall(projectStore);
  if (nav && nav.redirectCount > 0 && last && last !== prefix && $$("#projects .proj-item").some((li) => li.dataset.filter === last)) {
    location.replace("/p/" + encodeURIComponent(last));
    return;
  }
  remember(projectStore, prefix);
  const params = new URLSearchParams(location.search);
  const saved = recall(sortStore);
  // Only a key the sort bar still offers (an old "running" is gone, D170).
  const offered = (k) => $$("#list a[data-sort]").some((a) => (new URL(a.href).searchParams.get("sort") || "").replace(/^-/, "") === k.replace(/^-/, ""));
  const savedDays = recall(daysStore);
  let moved = false;
  if (!params.has("sort") && saved && saved !== "name" && offered(saved)) {
    params.set("sort", saved);
    moved = true;
  }
  if (!params.has("days") && (savedDays === "7" || savedDays === "30")) {
    params.set("days", savedDays);
    moved = true;
  }
  if (moved) {
    location.replace(location.pathname + "?" + params);
    return;
  }
  afterSwap("header");
  // A link to a tab (#requests, as the browser extension opens) picks it
  // once; the hash then goes, so a reload keeps the tab you moved to.
  const hashTab = location.hash.slice(1);
  if (hashTab && $(`#detail [data-tab="${CSS.escape(hashTab)}"]`)) {
    if (hashTab === "requests") answerWanted = $("#detail").dataset.slug;
    showTab(hashTab);
    history.replaceState(null, "", location.pathname + location.search);
  } else showTab();
  // The terminal on the tab you come back to takes the focus, unless you put
  // it somewhere meanwhile.
  restoreTerms().then(() => document.activeElement === body && focusShownTerm());
  $("#wt-filter")?.addEventListener("input", filterList);
  connect();
})();


// Markdown from GitHub (D152): each [data-md] element's text, formatted
// into elements built with textContent only, so nobody's Markdown can add
// markup: headings, lists, quotes, fenced code, inline code, bold, italics
// and links (http and https only). Anything else stays text.
function mdInline(parent, text) {
  const re = /(`[^`]+`)|(\*\*[^*]+\*\*)|(\*[^*\s][^*]*\*)|\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)|(https?:\/\/[^\s<>()]+)/g;
  let at = 0;
  for (const m of text.matchAll(re)) {
    parent.append(text.slice(at, m.index));
    let el;
    if (m[1]) { el = document.createElement("code"); el.textContent = m[1].slice(1, -1); }
    else if (m[2]) { el = document.createElement("strong"); el.textContent = m[2].slice(2, -2); }
    else if (m[3]) { el = document.createElement("em"); el.textContent = m[3].slice(1, -1); }
    else {
      // a bare URL leaves the sentence's punctuation after it as text
      const bare = m[6] ? m[6].replace(/[.,;:!?'"]+$/, "") : "";
      el = document.createElement("a");
      el.href = m[5] || bare;
      el.textContent = m[4] || bare;
      el.target = "_blank";
      el.rel = "noopener noreferrer";
      if (m[6]) {
        parent.append(el);
        at = m.index + bare.length;
        continue;
      }
    }
    parent.append(el);
    at = m.index + m[0].length;
  }
  parent.append(text.slice(at));
}

function mdFormat(box) {
  const lines = box.textContent.replace(/\r\n?/g, "\n").split("\n");
  box.textContent = "";
  let list = null, para = null;
  const flush = () => { list = null; para = null; };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (/^```/.test(line)) {
      flush();
      const pre = document.createElement("pre");
      const code = [];
      for (i++; i < lines.length && !/^```/.test(lines[i]); i++) code.push(lines[i]);
      pre.textContent = code.join("\n");
      box.append(pre);
      continue;
    }
    let m;
    if (!line.trim()) { flush(); continue; }
    if ((m = line.match(/^(#{1,6})\s+(.*)$/))) {
      flush();
      const h = document.createElement("h" + Math.min(6, m[1].length + 2));
      mdInline(h, m[2]);
      box.append(h);
    } else if ((m = line.match(/^\s*([-*+]|\d+[.)])\s+(?:\[([ xX])\]\s+)?(.*)$/))) {
      para = null;
      const ordered = /\d/.test(m[1]);
      if (!list || (list.tagName === "OL") !== ordered) {
        list = document.createElement(ordered ? "ol" : "ul");
        box.append(list);
      }
      const li = document.createElement("li");
      if (m[2]) li.append(m[2] === " " ? "☐ " : "☑ ");
      mdInline(li, m[3]);
      list.append(li);
    } else if ((m = line.match(/^>\s?(.*)$/))) {
      flush();
      const q = document.createElement("blockquote");
      mdInline(q, m[1]);
      box.append(q);
    } else {
      list = null;
      if (!para) { para = document.createElement("p"); box.append(para); } else para.append(document.createElement("br"));
      mdInline(para, line);
    }
  }
}
document.querySelectorAll("[data-md]").forEach(mdFormat);

processJobs(true);

// A processed recording's player and timeline (D269) load when its row
// opens (toggle doesn't bubble: caught on the way down).
document.addEventListener(
  "toggle",
  async (e) => {
    const box = e.target.open && e.target.querySelector?.(":scope > .req-rec[data-timeline]");
    if (!box || box.dataset.loaded) return;
    box.dataset.loaded = "1";
    try {
      const r = await fetch(box.dataset.timeline, { credentials: "same-origin" });
      const html = await r.text();
      if (!r.ok) throw new Error(html.trim() || r.statusText);
      box.innerHTML = html;
    } catch (err) {
      box.dataset.loaded = "";
      box.textContent = "The recording did not load: " + err.message;
    }
  },
  true,
);

// A recorded request's timeline (D269): an entry's time plays the video
// from there.
document.addEventListener("click", (e) => {
  const b = e.target.closest("[data-seek]");
  if (!b) return;
  const v = b.closest("details")?.querySelector("video.req-video");
  if (!v) return;
  v.currentTime = Number(b.dataset.seek) || 0;
  v.play().catch(() => {});
});
