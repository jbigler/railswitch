// The extension's background (docs/extension.md): the toolbar button, the
// dashboard's /ext/ routes and screenshots. A classic script: Firefox runs
// it as an event page, Chrome as a service worker.
"use strict";

// Firefox loads logic.js first (manifest background.scripts); Chrome's
// service worker imports it.
if (!globalThis.rsLogic && typeof importScripts === "function") importScripts("logic.js");

const api = globalThis.browser ?? globalThis.chrome;

// PROTOCOL is this extension's /ext/ protocol; MIN_DASHBOARD the oldest
// dashboard protocol it uses (D258).
const PROTOCOL = 1;
const MIN_DASHBOARD = 1;
const DEFAULT_DASHBOARD = "http://railswitch.localhost:7700";

async function settings() {
  const s = await api.storage.local.get(["dashboard", "token"]);
  return { dashboard: (s.dashboard || DEFAULT_DASHBOARD).replace(/\/+$/, ""), token: s.token || "" };
}

// call is a /ext/ route's answer: {ok, status, body}.
async function call(path, init = {}) {
  const { dashboard, token } = await settings();
  if (!token) return { ok: false, status: 0, body: { message: "Paste the dashboard's extension token into the extension's settings (the Machine page's Browser extension section)." } };
  let r;
  try {
    r = await fetch(dashboard + path, {
      ...init,
      credentials: "omit",
      headers: { ...(init.headers || {}), Authorization: "Bearer " + token, "X-Railswitch-Extension-Protocol": String(PROTOCOL) },
    });
  } catch (e) {
    return { ok: false, status: 0, body: { message: "The dashboard at " + dashboard + " did not answer: is railswitch-dashboard running? (" + e.message + ")" } };
  }
  const body = await r.json().catch(() => ({ message: r.statusText }));
  return { ok: r.ok, status: r.status, body };
}

async function badge(tabId, text, title) {
  await api.action.setBadgeText({ tabId, text });
  await api.action.setTitle({ tabId, title });
}

async function start(tab) {
  let host;
  try {
    const u = new URL(tab.url);
    if (u.protocol !== "http:" && u.protocol !== "https:") throw new Error();
    host = u.hostname;
  } catch {
    return badge(tab.id, "–", "Not a railswitch page");
  }
  const hello = await call("/ext/hello?host=" + encodeURIComponent(host));
  if (!hello.ok) {
    await badge(tab.id, "!", hello.body.message || "The dashboard refused");
    if (hello.status === 401 || hello.status === 0) api.runtime.openOptionsPage();
    return;
  }
  const update = globalThis.rsLogic.protocolCheck(hello.body, PROTOCOL, MIN_DASHBOARD);
  if (update) return badge(tab.id, "!", update === "extension" ? "Update the railswitch extension (the dashboard's Machine page)" : "Update railswitch: this dashboard is older than the extension");
  if (!hello.body.worktree) return badge(tab.id, "–", "Not a railswitch page: this is no worktree's app");
  await badge(tab.id, "", "Annotate this page for the worktree's agent");
  await api.scripting.executeScript({ target: { tabId: tab.id }, files: ["logic.js", "content.js"] });
  await api.tabs.sendMessage(tab.id, { type: "start", worktree: hello.body.worktree, version: hello.body.version });
}

api.action.onClicked.addListener((tab) => {
  start(tab).catch((e) => badge(tab.id, "!", "railswitch: " + e.message));
});

api.runtime.onMessage.addListener((msg, sender, reply) => {
  const tab = sender.tab;
  if (!tab) return false;
  if (msg.type === "capture") {
    // the visible part of the tab the user annotates (activeTab)
    api.tabs.captureVisibleTab(tab.windowId, { format: "png" }).then(
      (url) => reply({ url }),
      (e) => reply({ error: e.message }),
    );
    return true;
  }
  if (msg.type === "send") {
    const host = new URL(tab.url).hostname;
    call("/ext/requests?host=" + encodeURIComponent(host), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(msg.request),
    }).then(reply, (e) => reply({ ok: false, body: { message: e.message } }));
    return true;
  }
  if (msg.type === "open") {
    // only the dashboard's own pages
    settings().then(({ dashboard }) => {
      let u;
      try {
        u = new URL(msg.url);
      } catch {
        return;
      }
      if (u.origin === new URL(dashboard).origin) api.tabs.create({ url: u.href, index: tab.index + 1 });
    });
    return false;
  }
  if (msg.type === "hello") {
    call("/ext/hello?host=" + encodeURIComponent(new URL(tab.url).hostname)).then(reply);
    return true;
  }
  return false;
});
