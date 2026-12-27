// node --test herdr-app/tests: the mod's pure logic, against the view model
// kitt pins in cmd/kitt/testdata/view.golden.json (the contract, docs/contract.md).
import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as M from "../mods/kitt/model.js";

const here = path.dirname(fileURLToPath(import.meta.url));
const golden = fs.readFileSync(path.join(here, "..", "..", "cmd", "kitt", "testdata", "view.golden.json"), "utf8");

test("the golden view parses as version 1, ready", () => {
  const p = M.parseView(golden);
  assert.equal(p.state, "ready");
  assert.equal(p.view.header.needs_me, 1);
  assert.ok(M.findRow(p.view, "lane:shop/412-checkout").attention);
  assert.ok(M.findRow(p.view, "pr:shop#80"));
});

test("view.json states: missing, invalid, another version", () => {
  assert.equal(M.parseView(null).state, "missing");
  assert.equal(M.parseView("").state, "missing");
  assert.equal(M.parseView("{\"v\":1,").state, "invalid");
  assert.equal(M.parseView("[]").state, "invalid");
  assert.equal(M.parseView("{\"v\":2}").state, "version");
  assert.equal(M.parseView("{\"v\":1,\"ready\":false}").state, "loading");
});

test("every action the board can send names an id kitt gave", () => {
  const v = M.parseView(golden).view;
  for (const row of M.allRows(v)) {
    for (const a of [...row.actions, ...(row.menu ? row.menu.actions : [])]) {
      assert.ok(a.id, `${row.id}: an action without id`);
      const args = M.actArgs({ action: a.id, row: row.id });
      assert.deepEqual(args.slice(0, 5), ["--herdr=app", "act", "--action", a.id, "--row"]);
    }
  }
});

test("keys: a row's key runs its action, the board's keys the board's", () => {
  const v = M.parseView(golden).view;
  const row = M.findRow(v, "lane:shop/412-checkout");
  assert.equal(M.boardKey("x", row, v).action.id, "remove");
  assert.equal(M.boardKey("g", row, v).action.id, "agent", "g is the agent, not the first row");
  assert.equal(M.boardKey("n", row, v).type, "board");
  assert.equal(M.boardKey("enter", row, v).type, "menu");
  assert.equal(M.boardKey("j", row, v).by, 1);
  assert.equal(M.boardKey(",", row, v).type, "settings");
  assert.equal(M.boardKey("esc", row, v).type, "back");
  assert.equal(M.boardKey("Q", row, v), null);
});

test("a cell that is a link runs the action kitt named on it, where the repo's tracker is", () => {
  const v = M.parseView(golden).view;
  const github = M.findRow(v, "lane:shop/412-checkout"), linear = M.findRow(v, "lane:app/eng-14-logout");
  assert.equal(M.cellAction(github, github.cells.pr).label, "PR on GitHub");
  assert.equal(M.cellAction(github, github.cells.ticket).label, "issue on GitHub");
  assert.equal(M.cellAction(linear, linear.cells.pr).label, "PR in Linear");
  assert.equal(M.cellAction(linear, linear.cells.ticket).label, "ticket in Linear");
  assert.equal(M.cellAction(linear, linear.cells.proof).label, "proof sheet");
  assert.equal(M.cellAction(linear, linear.cells.title), null, "plain text is no link");
  assert.equal(M.cellAction(linear, { text: "x", action: "gone" }), null);
  assert.equal(M.boardKey("l", linear, v).action.id, "issue");
  assert.equal(M.boardKey("L", linear, v).action.id, "linear-pr");
  assert.equal(M.boardKey("L", github, v).action.id, "github");
});

test("keyName: chords are not keys; shift-tab and shifted letters are", () => {
  assert.equal(M.keyName({ key: "j", modifiers: {} }), "j");
  assert.equal(M.keyName({ key: "j", modifiers: { control: true } }), null);
  assert.equal(M.keyName({ key: "tab", modifiers: { shift: true } }), "shift-tab");
  assert.equal(M.keyName({ key: "escape", modifiers: {} }), "esc");
  assert.equal(M.keyName({ key: "g", key_char: "G", modifiers: { shift: true } }), "G");
  assert.equal(M.keyName({ key: ",", key_char: ",", modifiers: {} }), ",");
});

