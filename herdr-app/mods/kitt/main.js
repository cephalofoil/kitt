// kitt in the herdr app: the lanes board, drawn from kitt's view.json.
// kitt decides everything (docs/principles.md 1): this draws, selects, maps keys
// and calls `kitt act` with the ids the view gave. Pure logic: ./model.js and
// ./settings.js (tested with node --test in herdr-app/tests); the look: ./ui.js.
//
// One mod, several views, by props().view (VIEWS below):
//   "toggle"   the kitt button beside the tab bar (a layout block kitt herdr install adds):
//              swaps the board in for the work area and back, and counts what needs you
//   "board"    the board: the hidden layout block "kitt" beside "main" (props.slot), or a tab
//   (none)     opened by mod.open (ctrl-shift-j, the palette): shows the board, then closes
//   "menu"     a row's menu, a dialog over the board (also: a prompt or a confirmation)
//   "new"      a new lane: typed, or picked from the backlog, then how to open it
//   "phone"    the phone's link and QR code after "to phone"
//   "settings" kitt's settings: `kitt config get/set/test`
// Dialogs hand their choice back through shared(PICK) and the mod command
// "kitt.pick"; the board copy that opened them (props.origin) runs it.
//
// The board finds kitt and its view in ./kitt.json, which kitt herdr install
// writes (the app's PATH need not hold kitt). view.json comes from `kitt serve`,
// which the board starts when it is not running; a change reaches the board as a
// watchFolder event (docs/principles.md 3), with a slow fallback timer.

import { View, div } from "gpui-kit";
import { v_flex, h_flex, ScrollHandle, InputState, Input } from "gpui-base";
import {
  props, home, appHome, exec, layout, checking, readTextFile, watchFolder, notify, openOverlay, closeOverlay,
  shared, setShared, nextCommand, run, panes, focused, window, settings,
} from "herdr";
import * as M from "./model.js";
import * as S from "./settings.js";
import {
  TEXT, ROW_H, metrics, paint, tint, Icon, Spinner, Text, Mono, Pill, KeyCap, Dot, Ring, Tile, Wordmark, Switch, Button, QR, Rail, Stem, Fan, lineColor,
} from "./ui.js";

const PICK = "kitt.pick";
const PENDING = "kitt.pending";
const TOASTER = "kitt.toaster";
const TOGGLE_PRESS = "kitt.toggle-press";
// The band at the bottom of the tab bar the tabs and its buttons stand in (sheet-tabs' TAB_HEIGHT).
const TAB_BAND = 35;
const ITEM_H = 35;
const HEAD_H = 24;

const VIEWS = {
  toggle: { init: "initToggle", render: "renderToggle" },
  board: { init: "initBoard", render: "renderBoard" },
  launcher: { init: "initLauncher", render: "renderLauncher" },
  menu: { init: "initMenu", render: "renderMenu" },
  new: { init: "initNew", render: "renderNew" },
  phone: { init: "initPhone", render: "renderPhone" },
  settings: { init: "initSettings", render: "renderSettings" },
};

const DIALOGS = new Set(["menu", "new", "phone", "settings"]);

const newId = () => `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`;

// ---- the layout slot ------------------------------------------------------------

/** The board in place of the work area (show) or the work area back. */
function showBoard(show) {
  if (show) {
    run("layout.hide", { id: "main" });
    run("layout.show", { id: "kitt" });
    run("kitt.focus");
  } else {
    run("layout.hide", { id: "kitt" });
    run("layout.show", { id: "main" });
  }
}

/** Show the board wherever it lives: the layout slot, its tab, or a new tab. */
function openBoard() {
  const slot = M.slotState(layout());
  if (slot.slot) { showBoard(true); return; }
  const pane = panes().find((x) => x.mod === "kitt");
  if (pane) run("tab.select", { id: pane.tab });
  else run("tab.new", { name: "kitt", mod: "kitt", props: { view: "board" } });
}

export default class Kitt extends View {
  init(_props, cx) {
    const p = props() || {};
    let mode = p.view;
    if (!VIEWS[mode]) mode = p.overlay ? "launcher" : "board";
    this.mode = mode;
    this.handle = cx.focus_handle();
    this.closed = false;
    this[VIEWS[mode].init](cx);
  }

  render(cx) {
    return this[VIEWS[this.mode].render](cx);
  }

  async close() {
    this.closed = true;
    // The app gives the keyboard back after a popup, not after a dialog: a kitt
    // dialog closing (esc, a choice, a press beside it) hands it to the board.
    if (DIALOGS.has(this.mode)) run("kitt.focus");
    try { if (this.watchP) this.watchP.cancel(); } catch (e) { /* gone */ }
    for (const s of [this.scroll, this.listScroll]) { try { if (s) s.release(); } catch (e) { /* gone */ } }
    for (const i of [this.input, this.edit && this.edit.input]) { try { if (i) i.release(); } catch (e) { /* gone */ } }
  }

  // ---- kitt itself --------------------------------------------------------------

  /** Where kitt is: ./kitt.json (written by kitt herdr install), else kitt on the PATH. */
  async loadConf() {
    const p = props() || {};
    if (p.binary) { this.binary = p.binary; this.viewFile = p.view_file || ""; return; }
    let conf = null;
    try { conf = JSON.parse(await readTextFile(M.joinPath(M.joinPath(appHome(), "mods"), "kitt/kitt.json"))); } catch (e) { conf = null; }
    this.binary = (conf && conf.binary) || "kitt";
    this.viewFile = (conf && conf.view) || "";
    if (!this.viewFile) {
      const st = await this.kitt(["serve", "--status"], 15000);
      try { this.viewFile = JSON.parse(st.stdout).view || ""; } catch (e) { this.viewFile = ""; }
    }
  }

  /** Run kitt; never rejects (a failure is { code: -1, stderr }). */
  async kitt(args, timeout = 60000) {
    try { return await exec(this.binary || "kitt", args, { timeout }); } catch (e) {
      return { code: -1, stdout: "", stderr: `kitt did not run: ${String((e && e.message) || e)}` };
    }
  }

  // ---- the feed: view.json, for the toggle and the board -----------------------

  initFeed(cx, startDaemon) {
    this.text = undefined; this.parsed = null; this.good = null;
    this.watching = false; this.reloadQueued = false; this.lastReload = 0; this.lastEnsure = 0;
    this.lastNeed = undefined; this.origin = newId(); this.daemonError = "";
    cx.spawn(async (cx) => {
      await this.loadConf();
      this.reload(cx);
      if (checking() || this.closed) return;
      this.watch(cx);
      if (startDaemon) this.ensureDaemon(cx, false);
    });
    if (!checking()) cx.timer.every(4000, (cx) => this.tick(cx, startDaemon));
  }

  view() {
    return this.good ? this.good.view : null;
  }

  reload(cx) {
    if (!this.viewFile) return;
    this.lastReload = Date.now();
    cx.spawn(async (cx) => {
      let text = null;
      try { text = await readTextFile(this.viewFile); } catch (e) { text = null; }
      if (this.closed || text === this.text) return;
      this.text = text;
      const parsed = M.parseView(text);
      // A file caught half written keeps the last good board.
      if (parsed.state === "invalid" && this.good) return;
      this.parsed = parsed;
      if (parsed.view) { this.good = parsed; this.applyView(parsed.view); }
      cx.notify();
    });
  }

  // One read for a burst of events (the temp file and its rename), 120 ms later.
  queueReload(cx) {
    if (this.reloadQueued) return;
    this.reloadQueued = true;
    cx.timer.after(120, (cx) => { this.reloadQueued = false; if (!this.closed) this.reload(cx); });
  }

  watch(cx) {
    if (this.watching || !this.viewFile) return;
    this.watching = true;
    const dir = M.dirOf(this.viewFile);
    cx.spawn(async (cx) => {
      // An idle watch can be reclaimed: read again whenever one starts.
      this.reload(cx);
      for (;;) {
        let paths;
        try {
          this.watchP = watchFolder(dir);
          paths = await this.watchP;
        } catch (e) { this.watching = false; return; }
        if (this.closed) return;
        if (!paths.length) continue;
        if (paths.some((x) => M.isViewChange(x, dir))) this.queueReload(cx);
      }
    });
  }

  // Every 4 s: a fallback read, the watch back if it ended, kitt serve back if it
  // stopped; nothing while the window is not shown.
  tick(cx, startDaemon) {
    if (this.closed) return;
    const w = window();
    if (w && w.visible === false) return;
    if (!this.watching) this.watch(cx);
    if (Date.now() - this.lastReload > 15000) this.reload(cx);
    const v = this.view();
    if (startDaemon && (!v || M.ageSeconds(v, Date.now()) > M.STALE_AFTER_S) && Date.now() - this.lastEnsure > 30000) this.ensureDaemon(cx, false);
    if (v) this.syncToaster();
    cx.notify();
  }

  ensureDaemon(cx, loud) {
    this.lastEnsure = Date.now();
    this.starting = true;
    cx.spawn(async (cx) => {
      const r = await this.kitt(["--herdr=app", "serve", "--detach"], 30000);
      this.starting = false;
      this.daemonError = r.code === 0 ? "" : M.parseActResult(r.stdout, r.stderr, r.code).message;
      if (loud) this.say(r.code === 0 ? "kitt serve runs" : this.daemonError, r.code === 0 ? "good" : "bad");
      this.watch(cx);
      cx.timer.after(800, (cx) => this.reload(cx));
      cx.notify();
    });
  }

  // One copy posts the toasts (the toggle if there is one, else a board): it
  // holds shared(TOASTER) and refreshes it; another takes over after 15 s.
  syncToaster() {
    const now = Date.now(), cur = shared(TOASTER);
    const mine = cur && cur.id === this.origin;
    const free = !cur || now - (Number(cur.at) || 0) > 15000;
    const preferred = this.mode === "toggle" || !(cur && cur.toggle);
    if (mine || (free && preferred) || (this.mode === "toggle" && cur && !cur.toggle)) {
      if (!mine || now - cur.at > 5000) setShared(TOASTER, { id: this.origin, at: now, toggle: this.mode === "toggle" });
      return true;
    }
    return false;
  }

  applyView(view) {
    if (!view.ready) return;
    const need = view.header.needs_me;
    if (this.lastNeed !== undefined && need > this.lastNeed && !checking() && this.syncToaster()) {
      notify({ title: "kitt", level: "warning", body: M.attentionSummary(view) || `${need} lanes need you`, action: { name: "kitt.show" } });
    }
    this.lastNeed = need;
  }

  // ---- the toggle: the kitt button beside the tab bar -----------------------------

  initToggle(cx) {
    this.initFeed(cx, true);
    if (checking()) return;
    cx.spawn(async (cx) => {
      for (;;) {
        const c = await nextCommand();
        if (this.closed) return;
        const slot = M.slotState(layout());
        const boardUp = slot.slot && slot.shown;
        if (c === "toggle") showBoard(!boardUp);
        else if (c === "show" && !boardUp) showBoard(true);
        else if ((c === "new" || c === "backlog" || c === "settings") && !boardUp) {
          // The board is not there yet: it takes this up when it starts.
          setShared(PENDING, { cmd: c, at: Date.now() });
          showBoard(true);
        }
        cx.notify();
      }
    });
  }

  renderToggle() {
    const p = paint(), t = p.t;
    const v = this.view();
    const slot = M.slotState(layout());
    const on = slot.slot && slot.shown;
    const need = v && v.ready ? v.header.needs_me : 0;
    const stale = !v || M.ageSeconds(v, Date.now()) > M.STALE_AFTER_S;
    const bad = p.color("bad");
    const tip = need ? `kitt · ${M.attentionSummary(v)}` : on ? "back to the terminals (ctrl-shift-j)" : "kitt: your lanes (ctrl-shift-j)";
    // Left of the tabs: on a Mac with the sidebar folded the traffic lights
    // reach here, so the button's block grows by what they take.
    const root = layout();
    const lights = M.lightsPadding(root, window(), (settings() || {}).zoom);
    const node = M.findNode(root, "kitt-toggle");
    const want = M.TOGGLE_WIDTH + lights;
    if (node && !checking() && !(node.size && node.size.px === want)) run("layout.resize", { id: "kitt-toggle", px: want });
    // Drawn as the tab bar draws its Files and Changes buttons (sheet-tabs): 28 high,
    // centred in the 35 px band the tabs stand in at the bottom of the bar, the
    // selected fill while the board shows.
    return h_flex().id("root").size_full().items_end().pl(Math.max(11, lights)).pr(0)
      .child(h_flex().h(TAB_BAND).flex_none().items_center()
        .child(h_flex().id("kitt-button").h(28).px(9).gap(6).flex_none().items_center().rounded(7).cursor_pointer()
          .when(on, (el) => el.bg(t.selected))
          .hover((s) => s.bg(t.hover))
          .tooltip(tip)
          // The board takes a press on the tab bar as "back to the terminals"; not this one.
          .on_mouse_down("left", () => setShared(TOGGLE_PRESS, Date.now()))
          .on_click((_e, cx) => { showBoard(!on); cx.notify(); })
          .child(div().opacity(on ? 1 : 0.86).child(Wordmark(t, 13)))
          .when(need > 0, (el) => el.child(h_flex().min_w(17).h(17).px(5).rounded(9).items_center().justify_center()
            .bg(bad).text_size(10.5).font_bold().text_color(M.readableOn(bad, [t.background, t.foreground])).child(String(need))))
          .when(need === 0 && stale && Boolean(this.good), (el) => el.child(Ring(t.muted, 6)))));
  }

  // ---- the launcher: mod.open (ctrl-shift-j, the palette) --------------------------

  initLauncher(cx) {
    if (checking()) return;
    cx.timer.after(10, () => {
      const slot = M.slotState(layout());
      if (slot.slot) showBoard(!slot.shown);
      else openBoard();
      closeOverlay((props() || {}).overlay);
    });
  }

  renderLauncher() {
    const p = paint(), t = p.t;
    return h_flex().size_full().gap(8).items_center().justify_center().rounded(10).bg(p.base)
      .child(Spinner(t.muted, 12)).child(Text("opening kitt…", t.muted, TEXT.small));
  }

