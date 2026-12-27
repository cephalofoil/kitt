// kitt's mod: the pure logic. No imports, so node --test loads it as it is
// (herdr-app/tests). kitt decides; this reads its view model (view.json, the
// contract in docs/contract.md), lays it out, maps keys and builds `kitt act`
// calls from action ids. QuickJS: never mix ?? with || or && unparenthesised.

export const VERSION = 1;

const str = (v) => (typeof v === "string" ? v : v === null || v === undefined ? "" : String(v));
const list = (v) => (Array.isArray(v) ? v : []);
const runes = (s) => Array.from(str(s));

// ---- view.json ------------------------------------------------------------------

/**
 * The view as read from view.json: { state, view, error }. state is missing (no
 * file), invalid (it does not parse, or is no view), version (another contract
 * version), loading (kitt has not read the lanes yet) or ready.
 */
export function parseView(text) {
  if (text === null || text === undefined || str(text).trim() === "") return { state: "missing", view: null, error: "" };
  let raw;
  try { raw = JSON.parse(text); } catch (e) { return { state: "invalid", view: null, error: str(e && e.message) }; }
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return { state: "invalid", view: null, error: "not a view" };
  if (raw.v !== VERSION) return { state: "version", view: null, error: `view.json is version ${raw.v}; this mod reads version ${VERSION}` };
  const view = normalizeView(raw);
  return { state: view.ready ? "ready" : "loading", view, error: "" };
}

export function normalizeView(raw) {
  const h = raw.header || {};
  return {
    v: raw.v,
    generated_at: str(raw.generated_at),
    ready: raw.ready === true,
    refreshing: raw.refreshing === true,
    header: {
      lanes: Number(h.lanes) || 0, needs_me: Number(h.needs_me) || 0, waiting: Number(h.waiting) || 0,
      prs_without_lane: Number(h.prs_without_lane) || 0,
      emulator: str(h.emulator), stack: h.stack || null, phone: h.phone || null, hidden: Number(h.hidden) || 0,
      showing_all: h.showing_all === true, interval_seconds: Number(h.interval_seconds) || 3,
      sources: list(h.sources), repos: list(h.repos).map(str),
    },
    status: { text: str(raw.status && raw.status.text), tone: str(raw.status && raw.status.tone) || "fg" },
    columns: list(raw.columns),
    sections: list(raw.sections).map((s) => ({
      id: str(s.id), kind: str(s.kind), title: str(s.title), subtitle: str(s.subtitle), note: str(s.note),
      meta: list(s.meta).map((c) => ({ text: str(c && c.text), tone: str(c && c.tone) || "dim" })).filter((c) => c.text),
      tracker: str(s.tracker), parent: str(s.parent), folded: s.folded === true, empty: str(s.empty),
      columns: Array.isArray(s.columns) ? s.columns : null,
      rows: list(s.rows).map(normalizeRow),
    })),
    legend: list(raw.legend),
    marks: list(raw.marks),
    new_lane: raw.new_lane || { repos: [], repo: "", key_pattern: "", hint: "" },
    board: list(raw.board),
  };
}

function normalizeRow(r) {
  return {
    id: str(r.id), kind: str(r.kind), depth: Number(r.depth) || 0, attention: r.attention === true,
    cells: r.cells && typeof r.cells === "object" ? r.cells : {},
    marks: list(r.marks), actions: list(r.actions).map(normalizeAction),
    menu: r.menu ? normMenu(r.menu) : null,
  };
}

export function normMenu(m) {
  if (!m) return null;
  return {
    title: str(m.title), lines: list(m.lines).map(str), kinds: list(m.kinds).map(str), usual: str(m.usual) || "claude",
    actions: list(m.actions).map(normalizeAction), graph: normGraph(m.graph),
  };
}

/** What the row hangs together with, for its menu to draw; null without anything. */
function normGraph(g) {
  if (!g || typeof g !== "object") return null;
  const node = (n) => ({
    id: str(n && n.id), title: str(n && n.title), depth: Number(n && n.depth) || 0, self: Boolean(n && n.self),
    state: (n && n.state) || {}, pr: str(n && n.pr), action: str(n && n.action),
  });
  const out = {
    tree: list(g.tree).map(node), more: Number(g.more) || 0, blocked_by: list(g.blocked_by).map(node), blocks: list(g.blocks).map(node),
    stack: list(g.stack).map(node), prs: list(g.prs).map(node), self: node(g.self), actions: list(g.actions).map(normalizeAction),
  };
  return out.tree.length + out.blocked_by.length + out.blocks.length + out.stack.length + out.prs.length ? out : null;
}

function normalizeAction(a) {
  return {
    id: str(a.id), key: str(a.key), label: str(a.label), detail: str(a.detail), group: str(a.group),
    enabled: a.enabled !== false, why: str(a.why), confirm: str(a.confirm), ask: str(a.ask), kind: str(a.kind),
    default: a.default === true, danger: a.danger === true,
  };
}

/** Every row of the view, in order. */
export function allRows(view) {
  return view ? view.sections.flatMap((s) => s.rows) : [];
}

export function findRow(view, id) {
  return allRows(view).find((r) => r.id === id) || null;
}

