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
  };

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

  root.rsLogic = { limits, styleKeys, bytes, clean, cutBytes, trimHTML, contains, dragBox, isDrag, smallestHolding, cropBox, fitScale, protocolCheck, request, tooBig };
})(globalThis);