test("selection: moves clamp, a vanished row gives its place to the next", () => {
  const ids = ["a", "b", "c"];
  assert.equal(M.moveSelection(ids, "a", -1), "a");
  assert.equal(M.moveSelection(ids, "b", 10), "c");
  assert.equal(M.moveSelection(ids, "gone", 1), "a");
  assert.equal(M.keepSelection(ids, "b", 1), "b");
  assert.equal(M.keepSelection(["a", "c"], "b", 1), "c");
  assert.equal(M.keepSelection(["a"], "c", 2), "a");
  assert.equal(M.keepSelection([], "a", 0), null);
});

test("board entries: folded sections keep their head, rows reveal at their head", () => {
  const v = M.parseView(golden).view;
  const open = M.boardEntries(v, {});
  const repo = v.sections[0];
  assert.ok(open.ids.includes(repo.rows[0].id));
  assert.equal(open.items[open.reveal[repo.rows[0].id]].type, "head");
  const folded = M.boardEntries(v, { [repo.id]: true });
  assert.ok(!folded.ids.includes(repo.rows[0].id));
  assert.equal(folded.items[0].type, "head");
  assert.equal(folded.items[0].closed, true);
});

test("board entries: a repo's pull requests start folded, under their repo", () => {
  const v = M.parseView(golden).view;
  const prs = v.sections.find((s) => s.id === "prs:shop");
  assert.equal(prs.parent, "repo:shop");
  let e = M.boardEntries(v, {});
  assert.ok(!e.ids.includes("pr:shop#80"), "folded as kitt says");
  const head = e.items.find((it) => it.type === "head" && it.sec.id === "prs:shop");
  assert.ok(head && head.child && head.closed);
  e = M.boardEntries(v, { "prs:shop": false });
  assert.ok(e.ids.includes("pr:shop#80"), "opened by the person");
  e = M.boardEntries(v, { "prs:shop": false, "repo:shop": true });
  assert.ok(!e.items.some((it) => it.sec && it.sec.id === "prs:shop"), "gone with its folded repo");
  const docs = v.sections.find((s) => s.id === "repo:docs");
  assert.ok(docs && !docs.rows.length && docs.empty, "a repo without lanes is listed");
  assert.equal(v.sections[v.sections.length - 1].id, "mine");
});

test("fold keys: → opens the selected repo's pull requests, ← closes where it is", () => {
  const v = M.parseView(golden).view;
  assert.deepEqual(M.foldTarget(v, "repo:shop", {}, "right"), { id: "prs:shop", open: true });
  assert.deepEqual(M.foldTarget(v, "prs:shop", { "prs:shop": false }, "left"), { id: "prs:shop", open: false });
  assert.deepEqual(M.foldTarget(v, "repo:docs", {}, "right"), null, "no folded PRs of docs, no folded repo");
  assert.deepEqual(M.foldTarget(v, "repo:docs", { "repo:shop": true }, "right"), { id: "repo:shop", open: true });
});