/** The action a click on a cell runs: the one kitt named on it, null when it is no link. */
export function cellAction(row, cell) {
  const id = str(cell && cell.action);
  return (id && row.actions.find((a) => a.id === id && a.enabled)) || null;
}

/** Seconds since generated_at (Infinity when it has none). */
export function ageSeconds(view, now) {
  const at = Date.parse(view && view.generated_at);
  return Number.isFinite(at) ? Math.max(0, (now - at) / 1000) : Infinity;
}

/** The daemon rewrites an unchanged view every 20 s: older than a minute is stale. */
export const STALE_AFTER_S = 60;

/** Is view.json a change to read: the file itself, its temp file, or the folder. */
export function isViewChange(path, dir) {
  const p = str(path).replace(/\\/g, "/").toLowerCase();
  const d = str(dir).replace(/\\/g, "/").replace(/\/+$/, "").toLowerCase();
  if (p === d) return true;
  const name = p.slice(p.lastIndexOf("/") + 1);
  return name === "view.json" || name.startsWith(".view.json.");
}

// ---- keys -----------------------------------------------------------------------

/** A key event as one name: "j", "enter", "esc", "shift-tab", "G", "," …; null for chords. */
export function keyName(e) {
  if (!e) return null;
  const m = e.modifiers || {};
  if (m.control || m.platform || m.alt || m.function) return null;
  const k = str(e.key).toLowerCase();
  const named = {
    escape: "esc", enter: "enter", space: "space", up: "up", down: "down", left: "left", right: "right",
    home: "home", end: "end", pageup: "pgup", pagedown: "pgdn", tab: "tab", backspace: "backspace", delete: "delete",
  };
  if (k === "tab" && m.shift) return "shift-tab";
  if (named[k] !== undefined) return named[k];
  const ch = str(e.key_char);
  if (runes(ch).length === 1 && ch.trim()) return ch;
  if (runes(k).length === 1) return m.shift ? k.toUpperCase() : k;
  return null;
}

/**
 * What a key does on the board, for the selected row: { type: "move", by } |
 * { type: "first" | "last" | "menu" | "settings" | "back" | "fold" | "unfold" } |
 * (g is a lane's agent key, so first and last are home and end only)
 * { type: "action", action } | { type: "board", action } | null.
 */
export function boardKey(k, row, view) {
  switch (k) {
    case "j": case "down": return { type: "move", by: 1 };
    case "k": case "up": return { type: "move", by: -1 };
    case "pgdn": return { type: "move", by: 10 };
    case "pgup": return { type: "move", by: -10 };
    case "home": return { type: "first" };
    case "end": return { type: "last" };
    case "enter": case "space": return row && row.menu ? { type: "menu" } : null;
    case ",": return { type: "settings" };
    case "esc": return { type: "back" };
    case "left": return { type: "fold" };
    case "right": return { type: "unfold" };
  }
  if (row) {
    const a = row.actions.find((x) => x.key === k);
    if (a) return { type: "action", action: a };
  }
  const b = view ? view.board.find((x) => x.key === k) : null;
  if (b) return { type: "board", action: b };
  return null;
}

/** The selection moved by `by` over ids, clamped. */
export function moveSelection(ids, selected, by) {
  if (!ids.length) return null;
  const at = ids.indexOf(selected);
  if (at < 0) return ids[by < 0 ? ids.length - 1 : 0];
  return ids[Math.max(0, Math.min(ids.length - 1, at + by))];
}

/**
 * The selection after the rows changed: the same row if it is still shown,
 * else the one now at its old place, else the last; null when nothing is shown.
 */
export function keepSelection(ids, selected, index) {
  if (!ids.length) return null;
  if (selected && ids.includes(selected)) return selected;
  return ids[Math.max(0, Math.min(ids.length - 1, Number(index) || 0))];
}

// ---- dialog lists -----------------------------------------------------------------

export const FILTER_MIN_ITEMS = 12;

/** The first enabled item's index, else 0. */
export function firstEnabled(items, preferDefault = true) {
  if (preferDefault) {
    const d = items.findIndex((a) => a && a.default && a.enabled !== false);
    if (d >= 0) return d;
  }
  const i = items.findIndex((a) => a && a.enabled !== false && !a.header);
  return i < 0 ? 0 : i;
}

export function filterItems(items, query) {
  const words = str(query).toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return items.filter((a) => !a.header);
  return items.filter((a) => !a.header && words.every((w) => `${str(a.key)} ${str(a.label)} ${str(a.detail)}`.toLowerCase().includes(w)));
}

export function pageRows(viewportH, itemH) {
  return Math.max(1, Math.floor((Number(viewportH) || 0) / itemH) || 8);
}

function stepCursor(items, cursor, by, wrap) {
  const n = items.length;
  if (!n) return 0;
  let i = cursor;
  for (let s = 0; s < n; s++) {
    i += by;
    if (wrap) i = (i + n) % n;
    else i = Math.max(0, Math.min(n - 1, i));
    if (!items[i].header) return i;
    if (!wrap && (i === 0 || i === n - 1)) break;
  }
  return items[i] && !items[i].header ? i : cursor;
}

