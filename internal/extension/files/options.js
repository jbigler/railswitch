// The extension's settings: the dashboard's address and its extension
// token (D257), kept in the extension's local storage.
"use strict";
const api = globalThis.browser ?? globalThis.chrome;
const $ = (id) => document.getElementById(id);

api.storage.local.get(["dashboard", "token"]).then((s) => {
  $("dashboard").value = s.dashboard || "http://railswitch.localhost:7700";
  $("token").value = s.token || "";
});

function say(msg, ok) {
  $("status").textContent = msg;
  $("status").className = ok ? "ok" : "bad";
}

$("f").addEventListener("submit", async (e) => {
  e.preventDefault();
  let dashboard;
  try {
    const u = new URL($("dashboard").value.trim());
    if (u.protocol !== "http:") throw new Error();
    dashboard = u.origin;
  } catch {
    return say("The dashboard's address is http://railswitch.localhost:7700 unless you changed it.", false);
  }
  const token = $("token").value.trim();
  if (!/^[0-9a-f]{64}$/.test(token)) return say("That is not a token: copy it from the dashboard's Machine page.", false);
  await api.storage.local.set({ dashboard, token });
  // Firefox grants host access only when asked. A pattern names no port
  // (Firefox refuses one; none means any). Refused, the dashboard's CORS
  // answer may still do: the test below says.
  if (api.permissions && api.permissions.request) {
    const u = new URL(dashboard);
    await api.permissions.request({ origins: [u.protocol + "//" + u.hostname + "/*"] }).catch(() => false);
  }
  try {
    const r = await fetch(dashboard + "/ext/hello?host=", { credentials: "omit", headers: { Authorization: "Bearer " + token, "X-Railswitch-Extension-Protocol": "1" } });
    const b = await r.json().catch(() => ({}));
    if (!r.ok) return say("Saved, but the dashboard refused: " + (b.message || r.statusText), false);
    say("Saved. The dashboard answers: railswitch " + (b.version || "?") + ", protocol " + b.protocol + ". Open a worktree's app and click the railswitch button.", true);
  } catch (err) {
    say("Saved, but the dashboard did not answer at " + dashboard + ": is it running? (" + err.message + ")", false);
  }
});
