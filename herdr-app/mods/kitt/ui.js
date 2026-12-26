// kitt's mod: the look. Small builders over gpui-kit, colours from theme() only
// (proportional UI font, tiles, rounded rows,
// pills, key caps, ring spinners). Never .line_height(n) with a number: it is a
// multiple, not px, and text vanishes.

import { div, svg } from "gpui-kit";
import { h_flex, v_flex } from "gpui-base";
import { theme, settings } from "herdr";
import * as M from "./model.js";

export const TEXT = { label: 11, meta: 12.5, small: 13, row: 14, title: 14.5, head: 15, mono: 13 };
export const ROW_H = 32;

export function metrics() {
  const s = settings() || {};
  const mono = typeof s.font_family === "string" && s.font_family ? s.font_family : "JetBrains Mono";
  return { mono, zoom: Number(s.zoom) || 1 };
}

/**
 * The palette of one render: the theme, a base a step below its darkest colour
 * on dark themes (so "dim" text reads as muted, never grey on grey), and tones.
 */
export function paint() {
  const t = theme(), dark = (settings() || {}).dark !== false;
  const darkest = M.baseColor([t.background, t.canvas, t.chrome, t.ansi0], dark) || t.background;
  const base = dark ? M.darken(darkest, 0.35) : darkest;
  return { t, dark, base, color: (tone) => (tone === "dim" ? t.muted : M.toneColor(tone, t, dark)) };
}

/** A colour with alpha (#rgb, #rrggbb); other values as they are. */
export const tint = (c, a = "26") => M.withAlpha(c, a) || c;

export const Icon = (name, size = 13) => svg(`mods/kitt/icons/${name}.svg`).size(size).flex_none();

export const Spinner = (color, size = 12) => Icon("spinner", size).text_color(color).spin(900);

export const Text = (text, color, size = TEXT.row) => div().min_w(0).truncate().text_size(size).text_color(color).child(String(text));

export const Mono = (text, color, f, size = TEXT.mono) => div().min_w(0).truncate().font_family(f.mono).text_size(size).text_color(color).child(String(text));

/** A pill: tinted fill in its colour; opts.fixed keeps it whole, else it shrinks with an ellipsis. */
export function Pill(text, color, opts = {}) {
  const fill = M.withAlpha(color, opts.alpha || "38");
  let el = h_flex().h(opts.h || 22).px(opts.px === undefined ? 7 : opts.px).gap(5).items_center().rounded(6)
    .text_size(opts.size || TEXT.meta).text_color(color);
  el = opts.fixed ? el.flex_none() : el.flex_shrink(1).min_w(0);
  el = fill ? el.bg(fill) : el.border_1().border_color(color);
  if (opts.bold) el = el.font_semibold();
  if (opts.icon) el = el.child(opts.spin ? Spinner(color, 12) : Icon(opts.icon, 12));
  return el.child(opts.fixed ? String(text) : div().min_w(0).truncate().child(String(text)));
}

export function KeyCap(text, t, f, base) {
  return div().flex_none().min_w(22).h(22).px(6).flex().items_center().justify_center().rounded(5)
    .border_1().border_color(t.input).bg(base || t.background).font_family(f.mono).text_size(12).text_color(t.foreground).child(String(text));
}

export const Dot = (color, size = 7) => div().size(size).flex_none().rounded(size / 2).bg(color);
export const Ring = (color, size = 7) => div().size(size).flex_none().rounded(size / 2).border(1.5).border_color(color);

/** The colour of the lines that tie rows together: quiet, and opaque, so where two meet stays even. */
export const lineColor = (p) => M.mix(p.t.muted, p.base, 0.52);

const LINE = 1.5, BEND = 8;

/**
 * One level of the lines that tie nested rows to their parent (M.rails): h high,
 * w wide, the upright under the middle of the parent's icon (x). A branch leaves
 * the upright in a round bend and stops short of what it points at.
 */
export function Rail(kind, color, h, w = 18, x = 7) {
  const mid = h / 2, left = x - LINE / 2;
  const el = div().relative().flex_none().w(w).h(h);
  if (kind === "none") return el;
  const up = () => div().absolute().left(left).top(0).w(LINE).h(h).bg(color);
  if (kind === "line") return el.child(up());
  // The last branch is the upright's own end; the others leave it on the way.
  const top = kind === "end" ? 0 : mid - BEND;
  const bend = div().absolute().left(left).top(top).w(w - left - 3).h(mid + LINE / 2 - top)
    .border_l(LINE).border_b(LINE).border_color(color).rounded_bl(BEND);
  return kind === "end" ? el.child(bend) : el.child(up()).child(bend);
}

/** An icon with nested rows under it: the upright starts just below it. */
export function Stem(icon, color, h, size = 14) {
  const from = h / 2 + size / 2 + 3;
  return div().relative().flex_none().w(size).h(h).flex().items_center().child(icon)
    .child(div().absolute().left(size / 2 - LINE / 2).top(from).w(LINE).h(h - from).bg(color));
}

