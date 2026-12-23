// The extension's page-free logic (docs/extension.md), a classic script:
// the content script's helpers, and what internal/extension/jstest tests
// with node:test. It sets globalThis.rsLogic.
(function (root) {
  "use strict";

  // Limits the dashboard's agent request checks (internal/attachments).
  const limits = {
    text: 3 << 10,
    note: 1 << 10,
    html: 16 << 10,
    comments: 20,
    comment: 512,
    style: 256,
    annotations: 10,
    png: 2 << 20,
    jpeg: 1 << 20,
    pixels: 8000,
    stdin: 32 << 20, // the whole request, as agent request reads it
    // a recorded request's (D265, internal/attachments/recording.go)
    url: 2 << 10,
    label: 256,
    actionHTML: 2 << 10,
    actions: 500,
    durationMS: 5 * 60 * 1000, // the recorder stops here; the host takes 10 s more
    video: 150 << 20,
    videoStop: 140 << 20, // the recorder stops here, below the host's limit
    minVideo: 1 << 10,
  };

  // RECORD_PROTOCOL is the dashboard protocol that takes recordings.
  const RECORD_PROTOCOL = 2;

  const styleKeys = ["display", "position", "width", "height", "margin", "padding", "color", "background-color", "font-family", "font-size", "font-weight", "line-height", "border", "gap"];

  const enc = new TextEncoder();
  function bytes(s) {
    return enc.encode(s).length;
  }

  // clean is s with every control character but, when lines, a line break
  // or a tab replaced by a space (CRLFs as line breaks), cut to max bytes.
  function clean(s, max, lines) {
    s = String(s ?? "").replace(/\r\n?/g, "\n");
    s = s.replace(/[\u0000-\u001f\u007f-\u009f]/g, (c) => (lines && (c === "\n" || c === "\t") ? c : " "));
    return cutBytes(s, max);
  }

  // cutBytes is s cut to at most max UTF-8 bytes, on a character.
  function cutBytes(s, max) {
    if (bytes(s) <= max) return s;
    let lo = 0;
    let hi = s.length;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (bytes(s.slice(0, mid)) <= max) lo = mid;
      else hi = mid - 1;
    }
    // never end inside a surrogate pair
    const c = s.charCodeAt(lo - 1);
    if (c >= 0xd800 && c <= 0xdbff) lo--;
    return s.slice(0, lo);
  }

  // trimHTML is outerHTML cut to max bytes, saying so where it was cut.
  function trimHTML(html, max) {
    const mark = "\n<!-- railswitch: cut here -->";
    html = clean(html, Infinity, true);
    if (bytes(html) <= max) return html;
    return cutBytes(html, max - bytes(mark)) + mark;
  }

  // contains reports whether box a holds box b (x, y, w, h).
  function contains(a, b) {
    return a.x <= b.x + 0.5 && a.y <= b.y + 0.5 && a.x + a.w >= b.x + b.w - 0.5 && a.y + a.h >= b.y + b.h - 0.5;
  }

  // dragBox is the box between two points.
  function dragBox(x1, y1, x2, y2) {
    return { x: Math.min(x1, x2), y: Math.min(y1, y2), w: Math.abs(x2 - x1), h: Math.abs(y2 - y1) };
  }

  // isDrag: the pointer moved far enough to mean an area, not a click.
  function isDrag(x1, y1, x2, y2) {
    return Math.abs(x2 - x1) > 6 || Math.abs(y2 - y1) > 6;
  }

  // smallestHolding is the first of chain (an element and its ancestors,
  // nearest first, each with its box) whose box holds box; the last when
  // none does.
  function smallestHolding(chain, box) {
    for (const c of chain) if (contains(c.box, box)) return c;
    return chain[chain.length - 1];
  }

  // cropBox is box (CSS px) in a screenshot's pixels at ratio dpr, clamped
  // to the image; null when nothing is left.
  function cropBox(box, dpr, imgW, imgH) {
    const x = Math.max(0, Math.floor(box.x * dpr));
    const y = Math.max(0, Math.floor(box.y * dpr));
    const r = Math.min(imgW, Math.ceil((box.x + box.w) * dpr));
    const b = Math.min(imgH, Math.ceil((box.y + box.h) * dpr));
    if (r - x < 1 || b - y < 1) return null;
    return { x, y, w: r - x, h: b - y };
  }

  // fitScale is the scale that brings w × h within max pixels a side.
  function fitScale(w, h, max) {
    return Math.min(1, max / Math.max(w, h));
  }

  // protocolCheck: the dashboard speaks a protocol this extension (protocol
  // mine, accepting dashboards from minDashboard) can use, and accepts it.
  // "": fine; else what to update.
  function protocolCheck(hello, mine, minDashboard) {
    if (typeof hello.protocol !== "number" || hello.protocol < minDashboard) return "railswitch";
    if (typeof hello.min_extension_protocol === "number" && mine < hello.min_extension_protocol) return "extension";
    return "";
  }

  // label is an element's tag, with its id or first two classes.
  function label(el) {
    let s = String(el.tagName || "").toLowerCase();
    if (el.id) s += "#" + el.id;
    else if (typeof el.className === "string" && el.className.trim()) s += "." + el.className.trim().split(/\s+/).slice(0, 2).join(".");
    return clean(s, 80, false);
  }

  // comments are the HTML comments before el and before each of its
  // ancestors, nearest first: a Rails view's comments name its template.
  function comments(el) {
    const out = [];
    for (let n = el; n && n.nodeType !== 9 && out.length < limits.comments; n = n.parentNode) {
      for (let s = n.previousSibling; s && out.length < limits.comments; s = s.previousSibling) {
        if (s.nodeType === 8) out.push(clean(String(s.data).trim(), limits.comment, true));
      }
    }
    return out;
  }

  // fieldName is how a form field is named in the action log: its name,
  // label, aria-label, placeholder or id. Never its value.
  function fieldName(el, labelText) {
    for (const s of [el.name, labelText, el.getAttribute?.("aria-label"), el.placeholder, el.id]) {
      const c = clean(s, limits.label, false).trim();
      if (c) return c;
    }
    return String(el.tagName || "field").toLowerCase();
  }

  // hostOf is a URL's host name, "" when it has none.
  function hostOf(u) {
    try {
      return new URL(u).hostname.toLowerCase();
    } catch {
      return "";
    }
  }

  // sendPath is the /ext/ path that sends a request ("requests") or a
  // recording ("recordings") made on host's app: to its worktree, or, with
  // to "orchestrator", to its project's orchestrator (D282).
  function sendPath(what, host, to) {
    return "/ext/" + what + "?host=" + encodeURIComponent(host) + (to ? "&to=" + encodeURIComponent(to) : "");
  }

  // canRecord: the dashboard (its hello) takes recordings.
  function canRecord(hello) {
    return typeof hello.protocol === "number" && hello.protocol >= RECORD_PROTOCOL;
  }

  // nextSnapshot is when the next snapshot may be taken: at want, but no
  // sooner than min ms after the last one.
  function nextSnapshot(last, min, want) {
    return Math.max(want, last + min);
  }

  // videoSize is the recording's size for a first snapshot of w × h:
  // at most maxW wide, even sides (VP8 wants them).
  function videoSize(w, h, maxW) {
    const s = Math.min(1, maxW / w);
    const even = (n) => Math.max(2, Math.round((n * s) / 2) * 2);
    return { w: even(w), h: even(h) };
  }

  // fit is where an image of w × h sits in a canvas of cw × ch: as large
  // as fits, centred.
  function fit(w, h, cw, ch) {
    const s = Math.min(cw / w, ch / h);
    const dw = Math.round(w * s);
    const dh = Math.round(h * s);
    return { x: Math.round((cw - dw) / 2), y: Math.round((ch - dh) / 2), w: dw, h: dh };
  }

  // noValues is outerHTML without what a form field holds: input value
  // attributes (a CSRF token, a pre-filled field) and textarea text. A
  // browser's outerHTML quotes every attribute with ".
  function noValues(html) {
    return String(html)
      .replace(/(<input\b[^>]*?)\s+value="[^"]*"/gi, "$1")
      .replace(/(<textarea\b[^>]*>)[\s\S]*?(<\/textarea>)/gi, "$1$2");
  }

  // action is a logged action as the host takes it, or null when it is
  // on another host or has nothing to say. t is ms since the start.
  function action(a, t, host) {
    const url = clean(a.url, limits.url, false);
    if (hostOf(url) !== host) return null;
    const out = { t_ms: Math.max(0, Math.round(t)), kind: a.kind, url };
    const num = (n) => (Number.isFinite(n) ? Math.round(n * 10) / 10 : 0);
    switch (a.kind) {
      case "click":
        if (!a.box) return null;
        out.box = { x: num(a.box.x), y: num(a.box.y), w: num(a.box.w), h: num(a.box.h) };
        out.label = clean(a.label, limits.label, false);
        out.text = clean(a.text, limits.label, false).trim();
        out.html = trimHTML(noValues(a.html || ""), limits.actionHTML);
        out.comments = (a.comments || []).slice(0, limits.comments).map((c) => clean(c, limits.comment, true));
        break;
      case "scroll":
        out.y = num(a.y);
        break;
      case "focus":
        out.field = clean(a.field, limits.label, false).trim();
        if (!out.field) return null;
        break;
      case "navigate":
        break;
      default:
        return null;
    }
    return out;
  }

  // recording is the JSON line agent request --recording reads before
  // the video: actions in time order, none past the end, at most the
  // limit (navigations kept first when over).
  function recording({ text, url, durationMS, videoBytes, viewport, actions }) {
    const dur = Math.max(0, Math.min(Math.round(durationMS), limits.durationMS + 10000));
    let acts = actions.filter((a) => a.t_ms <= dur + 1000).sort((a, b) => a.t_ms - b.t_ms);
    if (acts.length > limits.actions) {
      const keep = new Set(acts.filter((a) => a.kind === "navigate").slice(0, limits.actions));
      for (const a of acts) if (keep.size < limits.actions && a.kind === "click") keep.add(a);
      for (const a of acts) if (keep.size < limits.actions) keep.add(a);
      acts = acts.filter((a) => keep.has(a));
    }
    const vp = viewport && viewport.w > 0 && viewport.h > 0 ? viewport : { w: 1280, h: 720, dpr: 1 };
    return {
      v: 1,
      text: clean(text, limits.text, true).trim(),
      url: clean(url, limits.url, false),
      duration_ms: dur,
      video_bytes: videoBytes,
      viewport: { w: vp.w, h: vp.h, dpr: vp.dpr > 0 ? vp.dpr : 1 },
      actions: acts,
    };
  }

  // clock is ms as m:ss.
  function clock(ms) {
    const s = Math.max(0, Math.floor(ms / 1000));
    return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0");
  }

  // request is the JSON agent request reads.
  function request(text, annotations) {
    return {
      v: 1,
      text: clean(text, limits.text, true).trim(),
      annotations: annotations.map((a) => ({
        kind: a.kind,
        note: clean(a.note, limits.note, true),
        url: a.url,
        viewport: a.viewport,
        box: a.box,
        html: a.html,
        comments: a.comments,
        styles: a.styles,
        screenshot: a.screenshot,
        context: a.context || "",
      })),
    };
  }

  // tooBig: the request's JSON is over what the dashboard takes.
  function tooBig(req) {
    return bytes(JSON.stringify(req)) > limits.stdin;
  }

  root.rsLogic = {
    limits, styleKeys, bytes, clean, cutBytes, trimHTML, contains, dragBox, isDrag, smallestHolding, cropBox, fitScale, protocolCheck, request, tooBig,
    label, comments, fieldName, noValues, hostOf, sendPath, canRecord, nextSnapshot, videoSize, fit, action, recording, clock,
  };
})(globalThis);