test("the rows under a ticket fold: hidden, counted, and back", () => {
  const v = M.parseView(golden).view;
  const sec = v.sections.find((s) => s.id === "repo:app");
  const [parent, first, second] = sec.rows.slice(2, 5);
  first.attention = true;
  const id = M.kidsId(sec, parent);
  assert.equal(id, "kids:repo:app/ENG-20");
  const entry = (fold) => M.boardEntries(v, fold).items.find((i) => i.type === "row" && i.row.id === parent.id);
  assert.deepEqual([entry({}).stem, entry({}).kids.closed, entry({}).kids.ids], [true, false, [first.id, second.id]]);
  const shut = M.boardEntries(v, { [id]: true });
  assert.ok(!shut.ids.includes(first.id) && !shut.ids.includes(second.id) && shut.ids.includes(sec.rows[5].id), "only what is under it goes");
  assert.deepEqual([entry({ [id]: true }).stem, entry({ [id]: true }).kids.waiting], [false, 1]);
  assert.deepEqual(M.hiddenBy(v, first.id, { [id]: true }), [id]);
  assert.deepEqual(M.hiddenBy(v, first.id, {}), []);

  const go = (fold, dir, row) => M.foldTarget(v, "repo:app", fold, dir, row);
  assert.deepEqual(go({}, "left", parent.id), { id, open: false, select: parent.id });
  assert.deepEqual(go({}, "left", second.id), { id, open: false, select: parent.id }, "from under it: onto it");
  assert.deepEqual(go({ [id]: true }, "right", parent.id), { id, open: true, select: parent.id });
  assert.deepEqual(go({ [id]: true }, "left", parent.id), { id: "repo:app", open: false }, "once more: the repo");

  // A row two levels down: ← closes the one just above it.
  second.depth = 2;
  assert.deepEqual(go({}, "left", second.id), { id: M.kidsId(sec, first), open: false, select: first.id });
  const both = { [id]: true, [M.kidsId(sec, first)]: true };
  assert.equal(M.hiddenBy(v, second.id, both).length, 2);
  assert.ok(!M.boardEntries(v, both).ids.includes(first.id));
});

test("status and PR cells: agent, what it waits for, git; the PR's number and word", () => {
  const v = M.parseView(golden).view;
  const s = M.statusOf(M.findRow(v, "lane:shop/412-checkout"));
  assert.equal(s.agent.state, "blocked");
  assert.equal(s.wait.state, "me");
  assert.ok(s.git && s.git.text.includes("±2"));
  assert.deepEqual(M.prParts("#77 conflicts"), { ref: "#77", label: "conflicts" });
  assert.deepEqual(M.prParts("shop#81 open"), { ref: "shop#81", label: "open" });
  const eng = M.findRow(v, "lane:app/eng-12");
  assert.equal(eng.cells.ticket.text, "ENG-12");
  assert.equal(v.sections.find((x) => x.id === "repo:app").tracker, "linear");
});

test("columns: the low-value ones go first as the board narrows", () => {
  const v = M.parseView(golden).view;
  const wide = M.fitColumns(v.columns, 1700).map((c) => c.id);
  const narrow = M.fitColumns(v.columns, 760);
  const ids = narrow.map((c) => c.id);
  assert.deepEqual(wide.slice(0, 2), ["icon", "ticket"], "the ticket in front, no mark, no lane name");
  assert.deepEqual(wide, ["icon", "ticket", "state", "pr", "status", "title", "proof", "marks"], "ticket status after the ticket; proof, then the run icons, last");
  assert.ok(!wide.includes("apps") && wide.includes("status"), "no apps column");
  assert.ok(ids.includes("ticket") && ids.includes("status") && ids.includes("title"));
  assert.ok(narrow.find((c) => c.id === "status").px >= 150);
});

test("menu layout: the openings of one agent kind, then the rest as a grid", () => {
  const v = M.parseView(golden).view;
  const menu = M.findRow(v, "lane:shop/412-checkout").menu;
  const claude = M.menuLayout(menu, "claude");
  const codex = M.menuLayout(menu, "codex");
  assert.ok(claude.open.length > 0 && claude.open.every((a) => a.group === "open" && !a.id.endsWith(":codex")));
  assert.ok(codex.open.some((a) => a.id.endsWith(":codex")));
  assert.ok(claude.grid.every((a) => a.group !== "open"));
  assert.deepEqual(claude.all, [...claude.open, ...claude.grid]);
  assert.equal(M.nextKind(menu, "claude"), "codex");
  assert.equal(M.nextKind(menu, "codex"), "claude");
  assert.ok(claude.grid.some((a) => a.id === "remove" && a.danger && a.confirm));
  assert.ok(claude.all[M.menuStart(claude)].enabled);
});

