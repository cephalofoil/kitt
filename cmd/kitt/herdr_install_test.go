package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The shape of the app's shipped main layout (herdr-app 0.1.20): the tab bar is a
// block in the work column, the active tab a block in the sheet row.
const shippedMain = `{
  "type": "row", "titlebar": "none",
  "children": [
    { "id": "sidebar", "type": "column", "size": { "px": 268 }, "children": [
      { "id": "sidebar-top", "type": "block", "content": { "mod": "sheet-side", "props": { "part": "top" } }, "size": { "px": 46 } },
      { "id": "sidebar-lists", "type": "column", "divider": { "width": 1 }, "children": [
        { "id": "spaces", "type": "block", "min": 90, "size": { "weight": 1 }, "content": { "mod": "sheet-side", "props": { "part": "spaces" } } },
        { "id": "agents", "type": "block", "min": 90, "size": { "weight": 1 }, "content": { "mod": "sheet-side", "props": { "part": "agents" } } }
      ] },
      { "id": "sidebar-footer", "type": "block", "content": { "mod": "sheet-side", "props": { "part": "foot" } }, "size": { "px": 32 } }
    ] },
    { "id": "work", "type": "column", "children": [
      { "id": "tabs", "type": "block", "content": { "mod": "sheet-tabs" }, "size": { "px": 46 } },
      { "id": "work-body", "type": "row", "children": [
        { "id": "sheet", "type": "row", "children": [
          { "id": "main", "type": "block", "content": { "tab": "active" } },
          { "id": "panel", "type": "column", "hidden": true, "children": [] }
        ] }
      ] }
    ] }
  ]
}`

func layoutTree(t *testing.T, text string) map[string]any {
	t.Helper()
	var tree map[string]any
	if err := json.Unmarshal([]byte(text), &tree); err != nil {
		t.Fatal(err)
	}
	return tree
}

