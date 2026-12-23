// The recorder window (docs/recordings.md, D263–D271): snapshots of one
// tab drawn into a canvas, with the microphone, recorded as WebM; the
// action log from log.js and the tab's page changes; then the upload.
"use strict";

const L = globalThis.rsLogic;
const { api, upload } = globalThis.rsDash;
const $ = (id) => document.getElementById(id);

const params = new URLSearchParams(location.search);
const tabId = Number(params.get("tab"));
const host = params.get("host") || "";
$("where").textContent = "Recording " + (params.get("worktree") || host);
$("to-row").hidden = !params.has("orchestrator"); // D282

// The button's menu finds this window (extension.getViews) to bring it
// forward rather than open a second recorder on the tab: two would share
// its click log, and Stop in one would end the other's.
globalThis.rsRecorder = {
  tab: tabId,
  busy: () => state !== "sent",
  focus: async () => {
    const w = await api.windows.getCurrent();
    await api.windows.update(w.id, { focused: true });
  },
};

const FIREFOX = typeof globalThis.browser !== "undefined" && !!api.runtime.getBrowserInfo;
const MAX_WIDTH = 1920;
const AFTER_ACTION = 150; // ms after a click or page change, its snapshot

let state = "idle"; // idle, recording, stopped, sending, sent
let minGap = FIREFOX ? 250 : 550; // Chrome takes 2 captures a second
let t0 = 0;
let durationMS = 0;
let canvas, ctx, canvasStream, recorder, mic, audio;
let chunks = [];
let bytes = 0;
let video = null;
let actions = [];
let viewport = null;
let startURL = "";
let lastURL = "";
let lastSnap = -Infinity;
let snapTimer = 0;
let snapping = false;
let paused = false;
let ticker = 0;

function say(text, cls) {
  const s = $("status");
  s.replaceChildren(document.createTextNode(text));
  s.className = cls || "";
}

function now() {
  return performance.now() - t0;
}

// --- snapshots ---

async function capture(windowId) {
  const opts = { format: "jpeg", quality: 80 };
  if (FIREFOX) opts.scale = 1 / (devicePixelRatio || 1); // CSS pixels: smaller, faster
  const url = await api.tabs.captureVisibleTab(windowId, opts);
  const img = new Image();
  img.src = url;
  await img.decode();
  return img;
}

function drawPaused() {
  if (paused) return;
  paused = true;
  ctx.fillStyle = "#222";
  ctx.fillRect(0, 0, canvas.width, canvas.height);
  ctx.fillStyle = "#ddd";
  ctx.font = Math.round(canvas.height / 18) + "px system-ui, sans-serif";
  ctx.textAlign = "center";
  ctx.fillText("Paused: the recorded tab is not showing the app", canvas.width / 2, canvas.height / 2);
  frame();
}

async function snap() {
  if (snapping || state !== "recording") return;
  snapping = true;
  lastSnap = now();
  try {
    let tab;
    try {
      tab = await api.tabs.get(tabId);
    } catch {
      return finish("The recorded tab was closed.");
    }
    if (!tab.active || L.hostOf(tab.url) !== host) return drawPaused();
    let img;
    try {
      img = await capture(tab.windowId);
    } catch (e) {
      if (/MAX_CAPTURE_VISIBLE_TAB_CALLS_PER_SECOND/.test(e.message)) minGap = Math.max(minGap, 600);
      else drawPaused(); // a minimized window, a page the browser won't capture
      return;
    }
    paused = false;
    const f = L.fit(img.naturalWidth, img.naturalHeight, canvas.width, canvas.height);
    ctx.fillStyle = "#000";
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.drawImage(img, f.x, f.y, f.w, f.h);
    frame();
  } finally {
    snapping = false;
    schedule(now() + minGap);
  }
}

// schedule takes the next snapshot at want (ms since the start), or
// sooner if one is already due sooner; never closer than minGap.
let snapAt = Infinity;
function schedule(want) {
  if (state !== "recording") return;
  const at = L.nextSnapshot(lastSnap, minGap, want);
  if (at >= snapAt && snapTimer) return;
  clearTimeout(snapTimer);
  snapAt = at;
  snapTimer = setTimeout(() => {
    snapTimer = 0;
    snapAt = Infinity;
    snap();
  }, Math.max(0, at - now()));
}

// --- the action log ---

