// kitt's Settings: the pure logic (node --test loads it as it is). The view
// asks `kitt config get --repo r` for the schema and the values, keeps a draft
// of what was changed, and sends the changes as ops to `kitt config set --repo
// r --etag e --ops [...]`, which edits kitt.toml as text (comments stay) and
// refuses when the file changed since it was read. kitt.toml stays the one place.

const str = (v) => (typeof v === "string" ? v : v === null || v === undefined ? "" : String(v));
const list = (v) => (Array.isArray(v) ? v : []);

/** The nav: kitt's own page first, then the repo's sections, then Test. */
export function navItems(cfg) {
  const items = [{ id: "kitt", title: "kitt", about: "this machine: the herdr it uses, the repos it knows, the app's mod" }];
  if (cfg && cfg.repo) for (const s of list(cfg.repo.sections)) items.push({ id: s.id, title: s.title, about: s.about });
  return items;
}

/** The fields of a section, in the schema's order. */
export function fieldsOf(cfg, section) {
  return cfg && cfg.repo ? list(cfg.repo.schema).filter((f) => f.section === section) : [];
}

export function fieldOf(cfg, key) {
  return cfg && cfg.repo ? list(cfg.repo.schema).find((f) => f.key === key) || null : null;
}

// ---- the draft ---------------------------------------------------------------------

/** A draft: key → { value } (set) or { unset: true }. */
export function emptyDraft() {
  return {};
}

/** The value a field shows: the draft's, else the file's (undefined when not set). */
export function valueOf(cfg, draft, key) {
  if (draft[key]) return draft[key].unset ? undefined : draft[key].value;
  const v = cfg && cfg.repo ? cfg.repo.values[key] : undefined;
  return v === null ? undefined : v;
}

/** What kitt uses when the file does not say: the effective value. */
export function effectiveOf(cfg, key) {
  const v = cfg && cfg.repo && cfg.repo.effective ? cfg.repo.effective[key] : undefined;
  return v === null ? undefined : v;
}

export function same(a, b) {
  return JSON.stringify(a === undefined ? null : a) === JSON.stringify(b === undefined ? null : b);
}

/** The draft with key set to value; a value equal to the file's drops the entry. */
export function setDraft(cfg, draft, key, value) {
  const next = { ...draft };
  const file = cfg && cfg.repo ? cfg.repo.values[key] : undefined;
  if (value === undefined) {
    if (file === undefined || file === null) delete next[key];
    else next[key] = { unset: true };
  } else if (same(value, file)) delete next[key];
  else next[key] = { value };
  return next;
}

export function pendingKeys(draft) {
  return Object.keys(draft);
}

/** The ops `kitt config set` takes for a draft. */
export function opsOf(draft) {
  return Object.keys(draft).map((key) => (draft[key].unset ? { op: "unset", key } : { op: "set", key, value: draft[key].value }));
}

/** The pending changes as rows for the review: key, label, before and after as text. */
export function diffRows(cfg, draft) {
  return Object.keys(draft).map((key) => {
    const f = fieldOf(cfg, key) || { key, type: "string", label: key, section: "" };
    const before = cfg && cfg.repo ? cfg.repo.values[key] : undefined;
    const after = draft[key].unset ? undefined : draft[key].value;
    return { key, label: f.label || key, section: f.section, before: formatValue(f, before), after: formatValue(f, after), unset: Boolean(draft[key].unset) };
  });
}

// ---- values as text and back -----------------------------------------------------------

/** A value as one line of text ("" when not set). */
export function formatValue(field, v) {
  if (v === undefined || v === null) return "";
  if (Array.isArray(v)) return v.map(str).join(", ");
  if (field && field.type === "text") return str(v).trim().replace(/\s*\n\s*/g, " ⏎ ");
  return str(v);
}

/** A value as text to edit: lists one item a line for text fields, else comma separated. */
export function editText(field, v) {
  if (v === undefined || v === null) return "";
  if (Array.isArray(v)) return v.map(str).join(", ");
  if (field && field.type === "text") return formatValue(field, v);
  return str(v);
}

