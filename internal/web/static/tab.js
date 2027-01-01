// The worktree's tab this browser tab last showed (app.js keepTab), picked
// before the page is drawn, so it doesn't show Overview first. The page runs
// this twice: at the body's start, and after the detail for its tab bar.
// app.js's showTab does the rest.
"use strict";

(() => {
  const { prefix, sel } = document.body.dataset;
  let tab = null;
  try {
    tab = sessionStorage.getItem("railswitch.tab." + prefix + "." + sel);
  } catch {
    // storage off: Overview
  }
  const tabs = [...document.querySelectorAll("#detail [data-tab]")];
  if (tabs.length && !tabs.some((b) => b.dataset.tab === tab)) tab = null; // a tab it no longer has
  if (tab) document.body.dataset.tab = tab;
  else delete document.body.dataset.tab;
  for (const b of tabs) b.setAttribute("aria-pressed", String(b.dataset.tab === (tab || "overview")));
})();