/**
 * A key in a list dialog: { type: "close" } | { type: "cursor", cursor } |
 * { type: "run", item } | { type: "filter", filter } | { type: "tab" } | null.
 * opts: { page, filterable, filter, tabs } — tabs: tab switches something (the agent kind).
 */
export function listKey(k, items, cursor, opts = {}) {
  const filtering = typeof opts.filter === "string";
  const short = !opts.filterable;
  if (filtering) {
    if (k === "esc") return { type: "filter", filter: opts.filter ? "" : null };
    if (k === "backspace") return { type: "filter", filter: runes(opts.filter).slice(0, -1).join("") };
  }
  switch (k) {
    case "esc": return { type: "close" };
    case "down": return { type: "cursor", cursor: stepCursor(items, cursor, 1, true) };
    case "up": return { type: "cursor", cursor: stepCursor(items, cursor, -1, true) };
    case "tab": return opts.tabs ? { type: "tab" } : { type: "cursor", cursor: stepCursor(items, cursor, 1, true) };
    case "shift-tab": return opts.tabs ? { type: "tab" } : { type: "cursor", cursor: stepCursor(items, cursor, -1, true) };
    case "pgdn": return { type: "cursor", cursor: stepCursor(items, cursor, Math.max(1, (opts.page || 8) - 1), false) };
    case "pgup": return { type: "cursor", cursor: stepCursor(items, cursor, -Math.max(1, (opts.page || 8) - 1), false) };
    case "home": return { type: "cursor", cursor: stepCursor(items, -1, 1, false) };
    case "end": return { type: "cursor", cursor: stepCursor(items, items.length, -1, false) };
    case "enter": case "space": {
      const item = items[cursor];
      return item && !item.header && item.enabled !== false ? { type: "run", item } : null;
    }
  }
  if (!filtering && short) {
    if (k === "q") return { type: "close" };
    if (k === "j") return { type: "cursor", cursor: stepCursor(items, cursor, 1, true) };
    if (k === "k") return { type: "cursor", cursor: stepCursor(items, cursor, -1, true) };
  }
  if (!filtering) {
    const hit = items.find((a) => !a.header && a.key === k && a.enabled !== false);
    if (hit) return { type: "run", item: hit };
  }
  if (opts.filterable && runes(k).length === 1) {
    if (!filtering && k === "/") return { type: "filter", filter: "" };
    return { type: "filter", filter: `${filtering ? opts.filter : ""}${k}` };
  }
  return null;
}

// ---- a row's menu: openings as a column of buttons, the rest as a grid ---------------

export const MENU_COLS = 4;

/**
 * A menu laid out for one agent kind: open, the ways to open the lane worded for
 * that kind (an opening with no kind fits every kind), one button a row; grid,
 * the row's other actions, MENU_COLS buttons a row. all is both, in the order the
 * cursor walks them.
 */
export function menuLayout(menu, kind) {
  if (!menu) return { open: [], grid: [], all: [] };
  const want = kind || menu.usual;
  const open = menu.actions.filter((a) => a.group === "open" && (!a.kind || a.kind === want));
  const grid = menu.actions.filter((a) => a.group !== "open");
  return { open, grid, all: [...open, ...grid] };
}

/** Where the cursor starts: the default opening, else the first enabled button. */
export function menuStart(lay) {
  const d = lay.all.findIndex((a) => a.default && a.enabled);
  if (d >= 0) return d;
  const e = lay.all.findIndex((a) => a.enabled);
  return e < 0 ? 0 : e;
}

/** The cursor moved by an arrow: down the openings into the grid, around the grid by rows. */
export function menuMove(lay, cursor, dir, cols = MENU_COLS) {
  const n = lay.open.length, total = lay.all.length;
  if (!total) return 0;
  const g = cursor - n, inGrid = cursor >= n;
  switch (dir) {
    case "down":
      if (!inGrid) return Math.min(total - 1, cursor + 1);
      return g + cols < lay.grid.length ? cursor + cols : cursor;
    case "up":
      if (!inGrid) return Math.max(0, cursor - 1);
      if (g - cols >= 0) return cursor - cols;
      return n > 0 ? n - 1 : cursor;
    case "right":
      return inGrid && g + 1 < lay.grid.length && (g + 1) % cols !== 0 ? cursor + 1 : cursor;
    case "left":
      return inGrid && g % cols > 0 ? cursor - 1 : cursor;
    default:
      return cursor;
  }
}

/**
 * A key in a menu: { type: "close" } | { type: "cursor", cursor } |
 * { type: "run", item } | { type: "why", item } (disabled: say why) | { type: "tab" } | null.
 * opts.tabs: tab switches the agent kind.
 */
export function menuKey(k, lay, cursor, opts = {}) {
  const arrows = { down: "down", j: "down", up: "up", k: "up", left: "left", right: "right" };
  if (k === "esc" || k === "q") return { type: "close" };
  if (arrows[k]) return { type: "cursor", cursor: menuMove(lay, cursor, arrows[k], opts.cols || MENU_COLS) };
  if (k === "tab" || k === "shift-tab") return opts.tabs ? { type: "tab" } : null;
  if (k === "enter" || k === "space") {
    const item = lay.all[cursor];
    if (!item) return null;
    return item.enabled ? { type: "run", item } : { type: "why", item };
  }
  const hit = lay.all.find((a) => a.key === k);
  if (!hit) return null;
  return hit.enabled ? { type: "run", item: hit } : { type: "why", item: hit };
}

