// kitt's sidebar for the herdr app: one list instead of the app's two. On top the
// pinned agents (the main chats that lead a repo's lanes), under them the spaces,
// worktrees under their checkout, each with its agents and tabs. The order is
// that of Better Sidebar's combined list (NOTICE), the rows are Herdr's own.
//
// kitt herdr install puts it in the layout beside the app's two blocks, which stay
// there hidden: kitt herdr uninstall, --no-sidebar and the way out below show them
// again. A mod of its own: it takes no keyboard focus (the kitt mod does), and an
// error in the board does not take the list of spaces with it.
//
// What the app knows comes from the app. A lane's pull request comes from kitt's
// view.json; without kitt serve the list is the same, only without it.

import { View, div, svg } from "gpui-kit";
import { h_flex, v_flex, ScrollHandle } from "gpui-base";
import {
  agents, appHome, checking, exec, focused, keys, layout, notify, panes, readTextFile, run, setAgentOrder,
  shared, spaces, terminals, theme, watchFolder, window,
} from "herdr";
import { AgentRows, mark } from "./agents.js";
import { SpaceList, place } from "./spaces.js";
import { arrange, isFresh, laneOf, mostUrgent, prOf, readLanes } from "./lanes.js";

const icon = (name, size) => svg(`mods/kitt-sidebar/icons/${name}.svg`).size(size).flex_none();
// The status colours of kitt's board (mods/kitt/model.js, VIVID).
const PR = { open: "#3fb950", merged: "#a371f7", closed: "#f85149", draft: null, bad: "#f85149", warn: "#d29922", good: "#3fb950", accent: "#58a6ff" };
const PR_ICON = { merged: "merged", closed: "x", draft: "draft" };

function findNode(node, id) {
  if (node?.id === id) return node;
  for (const child of node?.children ?? []) {
    const found = findNode(child, id);
    if (found) return found;
  }
  return null;
}

/** The app's own two lists back in this one's place, until kitt herdr install --sidebar. */
function showHerdrLists() {
  run("layout.show", { id: "spaces" });
  run("layout.show", { id: "agents" });
  run("layout.hide", { id: "kitt-sidebar" });
}

export default class KittSidebar extends View {
  init(_props, cx) {
    this.scroll = ScrollHandle.new();
    this.view = null;
    this.fresh = false;
    try {
      this.spaces = new SpaceList(cx, !checking());
      this.agents = new AgentRows();
    } catch (e) { this.broken = e; }
    if (checking()) return;
    cx.spawn(async (cx) => {
      let conf = null;
      try { conf = JSON.parse(await readTextFile(`${appHome()}/mods/kitt-sidebar/kitt.json`)); } catch {}
      if (!conf?.view) return;
      this.binary = conf.binary;
      this.file = conf.view;
      this.follow(cx);
      await this.read(cx);
    });
    // Ages, and a kitt serve that started or stopped.
    cx.timer.every(30000, (cx) => {
      if (!window()?.visible) return;
      if (this.file && !this.following) this.follow(cx);
      this.read(cx);
      cx.notify();
    });
  }

  async close() {
    this.closed = true;
    try { this.watch?.cancel(); } catch {}
    try { this.scroll.release(); } catch {}
  }

  // ---- kitt's view.json ---------------------------------------------------------

  async read(cx) {
    if (!this.file) return;
    let text = null;
    try { text = await readTextFile(this.file); } catch {}
    if (this.closed) return;
    const view = text === null ? null : readLanes(text);
    // A file caught half written keeps what was read before; it goes stale by its time.
    if (view) this.view = view;
    const fresh = isFresh(this.view, Date.now());
    const drawn = JSON.stringify(fresh ? this.view.lanes.map(({ path, row }) => [path, row.branch, prOf(row)]) : null);
    if (drawn === this.drawn) return;
    this.drawn = drawn;
    this.fresh = fresh;
    cx.notify();
  }

  follow(cx) {
    this.following = true;
    cx.spawn(async (cx) => {
      try {
        while (!this.closed) {
          this.watch = watchFolder(this.file.replace(/[\\/][^\\/]*$/, ""));
          await this.watch;
          if (this.closed) return;
          if (window()?.visible) await this.read(cx);
        }
      } catch {}
      this.following = false;
    });
  }

  openPr(pr, cx) {
    cx.spawn(async () => {
      let r;
      try { r = await exec(this.binary, ["--herdr=app", "act", "--action", pr.action, "--row", pr.row]); } catch (e) { r = { code: -1, stderr: String(e?.message ?? e) }; }
      if (r.code !== 0) notify({ title: "kitt", level: "warning", body: `${pr.text} did not open: ${(r.stderr || r.stdout || "").trim().split("\n").pop()}` });
    });
  }