function log(a) {
  if (state !== "recording" || actions.length >= L.limits.actions * 2) return;
  const act = L.action(a, now(), host);
  if (act) actions.push(act);
}

api.runtime.onMessage.addListener((msg, sender) => {
  if (msg.type !== "rec-action" || !sender.tab || sender.tab.id !== tabId || state !== "recording") return false;
  const a = msg.action;
  if (a.kind === "page") {
    if (!viewport && a.viewport) viewport = a.viewport;
    return false;
  }
  log(a);
  if (a.kind === "click") schedule(now() + AFTER_ACTION);
  return false;
});

async function inject() {
  try {
    await api.scripting.executeScript({ target: { tabId }, files: ["logic.js", "log.js"] });
  } catch {
    // a page the browser won't script; its clicks go unlogged
  }
}

function onUpdated(id, change, tab) {
  if (id !== tabId || state !== "recording") return;
  const onApp = L.hostOf(tab.url) === host;
  if (change.url && change.url !== lastURL) {
    lastURL = change.url;
    if (onApp) log({ kind: "navigate", url: change.url });
    schedule(now() + AFTER_ACTION);
  }
  if (change.status === "complete") {
    if (onApp) inject();
    badge("REC");
    schedule(now() + AFTER_ACTION);
  }
}

function badge(text) {
  api.action.setBadgeText({ tabId, text }).catch(() => {});
  if (text) api.action.setBadgeBackgroundColor({ tabId, color: "#c0392b" }).catch(() => {});
}

// --- recording ---

function level() {
  if (!audio) return;
  const a = new Uint8Array(audio.fftSize);
  audio.getByteTimeDomainData(a);
  let peak = 0;
  for (const v of a) peak = Math.max(peak, Math.abs(v - 128) / 128);
  $("level").value = peak;
}

// frame adds the canvas's picture to the video.
let lastFrame = 0;
function frame() {
  // Chrome has requestFrame on the track, Firefox on the stream
  const t = canvasStream.getVideoTracks()[0];
  if (typeof t.requestFrame === "function") t.requestFrame();
  else canvasStream.requestFrame();
  lastFrame = now();
}

function tick() {
  const t = now();
  // the picture at least once a second, so the video lasts as long as
  // the sound (its frames are taken from it)
  if (t - lastFrame > 1000) frame();
  const left = L.limits.durationMS - t;
  const timer = $("timer");
  timer.textContent = left <= 30000 ? "−" + L.clock(left + 999) : L.clock(t);
  timer.classList.toggle("ending", left <= 30000);
  level();
  if (left <= 0) finish("The 5 minute limit: the recording stopped.");
}

async function start() {
  $("start").disabled = true;
  // first, while the click still counts as the user's: all-sites access,
  // which snapshots need across page loads (D271)
  let granted;
  try {
    granted = await api.permissions.request({ origins: ["<all_urls>"] });
  } catch (e) {
    granted = false;
    say("The browser refused to ask for access: " + e.message, "warn");
  }
  if (!granted) {
    $("start").disabled = false;
    return say("Recording needs access to the app's pages after each page load (the browser calls it all websites). Annotating doesn't.", "warn");
  }
  let tab;
  try {
    tab = await api.tabs.get(tabId);
  } catch {
    return say("The tab to record was closed.", "warn");
  }
  if (L.hostOf(tab.url) !== host) {
    $("start").disabled = false;
    return say("That tab no longer shows the worktree's app: open it there again.", "warn");
  }
  try {
    mic = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true } });
  } catch (e) {
    mic = null;
    say("No microphone (" + e.message + "): recording without sound; say what you want in the note.", "warn");
  }
  let first = null;
  try {
    first = await capture(tab.windowId);
  } catch {
    // the first snapshot sets the size; a later one fills it
  }
  const size = first ? L.videoSize(first.naturalWidth, first.naturalHeight, MAX_WIDTH) : { w: 1280, h: 720 };
  canvas = document.createElement("canvas");
  canvas.width = size.w;
  canvas.height = size.h;
  ctx = canvas.getContext("2d");
  ctx.fillStyle = "#000";
  ctx.fillRect(0, 0, size.w, size.h);
  if (first) ctx.drawImage(first, 0, 0, size.w, size.h);
  canvasStream = canvas.captureStream(0);
  const stream = new MediaStream(canvasStream.getVideoTracks());
  if (mic) {
    for (const t of mic.getAudioTracks()) stream.addTrack(t);
    const ac = new AudioContext();
    audio = ac.createAnalyser();
    audio.fftSize = 512;
    ac.createMediaStreamSource(mic).connect(audio);
  }
  const types = mic ? ["video/webm;codecs=vp8,opus", "video/webm"] : ["video/webm;codecs=vp8", "video/webm"];
  recorder = new MediaRecorder(stream, { mimeType: types.find((t) => MediaRecorder.isTypeSupported(t)), videoBitsPerSecond: 1_500_000 });
  recorder.ondataavailable = (e) => {
    if (!e.data.size) return;
    chunks.push(e.data);
    bytes += e.data.size;
    if (bytes > L.limits.videoStop && state === "recording") finish("The recording reached 140 MB: it stopped.");
  };
  t0 = performance.now();
  state = "recording";
  startURL = lastURL = tab.url;
  recorder.start(1000);
  frame();
  lastSnap = 0;
  log({ kind: "navigate", url: tab.url });
  api.tabs.onUpdated.addListener(onUpdated);
  await inject();
  badge("REC");
  ticker = setInterval(tick, 200);
  schedule(minGap);
  $("stop").disabled = false;
  if (mic) say("Recording: click through the app and say what you want.", "");
}

