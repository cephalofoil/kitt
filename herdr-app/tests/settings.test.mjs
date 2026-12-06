// node --test herdr-app/tests: Settings' draft, values and ops (`kitt config set`).
import { test } from "node:test";
import assert from "node:assert/strict";
import * as S from "../mods/kitt/settings.js";

const cfg = {
  ok: true,
  kitt: { home: "C:\\Users\\a\\AppData\\Roaming\\kitt", herdr: "auto", using: "app", repos: [], mod: {} },
  repo: {
    name: "shop", path: "C:\\src\\shop\\kitt.toml", etag: "e1",
    sections: [{ id: "general", title: "General", about: "" }, { id: "agent", title: "Agent", about: "" }],
    schema: [
      { key: "base", type: "string", section: "general", label: "base", default: "main" },
      { key: "lanes", type: "int", section: "general", label: "lanes" },
      { key: "link", type: "string[]", section: "general", label: "link" },
      { key: "emulator.reverse", type: "int[]", section: "general", label: "reverse" },
      { key: "agent.kind", type: "enum", choices: ["claude", "codex"], section: "agent", label: "kind" },
      { key: "proof.guide", type: "text", section: "agent", label: "guide" },
      { key: "stack.keep", type: "bool", section: "agent", label: "keep" },
    ],
    values: { base: "master", link: ["a", "b"] },
    effective: { base: "master", "agent.kind": "claude" },
    issues: [{ key: "link", severity: "warning", message: "b is missing" }],
    apps: [],
  },
};

test("nav: kitt first, then the repo's sections", () => {
  assert.deepEqual(S.navItems(cfg).map((s) => s.id), ["kitt", "general", "agent"]);
  assert.deepEqual(S.navItems({ kitt: {} }).map((s) => s.id), ["kitt"]);
  assert.deepEqual(S.fieldsOf(cfg, "agent").map((f) => f.key), ["agent.kind", "proof.guide", "stack.keep"]);
});

test("values parse by type; empty unsets", () => {
  const f = (key) => S.fieldOf(cfg, key);
  assert.deepEqual(S.parseValue(f("lanes"), "3"), { value: 3 });
  assert.ok(S.parseValue(f("lanes"), "three").error);
  assert.deepEqual(S.parseValue(f("link"), "a, b ,c"), { value: ["a", "b", "c"] });
  assert.deepEqual(S.parseValue(f("emulator.reverse"), "54321, 8081"), { value: [54321, 8081] });
  assert.ok(S.parseValue(f("emulator.reverse"), "x").error);
  assert.ok(S.parseValue(f("agent.kind"), "gpt").error);
  assert.deepEqual(S.parseValue(f("agent.kind"), "codex"), { value: "codex" });
  assert.deepEqual(S.parseValue(f("base"), "  "), { value: undefined });
  assert.deepEqual(S.parseValue(f("proof.guide"), "one ⏎ two"), { value: "one\ntwo\n" });
});

test("a text field shows one line and edits back to the same text", () => {
  const f = S.fieldOf(cfg, "proof.guide");
  const shown = S.formatValue(f, "one\ntwo\n");
  assert.equal(shown, "one ⏎ two");
  assert.deepEqual(S.parseValue(f, shown), { value: "one\ntwo\n" });
});

test("the draft: a change, back to the file's value drops it, unset", () => {
  let d = S.emptyDraft();
  d = S.setDraft(cfg, d, "base", "develop");
  assert.deepEqual(S.opsOf(d), [{ op: "set", key: "base", value: "develop" }]);
  assert.equal(S.valueOf(cfg, d, "base"), "develop");
  d = S.setDraft(cfg, d, "base", "master");
  assert.deepEqual(S.opsOf(d), [], "back to the file's value is no change");
  d = S.setDraft(cfg, d, "link", undefined);
  assert.deepEqual(S.opsOf(d), [{ op: "unset", key: "link" }]);
  assert.equal(S.valueOf(cfg, d, "link"), undefined);
  d = S.setDraft(cfg, d, "lanes", undefined);
  assert.equal(d.lanes, undefined, "unsetting what the file does not set is no change");
  const rows = S.diffRows(cfg, d);
  assert.deepEqual(rows.map((r) => [r.key, r.before, r.after, r.unset]), [["link", "a, b", "", true]]);
});

test("choices step through; defaults come from what kitt uses", () => {
  const kind = S.fieldOf(cfg, "agent.kind");
  assert.equal(S.nextChoice(kind, "claude"), "codex");
  assert.equal(S.nextChoice(kind, "codex"), "claude");
  assert.equal(S.nextChoice(S.fieldOf(cfg, "stack.keep"), false), true);
  assert.equal(S.defaultText(cfg, kind), "claude");
  assert.equal(S.defaultText(cfg, S.fieldOf(cfg, "lanes")), "");
});

test("issues count by section", () => {
  assert.deepEqual(S.issuesBySection(cfg), { general: { errors: 0, warnings: 1 } });
  assert.equal(S.issuesFor(cfg, "link").length, 1);
});

test("keys and paths", () => {
  assert.equal(S.settingsKey("s").type, "save");
  assert.equal(S.settingsKey("tab").by, 1);
  assert.equal(S.settingsKey("u").type, "unset");
  assert.equal(S.tildePath("C:\\Users\\a\\x\\kitt.toml", "C:\\Users\\a"), "~\\x\\kitt.toml");
  assert.equal(S.tildePath("/home/a/x", "/home/a"), "~/x");
  assert.equal(S.tildePath("/other/x", "/home/a"), "/other/x");
});