/**
 * The keys the board's footer shows: the selected row's own (its actions), then
 * the board's, as many as fit widthPx; [[key, label]].
 */
export function footerKeys(row, view, widthPx, slot) {
  const keys = [];
  if (row && row.menu) keys.push(["enter", "menu"]);
  // enter opens the menu; an action on enter is in it.
  if (row) for (const a of row.actions) if (a.enabled && a.key && !(row.menu && a.key === "enter")) keys.push([a.key, a.label]);
  const board = [["n", "new"], ["b", "backlog"], [",", "settings"]];
  if (slot) board.push(["esc", "back"]);
  const all = [...keys, ...board.filter(([k]) => !keys.some(([x]) => x === k))];
  const out = [];
  let left = widthPx - 32 - 300;
  for (const [k, label] of all) {
    const w = 22 + 6 + label.length * 7 + 14;
    if (left < w) break;
    out.push([k, label]);
    left -= w;
  }
  return out;
}

/** The next agent kind after `kind` among a menu's. */
export function nextKind(menu, kind) {
  const kinds = menu && menu.kinds.length ? menu.kinds : [];
  if (kinds.length < 2) return kind;
  const at = kinds.indexOf(kind);
  return kinds[(at + 1) % kinds.length];
}

export function kindLabel(kind) {
  if (!kind || kind === "claude") return "Claude";
  return kind.charAt(0).toUpperCase() + kind.slice(1);
}

// ---- kitt act -----------------------------------------------------------------------

/**
 * The argv of `kitt act` for a request { action, row?, input?, repo?, prompt?, force?, ticket? }.
 * herdr: the --herdr flag kitt is to use (the mod runs in the app).
 */
export function actArgs(req, herdr = "app") {
  const args = [];
  if (herdr) args.push(`--herdr=${herdr}`);
  args.push("act", "--action", str(req.action));
  if (req.row) args.push("--row", str(req.row));
  if (req.input) args.push("--input", str(req.input));
  if (req.repo) args.push("--repo", str(req.repo));
  if (req.prompt) args.push("--prompt", str(req.prompt));
  if (req.ticket) args.push("--ticket");
  if (req.force) args.push("--force");
  return args;
}

/** What `kitt act` answered: its last JSON line, else the error text. */
export function parseActResult(stdout, stderr, code) {
  const lines = `${str(stdout)}\n${str(stderr)}`.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
  for (let i = lines.length - 1; i >= 0; i--) {
    if (!lines[i].startsWith("{")) continue;
    try {
      const r = JSON.parse(lines[i]);
      if (r && typeof r === "object" && "ok" in r) {
        return { ok: r.ok === true, message: str(r.message), tone: str(r.tone) || (r.ok ? "good" : "bad"), data: r.data || null };
      }
    } catch (e) { /* not this line */ }
  }
  const text = lines.length ? lines[lines.length - 1].replace(/^kitt:\s*/, "") : `kitt exited with ${code}`;
  return { ok: code === 0, message: text, tone: code === 0 ? "good" : "bad", data: null };
}

/** The busy label of an act: what the status line says while it runs. */
export function busyLabel(action, row) {
  const name = row && row.menu ? row.menu.title : "";
  return name ? `${action.label} · ${name}` : action.label;
}

/**
 * The status line: what runs now (this copy's act), else this copy's last
 * result for 30 s unless kitt has a newer word, else kitt's.
 */
export function statusLine({ busy, local, view, now }) {
  if (busy) return { text: busy, tone: "warn", spin: true };
  const kitt = view ? view.status : null;
  if (kitt && kitt.text && kitt.text.startsWith("… ")) return { text: kitt.text.slice(2), tone: "warn", spin: true };
  if (local && now - local.at < 30000) return { text: local.text, tone: local.tone, spin: false };
  if (kitt && kitt.text) return { text: kitt.text, tone: kitt.tone, spin: false };
  return null;
}

// ---- layout of the board ------------------------------------------------------------

/** Pixel widths by column id (0: takes what is left). */
export const COLUMN_PX = {
  mark: 14, icon: 18, ticket: 128, state: 112, name: 200, title: 0, apps: 120, pr: 64, proof: 112, status: 280, marks: 76,
  number: 60, who: 130, ref: 200, role: 84, branch: 240,
};

/** Which columns go first as the board narrows; STATUS then shrinks, never SUMMARY below its minimum. */
export const DROP_ORDER = ["apps", "branch", "who", "role", "proof", "state"];

const TITLE_MIN = 140;
const STATUS_MIN = 150;
const GAP = 10;

/** The columns that fit widthPx, each with its px (0 = flex). */
export function fitColumns(columns, widthPx) {
  let cols = list(columns).map((c) => ({ id: str(c.id), title: str(c.title), px: COLUMN_PX[c.id] === undefined ? 90 : COLUMN_PX[c.id] }));
  const need = () => cols.reduce((s, c) => s + (c.px || TITLE_MIN), 0) + GAP * (cols.length - 1) + 16;
  for (const id of DROP_ORDER) {
    if (need() <= widthPx) break;
    cols = cols.filter((c) => c.id !== id);
  }
  for (const id of ["status", "name", "ref"]) {
    const over = need() - widthPx;
    const c = cols.find((x) => x.id === id);
    if (over > 0 && c) c.px = Math.max(id === "status" ? STATUS_MIN : 120, c.px - over);
  }
  return cols;
}

