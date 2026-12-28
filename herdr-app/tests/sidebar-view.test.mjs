// node --test herdr-app/tests: the sidebar mod itself, drawn into plain objects
// by stand-ins for the app's modules, so its clicks can be pressed here.
import { test, beforeEach } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";

// An element keeps its id, its text colour, its children and its handlers; every other call is look.
function el() {
  const node = { id: "", kids: [], on: {}, tip: "" };
  const proxy = new Proxy(node, {
    get(target, key) {
      if (key === "node") return target;
      if (key === "id") return (v) => { target.id = v; return proxy; };
      if (key === "tooltip") return (v) => { target.tip = v; return proxy; };
      if (key === "text_color") return (v) => { target.colour = v; return proxy; };
      if (key === "child") return (c) => { target.kids.push(c); return proxy; };
      if (key === "children") return (cs) => { target.kids.push(...cs); return proxy; };
      if (key === "when") return (yes, fn) => (yes ? fn(proxy) : proxy);
      if (key === "hover") return () => proxy;
      if (key === "on_mouse_down" || key === "on_mouse_up") return (b, fn) => { target.on[`${key}:${b}`] = fn; return proxy; };
      if (typeof key === "string" && key.startsWith("on_")) return (fn) => { target.on[key] = fn; return proxy; };
      return () => proxy;
    },
  });
  return proxy;
}

const app = (globalThis.app = {});
const stubs = {
  "gpui-kit": "export class View {} export const div = globalThis.app.el, image = globalThis.app.el, svg = globalThis.app.el;",
  "gpui-base": "export const h_flex = globalThis.app.el, v_flex = globalThis.app.el; export const ScrollHandle = { new: () => ({ scroll_to_item(i) { globalThis.app.scrolled = i; }, release() {} }) };",
  herdr: ["agents", "appHome", "checking", "exec", "focused", "hc", "keys", "layout", "layoutOptions", "machines", "notify", "openOverlay", "panes",
    "readTextFile", "run", "setAgentOrder", "setShared", "shared", "spaces", "terminals", "theme", "watchFolder", "window"]
    .map((n) => `export const ${n} = (...a) => globalThis.app.${n}(...a);`).join("\n"),
};
app.el = el;
registerHooks({
  resolve: (spec, ctx, next) => (stubs[spec] ? { url: `stub:${spec}`, shortCircuit: true } : next(spec, ctx)),
  load: (url, ctx, next) => (url.startsWith("stub:") ? { format: "module", source: stubs[url.slice(5)], shortCircuit: true } : next(url, ctx)),
});
globalThis.localStorage = { data: {}, getItem(k) { return this.data[k] ?? null; }, setItem(k, v) { this.data[k] = String(v); } };
const { default: Sidebar } = await import("../mods/kitt-sidebar/main.js");

const program = { key: "claude", name: "Claude Code", icon: "c.svg", tint: false, agent: true };
const shell = { key: "shell", name: "bash", icon: "s.svg", tint: true, shell: true };
const agent = (address, space, tab, more = {}) => ({ address, pane: `p-${tab}`, space, space_name: space, tab, tab_name: "claude", status: "working", since: null, program, title: `Title ${address}`, pinned: false, focused: false, ...more });
const cx = {
  notify() {}, stop_propagation() {}, spawn(fn) { app.jobs.push(fn(cx)); },
  timer: { every() {}, after() {} },
};
const settle = async () => { for (let i = 0; i < 20; i++) { await Promise.all(app.jobs.splice(0)); await new Promise((r) => setImmediate(r)); } };

const view = (at, health = { text: "checks pass", tone: "good" }) => JSON.stringify({ v: 1, ready: true, generated_at: new Date(at).toISOString(), sections: [{ rows: [{
  id: "lane:shop/a", path: "/lanes/a", branch: "feat/a", cells: { pr: { text: "#7", state: "open", action: "github", health }, title: { text: "A" }, status: { text: "draft", state: "wait" } },
  actions: [{ id: "github", enabled: true }] }] }] });

