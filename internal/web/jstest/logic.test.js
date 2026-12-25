// Tests of the dashboard's page-free logic (static/logic.js), run by
// `node --test internal/web/jstest/*.test.js` in make check: no packages, no browser.
// Outside static/ so the binary doesn't carry them.
import { test } from "node:test";
import assert from "node:assert/strict";
import { fuzzy, target, hookLines, addTaskEdits, taskWay, pageQuery, termShown, termFront, termCloses, termFont, termID, settingsTab, noteFileName, webLink, linkOpens, ctrlMouse, cardPlan, controlKey, tidyQuestion } from "../static/logic.js";

test("settingsTab: the hash wins, then the kept tab, then the first", () => {
  const tabs = ["pack", "firewall", "commands", "tasks"];
  assert.equal(settingsTab("tasks", "firewall", tabs), "tasks");
  assert.equal(settingsTab("agent-setup", "", tabs), "commands", "a card's old id");
  assert.equal(settingsTab("tool-start", "firewall", tabs), "pack", "a part of a section");
  assert.equal(settingsTab("template", "firewall", tabs), "firewall", "a hash that is no tab");
  assert.equal(settingsTab("", "gone", tabs), "pack");
  assert.equal(settingsTab("import", "", ["packages", "add"]), "add", "the Library's Import link");
});

test("controlKey: the same control after a redraw, though its count changed", () => {
  const el = (over) => ({
    tagName: "BUTTON", dataset: {}, name: "", value: "", textContent: "", attrs: {}, action: null, id: "detail", ...over,
    getAttribute(k) { return this.attrs[k] ?? null; },
    closest(s) { return s === "form" ? this.action && { getAttribute: () => this.action } : { id: this.id }; },
  });
  const tab = (textContent, key = "requests") => controlKey(el({ dataset: { tab: key }, textContent }));
  assert.equal(tab("Requests · 2 waiting"), tab("Requests · 1 waiting"));
  assert.notEqual(tab("Tests", "tests"), tab("Tests"));
  const start = (id) => controlKey(el({ textContent: "Start", action: "/up", id }));
  assert.equal(start("row-a"), start("row-a"));
  assert.notEqual(start("row-a"), start("row-b"), "another row's");
});

test("tidyQuestion names what goes, and cuts a long list", () => {
  assert.equal(tidyQuestion(["branch x"]), "Remove this? It can't be undone.\n\n• branch x");
  const many = tidyQuestion(Array.from({ length: 17 }, (_, i) => "image " + i));
  assert.match(many, /^Remove these 17\?/);
  assert.match(many, /• image 14\n• and 2 more$/);
});

test("fuzzy matches letters in order, spaces ignored", () => {
  assert.ok(fuzzy("pgset", "page settings") > 0);
  assert.equal(fuzzy("xyz", "page settings"), -1);
  assert.equal(fuzzy("sp", "page settings"), -1, "out of order");
  assert.equal(fuzzy("", "anything"), 0);
});

test("fuzzy ranks word starts and runs above scattered letters", () => {
  assert.ok(fuzzy("watch", "test:watcher:rails") > fuzzy("watch", "wxaxtxcxh"), "a run beats scattered letters");
  assert.ok(fuzzy("set", "page settings") > fuzzy("set", "pageasxexxt"), "a word start beats mid-word letters");
});

test("target: a later edit of the same thing replaces the earlier", () => {
  assert.equal(target({ op: "task.set", name: "x" }), target({ op: "task.unset", name: "x" }));
  assert.notEqual(target({ op: "task.set", name: "x" }), target({ op: "task.fresh.add", name: "x" }));
  assert.equal(target({ op: "task.fresh.add", name: "x" }), target({ op: "task.fresh.remove", name: "x" }));
  assert.equal(target({ op: "task.terminal.add", name: "x" }), target({ op: "task.terminal.remove", name: "x" }));
  assert.notEqual(target({ op: "env.set", name: "A" }), target({ op: "env.set", name: "B" }));
  assert.notEqual(target({ op: "env.set", name: "A" }), target({ op: "env.set", key: "db", name: "A" }));
  assert.notEqual(target({ op: "env.set", name: "A" }), target({ op: "env.set", worktree: "b", name: "A" }));
  assert.equal(target({ op: "env.set", key: "db", name: "A" }), target({ op: "env.unset", key: "db", name: "A" }));
  assert.equal(target({ op: "firewall.allow.add", key: "app", value: "h" }), "fw app h");
  assert.equal(target({ op: "nvim.set", key: "config_repo", value: "a" }), target({ op: "nvim.set", key: "config_repo" }));
  assert.notEqual(target({ op: "nvim.set", key: "config_repo" }), target({ op: "nvim.set", key: "config_ref" }));
  assert.equal(target({ op: "service.start", key: "browser", value: "on-demand" }), target({ op: "service.start", key: "browser", value: "up" }));
  assert.notEqual(target({ op: "service.start", key: "browser" }), target({ op: "service.start", key: "mail" }));
});