  // ---- the board ------------------------------------------------------------------

  initBoard(cx) {
    const p = props() || {};
    this.slot = p.slot === true;
    this.scroll = ScrollHandle.new();
    this.selected = null; this.selIndex = 0; this.scrollTo = null;
    this.running = []; this.local = null; this.confirm = null; this.lastPick = "";
    this.size = null; this.where = "";
    // Folding as the person left it, by section id; a section not in it folds
    // as kitt says (a repo's pull requests start folded). The rows under a row
    // are in it too (M.kidsId); they start open. kitt.folded is the
    // older list of folded ids.
    this.fold = {};
    try {
      const fold = JSON.parse(localStorage.getItem("kitt.fold") || "null");
      if (fold && typeof fold === "object" && !Array.isArray(fold)) this.fold = fold;
      else for (const id of JSON.parse(localStorage.getItem("kitt.folded") || "[]")) this.fold[id] = true;
    } catch (e) { this.fold = {}; }
    this.initFeed(cx, true);
    this.handle.focus();
    if (checking()) return;
    cx.timer.after(400, (cx) => { this.takePending(); cx.notify(); });
    cx.spawn(async (cx) => {
      for (;;) {
        const c = await nextCommand();
        if (this.closed) return;
        if (c === "pick") this.takePick(cx);
        else if (this.active()) this.command(c, cx);
        cx.notify();
      }
    });
  }

  /** Does this copy answer commands: the shown slot, or a tab when there is no slot. */
  active() {
    const slot = M.slotState(layout());
    return this.slot ? slot.shown : !slot.slot;
  }

  command(c, cx) {
    if (c === "focus" || c === "show") { this.handle.focus(); this.scrollTo = this.selected; return; }
    if (c === "toggle" || c === "back") { this.goBack(); return; }
    if (c === "new") this.openNew("input");
    else if (c === "backlog") this.openNew("backlog");
    else if (c === "settings") this.openSettings();
    else if (c === "refresh") this.runBoard(cx, { id: "refresh", label: "refresh", enabled: true });
    else if (c.startsWith("key-")) this.handleKey(c.slice(4), cx);
  }

  takePending() {
    const pend = shared(PENDING);
    if (!pend || Date.now() - (Number(pend.at) || 0) > 6000) return;
    setShared(PENDING, null);
    if (pend.cmd === "new") this.openNew("input");
    else if (pend.cmd === "backlog") this.openNew("backlog");
    else if (pend.cmd === "settings") this.openSettings();
  }

  // The tab bar keeps the tab that was open marked while the board covers it,
  // and picking that tab again changes nothing the app reports. So a press on
  // the tab bar above the board (a tab, +) takes the board away: the tab picked
  // shows. The kitt button marks its own presses (TOGGLE_PRESS); those it handles.
  pressOutside(e, cx) {
    if (!this.slot || e.button !== "left" || !M.isTabBarPress(e.local_position, e.bounds)) return;
    cx.timer.after(60, () => {
      const pressed = Number(shared(TOGGLE_PRESS)) || 0;
      if (Date.now() - pressed < 500) return;
      if (M.slotState(layout()).shown) showBoard(false);
    });
  }

  goBack() {
    const slot = M.slotState(layout());
    if (this.slot && slot.shown) showBoard(false);
  }

  say(text, tone) {
    this.local = { text: M.bare(text), tone: tone || "fg", at: Date.now() };
  }

  /** A row's action: its prompt or confirmation first, then kitt act. */
  runAction(cx, row, action, extra = {}) {
    if (!row || !action) return;
    if (!action.enabled) { this.say(action.why || `${action.label}: not now`, "warn"); return; }
    if (action.ask && !extra.prompt) { this.openMenu(row, { ask: action.id }); return; }
    if (action.confirm && !extra.confirmed) { this.confirm = { row, action, text: action.confirm, extra: { ...extra, confirmed: true } }; return; }
    this.act(cx, { action: action.id, row: row.id, prompt: extra.prompt, force: extra.force }, M.busyLabel(action, row), row, action);
  }

  /** A board action (refresh, new, backlog, all). */
  runBoard(cx, action) {
    if (!action.enabled) { this.say(action.why || `${action.label}: not now`, "warn"); return; }
    if (action.id === "new") this.openNew("input");
    else if (action.id === "backlog") this.openNew("backlog");
    else if (action.id === "refresh" && !this.view()) this.ensureDaemon(cx, true);
    else this.act(cx, { action: action.id }, action.id === "refresh" ? "refreshing" : action.label);
  }

  act(cx, req, label, row, action) {
    const token = newId();
    this.running.push({ token, label });
    cx.spawn(async (cx) => {
      const r = await this.kitt(M.actArgs(req), 600000);
      this.running = this.running.filter((x) => x.token !== token);
      if (this.closed) return;
      const res = M.parseActResult(r.stdout, r.stderr, r.code);
      this.say(res.message || (res.ok ? `${label}: done` : `${label}: failed`), res.tone);
      const data = res.data || {};
      if (data.kind === "force" && row && action) {
        this.confirm = { row, action, text: `${data.reason}: remove anyway?`, danger: true, extra: { confirmed: true, force: true } };
      } else if (data.kind === "phone") this.openPhone(data);
      this.reload(cx);
      cx.notify();
    });
  }

  takePick(cx) {
    const pk = shared(PICK);
    if (!pk || pk.origin !== this.origin || pk.nonce === this.lastPick) return;
    this.lastPick = pk.nonce;
    const v = this.view();
    if (pk.kind === "action") {
      const row = M.findRow(v, pk.row) || { id: pk.row, menu: { title: pk.title || "" }, actions: [] };
      this.runAction(cx, row, pk.action, { prompt: pk.prompt, confirmed: pk.confirmed === true });
    } else if (pk.kind === "run") this.act(cx, pk.req, pk.label);
    else if (pk.kind === "row") {
      const row = M.findRow(v, pk.row);
      if (row) { this.selected = row.id; this.scrollTo = row.id; this.openMenu(row); }
    }
    this.handle.focus();
  }

  // ---- dialogs ----------------------------------------------------------------------

  dims() {
    const f = metrics();
    return { w: this.size ? this.size.width / f.zoom : 1200, h: this.size ? this.size.height / f.zoom : 800 };
  }

  openMenu(row, opts = {}) {
    if (!row || !row.menu) return;
    const menu = row.menu;
    const plan = M.menuPlan(this.menuHeight(menu), M.graphHeight(menu.graph), this.dims());
    openOverlay({
      mod: "kitt", kind: "dialog", frame: "none", modal: Boolean(opts.ask), width: plan.width, height: plan.height,
      props: { view: "menu", plan, origin: this.origin, binary: this.binary, row: row.id, menu, ask: opts.ask || "" },
    });
  }

  openNew(start) {
    const v = this.view();
    const nl = v ? v.new_lane : { repos: [], repo: "" };
    openOverlay({
      mod: "kitt", kind: "dialog", frame: "none", modal: true, width: 720, height: Math.min(start === "backlog" ? 600 : 520, this.dims().h - 60),
      props: { view: "new", start, origin: this.origin, binary: this.binary, repos: nl.repos, repo: nl.repo, key_pattern: nl.key_pattern, hint: nl.hint },
    });
  }

  openPhone(data) {
    openOverlay({ mod: "kitt", kind: "dialog", frame: "none", width: 640, height: 440, props: { view: "phone", data } });
  }

