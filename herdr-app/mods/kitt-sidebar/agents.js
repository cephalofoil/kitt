// kitt's sidebar: the rows of agents, their helpers and tabs without an agent.
// Adapted from Herdr Desktop's shipped sheet-side mod (agents.js, version 0.1.21,
// https://github.com/herdrdev/herdr-app, Apache License 2.0: see NOTICE).
// Changed by kitt: the rows stand under their space or in the pinned group
// instead of in a list with sections of its own, a tab has a row, an agent's age
// is the app's, a tab named after its program shows the agent's title, right
// click opens the tab's menu.

import { div, image, svg } from "gpui-kit";
import { h_flex } from "gpui-base";
import { hc, layoutOptions, openOverlay, panes, run, spaces } from "herdr";
import { age, mostUrgent } from "./lanes.js";

const icon = (name, size) => svg(`mods/kitt-sidebar/icons/${name}.svg`).size(size).flex_none();

const clean = s => (s ?? "").replace(/^(?:\[ [!.] \] |[✋⏳]\uFE0F?(?=\s)|(?!(?:\p{Emoji}\uFE0F|[#*]\u20E3))[^\p{L}\p{N}\p{Ps}\p{Pi}\p{Emoji_Presentation}])+/u, "").trim();

/** Tab id -> the pane that speaks for it: its agent's, else the focused one. */
function leadPanes() {
  const leads = new Map();
  for (const pane of panes()) {
    if (!pane.terminal) continue;
    const lead = leads.get(pane.tab);
    if (!lead || (!lead.program?.agent && (pane.program?.agent || (!lead.focused && pane.focused)))) leads.set(pane.tab, pane);
  }
  return leads;
}

function labelsFor(list, leads) {
  const tabs = new Map(spaces().flatMap(s => s.tabs ?? []).map(tab => [tab.id, tab]));
  const counts = new Map();
  for (const a of list) counts.set(a.tab, (counts.get(a.tab) ?? 0) + 1);
  return new Map(list.map(a => {
    const tab = tabs.get(a.tab);
    const many = counts.get(a.tab) > 1;
    const lead = many ? a : leads.get(a.tab);
    const program = lead?.program?.name;
    const live = clean(lead?.title);
    const path = /^[~/]|^[A-Za-z]:\\/.test((lead?.title ?? "").replace(/^[^\p{L}\p{N}~/]+/u, ""));
    const telling = live && live !== (lead?.terminal ?? lead?.address) && live !== program && !path && !live.includes("@") && live.toLowerCase() !== lead?.program?.key;
    // kitt calls an agent's tab after its command ("claude"): the icon says that already.
    const plain = tab && (!tab.named || many || tab.name === program || tab.name.toLowerCase() === lead?.program?.key);
    const label = tab ? (plain && telling ? live : tab.name) : a.title || program || "";
    return [a.address, /^\d+$/.test(label) ? a.program?.name || label : label];
  }));
}

export function programIcon(program, size, t) {
  if (!program?.icon) return null;
  return program.tint
    ? svg(program.icon).size(size).flex_none().text_color(t.foreground)
    : image(program.icon).size(size).flex_none();
}

export function mark(t, status, compact = false) {
  if (status === "blocked") return h_flex().h(18).px(compact ? 4 : 6).flex_none().items_center().justify_center().rounded(5)
    .bg(t.blocked + "26").text_color(t.blocked).text_size(10.5).font_semibold().child(compact ? "!" : "Needs you");
  const slot = h_flex().w(14).flex_none().items_center().justify_center();
  if (status === "working") return slot.child(icon("spinner", 12).text_color(t.working).spin(900));
  const dot = div().size(7).rounded_full();
  if (status === "idle") return slot.child(dot.border(1.5).border_color(t.idle ?? t.dim));
  return status === "done" ? slot.child(dot.bg(t.done)) : slot;
}

// Agent address -> helpers folded (true) or shown (false), as the person last chose.
function helperChoices() {
  try {
    const value = JSON.parse(localStorage.getItem("helpers.folded") ?? "{}");
    return value && typeof value === "object" && !Array.isArray(value) ? value : {};
  } catch { return {}; }
}

const tabMenu = (id, space) => (_e, cx) => {
  cx.stop_propagation();
  openOverlay({ mod: "menu", kind: "popup", width: 200, props: { tab: "tab", target: { id, space } } });
};

export class AgentRows {
  constructor() {
    this.pendingPins = new Map();
    this.writingPins = new Set();
  }

  togglePin(agent, cx) {
    const request = { pinned: !agent.pinned, accepted: false, visible: true };
    const address = agent.address;
    this.pendingPins.set(address, request);
    this.hovered = null; // the row moves away from under the pointer
    cx.notify();
    // The feedback can expire while an older request still holds up this one.
    cx.timer.after(4000, cx => {
      if (this.pendingPins.get(address) !== request) return;
      request.visible = false;
      if (request.accepted) this.pendingPins.delete(address);
      cx.notify();
    });
    // The label terminal.pin writes, with a result to check. One write at a time a
    // row, so a slow pin cannot overwrite a newer unpin.
    if (this.writingPins.has(address)) return;
    this.writingPins.add(address);
    cx.spawn(async cx => {
      try {
        for (let next = this.pendingPins.get(address); next; next = this.pendingPins.get(address)) {
          let accepted = false;
          try {
            accepted = (await hc(["label", address, `herdr.pinned=${next.pinned ? "1" : ""}`])).code === 0;
          } catch {}
          if (this.pendingPins.get(address) !== next) continue;
          if (accepted && next.visible) next.accepted = true;
          else this.pendingPins.delete(address);
          cx.notify();
          break;
        }
      } finally {
        this.writingPins.delete(address);
      }
    });
  }

  /** One render's agents: the pins as just clicked, each one's helpers, and which stand under a parent. */
  read(all, terminals) {
    this.agents = all.map(agent => {
      const request = this.pendingPins.get(agent.address);
      if (!request?.visible) return agent;
      if (request.accepted && agent.pinned === request.pinned) {
        this.pendingPins.delete(agent.address);
        return agent;
      }
      return { ...agent, pinned: request.pinned };
    });
    this.listed = new Map(all.map(a => [a.address, a.status]));
    const families = new Map();
    for (const k of terminals) {
      if (!k.parent || k.state !== "live") continue;
      if (!families.has(k.parent)) families.set(k.parent, []);
      families.get(k.parent).push(k);
    }
    const tree = (parent, lead = []) => (families.get(parent) ?? []).flatMap((k, i, members) => {
      const last = i === members.length - 1;
      const status = this.listed.get(k.address) ?? (k.status === "error" ? "blocked" : k.status === "done" ? "idle" : k.status);
      return [{ terminal: k, status, lines: [...lead, last ? "└" : "├"] }, ...tree(k.address, [...lead, last ? "" : "│"])];
    });
    this.helpers = new Map(all.map(a => [a.address, tree(a.address)]));
    this.leads = leadPanes();
    this.labels = labelsFor(this.agents, this.leads);
    this.now = Date.now();
    return { agents: this.agents, helpers: new Set([...this.helpers.values()].flatMap(ks => ks.map(k => k.terminal.address))) };
  }

  /** An agent's row and, unless folded, its helpers'. `top`: in the pinned group, where it says its space. */
  rows(t, a, shown, top) {
    const kids = this.helpers.get(a.address) ?? [];
    const forced = kids.some(k => k.status === "blocked"); // a helper that needs you always shows
    const folded = (helperChoices()[a.address] ?? layoutOptions().helpers === "folded") && !forced;
    return [this.row(t, a, kids, folded, forced, top), ...(folded ? [] : kids.map(k => this.helperRow(t, a.address, k, shown)))];
  }

  row(t, a, kids, folded, forced, top) {
    const toggle = (_e, cx) => {
      cx.stop_propagation();
      localStorage.setItem("helpers.folded", JSON.stringify({ ...helperChoices(), [a.address]: !folded }));
      cx.notify();
    };
    const label = this.labels.get(a.address);
    const title = top ? a.space_name || label : label;
    const detail = top && label !== title ? label : "";
    const machine = a.address.includes("/") ? a.address.split("/")[0] : null;
    const pic = programIcon(a.program, 15, t);
    const over = this.hovered === a.address;
    return h_flex().id(`agent-${a.address}`).h(28).px(8).gap(7).rounded(7).flex_none().items_center()
      .when(a.focused, el => el.bg(t.selected)).hover(s => s.bg(t.hover)).cursor_pointer()
      .tooltip([a.space_name, label, machine].filter(Boolean).join(" · "))
      .on_hover((on, cx) => {
        if (on) this.hovered = a.address;
        else if (this.hovered === a.address) this.hovered = null;
        cx.notify();
      })
      .on_click(() => run("pane.focus", { pane: a.pane }))
      .on_mouse_down("right", tabMenu(a.tab, a.space))
      .when(Boolean(pic), el => el.child(div().id(`agent-icon-${a.address}`).flex_none().child(pic)
        .when(kids.length > 0 && !forced, el => el.on_click(toggle))))
      .child(h_flex().flex_1().min_w(0).items_center().gap(5)
        .child(div().min_w(0).truncate().when(Boolean(detail), el => el.max_w(112))
          .text_color(a.status === "idle" && !a.focused ? t.muted : t.foreground).child(title))
        .when(Boolean(detail), el => el.child(div().flex_1().min_w(0).truncate().text_color(t.dim).child(`· ${detail}`))))
      .when(Boolean(machine), el => el.child(div().text_size(10).text_color(t.dim).child(machine)))
      .when(kids.length > 0, el => el.child(h_flex().id(`helper-fold-${a.address}`).gap(2).flex_none().items_center()
        .text_size(11.5).text_color(folded ? t[mostUrgent(kids.map(k => k.status))] ?? t.dim : t.dim)
        .when(!forced, btn => btn.h(18).px(3).rounded(4).cursor_pointer()
          .hover(s => s.bg(t.hover).text_color(t.foreground))
          .on_click(toggle).tooltip(folded ? "Show helpers" : "Hide helpers"))
        .child(icon(`chevron-${folded ? "right" : "down"}`, 11))
        .when(folded, btn => btn.child(String(kids.length)))))
      .when(over, el => el.child(
        div().id(`pin-${a.address}`).p(2).rounded(4).flex_none().text_color(t.dim).cursor_pointer()
          .hover(s => s.bg(t.hover).text_color(t.foreground))
          .tooltip(a.pinned ? "Unpin" : "Pin to the top")
          .on_click((_e, cx) => { cx.stop_propagation(); this.togglePin(a, cx); })
          .child(icon(a.pinned ? "pin-off" : "pin", 13))))
      // Beside "Needs you" the title needs the room more than the age does.
      .when(!over && a.status !== "blocked", el => el.child(div().flex_none().text_size(11.5).text_color(t.dim).child(age(a.since, this.now))))
      .child(mark(t, a.status));
  }

  helperRow(t, parent, { terminal: k, status, lines }, shown) {
    const pic = programIcon(k.program, 14, t);
    return h_flex().id(`helper-${parent}-${k.address}`).h(26).pl(14).pr(8).rounded(7).flex_none().items_center()
      .when(k.address === shown, el => el.bg(t.selected)).hover(s => s.bg(t.hover)).cursor_pointer()
      .on_click(() => run(this.listed.has(k.address) ? "pane.focus" : "terminal.peek", { terminal: k.address }))
      .children(lines.map(line => div().self_start().mt(-4).w(9).h(17).mr(4).flex_none()
        .when(Boolean(line), el => el.border_l(1.5).border_color(t.input))
        .when(line === "└" || line === "├", el => el.border_b(1.5).rounded_bl(6))))
      .when(Boolean(pic), el => el.child(div().mr(8).child(pic)))
      .child(div().flex_1().min_w(0).truncate().text_color(k.address === shown ? t.foreground : t.muted).child(k.name || k.template || k.program?.name || k.address))
      .child(mark(t, status));
  }

  /** A tab without an agent: its program and its name. */
  tabRow(t, space, tab, lit) {
    const program = this.leads.get(tab.id)?.program;
    return h_flex().id(`tab-${tab.id}`).h(28).px(8).gap(7).rounded(7).flex_none().items_center()
      .when(lit, el => el.bg(t.selected)).hover(s => s.bg(t.hover)).cursor_pointer()
      .tooltip([space.name, tab.name, program?.name].filter(Boolean).join(" · "))
      .on_click(() => { run("space.select", { id: space.id }); run("tab.select", { id: tab.id }); })
      .on_mouse_down("right", tabMenu(tab.id, space.id))
      .child(programIcon(program, 15, t) ?? div().w(15).flex_none())
      .child(div().flex_1().min_w(0).truncate().text_color(lit ? t.foreground : t.muted)
        .child(tab.named || !program?.name ? tab.name : program.name));
  }

  /** The folded sidebar: the program and its state. */
  cell(t, a) {
    return h_flex().flex_none().justify_center().child(h_flex().id(`agent-${a.address}`).w(36).h(26).px(1).gap(3)
      .rounded(6).flex_none().items_center().when(a.focused, el => el.bg(t.selected)).hover(s => s.bg(t.hover))
      .tooltip(`${a.space_name} · ${this.labels.get(a.address)}`).on_click(() => run("pane.focus", { pane: a.pane }))
      .on_mouse_down("right", tabMenu(a.tab, a.space))
      .child(h_flex().flex_1().min_w(0).justify_end().child(programIcon(a.program, 15, t) ?? div().text_color(t.muted).child("·")))
      .child(mark(t, a.status, true)));
  }
}