test("hookLines: one command per line, blanks dropped", () => {
  assert.deepEqual(hookLines("  a \n\n b\n  \n"), ["a", "b"]);
  assert.deepEqual(hookLines(""), []);
});

// The bug of 2026-11-05: New container staged before its task was blocked.
test("addTaskEdits stages the task before its fresh and terminal settings", () => {
  assert.deepEqual(addTaskEdits("w", "retest --rails", true, true).map((e) => e.op), ["task.set", "task.fresh.add", "task.terminal.add"]);
  assert.deepEqual(addTaskEdits("w", "x", false, false), [{ op: "task.set", name: "w", value: "x" }]);
  assert.deepEqual(addTaskEdits("w", "x", false, true).map((e) => e.op), ["task.set", "task.terminal.add"]);
});

test("taskWay: Shift is a window; a terminal task or the box a panel; else a job", () => {
  assert.equal(taskWay({ shift: true, terminal: true, panel: true }), "window");
  assert.equal(taskWay({ shift: false, terminal: true, panel: false }), "panel", "a terminal task ignores an unticked box");
  assert.equal(taskWay({ shift: false, terminal: false, panel: true }), "panel");
  assert.equal(taskWay({ shift: false, terminal: false, panel: false }), "job");
});

test("pageQuery: the defaults leave the URL bare, keys in Go's order", () => {
  assert.equal(pageQuery("name", "14"), "");
  assert.equal(pageQuery("", ""), "");
  assert.equal(pageQuery("-pr", "14"), "?sort=-pr");
  assert.equal(pageQuery("name", "30"), "?days=30");
  assert.equal(pageQuery("pr", 7), "?days=7&sort=pr");
});

test("termShown: a panel shows only in its worktree, an agent's on the Agent tab, another on Terminals", () => {
  assert.ok(termShown({ slug: "a", agent: false }, "a", "terminals"));
  assert.ok(!termShown({ slug: "a", agent: false }, "a", "overview"), "a shell off the Terminals tab hides");
  assert.ok(!termShown({ slug: "a", agent: false }, "b", "terminals"), "another worktree's panel hides");
  assert.ok(termShown({ slug: "a", agent: true }, "a", "agent"));
  assert.ok(!termShown({ slug: "a", agent: true }, "a", "terminals"), "an agent panel off the Agent tab hides");
  assert.ok(!termShown({ slug: "a", agent: true }, "b", "agent"), "another worktree's agent panel hides");
  assert.ok(!termShown({ slug: "", agent: false }, "", "terminals"), "no worktree shown");
});

test("termFront: the terminal asked for while it is open, else the newest", () => {
  assert.equal(termFront(["a", "b", "c"], "b"), "b");
  assert.equal(termFront(["a", "c"], "b"), "c", "the one in front was closed");
  assert.equal(termFront(["a", "c"], undefined), "c");
  assert.equal(termFront([], "b"), "");
});

test("termID: one terminal, however its query is written", () => {
  assert.equal(termID("/p/a/tty/b/task?task=t&args=a%20b"), termID("/p/a/tty/b/task?args=a+b&task=t"));
  assert.notEqual(termID("/p/a/tty/b/task?task=t&args=a"), termID("/p/a/tty/b/task?task=t"));
  assert.equal(termID("/p/a/tty/b/shell"), "/p/a/tty/b/shell");
});

test("noteFileName: a title is a snake-case file name, a file name stays", () => {
  assert.equal(noteFileName("Agent queue design"), "agent_queue_design.md");
  assert.equal(noteFileName("  what's next?\n"), "what_s_next.md");
  assert.equal(noteFileName("Keep_This-Name.md"), "Keep_This-Name.md");
  assert.equal(noteFileName("!!"), "");
  assert.equal(noteFileName("a".repeat(99) + " b c"), "a".repeat(99) + ".md");
});