test("menu arrows: down the openings into the grid, around the grid by rows", () => {
  const b = (id, enabled = true) => ({ id, key: id, label: id, enabled });
  // two openings, then a grid of 4 + 4 + 2
  const lay = { open: [b("1"), b("2")], grid: ["e", "h", "o", "g", "i", "u", "d", "c", "p", "x"].map((k) => b(k)) };
  lay.all = [...lay.open, ...lay.grid];
  assert.equal(M.menuMove(lay, 0, "down"), 1);
  assert.equal(M.menuMove(lay, 1, "down"), 2, "from the last opening into the grid");
  assert.equal(M.menuMove(lay, 2, "down"), 6, "a row down");
  assert.equal(M.menuMove(lay, 6, "down"), 10);
  assert.equal(M.menuMove(lay, 9, "down"), 9, "nothing below: stays");
  assert.equal(M.menuMove(lay, 6, "up"), 2);
  assert.equal(M.menuMove(lay, 4, "up"), 1, "the first grid row goes up to the openings");
  assert.equal(M.menuMove(lay, 2, "right"), 3);
  assert.equal(M.menuMove(lay, 5, "right"), 5, "the row's end");
  assert.equal(M.menuMove(lay, 6, "left"), 6, "the row's start");
  assert.equal(M.menuMove(lay, 0, "right"), 0, "the openings have no columns");
  assert.equal(M.menuMove(lay, 0, "up"), 0);
});

test("menu keys: a key runs its button, a disabled one says why, no filter", () => {
  const lay = { open: [{ id: "open:0", key: "1", label: "a blank Claude", enabled: true }], grid: [
    { id: "emulator", key: "e", label: "emulator", enabled: true },
    { id: "proof", key: "p", label: "proof", enabled: false, why: "no proof yet" },
  ] };
  lay.all = [...lay.open, ...lay.grid];
  assert.equal(M.menuKey("e", lay, 0).item.id, "emulator");
  assert.equal(M.menuKey("p", lay, 0).type, "why");
  assert.equal(M.menuKey("enter", lay, 0).item.id, "open:0");
  assert.equal(M.menuKey("enter", lay, 2).type, "why");
  assert.deepEqual(M.menuKey("down", lay, 0), { type: "cursor", cursor: 1 });
  assert.deepEqual(M.menuKey("j", lay, 0), { type: "cursor", cursor: 1 });
  assert.equal(M.menuKey("esc", lay, 0).type, "close");
  assert.equal(M.menuKey("tab", lay, 0, { tabs: true }).type, "tab");
  assert.equal(M.menuKey("tab", lay, 0), null);
  assert.equal(M.menuKey("z", lay, 0), null, "typing filters nothing");
});

test("footer keys: the selected row's own, then the board's, as many as fit", () => {
  const v = M.parseView(golden).view;
  const row = M.findRow(v, "lane:shop/412-checkout");
  const wide = M.footerKeys(row, v, 2400, true);
  assert.deepEqual(wide[0], ["enter", "menu"]);
  assert.ok(wide.some(([k]) => k === "x") && wide.some(([k]) => k === "e"));
  assert.ok(wide.some(([k]) => k === "esc"), "back, in the layout slot");
  assert.ok(!M.footerKeys(row, v, 2400, false).some(([k]) => k === "esc"), "no back in a tab");
  const narrow = M.footerKeys(row, v, 700, true);
  assert.ok(narrow.length < wide.length);
  assert.deepEqual(narrow[0], ["enter", "menu"]);
  assert.ok(!wide.some(([k]) => k === "p"), "a disabled action is not offered");
  const pr = M.footerKeys(M.findRow(v, "pr:shop#80"), v, 2400, false);
  assert.equal(pr.filter(([k]) => k === "enter").length, 1, "enter once: the menu");
});