// finish stops the recording; why says what stopped it, if not Stop.
async function finish(why) {
  if (state !== "recording") return;
  state = "stopped";
  durationMS = Math.min(now(), L.limits.durationMS);
  clearInterval(ticker);
  clearTimeout(snapTimer);
  api.tabs.onUpdated.removeListener(onUpdated);
  api.tabs.sendMessage(tabId, { type: "rec-stop" }).catch(() => {});
  badge("");
  $("stop").disabled = true;
  frame(); // the last picture lasts to the end
  await new Promise((r) => setTimeout(r, 100));
  const done = new Promise((r) => (recorder.onstop = r));
  recorder.stop();
  await done;
  if (mic) for (const t of mic.getTracks()) t.stop();
  $("level").value = 0;
  video = new Blob(chunks, { type: "video/webm" });
  chunks = [];
  $("timer").textContent = L.clock(durationMS);
  $("timer").classList.remove("ending");
  if (video.size < L.limits.minVideo) return say("Nothing was recorded.", "warn");
  $("send").disabled = false;
  say((why ? why + " " : "") + "Add a note if you like, then Send.", why ? "warn" : "");
}

async function send() {
  if (state !== "stopped" || !video) return;
  state = "sending";
  $("send").disabled = true;
  $("note").disabled = true;
  $("to").disabled = true;
  const to = $("to").value;
  const req = L.recording({ text: $("note").value, url: startURL, durationMS, videoBytes: video.size, viewport, actions });
  say("Sending… 0%");
  const res = await upload(host, to, req, video, (p) => say("Sending… " + Math.round(p * 100) + "%"));
  if (!res.ok) {
    state = "stopped";
    $("send").disabled = false;
    $("note").disabled = false;
    $("to").disabled = false;
    return say("Not sent: " + (res.body.message || "status " + res.status) + ". Send again to retry.", "warn");
  }
  state = "sent";
  video = null;
  const s = $("status");
  s.className = "ok";
  s.replaceChildren(document.createTextNode("Received (request " + res.body.id + "): it is being processed, then goes to " + (to ? "the orchestrator" : "the agent") + (to && params.get("orchestrator") === "stopped" ? " once you open its page, which starts it" : "") + ". "));
  const a = document.createElement("a");
  a.textContent = to ? "Orchestrator" : "Requests";
  a.addEventListener("click", () => api.tabs.create({ url: res.body.requests }));
  s.append(a);
}

$("start").addEventListener("click", () =>
  start().catch((e) => {
    if (state === "idle") $("start").disabled = false;
    say("Not started: " + e.message, "warn");
  }),
);
$("stop").addEventListener("click", () => finish(""));
$("send").addEventListener("click", () => send().catch((e) => say("Not sent: " + e.message, "warn")));
// closed while recording: no REC badge or log left behind
addEventListener("pagehide", () => {
  if (state !== "recording") return;
  badge("");
  api.tabs.sendMessage(tabId, { type: "rec-stop" }).catch(() => {});
});
addEventListener("beforeunload", (e) => {
  if (state === "recording" || state === "stopped" || state === "sending") e.preventDefault();
});
