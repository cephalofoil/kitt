// node --test herdr-app/tests: the sidebar list's pure logic, against the same
// golden view as the board's.
import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as L from "../mods/kitt-sidebar/lanes.js";

const here = path.dirname(fileURLToPath(import.meta.url));
const golden = fs.readFileSync(path.join(here, "..", "..", "cmd", "kitt", "testdata", "view.golden.json"), "utf8");
const view = L.readLanes(golden);

test("a space finds its lane by its folder and shows the lane's pull request", () => {
  const row = L.laneOf(view, "/src/shop-lanes/412-checkout/web", "feat/412-checkout");
  assert.equal(row.id, "lane:shop/412-checkout");
  const pr = L.prOf(row);
  assert.equal(pr.text, "#77");
  assert.equal(pr.state, "open");
  assert.equal(pr.action, "github");
  assert.equal(pr.row, "lane:shop/412-checkout");
  assert.match(pr.detail, /#77 · /);
});

test("a pull request's colour and reason are its own, not its lane's agent's", () => {
  const row = (health, status) => ({ id: "a", cells: { pr: { text: "#7", state: "open", health }, title: { text: "A" }, status } });
  const asks = { text: "answer the agent", tone: "bad", state: "me" }, works = { text: "", tone: "dim" };
  const green = L.prOf(row({ text: "checks pass", tone: "good" }, asks));
  assert.equal(green.tone, "good");
  assert.equal(green.detail, "#7 · A · checks pass");
  assert.equal(L.prOf(row({ text: "conflicts", tone: "bad" }, works)).tone, "bad");
  assert.equal(L.prOf(row(undefined, asks)).tone, "", "kitt does not say: no colour");
  // What kitt writes for a lane whose agent asks.
  const real = L.laneOf(view, "/src/shop-lanes/412-checkout", "");
  assert.equal(real.cells.status.text, "answer the agent");
  assert.equal(L.prOf(real).tone, real.cells.pr.health.tone);
  assert.ok(!L.prOf(real).detail.includes("answer the agent"));
});

test("no pull request where kitt's word does not fit the space", () => {
  assert.equal(L.prOf(L.laneOf(view, "/src/shop", "main")), null, "a main checkout without one");
  assert.equal(L.laneOf(view, "/src/shop-lanes/412-checkout", "spike"), null, "another branch than the lane's");
  assert.equal(L.laneOf(view, "/src/shop-lanes/412-checkout-2", ""), null, "a folder that only starts the same");
  assert.equal(L.laneOf(view, "/elsewhere", ""), null);
  assert.equal(L.laneOf(null, "/src/shop", "main"), null);
  assert.equal(L.prOf(null), null);
});

test("Windows folders match whatever their slashes and case", () => {
  const v = { at: 0, lanes: [{ path: L.normPath("C:\\Dev\\Lanes\\a"), row: { id: "a", cells: {} } }] };
  assert.equal(L.laneOf(v, "c:/dev/lanes/A/src", "").id, "a");
  assert.equal(L.normPath("/Src/Shop/"), "/Src/Shop");
});

test("without kitt serve there is nothing to show, and nothing breaks", () => {
  for (const text of [null, "", "{", "[]", "{\"v\":2,\"ready\":true}", "{\"v\":1,\"ready\":false}"]) assert.equal(L.readLanes(text), null);
  assert.equal(L.isFresh(null, 0), false);
  assert.equal(L.isFresh({ at: 1000 }, 1000 + L.STALE_AFTER_MS), true);
  assert.equal(L.isFresh({ at: 1000 }, 1001 + L.STALE_AFTER_MS), false);
});

const agent = (address, tab, more = {}) => ({ address, tab, pinned: false, status: "idle", ...more });
const names = (items) => items.map((x) => (x.agent ? x.agent.address : `tab ${x.tab.id}`));

test("pinned agents stand on top only, in the app's order; the rest under their space, in tab order", () => {
  const spaces = [
    { id: "s1", tabs: [{ id: "a" }, { id: "b" }, { id: "c" }] },
    { id: "s2", tabs: [{ id: "d" }, { id: "e", settled: true }, { id: "f" }] },
  ];
  const { pinned, under } = L.arrange(spaces, [
    agent("t3", "c"), agent("t1", "a", { pinned: true }), agent("t2", "d", { pinned: true, status: "blocked" }), agent("t4", "f"),
  ], new Set());
  assert.deepEqual(pinned.map((a) => a.address), ["t1", "t2"], "a status does not move a pin");
  assert.deepEqual(names(under.get("s1")), ["tab b", "t3"], "the pinned agent's tab has no row below");
  assert.deepEqual(names(under.get("s2")), ["t4"], "a tab put away has none either");
});

test("a helper with a tab stands under its parent, not a second time as a tab", () => {
  const { under } = L.arrange([{ id: "s", tabs: [{ id: "a" }, { id: "b" }] }], [agent("t1", "a"), agent("t2", "b")], new Set(["t2"]));
  assert.deepEqual(names(under.get("s")), ["t1"]);
});

test("a space's only tab without an agent is the space's own row", () => {
  const { under } = L.arrange([{ id: "s", tabs: [{ id: "a" }] }, { id: "u" }], [], new Set());
  assert.deepEqual(names(under.get("s")), []);
  assert.deepEqual(names(under.get("u")), []);
});

test("a branch is left out when the row's name says it", () => {
  assert.ok(L.sameName("feat/412-checkout", "412-checkout"));
  assert.ok(L.sameName("me/kitt-31-one-sidebar-list", "kitt-31-one-side"), "a lane's name is its branch cut short");
  assert.ok(!L.sameName("api-v2", "api"));
});

test("small words", () => {
  const now = 1e12;
  assert.deepEqual([null, now, now - 5 * 60000, now - 3 * 3600000, now - 50 * 3600000].map((s) => L.age(s, now)), ["", "<1m", "5m", "3h", "2d"]);
  assert.equal(L.mostUrgent(["idle", "blocked", "working"]), "blocked");
  assert.equal(L.mostUrgent([]), null);
});