test("list keys: headers are skipped, keys run, the filter types", () => {
  const items = [{ header: true, label: "open" }, { id: "a", key: "1", label: "one" }, { id: "b", key: "x", label: "two", enabled: false }, { id: "c", key: "c", label: "three" }];
  assert.equal(M.firstEnabled(items), 1);
  assert.deepEqual(M.listKey("down", items, 1, {}), { type: "cursor", cursor: 2 });
  assert.deepEqual(M.listKey("up", items, 1, {}), { type: "cursor", cursor: 3 }, "wraps past the header");
  assert.equal(M.listKey("c", items, 1, {}).item.id, "c");
  assert.equal(M.listKey("x", items, 1, {}), null, "a disabled item's key does nothing");
  assert.equal(M.listKey("enter", items, 2, {}), null);
  assert.equal(M.listKey("esc", items, 1, {}).type, "close");
  assert.deepEqual(M.listKey("a", items, 1, { filterable: true, filter: "t" }), { type: "filter", filter: "ta" });
  assert.deepEqual(M.listKey("esc", items, 1, { filterable: true, filter: "t" }), { type: "filter", filter: "" });
  assert.equal(M.listKey("tab", items, 1, { tabs: true }).type, "tab");
});

test("act results: the JSON line, else the error text", () => {
  const ok = M.parseActResult('progress\n{"v":1,"ok":true,"message":"✓ up","tone":"good"}\n', "", 0);
  assert.deepEqual([ok.ok, ok.message, ok.tone], [true, "✓ up", "good"]);
  const force = M.parseActResult('{"v":1,"ok":false,"message":"unsaved work","tone":"warn","data":{"kind":"force","reason":"2 files changed"}}', "", 1);
  assert.equal(force.data.kind, "force");
  const crash = M.parseActResult("", "kitt: no such lane\n", 1);
  assert.deepEqual([crash.ok, crash.message, crash.tone], [false, "no such lane", "bad"]);
  assert.equal(M.bare("✓ up"), "up");
});

test("act args carry prompt, force and ticket only when set", () => {
  assert.deepEqual(M.actArgs({ action: "remove", row: "lane:s/x", force: true }), ["--herdr=app", "act", "--action", "remove", "--row", "lane:s/x", "--force"]);
  assert.deepEqual(M.actArgs({ action: "new:0:codex", input: "SCH-1", repo: "s", ticket: true, prompt: "go" }),
    ["--herdr=app", "act", "--action", "new:0:codex", "--input", "SCH-1", "--repo", "s", "--prompt", "go", "--ticket"]);
});

test("status line: this copy's act, then kitt's busy word, then results", () => {
  const view = { status: { text: "… up · x", tone: "warn" } };
  assert.equal(M.statusLine({ busy: "remove · x", local: null, view, now: 0 }).text, "remove · x");
  assert.deepEqual(M.statusLine({ busy: "", local: null, view, now: 0 }), { text: "up · x", tone: "warn", spin: true });
  const done = { status: { text: "✓ done", tone: "good" } };
  assert.equal(M.statusLine({ busy: "", local: { text: "mine", tone: "good", at: 1000 }, view: done, now: 2000 }).text, "mine");
  assert.equal(M.statusLine({ busy: "", local: { text: "mine", tone: "good", at: 0 }, view: done, now: 60000 }).text, "✓ done");
  assert.equal(M.statusLine({ busy: "", local: null, view: { status: { text: "" } }, now: 0 }), null);
});

test("watch events: view.json, its temp file, the folder, either slash", () => {
  assert.ok(M.isViewChange("C:\\Users\\a\\kitt\\ui\\view.json", "C:\\Users\\a\\kitt\\ui"));
  assert.ok(M.isViewChange("C:/Users/a/kitt/ui/.view.json.tmp123", "C:\\Users\\a\\kitt\\ui"));
  assert.ok(M.isViewChange("C:\\Users\\a\\kitt\\ui", "C:\\Users\\a\\kitt\\ui\\"));
  assert.ok(!M.isViewChange("C:\\Users\\a\\kitt\\ui\\serve.log", "C:\\Users\\a\\kitt\\ui"));
  assert.equal(M.dirOf("C:\\a\\ui\\view.json"), "C:\\a\\ui");
  assert.equal(M.joinPath("C:\\a", "mods"), "C:\\a\\mods");
  assert.equal(M.joinPath("/home/a/", "mods"), "/home/a/mods");
});