  openSettings() {
    const d = this.dims();
    const row = M.findRow(this.view(), this.selected);
    const repo = row ? row.id.replace(/^[a-z]+:/, "").split(/[/#]/)[0] : "";
    openOverlay({
      mod: "kitt", kind: "dialog", frame: "none", modal: true,
      width: Math.round(Math.max(760, Math.min(1040, d.w - 40))), height: Math.round(Math.max(500, Math.min(700, d.h - 40))),
      props: { view: "settings", binary: this.binary, repo },
    });
  }

  // ---- keys -------------------------------------------------------------------------

  boardKeyDown(e, cx) {
    const k = M.keyName(e);
    if (!k) return;
    if (this.handleKey(k, cx)) { cx.stop_propagation(); cx.notify(); }
  }

  handleKey(k, cx) {
    const v = this.view();
    if (this.confirm) {
      const c = this.confirm;
      if (k === "y" || k === "enter") { this.confirm = null; this.runAction(cx, c.row, c.action, c.extra); }
      else if (k === "n" || k === "esc") { this.confirm = null; this.say("kept", "dim"); }
      return true;
    }
    const ids = this.visibleIds || [];
    const row = M.findRow(v, this.selected);
    const cmd = M.boardKey(k, row, v);
    if (!cmd) return false;
    switch (cmd.type) {
      case "move": this.select(M.moveSelection(ids, this.selected, cmd.by)); break;
      case "first": this.select(ids[0] || null); break;
      case "last": this.select(ids[ids.length - 1] || null); break;
      case "menu": this.openMenu(row); break;
      case "action": this.runAction(cx, row, cmd.action); break;
      case "board": this.runBoard(cx, cmd.action); break;
      case "settings": this.openSettings(); break;
      case "back": this.goBack(); break;
      case "fold": case "unfold": {
        const to = M.foldTarget(v, this.secOf && this.secOf[this.selected], this.fold, cmd.type === "fold" ? "left" : "right", this.selected);
        if (!to) return false;
        this.setFold(to.id, !to.open);
        if (to.select) { this.select(to.select); break; }
        // Opened: onto its first row. Closed: the selection moves on by itself.
        const sec = to.open && v.sections.find((s) => s.id === to.id);
        if (sec && sec.rows.length) this.select(sec.rows[0].id);
        break;
      }
      default: return false;
    }
    return true;
  }

  select(id) {
    if (!id) return;
    this.selected = id;
    this.scrollTo = id;
  }

  // A section into view, open, its first row selected.
  jumpTo(id) {
    const v = this.view();
    const sec = v && v.sections.find((s) => s.id === id);
    if (!sec) return;
    if (M.isClosed(sec, this.fold)) this.setFold(id, false);
    if (sec.rows.length) this.select(sec.rows[0].id);
  }

  toggleFold(sec) {
    this.setFold(sec.id, !M.isClosed(sec, this.fold));
  }

  setFold(id, closed) {
    this.fold[id] = closed;
    try { localStorage.setItem("kitt.fold", JSON.stringify(this.fold)); } catch (e) { /* kept for this run */ }
  }

  // ---- drawing the board ---------------------------------------------------------------

  renderBoard() {
    const f = metrics(), p = paint(), t = p.t;
    const widthPx = this.size ? this.size.width / f.zoom : 1200;
    // A tab or space picked while the board covers the work area: the work area back.
    const fc = focused();
    const where = fc ? `${fc.space}/${fc.tab}` : "";
    if (this.slot && this.where && where !== this.where && M.slotState(layout()).shown) showBoard(false);
    this.where = where;
    const v = this.view();
    let body;
    if (!v) body = [this.renderState(p)];
    else {
      // A row asked for (from a dialog, a toast) is shown, also under a folded one.
      if (this.scrollTo) for (const id of M.hiddenBy(v, this.scrollTo, this.fold)) this.setFold(id, false);
      const e = M.boardEntries(v, this.fold);
      this.secOf = e.secOf;
      this.visibleIds = e.ids;
      const sel = M.keepSelection(e.ids, this.selected, this.selIndex);
      if (sel !== this.selected) this.selected = sel;
      if (sel) this.selIndex = e.ids.indexOf(sel);
      if (this.scrollTo && e.reveal[this.scrollTo] !== undefined) this.scroll.scroll_to_item(e.reveal[this.scrollTo]);
      this.scrollTo = null;
      const cols = {};
      const colsOf = (sec) => cols[sec.id] || (cols[sec.id] = M.fitColumns(sec.columns || v.columns, widthPx - 36 - (sec.parent ? 24 : 0)));
      body = e.items.map((it) => {
        if (it.type === "head") return it.child ? this.childHead(it.sec, it.closed, f, p) : this.sectionHead(it.sec, it.closed, f, p);
        if (it.type === "colhead") return this.columnHead(colsOf(it.sec), it.sec, p);
        if (it.type === "note") return this.noteLine(it.sec, f, p);
        return this.rowEl(it.row, colsOf(it.sec), f, p, it.sec, it.rails, it.stem, it.kids);
      });
      if (v.ready && !e.ids.length && !v.sections.some((s) => s.note)) body = [this.emptyState(v, f, p)];
    }
    // A line keeps its height: shrunk to fit, the lines would only spill out
    // of the area, which then has nothing to scroll (and ↓ goes off screen).
    body = body.map((el) => (el && typeof el.flex_none === "function" ? el.flex_none() : el));
    return v_flex().id("root").track_focus(this.handle).size_full().min_h(0).overflow_hidden()
      .bg(p.base).text_color(t.foreground).text_size(TEXT.row)
      .on_size_change((size, cx) => { this.size = size; cx.notify(); })
      .on_mouse_down("left", () => this.handle.focus())
      .on_mouse_down_out((e, cx) => this.pressOutside(e, cx))
      .on_key_down((e, cx) => this.boardKeyDown(e, cx))
      .child(this.boardHeader(v, widthPx, f, p))
      .child(v_flex().id("board-lines").flex_1().min_h(0).overflow_y_scrollbar().track_scroll(this.scroll)
        .on_size_change((_s, cx) => { this.scrollTo = this.selected; cx.notify(); })
        .px(12).pt(6).pb(12).children(body))
      .child(this.boardFooter(v, widthPx, f, p));
  }

  renderState(p) {
    const t = p.t, parsed = this.parsed;
    let lead = Spinner(t.muted, 14), text = "starting kitt…", sub = "kitt serve reads your lanes; the first time takes a few seconds";
    if (parsed && parsed.state === "version") { lead = Dot(p.color("warn")); text = "this mod and kitt do not match"; sub = `${parsed.error}: run kitt herdr install`; }
    else if (parsed && parsed.state === "invalid") { lead = Dot(p.color("bad")); text = "view.json does not read"; sub = parsed.error; }
    else if (this.daemonError) { lead = Dot(p.color("bad")); text = "kitt serve does not start"; sub = this.daemonError; }
    return v_flex().pt(60).gap(8).items_center()
      .child(h_flex().gap(10).items_center().child(lead).child(Text(text, t.foreground, TEXT.title)))
      .child(Text(sub, t.muted, TEXT.small));
  }

  emptyState(v, f, p) {
    const t = p.t, accent = p.color("accent");
    const can = v.board.find((a) => a.id === "new");
    return v_flex().pt(70).gap(12).items_center()
      .child(Wordmark(t, 44))
      .child(div().h(6))
      .child(Text(v.header.repos.length ? "No lanes yet" : "No repo yet", t.foreground, TEXT.head).font_semibold())
      .child(Text(v.header.repos.length ? "A lane is a worktree for one ticket, with its own ports, agent and proof." : "Run kitt repo add inside a repo, or add one in Settings.", t.muted, TEXT.small))
      .child(h_flex().gap(8).pt(6)
        .when(Boolean(can && can.enabled), (el) => el.child(Button("e-new", "New lane", p, () => this.openNew("input"), { icon: "plus", key: "n", primary: true, color: accent })))
        .when(Boolean(can && can.enabled), (el) => el.child(Button("e-backlog", "From the backlog", p, () => this.openNew("backlog"), { icon: "backlog", key: "b" })))
        .child(Button("e-settings", "Settings", p, () => this.openSettings(), { icon: "gear", key: "," })));
  }

  boardHeader(v, widthPx, f, p) {
    const t = p.t, accent = p.color("accent");
    const h = v ? v.header : null;
    const plan = M.headerPlan(v, widthPx);
    const need = h && v.ready ? h.needs_me : 0;
    const age = v ? M.ageSeconds(v, Date.now()) : Infinity;
    const stale = Boolean(v) && age > M.STALE_AFTER_S;
    const board = (id) => (v ? v.board.find((a) => a.id === id) : null) || { id, enabled: false, label: id };
    let right;
    if (v && v.refreshing) right = h_flex().gap(6).items_center().child(Spinner(t.muted, 12)).child(Text("refreshing", t.muted, TEXT.meta));
    else if (stale) right = div().id("stale").tooltip("kitt serve has not written for a while; r starts it again").child(Pill("kitt stopped", p.color("warn"), { icon: "warning", fixed: true }));
    else if (v) right = Text(`updated ${M.clock(v.generated_at)}`, t.muted, TEXT.meta);
    else right = div();
    const showAll = board("all");
    return h_flex().flex_none().h(52).px(16).gap(10).items_center().border_b(1).border_color(t.border).min_w(0)
      .when(plan.logo, (el) => el.child(div().pr(4).child(Wordmark(t, 17))))
      .child(need > 0
        ? Pill(need === 1 ? "1 lane needs you" : `${need} lanes need you`, p.color("bad"), { icon: "warning", bold: true, fixed: true })
        : Pill(h ? M.plural(h.lanes, "lane", "lanes") : "lanes", t.muted, { icon: "lanes", fixed: true }))
      .when(Boolean(plan.waiting && h && v.ready), (el) => el.child(Pill(need > 0 ? `${h.waiting - need} more waiting for you` : `${h.waiting} waiting for you`, p.color("warn"), { fixed: true })))
      .when(Boolean(plan.stack && h.stack), (el) => el.child(div().id("chip-stack").tooltip(h.stack.reason || "holds the shared stack")
        .child(Pill(`stack · ${h.stack.lane}`, p.color("warn"), { icon: "lock" }))))
      .when(Boolean(plan.phone && h.phone), (el) => el.child(div().id("chip-phone").tooltip(h.phone.lane ? `the phone follows ${h.phone.lane}` : "the phone")
        .child(Pill(h.phone.text, p.color(h.phone.tone), { icon: "phone" }))))
      .when(Boolean(plan.emulator && h.emulator), (el) => el.child(div().id("chip-emu").tooltip("the lane the emulator shows")
        .child(Pill(h.emulator, p.color("cyan"), { icon: "emulator" }))))
      .when(Boolean(plan.prs && h.prs_without_lane), (el) => el.child(h_flex().id("chip-mine").flex_none().h(22).px(8).gap(5).items_center().rounded(6)
        .border_1().border_color(t.border).cursor_pointer().hover((st) => st.bg(t.hover)).tooltip("your pull requests in other repos, and those that ask your review")
        .on_click((_e, cx) => { this.jumpTo("mine"); cx.notify(); })
        .child(Icon("pr", 12).text_color(t.muted)).child(Text(M.plural(h.prs_without_lane, "PR elsewhere", "PRs elsewhere"), t.muted, TEXT.meta))))
      .child(div().flex_1())
      .child(right)
      .child(Button("b-all", "", p, (cx) => this.runBoard(cx, showAll), { icon: h && h.showing_all ? "eye-off" : "eye", tooltip: `${showAll.label} (t)`, off: !v }))
      .child(Button("b-refresh", "", p, (cx) => this.runBoard(cx, board("refresh")), { icon: "refresh", tooltip: "refresh (r)", spin: Boolean(v && v.refreshing) }))
      .child(Button("b-backlog", widthPx > 980 ? "Backlog" : "", p, () => this.openNew("backlog"), { icon: "backlog", key: widthPx > 980 ? "b" : "", tooltip: "the repo's open issues (b)", off: !board("backlog").enabled }))
      .child(Button("b-new", "New", p, () => this.openNew("input"), { icon: "plus", key: "n", primary: true, color: accent, off: !board("new").enabled }))
      .child(Button("b-gear", "", p, () => this.openSettings(), { icon: "gear", tooltip: "Settings (,)" }));
  }

  // A repo: its tile, name, where its tickets are, and its counts (what waits
  // for you as a pill). A repo without lanes is one quiet line. Your pull
  // requests get the PR tile.
  sectionHead(sec, closed, f, p) {
    const t = p.t;
    const name = sec.title || sec.id;
    const empty = !sec.rows.length;
    // No letter tile: the name says which repo. Your PRs get the PR icon.
    const tile = sec.kind === "mine" ? Icon("pr", 14).text_color(t.muted) : div();
    const el = h_flex().id(`sec-${sec.id}`).flex_none().h(empty ? 32 : 38).mt(empty ? 2 : 8).px(6).gap(9).items_center().rounded(7).min_w(0)
      .child(div().w(14).flex_none().when(!empty, (e) => e.child(Icon(closed ? "chevron-right" : "chevron-down", 14).text_color(t.muted))))
      .child(tile)
      .child(div().flex_none().text_size(TEXT.head).font_semibold().text_color(empty ? t.muted : t.foreground).child(name))
      // What waits for you stays by the name; the counts and the tracker go right.
      .children(sec.meta.filter((m) => m.tone !== "dim" && m.tone !== "fg").map((m) => Pill(m.text, p.color(m.tone), { bold: true, fixed: true })))
      .when(Boolean(sec.subtitle), (e) => e.child(Text(sec.subtitle, t.muted, TEXT.small)))
      .when(empty && Boolean(sec.empty), (e) => e.child(Text(sec.empty, t.muted, TEXT.small)))
      .child(div().flex_1())
      .children(sec.meta.filter((m) => m.tone === "dim" || m.tone === "fg").map((m) => Text(m.text, t.muted, TEXT.small).flex_none()))
      .when(Boolean(sec.tracker), (e) => e.child(this.trackerChip(sec.tracker, p)));
    if (empty) return el;
    return el.cursor_pointer().hover((st) => st.bg(t.hover))
      .on_click((e, cx) => { if (e && e.click_count > 1) return; this.toggleFold(sec); cx.notify(); });
  }

  // Where a repo's tickets are: GitHub issues or Linear.
  trackerChip(tracker, p) {
    const t = p.t;
    const linear = tracker === "linear";
    return h_flex().id(`trk-${tracker}`).flex_none().h(20).px(7).gap(5).items_center().rounded(5).border_1().border_color(t.border)
      .tooltip(linear ? "this repo's tickets are on Linear" : "this repo's tickets are GitHub issues")
      .child(Icon(linear ? "ticket" : "issue", 12).text_color(p.color(linear ? "magenta" : "good")))
      .child(Text(linear ? "Linear" : "GitHub issues", t.muted, TEXT.meta));
  }

  // A repo's open pull requests, under it: one line that unfolds them.
  childHead(sec, closed, f, p) {
    const t = p.t;
    return h_flex().id(`sec-${sec.id}`).flex_none().h(30).ml(30).px(6).gap(8).items_center().rounded(7).min_w(0)
      .cursor_pointer().hover((st) => st.bg(t.hover))
      .on_click((e, cx) => { if (e && e.click_count > 1) return; this.toggleFold(sec); cx.notify(); })
      .child(Icon(closed ? "chevron-right" : "chevron-down", 13).text_color(t.muted))
      .child(Icon("pr", 13).text_color(t.muted))
      .child(Text(sec.title, t.foreground, TEXT.small).font_medium())
      .child(Text(closed ? "→ shows them" : sec.subtitle, t.muted, TEXT.meta))
      .child(div().flex_1());
  }

  columnHead(cols, sec, p) {
    const t = p.t;
    return h_flex().flex_none().h(22).px(8).gap(10).items_center().when(Boolean(sec.parent), (e) => e.ml(24))
      .children(cols.map((c) => this.cellBox(c, Text((c.title || "").toUpperCase(), t.muted, TEXT.label))));
  }

  cellBox(c, el) {
    return c.px ? div().w(c.px).flex_none().min_w(0).flex().items_center().child(el) : div().flex_1().min_w(0).flex().items_center().child(el);
  }

  noteLine(sec, f, p) {
    const t = p.t;
    return h_flex().id(`note-${sec.id}`).flex_none().h(30).px(36).gap(8).items_center()
      .child(Text(sec.note, t.muted, TEXT.small));
  }

  rowEl(row, cols, f, p, sec, rails, stem, kids) {
    const t = p.t, on = row.id === this.selected;
    const el = h_flex().id(`row-${row.id}`).flex_none().h(ROW_H).px(8).gap(10).items_center().rounded(7).min_w(0).relative()
      .when(Boolean(sec && sec.parent), (e) => e.ml(24))
      .when(on, (e) => e.bg(t.selected))
      .hover((s) => s.bg(on ? t.selected : t.hover))
      .on_mouse_down("left", (e, cx) => {
        this.handle.focus();
        this.selected = row.id;
        if (e && e.click_count === 2) this.openMenu(row);
        cx.notify();
      })
      .on_mouse_down("right", (_e, cx) => { this.selected = row.id; this.openMenu(row); cx.notify(); });
    const cell = (id) => (rails && (rails.length || stem) ? this.nestedCell(id, row, f, p, rails, stem) : this.cellEl(id, row, f, p));
    return el.children(cols.map((c) => this.cellBox(c, kids && c.id === "ticket"
      ? h_flex().gap(4).items_center().min_w(0).child(cell(c.id)).child(this.kidsToggle(row, kids, f, p)) : cell(c.id))));
  }

  // Folds the rows under a row. Folded it says how many there are, in the colour
  // of what waits for you when one of them does.
  kidsToggle(row, kids, f, p) {
    const t = p.t, n = kids.ids.length, warn = kids.closed && kids.waiting > 0, color = warn ? p.color("bad") : t.muted;
    const what = kids.closed ? `show ${n} under it${warn ? `, ${kids.waiting} waiting for you` : ""} (→)` : `fold ${n} under it (←)`;
    return h_flex().id(`kids-${row.id}`).flex_none().h(20).px(3).gap(2).items_center().rounded(5).cursor_pointer().tooltip(what)
      .hover((s) => s.bg(tint(t.muted, "33")))
      .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
      .on_click((_e, cx) => { cx.stop_propagation(); this.handle.focus(); this.setFold(kids.fold, !kids.closed); this.selected = row.id; cx.notify(); })
      .child(Icon(kids.closed ? "chevron-right" : "chevron-down", 12).text_color(color))
      .when(kids.closed, (el) => el.child(Mono(String(n), color, f, TEXT.meta)));
  }

  // A sub-issue's row: the line from its parent where its icon would be, and the
  // icon in front of its ticket, so every other column stays where it is.
  nestedCell(id, row, f, p, rails, stem) {
    const color = lineColor(p);
    const icon = () => (stem ? Stem(this.cellEl("icon", row, f, p), color, ROW_H) : this.cellEl("icon", row, f, p));
    if (!rails.length) return id === "icon" ? icon() : this.cellEl(id, row, f, p);
    if (id === "icon") return Rail(rails[0], color, ROW_H, 28);
    if (id !== "ticket") return this.cellEl(id, row, f, p);
    return h_flex().gap(7).items_center().min_w(0)
      .children(rails.slice(1).map((r) => Rail(r, color, ROW_H, 18)))
      .child(icon()).child(this.cellEl("ticket", row, f, p));
  }

  // The title, and at its end the one thing kitt says of what the row hangs
  // together with: what blocks it, the pull request it is on, its sub-issues.
  titleEl(row, p) {
    const t = p.t, cell = row.cells.title, kin = row.cells.kin;
    let title = Text(cell.text, row.kind === "worktree" || (row.kind === "ticket" && cell.tone === "dim") ? t.muted : t.foreground, TEXT.row);
    if (cell.bold && row.kind === "ticket") title = title.font_semibold();
    if (!kin || !kin.text) return title;
    return h_flex().gap(8).items_center().min_w(0).child(title.flex_shrink(1))
      .child(kin.state === "blocked" ? Pill(kin.text, p.color(kin.tone), { h: 20, icon: "lock", fixed: true })
        : Text(kin.text, t.muted, TEXT.meta).flex_none());
  }

  cellEl(id, row, f, p) {
    const t = p.t;
    if (id === "status") return this.statusEl(row, f, p);
    if (id === "marks") return this.marksEl(row, p);
    const cell = row.cells[id];
    if (!cell || (!cell.text && id !== "mark" && id !== "icon")) return div();
    const color = p.color(cell.tone);
    // A pill draws its own mark: the text's trailing ✓ or ✗ goes.
    const plain = cell.text.replace(/\s*[✓✗]$/, "");
    switch (id) {
      case "mark":
        switch (cell.state) {
          case "blocked": return Dot(p.color("bad"), 8);
          case "working": return Spinner(p.color("warn"), 11);
          case "done": return Dot(p.color("good"), 8);
          case "idle": return Ring(t.muted, 8);
          case "pr": return Ring(t.border, 6);
          default: return Ring(t.border, 6);
        }
      case "icon": {
        const icon = { issue: "issue", linear: "ticket", main: "home", review: "review", pr: "pr", lane: "branch", worktree: "folder" }[cell.state] || "branch";
        return div().id(`ic-${row.id}`).flex_none().tooltip(cell.text || cell.state).child(Icon(icon, 14).text_color(cell.tone === "dim" ? t.muted : color));
      }
      case "ticket":
        // No ticket: the lane's name, cut short by kitt.
        if (cell.state === "lane") return div().id(`tk-${row.id}`).min_w(0).tooltip(`lane ${row.cells.name ? row.cells.name.text : ""}`).child(Mono(cell.text, t.foreground, f, TEXT.mono));
        // A pull request the tracker has no ticket for: said quietly, a click gives it one.
        if (cell.state === "none") return this.linkEl(row, cell, "", Text(cell.text, t.muted, TEXT.small), p);
        return this.linkCell(row, cell, "", f, p);
      case "state": {
        // The ticket's status in its tracker, coloured by what it means.
        const c = this.stateColor(cell.state, p);
        return h_flex().gap(6).items_center().min_w(0).child(this.stateMark(cell.state, p))
          .child(Text(cell.text, cell.state === "todo" || cell.state === "backlog" || cell.state === "canceled" ? t.muted : c, TEXT.small));
      }
      case "name": {
        const m = Mono(cell.text, row.kind === "worktree" ? t.muted : t.foreground, f, TEXT.mono);
        return h_flex().gap(7).items_center().min_w(0).child(cell.bold ? m.font_semibold() : m).child(this.marksEl(row, p));
      }
      case "number": case "ref": case "pr": return this.prEl(row, cell, f, p);
      case "who": return h_flex().gap(5).items_center().min_w(0).child(Icon("person", 12).text_color(t.muted)).child(Text(cell.text, t.muted, TEXT.small));
      case "role": return Text(cell.text, cell.state === "author" ? t.muted : color, TEXT.small);
      case "title": return this.titleEl(row, p);
      case "branch": return Mono(cell.text, t.muted, f, TEXT.meta);
      case "apps": return Text(cell.text, color, TEXT.meta);
      case "proof": {
        const icon = /pass/.test(cell.state) ? "check" : /fail|missing/.test(cell.state) ? "x" : cell.state === "running" || cell.state === "installing" ? "spinner" : "circle";
        return this.linkEl(row, cell, "", Pill(plain, color, { h: 20, size: TEXT.meta, icon, spin: icon === "spinner" }), p);
      }
      default: return Text(cell.text, color, TEXT.meta);
    }
  }

  stateColor(state, p) {
    return { progress: p.color("warn"), review: p.color("accent"), done: p.color("good") }[state] || p.t.muted;
  }

  stateMark(state, p) {
    if (state === "canceled") return Icon("x", 11).text_color(p.t.muted);
    const c = this.stateColor(state, p);
    return state === "done" ? Icon("check", 12).text_color(c) : state === "review" ? Icon("review", 12).text_color(c) : Ring(c, 8);
  }

  // A number that is a link (the ticket, the PR): plain text like the rest of the row.
  linkCell(row, cell, before, f, p) {
    return this.linkEl(row, cell, before, Mono(cell.text, p.t.foreground, f, TEXT.mono), p);
  }

  // A pull request's number: a draft is quiet, with the draft mark before it, so it is one at a glance.
  prEl(row, cell, f, p) {
    const state = row.cells.pr ? row.cells.pr.state : cell.state;
    const tip = { merged: "merged · ", closed: "closed · ", draft: "a draft · " }[state] || "";
    if (state !== "draft") return this.linkCell(row, cell, tip, f, p);
    const t = p.t;
    return this.linkEl(row, cell, tip, h_flex().gap(4).items_center().min_w(0)
      .child(Icon("draft", 11).text_color(t.muted)).child(Mono(cell.text, t.muted, f, TEXT.mono)), p);
  }

  // A cell that opens something: kitt names the row's action a click runs
  // (cell.action), and so where it opens; the hover says it.
  linkEl(row, cell, before, m, p) {
    const t = p.t;
    const act = M.cellAction(row, cell);
    if (!act) return m;
    return div().id(`${act.id}-${cell.text}-${row.id}`).min_w(0).cursor_pointer().rounded(4).px(3).ml(-3)
      .hover((st) => st.bg(t.hover))
      .tooltip(`${before}${act.detail || act.label}`)
      .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
      .on_click((_e, cx) => { cx.stop_propagation(); this.runAction(cx, row, act); cx.notify(); })
      .child(m);
  }

  // STATUS: the agent's state, then what the row waits for
  // (coloured when it is on you), then the git counts.
  statusEl(row, f, p) {
    const t = p.t, s = M.statusOf(row);
    const parts = [];
    if (s.agent) {
      const a = s.agent;
      if (a.state === "blocked") parts.push(Pill(a.label, p.color("bad"), { bold: true, fixed: true, h: 20, size: TEXT.meta }));
      else if (a.state === "done") parts.push(h_flex().flex_none().gap(5).items_center().child(Dot(p.color("good"), 7)).child(Text(a.label, p.color("good"), TEXT.small)));
      else if (a.state === "working") parts.push(h_flex().flex_none().gap(5).items_center().child(Spinner(p.color("warn"), 11)).child(Text(a.label, p.color("warn"), TEXT.small)));
    }
    if (s.wait && (s.wait.state === "merged" || s.wait.state === "closed")) {
      const merged = s.wait.state === "merged";
      parts.push(Pill(s.wait.text, merged ? p.color("magenta") : t.muted, { icon: merged ? "merged" : "x", fixed: true, h: 20, size: TEXT.meta, alpha: merged ? "4d" : "33" }));
    } else if (s.wait) {
      const color = s.wait.state === "me" || s.wait.state === "ready" || s.wait.state === "done" ? p.color(s.wait.tone) : t.muted;
      parts.push(div().min_w(0).overflow_hidden().child(Text(s.wait.text, color, TEXT.small).when(s.wait.state === "me", (e) => e.font_medium())));
    }
    if (s.git) parts.push(div().flex_none().px(5).h(18).flex().items_center().rounded(4).bg(tint(t.muted, "26")).child(Mono(s.git.text, p.color(s.git.tone), f, TEXT.meta)));
    if (!parts.length) return div();
    return h_flex().gap(7).items_center().min_w(0).overflow_hidden().children(parts);
  }

  // Where the lane runs, as the CLI dashboard ends its rows: the emulator,
  // the phone, its dev servers, the stack it holds, a hosted database.
  marksEl(row, p) {
    const icons = { emulator: "emulator", phone: "phone", lease: "lock", hosted: "warning", up: "terminal", partial: "terminal" };
    return h_flex().flex_none().gap(8).items_center().children(row.marks.map((m) => {
      const color = p.color(m.tone);
      // Icons only: the tooltip says what runs.
      return div().id(`mk-${row.id}-${m.id}`).flex_none().tooltip(m.label)
        .child(Icon(icons[m.id] || "circle", 13).text_color(color));
    }));
  }


  boardFooter(v, widthPx, f, p) {
    const t = p.t;
    if (this.confirm) {
      const c = this.confirm, bad = p.color("bad");
      return h_flex().flex_none().h(40).px(16).gap(10).items_center().border_t(1).border_color(t.border).bg(tint(bad, "1a"))
        .child(Icon("warning", 14).text_color(bad))
        .child(div().flex_1().min_w(0).child(Text(c.text, t.foreground, TEXT.row).font_medium()))
        .child(Button("c-yes", c.danger ? "Remove anyway" : "Yes", p, (cx) => { this.handleKey("y", cx); }, { key: "y", primary: true, color: bad }))
        .child(Button("c-no", "Keep", p, (cx) => { this.handleKey("n", cx); }, { key: "n" }));
    }
    const running = this.running[this.running.length - 1];
    const st = M.statusLine({ busy: running ? running.label + (this.running.length > 1 ? ` (+${this.running.length - 1})` : "") : "", local: this.local, view: v, now: Date.now() });
    // The selected row's own keys first, then the board's: as many as fit.
    const legend = M.footerKeys(M.findRow(v, this.selected), v, widthPx, this.slot);
    return h_flex().flex_none().h(38).px(16).gap(8).items_center().border_t(1).border_color(t.border).min_w(0)
      .child(st ? (st.spin ? Spinner(p.color("warn"), 12) : Dot(p.color(st.tone === "fg" ? "dim" : st.tone), 7)) : div())
      .child(div().flex_1().min_w(0).child(st ? Text(st.text, st.tone === "fg" ? t.foreground : p.color(st.tone), TEXT.small) : div()))
      .children(legend.flatMap(([k, label]) => [KeyCap(k, t, f, p.base), Text(label, t.muted, TEXT.meta).mr(6)]));
  }

  // ---- dialogs: the shared parts --------------------------------------------------------

  send(pick) {
    const p = props() || {};
    setShared(PICK, { ...pick, origin: p.origin, nonce: newId() });
    closeOverlay(p.overlay);
    run("kitt.pick");
  }

  initList(items) {
    this.listScroll = ScrollHandle.new();
    this.filter = null;
    this.cursor = M.firstEnabled(items);
  }

  shownItems(all) {
    return typeof this.filter === "string" ? M.filterItems(all, this.filter) : all;
  }

  listKeyDown(e, cx, all, onRun, opts = {}) {
    const k = M.keyName(e);
    if (!k) return;
    const items = this.shownItems(all);
    if (opts.onBack && k === "backspace" && typeof this.filter !== "string") { opts.onBack(); cx.stop_propagation(); cx.notify(); return; }
    const vp = this.listScroll ? this.listScroll.viewport_size() : null;
    const r = M.listKey(k, items, this.cursor, {
      page: M.pageRows(vp ? vp.height : 0, ITEM_H), filterable: opts.filterable === true || all.length > M.FILTER_MIN_ITEMS, filter: this.filter, tabs: Boolean(opts.onTab),
    });
    if (!r) return;
    if (r.type === "close") { if (opts.onBack) opts.onBack(); else closeOverlay((props() || {}).overlay); }
    else if (r.type === "cursor") { this.cursor = r.cursor; this.listScroll.scroll_to_item(this.cursor); }
    else if (r.type === "run") onRun(r.item);
    else if (r.type === "tab") opts.onTab();
    else if (r.type === "filter") { this.filter = r.filter; this.cursor = M.firstEnabled(this.shownItems(all), false); this.listScroll.scroll_to_item(this.cursor); }
    cx.stop_propagation();
    cx.notify();
  }

  listArea(id, rows) {
    return v_flex().id(id).flex_1().min_h(0).gap(1).overflow_y_scrollbar().track_scroll(this.listScroll).children(rows);
  }

  renderList(items, f, p, onRun) {
    const t = p.t;
    return items.map((a, i) => {
      if (a.header) {
        return h_flex().id(`hd-${i}`).flex_none().h(HEAD_H).px(10).items_end().pb(3)
          .child(Text(a.label.toUpperCase(), t.muted, TEXT.label));
      }
      const on = i === this.cursor, off = a.enabled === false;
      const color = a.danger ? p.color("bad") : t.foreground;
      return h_flex().id(`item-${i}`).flex_none().h(34).px(10).gap(12).items_center().rounded(7).min_w(0)
        .when(on, (el) => el.bg(t.selected))
        .when(off, (el) => el.opacity(0.45))
        .when(off && Boolean(a.why), (el) => el.tooltip(a.why))
        .when(!off, (el) => el.cursor_pointer().hover((s) => s.bg(on ? t.selected : t.hover)))
        .on_mouse_down("left", (_e, cx) => { this.cursor = i; cx.notify(); })
        .on_click(() => { if (!off) onRun(a); })
        .child(a.key ? KeyCap(a.key, t, f, p.base) : div().w(22).flex_none())
        .child(div().flex_none().max_w(300).truncate().text_size(TEXT.title).text_color(color).when(on && !off, (el) => el.font_medium()).child(a.label))
        .child(div().flex_1().min_w(0).truncate().text_size(TEXT.small).text_color(t.muted).child(off && a.why ? a.why : a.detail || ""));
    });
  }

  filterLine(all, shown, p, always) {
    const t = p.t;
    if (!always && all.length <= M.FILTER_MIN_ITEMS) return null;
    const on = typeof this.filter === "string" && this.filter !== "";
    return h_flex().flex_none().h(30).px(10).gap(8).items_center().rounded(7).border_1()
      .border_color(on ? t.accent : t.border).bg(t.background)
      .child(Text("filter", t.muted, TEXT.meta))
      .child(on ? div().flex_1().min_w(0).truncate().text_size(TEXT.row).text_color(t.foreground).child(`${this.filter}▏`)
        : div().flex_1().min_w(0).truncate().text_size(TEXT.small).text_color(t.muted).child("type to filter"))
      .child(Text(on ? `${shown.length} of ${all.length}` : `${all.length}`, t.muted, TEXT.meta));
  }

  /** The agent kinds of a menu as tabs; tab switches. */
  kindTabs(menu, p) {
    const t = p.t;
    if (!menu || menu.kinds.length < 2 || !menu.actions.some((a) => a.kind)) return null;
    // A segmented switch; tab switches too (its tooltip says so).
    return h_flex().id("kinds").flex_none().h(30).p(2).gap(2).items_center().rounded(8).bg(t.background)
      .border_1().border_color(t.border).tooltip("tab switches the agent")
      .children(menu.kinds.map((k) => {
        const on = k === this.kind;
        return h_flex().id(`kind-${k}`).h(24).px(10).items_center().rounded(6).cursor_pointer()
          .when(on, (el) => el.bg(t.selected)).when(!on, (el) => el.hover((s) => s.bg(t.hover)))
          .text_size(TEXT.small).text_color(on ? t.foreground : t.muted).when(on, (el) => el.font_medium())
          .on_click((_e, cx) => { this.switchKind(menu, k); cx.notify(); })
          .child(M.kindLabel(k));
      }));
  }

  dialogShell(p, onKey) {
    return v_flex().id("dialog").track_focus(this.handle).size_full().min_h(0).overflow_hidden()
      .p(18).gap(6).rounded(12).border_1().border_color(p.t.border).bg(p.base).text_color(p.t.foreground).text_size(TEXT.row)
      .on_key_down(onKey);
  }

  dialogFoot(f, p, parts) {
    const t = p.t;
    return h_flex().flex_none().pt(10).gap(6).items_center().border_t(1).border_color(t.border)
      .children(parts.flatMap(([k, label]) => [KeyCap(k, t, f, p.base), Text(label, t.muted, TEXT.meta).mr(8)]));
  }

  inputBox(p, input, bad) {
    const t = p.t;
    return div().flex_none().h(38).px(12).flex().items_center().rounded(8).border_1()
      .border_color(bad ? p.color("bad") : t.accent).bg(t.background)
      .child(Input.new(input).w_full().text_size(TEXT.title).text_color(t.foreground));
  }

  newInput(value, placeholder, onSubmit) {
    try { if (this.input) this.input.release(); } catch (e) { /* gone */ }
    this.input = InputState.new({ value: value || "", placeholder });
    this.input.on("change", (_e, cx) => { this.typed = this.input.value(); this.error = ""; cx.notify(); });
    this.input.on("submit", (_e, cx) => { onSubmit(cx); cx.notify(); });
    this.typed = value || "";
    this.input.focus();
  }

  // ---- the menu dialog --------------------------------------------------------------------

  initMenu(cx) {
    const pr = props() || {};
    this.menu = M.normMenu(pr.menu) || { title: "", lines: [], kinds: [], usual: "claude", actions: [] };
    this.kind = this.menu.usual;
    this.stage = "list"; this.error = "";
    this.cursor = M.menuStart(M.menuLayout(this.menu, this.kind));
    this.handle.focus();
    if (pr.ask) {
      const a = this.menu.actions.find((x) => x.id === pr.ask);
      if (a) cx.timer.after(30, (cx) => { this.pickItem(a); cx.notify(); });
    }
  }

  pickItem(a) {
    const pr = props() || {};
    if (a.enabled === false) { this.error = a.why; return; }
    if (a.ask) {
      this.stage = "ask"; this.chosen = a;
      this.newInput("", a.ask, () => {
        const text = (this.typed || "").trim();
        if (!text) { this.error = a.id === "set-ticket" ? "type a ticket" : "type what the agent is to do"; return; }
        this.send({ kind: "action", row: pr.row, title: this.menu.title, action: a, prompt: text, confirmed: !a.confirm });
      });
      return;
    }
    if (a.confirm) { this.stage = "confirm"; this.chosen = a; this.handle.focus(); return; }
    this.send({ kind: "action", row: pr.row, title: this.menu.title, action: a });
  }

  backToList() {
    this.stage = "list"; this.error = "";
    if (this.input) this.input.blur();
    this.handle.focus();
  }

  renderMenu() {
    const f = metrics(), p = paint(), t = p.t;
    const pr = props() || {};
    const menu = this.menu;
    const title = h_flex().flex_none().min_h(30).gap(10).items_center().min_w(0)
      .child(Icon(pr.row && pr.row.startsWith("pr:") ? "pr" : pr.row && pr.row.startsWith("ticket:") ? "ticket" : "branch", 15).text_color(p.color("accent")))
      .child(Mono(menu.title, t.foreground, f, TEXT.head).font_semibold());
    if (this.stage === "ask") {
      return this.dialogShell(p, (e, cx) => { if (M.keyName(e) === "esc") { this.backToList(); cx.stop_propagation(); cx.notify(); } })
        .child(title)
        .child(h_flex().gap(8).items_center().child(Pill(this.chosen.label, p.color("accent"), { fixed: true, bold: true })).child(Text(this.chosen.detail, t.muted, TEXT.small)))
        .child(div().h(8))
        .child(this.inputBox(p, this.input, Boolean(this.error)))
        .when(Boolean(this.error), (el) => el.child(Text(this.error, p.color("bad"), TEXT.small)))
        .child(div().flex_1())
        .child(this.dialogFoot(f, p, [["enter", "starts it"], ["esc", "back"]]));
    }
    if (this.stage === "confirm") {
      const a = this.chosen, bad = p.color("bad");
      const yes = () => this.send({ kind: "action", row: pr.row, title: menu.title, action: a, confirmed: true });
      return this.dialogShell(p, (e, cx) => {
        const k = M.keyName(e);
        if (k === "y" || k === "enter") yes();
        else if (k === "n" || k === "esc") this.backToList();
        else return;
        cx.stop_propagation(); cx.notify();
      })
        .child(title)
        .child(div().h(10))
        .child(h_flex().gap(10).items_center().p(12).rounded(8).bg(tint(bad, "1a"))
          .child(Icon("warning", 16).text_color(bad)).child(Text(a.confirm, t.foreground, TEXT.title).font_medium()))
        .child(div().flex_1())
        .child(h_flex().flex_none().gap(8).justify_end()
          .child(Button("m-keep", "Keep", p, () => this.backToList(), { key: "n" }))
          .child(Button("m-yes", a.label, p, () => yes(), { key: "y", primary: true, color: bad, icon: "trash" })));
    }
    const plan = pr.plan || {}, graph = plan.place && menu.graph ? this.graphEl(menu.graph, plan.graphH, f, p) : null;
    const side = graph && plan.place === "side";
    const shell = this.dialogShell(p, (e, cx) => this.menuKeyDown(e, cx, menu, (a) => this.pickItem(a)));
    const main = side ? v_flex().flex_1().min_w(0).min_h(0).gap(6) : shell;
    const body = main
      .child(h_flex().flex_none().gap(12).items_center().min_w(0)
        .child(title.flex_1())
        .child(this.kindTabs(menu, p) || div()))
      .when(Boolean(menu.lines[0]), (el) => el.child(Text(menu.lines[0], t.muted, TEXT.small)))
      .child(div().h(8))
      .when(Boolean(graph) && !side, (el) => el.child(graph).child(div().flex_none().h(6)))
      .child(this.menuButtons(menu, f, p, (a) => this.pickItem(a)))
      .child(div().flex_1())
      .child(div().h(20).child(this.error ? Text(this.error, p.color("warn"), TEXT.small) : div()));
    return side ? shell.child(h_flex().flex_1().min_h(0).gap(18).items_start().child(body.h_full()).child(div().flex_none().w(400).child(graph))) : body;
  }

  // ---- what the row hangs together with, above (or beside) its buttons ------------------

  // The parent with its sub-issues, what blocks the ticket and what it blocks,
  // and the order the pull requests merge in: each only when there is one.
  graphEl(g, h, f, p) {
    const t = p.t, parts = [];
    if (g.tree.length) {
      const lines = M.rails(g.tree), color = lineColor(p);
      parts.push(v_flex().flex_none().min_w(0).children(g.tree.map((n, i) => this.graphNode(g, n, f, p, {
        lead: lines[i].map((r) => Rail(r, color, M.NODE_H, 20, 4)), pr: true,
      }))).when(g.more > 0, (el) => el.child(h_flex().h(M.NODE_H).pl(22).items_center().child(Text(`+${g.more} more`, t.muted, TEXT.meta)))));
    }
    if (g.blocked_by.length || g.blocks.length) parts.push(this.flowEl(g, f, p));
    if (g.stack.length) {
      parts.push(h_flex().flex_none().h(M.NODE_H).gap(4).items_center().min_w(0).overflow_hidden()
        .child(Text("merge order", t.muted, TEXT.meta).flex_none().mr(4))
        .children(g.stack.flatMap((n, i) => [
          ...(i ? [Icon("chevron-right", 11).text_color(t.muted)] : []),
          this.nodeLink(g, n, p, `st-${i}`, h_flex().flex_none().h(20).px(6).items_center().rounded(5).when(n.self, (el) => el.bg(tint(p.color("accent"), "33")))
            .child(Mono(n.id, n.self ? t.foreground : t.muted, f, TEXT.meta))),
        ])));
    }
    if (g.prs.length) {
      const older = g.prs.length - M.PRS_MAX;
      parts.push(v_flex().flex_none().min_w(0)
        .child(h_flex().flex_none().h(18).px(6).items_center().child(Text(older > 0 ? `PULL REQUESTS · ${older} OLDER` : "PULL REQUESTS", t.muted, TEXT.label)))
        .children(g.prs.slice(-M.PRS_MAX).map((n, i) => {
          const st = n.state.state, color = st === "merged" ? p.color("magenta") : st === "open" ? p.color("good") : t.muted;
          return this.nodeLink(g, n, p, `lp-${i}`, h_flex().h(M.NODE_H).px(6).gap(7).items_center().rounded(5).min_w(0)
            .when(n.self, (e) => e.bg(tint(p.color("accent"), "33")))
            .child(div().flex_none().w(12).flex().justify_center().child(Icon(st === "merged" ? "merged" : st === "closed" ? "x" : st === "draft" ? "draft" : "pr", 11).text_color(color)))
            .child(Mono(n.id, t.foreground, f, TEXT.meta).flex_none())
            .child(div().flex_1().min_w(0).child(Text(n.title, t.muted, TEXT.small)))
            .child(Text(st, color, TEXT.meta).flex_none()));
        })));
    }
    const rows = parts.flatMap((el, i) => (i ? [div().flex_none().h(1).my(10).bg(t.border), el] : [el]));
    return v_flex().id("graph").flex_none().h(h).min_w(0).px(10).py(10).rounded(8).border_1().border_color(t.border).bg(t.background)
      .overflow_y_scrollbar().children(rows);
  }

  // Blockers, the ticket, what it blocks, from left to right. An open blocker is
  // drawn as one; a finished one stays, quietly.
  flowEl(g, f, p) {
    const t = p.t, warn = p.color("warn"), line = lineColor(p);
    const open = g.blocked_by.some((n) => n.state.state !== "done" && n.state.state !== "canceled");
    const column = (nodes) => v_flex().flex_1().min_w(0).children(nodes.map((n) => this.graphNode(g, n, f, p, {})));
    const head = (text, color) => div().flex_1().min_w(0).child(Text(text, color, TEXT.label));
    const both = g.blocked_by.length && g.blocks.length;
    return v_flex().flex_none().min_w(0)
      .child(h_flex().flex_none().h(18).px(6).items_center()
        .when(g.blocked_by.length > 0, (el) => el.child(head(open ? "BLOCKED BY" : "WAS BLOCKED BY", open ? warn : t.muted)))
        .when(g.blocks.length > 0, (el) => el.when(!both, (e) => e.child(div().w(100).flex_none())).child(head("BLOCKS", t.muted).when(Boolean(both), (e) => e.pl(108)))))
      .child(h_flex().flex_none().items_center().min_w(0)
        .when(g.blocked_by.length > 0, (el) => el.child(column(g.blocked_by)).child(Fan(g.blocked_by.length, open ? warn : line, M.NODE_H, false)))
        .child(h_flex().flex_none().h(22).px(7).items_center().rounded(5).bg(tint(p.color("accent"), "33")).child(Mono(g.self.id, t.foreground, f, TEXT.meta)))
        .when(g.blocks.length > 0, (el) => el.child(Fan(g.blocks.length, line, M.NODE_H, true)).child(column(g.blocks))));
  }

  // A ticket of the graph: its status, id and title, its pull requests; a click opens it.
  graphNode(g, n, f, p, opts) {
    const t = p.t, over = n.state.state === "done" || n.state.state === "canceled";
    const none = n.state.state === "none";
    const el = h_flex().h(M.NODE_H).px(6).gap(7).items_center().rounded(5).min_w(0).flex_1()
      .when(n.self, (e) => e.bg(tint(p.color("accent"), "33")))
      .when(!none, (e) => e.child(div().id(`gs-${n.id}`).flex_none().w(12).flex().justify_center().tooltip(n.state.text || "").child(this.stateMark(n.state.state, p))))
      .child(Mono(n.id, over || none ? t.muted : t.foreground, f, TEXT.meta).flex_none())
      .child(div().flex_1().min_w(0).child(Text(n.title, n.self ? t.foreground : t.muted, TEXT.small)))
      .when(Boolean(opts.pr && n.pr), (e) => e.child(Mono(n.pr, t.muted, f, TEXT.meta).flex_none()));
    const row = this.nodeLink(g, n, p, `gn-${n.id}`, el);
    return opts.lead && opts.lead.length ? h_flex().flex_none().min_w(0).pl(8).children(opts.lead).child(row) : h_flex().flex_none().min_w(0).child(row);
  }

  nodeLink(g, n, p, id, el) {
    const a = g.actions.find((x) => x.id === n.action);
    if (!a) return el;
    return el.id(id).cursor_pointer().hover((s) => s.bg(p.t.hover)).tooltip(n.title ? `${a.detail}: ${n.title}` : a.detail)
      .on_click(() => this.pickItem(a));
  }

  // ---- a menu as buttons: the openings one a row, the rest a grid -----------------------

  /** The dialog's height for a menu (the same layout as menuButtons draws). */
  menuHeight(menu, extra = 0) {
    const lay = M.menuLayout(menu, menu.usual);
    const rows = Math.ceil(lay.grid.length / M.MENU_COLS);
    return 36 + 32 + (menu.lines[0] ? 24 : 0) + 14 + lay.open.length * 48 + (lay.open.length && rows ? 16 : 0) + rows * 50 + 26 + extra;
  }

  menuKeyDown(e, cx, menu, onRun, onBack) {
    const k = M.keyName(e);
    if (!k) return;
    const lay = M.menuLayout(menu, this.kind);
    if (onBack && k === "backspace") { onBack(); cx.stop_propagation(); cx.notify(); return; }
    const r = M.menuKey(k, lay, this.cursor, { tabs: menu.kinds.length > 1 && menu.actions.some((a) => a.kind) });
    if (!r) return;
    if (r.type === "close") { if (onBack) onBack(); else closeOverlay((props() || {}).overlay); }
    else if (r.type === "cursor") { this.cursor = r.cursor; this.error = ""; }
    else if (r.type === "run") { this.cursor = Math.max(0, lay.all.indexOf(r.item)); onRun(r.item); }
    else if (r.type === "why") { this.cursor = Math.max(0, lay.all.indexOf(r.item)); this.error = r.item.why || `${r.item.label}: not now`; }
    else if (r.type === "tab") this.switchKind(menu, M.nextKind(menu, this.kind));
    cx.stop_propagation();
    cx.notify();
  }

  switchKind(menu, kind) {
    const before = M.menuLayout(menu, this.kind).all[this.cursor];
    this.kind = kind;
    const lay = M.menuLayout(menu, kind);
    // The cursor stays on the same button, or on the same place among the openings.
    const same = before ? lay.all.findIndex((a) => a.id === before.id) : -1;
    this.cursor = same >= 0 ? same : Math.min(this.cursor, Math.max(0, lay.all.length - 1));
  }

  menuButton(a, i, f, p, onRun, wide) {
    const t = p.t, on = i === this.cursor, off = !a.enabled;
    const color = a.danger ? p.color("bad") : t.foreground;
    const ring = on ? (a.danger ? p.color("bad") : p.color("accent")) : t.border;
    return h_flex().id(`mb-${i}`).h(wide ? 40 : 42).gap(9).px(10).items_center().rounded(8).min_w(0)
      .when(wide, (el) => el.w_full()).when(!wide, (el) => el.flex_1().flex_basis(0))
      .border_1().border_color(ring).bg(on ? tint(ring, "1f") : p.base)
      .when(off, (el) => el.opacity(0.4))
      .when(!off, (el) => el.cursor_pointer().hover((s) => s.bg(on ? tint(ring, "2e") : t.hover)))
      .tooltip(off ? (a.why || a.detail) : a.detail)
      .on_mouse_down("left", (_e, cx) => { this.cursor = i; cx.notify(); })
      .on_click((_e, cx) => { if (off) this.error = a.why; else onRun(a); cx.notify(); })
      .child(a.key ? KeyCap(a.key, t, f, p.base) : div().w(22).flex_none())
      .child(div().flex_1().min_w(0).truncate().text_size(wide ? TEXT.title : TEXT.row).text_color(color).when(on && !off, (el) => el.font_medium()).child(a.label));
  }

  menuButtons(menu, f, p, onRun) {
    const lay = M.menuLayout(menu, this.kind);
    const n = lay.open.length, cols = M.MENU_COLS;
    const rows = [];
    for (let r = 0; r * cols < lay.grid.length; r++) {
      const cells = lay.grid.slice(r * cols, r * cols + cols).map((a, j) => this.menuButton(a, n + r * cols + j, f, p, onRun, false));
      // An empty cell takes a button's padding and border, so the columns line up.
      while (cells.length < cols) cells.push(div().flex_1().flex_basis(0).px(10).border_1().border_color("#00000000"));
      rows.push(h_flex().flex_none().gap(8).children(cells));
    }
    return v_flex().flex_none().gap(8)
      .children(lay.open.map((a, i) => this.menuButton(a, i, f, p, onRun, true)))
      .when(n > 0 && rows.length > 0, (el) => el.child(div().flex_none().h(1).my(4).bg(p.t.border)))
      .children(rows);
  }

  // ---- the new-lane dialog: typed or from the backlog, then how to open it ------------

  initNew(cx) {
    const pr = props() || {};
    this.binary = pr.binary || "kitt";
    this.repos = Array.isArray(pr.repos) ? pr.repos : [];
    this.repo = pr.repo || this.repos[0] || "";
    this.stage = pr.start === "backlog" ? "backlog" : "input";
    this.first = this.stage;
    this.error = ""; this.loading = ""; this.issues = null; this.menu = null; this.kind = "claude";
    this.initList([]);
    if (this.stage === "input") this.startInput();
    else { this.handle.focus(); this.loadBacklog(cx); }
  }

  startInput() {
    this.stage = "input";
    this.newInput(this.typed || "", "an issue number (482), a ticket key (SCH-12) or a name", (cx) => this.submitInput(cx));
    this.handle.focus();
    this.input.focus();
  }

  loadBacklog(cx) {
    this.loading = "reading the backlog…"; this.issues = null; this.error = "";
    this.listState = ""; this.pattern = ""; this.looked = ""; this.found = null; this.missing = "";
    cx.spawn(async (cx) => {
      const r = await this.kitt(M.actArgs({ action: "backlog", repo: this.repo }), 60000);
      const res = M.parseActResult(r.stdout, r.stderr, r.code);
      this.loading = "";
      if (!res.ok || !res.data) this.error = res.message || "the backlog did not load";
      else {
        this.listState = res.data.state || ""; this.pattern = res.data.pattern || "";
        this.issues = (res.data.issues || []).map((is) => M.issueItem(is, this.listState));
        this.cursor = 0; this.filter = null;
      }
      cx.notify();
    });
  }

  /** The ticket the filter names that the list lacks (it has one state's issues only). */
  missingTicket() {
    return M.missingTicket(this.filter, this.pattern, this.issues || []);
  }

  /** The list, with the issue looked up first while the filter names it. */
  backlogItems() {
    const all = this.issues || [];
    return this.found && this.missingTicket() === this.looked ? [this.found, ...all] : all;
  }

  /** Looks the filter's ticket up once the typing rests: SLM-1 is on the way to SLM-129. */
  lookSoon(cx) {
    const id = this.missingTicket(), repo = this.repo;
    if (!id || id === this.looked) return;
    cx.timer.after(300, (cx) => {
      if (this.repo !== repo || this.missingTicket() !== id || this.looked === id) return;
      this.looked = id; this.found = null; this.missing = "";
      cx.notify();
      cx.spawn(async (cx) => {
        const r = await this.kitt(M.actArgs({ action: "backlog", input: id, repo }), 60000);
        const res = M.parseActResult(r.stdout, r.stderr, r.code);
        if (this.repo !== repo || this.looked !== id) return;
        const is = res.ok && res.data && (res.data.issues || [])[0];
        if (!is) this.missing = res.message || "not found";
        else {
          this.found = M.issueItem(is, this.listState);
          // A cursor moved down meanwhile stays on its issue.
          if (this.cursor > 0 && this.missingTicket() === id) this.cursor++;
        }
        cx.notify();
      });
    });
  }

  submitInput(cx) {
    const text = (this.typed || "").trim();
    if (!text) { closeOverlay((props() || {}).overlay); return; }
    this.loadOpenings(cx, text, false);
  }

  loadOpenings(cx, input, ticket) {
    this.loading = `looking up ${input}…`; this.error = "";
    this.newFor = { input, ticket };
    cx.spawn(async (cx) => {
      const r = await this.kitt(M.actArgs({ action: "new", input, repo: this.repo, ticket }), 60000);
      const res = M.parseActResult(r.stdout, r.stderr, r.code);
      this.loading = "";
      if (!res.ok || !res.data || !res.data.menu) { this.error = res.message || `nothing for ${input}`; cx.notify(); return; }
      this.menu = M.normMenu(res.data.menu);
      this.kind = this.menu.usual;
      this.stage = "openings";
      if (this.input) this.input.blur();
      this.cursor = M.menuStart(M.menuLayout(this.menu, this.kind));
      this.handle.focus();
      cx.notify();
    });
  }

  pickIssue(cx, is) {
    if (is.lane) { this.send({ kind: "row", row: is.lane }); return; }
    this.loadOpenings(cx, is.arg, is.ticket);
  }

  pickOpening(a) {
    if (a.enabled === false) { this.error = a.why; return; }
    const nf = this.newFor;
    const req = { action: a.id, input: nf.input, repo: this.repo, ticket: nf.ticket };
    if (a.ask) {
      this.stage = "ask"; this.chosen = a;
      this.newInput("", a.ask, () => {
        const text = (this.typed || "").trim();
        if (!text) { this.error = "type what the agent is to do"; return; }
        this.send({ kind: "run", req: { ...req, prompt: text }, label: `new lane ${nf.input}` });
      });
      return;
    }
    this.send({ kind: "run", req, label: `new lane ${nf.input}` });
  }

  backFromOpenings() {
    this.menu = null; this.error = "";
    if (this.first === "backlog") { this.stage = "backlog"; this.cursor = 0; this.filter = null; this.handle.focus(); }
    else this.startInput();
  }

  repoTabs(p, cx0) {
    const t = p.t;
    if (this.repos.length < 2) return null;
    return h_flex().flex_none().gap(6).items_center()
      .child(Text("repo", t.muted, TEXT.meta).mr(4))
      .children(this.repos.map((r) => {
        const on = r === this.repo;
        return h_flex().id(`repo-${r}`).h(26).px(10).gap(6).items_center().rounded(6).cursor_pointer()
          .border_1().border_color(on ? t.accent : t.border).when(on, (el) => el.bg(tint(t.accent, "26")))
          .text_size(TEXT.small).text_color(on ? t.foreground : t.muted)
          .on_click((_e, cx) => { this.repo = r; if (this.stage === "backlog") this.loadBacklog(cx); cx.notify(); })
          .child(r);
      }));
  }

  renderNew() {
    const f = metrics(), p = paint(), t = p.t, accent = p.color("accent");
    const head = (label, sub) => h_flex().flex_none().min_h(30).gap(10).items_center().min_w(0)
      .child(Pill(label, accent, { bold: true, fixed: true, icon: "plus" }))
      .child(Text(sub, t.muted, TEXT.row));
    const status = this.loading ? h_flex().gap(8).items_center().child(Spinner(t.muted, 12)).child(Text(this.loading, t.muted, TEXT.small))
      : this.error ? Text(this.error, p.color("bad"), TEXT.small) : null;
    if (this.stage === "openings" || this.stage === "ask") {
      const nf = this.newFor;
      if (this.stage === "ask") {
        return this.dialogShell(p, (e, cx) => { if (M.keyName(e) === "esc") { this.stage = "openings"; this.input.blur(); this.handle.focus(); cx.stop_propagation(); cx.notify(); } })
          .child(head(`new lane ${nf.input}`, this.chosen.label))
          .child(div().h(8))
          .child(this.inputBox(p, this.input, Boolean(this.error)))
          .when(Boolean(status), (el) => el.child(status))
          .child(div().flex_1())
          .child(this.dialogFoot(f, p, [["enter", "starts it"], ["esc", "back"]]));
      }
      const menu = this.menu;
      return this.dialogShell(p, (e, cx) => this.menuKeyDown(e, cx, menu, (a) => this.pickOpening(a), () => this.backFromOpenings()))
        .child(h_flex().flex_none().gap(12).items_center().min_w(0)
          .child(div().flex_1().min_w(0).child(head(`new lane ${nf.input}`, "")))
          .child(this.kindTabs(menu, p) || div()))
        .when(Boolean(menu.title), (el) => el.child(Text(menu.title, t.muted, TEXT.small)))
        .child(div().h(8))
        .child(this.menuButtons(menu, f, p, (a) => this.pickOpening(a)))
        .child(div().flex_1())
        .child(div().h(20).child(status || (this.error ? Text(this.error, p.color("warn"), TEXT.small) : div())));
    }
    const tabs = this.repoTabs(p);
    if (this.stage === "backlog") {
      const all = this.backlogItems(), items = this.shownItems(all);
      const ticket = this.issues ? this.missingTicket() : "";
      const looking = ticket && !(ticket === this.looked && (this.found || this.missing));
      return this.dialogShell(p, (e, cx) => {
        if (this.loading) { if (M.keyName(e) === "esc") closeOverlay((props() || {}).overlay); return; }
        this.listKeyDown(e, cx, all, (is) => this.pickIssue(cx, is), { filterable: true, onTab: tabs ? () => {
          const i = this.repos.indexOf(this.repo); this.repo = this.repos[(i + 1) % this.repos.length]; this.loadBacklog(cx);
        } : null });
        if (this.issues) this.lookSoon(cx);
      })
        .child(head("backlog", `${this.issues ? M.backlogWords(this.listState) + "; " : ""}enter starts a lane, or shows the one there is`))
        .when(Boolean(tabs), (el) => el.child(tabs))
        .when(Boolean(this.issues), (el) => el.child(this.filterLine(all, items, p, true)))
        .child(div().h(2))
        .when(Boolean(status), (el) => el.child(status))
        .child(this.listArea("issue-list", items.map((is, i) => this.issueRow(is, i, f, p, cx => this.pickIssue(cx, is)))))
        .when(Boolean(looking), (el) => el.child(h_flex().flex_none().gap(8).items_center().child(Spinner(t.muted, 12)).child(Text(`looking up ${ticket}…`, t.muted, TEXT.small))))
        .when(Boolean(ticket && ticket === this.looked && this.missing), (el) => el.child(Text(`${ticket}: ${this.missing}`, p.color("bad"), TEXT.small)))
        .when(Boolean(this.issues) && !all.length && !ticket, (el) => el.child(Text(`no ${M.backlogWords(this.listState)}`, t.muted, TEXT.small)))
        .child(this.dialogFoot(f, p, [["enter", "starts a lane"], ["type", "filters"], ...(tabs ? [["tab", "repo"]] : []), ["esc", "closes"]]));
    }
    const pr = props() || {};
    return this.dialogShell(p, (e, cx) => {
      const k = M.keyName(e);
      if (k === "esc") { closeOverlay(pr.overlay); cx.stop_propagation(); }
      else if (k === "tab" && tabs) { const i = this.repos.indexOf(this.repo); this.repo = this.repos[(i + 1) % this.repos.length]; cx.stop_propagation(); cx.notify(); }
    })
      .child(head("new lane", "a worktree with its own ports, agent and proof"))
      .when(Boolean(tabs), (el) => el.child(tabs))
      .child(div().h(6))
      .child(this.inputBox(p, this.input, Boolean(this.error)))
      .child(Text(pr.hint || "an issue number takes its issue; a ticket key its ticket; anything else becomes the branch name", t.muted, TEXT.small))
      .when(Boolean(status), (el) => el.child(status))
      .child(div().flex_1())
      .child(h_flex().flex_none().gap(8).items_center()
        .child(Button("n-backlog", "From the backlog", p, (cx) => { this.first = "backlog"; this.stage = "backlog"; if (this.input) this.input.blur(); this.handle.focus(); this.loadBacklog(cx); }, { icon: "backlog" })))
      .child(this.dialogFoot(f, p, [["enter", "continues"], ...(tabs ? [["tab", "repo"]] : []), ["esc", "closes"]]));
  }

  issueRow(is, i, f, p, onRun) {
    const t = p.t, on = i === this.cursor;
    return h_flex().id(`is-${i}`).flex_none().h(34).px(10).gap(10).items_center().rounded(7).min_w(0).cursor_pointer()
      .when(on, (el) => el.bg(t.selected)).hover((s) => s.bg(on ? t.selected : t.hover))
      .on_mouse_down("left", (_e, cx) => { this.cursor = i; cx.notify(); })
      .on_click((_e, cx) => onRun(cx))
      .child(div().w(76).flex_none().child(Mono(is.label, p.color("accent"), f, TEXT.mono)))
      .child(div().flex_1().min_w(0).truncate().text_size(TEXT.row).text_color(t.foreground).when(on, (el) => el.font_medium()).child(is.title))
      .when(Boolean(is.state), (el) => el.child(Pill(is.state, p.color("accent"), { fixed: true, h: 20, size: TEXT.label })))
      .children(is.labels.slice(0, 2).map((l) => Pill(l, t.muted, { fixed: true, h: 20, size: TEXT.label })))
      .when(Boolean(is.lane), (el) => el.child(Pill("lane", p.color("good"), { fixed: true, h: 20, icon: "branch" })))
      .child(div().w(34).flex_none().flex().justify_end().child(Text(M.ago(is.updated, Date.now()), t.muted, TEXT.meta)));
  }

  // ---- the phone dialog ---------------------------------------------------------------------

  initPhone() {
    this.handle.focus();
  }

  renderPhone() {
    const f = metrics(), p = paint(), t = p.t;
    const d = (props() || {}).data || {};
    const qr = Array.isArray(d.qr) ? d.qr : [];
    const px = qr.length ? Math.max(3, Math.min(7, Math.floor(260 / (qr.length + 6)))) : 0;
    return this.dialogShell(p, (e, cx) => { const k = M.keyName(e); if (k === "esc" || k === "enter" || k === "q") { closeOverlay((props() || {}).overlay); cx.stop_propagation(); } })
      .child(h_flex().flex_none().min_h(30).gap(10).items_center()
        .child(Icon("phone", 16).text_color(p.color("magenta")))
        .child(div().text_size(TEXT.head).font_semibold().child("To the phone"))
        .child(Mono(d.lane || "", t.muted, f, TEXT.mono))
        .child(div().flex_1())
        .child(Pill(d.connected ? "connected" : "waiting for the phone", p.color(d.connected ? "good" : "warn"), { fixed: true, icon: d.connected ? "check" : "spinner", spin: !d.connected })))
      .child(div().h(8))
      .child(h_flex().flex_1().min_h(0).gap(20).items_start()
        .when(qr.length > 0, (el) => el.child(QR(qr, px)))
        .child(v_flex().flex_1().min_w(0).gap(10)
          .child(Text(qr.length ? "Scan it with the phone's camera, or open:" : "Open on the phone:", t.muted, TEXT.small))
          .child(div().p(10).rounded(8).bg(t.background).border_1().border_color(t.border).child(Mono(d.link || d.address || "", t.foreground, f, TEXT.mono)))
          .when(Boolean(d.address && d.link && d.address !== d.link), (el) => el.child(Text(`address ${d.address}`, t.muted, TEXT.meta)))
          .children((d.notes || []).map((n) => h_flex().gap(8).items_start().child(div().pt(6).child(Dot(t.muted, 5))).child(div().flex_1().min_w(0).text_size(TEXT.small).text_color(t.muted).child(n))))))
      .child(this.dialogFoot(f, p, [["esc", "closes"]]));
  }

  // ---- Settings -----------------------------------------------------------------------------------

  initSettings(cx) {
    const pr = props() || {};
    this.binary = pr.binary || "kitt";
    this.repo = pr.repo || "";
    this.cfg = null; this.draft = S.emptyDraft(); this.sec = 0; this.cursor = 0; this.edit = null;
    this.screen = "section"; this.checks = null; this.saving = false; this.testing = false; this.note = null; this.closing = false;
    this.serve = null;
    this.listScroll = ScrollHandle.new();
    this.handle.focus();
    this.loadConfig(cx);
  }

  loadConfig(cx) {
    this.cfg = this.cfg || null;
    cx.spawn(async (cx) => {
      const args = ["config", "get"];
      if (this.repo) args.push("--repo", this.repo);
      const [r, s] = await Promise.all([this.kitt(args, 30000), this.kitt(["serve", "--status"], 15000)]);
      let cfg;
      try { cfg = JSON.parse(r.stdout); } catch (e) { cfg = { ok: false, message: (r.stderr || r.stdout || "kitt config get failed").trim() }; }
      try { this.serve = JSON.parse(s.stdout); } catch (e) { this.serve = null; }
      this.cfg = cfg;
      if (cfg.repo && !this.repo) this.repo = cfg.repo.name;
      const nav = S.navItems(cfg);
      if (this.sec >= nav.length) this.sec = 0;
      cx.notify();
    });
  }

  rowsNow() {
    const nav = S.navItems(this.cfg);
    const id = (nav[this.sec] || nav[0]).id;
    if (id === "kitt") return this.kittRows();
    const rows = S.fieldsOf(this.cfg, id).map((field) => ({ type: "field", field }));
    if (id === "general" && this.cfg.repo && this.cfg.repo.apps.length) rows.push({ type: "apps" });
    return rows;
  }

  kittRows() {
    const k = this.cfg && this.cfg.kitt;
    if (!k) return [];
    return [{ type: "herdr" }, { type: "repos" }, { type: "serve" }, { type: "mod" }, { type: "home" }];
  }

  move(by) {
    const rows = this.rowsNow();
    this.cursor = Math.max(0, Math.min(rows.length - 1, this.cursor + by));
    this.listScroll.scroll_to_item(this.cursor);
  }

  startEdit(field) {
    const v = S.valueOf(this.cfg, this.draft, field.key);
    if (field.type === "bool" || field.type === "enum") {
      const cur = v === undefined ? S.effectiveOf(this.cfg, field.key) : v;
      this.draft = S.setDraft(this.cfg, this.draft, field.key, S.nextChoice(field, cur));
      return;
    }
    try { if (this.edit) this.edit.input.release(); } catch (e) { /* gone */ }
    const input = InputState.new({ value: S.editText(field, v), placeholder: S.defaultText(this.cfg, field) || field.example || "" });
    this.edit = { key: field.key, field, input, error: "" };
    input.on("submit", (_e, cx) => { this.endEdit(true); cx.notify(); });
    input.focus();
  }

  endEdit(keep) {
    const ed = this.edit;
    if (!ed) return;
    if (keep) {
      const r = S.parseValue(ed.field, ed.input.value());
      if (r.error) { ed.error = r.error; return; }
      this.draft = S.setDraft(this.cfg, this.draft, ed.key, r.value);
    }
    this.edit = null;
    try { ed.input.release(); } catch (e) { /* gone */ }
    this.handle.focus();
  }

  save(cx) {
    const ops = S.opsOf(this.draft);
    if (!ops.length || this.saving || !this.cfg.repo) return;
    this.saving = true;
    cx.spawn(async (cx) => {
      const r = await this.kitt(["config", "set", "--repo", this.cfg.repo.name, "--etag", this.cfg.repo.etag, "--ops", JSON.stringify(ops)], 30000);
      this.saving = false;
      let res;
      try { res = JSON.parse(r.stdout); } catch (e) { res = { ok: false, message: (r.stderr || "kitt config set failed").trim() }; }
      if (res.ok) {
        this.note = { text: `saved: ${(res.changed || []).join(", ") || "nothing changed"}`, tone: "good" };
        this.draft = S.emptyDraft();
        this.loadConfig(cx);
      } else if (res.stale) this.note = { text: "kitt.toml changed meanwhile: r drops your changes and reads it again", tone: "warn" };
      else this.note = { text: res.message || "not saved", tone: "bad" };
      cx.notify();
    });
  }

  globalOp(cx, op, done) {
    cx.spawn(async (cx) => {
      const args = ["config", "set", "--ops", JSON.stringify([op])];
      if (this.repo) args.push("--repo", this.repo);
      const r = await this.kitt(args, 60000);
      let res;
      try { res = JSON.parse(r.stdout); } catch (e) { res = { ok: false, message: (r.stderr || "failed").trim() }; }
      this.note = { text: res.message || (res.ok ? done : "failed"), tone: res.ok ? "good" : "bad" };
      this.loadConfig(cx);
      cx.notify();
    });
  }

  runTest(cx) {
    this.screen = "test"; this.testing = true; this.checks = null;
    cx.spawn(async (cx) => {
      const args = ["config", "test"];
      if (this.repo) args.push("--repo", this.repo);
      const r = await this.kitt(args, 120000);
      this.testing = false;
      try { this.checks = JSON.parse(r.stdout).checks || []; } catch (e) { this.checks = [{ section: "kitt", id: "test", ok: false, severity: "error", detail: (r.stderr || "kitt config test failed").trim() }]; }
      cx.notify();
    });
  }

  restartServe(cx) {
    cx.spawn(async (cx) => {
      await this.kitt(["serve", "--stop"], 15000);
      const r = await this.kitt(["--herdr=app", "serve", "--detach"], 30000);
      this.note = { text: r.code === 0 ? "kitt serve started again" : (r.stderr || "kitt serve did not start").trim(), tone: r.code === 0 ? "good" : "bad" };
      this.loadConfig(cx);
      cx.notify();
    });
  }

  settingsKeyDown(e, cx) {
    const k = M.keyName(e);
    if (!k) return;
    if (this.edit) {
      if (k === "esc") { this.endEdit(false); cx.stop_propagation(); cx.notify(); }
      return;
    }
    const cmd = S.settingsKey(k);
    if (!cmd) return;
    const nav = S.navItems(this.cfg);
    const pending = S.pendingKeys(this.draft).length;
    if (cmd.type !== "close") this.closing = false;
    switch (cmd.type) {
      case "move": if (this.screen === "section") this.move(cmd.by); break;
      case "nav": this.screen = "section"; this.sec = (this.sec + cmd.by + nav.length) % nav.length; this.cursor = 0; break;
      case "edit": {
        const row = this.rowsNow()[this.cursor];
        if (this.screen === "section" && row && row.type === "field") this.startEdit(row.field);
        break;
      }
      case "unset": {
        const row = this.rowsNow()[this.cursor];
        if (row && row.type === "field") this.draft = S.setDraft(this.cfg, this.draft, row.field.key, undefined);
        break;
      }
      case "save": this.save(cx); break;
      case "test": this.runTest(cx); break;
      case "revert": this.draft = S.emptyDraft(); this.note = { text: "changes dropped", tone: "dim" }; this.loadConfig(cx); break;
      case "close":
        if (this.screen === "test") { this.screen = "section"; break; }
        if (pending && !this.closing) { this.closing = true; this.note = { text: `${M.plural(pending, "change", "changes")} not saved: s saves, esc again drops them`, tone: "warn" }; break; }
        closeOverlay((props() || {}).overlay);
        break;
      default: return;
    }
    cx.stop_propagation();
    cx.notify();
  }

  renderSettings() {
    const f = metrics(), p = paint(), t = p.t;
    const cfg = this.cfg;
    let content;
    if (!cfg) content = h_flex().gap(8).pt(10).items_center().child(Spinner(t.muted)).child(Text("reading kitt's settings…", t.muted, TEXT.title));
    else if (cfg.ok === false && !cfg.kitt) content = v_flex().gap(6).pt(10).child(Text(cfg.message || "kitt config get failed", p.color("bad"), TEXT.title));
    else if (this.screen === "test") content = this.renderChecks(f, p);
    else content = this.renderSection(f, p);
    return v_flex().id("settings").track_focus(this.handle).size_full().min_h(0).overflow_hidden()
      .rounded(12).border_1().border_color(t.border).bg(p.base).text_color(t.foreground).text_size(TEXT.row)
      .on_key_down((e, cx) => this.settingsKeyDown(e, cx))
      .child(this.settingsHeader(f, p))
      .child(h_flex().items_stretch().flex_1().min_h(0).min_w(0)
        .child(this.settingsNav(f, p))
        .child(v_flex().flex_1().min_w(0).min_h(0).px(18).pt(14).pb(8).gap(10).child(content)))
      .child(this.settingsFoot(f, p));
  }

  settingsHeader(f, p) {
    const t = p.t, cfg = this.cfg;
    const pending = S.pendingKeys(this.draft).length;
    const path = cfg && cfg.repo ? S.tildePath(cfg.repo.path, home()) : "";
    const repos = cfg && cfg.kitt ? cfg.kitt.repos : [];
    return h_flex().flex_none().h(52).px(16).gap(10).items_center().border_b(1).border_color(t.border).min_w(0)
      .child(Icon("gear", 16).text_color(t.muted))
      .child(div().flex_none().text_size(TEXT.head).font_semibold().child("Settings"))
      .children(repos.length > 1 ? repos.map((r) => {
        const on = r.name === this.repo;
        return h_flex().id(`sr-${r.name}`).h(26).px(9).gap(6).items_center().rounded(6).cursor_pointer()
          .border_1().border_color(on ? t.accent : t.border).when(on, (el) => el.bg(tint(t.accent, "26")))
          .text_size(TEXT.small).text_color(on ? t.foreground : t.muted)
          .on_click((_e, cx) => {
            if (S.pendingKeys(this.draft).length) { this.note = { text: "save or drop (r) the changes first", tone: "warn" }; cx.notify(); return; }
            this.repo = r.name; this.cfg = null; this.loadConfig(cx); cx.notify();
          })
          .child(r.name);
      }) : [])
      .child(div().flex_1().min_w(0).truncate().font_family(f.mono).text_size(TEXT.meta).text_color(t.muted).child(path))
      .when(this.saving, (el) => el.child(h_flex().gap(5).items_center().child(Spinner(p.color("accent"), 11)).child(Text("saving…", t.muted, TEXT.meta))))
      .when(pending > 0, (el) => el.child(Pill(`${M.plural(pending, "change", "changes")} pending`, p.color("accent"), { bold: true, fixed: true })))
      .child(Button("s-test", "Test", p, (cx) => this.runTest(cx), { key: "t", icon: "check" }))
      .child(Button("s-save", "Save", p, (cx) => this.save(cx), { key: "s", primary: pending > 0, color: pending > 0 ? p.color("accent") : undefined, off: pending === 0 }));
  }

  settingsNav(f, p) {
    const t = p.t;
    const nav = S.navItems(this.cfg);
    const bySec = S.issuesBySection(this.cfg);
    const pendingSecs = new Set(S.diffRows(this.cfg, this.draft).map((d) => d.section));
    const item = (id, title, lead, on, onClick, counts, dot) => h_flex().id(`nav-${id}`).flex_none().h(32).px(8).gap(8).items_center().rounded(7).min_w(0)
      .when(on, (el) => el.bg(t.selected)).cursor_pointer().hover((s) => s.bg(on ? t.selected : t.hover))
      .on_click((_e, cx) => { this.endEdit(false); onClick(cx); cx.notify(); })
      .child(lead)
      .child(div().flex_1().min_w(0).truncate().text_size(TEXT.row).text_color(on ? t.foreground : t.muted).when(on, (el) => el.font_medium()).child(title))
      .when(Boolean(dot), (el) => el.child(Dot(p.color("accent"), 6)))
      .when(Boolean(counts && (counts.errors || counts.warnings)), (el) => el.child(Pill(String(counts.errors || counts.warnings), p.color(counts.errors ? "bad" : "warn"), { h: 18, px: 6, size: 11.5, fixed: true, bold: true })));
    return v_flex().w(200).flex_none().h_full().p(10).gap(2).border_r(1).border_color(t.border)
      .children(nav.map((s, i) => item(s.id, s.title,
        s.id === "kitt" ? h_flex().w(18).flex_none().justify_center().child(Wordmark(t, 5.5)) : Tile(s.title[0].toUpperCase(), t[M.tileColor(s.id)] || t.accent, t, 18),
        this.screen === "section" && this.sec === i, () => { this.screen = "section"; this.sec = i; this.cursor = 0; }, bySec[s.id], pendingSecs.has(s.id))))
      .when(Boolean(this.cfg && this.cfg.repo), (el) => el.child(div().flex_none().h(1).mt(8).mb(8).bg(t.border))
        .child(item("test", "Test", h_flex().w(18).flex_none().justify_center().child(Icon("check", 14).text_color(t.muted)), this.screen === "test", (cx) => this.runTest(cx))));
  }

  renderSection(f, p) {
    const t = p.t;
    const nav = S.navItems(this.cfg), s = nav[this.sec] || nav[0];
    const rows = this.rowsNow();
    if (this.cursor >= rows.length) this.cursor = Math.max(0, rows.length - 1);
    const els = rows.map((row, i) => this.settingRow(row, i, i === this.cursor, f, p));
    return v_flex().flex_1().min_h(0).gap(8)
      .child(h_flex().flex_none().h(28).gap(10).items_center().min_w(0)
        .child(div().flex_none().text_size(TEXT.head).font_semibold().child(s.title))
        .child(Text(s.about || "", t.muted, TEXT.small)))
      .child(v_flex().id("set-list").flex_1().min_h(0).gap(2).overflow_y_scrollbar().track_scroll(this.listScroll).children(els));
  }

  rowFrame(i, on, p, el) {
    const t = p.t;
    return el.id(`set-${i}`).flex_none().rounded(7).min_w(0)
      .when(on, (e) => e.bg(t.selected)).hover((s) => s.bg(on ? t.selected : t.hover))
      .on_mouse_down("left", (_e, cx) => {
        if (this.edit && this.cursor === i) return;
        this.endEdit(false);
        this.handle.focus();
        this.cursor = i;
        cx.notify();
      });
  }

  /** A row of the settings: label · value; then the help, or kitt's issue with it. */
  line(i, on, p, label, value, help, helpTone, dot) {
    const t = p.t;
    return this.rowFrame(i, on, p, v_flex().px(10).py(8).gap(3))
      .child(h_flex().min_h(28).gap(12).items_center().min_w(0)
        .child(h_flex().w(170).flex_none().gap(6).items_center().min_w(0)
          .child(Text(label, t.foreground, TEXT.row).font_medium())
          .when(Boolean(dot), (el) => el.child(div().id(`pd-${i}`).tooltip("changed, not saved yet").child(Dot(p.color("accent"), 6)))))
        .child(h_flex().flex_1().min_w(0).items_center().child(value)))
      .when(Boolean(help), (el) => el.child(div().pl(182).min_w(0).child(div().text_size(TEXT.meta).text_color(helpTone || t.muted).child(help))));
  }

  choiceEl(id, choices, cur, p, onPick) {
    const t = p.t;
    return h_flex().gap(4).items_center().children(choices.map((c) => {
      const on = c === cur;
      return h_flex().id(`${id}-${c}`).h(26).px(10).items_center().rounded(6).cursor_pointer()
        .border_1().border_color(on ? t.accent : t.border).when(on, (el) => el.bg(tint(t.accent, "26")))
        .text_size(TEXT.small).text_color(on ? t.foreground : t.muted)
        .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
        .on_click((_e, cx) => { cx.stop_propagation(); onPick(c, cx); cx.notify(); })
        .child(c);
    }));
  }

  settingRow(row, i, on, f, p) {
    const t = p.t, cfg = this.cfg, k = cfg.kitt;
    switch (row.type) {
      case "herdr":
        return this.line(i, on, p, "herdr", h_flex().gap(10).items_center()
          .child(this.choiceEl("herdr", ["auto", "app", "tui"], k.herdr || "auto", p, (c, cx) => this.globalOp(cx, { op: "herdr", value: c }, `kitt uses ${c}`)))
          .child(Text(`uses: ${k.using}`, t.muted, TEXT.small)),
        "which herdr kitt opens lanes in: auto takes the app when it runs");
      case "repos":
        return this.line(i, on, p, "repos", v_flex().gap(4).min_w(0).children(k.repos.length ? k.repos.map((r) => h_flex().gap(8).items_center().min_w(0)
          .child(div().flex_none().text_size(TEXT.row).font_medium().child(r.name))
          .child(div().flex_1().min_w(0).child(Mono(S.tildePath(r.path, home()), t.muted, f, TEXT.meta)))
          .child(Pill(r.source === "repo" ? "kitt.toml" : r.source === "home" ? "kitt's home" : "detected", t.muted, { fixed: true, h: 20, size: TEXT.label })))
          : [Text("none: run kitt repo add inside a repo", p.color("warn"), TEXT.small)]),
        "the repos kitt knows; kitt repo add / kitt repo rm change them");
      case "serve": {
        const s = this.serve;
        return this.line(i, on, p, "kitt serve", h_flex().gap(10).items_center()
          .child(s && s.running ? Pill(`runs · pid ${s.pid}`, p.color("good"), { fixed: true, icon: "check" }) : Pill("not running", p.color("warn"), { fixed: true, icon: "warning" }))
          .child(Button("s-restart", s && s.running ? "Restart" : "Start", p, (cx) => this.restartServe(cx), { icon: "refresh" })),
        "writes the board's view when something changes; the board starts it when it is not running");
      }
      case "mod":
        return this.line(i, on, p, "herdr app", Text(k.mod.detail, k.mod.current ? t.foreground : p.color("warn"), TEXT.small),
          "kitt herdr install puts the kitt button, the sidebar's list and ctrl-shift-j in; kitt herdr uninstall takes them out");
      case "home":
        return this.line(i, on, p, "kitt's home", Mono(S.tildePath(k.home, home()), t.foreground, f, TEXT.mono), "state, leases and this board's view; KITT_HOME moves it");
      case "apps":
        return this.line(i, on, p, "apps", v_flex().gap(3).min_w(0).children(cfg.repo.apps.map((a) => h_flex().gap(8).items_center().min_w(0)
          .child(div().w(90).flex_none().child(Text(a.name, t.foreground, TEXT.small).font_medium()))
          .child(Pill(a.kind, t.muted, { fixed: true, h: 20, size: TEXT.label }))
          .when(a.port > 0, (el) => el.child(Mono(`:${a.port}`, p.color("cyan"), f, TEXT.meta)))
          .when(a.shared, (el) => el.child(Pill("shared", p.color("warn"), { fixed: true, h: 20, size: TEXT.label })))
          .child(div().flex_1().min_w(0).child(Mono(a.dir, t.muted, f, TEXT.meta))))),
        "what kitt found in the repo; each lane gets its own ports for them");
      default: break;
    }
    const fl = row.field;
    const v = S.valueOf(cfg, this.draft, fl.key);
    const pending = Boolean(this.draft[fl.key]);
    const editing = Boolean(this.edit) && this.edit.key === fl.key;
    const issues = S.issuesFor(cfg, fl.key);
    let value;
    if (editing) {
      value = div().flex_1().min_w(0).h(30).px(8).flex().items_center().rounded(7).border_1()
        .border_color(this.edit.error ? p.color("bad") : t.accent).bg(t.background)
        .child(Input.new(this.edit.input).w_full().text_size(TEXT.row).text_color(t.foreground));
    } else if (fl.type === "bool") {
      const cur = v === undefined ? S.effectiveOf(cfg, fl.key) === true : v === true;
      value = Switch(`sw-${i}`, cur, p, () => { this.cursor = i; this.draft = S.setDraft(cfg, this.draft, fl.key, !cur); });
    } else if (fl.type === "enum") {
      const cur = v === undefined ? S.effectiveOf(cfg, fl.key) : v;
      value = this.choiceEl(`en-${i}`, fl.choices || [], cur, p, (c) => { this.cursor = i; this.draft = S.setDraft(cfg, this.draft, fl.key, c); });
    } else if (v === undefined) {
      const d = S.defaultText(cfg, fl);
      value = Text(d ? `${d}  (default)` : "not set", t.muted, TEXT.small);
    } else {
      const text = S.formatValue(fl, v);
      value = fl.type === "text" || fl.type === "string" && !/[/\\.]/.test(text) ? Text(text, t.foreground, TEXT.row) : Mono(text, t.foreground, f, TEXT.mono);
    }
    let help = fl.help, tone = null;
    if (issues.length) { help = `${issues[0].message}${issues[0].fix ? ` · ${issues[0].fix}` : ""}`; tone = p.color(issues[0].severity === "error" ? "bad" : "warn"); }
    if (editing && this.edit.error) { help = this.edit.error; tone = p.color("bad"); }
    else if (editing) help = fl.type.endsWith("[]") ? "comma separated · empty: kitt's default · enter keeps it · esc drops it" : "empty: kitt's default · enter keeps it · esc drops it";
    return this.line(i, on, p, fl.label || fl.key, value, help, tone, pending)
      .on_click((e, cx) => { if (!editing && e && e.click_count === 2) { this.startEdit(fl); cx.notify(); } });
  }

  renderChecks(f, p) {
    const t = p.t;
    if (this.testing || !this.checks) return h_flex().gap(8).pt(10).items_center().child(Spinner(t.muted)).child(Text("testing: tools, kitt serve, the mod, the repos…", t.muted, TEXT.title));
    const bad = this.checks.filter((c) => !c.ok).length;
    return v_flex().flex_1().min_h(0).gap(8)
      .child(h_flex().flex_none().h(28).gap(10).items_center()
        .child(div().text_size(TEXT.head).font_semibold().child("Test"))
        .child(bad ? Pill(`${M.plural(bad, "problem", "problems")}`, p.color("bad"), { fixed: true, bold: true }) : Pill("all good", p.color("good"), { fixed: true, icon: "check" })))
      .child(v_flex().id("checks").flex_1().min_h(0).gap(2).overflow_y_scrollbar().children(this.checks.map((c, i) => {
        const tone = c.ok ? "good" : c.severity === "warning" ? "warn" : "bad";
        return v_flex().id(`ck-${i}`).flex_none().px(10).py(6).gap(2).rounded(7)
          .child(h_flex().gap(10).items_center().min_w(0)
            .child(Icon(c.ok ? "check" : c.severity === "warning" ? "warning" : "x", 14).text_color(p.color(tone)))
            .child(div().w(70).flex_none().child(Text(c.section, t.muted, TEXT.meta)))
            .child(div().w(130).flex_none().child(Text(c.id, t.foreground, TEXT.row).font_medium()))
            .child(div().flex_1().min_w(0).child(Text(c.detail, c.ok ? t.muted : t.foreground, TEXT.small))))
          .when(Boolean(c.fix), (el) => el.child(div().pl(224).child(Mono(c.fix, p.color("accent"), f, TEXT.meta))));
      })));
  }

  settingsFoot(f, p) {
    const t = p.t;
    const n = this.note;
    const parts = this.edit ? [["enter", "keeps it"], ["esc", "drops it"]]
      : this.screen === "test" ? [["esc", "back"]]
      : [["enter", "edits"], ["u", "default"], ["tab", "section"], ["s", "saves"], ["r", "drops changes"], ["esc", "closes"]];
    return h_flex().flex_none().h(40).px(16).gap(6).items_center().border_t(1).border_color(t.border).min_w(0)
      .child(div().flex_1().min_w(0).child(n ? Text(n.text, n.tone === "dim" ? t.muted : p.color(n.tone), TEXT.small) : div()))
      .children(parts.flatMap(([k, label]) => [KeyCap(k, t, f, p.base), Text(label, t.muted, TEXT.meta).mr(6)]));
  }
}
