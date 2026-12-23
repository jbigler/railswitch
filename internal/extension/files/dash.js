// The dashboard's /ext/ routes (docs/extension.md), a classic script the
// background, the button's menu and the recorder load. It sets
// globalThis.rsDash.
(function (root) {
  "use strict";

  const api = root.browser ?? root.chrome;

  // PROTOCOL is this extension's /ext/ protocol; MIN_DASHBOARD the oldest
  // dashboard protocol it uses (D258). Recording needs 2 (rsLogic.canRecord).
  const PROTOCOL = 2;
  const MIN_DASHBOARD = 1;
  const DEFAULT_DASHBOARD = "http://railswitch.localhost:7700";
  const NO_TOKEN = "Paste the dashboard's extension token into the extension's settings (the Machine page's Browser extension section).";

  async function settings() {
    const s = await api.storage.local.get(["dashboard", "token"]);
    return { dashboard: (s.dashboard || DEFAULT_DASHBOARD).replace(/\/+$/, ""), token: s.token || "" };
  }

  function headers(token) {
    return { Authorization: "Bearer " + token, "X-Railswitch-Extension-Protocol": String(PROTOCOL) };
  }

  // call is a /ext/ route's answer: {ok, status, body}.
  async function call(path, init = {}) {
    const { dashboard, token } = await settings();
    if (!token) return { ok: false, status: 0, body: { message: NO_TOKEN } };
    let r;
    try {
      r = await fetch(dashboard + path, { ...init, credentials: "omit", headers: { ...(init.headers || {}), ...headers(token) } });
    } catch (e) {
      return { ok: false, status: 0, body: { message: "The dashboard at " + dashboard + " did not answer: is railswitch-dashboard running? (" + e.message + ")" } };
    }
    const body = await r.json().catch(() => ({ message: r.statusText }));
    return { ok: r.ok, status: r.status, body };
  }

  // hello is the dashboard's answer for a page host, with what to tell
  // the user when it can't be used: {ok, status, body, problem}.
  async function hello(host) {
    const res = await call("/ext/hello?host=" + encodeURIComponent(host));
    if (!res.ok) return { ...res, problem: res.body.message || "The dashboard refused" };
    const update = root.rsLogic.protocolCheck(res.body, PROTOCOL, MIN_DASHBOARD);
    if (update) return { ...res, ok: false, problem: update === "extension" ? "Update the railswitch extension (the dashboard's Machine page)" : "Update railswitch: this dashboard is older than the extension" };
    if (!res.body.worktree) return { ...res, ok: false, problem: "Not a railswitch page: this is no worktree's app" };
    return res;
  }

  // upload sends a recording (D265): the request part, then the video,
  // reporting progress (0 to 1); to as rsLogic.sendPath. It resolves {ok,
  // status, body}.
  async function upload(host, to, request, video, progress) {
    const { dashboard, token } = await settings();
    if (!token) return { ok: false, status: 0, body: { message: NO_TOKEN } };
    const form = new FormData();
    form.append("request", new Blob([JSON.stringify(request)], { type: "application/json" }), "request.json");
    form.append("video", video, "recording.webm");
    return new Promise((resolve) => {
      const x = new XMLHttpRequest();
      x.open("POST", dashboard + root.rsLogic.sendPath("recordings", host, to));
      for (const [k, v] of Object.entries(headers(token))) x.setRequestHeader(k, v);
      x.upload.onprogress = (e) => e.lengthComputable && progress(e.loaded / e.total);
      x.onload = () => {
        let body;
        try {
          body = JSON.parse(x.responseText);
        } catch {
          body = { message: x.statusText || "status " + x.status };
        }
        resolve({ ok: x.status >= 200 && x.status < 300, status: x.status, body });
      };
      x.onerror = () => resolve({ ok: false, status: 0, body: { message: "The dashboard at " + dashboard + " did not answer: is railswitch-dashboard running?" } });
      x.send(form);
    });
  }

  root.rsDash = { api, PROTOCOL, settings, call, hello, upload };
})(globalThis);