test("the layout slot: kitt's board beside main", () => {
  const tree = { type: "row", children: [{ id: "main", type: "block", content: { tab: "active" } }, { id: "kitt", type: "block", hidden: true, content: { mod: "kitt" } }] };
  assert.deepEqual(M.slotState(tree), { slot: true, shown: false, mainShown: true });
  tree.children[1].hidden = false;
  assert.equal(M.slotState(tree).shown, true);
  assert.equal(M.slotState({ type: "row", children: [] }).slot, false);
  assert.equal(M.slotState({ id: "kitt", content: { mod: "other" } }).slot, false);
});

test("colours: alpha, contrast, clear status tones, the rest from the theme", () => {
  assert.equal(M.withAlpha("#abc", "40"), "#aabbcc40");
  assert.equal(M.withAlpha("#112233ff", "40"), "#11223340");
  assert.equal(M.withAlpha("red", "40"), null);
  assert.equal(M.readableOn("#000000", ["#111111", "#eeeeee"]), "#eeeeee");
  const t = { foreground: "#fff", muted: "#888", ansi9: "#f55", ansi1: "#a00", done: "#0f0" };
  assert.equal(M.toneColor("bad", t, true), M.VIVID.dark.bad, "not the theme's muted red");
  assert.equal(M.toneColor("magenta", t, false), "#8250df", "merged is purple");
  assert.equal(M.toneColor("dim", t, true), "#888");
  assert.equal(M.toneColor("fg", t, true), "#fff");
});

test("toast text names the lanes that need you", () => {
  const v = M.parseView(golden).view;
  assert.match(M.attentionSummary(v), /needs you: 412-checkout/);
});

test("logo and QR rows become runs", () => {
  assert.deepEqual(M.logoRuns("ww..b"), [{ c: "w", n: 2 }, { c: ".", n: 2 }, { c: "b", n: 1 }]);
  assert.deepEqual(M.qrRuns("1100"), [{ dark: true, n: 2 }, { dark: false, n: 2 }]);
  assert.equal(M.LOGO.every((r) => r.length === M.LOGO[0].length), true);
});

test("the wordmark SVGs are the logo's pixel map, ki and tt", () => {
  const icons = path.join(here, "..", "mods", "kitt", "icons");
  // A checkout on Windows may hold the files with CRLF.
  const read = (name) => fs.readFileSync(path.join(icons, name), "utf8").replace(/\r\n/g, "\n");
  assert.equal(read("logo-ki.svg"), M.logoSVG("w"));
  assert.equal(read("logo-tt.svg"), M.logoSVG("b"));
  assert.equal(M.LOGO_BLUE, "#3b78ff");
});

test("a press on the tab bar above the board, not on its right end", () => {
  const bounds = { x: 300, y: 50, width: 1500, height: 900 };
  assert.ok(M.isTabBarPress({ x: 200, y: -20 }, bounds), "a tab");
  assert.ok(!M.isTabBarPress({ x: 1400, y: -20 }, bounds), "Files, Changes, the window buttons");
  assert.ok(!M.isTabBarPress({ x: 200, y: 30 }, bounds), "inside the board");
  assert.ok(!M.isTabBarPress({ x: -40, y: -20 }, bounds), "the sidebar");
  assert.ok(!M.isTabBarPress({ x: 200, y: -200 }, bounds), "far above");
  assert.ok(!M.isTabBarPress(undefined, bounds));
});

test("the kitt button clears the traffic lights only where they reach the tab row", () => {
  const mac = { platform: "macos", titlebar: "none", fullscreen: false };
  const tree = (sidebar) => ({ id: "root", traffic_lights: [16, 18], children: [sidebar] });
  assert.equal(M.lightsPadding(tree({ id: "sidebar", size: { px: 268 } }), mac, 1), 0, "sidebar open: the lights stay in it");
  assert.equal(M.lightsPadding(tree({ id: "sidebar", size: { px: 44 } }), mac, 1), 36, "folded to a rail: past the rail");
  assert.equal(M.lightsPadding(tree({ id: "sidebar", hidden: true, size: { px: 268 } }), mac, 1), 80, "hidden: all of them");
  assert.equal(M.lightsPadding(tree({ id: "sidebar", hidden: true }), mac, 2), 40, "zoomed: in zoomed px");
  assert.equal(M.lightsPadding(tree({ id: "sidebar", hidden: true }), { ...mac, fullscreen: true }, 1), 0, "full screen: no lights");
  assert.equal(M.lightsPadding(tree({ id: "sidebar", hidden: true }), { platform: "linux" }, 1), 0, "no Mac, no lights");
  assert.equal(M.lightsPadding({ id: "root" }, mac, 1), 0, "a layout without lights");
});

