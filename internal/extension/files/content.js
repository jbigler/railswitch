// The annotation layer (docs/extension.md): injected into a worktree's app
// page when the user clicks the extension's button (activeTab), after
// logic.js. Everything it draws lives in a closed shadow root, styled
// through the CSSOM so the page's CSP doesn't apply, and nothing reads the
// page until the user annotates.
(() => {
  "use strict";
  if (globalThis.__railswitchAnnotate) return; // injected again: the "start" message shows it
  globalThis.__railswitchAnnotate = true;

  const api = globalThis.browser ?? globalThis.chrome;
  const L = globalThis.rsLogic;
  // The panel follows the system's light or dark setting.
  const dark = { bg: "#16181d", bg2: "#22252c", line: "#3a3f4b", text: "#e8e8ea", muted: "#9aa0aa", accent: "#4f8cff", mark: "#ff4d6d", ok: "#3ecf8e", warn: "#f5b942", shadow: "rgba(0,0,0,.45)" };
  const light = { bg: "#ffffff", bg2: "#f2f3f5", line: "#d3d6dc", text: "#1d1f24", muted: "#5f6570", accent: "#2f6fe4", mark: "#e0294c", ok: "#14915a", warn: "#b77a00", shadow: "rgba(0,0,0,.18)" };
  const scheme = matchMedia("(prefers-color-scheme: dark)");
  const colors = { ...(scheme.matches ? dark : light) };

  let worktree = null;
  let orchestrator = null; // the project's: {name, state}; null: none
  let version = ""; // the dashboard's railswitch
  let annotating = false;
  let items = []; // {kind, el, rel: area box relative to el, note, data}
  let down = null; // pointer down: {x, y}
  let busy = false;

  function h(tag, style, props) {
    const e = document.createElement(tag);
    if (style) Object.assign(e.style, style);
    if (props) Object.assign(e, props);
    return e;
  }

  // The host covers the viewport; only the layer takes the pointer, and
  // only while annotating.
  const host = h("railswitch-annotate", { position: "fixed", inset: "0", zIndex: "2147483647", pointerEvents: "none", display: "none" });
  const root = host.attachShadow({ mode: "closed" });
  const font = { fontFamily: "system-ui, -apple-system, Segoe UI, sans-serif", fontSize: "13px", lineHeight: "1.4", color: colors.text };
  const layer = h("div", { position: "fixed", inset: "0", cursor: "crosshair", pointerEvents: "none" });
  const hover = h("div", { position: "fixed", border: "2px solid " + colors.accent, background: "rgba(79,140,255,.12)", pointerEvents: "none", display: "none", borderRadius: "2px" });
  const drag = h("div", { position: "fixed", border: "2px dashed " + colors.mark, background: "rgba(255,77,109,.10)", pointerEvents: "none", display: "none" });
  const marks = h("div", { position: "fixed", inset: "0", pointerEvents: "none" });
  const panel = h("div", {
    ...font, position: "fixed", right: "16px", bottom: "16px", width: "360px", maxHeight: "70vh", overflow: "auto",
    background: colors.bg, border: "1px solid " + colors.line, borderRadius: "10px", boxShadow: "0 8px 30px " + colors.shadow, padding: "12px", pointerEvents: "auto",
  });
  root.append(layer, marks, hover, drag, panel);

  // Keys typed in the panel stay in it: the page's shortcuts never see them.
  for (const t of ["keydown", "keyup", "keypress"]) panel.addEventListener(t, (e) => e.stopPropagation());

  const title = h("div", { fontWeight: "700", marginBottom: "2px" });
  const sub = h("div", { color: colors.muted, fontSize: "12px", marginBottom: "10px" });
  const modeBtn = button("Annotate", () => setMode(!annotating));
  const list = h("div", { display: "flex", flexDirection: "column", gap: "8px", margin: "10px 0" });
  const text = h("textarea", { ...font, width: "100%", boxSizing: "border-box", minHeight: "70px", resize: "vertical", background: colors.bg2, border: "1px solid " + colors.line, borderRadius: "6px", padding: "6px" }, { placeholder: "What should change? Refer to annotations by number: make 1 match 2." });
  // Send to (D282): shown when the project has an orchestrator.
  const toPick = h("select", { ...font, background: colors.bg2, border: "1px solid " + colors.line, borderRadius: "6px", padding: "3px 6px" });
  toPick.append(h("option", null, { value: "", textContent: "this worktree's agent" }), h("option", null, { value: "orchestrator", textContent: "the orchestrator" }));
  const toRow = h("label", { display: "none", gap: "6px", alignItems: "center", marginTop: "8px" });
  toRow.append(document.createTextNode("Send to"), toPick);
  const status = h("div", { fontSize: "12px", color: colors.muted, minHeight: "1.4em", margin: "8px 0 0", overflowWrap: "anywhere" });
  const sendBtn = button("Send", send, true);
  const clearBtn = button("Clear", clearAll);
  const closeBtn = button("Close", close);
  const row = h("div", { display: "flex", gap: "6px", flexWrap: "wrap", marginTop: "8px" });
  row.append(sendBtn, clearBtn, closeBtn);
  const help = h("div", { color: colors.muted, fontSize: "12px" }, { textContent: "Click an element, or drag over an area. Esc stops annotating; your annotations stay." });
  panel.append(title, sub, modeBtn, help, list, text, toRow, row, status);

  function button(label, fn, main) {
    const b = h("button", {
      ...font, cursor: "pointer", padding: "4px 12px", borderRadius: "6px", border: "1px solid " + (main ? colors.accent : colors.line),
      background: main ? colors.accent : colors.bg2, color: main ? "#fff" : colors.text, fontWeight: "600",
    }, { type: "button", textContent: label });
    b.addEventListener("click", (e) => {
      e.stopPropagation();
      fn();
    });
    return b;
  }

  function say(msg, color) {
    status.textContent = msg;
    status.style.color = color || colors.muted;
  }

  function setMode(on) {
    annotating = on;
    layer.style.pointerEvents = on ? "auto" : "none";
    modeBtn.textContent = on ? "Stop annotating (Esc)" : "Annotate";
    hover.style.display = "none";
    drag.style.display = "none";
  }

  function show() {
    host.style.display = "block";
    if (!host.isConnected) document.documentElement.append(host);
    const a = worktree.agent;
    title.textContent = "railswitch · " + worktree.slug;
    sub.textContent = worktree.prefix + " · " + (a ? "agent " + a.name + ": " + a.state : "no agent") + (version ? " · railswitch " + version : "");
    toRow.style.display = orchestrator ? "flex" : "none";
    toPick.value = "";
    setMode(true);
    draw();
  }

  function close() {
    setMode(false);
    host.style.display = "none";
  }

  function clearAll() {
    items = [];
    text.value = "";
    say("");
    draw();
  }

  // under is the page's element at x, y, not ours.
  function under(x, y) {
    return document.elementsFromPoint(x, y).find((e) => e !== host && e !== document.documentElement) || document.body;
  }

  function boxOf(el) {
    const r = el.getBoundingClientRect();
    return { x: r.x, y: r.y, w: r.width, h: r.height };
  }

  function place(div, b) {
    Object.assign(div.style, { left: b.x + "px", top: b.y + "px", width: b.w + "px", height: b.h + "px", display: "block" });
  }

  layer.addEventListener("pointerdown", (e) => {
    if (busy) return;
    e.preventDefault();
    e.stopPropagation();
    down = { x: e.clientX, y: e.clientY };
    layer.setPointerCapture(e.pointerId);
  });
  layer.addEventListener("pointermove", (e) => {
    if (down && L.isDrag(down.x, down.y, e.clientX, e.clientY)) {
      hover.style.display = "none";
      place(drag, L.dragBox(down.x, down.y, e.clientX, e.clientY));
      return;
    }
    if (!down) place(hover, boxOf(under(e.clientX, e.clientY)));
  });
  layer.addEventListener("pointerup", (e) => {
    if (!down) return;
    e.preventDefault();
    e.stopPropagation();
    const start = down;
    down = null;
    drag.style.display = "none";
    hover.style.display = "none";
    if (items.length >= L.limits.annotations) return say("A request holds at most " + L.limits.annotations + " annotations.", colors.warn);
    if (L.isDrag(start.x, start.y, e.clientX, e.clientY)) {
      const area = L.dragBox(start.x, start.y, e.clientX, e.clientY);
      const chain = [];
      for (let el = under(area.x + area.w / 2, area.y + area.h / 2); el; el = el.parentElement) chain.push({ el, box: boxOf(el) });
      const holder = L.smallestHolding(chain, area);
      annotate("area", holder.el, area);
    } else {
      const el = under(e.clientX, e.clientY);
      annotate("element", el, boxOf(el));
    }
  });
  // the layer eats clicks so the page never gets one
  layer.addEventListener("click", (e) => {
    e.preventDefault();
    e.stopPropagation();
  });

  window.addEventListener(
    "keydown",
    (e) => {
      if (e.key === "Escape" && annotating) {
        e.stopPropagation();
        setMode(false);
      }
    },
    true,
  );
  window.addEventListener("scroll", () => draw(), { passive: true, capture: true });
  window.addEventListener("resize", () => draw());

  // comments are the HTML comments before el and before each of its
  // ancestors, nearest first: where a framework names the template.
  function styles(el) {
    const cs = getComputedStyle(el);
    const out = {};
    for (const k of L.styleKeys) {
      const v = cs.getPropertyValue(k);
      if (v) out[k] = L.clean(v, L.limits.style, false);
    }
    return out;
  }

  async function annotate(kind, el, box) {
    busy = true;
    say("Taking the screenshot…");
    try {
      const shots = await screenshots(box);
      const eb = boxOf(el);
      items.push({
        kind, el, note: "", label: L.label(el),
        rel: { x: box.x - eb.x, y: box.y - eb.y, w: box.w, h: box.h },
        data: {
          kind,
          url: location.href,
          viewport: { w: innerWidth, h: innerHeight, dpr: devicePixelRatio || 1 },
          box,
          html: L.trimHTML(el.outerHTML, L.limits.html),
          comments: L.comments(el),
          styles: styles(el),
          screenshot: shots.element,
          context: shots.context,
        },
      });
      say("");
    } catch (e) {
      say("The screenshot failed: " + e.message, colors.mark);
    } finally {
      busy = false;
      draw();
    }
  }

  function frame() {
    return new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  }

  // screenshots: the element's PNG and the viewport's JPEG with it
  // outlined, taken with our layer hidden.
  async function screenshots(box) {
    host.style.visibility = "hidden";
    await frame();
    let res;
    try {
      res = await api.runtime.sendMessage({ type: "capture" });
    } finally {
      host.style.visibility = "visible";
    }
    if (!res || res.error) throw new Error((res && res.error) || "no screenshot");
    const img = await new Promise((ok, fail) => {
      const i = new Image();
      i.onload = () => ok(i);
      i.onerror = () => fail(new Error("the screenshot did not load"));
      i.src = res.url;
    });
    const ratio = img.naturalWidth / innerWidth;
    const crop = L.cropBox(box, ratio, img.naturalWidth, img.naturalHeight) || { x: 0, y: 0, w: 1, h: 1 };
    const element = await encode(img, crop, null, "image/png", L.limits.png);
    const outline = { x: box.x * ratio, y: box.y * ratio, w: box.w * ratio, h: box.h * ratio };
    const context = await encode(img, { x: 0, y: 0, w: img.naturalWidth, h: img.naturalHeight }, outline, "image/jpeg", L.limits.jpeg, 1600);
    return { element, context };
  }

  // encode draws src's crop (with outline, when given, in the image's
  // pixels) scaled to fit, as a data URL of type within max bytes.
  async function encode(img, crop, outline, type, max, side = L.limits.pixels) {
    let scale = L.fitScale(crop.w, crop.h, side);
    for (let i = 0; i < 8; i++) {
      const c = document.createElement("canvas");
      c.width = Math.max(1, Math.round(crop.w * scale));
      c.height = Math.max(1, Math.round(crop.h * scale));
      const g = c.getContext("2d");
      g.drawImage(img, crop.x, crop.y, crop.w, crop.h, 0, 0, c.width, c.height);
      if (outline) {
        g.strokeStyle = colors.mark;
        g.lineWidth = Math.max(3, 3 * scale);
        g.strokeRect((outline.x - crop.x) * scale, (outline.y - crop.y) * scale, outline.w * scale, outline.h * scale);
      }
      const url = c.toDataURL(type, 0.8);
      if ((url.length - url.indexOf(",") - 1) * 0.75 <= max) return url;
      scale *= 0.7;
    }
    throw new Error("the screenshot is too large");
  }

  // draw puts a numbered mark on each annotation and lists them.
  function draw() {
    marks.replaceChildren();
    list.replaceChildren();
    items.forEach((it, i) => {
      const n = i + 1;
      if (it.el.isConnected) {
        const eb = boxOf(it.el);
        const b = it.kind === "area" ? { x: eb.x + it.rel.x, y: eb.y + it.rel.y, w: it.rel.w, h: it.rel.h } : eb;
        const m = h("div", { position: "fixed", border: "2px " + (it.kind === "area" ? "dashed " : "solid ") + colors.mark, pointerEvents: "none", borderRadius: "2px" });
        place(m, b);
        const badge = h("div", { ...font, position: "absolute", left: "-2px", top: "-22px", background: colors.mark, color: "#fff", fontWeight: "700", fontSize: "12px", padding: "0 6px", borderRadius: "9px" }, { textContent: String(n) });
        m.append(badge);
        marks.append(m);
      }
      const r = h("div", { display: "flex", gap: "6px", alignItems: "center" });
      const num = h("span", { background: colors.mark, color: "#fff", fontWeight: "700", fontSize: "12px", padding: "0 6px", borderRadius: "9px", flex: "none" }, { textContent: String(n) });
      const note = h("input", { ...font, flex: "1", minWidth: "0", background: colors.bg2, border: "1px solid " + colors.line, borderRadius: "6px", padding: "3px 6px" }, { value: it.note, placeholder: (it.kind === "area" ? "area in " : "") + it.label + ": a note (optional)" });
      note.addEventListener("input", () => (it.note = note.value));
      const rm = button("×", () => {
        items.splice(i, 1);
        draw();
      });
      rm.title = "Remove annotation " + n;
      r.append(num, note, rm);
      list.append(r);
    });
  }

  async function send() {
    if (busy) return;
    const words = text.value.trim();
    if (!items.length) return say("Annotate something first: click an element or drag over an area.", colors.warn);
    if (!words) return say("Write what should change.", colors.warn);
    if (L.bytes(words) > L.limits.text) return say("The text is over 3 KB: shorten it.", colors.warn);
    const to = toPick.value;
    busy = true;
    sendBtn.disabled = true;
    say("Sending…");
    try {
      const req = L.request(words, items.map((it) => ({ ...it.data, note: it.note })));
      if (L.tooBig(req)) return say("The screenshots come to over 32 MB: remove an annotation or two, or annotate smaller parts.", colors.warn);
      const res = await api.runtime.sendMessage({ type: "send", to, request: req });
      if (!res || !res.ok) return say("Not sent: " + ((res && res.body && res.body.message) || "no answer"), colors.mark);
      const b = res.body;
      items = [];
      text.value = "";
      draw();
      status.replaceChildren();
      const who = to ? "the orchestrator" : "the agent";
      const when = to && orchestrator.state === "stopped" ? "it gets it once you open its page, which starts it" : "it gets it when it is idle";
      status.append(document.createTextNode((b.status === "sent" ? "Sent to " + who : "Added to " + who + "'s queue: " + when) + " (request " + b.id + "). "));
      // The extension opens it: a link from this page is another site's,
      // and the dashboard's SameSite=Strict cookie wouldn't go with it.
      const a = h("a", { color: colors.accent, cursor: "pointer", textDecoration: "underline" }, { href: b.requests, textContent: to ? "Orchestrator" : "Requests" });
      a.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        api.runtime.sendMessage({ type: "open", url: b.requests });
      });
      status.append(a);
      status.style.color = colors.ok;
      setMode(false);
    } finally {
      busy = false;
      sendBtn.disabled = false;
    }
  }

  api.runtime.onMessage.addListener((msg) => {
    if (msg.type === "start") {
      worktree = msg.worktree;
      orchestrator = msg.orchestrator || null;
      version = msg.version || "";
      show();
    }
  });
})();
