// The button's menu (docs/extension.md): Annotate, or Record a recorded
// request (docs/recordings.md) when the dashboard takes recordings.
"use strict";

const L = globalThis.rsLogic;
const { api, hello } = globalThis.rsDash;
const $ = (id) => document.getElementById(id);

function problem(text) {
  $("problem").textContent = text;
  $("problem").hidden = false;
}

$("settings").addEventListener("click", (e) => {
  e.preventDefault();
  api.runtime.openOptionsPage();
  close();
});

(async () => {
  const [tab] = await api.tabs.query({ active: true, currentWindow: true });
  const host = tab ? L.hostOf(tab.url) : "";
  if (!host) {
    $("where").textContent = "Not a railswitch page.";
    return;
  }
  const h = await hello(host);
  if (!h.ok) {
    $("where").textContent = "";
    problem(h.problem);
    return;
  }
  const wt = h.body.worktree;
  $("where").textContent = wt.project + " · " + wt.slug;
  $("annotate").disabled = false;
  $("annotate").addEventListener("click", () => {
    api.runtime.sendMessage({ type: "annotate", tabId: tab.id });
    close();
  });
  if (!L.canRecord(h.body)) {
    $("record").title = "Update railswitch: this dashboard can't take recordings";
    return;
  }
  $("record").disabled = false;
  $("record").addEventListener("click", async () => {
    // one recorder a tab: an open one comes forward; a sent one makes way
    const open = api.extension.getViews().find((v) => v.rsRecorder && v.rsRecorder.tab === tab.id);
    if (open && open.rsRecorder.busy()) {
      await open.rsRecorder.focus();
      return close();
    }
    if (open) open.close();
    const q = new URLSearchParams({ tab: tab.id, host, worktree: wt.project + " · " + wt.slug });
    if (h.body.orchestrator) q.set("orchestrator", h.body.orchestrator.state);
    await api.windows.create({ url: api.runtime.getURL("recorder.html?" + q), type: "popup", width: 380, height: 420 });
    close();
  });
})().catch((e) => problem("railswitch: " + e.message));