/**
 * Is a section folded: as the person left it (fold maps ids to true/false), else
 * as kitt says it starts (a repo's pull requests start folded).
 */
export function isClosed(sec, fold) {
  return fold && Object.prototype.hasOwnProperty.call(fold, sec.id) ? fold[sec.id] === true : sec.folded;
}

/**
 * What folds the rows under a row: by its ticket, so it stays folded when the
 * ticket gets a lane or a pull request and its row another id.
 */
export function kidsId(sec, row) {
  const ticket = row.cells && row.cells.ticket;
  return `kids:${sec.id}/${(ticket && str(ticket.text)) || row.id}`;
}

/** The rows under each row that has any, by its id: { fold, closed, ids, waiting }. */
export function kidsOf(sec, fold) {
  const out = {};
  sec.rows.forEach((row, i) => {
    let end = i + 1;
    while (end < sec.rows.length && sec.rows[end].depth > row.depth) end++;
    if (end === i + 1) return;
    const under = sec.rows.slice(i + 1, end), id = kidsId(sec, row);
    out[row.id] = { fold: id, closed: Boolean(fold) && fold[id] === true, ids: under.map((r) => r.id), waiting: under.filter((r) => r.attention).length };
  });
  return out;
}

/** The folds that hide a row, to open before it can be shown. */
export function hiddenBy(view, id, fold) {
  for (const sec of view ? view.sections : []) {
    if (!sec.rows.some((r) => r.id === id)) continue;
    return Object.values(kidsOf(sec, fold)).filter((k) => k.closed && k.ids.includes(id)).map((k) => k.fold);
  }
  return [];
}

/**
 * The board as a flat list: a head per section, a column head and the rows of
 * an open one, its note. A section under a folded one is not there at all.
 * ids are the selectable rows in order; reveal maps a row id to the item to
 * scroll to (a section's first row: its head).
 */
export function boardEntries(view, fold) {
  const items = [], ids = [], reveal = {}, secOf = {};
  if (!view) return { items, ids, reveal, secOf };
  const closedIds = new Set();
  view.sections.forEach((sec, si) => {
    if (sec.parent && closedIds.has(sec.parent)) { closedIds.add(sec.id); return; }
    const closed = isClosed(sec, fold);
    if (closed) closedIds.add(sec.id);
    const head = items.length;
    items.push({ type: "head", sec, si, closed, child: Boolean(sec.parent) });
    if (closed) return;
    if (sec.rows.length) items.push({ type: "colhead", sec });
    const kids = kidsOf(sec, fold);
    const hidden = new Set(Object.values(kids).filter((k) => k.closed).flatMap((k) => k.ids));
    const rows = sec.rows.filter((r) => !hidden.has(r.id));
    const lines = rails(rows);
    rows.forEach((row, ri) => {
      reveal[row.id] = ri === 0 ? head : items.length;
      secOf[row.id] = sec.id;
      ids.push(row.id);
      items.push({ type: "row", sec, row, rails: lines[ri], kids: kids[row.id] || null, stem: Boolean(kids[row.id] && !kids[row.id].closed) });
    });
    if (sec.note) items.push({ type: "note", sec });
  });
  return { items, ids, reveal, secOf };
}

/**
 * What ← and → fold for the selected row: its own sub-issues first. Then →
 * opens the folded pull requests of its repo (or the first folded repo), and ←
 * closes the row it is under (select: where the selection goes), else the
 * section it is in. { id, open, select } or null.
 */
export function foldTarget(view, secId, fold, dir, rowId) {
  if (!view) return null;
  const secs = view.sections;
  const here = secs.find((s) => s.id === secId);
  const kids = here ? kidsOf(here, fold) : {}, own = kids[rowId];
  if (own && own.closed === (dir === "right")) return { id: own.fold, open: own.closed, select: rowId };
  if (dir === "left") {
    // The nearest row above it that holds it: the last one in the list's order.
    const up = here && here.rows.filter((r) => kids[r.id] && kids[r.id].ids.includes(rowId)).pop();
    if (up) return { id: kids[up.id].fold, open: false, select: up.id };
    return here ? { id: here.id, open: false } : null;
  }
  const repo = here ? (here.parent || here.id) : "";
  const child = secs.find((s) => s.parent === repo && isClosed(s, fold));
  if (child) return { id: child.id, open: true };
  const top = secs.find((s) => !s.parent && s.rows.length && isClosed(s, fold));
  return top ? { id: top.id, open: true } : null;
}

/**
 * The lines in front of nested rows, a list per row with one part a level:
 * "tee" (more follow beside it), "end" (the last one), and for the levels above
 * "line" (goes on past this row) or "none". rows need only their depth.
 */
export function rails(rows) {
  return rows.map((row, i) => {
    const out = [];
    for (let level = 1; level <= row.depth; level++) {
      let on = false;
      for (let j = i + 1; j < rows.length && rows[j].depth >= level; j++) if (rows[j].depth === level) { on = true; break; }
      out.push(level === row.depth ? (on ? "tee" : "end") : on ? "line" : "none");
    }
    return out;
  });
}