beforeEach(() => {
  localStorage.data = {};
  Object.assign(app, {
    jobs: [], ran: [], order: null, labels: [], execs: [], sets: {}, overlays: [], width: 268, viewText: null,
    list: [
      { id: "shop", name: "shop", folder: "/shop", machine: null, branch: "main", active: true, status: null, tabs: [{ id: "t0", name: "claude", named: true }, { id: "t1", name: "2" }] },
      { id: "a", name: "a", folder: "/lanes/a", machine: null, branch: "feat/a", active: false, status: null, tabs: [{ id: "t2", name: "claude", named: true }, { id: "t3", name: "dev", named: true }] },
      { id: "b", name: "b", folder: "/lanes/b", machine: null, branch: "feat/b", active: false, status: null, tabs: [{ id: "t4", name: "claude", named: true }] },
    ],
    crew: [agent("main", "shop", "t0", { pinned: true }), agent("w1", "a", "t2", { status: "blocked" }), agent("w2", "b", "t4")],
    agents: () => app.crew, spaces: () => app.list, machines: () => [{ name: null, layout: "ready" }], terminals: () => [],
    panes: () => app.crew.map((a) => ({ pane: a.pane, terminal: a.address, tab: a.tab, title: a.title, program, cwd: null })).concat([{ pane: "p1", terminal: "sh", tab: "t1", title: "", program: shell, cwd: null }]),
    focused: () => ({ space: "shop", tab: "t1", agent: null }), layoutOptions: () => ({}), keys: () => [], checking: () => false,
    layout: () => ({ id: "root", children: [{ id: "sidebar", size: { px: app.width } }] }), window: () => ({ visible: true, active: true, platform: "windows" }),
    theme: () => new Proxy({}, { get: (_t, k) => (k === "blocked" ? "#ff0000" : "#888888") }), shared: (k) => app.sets[k], setShared: (k, v) => { app.sets[k] = v; },
    appHome: () => "/home", readTextFile: async (f) => (f.endsWith("kitt.json") ? JSON.stringify({ binary: "/bin/kitt", view: "/ui/view.json" }) : app.viewText),
    watchFolder: () => { throw new Error("no watch here"); },
    run: (name, args) => { app.ran.push([name, args]); }, setAgentOrder: (o) => { app.order = o; }, openOverlay: (o) => app.overlays.push(o), notify: (n) => app.ran.push(["notify", n]),
    hc: async (args) => { if (args[0] === "label") app.labels.push(args.slice(1)); return { code: 0, stdout: "{\"machines\":[]}" }; },
    // Every folder is a worktree of /shop's repo.
    exec: async (cmd, args, opts) => {
      if (cmd !== "git") { app.execs.push([cmd, ...args]); return { code: 0, stdout: "", stderr: "" }; }
      const out = args.includes("--show-toplevel") ? opts.cwd : args.includes("--git-common-dir") ? "/shop/.git" : args[0] === "symbolic-ref" ? `refs/heads/${opts.cwd === "/shop" ? "main" : `feat/${opts.cwd.slice(-1)}`}` : "0 0";
      return { code: 0, stdout: `${out}\n`, stderr: "" };
    },
  });
});

async function open() {
  const v = new Sidebar();
  v.init({}, cx);
  await settle();
  // The app asks git a moment after it starts; here at once.
  v.spaces.checkNew(cx);
  await settle();
  return v;
}
function draw(v) {
  const flat = [];
  const walk = (e, up) => { if (!e || typeof e !== "object" || !e.node) return; const n = e.node; n.up = up; flat.push(n); n.kids.forEach((k) => walk(k, n)); };
  walk(v.render(), null);
  return flat;
}
const find = (nodes, id) => nodes.find((n) => n.id === id);
const inside = (n, id) => { for (let u = n; u; u = u.up) if (u.id === id) return true; return false; };
const text = (n) => n.kids.map((k) => (typeof k === "string" ? k : k && k.node ? text(k.node) : "")).join(" ");
const click = (nodes, id) => { const n = find(nodes, id); assert.ok(n, `${id} is drawn`); n.on.on_click({}, cx); };

test("the pinned agent stands on top alone, the others under their spaces, and the keys follow that order", async () => {
  const nodes = draw(await open());
  assert.ok(inside(find(nodes, "agent-main"), "kitt-side-pinned"));
  assert.equal(nodes.filter((n) => n.id === "agent-main").length, 1);
  for (const id of ["agent-w1", "agent-w2", "tab-t1", "tab-t3"]) assert.ok(inside(find(nodes, id), "kitt-side-spaces"), id);
  assert.deepEqual(app.order, ["main", "w1", "w2"]);
  assert.match(text(find(nodes, "agent-w1")), /Title w1/);
  assert.match(text(find(nodes, "kitt-side-need")), /1 needs you/);
  app.crew = app.crew.map((a) => ({ ...a, pinned: false }));
  const without = draw(await open());
  assert.equal(find(without, "kitt-side-pinned"), undefined, "no pin, no such part");
  assert.ok(inside(find(without, "agent-main"), "kitt-side-spaces"));
});

test("clicks: an agent, a tab, a space, the count, the tab's menu, the space's menu", async () => {
  const nodes = draw(await open());
  click(nodes, "agent-w1");
  click(nodes, "tab-t3");
  find(nodes, "space-b").on["on_mouse_down:left"]({}, cx);
  find(nodes, "space-b").on["on_mouse_up:left"]({}, cx);
  click(nodes, "kitt-side-need");
  click(nodes, "kitt-side-new-space");
  assert.deepEqual(app.ran.filter(([n]) => n !== "space.move"), [["pane.focus", { pane: "p-t2" }], ["space.select", { id: "a" }], ["tab.select", { id: "t3" }], ["space.select", { id: "b" }], ["pane.focus", { pane: "p-t2" }], ["space.new", undefined]]);
  find(nodes, "agent-w1").on["on_mouse_down:right"]({}, cx);
  find(nodes, "space-a").on["on_mouse_down:right"]({}, cx);
  assert.deepEqual(app.overlays.map((o) => [o.mod, o.props]), [["menu", { tab: "tab", target: { id: "t2", space: "a" } }], ["sheet-side", { menu: "space", space: "a" }]]);
});