/**
 * Typed text as a field's value: { value } or { error }. Empty text unsets the
 * key (kitt's default applies), { value: undefined }.
 */
export function parseValue(field, text) {
  const t = str(text).trim();
  const type = field ? field.type : "string";
  if (t === "") return { value: undefined };
  switch (type) {
    case "int": {
      if (!/^-?\d+$/.test(t)) return { error: "a whole number" };
      return { value: Number(t) };
    }
    case "bool":
      if (/^(true|yes|on|1)$/i.test(t)) return { value: true };
      if (/^(false|no|off|0)$/i.test(t)) return { value: false };
      return { error: "on or off" };
    case "enum": {
      const choices = list(field.choices);
      if (choices.length && !choices.includes(t)) return { error: `one of ${choices.join(", ")}` };
      return { value: t };
    }
    case "string[]":
      return { value: t.split(/\s*[,\n]\s*/).map((x) => x.trim()).filter(Boolean) };
    case "int[]": {
      const parts = t.split(/[\s,]+/).filter(Boolean);
      if (parts.some((x) => !/^-?\d+$/.test(x))) return { error: "whole numbers, separated by commas" };
      return { value: parts.map(Number) };
    }
    case "text":
      // One line in the field; ⏎ (as shown) or \n stands for a line break.
      return { value: `${str(text).replace(/\s*⏎\s*/g, "\n").replace(/\\n/g, "\n").trim()}\n` };
    default:
      return { value: t };
  }
}

/** What kitt uses when a field is not set, as text. */
export function defaultText(cfg, field) {
  const eff = effectiveOf(cfg, field.key);
  if (eff !== undefined && eff !== "" && !(Array.isArray(eff) && !eff.length)) return formatValue(field, eff);
  return str(field.default);
}

/** The next choice of an enum (or bool) field: enter and space step through them. */
export function nextChoice(field, v) {
  if (field.type === "bool") return v !== true;
  const choices = list(field.choices);
  if (!choices.length) return v;
  const at = choices.indexOf(str(v));
  return choices[(at + 1) % choices.length];
}

// ---- issues --------------------------------------------------------------------------------

/** kitt's issues by section, for the nav's counts: { section: { errors, warnings } }. */
export function issuesBySection(cfg) {
  const out = {};
  if (!cfg || !cfg.repo) return out;
  for (const is of list(cfg.repo.issues)) {
    const f = fieldOf(cfg, is.key);
    const sec = f ? f.section : "general";
    const c = out[sec] || (out[sec] = { errors: 0, warnings: 0 });
    if (is.severity === "error") c.errors++;
    else c.warnings++;
  }
  return out;
}

export function issuesFor(cfg, key) {
  return cfg && cfg.repo ? list(cfg.repo.issues).filter((x) => x.key === key || x.key.startsWith(`${key}.`)) : [];
}

// ---- keys ------------------------------------------------------------------------------------

/**
 * A key on the settings page: { type: "move", by } | { type: "nav", by } |
 * { type: "edit" } | { type: "save" } | { type: "test" } | { type: "unset" } |
 * { type: "close" } | { type: "revert" } | null.
 */
export function settingsKey(k) {
  switch (k) {
    case "j": case "down": return { type: "move", by: 1 };
    case "k": case "up": return { type: "move", by: -1 };
    case "tab": case "l": case "right": return { type: "nav", by: 1 };
    case "shift-tab": case "h": case "left": return { type: "nav", by: -1 };
    case "enter": case "space": case "e": return { type: "edit" };
    case "s": return { type: "save" };
    case "t": return { type: "test" };
    case "delete": case "backspace": case "u": return { type: "unset" };
    case "r": return { type: "revert" };
    case "esc": case "q": return { type: "close" };
  }
  return null;
}

/** A path shown with ~ for the home folder (either slash). */
export function tildePath(path, home) {
  const p = str(path), h = str(home).replace(/[\\/]+$/, "");
  if (h && (p === h || p.toLowerCase().startsWith(`${h.toLowerCase()}\\`) || p.toLowerCase().startsWith(`${h.toLowerCase()}/`))) return `~${p.slice(h.length)}`;
  return p;
}