// ---- the graph in a row's menu ---------------------------------------------------------

export const NODE_H = 24;

/** The most pull requests a ticket's list shows: the newest. */
export const PRS_MAX = 5;

/** The graph's height as main.js draws it: its parts, their gaps, its padding. */
export function graphHeight(g) {
  if (!g) return 0;
  const parts = [];
  if (g.tree.length) parts.push((g.tree.length + (g.more ? 1 : 0)) * NODE_H);
  const side = Math.max(g.blocked_by.length, g.blocks.length);
  if (side) parts.push(18 + side * NODE_H);
  if (g.stack.length) parts.push(NODE_H);
  if (g.prs.length) parts.push(18 + Math.min(g.prs.length, PRS_MAX) * NODE_H);
  return parts.reduce((s, h) => s + h, 0) + (parts.length - 1) * 21 + 22;
}

/**
 * Where a menu's graph goes: above the buttons when the window is high enough,
 * else beside them when it is wide enough, else above and scrolled, or not at
 * all when only a sliver would show. { place, width, height, graphH }.
 */
export function menuPlan(menuH, graphH, dims) {
  const maxH = Math.min(dims.h - 60, 760), width = 680;
  if (!graphH) return { place: "", width, height: Math.min(menuH, dims.h - 60, 720), graphH: 0 };
  if (menuH + graphH + 12 <= maxH) return { place: "above", width, height: menuH + graphH + 12, graphH };
  if (dims.w - 40 >= 1080) return { place: "side", width: 1080, height: Math.min(Math.max(menuH, graphH + 40), maxH), graphH: Math.min(graphH, maxH - 40) };
  const left = maxH - menuH - 12;
  if (left < 90) return { place: "", width, height: Math.min(menuH, maxH), graphH: 0 };
  return { place: "above", width, height: maxH, graphH: left };
}

/** A PR cell ("#77 conflicts") as its number and its state's word. */
export function prParts(text) {
  const m = /^\s*(\S*#\d+)\s*(.*)$/.exec(str(text));
  return m ? { ref: m[1], label: m[2].trim() } : { ref: "", label: str(text).trim() };
}

/** The STATUS column: the agent (a lane's), what the row waits for, the git counts. */
export function statusOf(row) {
  const c = (row && row.cells) || {};
  const agent = c.agent && c.agent.state && c.agent.state !== "none" ? { state: c.agent.state, label: str(c.agent.text) } : null;
  const s = c.status;
  const wait = s && str(s.text) ? { text: str(s.text), tone: str(s.tone) || "dim", state: str(s.state) } : null;
  const git = c.git && str(c.git.text) ? { text: str(c.git.text), tone: str(c.git.tone) || "dim" } : null;
  return { agent, wait, git };
}

// ---- the header ---------------------------------------------------------------------

export const HEADER_PX = { pad: 32, logo: 74, needs: 190, buttons: 200, chip: 110, phone: 230, stack: 210, emulator: 210 };

/** Which header chips fit widthPx, most useful first. */
export function headerPlan(view, widthPx) {
  const h = view ? view.header : null;
  const want = [];
  if (h) {
    if (h.stack) want.push("stack");
    if (h.phone) want.push("phone");
    if (h.emulator) want.push("emulator");
    want.push("lanes");
    if (h.prs_without_lane) want.push("prs");
    if (h.waiting > h.needs_me) want.push("waiting");
  }
  let left = widthPx - HEADER_PX.pad - HEADER_PX.needs - HEADER_PX.buttons;
  const parts = { logo: false };
  if (left >= HEADER_PX.logo) { parts.logo = true; left -= HEADER_PX.logo; }
  for (const id of want) {
    const px = HEADER_PX[id] || HEADER_PX.chip;
    if (left < px) continue;
    parts[id] = true;
    left -= px;
  }
  return parts;
}

// ---- colours --------------------------------------------------------------------------

export function luminance(c) {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})/i.exec(str(c));
  if (!m) return null;
  const ch = (h) => { const v = parseInt(h, 16) / 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
  return 0.2126 * ch(m[1]) + 0.7152 * ch(m[2]) + 0.0722 * ch(m[3]);
}