test("pinning in the list writes the app's own label and shows at once", async () => {
  const v = await open();
  find(draw(v), "agent-w2").on.on_hover(true, cx);
  click(draw(v), "pin-w2");
  assert.ok(inside(find(draw(v), "agent-w2"), "kitt-side-pinned"));
  await settle();
  assert.deepEqual(app.labels, [["w2", "herdr.pinned=1"]]);
  find(draw(v), "agent-main").on.on_hover(true, cx);
  click(draw(v), "pin-main");
  await settle();
  assert.deepEqual(app.labels[1], ["main", "herdr.pinned="]);
  assert.ok(inside(find(draw(v), "agent-main"), "kitt-side-spaces"));
});

test("dragging a space onto another moves it; letting go elsewhere does not", async () => {
  const v = await open();
  let nodes = draw(v);
  app.ran = [];
  find(nodes, "space-b").on["on_mouse_down:left"]({}, cx);
  find(nodes, "space-a").on.on_mouse_move({}, cx);
  find(draw(v), "space-a").on["on_mouse_up:left"]({}, cx);
  assert.deepEqual(app.ran, [["space.move", { id: "b", index: 2 }]]);
  app.ran = [];
  find(nodes, "space-b").on["on_mouse_down:left"]({}, cx);
  find(nodes, "kitt-side-spaces").on["on_mouse_up:left"]({}, cx);
  assert.equal(v.spaces.pressed, null);
  assert.deepEqual(app.ran, []);
});

test("a space folds, stays folded after a restart, and its agents keep their place for the keys", async () => {
  const v = await open();
  find(draw(v), "space-a").on.on_hover(true, cx);
  click(draw(v), "space-fold-a");
  const nodes = draw(await open());
  assert.equal(find(nodes, "agent-w1"), undefined);
  assert.match(text(find(nodes, "space-a")), /2/);
  assert.deepEqual(app.order, ["main", "w1", "w2"]);
});

test("a lane's pull request shows while kitt serve is fresh, and a click opens it through kitt", async () => {
  assert.equal(find(draw(await open()), "pr-a"), undefined, "no view.json: the list, without it");
  app.viewText = view(Date.now() - 120000);
  assert.equal(find(draw(await open()), "pr-a"), undefined, "kitt serve stopped");
  app.viewText = view(Date.now());
  const nodes = draw(await open());
  assert.match(text(find(nodes, "pr-a")), /#7/);
  click(nodes, "pr-a");
  await settle();
  assert.deepEqual(app.execs, [["/bin/kitt", "--herdr=app", "act", "--action", "github", "--row", "lane:shop/a"]]);
});

test("the pull request is drawn in kitt's colour for it: running checks do not look green", async () => {
  const drawn = {};
  for (const tone of ["good", "warn", "bad", "magenta", "dim"]) {
    app.viewText = view(Date.now(), { text: `it is ${tone}`, tone });
    const pr = find(draw(await open()), "pr-a");
    assert.match(pr.tip, new RegExp(`it is ${tone}$`));
    drawn[tone] = pr.colour;
  }
  assert.deepEqual(drawn, { good: "#3fb950", warn: "#d29922", bad: "#f85149", magenta: "#a371f7", dim: "#888888" });
});

test("the folded sidebar: pinned first, every space with its agents, the way back", async () => {
  app.width = 44;
  const nodes = draw(await open());
  assert.ok(inside(find(nodes, "agent-main"), "kitt-side-pinned"));
  for (const id of ["space-shop", "space-a", "agent-w1", "space-b", "agent-w2"]) assert.ok(find(nodes, id), id);
  assert.equal(find(nodes, "tab-t3"), undefined);
  assert.deepEqual(app.order, ["main", "w1", "w2"]);
  app.ran = [];
  click(nodes, "kitt-side-expand");
  assert.deepEqual(app.ran, [["layout.resize", { id: "sidebar", px: 268 }]]);
});

test("when the list cannot be drawn, every space is still a click away, and so are the app's own lists", async () => {
  const v = await open();
  app.terminals = () => { throw new Error("gone in this version"); };
  const said = console.log;
  console.log = () => {};
  let nodes;
  try { nodes = draw(v); } finally { console.log = said; }
  app.ran = [];
  click(nodes, "plain-b");
  click(nodes, "kitt-side-way-out");
  assert.deepEqual(app.ran, [["space.select", { id: "b" }], ["layout.show", { id: "spaces" }], ["layout.show", { id: "agents" }], ["layout.hide", { id: "kitt-sidebar" }]]);
});