/**
 * The lines between n nodes (h high each) in a column and the one node beside
 * them; out: from the one to the many.
 */
export function Fan(n, color, h, out, w = 30) {
  const mid = (n * h) / 2, x = w / 2, half = LINE / 2, gap = 3;
  const bar = (left, top, bw) => div().absolute().left(left).top(top - half).w(bw).h(LINE).bg(color);
  let el = div().relative().flex_none().w(w).h(n * h).child(bar(out ? gap : x - half, mid, x - gap + half));
  for (let i = 0; i < n; i++) {
    const y = i * h + h / 2, high = Math.abs(mid - y);
    if (high < 1) { el = el.child(bar(out ? x : gap, y, x - gap)); continue; }
    // From the node to the middle, round where it turns.
    const above = y < mid;
    let arm = div().absolute().left(out ? x - half : gap).top(above ? y - half : mid).w(x - gap + half).h(high + half).border_color(color);
    arm = above ? arm.border_t(LINE) : arm.border_b(LINE);
    arm = out ? arm.border_l(LINE) : arm.border_r(LINE);
    arm = out ? (above ? arm.rounded_tl(BEND) : arm.rounded_bl(BEND)) : above ? arm.rounded_tr(BEND) : arm.rounded_br(BEND);
    el = el.child(arm);
  }
  return el;
}

/** A letter on a coloured tile; the letter takes what reads best on it. */
export function Tile(letter, color, t, size = 20) {
  return h_flex().size(size).flex_none().rounded(5).bg(color).items_center().justify_center()
    .text_size(size > 18 ? 11.5 : 10.5).font_bold().text_color(M.readableOn(color, [t.background, t.foreground])).child(letter);
}

/**
 * The kitt wordmark (cmd/kitt/logo.go, logoWord): "ki" in the text colour, "tt"
 * in kitt's blue, as two SVGs of the same pixel map (icons/logo-ki.svg and
 * logo-tt.svg, made from M.LOGO), so it stays crisp at every zoom; h its height.
 */
export function Wordmark(t, h) {
  const w = Math.round(h * M.LOGO_ASPECT * 10) / 10;
  const layer = (name, color) => svg(`mods/kitt/icons/${name}.svg`).absolute().top(0).left(0).w(w).h(h).text_color(color);
  return div().relative().flex_none().w(w).h(h)
    .child(layer("logo-ki", t.foreground))
    .child(layer("logo-tt", M.LOGO_BLUE));
}

/** An on/off switch. */
export function Switch(id, on, p, onClick) {
  const t = p.t, accent = p.color("accent");
  return h_flex().id(id).flex_none().gap(7).items_center().cursor_pointer()
    .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
    .on_click((_e, cx) => { cx.stop_propagation(); onClick(cx); cx.notify(); })
    .child(h_flex().w(30).h(18).p(2).rounded(9).bg(on ? accent : t.input).when(on, (el) => el.justify_end())
      .child(div().size(14).rounded(7).bg(on ? M.readableOn(accent, [t.background, t.foreground]) : t.muted)))
    .child(Text(on ? "on" : "off", on ? t.foreground : t.muted, TEXT.small));
}

/** A button: outlined, or tinted in its colour when primary; key: the key that does the same. */
export function Button(id, label, p, onClick, opts = {}) {
  const t = p.t, color = opts.color || t.foreground;
  let el = h_flex().id(id).flex_none().h(opts.h || 28).px(opts.icon && !label ? 7 : 10).gap(6).items_center().rounded(7).border_1()
    .border_color(opts.primary ? color : t.border).text_size(TEXT.small).text_color(color);
  if (opts.primary) el = el.bg(tint(color, "26"));
  if (opts.tooltip) el = el.tooltip(opts.tooltip);
  if (opts.off) el = el.opacity(0.45);
  else el = el.cursor_pointer().hover((s) => s.bg(opts.primary ? tint(color, "40") : t.hover))
    .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
    .on_click((_e, cx) => { cx.stop_propagation(); onClick(cx); cx.notify(); });
  if (opts.icon) el = el.child(opts.spin ? Spinner(color, 13) : Icon(opts.icon, 14).text_color(opts.iconColor || color));
  if (label) el = el.child(String(label));
  if (opts.key) el = el.child(Text(opts.key, t.muted, TEXT.label));
  return el;
}

/** A QR code from rows of "0"/"1", px a module, with a quiet zone of 3 modules. */
export function QR(rows, px) {
  const dark = "#111111", light = "#ffffff";
  return v_flex().flex_none().p(px * 3).bg(light).rounded(6)
    .children(rows.map((row) => h_flex().flex_none().children(M.qrRuns(row).map((r) =>
      div().w(px * r.n).h(px).flex_none().bg(r.dark ? dark : light)))));
}
