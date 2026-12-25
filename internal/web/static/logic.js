// The dashboard's logic that needs no page: app.js imports it, and
// internal/web/jstest tests it with `node --test` (make check).

// fuzzy scores query q against s (both lower case): q's letters in order,
// spaces ignored ("pgset" finds "page settings"); more for a letter that
// starts a word or follows the last one, less for a gap; -1 for no match.
export function fuzzy(q, s) {
  let score = 0;
  let from = 0;
  let last = -2;
  for (const c of q.replace(/\s+/g, "")) {
    const k = s.indexOf(c, from);
    if (k < 0) return -1;
    score += (k === last + 1 ? 2 : 0) + (k === 0 || /[\s_./:-]/.test(s[k - 1]) ? 3 : 0) - Math.min(k - from, 10) * 0.1;
    last = k;
    from = k + 1;
  }
  return score;
}

// target is what a staged settings edit changes; a later edit of the same
// target replaces the earlier one.
export function target(e) {
  if (e.op === "pack") return "pack";
  if (e.op === "firewall.mode") return "fwmode";
  if (e.op === "firewall.allow.add" || e.op === "firewall.allow.remove") return "fw " + e.key + " " + e.value;
  if (e.op === "option") return "option " + e.key;
  if (e.op === "env.set" || e.op === "env.unset") return "env " + (e.worktree || "") + " " + (e.key || "") + " " + e.name;
  if (e.op === "task.set" || e.op === "task.unset") return "task " + e.name;
  if (e.op === "task.fresh.add" || e.op === "task.fresh.remove") return "fresh " + e.name;
  if (e.op === "task.terminal.add" || e.op === "task.terminal.remove") return "terminal " + e.name;
  if (e.op === "link.hide" || e.op === "link.show") return "show " + e.label;
  if (e.op === "hooks.set") return "hooks " + e.key;
  if (e.op === "agent.setup") return "agent-setup " + e.key;
  if (e.op === "agent.default") return "agent-default";
  if (e.op === "nvim.set") return "nvim " + e.key;
  if (e.op === "service.start") return "start " + e.key;
  return e.op + " " + e.label;
}

// hookLines is a Hooks box's commands: one per line, blank lines left out.
export function hookLines(text) {
  return text.split("\n").map((l) => l.trim()).filter((l) => l !== "");
}

// addTaskEdits are the Tasks card's add form as staged edits: the task
// first, since preview judges edits in order and a fresh_tasks or
// terminal_tasks name with no task yet is a render error.
export function addTaskEdits(name, value, fresh, terminal) {
  const edits = [{ op: "task.set", name, value }];
  if (fresh) edits.push({ op: "task.fresh.add", name });
  if (terminal) edits.push({ op: "task.terminal.add", name });
  return edits;
}

// taskWay is how the palette runs a task: Shift, a desktop window; a
// terminal_tasks task or the ticked box, a terminal panel; else a job.
export function taskWay({ shift, terminal, panel }) {
  if (shift) return "window";
  return terminal || panel ? "panel" : "job";
}

// controlKey names a control across a redraw, which replaces its element, so
// the focus can go to the new one (D317). Its text counts only when nothing
// steadier tells it from the others: it can hold a count.
export function controlKey(el) {
  const data = JSON.stringify(el.dataset);
  const own = [el.getAttribute("href"), el.getAttribute("aria-label"), data === "{}" ? "" : data].filter(Boolean).join(" ");
  const form = el.closest("form");
  return [el.tagName, el.closest("[id]")?.id, form?.getAttribute("action"), el.name, el.value, own || el.textContent.trim()].join("\n");
}

// tidyQuestion asks before Tidy removes what is ticked, naming each (D317).
export function tidyQuestion(gone) {
  const shown = gone.slice(0, 15).map((g) => "• " + g);
  if (gone.length > 15) shown.push(`• and ${gone.length - 15} more`);
  return `Remove ${gone.length === 1 ? "this" : `these ${gone.length}`}? It can't be undone.\n\n${shown.join("\n")}`;
}

// pageQuery is a project page's query for its sort and usage range
// (D187): "" for the defaults (name, 14 days), keys in Go's order.
export function pageQuery(sort, days) {
  const q = new URLSearchParams();
  if (days && String(days) !== "14") q.set("days", String(days));
  if (sort && sort !== "name") q.set("sort", sort);
  const s = q.toString();
  return s ? "?" + s : "";
}

// termShown (D191, D205): a terminal panel shows only while its worktree
// is the one shown: an agent's on the Agent tab, any other on Terminals.
export function termShown(panel, slug, tab) {
  return slug !== "" && panel.slug === slug && tab === (panel.agent ? "agent" : "terminals");
}

