// The Virtual Office's frame pacing (#277): the browser asks for a frame at
// the display's rate (60 to 144 Hz), and every frame is a full render with
// bloom. A cap keeps a visible but idle office from holding the GPU.

// frameCap is the most frames a second the office draws: 10 while its
// window isn't focused (behind another, on a second screen), 30 in low
// power, else 60.
export function frameCap(focused, low) {
  if (!focused) return 10;
  return low ? 30 : 60;
}

// frameDue reports whether a frame offered at now (ms) draws, the last one
// drawn at last, under a cap of fps. A quarter interval of slack absorbs
// the browser's jitter: without it a 60 Hz display under a 30 cap misses
// its every-other frame now and then.
export function frameDue(now, last, fps) {
  const interval = 1000 / fps;
  return now - last >= interval * 0.75;
}
