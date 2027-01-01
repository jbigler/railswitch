// The page's and the code's font this browser chose in Appearance (D334).
// Not a module, and before the page's body: the text is drawn once.
"use strict";

function useFonts() {
  for (const k of ["page", "code"]) {
    let name = "";
    try {
      name = localStorage.getItem("railswitch." + k + ".font") || "";
    } catch {
      // storage off: the usual fonts
    }
    // As logic.js's termFont: what is safe in a font-family list.
    if (/^[A-Za-z0-9 _-]{1,60}$/.test(name)) document.documentElement.style.setProperty("--font-" + k, '"' + name + '"');
    else document.documentElement.style.removeProperty("--font-" + k);
  }
}
useFonts();
