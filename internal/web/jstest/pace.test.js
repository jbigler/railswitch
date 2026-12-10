// Tests for the Virtual Office's frame pacing (static/office/pace.js).
import { test } from "node:test";
import assert from "node:assert/strict";
import { frameCap, frameDue } from "../static/office/pace.js";

// rate is the frames a second drawn over 10 s of a display at hz, with
// each frame offered up to jitter ms late.
function rate(hz, fps, jitter = 0) {
  let last = -Infinity;
  let n = 0;
  for (let i = 0; i < hz * 10; i++) {
    const now = (i * 1000) / hz + (i % 3 === 1 ? jitter : 0);
    if (frameDue(now, last, fps)) {
      last = now;
      n++;
    }
  }
  return n / 10;
}

test("frameCap: 10 unfocused, 30 in low power, else 60", () => {
  assert.equal(frameCap(false, false), 10);
  assert.equal(frameCap(false, true), 10);
  assert.equal(frameCap(true, true), 30);
  assert.equal(frameCap(true, false), 60);
});

test("frameDue: a cap at the display's rate draws every frame", () => {
  assert.equal(rate(60, 60), 60);
  assert.equal(rate(60, 60, 2), 60);
});

test("frameDue: a 30 cap on 60 Hz draws every other frame, jitter or not", () => {
  assert.equal(rate(60, 30), 30);
  assert.equal(rate(60, 30, 3), 30);
});

test("frameDue: a fast display is held near the cap", () => {
  const r = rate(144, 60);
  assert.ok(r >= 48 && r <= 72, `144 Hz under 60: ${r}`);
  assert.equal(rate(120, 60), 60);
});

test("frameDue: unfocused draws about 10 a second", () => {
  const r = rate(60, 10);
  assert.ok(r >= 10 && r <= 15, `60 Hz under 10: ${r}`);
});

test("frameDue: the first frame always draws", () => {
  assert.equal(frameDue(0, -Infinity, 10), true);
});
