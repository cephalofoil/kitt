// kitt's sidebar: the pure logic. No imports, so node --test loads it as it is
// (herdr-app/tests/sidebar.test.mjs). What the app knows (spaces, tabs, agents,
// pins) comes from the app; a lane's pull request from kitt's view.json (the
// contract in docs/contract.md), and only while kitt serve keeps it fresh.

const str = (v) => (typeof v === "string" ? v : "");
const list = (v) => (Array.isArray(v) ? v : []);

/** kitt serve writes an unchanged view every 20 s: older than a minute, it stopped. */
export const STALE_AFTER_MS = 60000;

/** A folder as both the app and kitt may write it: one kind of slash, no case on Windows. */
export function normPath(path) {
  const p = str(path).replace(/\\/g, "/").replace(/^\/\/\?\//, "").replace(/\/+$/, "");
  return /^[a-z]:/i.test(p) || p.startsWith("//") ? p.toLowerCase() : p;
}

/** view.json's text as { at, lanes: [{ path, row }] }, null when there is nothing to read in it. */
export function readLanes(text) {
  let v;
  try { v = JSON.parse(text); } catch { return null; }
  if (!v || v.v !== 1 || v.ready !== true) return null;
  const lanes = [];
  for (const section of list(v.sections)) for (const row of list(section && section.rows)) {
    const path = normPath(row && row.path);
    if (path && row.cells) lanes.push({ path, row });
  }
  return { at: Date.parse(v.generated_at) || 0, lanes };
}

export const isFresh = (view, now) => Boolean(view) && now - view.at <= STALE_AFTER_MS;

/**
 * The lane a space is: the deepest lane folder its folder is in. null when the
 * space shows another branch than the lane has: a checkout in the lane's folder
 * that kitt does not know, or a view from before a checkout.
 */
export function laneOf(view, folder, branch) {
  const at = normPath(folder);
  if (!view || !at) return null;
  let best = null;
  for (const lane of view.lanes) {
    if (at !== lane.path && !at.startsWith(`${lane.path}/`)) continue;
    if (!best || lane.path.length > best.path.length) best = lane;
  }
  if (!best || (branch && best.row.branch && branch !== best.row.branch)) return null;
  return best.row;
}

/** A lane's pull request for its row: what it says, how it looks, what a click runs; null without one. */
export function prOf(row) {
  const pr = row && row.cells.pr;
  if (!pr || !str(pr.text) || pr.state === "none") return null;
  const action = list(row.actions).find((a) => a && a.id === pr.action && a.enabled !== false);
  const status = row.cells.status || {};
  return {
    text: str(pr.text), state: str(pr.state),
    // Waiting on the person: kitt says so, in its tone.
    tone: status.state === "me" ? str(status.tone) : "",
    detail: [str(pr.text), str(row.cells.title && row.cells.title.text), str(status.text)].filter(Boolean).join(" · "),
    action: action ? action.id : "", row: str(row.id),
  };
}

/** Whether a branch says nothing a row called `name` does not: kitt names a lane after its branch, cut short. */
export function sameName(branch, name) {
  const last = str(branch).toLowerCase().split("/").pop();
  const own = str(name).toLowerCase();
  return last === own || (own.length >= 12 && last.startsWith(own));
}

/**
 * Who stands where: the pinned agents in the app's order (not by status: an
 * orchestrator keeps its place), and under each space, in tab order, its agents
 * and the tabs without one. helpers: the addresses shown under their parent.
 * A pinned agent stands only at the top, and the tab of an agent that stands
 * elsewhere is no tab without an agent. A space's only tab is the space itself.
 */
export function arrange(spaces, agents, helpers) {
  const pinned = agents.filter((a) => a.pinned);
  const byTab = new Map();
  for (const a of agents) {
    if (!byTab.has(a.tab)) byTab.set(a.tab, []);
    if (!a.pinned && !helpers.has(a.address)) byTab.get(a.tab).push(a);
  }
  const under = new Map(spaces.map((s) => {
    const tabs = list(s.tabs);
    return [s.id, tabs.flatMap((tab) => {
      if (byTab.has(tab.id)) return byTab.get(tab.id).map((agent) => ({ agent }));
      return tab.settled || tabs.length === 1 ? [] : [{ tab }];
    })];
  }));
  return { pinned, under };
}

const RANK = { blocked: 4, done: 3, working: 2, idle: 1 };
export const urgency = (status) => RANK[status] || 0;
export const mostUrgent = (statuses) => statuses.reduce((top, s) => (urgency(s) > urgency(top) ? s : top), null);

/** How long ago, in one short word; "" when the app does not know since when. */
export function age(since, now) {
  if (!since) return "";
  const minutes = Math.max(0, Math.floor((now - since) / 60000));
  if (minutes < 1) return "<1m";
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? `${hours}h` : `${Math.floor(hours / 24)}d`;
}