test("the backlog looks up a whole ticket key its list lacks", () => {
  const listed = [M.issueItem({ arg: "SLM-128", label: "SLM-128", title: "x", ticket: true, state: "Todo" }, "Todo")];
  const pattern = "^SLM-[0-9]+$";
  assert.equal(M.missingTicket(" slm-129 ", pattern, listed), "SLM-129");
  assert.equal(M.missingTicket("SLM-12", pattern, listed), "SLM-12");
  for (const f of ["SLM-128", "SLM-", "129", "", null]) assert.equal(M.missingTicket(f, pattern, listed), "");
  assert.equal(M.missingTicket("412", "", listed), "");
  assert.equal(listed[0].state, "");
  assert.equal(M.issueItem({ arg: "SLM-129", ticket: true, state: "Backlog" }, "Todo").state, "Backlog");
  assert.equal(M.backlogWords("Todo"), "issues in Todo");
  assert.equal(M.backlogWords(""), "open issues");
});

test("rails tie nested rows to their parent", () => {
  const of = (...d) => M.rails(d.map((depth) => ({ depth }))).map((r) => r.join("+"));
  assert.deepEqual(of(0, 1, 1, 0), ["", "tee", "end", ""]);
  assert.deepEqual(of(0, 1, 2, 1), ["", "tee", "line+end", "end"]);
  assert.deepEqual(of(0, 1, 2, 0, 1), ["", "end", "none+end", "", "end"]);
});

test("the golden view nests a family, and its menu has a graph", () => {
  const v = M.parseView(golden).view;
  const rows = M.boardEntries(v, {}).items.filter((i) => i.type === "row" && i.sec.id === "repo:app");
  assert.deepEqual(rows.map((i) => i.rails), [[], [], [], ["tee"], ["end"], [], []]);
  assert.deepEqual(rows.map((i) => i.stem), [false, false, true, false, false, false, false], "the line starts under the parent's icon");
  const prs = rows.at(-1).row.menu.graph;
  assert.deepEqual(prs.prs.map((n) => [n.id, n.state.state]), [["#21", "merged"], ["#22", "merged"]], "a ticket's merged pull requests alone are worth drawing");
  assert.equal(M.graphHeight(prs), 18 + 2 * M.NODE_H + 22);
  assert.equal(M.mix("#ffffff", "#000000", 0.5), "#808080");
  assert.equal(M.mix("red", "#000000", 0.5), "red");
  const g = M.findRow(v, "pr:app#31").menu.graph;
  assert.equal(g.tree.length, 4);
  for (const n of [...g.tree, ...g.stack, ...g.blocked_by]) assert.ok(g.actions.some((a) => a.id === n.action), n.id);
  assert.equal(M.findRow(v, "pr:shop#80").menu.graph, null);
});

test("a menu's graph goes above, beside, or away when the window is small", () => {
  assert.equal(M.menuPlan(250, 200, { w: 1500, h: 900 }).place, "above");
  assert.equal(M.menuPlan(690, 200, { w: 1500, h: 900 }).place, "side");
  const tight = M.menuPlan(400, 300, { w: 800, h: 660 });
  assert.ok(tight.place === "above" && tight.graphH < 300 && tight.height <= 600);
  assert.equal(M.menuPlan(560, 200, { w: 800, h: 660 }).place, "");
  assert.equal(M.menuPlan(300, 0, { w: 1500, h: 900 }).place, "");
});