func encodeTree(t *testing.T, tree map[string]any) string {
	t.Helper()
	data, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPatchLayout(t *testing.T) {
	tree := layoutTree(t, shippedMain)
	changed, err := patchLayout(tree)
	if err != nil || !changed {
		t.Fatalf("patch: changed %v, err %v", changed, err)
	}
	row := findNodeByID(tree, tabRowNodeID)
	if row == nil {
		t.Fatal("the tab bar in a column is wrapped in a row")
	}
	kids := row["children"].([]any)
	if kids[0].(map[string]any)["id"] != toggleNodeID || kids[1].(map[string]any)["id"] != "tabs" {
		t.Errorf("on Windows the button goes left of the tabs: %v", kids)
	}
	if size := row["size"].(map[string]any); size["px"] != float64(46) {
		t.Errorf("the row takes the tab bar's height: %v", row["size"])
	}
	if _, ok := kids[1].(map[string]any)["size"]; ok {
		t.Error("the tab bar gives its height to the row")
	}
	board := findNodeByID(tree, boardNodeID)
	if board == nil || board["hidden"] != true {
		t.Fatalf("the board is a hidden block: %v", board)
	}
	props := board["content"].(map[string]any)["props"].(map[string]any)
	if props["view"] != "board" || props["slot"] != true {
		t.Errorf("the board block's props: %v", props)
	}
	sheet := findNodeByID(tree, "sheet")["children"].([]any)
	if sheet[0].(map[string]any)["id"] != "main" || sheet[1].(map[string]any)["id"] != boardNodeID {
		t.Errorf("the board comes right after main: %v", sheet)
	}

	once := encodeTree(t, tree)
	again, err := patchLayout(tree)
	if err != nil || again || encodeTree(t, tree) != once {
		t.Errorf("a second patch changes nothing: changed %v, err %v", again, err)
	}

	if !unpatchLayout(tree) {
		t.Fatal("unpatch found nothing")
	}
	if encodeTree(t, tree) != encodeTree(t, layoutTree(t, shippedMain)) {
		t.Errorf("unpatch gives the layout back as it was:\n%s", encodeTree(t, tree))
	}
}

// An install from before put the button right of the tabs on a Mac: a new
// install moves it left, as everywhere.
func TestPatchLayoutMovesAnOldRightButtonLeft(t *testing.T) {
	tree := layoutTree(t, shippedMain)
	if _, err := patchLayout(tree); err != nil {
		t.Fatal(err)
	}
	row := findNodeByID(tree, tabRowNodeID)
	kids := row["children"].([]any)
	row["children"] = []any{kids[1], kids[0]}
	changed, err := patchLayout(tree)
	if err != nil || !changed {
		t.Fatalf("patch again: changed %v, %v", changed, err)
	}
	kids = row["children"].([]any)
	if kids[0].(map[string]any)["id"] != toggleNodeID || kids[1].(map[string]any)["id"] != "tabs" {
		t.Errorf("the button goes left of the tabs: %v", kids)
	}
	if changed, _ := patchLayout(tree); changed {
		t.Error("a third patch changed it again")
	}
}

func TestPatchLayoutTabsInRow(t *testing.T) {
	text := strings.Replace(shippedMain, `{ "id": "tabs", "type": "block", "content": { "mod": "sheet-tabs" }, "size": { "px": 46 } },`,
		`{ "id": "top", "type": "row", "size": { "px": 46 }, "children": [ { "id": "tabs", "type": "block", "content": { "mod": "sheet-tabs" } } ] },`, 1)
	tree := layoutTree(t, text)
	if _, err := patchLayout(tree); err != nil {
		t.Fatal(err)
	}
	if findNodeByID(tree, tabRowNodeID) != nil {
		t.Error("a tab bar already in a row needs no row of kitt's")
	}
	kids := findNodeByID(tree, "top")["children"].([]any)
	if len(kids) != 2 || kids[0].(map[string]any)["id"] != toggleNodeID {
		t.Errorf("the button joins the row: %v", kids)
	}
}

func TestPatchLayoutRefusesWithoutTabBar(t *testing.T) {
	tree := layoutTree(t, `{"type":"row","children":[{"id":"main","type":"block","content":{"tab":"active"}}]}`)
	if _, err := patchLayout(tree); err == nil {
		t.Error("a layout without a tab bar is refused, not changed")
	}
}

func TestPatchLayoutWidensAnOlderButton(t *testing.T) {
	tree := layoutTree(t, shippedMain)
	if _, err := patchLayout(tree); err != nil {
		t.Fatal(err)
	}
	// As an older install wrote it, read back from the file.
	tree = layoutTree(t, strings.Replace(encodeTree(t, tree), `"px":96`, `"px":74`, 1))
	changed, err := patchLayout(tree)
	if err != nil || !changed {
		t.Fatalf("an older button's width is corrected: changed %v, err %v", changed, err)
	}
	if px := findNodeByID(tree, toggleNodeID)["size"].(map[string]any)["px"]; px != toggleWidth {
		t.Errorf("the button is %v wide, want %d", px, toggleWidth)
	}
}

// kitt's copy of a shipped layout is made again once the app's layout has
// changed under a newer app (the files and changes panel an update added);
// a copy the person changed under the same app is theirs.
func TestStaleCloneFollowsTheAppsLayout(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "layouts"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, tree map[string]any) {
		data, _ := json.Marshal(tree)
		if err := os.WriteFile(filepath.Join(home, "layouts", name+".json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tree := func(withPanel bool) map[string]any {
		sheet := []any{map[string]any{"id": "main", "type": "block", "content": map[string]any{"tab": "active"}}}
		if withPanel {
			sheet = append(sheet, map[string]any{"id": "panel", "type": "block", "content": map[string]any{"mod": "files"}})
		}
		return map[string]any{"id": "root", "type": "column", "children": []any{
			map[string]any{"id": "tabs", "type": "block", "content": map[string]any{"mod": "sheet-tabs"}},
			map[string]any{"id": "sheet", "type": "row", "children": sheet},
		}}
	}
	old := appVersion
	t.Cleanup(func() { appVersion = old })
	appVersion = func() string { return "0.1.20" }

	clone := tree(false)
	if _, err := patchLayout(clone); err != nil {
		t.Fatal(err)
	}
	clone["cloned_from"] = map[string]any{"name": "main", "version": "0.1.12"}
	write("main-kitt", clone)
	write("main", tree(true))
	if stale, why := staleClone(home, "main", "main-kitt"); !stale {
		t.Fatal("a copy from an older app, without the panel the app's layout has now, is made again")
	} else if why == "" {
		t.Fatal("it says why")
	}

	write("main", tree(false))
	if stale, _ := staleClone(home, "main", "main-kitt"); stale {
		t.Fatal("a copy that is the app's layout with kitt's nodes is up to date")
	}

	clone["cloned_from"] = map[string]any{"name": "main", "version": "0.1.20"}
	write("main-kitt", clone)
	write("main", tree(true))
	if stale, _ := staleClone(home, "main", "main-kitt"); stale {
		t.Fatal("a copy the same app made, changed since, is someone's own")
	}
	if clonedFrom(home, "main-kitt") != "main" {
		t.Fatal("clonedFrom")
	}
}

// fakeApp stands in for the herdr app's window: it clones as the app does, and
// like the app not to a name it has saved choices for.
type fakeApp struct {
	home   string
	shown  string
	saved  bool
	refuse string
	did    []string
}

func useFakeApp(t *testing.T, a *fakeApp) {
	t.Helper()
	a.home = t.TempDir()
	if err := os.MkdirAll(filepath.Join(a.home, "layouts"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.write(t, "main", shippedMain)
	do, status, version, settle := appDo, appStatus, appVersion, layoutSettle
	t.Cleanup(func() { appDo, appStatus, appVersion, layoutSettle = do, status, version, settle })
	layoutSettle = 0
	appVersion = func() string { return "0.1.21" }
	appStatus = func() (string, []string) {
		if a.refuse != "" {
			return a.shown, []string{a.refuse}
		}
		return a.shown, nil
	}
	appDo = func(command string, args map[string]string) error {
		a.did = append(a.did, command)
		switch command {
		case "layout.switch":
			a.shown = args["name"]
		case "layout.clone":
			if a.saved {
				return fail("cannot clone layout: %q already has layout options in settings.json", args["as"])
			}
			a.write(t, args["as"], a.read(t, args["name"]))
			a.shown = args["as"]
		}
		return nil
	}
}

func (a *fakeApp) file(name string) string { return filepath.Join(a.home, "layouts", name+".json") }

func (a *fakeApp) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(a.file(name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (a *fakeApp) read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(a.file(name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// oldCopy is kitt's copy of a main that had no panel yet.
func oldCopy(t *testing.T) string {
	t.Helper()
	tree := layoutTree(t, strings.Replace(shippedMain, `"id": "panel"`, `"id": "old-panel"`, 1))
	if _, err := patchLayout(tree); err != nil {
		t.Fatal(err)
	}
	tree["cloned_from"] = map[string]any{"name": "main", "version": "0.1.20"}
	return encodeTree(t, tree)
}

func TestAStaleCopyIsRewrittenAndNeverRemoved(t *testing.T) {
	a := &fakeApp{shown: "main-kitt", saved: true}
	useFakeApp(t, a)
	old := oldCopy(t)
	a.write(t, "main-kitt", old)
	backup := filepath.Join(a.home, "backup")

	if _, _, _, err := placeInLayout(a.home, "", backup, true, true); err != nil || a.read(t, "main-kitt") != old {
		t.Fatalf("a dry run writes nothing (%v)", err)
	}
	name, base, _, err := placeInLayout(a.home, "", backup, true, false)
	if err != nil || name != "main-kitt" || base != "main" {
		t.Fatalf("%q from %q: %v", name, base, err)
	}
	tree := layoutTree(t, a.read(t, "main-kitt"))
	for _, id := range []string{"panel", toggleNodeID, boardNodeID, sidebarNodeID} {
		if findNodeByID(tree, id) == nil {
			t.Errorf("the new copy has no %s", id)
		}
	}
	if from, _ := tree["cloned_from"].(map[string]any); from["version"] != "0.1.21" {
		t.Errorf("cloned_from %v", from)
	}
	if len(a.did) != 0 || a.shown != "main-kitt" {
		t.Errorf("the window stays on the layout: %v, shows %s", a.did, a.shown)
	}
	if kept, _ := os.ReadFile(filepath.Join(backup, "layouts", "main-kitt.json")); string(kept) != old {
		t.Error("the old copy is in the backup")
	}
	if stale, _ := staleClone(a.home, "main", "main-kitt"); stale {
		t.Error("the new copy is stale at once")
	}
}

func TestARefusedCopyIsPutBack(t *testing.T) {
	a := &fakeApp{shown: "main-kitt", saved: true, refuse: "layouts/main-kitt.json: no"}
	useFakeApp(t, a)
	old := oldCopy(t)
	a.write(t, "main-kitt", old)
	if _, _, _, err := placeInLayout(a.home, "", filepath.Join(a.home, "backup"), true, false); err == nil {
		t.Fatal("the app's refusal is an error")
	}
	if a.read(t, "main-kitt") != old {
		t.Fatal("the old copy is back")
	}
}

func TestACopyThatIsGoneComesBackDespiteItsSavedChoices(t *testing.T) {
	for _, saved := range []bool{true, false} {
		a := &fakeApp{shown: "main", saved: saved}
		useFakeApp(t, a)
		if _, _, _, err := placeInLayout(a.home, "", filepath.Join(a.home, "backup"), true, false); err != nil {
			t.Fatalf("saved %v: %v", saved, err)
		}
		if findNodeByID(layoutTree(t, a.read(t, "main-kitt")), toggleNodeID) == nil || a.shown != "main-kitt" {
			t.Errorf("saved %v: no button, or the window shows %s", saved, a.shown)
		}
	}
}

func hiddenNode(tree map[string]any, id string) bool {
	n := findNodeByID(tree, id)
	return n != nil && n["hidden"] == true
}

func TestSidebarGoesInAndComesOutAsItWas(t *testing.T) {
	for _, out := range []struct {
		name string
		take func(map[string]any) bool
	}{
		{"uninstall", unpatchLayout},
		{"--no-sidebar", func(tree map[string]any) bool { changed, _ := patchSidebar(tree, false); return changed }},
	} {
		tree := layoutTree(t, shippedMain)
		// Sizes the person dragged come back too.
		findNodeByID(tree, "agents")["size"] = map[string]any{"weight": 0.4}
		before := encodeTree(t, tree)
		if changed, _ := patchSidebar(tree, true); !changed {
			t.Fatalf("%s: the app's own pair of lists takes kitt's", out.name)
		}
		if n := findNodeByID(tree, sidebarNodeID); n == nil || contentMod(n) != sidebarMod || n["hidden"] != nil {
			t.Errorf("%s: kitt's list shows: %v", out.name, n)
		}
		if !hiddenNode(tree, "spaces") || !hiddenNode(tree, "agents") {
			t.Errorf("%s: the app's lists stay, hidden", out.name)
		}
		once := encodeTree(t, tree)
		if changed, _ := patchSidebar(tree, true); changed || encodeTree(t, tree) != once {
			t.Errorf("%s: a second install changes nothing", out.name)
		}
		if !out.take(tree) || encodeTree(t, tree) != before {
			t.Errorf("%s gives the sidebar back as it was:\n%s", out.name, encodeTree(t, tree))
		}
	}
}

func TestASidebarOfOnesOwnStays(t *testing.T) {
	for name, change := range map[string]func(lists map[string]any){
		"another list": func(l map[string]any) {
			l["children"].([]any)[0].(map[string]any)["content"] = map[string]any{"mod": "better-sidebar"}
		},
		"a block more": func(l map[string]any) {
			l["children"] = append(l["children"].([]any), map[string]any{"id": "git", "type": "block", "content": map[string]any{"mod": "git"}})
		},
		"agents hidden":   func(l map[string]any) { l["children"].([]any)[1].(map[string]any)["hidden"] = true },
		"agents on top":   func(l map[string]any) { c := l["children"].([]any); c[0], c[1] = c[1], c[0] },
		"side by side":    func(l map[string]any) { l["type"] = "row" },
		"only the spaces": func(l map[string]any) { l["children"] = l["children"].([]any)[:1] },
		"no lists at all": func(l map[string]any) { l["children"] = []any{} },
	} {
		tree := layoutTree(t, shippedMain)
		change(findNodeByID(tree, "sidebar-lists"))
		before := encodeTree(t, tree)
		changed, note := patchSidebar(tree, true)
		if changed || encodeTree(t, tree) != before {
			t.Errorf("%s: changed", name)
		}
		if !strings.Contains(note, "left as it is") {
			t.Errorf("%s: it says so: %q", name, note)
		}
		if unpatchLayout(tree) || encodeTree(t, tree) != before {
			t.Errorf("%s: uninstall changes nothing either", name)
		}
	}
}

func TestNoSidebarLeavesTheListsAndTakesKittsOut(t *testing.T) {
	a := &fakeApp{shown: "main"}
	useFakeApp(t, a)
	backup := filepath.Join(a.home, "backup")
	place := func(sidebar bool) map[string]any {
		t.Helper()
		if _, _, _, err := placeInLayout(a.home, "", backup, sidebar, false); err != nil {
			t.Fatal(err)
		}
		return layoutTree(t, a.read(t, "main-kitt"))
	}
	if tree := place(false); findNodeByID(tree, sidebarNodeID) != nil || hiddenNode(tree, "spaces") || findNodeByID(tree, toggleNodeID) == nil {
		t.Error("--no-sidebar: the button, but the app's lists")
	}
	if tree := place(true); findNodeByID(tree, sidebarNodeID) == nil || !hiddenNode(tree, "spaces") {
		t.Error("--sidebar puts kitt's list in")
	}
	if tree := place(false); findNodeByID(tree, sidebarNodeID) != nil || hiddenNode(tree, "spaces") || hiddenNode(tree, "agents") {
		t.Error("--no-sidebar after an install takes it out")
	}
}

func TestUninstallGivesTheLayoutsBack(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	for _, own := range []bool{false, true} {
		a := &fakeApp{shown: "main"}
		if own {
			a.shown = "mine"
		}
		useFakeApp(t, a)
		t.Setenv("HERDR_APP_HOME", a.home)
		if own {
			a.write(t, "mine", shippedMain)
		}
		backup := filepath.Join(a.home, "backup")
		name, base, _, err := placeInLayout(a.home, "", backup, true, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, mod := range []string{modName, sidebarMod} {
			if err := writeMod(a.home, mod, backup, false); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(a.home, "mods", mod, "main.js")); err != nil {
				t.Fatal(err)
			}
		}
		stamp, _ := json.Marshal(installStamp{Layout: name, Base: base})
		if err := os.WriteFile(filepath.Join(modDir(), modStamp), stamp, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := cmdHerdrUninstall(nil); err != nil {
			t.Fatal(err)
		}
		if own {
			if got := encodeTree(t, layoutTree(t, a.read(t, "mine"))); got != encodeTree(t, layoutTree(t, shippedMain)) {
				t.Errorf("a layout of one's own is as it was:\n%s", got)
			}
		} else if _, err := os.Stat(a.file("main-kitt")); err == nil || a.shown != "main" {
			t.Errorf("kitt's copy goes and the window shows main: %v, shows %s", err, a.shown)
		}
		for _, mod := range []string{modName, sidebarMod} {
			if _, err := os.Stat(filepath.Join(a.home, "mods", mod)); err == nil {
				t.Errorf("mods/%s is still there", mod)
			}
		}
	}
}