test("termCloses: a shell typed into, anything else that ended well, a task never", () => {
  assert.ok(termCloses("/p/a/tty/b/shell", 130, true), "exit after a failed command");
  assert.ok(termCloses("/p/a/tty/b/shell", 0, false));
  assert.ok(!termCloses("/p/a/tty/b/shell", 1, false), "a shell that could not start stays to be read");
  assert.ok(termCloses("/p/a/tty/b/agent?agent=x", 0));
  assert.ok(!termCloses("/p/a/tty/b/agent?agent=x", 1), "a failed agent stays to be read");
  assert.ok(termCloses("/p/a/tty/b/nvim", 0));
  assert.ok(!termCloses("/p/a/tty/b/task?task=t", 0), "a task's output stays");
});

test("termFont: a plain font name, or none", () => {
  assert.equal(termFont("  Fira Code "), "Fira Code");
  assert.equal(termFont('x", serif; }'), "");
  assert.equal(termFont(""), "");
});

test("webLink: only an absolute http(s) URL as written", () => {
  assert.equal(webLink("https://example.com/a?b=1#c"), "https://example.com/a?b=1#c");
  assert.equal(webLink("HTTP://Example.com"), "http://example.com/");
  for (const bad of ["javascript:alert(1)", "JAVASCRIPT:alert(1)", " https://example.com", "https://example.com/\nx",
    "//example.com", "data:text/html,x", "file:///etc/passwd", "https:///x", "https:", "ftp://example.com", "", null, undefined]) {
    assert.equal(webLink(bad), "", String(bad));
  }
});

test("linkOpens: Ctrl- or Cmd-click only", () => {
  assert.equal(linkOpens({ ctrlKey: true }), true);
  assert.equal(linkOpens({ metaKey: true }), true);
  assert.equal(linkOpens({ shiftKey: true }), false);
  assert.equal(linkOpens({}), false);
  assert.equal(linkOpens(undefined), false);
});

test("ctrlMouse: a mouse report with Ctrl held", () => {
  assert.equal(ctrlMouse("\x1b[<16;6;1M"), true, "SGR press");
  assert.equal(ctrlMouse("\x1b[<16;6;1m"), true, "SGR release");
  assert.equal(ctrlMouse("\x1b[<48;6;1M"), true, "Ctrl with motion");
  assert.equal(ctrlMouse("\x1b[<0;6;1M"), false, "plain click");
  assert.equal(ctrlMouse("\x1b[M" + String.fromCharCode(32 + 16, 38, 33)), true, "X10");
  assert.equal(ctrlMouse("\x1b[M" + String.fromCharCode(32, 38, 33)), false, "X10 plain");
  assert.equal(ctrlMouse("\x1b[<16;6;1Mx"), false, "more than a report");
  assert.equal(ctrlMouse("a"), false);
});

test("cardPlan: only the user's own click changes or removes a waiting card", () => {
  const was = { id: "1", sig: "a", text: "do it", clicked: "" };
  const plan = (shown, ...fresh) => cardPlan([shown], fresh)["1"];
  assert.equal(plan(was, { ...was }), "keep", "nothing changed");
  assert.equal(plan(was, { ...was, sig: "b" }), "keep", "refused in another window");
  assert.equal(plan(was, { ...was, sig: "b", text: "something else" }), "keep", "changed in another window");
  assert.equal(plan(was), "gone", "withdrawn, or approved in another window");
  assert.equal(plan(was, { ...was, id: "2" }), "gone", "replaced: the new card must not take its place");
  assert.equal(plan({ ...was, clicked: "busy" }), "keep", "my click isn't answered yet");
  assert.equal(plan({ ...was, clicked: "refused" }), "gone", "withdrawn before my click");
  assert.equal(plan({ ...was, clicked: "refused" }, { ...was, sig: "b" }), "swap", "refused, with the reason on it");
  assert.equal(plan({ ...was, clicked: "refused", text: "" }, { ...was }), "keep", "refused, my edit not taken");
  assert.equal(plan({ ...was, clicked: "sent" }), "drop", "approved or cancelled by me");
  assert.equal(plan({ ...was, clicked: "sent" }, { ...was, sig: "b" }), "swap", "approved by me, and its step failed already");
});