  badge(t, w, ps) {
    if (!this.fresh || w.machine) return null;
    const pr = prOf(laneOf(this.view, place(w, ps), w.branch));
    if (!pr) return null;
    return h_flex().id(`pr-${w.id}`).h(18).px(4).gap(3).flex_none().items_center().rounded(4).text_size(11.5)
      .text_color(PR[pr.tone] ?? PR[pr.state] ?? t.dim).tooltip(pr.detail)
      .child(icon(PR_ICON[pr.state] ?? "pr", 12)).child(pr.text)
      .when(Boolean(pr.action), (el) => el.cursor_pointer().hover((s) => s.bg(t.hover))
        .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
        .on_click((_e, cx) => { cx.stop_propagation(); this.openPr(pr, cx); }));
  }

  // ---- the list --------------------------------------------------------------------

  /** Tells the space rows what stands under them, and the app the order its next-agent keys take. */
  arrange(t, rail, all) {
    const read = this.agents.read(agents(), terminals());
    // Folded, there is no tree to stand in: a helper with a tab has a cell of its own.
    const { pinned, under } = arrange(all, read.agents, rail ? new Set() : read.helpers);
    const focus = focused();
    const ps = panes();
    const order = pinned.map((a) => a.address);
    const own = (w) => (under.get(w.id) ?? []).flatMap((x) => (x.agent ? [x.agent] : []));
    this.spaces.under = (w) => {
      const items = under.get(w.id) ?? [];
      order.push(...own(w).map((a) => a.address));
      if (rail) return own(w).map((a) => this.agents.cell(t, a));
      return items.flatMap((x) => (x.agent ? this.agents.rows(t, x.agent, focus?.agent, false)
        : [this.agents.tabRow(t, w, x.tab, w.active && x.tab.id === focus?.tab)]));
    };
    this.spaces.quiet = (w) => (under.get(w.id) ?? []).some((x) => (x.agent ? x.agent.focused : x.tab.id === focus?.tab));
    this.spaces.summary = (w) => {
      const mine = own(w);
      return h_flex().flex_none().gap(3).items_center().text_size(11.5).text_color(t.dim)
        .child(String((under.get(w.id) ?? []).length)).when(mine.length > 0, (el) => el.child(mark(t, mostUrgent(mine.map((a) => a.status)), true)));
    };
    this.spaces.badge = (w) => this.badge(t, w, ps);
    return { pinned, shown: focus?.agent, order };
  }

  button(t, id, glyph, label, action) {
    return h_flex().id(id).size(26).flex_none().items_center().justify_center().rounded(7)
      .text_color(t.dim).hover((s) => s.bg(t.hover).text_color(t.foreground)).cursor_pointer().tooltip(label)
      .on_mouse_down("left", (_e, cx) => cx.stop_propagation()).on_click(action).child(icon(glyph, 15));
  }

  heading(t, title) {
    return h_flex().h(30).flex_none().px(8).mx(8).items_center().justify_between()
      .text_size(11.5).font_medium().text_color(t.dim).child(title);
  }

  // On a Mac the window's buttons take the row above, so the app has its search here.
  search(t) {
    const bound = keys().find((k) => k.section === "global" && k.action === "app.palette")?.keys ?? "";
    const hint = bound.split(" ").length > 1 ? "" : bound.split("-").map((k) => ({ cmd: "⌘", secondary: "⌘", shift: "⇧", alt: "⌥", ctrl: "⌃" }[k] ?? k.toUpperCase())).join("");
    return h_flex().flex_none().px(8).child(h_flex().id("kitt-side-search").h(28).flex_1().min_w(0).items_center().px(9).gap(8).rounded(7)
      .bg(t.hover).text_color(t.dim).hover((s) => s.bg(t.selected).text_color(t.foreground)).cursor_pointer()
      .on_click(() => run("app.palette"))
      .child(div().flex_1().min_w(0).truncate().text_size(12.5).child("Search or run"))
      .when(Boolean(hint), (el) => el.child(div().flex_none().text_size(11).child(hint))));
  }

  /** "Spaces", and how many agents need you: a click goes to the first. */
  spacesTitle(t) {
    const need = this.agents.agents.filter((a) => a.status === "blocked");
    return h_flex().gap(6).items_center().child("Spaces")
      .when(need.length > 0, (el) => el.child(div().id("kitt-side-need").text_color(t.blocked).cursor_pointer()
        .tooltip(need.map((a) => a.space_name).join(", ")).on_click(() => run("pane.focus", { pane: need[0].pane }))
        .child(`${need.length} ${need.length === 1 ? "needs" : "need"} you`)));
  }

