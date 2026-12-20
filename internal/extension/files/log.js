// The action log's page side (docs/recordings.md, D264): put into the
// recorded tab's worktree app pages while a recording runs. It reports
// clicks, where scrolling stopped and the form field moved to, by name
// only: never a key press or a field's value. A classic script, after
// logic.js.
(function () {
  "use strict";
  if (globalThis.rsLogRunning) return;
  globalThis.rsLogRunning = true;

  const api = globalThis.browser ?? globalThis.chrome;
  const L = globalThis.rsLogic;

  function send(a) {
    try {
      api.runtime.sendMessage({ type: "rec-action", action: { ...a, url: location.href } }).catch(() => {});
    } catch {
      stop(); // the extension was reloaded
    }
  }

  function onClick(e) {
    const el = e.target instanceof Element ? e.target : e.target.parentElement;
    if (!el) return;
    const r = el.getBoundingClientRect();
    send({
      kind: "click",
      box: { x: r.x, y: r.y, w: r.width, h: r.height },
      label: L.label(el),
      // what it shows; a field's text is what it holds, so none
      text: el.closest("input, textarea, select") ? "" : (el.innerText || "").slice(0, 1000),
      html: L.trimHTML(el.outerHTML, L.limits.actionHTML),
      comments: L.comments(el),
    });
  }

  let scrollTimer;
  function onScroll() {
    clearTimeout(scrollTimer);
    scrollTimer = setTimeout(() => send({ kind: "scroll", y: scrollY }), 400);
  }

  function onFocus(e) {
    const el = e.target;
    if (!(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement)) return;
    const lbl = el.labels && el.labels[0] ? el.labels[0].textContent : "";
    send({ kind: "focus", field: L.fieldName(el, lbl) });
  }

  function stop() {
    removeEventListener("click", onClick, true);
    removeEventListener("scroll", onScroll, true);
    removeEventListener("focusin", onFocus, true);
    globalThis.rsLogRunning = false;
  }

  addEventListener("click", onClick, true);
  addEventListener("scroll", onScroll, true);
  addEventListener("focusin", onFocus, true);
  api.runtime.onMessage.addListener((msg) => {
    if (msg.type === "rec-stop") stop();
  });
  send({ kind: "page", viewport: { w: innerWidth, h: innerHeight, dpr: devicePixelRatio || 1 } });
})();
