// The extension's background (docs/extension.md): annotating from the
// button's menu or the shortcut, the dashboard's /ext/ routes and
// screenshots. A classic script: Firefox runs it as an event page, Chrome
// as a service worker.
"use strict";

// Firefox loads logic.js and dash.js first (manifest background.scripts);
// Chrome's service worker imports them.
if (!globalThis.rsDash && typeof importScripts === "function") importScripts("logic.js", "dash.js");

const { api, call, settings } = globalThis.rsDash;

async function badge(tabId, text, title) {
  await api.action.setBadgeText({ tabId, text });
  await api.action.setTitle({ tabId, title });
}

// annotate starts annotate mode in tab (activeTab: the button's menu or
// the shortcut granted it).
async function annotate(tab) {
  const host = globalThis.rsLogic.hostOf(tab.url);
  if (!host) return badge(tab.id, "–", "Not a railswitch page");
  const hello = await globalThis.rsDash.hello(host);
  if (!hello.ok) {
    await badge(tab.id, "!", hello.problem);
    if (hello.status === 401 || hello.status === 0) api.runtime.openOptionsPage();
    return;
  }
  await badge(tab.id, "", "railswitch");
  await api.scripting.executeScript({ target: { tabId: tab.id }, files: ["logic.js", "content.js"] });
  await api.tabs.sendMessage(tab.id, { type: "start", worktree: hello.body.worktree, orchestrator: hello.body.orchestrator, version: hello.body.version });
}

function annotateTab(tab) {
  annotate(tab).catch((e) => badge(tab.id, "!", "railswitch: " + e.message));
}

api.commands.onCommand.addListener(async (command, tab) => {
  if (command !== "annotate") return;
  tab = tab || (await api.tabs.query({ active: true, currentWindow: true }))[0];
  if (tab) annotateTab(tab);
});

api.runtime.onMessage.addListener((msg, sender, reply) => {
  const tab = sender.tab;
  if (!tab) {
    // the button's menu
    if (msg.type === "annotate") api.tabs.get(msg.tabId).then(annotateTab);
    return false;
  }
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
    call(globalThis.rsLogic.sendPath("requests", host, msg.to), {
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