export function contrast(a, b) {
  const la = luminance(a), lb = luminance(b);
  if (la === null || lb === null) return 0;
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/** The candidate that reads best on bg (black or white join when none reaches min). */
export function readableOn(bg, candidates, min = 3) {
  const cs = candidates.filter((c) => luminance(c) !== null);
  if (luminance(bg) === null || !cs.length) return candidates.find(Boolean) || null;
  const best = (xs) => xs.reduce((a, b) => (contrast(bg, b) > contrast(bg, a) ? b : a));
  const pick = best(cs);
  return contrast(bg, pick) >= min ? pick : best([pick, "#000000", "#ffffff"]);
}

/** c with alpha a (two hex digits); null for what is no hex colour. */
export function withAlpha(c, a) {
  const s = str(c);
  let m = /^#([0-9a-f])([0-9a-f])([0-9a-f])$/i.exec(s);
  if (m) return `#${m[1]}${m[1]}${m[2]}${m[2]}${m[3]}${m[3]}${a}`;
  m = /^#([0-9a-f]{6})([0-9a-f]{2})?$/i.exec(s);
  return m ? `#${m[1]}${a}` : null;
}

/** The darkest of the colours on a dark theme, the first on a light one. */
export function baseColor(colors, dark) {
  const cs = colors.filter((c) => luminance(c) !== null);
  if (!cs.length) return colors.find(Boolean) || null;
  if (!dark) return cs[0];
  return cs.reduce((a, b) => (luminance(b) < luminance(a) ? b : a));
}

function parseHex(c) {
  const m = /^#([0-9a-f]{6})([0-9a-f]{2})?$/i.exec(withAlpha(c, "ff") || "");
  return m ? [0, 2, 4].map((i) => parseInt(m[1].slice(i, i + 2), 16)) : null;
}

/** Colour a over b by share (1: all a), opaque; a as it is when either is no hex. */
export function mix(a, b, share) {
  const x = parseHex(a), y = parseHex(b);
  if (!x || !y) return a;
  return `#${x.map((v, i) => Math.round(v * share + y[i] * (1 - share)).toString(16).padStart(2, "0")).join("")}`;
}

/** #rrggbb moved toward black by amount (0..1). */
export function darken(c, amount) {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(str(c));
  if (!m) return c;
  const f = (h) => Math.round(parseInt(h, 16) * (1 - amount)).toString(16).padStart(2, "0");
  return `#${f(m[1])}${f(m[2])}${f(m[3])}`;
}

/** A tone of the view as a theme colour: bright ANSI on dark themes, normal on light ones. */
/**
 * The status colours: clear ones, the same in every theme (a theme's ANSI
 * colours are often muted), one set for dark and one for light themes. Merged
 * is purple, as GitHub has it.
 */
export const VIVID = {
  dark: { good: "#3fb950", bad: "#f85149", warn: "#e3b341", accent: "#58a6ff", cyan: "#39c5cf", magenta: "#a371f7" },
  light: { good: "#1a7f37", bad: "#cf222e", warn: "#9a6700", accent: "#0969da", cyan: "#1b7c83", magenta: "#8250df" },
};

export function toneColor(tone, t, dark) {
  switch (tone) {
    case "dim": case "muted": return t.muted || t.dim;
    case "good": case "bad": case "warn": case "accent": case "cyan": case "magenta": return VIVID[dark ? "dark" : "light"][tone];
    default: return t.foreground;
  }
}

const TILE_COLORS = ["ansi6", "ansi4", "ansi5", "ansi3", "ansi2", "ansi1"];

/** A stable theme colour name for an id (a repo's tile). */
export function tileColor(id) {
  let h = 2166136261;
  for (const ch of str(id)) h = Math.imul(h ^ ch.codePointAt(0), 16777619);
  return TILE_COLORS[(h >>> 0) % TILE_COLORS.length];
}

// ---- small words ------------------------------------------------------------------------

/** "3 lanes", "1 lane". */
export function plural(n, one, many) {
  return n === 1 ? `1 ${one}` : `${n} ${many}`;
}

/** How long ago an RFC 3339 time was: "now", "4m", "3h", "2d". */
export function ago(iso, now) {
  const at = Date.parse(iso);
  if (!Number.isFinite(at)) return "";
  const s = Math.max(0, (now - at) / 1000);
  if (s < 60) return "now";
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

/** "HH:MM" of an RFC 3339 time, local. */
export function clock(iso) {
  const d = new Date(Date.parse(iso));
  if (Number.isNaN(d.getTime())) return "";
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

/** A text with its leading ✓ ✗ ⚠ … taken off (the status line draws its own mark). */
export function bare(text) {
  return str(text).replace(/^[✓✗⚠…]\s*/, "");
}

/** Does typed text name an issue or ticket by the view's pattern. */
export function namesIssue(text, pattern) {
  if (!pattern) return /^\s*\d+/.test(str(text));
  try { return new RegExp(pattern).test(str(text)); } catch (e) { return false; }
}

/** A backlog issue as `kitt act --action backlog` gives it, as the list shows it.
 *  state is named only when it is not the one the list is of. */
export function issueItem(is, listState) {
  const state = str(is.state);
  return {
    key: "", label: str(is.label) || str(is.arg), detail: str(is.title), title: str(is.title), arg: str(is.arg), ticket: is.ticket === true,
    lane: str(is.lane), labels: list(is.labels).map(str), updated: str(is.updated), enabled: true,
    state: is.ticket === true && state !== str(listState) ? state : "",
  };
}

/** The ticket a filter names that the backlog's list lacks, to look up by itself; "" for none. */
export function missingTicket(filter, pattern, issues) {
  const id = str(filter).trim().toUpperCase();
  if (!id || !pattern || !namesIssue(id, pattern)) return "";
  return issues.some((is) => is.label.toUpperCase() === id) ? "" : id;
}

/** Which issues the backlog lists: a tracker's state, or every open one. */
export function backlogWords(state) {
  return state ? `issues in ${state}` : "open issues";
}

/** The menu a backlog issue opens: its lane's, when it has one. */
export function issueTarget(view, issue) {
  if (issue && issue.lane) {
    const row = findRow(view, issue.lane);
    if (row) return { type: "row", row };
  }
  return { type: "new" };
}

/** The kitt wordmark (cmd/kitt/logo.go, logoWord): w is the text colour, b the accent. */
export const LOGO = [
  "ww.......ww....bb.....bb..",
  "ww.......ww....bb.....bb..",
  "ww...........bbbbbb.bbbbbb",
  "ww..www..ww..bbbbbb.bbbbbb",
  "ww.www...ww....bb.....bb..",
  "wwwww....ww....bb.....bb..",
  "ww.www...ww....bbbb...bbbb",
  "ww..www.wwww....bbb....bbb",
];

/** The terminal's bright blue (ANSI 12) the TUI draws the "tt" in: kitt's colour, whatever the theme. */
export const LOGO_BLUE = "#3b78ff";

/** Width over height of the wordmark as the TUI shows it (its pixels a little taller than wide). */
export const LOGO_ASPECT = 234 / 76;

/** One colour of the wordmark as SVG (icons/logo-ki.svg: "w", logo-tt.svg: "b"). */
export function logoSVG(ch) {
  const rects = [];
  LOGO.forEach((row, y) => {
    let x = 0;
    for (const r of logoRuns(row)) {
      if (r.c === ch) rects.push(`<rect x="${x}" y="${y}" width="${r.n}" height="1"/>`);
      x += r.n;
    }
  });
  const w = LOGO[0].length, h = LOGO.length;
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" fill="currentColor" shape-rendering="crispEdges">${rects.join("")}</svg>\n`;
}

/**
 * A press outside the board, as on_mouse_down_out reports it: is it on the tab
 * bar above the board (then the board goes, so the tab picked shows)? Not the
 * right end, where the panel and window buttons are (reserve px).
 */
export function isTabBarPress(local, bounds, reserve = 320) {
  if (!local || !bounds) return false;
  return local.y < 0 && local.y > -64 && local.x >= 0 && local.x < bounds.width - reserve;
}

/** A logo row as runs of one colour: [{ c, n }], for one div per run. */
export function logoRuns(row) {
  const runs = [];
  for (const ch of str(row)) {
    const last = runs[runs.length - 1];
    if (last && last.c === ch) last.n++;
    else runs.push({ c: ch, n: 1 });
  }
  return runs;
}

/** QR rows ("0101…") as runs of dark and light, the same way. */
export function qrRuns(row) {
  return logoRuns(row).map((r) => ({ dark: r.c === "1", n: r.n }));
}

/** The node of a layout tree with this id, or null. */
export function findNode(node, id) {
  if (!node || typeof node !== "object") return null;
  if (node.id === id) return node;
  for (const child of list(node.children)) {
    const hit = findNode(child, id);
    if (hit) return hit;
  }
  return null;
}

/** The kitt button's width in the layout, as kitt herdr install sets it. */
export const TOGGLE_WIDTH = 96;

/**
 * How far the macOS traffic lights reach past the sidebar into the tab row,
 * in px: 0 unless the sidebar is folded or hidden. The same sum as the tab
 * bar's (sheet-tabs), so the button left of the tabs clears them as it does.
 */
export function lightsPadding(root, w, zoom) {
  if (!w || w.platform !== "macos" || w.titlebar !== "none" || w.fullscreen) return 0;
  const lights = root && root.traffic_lights;
  if (!Array.isArray(lights)) return 0;
  const sidebar = findNode(root, "sidebar");
  const width = !sidebar || sidebar.hidden ? 0 : (sidebar.size && sidebar.size.px) || 0;
  return Math.max(0, Math.ceil((lights[0] + 64) / (zoom || 1) - width));
}

/** Where the board is: { slot: true, shown } in the layout, or { slot: false }. */
export function slotState(tree) {
  const board = findNode(tree, "kitt");
  const main = findNode(tree, "main");
  if (!board || !board.content || board.content.mod !== "kitt") return { slot: false, shown: false };
  return { slot: true, shown: !board.hidden, mainShown: main ? !main.hidden : false };
}

/** The toast text when more lanes need you: their names. */
export function attentionSummary(view) {
  // The toast is about agents: the lanes whose agent asks or is done.
  const agentWaits = (r) => r.cells.agent && (r.cells.agent.state === "blocked" || r.cells.agent.state === "done");
  const names = allRows(view).filter(agentWaits).map((r) => str(r.cells.name && r.cells.name.text) || r.id);
  if (!names.length) return "";
  const shown = names.slice(0, 3).join(", ");
  return `${names.length === 1 ? "needs you" : "need you"}: ${shown}${names.length > 3 ? ` and ${names.length - 3} more` : ""}`;
}

/** The parent folder of a path, either slash. */
export function dirOf(path) {
  const p = str(path).replace(/[\\/]+$/, "");
  const at = Math.max(p.lastIndexOf("/"), p.lastIndexOf("\\"));
  return at > 0 ? p.slice(0, at) : p;
}

/** a and b joined with the separator a already uses. */
export function joinPath(a, b) {
  const sep = str(a).includes("\\") && !str(a).includes("/") ? "\\" : "/";
  return `${str(a).replace(/[\\/]+$/, "")}${sep}${b}`;
}