  cancelDrag(cx) {
    if (this.spaces.pressed === null) return;
    this.spaces.pressed = this.spaces.over = null;
    cx.notify();
  }

  reveal() {
    if (this.spaces.activeAt >= 0) this.scroll.scroll_to_item(this.spaces.activeAt);
  }

  pinned(t, rail, pinned, shown) {
    const rows = pinned.flatMap((a) => (rail ? [this.agents.cell(t, a)] : this.agents.rows(t, a, shown, true)));
    const box = v_flex().id("kitt-side-pinned").flex_none().px(rail ? 0 : 8).children(rows);
    return rows.length > 8 ? box.h(rail ? 200 : 220).overflow_y_scrollbar().mode("hover") : box;
  }

  list(t, rail) {
    const all = spaces();
    const { pinned, shown, order } = this.arrange(t, rail, all);
    const rows = this.spaces.rows(t, rail, all);
    setAgentOrder(order);
    const active = all.find((s) => s.active)?.id;
    if (active !== this.revealed || this.spaces.activeAt !== this.revealedAt || this.rail !== rail) {
      this.revealed = active;
      this.revealedAt = this.spaces.activeAt;
      this.rail = rail;
      this.reveal();
    }
    const w = window();
    const add = this.button(t, "kitt-side-new-space", "plus", "New space", () => run("space.new"));
    return v_flex().size_full().min_h(0).text_size(13)
      .on_window_mouse_move((e, cx) => { if (e.pressed_button !== "left") this.cancelDrag(cx); })
      .when(w?.platform === "macos" && !rail && !w.fullscreen, (el) => el.child(this.search(t)))
      // The pinned agents stand still while the spaces scroll; many of them scroll by themselves.
      .when(pinned.length > 0, (el) => el
        .when(!rail, (el) => el.child(this.heading(t, "Pinned").mt(1)))
        .child(this.pinned(t, rail, pinned, shown))
        .child(div().flex_none().h(1).mt(5).mx(rail ? 6 : 16).bg(t.border)))
      .child(rail ? h_flex().h(30).flex_none().mt(1).items_center().justify_center().child(add)
        : this.heading(t, this.spacesTitle(t)).mt(1).pr(0).child(add))
      .child(v_flex().id("kitt-side-spaces").flex_1().min_h(0).px(rail ? 0 : 8).pb(8)
        .overflow_y_scrollbar().mode("hover").track_scroll(this.scroll)
        .on_size_change((_size, cx) => { this.reveal(); cx.notify(); })
        .on_mouse_up("left", (_e, cx) => this.cancelDrag(cx))
        .children(rows))
      .when(rail, (el) => el.child(h_flex().h(28).flex_none().items_center().justify_center()
        .child(div().id("kitt-side-expand").text_color(t.dim).hover((s) => s.text_color(t.foreground)).tooltip("Expand sidebar")
          .on_click(() => this.expand()).child("»"))));
  }

  // Back to the width the app's own fold button remembers (sheet-side/sidebar.js).
  expand() {
    const width = shared(JSON.stringify(["sidebar.width", shared("layout")]));
    run("layout.resize", { id: "sidebar", px: typeof width === "number" && width >= 160 ? width : 268 });
  }

  /** The list does not draw (an app update changed what it uses, say): every space is still a click away. */
  plain(t, error) {
    return v_flex().id("kitt-side-plain").size_full().min_h(0).px(8).gap(2).text_size(13).overflow_y_scrollbar()
      .child(div().id("kitt-side-way-out").p(8).rounded(7).bg(t.hover).text_size(12).text_color(t.foreground).cursor_pointer()
        .tooltip(String(error?.message ?? error)).on_click(showHerdrLists)
        .child("kitt's list does not work here. Click for Herdr's own lists."))
      .children(spaces().map((s) => h_flex().id(`plain-${s.id}`).h(28).flex_none().px(8).rounded(7).items_center().cursor_pointer()
        .when(s.active, (el) => el.bg(t.selected)).hover((st) => st.bg(t.hover))
        .on_click(() => run("space.select", { id: s.id })).child(div().min_w(0).truncate().child(s.name))));
  }

  render() {
    const t = theme();
    if (!this.broken) {
      try {
        return this.list(t, (findNode(layout(), "sidebar")?.size?.px ?? 268) < 160);
      } catch (e) {
        if (checking()) throw e;
        if (this.said !== String(e)) { this.said = String(e); console.log("kitt sidebar:", e?.stack ?? e); }
        return this.plain(t, e);
      }
    }
    if (checking()) throw this.broken;
    return this.plain(t, this.broken);
  }
}
