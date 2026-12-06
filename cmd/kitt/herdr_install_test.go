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
    { "id": "side", "type": "column", "size": { "px": 260 }, "children": [ { "id": "side-block", "type": "block", "content": { "mod": "sheet-side" } } ] },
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