// termFront (D311) is the terminal in front among a worktree's (their ids,
// oldest first): the one asked for while it is open, else the newest.
export function termFront(ids, want) {
  return ids.includes(want) ? want : ids.at(-1) || "";
}

// termCloses (#224) says whether a terminal panel closes by itself when
// its program exits with code: a shell, an agent or an editor that ended
// well; a shell you typed into, whatever its code (that is its last
// command's); a task never, since its output is what you ran it for. A
// failed agent or editor, or a shell that failed before a key was pressed
// (it could not start), stays, so what it printed can be read.
export function termCloses(url, code, typed) {
  const kind = new URL(url, "http://x").pathname.split("/").pop();
  return kind !== "task" && (code === 0 || (kind === "shell" && !!typed));
}

// termFontKey is where a browser keeps its terminal font (localStorage).
export const termFontKey = "railswitch.term.font";

// termFont (#167) is the terminal font a browser chose, safe to put in a
// CSS font-family list: letters, digits, spaces and - _ only; "" for none.
export function termFont(name) {
  name = String(name || "").trim();
  return /^[A-Za-z0-9 _-]{1,60}$/.test(name) ? name : "";
}

// termID names a terminal by its URL, however its query is written: the
// server's list and a button spell the same one differently.
export function termID(url) {
  const u = new URL(url, "http://x");
  u.searchParams.sort();
  return u.pathname + u.search;
}

// settingsTab (D201) is the tab a tabbed page (Settings, Library) shows: the one the address's
// #hash names (a card's old id counts), else the one kept for the session,
// else the first.
export function settingsTab(hash, kept, tabs) {
  const alias = { hooks: "commands", "agent-setup": "commands", "agent-default": "commands", "tool-start": "pack", import: "add" };
  for (const t of [alias[hash] || hash, kept]) {
    if (tabs.includes(t)) return t;
  }
  return tabs[0];
}

// noteFileName is the file name a note's typed title makes (Go's
// noteFileName, which decides; this one shows it while you type):
// "Agent queue design" is "agent_queue_design.md"; a file name stays.
export function noteFileName(title) {
  title = title.trim();
  if (/^[A-Za-z0-9][A-Za-z0-9._-]{0,99}\.md$/.test(title)) return title;
  const name = title.replace(/\.md$/, "").toLowerCase().split(/[^a-z0-9]+/).filter(Boolean).join("_");
  return name ? name.slice(0, 100).replace(/_+$/, "") + ".md" : "";
}

// webLink is a terminal link's target when it may open (D240): an absolute
// http or https URL as the container wrote it (no leading space, no other
// scheme in any case, no control characters), normalized; "" otherwise.
// Terminal output is the container's: javascript:, data:, file: and the
// rest stay text.
export function webLink(s) {
  if (typeof s !== "string" || !/^https?:\/\/[^\s/]/i.test(s) || /[\s\x00-\x1f\x7f]/.test(s)) return "";
  let u;
  try { u = new URL(s); } catch { return ""; }
  return (u.protocol === "http:" || u.protocol === "https:") && u.host ? u.href : "";
}

// linkOpens: a terminal link opens on Ctrl-click, or Cmd-click on macOS
// (D240); a plain click goes to the program.
export function linkOpens(e) {
  return !!(e && (e.ctrlKey || e.metaKey));
}

// ctrlMouse: d is a mouse report the terminal sends with Ctrl held (the
// 16 bit of its button code): SGR "\x1b[<b;x;yM" (or m), or X10
// "\x1b[M" and three bytes. On a link it is the click that opens it, not
// the program's (D240).
export function ctrlMouse(d) {
  const m = /^\x1b\[<(\d+);\d+;\d+[Mm]$/.exec(d);
  if (m) return (Number(m[1]) & 16) !== 0;
  if (d.length === 6 && d.startsWith("\x1b[M")) return ((d.charCodeAt(3) - 32) & 16) !== 0;
  return false;
}

// cardPlan says what becomes of each proposal's card that waits for the
// user when the list is read again (D290), by id: "keep" it as it is,
// "swap" it for the fresh one, "drop" it, or "gone": it stays where it is
// and says so. fresh are the cards that wait now. Only the user's own click
// ("sent" when it did its work, "refused" when not) changes or removes a
// card. Another card that came to lie under the pointer would be approved
// by the next click, with its own hash, and nothing would refuse it.
export function cardPlan(shown, fresh) {
  const now = new Map(fresh.map((c) => [c.id, c]));
  const plan = {};
  for (const c of shown) {
    const f = now.get(c.id);
    if (c.clicked === "busy") plan[c.id] = "keep"; // its answer is on the way
    else if (!f) plan[c.id] = c.clicked === "sent" ? "drop" : "gone";
    else plan[c.id] = c.clicked && f.sig !== c.sig && f.text === c.text ? "swap" : "keep";
  }
  return plan;
}
