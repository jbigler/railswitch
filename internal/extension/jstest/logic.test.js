// Tests of the extension's page-free logic (files/logic.js), run by make
// check with node:test: no packages, no browser.
import { test } from "node:test";
import assert from "node:assert/strict";
import "../files/logic.js";

const L = globalThis.rsLogic;

test("clean: control characters become spaces, lines only where allowed, cut on a character", () => {
  assert.equal(L.clean("a\r\nb\u001b[2Jc\td", 100, true), "a\nb [2Jc\td");
  assert.equal(L.clean("a\nb\tc", 100, false), "a b c");
  assert.equal(L.clean("ééé", 5, false), "éé");
  assert.equal(L.cutBytes("a😀b", 3), "a", "never half a surrogate pair");
});

test("trimHTML: says where it cut, within the limit", () => {
  const html = "<div>" + "x".repeat(20000) + "</div>";
  const t = L.trimHTML(html, L.limits.html);
  assert.ok(L.bytes(t) <= L.limits.html);
  assert.ok(t.endsWith("<!-- railswitch: cut here -->"));
  assert.equal(L.trimHTML("<p>hi</p>", 100), "<p>hi</p>");
});

test("smallestHolding: the nearest box that holds the area, else the outermost", () => {
  const area = { x: 10, y: 10, w: 50, h: 20 };
  const chain = [
    { el: "span", box: { x: 12, y: 12, w: 10, h: 10 } },
    { el: "div", box: { x: 0, y: 0, w: 100, h: 40 } },
    { el: "body", box: { x: 0, y: 0, w: 1000, h: 1000 } },
  ];
  assert.equal(L.smallestHolding(chain, area).el, "div");
  assert.equal(L.smallestHolding(chain.slice(0, 1), area).el, "span");
});

test("drag or click", () => {
  assert.equal(L.isDrag(0, 0, 3, 4), false);
  assert.equal(L.isDrag(0, 0, 10, 0), true);
  assert.deepEqual(L.dragBox(30, 40, 10, 5), { x: 10, y: 5, w: 20, h: 35 });
});

test("cropBox: device pixels, clamped to the image", () => {
  assert.deepEqual(L.cropBox({ x: 10, y: 10, w: 20, h: 5 }, 2, 1000, 1000), { x: 20, y: 20, w: 40, h: 10 });
  assert.deepEqual(L.cropBox({ x: -5, y: 990, w: 20, h: 50 }, 1, 1000, 1000), { x: 0, y: 990, w: 15, h: 10 });
  assert.equal(L.cropBox({ x: 2000, y: 0, w: 5, h: 5 }, 1, 1000, 1000), null);
  assert.equal(L.fitScale(16000, 100, 8000), 0.5);
  assert.equal(L.fitScale(100, 100, 8000), 1);
});

test("protocolCheck: each side refuses only below the other's minimum (D258)", () => {
  assert.equal(L.protocolCheck({ protocol: 1, min_extension_protocol: 1 }, 1, 1), "");
  assert.equal(L.protocolCheck({ protocol: 3, min_extension_protocol: 1 }, 1, 1), "", "a newer dashboard that still serves us");
  assert.equal(L.protocolCheck({ protocol: 2, min_extension_protocol: 2 }, 1, 1), "extension");
  assert.equal(L.protocolCheck({ protocol: 1, min_extension_protocol: 1 }, 2, 2), "railswitch");
  assert.equal(L.protocolCheck({}, 1, 1), "railswitch");
});

test("request: the shape agent request reads", () => {
  const r = L.request("  Fix\r\nthis  ", [{ kind: "element", note: "n\u0007", url: "http://a.b.localhost/", viewport: { w: 1, h: 1, dpr: 1 }, box: { x: 0, y: 0, w: 1, h: 1 }, html: "", comments: [], styles: {}, screenshot: "data:image/png;base64,AA==" }]);
  assert.equal(r.v, 1);
  assert.equal(r.text, "Fix\nthis");
  assert.equal(r.annotations[0].note, "n ");
  assert.equal(r.annotations[0].context, "");
  assert.deepEqual(Object.keys(r.annotations[0]).sort(), ["box", "comments", "context", "html", "kind", "note", "screenshot", "styles", "url", "viewport"]);
});

// The same request the Go test hands attachments.Parse
// (internal/extension/extension_test.go): what the extension sends is what
// agent request takes.
test("request: matches the fixture agent request accepts", async () => {
  const { readFile } = await import("node:fs/promises");
  const dir = new URL("../testdata/", import.meta.url);
  const input = JSON.parse(await readFile(new URL("input.json", dir), "utf8"));
  const want = JSON.parse(await readFile(new URL("request.json", dir), "utf8"));
  const got = L.request(input.text, input.annotations);
  assert.deepEqual(JSON.parse(JSON.stringify(got)), want);
  assert.equal(L.tooBig(got), false);
});

test("styleKeys: the ones agent request takes", async () => {
  const { readFile } = await import("node:fs/promises");
  const go = await readFile(new URL("../../attachments/attachments.go", import.meta.url), "utf8");
  const line = go.split("\n").find((l) => l.startsWith("var StyleKeys = "));
  assert.deepEqual(L.styleKeys, JSON.parse("[" + line.slice(line.indexOf("{") + 1, line.lastIndexOf("}")) + "]"));
});
