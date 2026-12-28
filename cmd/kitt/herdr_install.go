package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	herdrapp "github.com/cephalofoil/kitt/herdr-app"
)

// kitt herdr install puts kitt into the herdr app (docs/principles.md 4 and 8):
//
//   - its two mods, written from this binary into <app home>/mods/kitt and
//     mods/kitt-sidebar;
//   - in the layout the app shows, three nodes of kitt's own and nothing else: a
//     kitt button beside the tab bar (its own block, the app's tab bar is not
//     copied), the dashboard, a hidden block beside the work area the button
//     swaps in, and kitt's sidebar list beside the app's two, which stay there
//     hidden (--no-sidebar leaves them as they are). A layout the app ships is read-only, so it is duplicated first
//     (layout.clone, as the app itself offers) and the window switches to the
//     copy; a layout of the person's own is changed in place, with a backup;
//   - ctrl-shift-j in keys.json, which opens the dashboard from anywhere.
//
// Without the layout nodes (--no-layout) the dashboard opens as a tab.
// kitt herdr uninstall takes all of it out again.

const (
	modName       = "kitt"
	sidebarMod    = "kitt-sidebar"
	modStamp      = ".kitt-install.json"
	toggleNodeID  = "kitt-toggle"
	boardNodeID   = "kitt"
	sidebarNodeID = "kitt-sidebar"
	tabRowNodeID  = "kitt-tab-row"
	kittKey       = "ctrl-shift-j"
	kittKeyAction = "mod.open:kitt"
	// toggleWidth is the kitt button's block: the wordmark, a count, the tab bar's padding.
	toggleWidth = 96
)

var shippedLayouts = []string{"main", "terminals", "win98"}

// appHome is the herdr app's folder.
func appHome() string {
	if dir := os.Getenv("HERDR_APP_HOME"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "herdr-app")
}

// installStamp is what kitt wrote, so it changes and removes only its own.
type installStamp struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	// Layout is the layout kitt put its nodes into; Base the one it was cloned
	// from when kitt made it (removed again on uninstall).
	Layout string `json:"layout,omitempty"`
	Base   string `json:"base,omitempty"`
	// Key is set when kitt added its key to keys.json.
	Key bool `json:"key,omitempty"`
	// NoSidebar is the person's --no-sidebar, kept for the installs after an
	// update; --sidebar takes it back.
	NoSidebar bool `json:"no_sidebar,omitempty"`
}

// ModState says whether the mod is there and the one this binary carries.
type ModState struct {
	Installed bool   `json:"installed"`
	Current   bool   `json:"current"`
	Version   string `json:"version"`
	Layout    string `json:"layout"`
	Detail    string `json:"detail"`
}

// modVersion is a hash of the mods' files in this binary.
func modVersion() string {
	h := sha256.New()
	_ = fs.WalkDir(herdrapp.Mods, "mods", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, _ := herdrapp.Mods.ReadFile(p)
		fmt.Fprintf(h, "%s\x00%d\x00", p, len(data))
		h.Write(data)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// modDir is the kitt mod's folder, which holds the stamp.
func modDir() string { return filepath.Join(appHome(), "mods", modName) }

func readStamp() (installStamp, bool) {
	var st installStamp
	data, err := os.ReadFile(filepath.Join(modDir(), modStamp))
	if err != nil || json.Unmarshal(data, &st) != nil {
		return st, false
	}
	return st, true
}

func modState() ModState {
	st, ok := readStamp()
	if !ok {
		if _, err := os.Stat(filepath.Join(modDir(), "main.js")); err == nil {
			return ModState{Installed: true, Detail: "an older kitt mod, copied by hand: kitt herdr install replaces it"}
		}
		return ModState{Detail: "not installed: kitt herdr install"}
	}
	ms := ModState{Installed: true, Version: st.Version, Layout: st.Layout, Current: st.Version == modVersion()}
	switch {
	case !ms.Current:
		ms.Detail = "installed, older than this kitt: kitt herdr install updates it"
	case st.Layout != "":
		ms.Detail = "installed, its button in the layout " + st.Layout
	default:
		ms.Detail = "installed, opened by " + kittKey + " or the palette (no layout button)"
	}
	return ms
}

func cmdHerdrInstall(args []string) error {
	_, opts := flags(args, "no-layout", "no-sidebar", "sidebar", "dry-run")
	if opts["sidebar"] != "" && opts["no-sidebar"] != "" {
		return fail("--sidebar or --no-sidebar, not both")
	}
	home := appHome()
	if _, err := os.Stat(home); err != nil {
		return fail("the herdr app's folder %s is not there: start the herdr app once first", home)
	}
	dry := opts["dry-run"] != ""
	say := func(format string, a ...any) { fmt.Printf(format+"\n", a...) }
	old, _ := readStamp()
	stamp := installStamp{Version: modVersion(), At: time.Now().UTC(), Layout: old.Layout, Base: old.Base, Key: old.Key,
		NoSidebar: opts["no-sidebar"] != "" || (old.NoSidebar && opts["sidebar"] == "")}
	backup := filepath.Join(home, ".kitt-backup", time.Now().Format("20060102-150405"))

	// 1. What an older kitt left: its own layout and its copy of the tab bar.
	moved, err := retireOldSetup(home, backup, dry)
	if err != nil {
		return err
	}
	for _, m := range moved {
		say("· %s", m)
	}

	// 2. The mods.
	for _, name := range herdrapp.Names {
		if err := writeMod(home, name, backup, dry); err != nil {
			return err
		}
		say("✓ mod  %s (%s)", filepath.Join(home, "mods", name), stamp.Version)
	}

	// 3. The layout.
	if opts["no-layout"] == "" {
		layout, base, note, err := placeInLayout(home, opts["layout"], backup, !stamp.NoSidebar, dry)
		if err != nil {
			return err
		}
		stamp.Layout, stamp.Base = layout, orText(base, stamp.Base)
		if layout != "" {
			say("✓ layout  %s: the kitt button beside the tab bar, the dashboard beside the work area", layout)
		}
		if note != "" {
			say("%s", note)
		}
		if opts["sidebar"] != "" && !dry && findSidebar(home, layout) {
			// The list's own way out hides it by a click, which the app keeps over the file.
			for _, c := range [][2]string{{"layout.show", sidebarNodeID}, {"layout.hide", "spaces"}, {"layout.hide", "agents"}} {
				_ = appDo(c[0], map[string]string{"id": c[1]})
			}
		}
	}

	// 4. The key.
	added, note, err := addKey(home, dry)
	if err != nil {
		return err
	}
	stamp.Key = stamp.Key || added
	say("%s", note)

	if dry {
		say("(dry run: nothing written)")
		return nil
	}
	data, _ := json.MarshalIndent(stamp, "", "  ")
	if err := os.WriteFile(filepath.Join(modDir(), modStamp), data, 0o644); err != nil {
		return err
	}
	for _, name := range herdrapp.Names {
		if out, err := exec.Command(tool("herdr-app"), "check", filepath.Join(home, "mods", name)).CombinedOutput(); err != nil {
			return fail("herdr-app check refused the mod %s: %s", name, strings.TrimSpace(string(out)))
		}
	}
	say("✓ herdr-app check passed")
	if pid := servePID(); pid == 0 {
		exe, _ := os.Executable()
		_ = exec.Command(exe, "serve", "--detach").Run()
	}
	say("open it with the kitt button, %s, or the palette (kitt: lanes)", kittKey)
	return nil
}

// writeMod replaces mods/<name> with the mod this binary carries. Files the app
// writes into a mod folder it loads (gpui-kit.d.ts, jsconfig.json, *.error) stay.
func writeMod(home, name, backup string, dry bool) error {
	dir := filepath.Join(home, "mods", name)
	if _, err := os.Stat(dir); err == nil && name == modName {
		if _, ok := readStamp(); !ok && !dry {
			// A kitt mod copied by hand before kitt installed it: kept aside.
			if err := copyDir(dir, filepath.Join(backup, "mods", modName)); err != nil {
				return err
			}
		}
	}
	want := map[string][]byte{}
	root := "mods/" + name
	err := fs.WalkDir(herdrapp.Mods, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := herdrapp.Mods.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, root+"/")
		if strings.HasPrefix(rel, "tests/") {
			return nil
		}
		want[rel] = data
		return nil
	})
	if err != nil {
		return err
	}
	// kitt.json: where the mod finds this kitt and its view, so it needs no PATH
	// (the app's PATH on Windows does not hold ~/.local/bin, say).
	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	conf, _ := json.MarshalIndent(map[string]string{"binary": exe, "ui": uiDir(), "view": uiFile("view.json")}, "", "  ")
	want["kitt.json"] = append(conf, []byte("\n")...)
	if dry {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	keep := func(rel string) bool {
		base := path.Base(rel)
		return base == "gpui-kit.d.ts" || base == "jsconfig.json" || strings.HasSuffix(base, ".error") || base == modStamp
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel := filepath.ToSlash(strings.TrimPrefix(p, dir+string(filepath.Separator)))
		if _, ok := want[rel]; !ok && !keep(rel) {
			_ = os.Remove(p)
		}
		return nil
	})
	// main.js last: every save reloads the mod, and it imports the others.
	names := make([]string, 0, len(want))
	for rel := range want {
		names = append(names, rel)
	}
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == "main.js") != (names[j] == "main.js") {
			return names[j] == "main.js"
		}
		return names[i] < names[j]
	})
	for _, rel := range names {
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if current, err := os.ReadFile(target); err == nil && bytes.Equal(current, want[rel]) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := writeAtomic(target, want[rel]); err != nil {
			return err
		}
	}
	return nil
}

// retireOldSetup moves what kitt installed by hand before: layouts/kitt.json
// (a clone of an old main) and mods/kitt-tabs (a clone of the old tab bar), and
// their key. A window that shows the old layout goes to main first.
func retireOldSetup(home, backup string, dry bool) ([]string, error) {
	var moved []string
	if shownLayout() == "kitt" && !dry {
		_ = appDo("layout.switch", map[string]string{"name": "main"})
		time.Sleep(500 * time.Millisecond)
		moved = append(moved, "the window shows main again (it showed kitt's old layout)")
	}
	for _, rel := range []string{filepath.Join("layouts", "kitt.json"), filepath.Join("mods", "kitt-tabs"), filepath.Join("layouts", ".state", "kitt.json")} {
		src := filepath.Join(home, rel)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if rel == filepath.Join("layouts", "kitt.json") && !isOldKittLayout(src) {
			continue
		}
		moved = append(moved, "kept aside: "+rel+" (kitt's old setup) → "+filepath.Join(backup, rel))
		if dry {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(backup, rel)), 0o755); err != nil {
			return nil, err
		}
		if err := os.Rename(src, filepath.Join(backup, rel)); err != nil {
			return nil, err
		}
	}
	if removed, err := editKeys(home, dry, func(keys map[string]map[string]any) bool {
		section, ok := keys["layout:kitt"]
		if !ok {
			return false
		}
		if action, _ := section[kittKey].(string); action != "kitt-tabs.toggle" || len(section) != 1 {
			return false
		}
		delete(keys, "layout:kitt")
		return true
	}); err != nil {
		return nil, err
	} else if removed {
		moved = append(moved, "keys.json: the old layout:kitt key is gone")
	}
	return moved, nil
}

func isOldKittLayout(file string) bool {
	data, err := os.ReadFile(file)
	return err == nil && bytes.Contains(data, []byte(`"kitt-tabs"`))
}

// appDo runs one of the app's commands in its window; tests swap it.
var appDo = func(command string, args map[string]string) error {
	data, _ := json.Marshal(args)
	if out, err := exec.Command(tool("herdr-app"), "do", command, string(data)).CombinedOutput(); err != nil {
		return fail("%s: %s", command, strings.TrimSpace(string(out)))
	}
	return nil
}

// appStatus is what the app says of its window; tests swap it.
var appStatus = func() (layout string, errs []string) {
	out, err := runTimeout("", 5*time.Second, tool("herdr-app"), "status")
	if err != nil {
		return "", nil
	}
	var st struct {
		Layout string            `json:"layout"`
		Errors []json.RawMessage `json:"errors"`
	}
	_ = json.Unmarshal([]byte(out), &st)
	for _, e := range st.Errors {
		errs = append(errs, string(e))
	}
	return st.Layout, errs
}

// shownLayout is the layout the app shows now, "" when it does not answer.
func shownLayout() string {
	layout, _ := appStatus()
	return layout
}

func appErrors() []string {
	_, errs := appStatus()
	return errs
}

func isShipped(home, name string) bool {
	if slices.Contains(shippedLayouts, name) {
		return true
	}
	data, err := os.ReadFile(filepath.Join(home, "installed.json"))
	return err == nil && bytes.Contains(data, []byte(`"layout:`+name+`"`))
}

// clonedFrom is the layout a layout was copied from ("" when none).
func clonedFrom(home, name string) string {
	var tree struct {
		From struct {
			Name string `json:"name"`
		} `json:"cloned_from"`
	}
	data, err := os.ReadFile(filepath.Join(home, "layouts", name+".json"))
	if err != nil || json.Unmarshal(data, &tree) != nil {
		return ""
	}
	return tree.From.Name
}

// staleClone says whether kitt's copy of a shipped layout is behind it: the
// copy without kitt's nodes is not the layout as the app ships it now, and
// the copy was made by another version of the app (one the same version
// made, then changed, is someone's own work and is left alone).
func staleClone(home, base, name string) (bool, string) {
	read := func(n string) (map[string]any, error) {
		var tree map[string]any
		data, err := os.ReadFile(filepath.Join(home, "layouts", n+".json"))
		if err == nil {
			err = json.Unmarshal(data, &tree)
		}
		return tree, err
	}
	clone, err := read(name)
	if err != nil {
		return false, ""
	}
	shipped, err := read(base)
	if err != nil {
		return false, ""
	}
	from, _ := clone["cloned_from"].(map[string]any)
	if from == nil || from["name"] != base {
		return false, ""
	}
	unpatchLayout(clone)
	delete(clone, "cloned_from")
	delete(shipped, "cloned_from")
	if sameJSON(clone, shipped) {
		return false, ""
	}
	made, _ := from["version"].(string)
	now := appVersion()
	if made == "" || now == "" || made == now {
		return false, ""
	}
	return true, fmt.Sprintf("the copy is from herdr-app %s, the app's %s has changed since (%s)", made, base, now)
}

// sameJSON compares two decoded JSON values, whatever their keys' order was.
func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// appVersion is the herdr app's version ("0.1.20"), "" when it does not say.
var appVersion = func() string {
	out, err := runTimeout("", 5*time.Second, tool("herdr-app"), "--version")
	if err != nil {
		return ""
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// placeInLayout puts kitt's nodes into the layout the window shows (or `want`):
// into a copy of it when the app ships it. sidebar: with kitt's list in the
// sidebar, else the app's own lists show. It answers the layout it changed, when
// it made that copy the one it copied, and what to say of the sidebar.
func placeInLayout(home, want, backup string, sidebar, dry bool) (string, string, string, error) {
	name := want
	if name == "" {
		name = shownLayout()
	}
	if name == "" {
		return "", "", "", fail("the herdr app does not answer (herdr-app status): start it, or pass --no-layout")
	}
	base := ""
	// The window may show kitt's copy already: its base is the layout it copied.
	if from := clonedFrom(home, name); !isShipped(home, name) && strings.HasSuffix(name, "-kitt") && from == strings.TrimSuffix(name, "-kitt") && isShipped(home, from) {
		name = from
	}
	// fresh is the app's layout as it ships it now, when kitt writes the copy itself.
	var fresh map[string]any
	if isShipped(home, name) {
		base = name
		name += "-kitt"
		file := filepath.Join(home, "layouts", name+".json")
		if stale, why := staleClone(home, base, name); stale {
			// The app's layout changed since kitt copied it (an update added a
			// panel, say): the new one is written over the copy. The copy is never
			// removed for it: the app refuses to clone to a name it has saved
			// choices for, and the person would be left without the layout.
			if dry {
				fmt.Printf("· would copy the layout %s again: %s\n", base, why)
				return name, base, "", nil
			}
			var err error
			if fresh, err = copyOfShipped(home, base); err != nil {
				return "", "", "", err
			}
			fmt.Printf("· %s is copied again from %s: %s (the old copy is in %s)\n", name, base, why, backup)
		} else if _, err := os.Stat(file); err != nil {
			if dry {
				fmt.Printf("· would duplicate the layout %s as %s (the app's own are read-only) and switch to it\n", base, name)
				return name, base, "", nil
			}
			if err := appDo("layout.clone", map[string]string{"name": base, "as": name}); err != nil {
				// Choices saved for a copy that is gone: the app does not clone to
				// its name, but takes the file back, choices and all.
				if fresh, _ = copyOfShipped(home, base); fresh == nil {
					return "", "", "", err
				}
			} else {
				for i := 0; i < 50; i++ {
					if _, err := os.Stat(file); err == nil {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
			}
			fmt.Printf("· duplicated the layout %s as %s (the app's own are read-only); the window shows it\n", base, name)
		}
	}
	file := filepath.Join(home, "layouts", name+".json")
	data, err := os.ReadFile(file)
	if err != nil && (fresh == nil || !os.IsNotExist(err)) {
		return "", "", "", fail("no layout %s: %v", name, err)
	}
	tree := fresh
	if tree == nil {
		if err := json.Unmarshal(data, &tree); err != nil {
			return "", "", "", fail("layouts/%s.json does not parse: %v", name, err)
		}
	}
	changed, err := patchLayout(tree)
	if err != nil {
		return "", "", "", fail("layouts/%s.json: %v", name, err)
	}
	moved, note := patchSidebar(tree, sidebar)
	if (!changed && !moved) || dry {
		if changed {
			fmt.Printf("· would add the kitt button and the dashboard to %s\n", name)
		}
		return name, base, note, nil
	}
	out, _ := json.MarshalIndent(tree, "", "  ")
	if data != nil {
		if err := os.MkdirAll(filepath.Join(backup, "layouts"), 0o755); err != nil {
			return "", "", "", err
		}
		if err := os.WriteFile(filepath.Join(backup, "layouts", name+".json"), data, 0o644); err != nil {
			return "", "", "", err
		}
	}
	if err := writeAtomic(file, append(out, '\n')); err != nil {
		return "", "", "", err
	}
	time.Sleep(layoutSettle)
	if errs := appErrors(); len(errs) > 0 && strings.Contains(strings.Join(errs, " "), name) {
		if data == nil {
			_ = os.Remove(file)
			return "", "", "", fail("the app refused the layout %s, which is removed again: %s", name, strings.Join(errs, "; "))
		}
		_ = writeAtomic(file, data)
		return "", "", "", fail("the app refused the changed layout %s, which is back as it was: %s", name, strings.Join(errs, "; "))
	}
	if shownLayout() != name {
		if err := appDo("layout.switch", map[string]string{"name": name}); err != nil {
			return "", "", "", err
		}
	}
	return name, base, note, nil
}

// layoutSettle is how long the app gets to read a changed layout; tests shorten it.
var layoutSettle = 1200 * time.Millisecond

// copyOfShipped is a layout as the app ships it now, marked as the app marks its
// own copies.
func copyOfShipped(home, base string) (map[string]any, error) {
	data, err := os.ReadFile(filepath.Join(home, "layouts", base+".json"))
	if err != nil {
		return nil, err
	}
	var tree map[string]any
	if err := json.Unmarshal(data, &tree); err != nil {
		return nil, fail("layouts/%s.json does not parse: %v", base, err)
	}
	tree["cloned_from"] = map[string]any{"name": base, "version": appVersion()}
	return tree, nil
}

// patchLayout adds kitt's nodes to a layout tree, once: the button beside the
// block that shows the tab bar, the dashboard after the block that shows the
// active tab. It reports whether it changed anything.
func patchLayout(tree map[string]any) (bool, error) {
	changed := false
	if node := findNodeByID(tree, toggleNodeID); node != nil {
		// An older install's button: the width this mod draws it in.
		if size, _ := node["size"].(map[string]any); size == nil || fmt.Sprint(size["px"]) != fmt.Sprint(toggleWidth) {
			node["size"] = map[string]any{"px": toggleWidth}
			changed = true
		}
		// An older install put it right of the tabs on a Mac: it goes left.
		if moveToggleLeft(tree) {
			changed = true
		}
	} else {
		parent, index := findParentOf(tree, func(n map[string]any) bool {
			mod := contentMod(n)
			return mod == "sheet-tabs" || mod == "tabs" || mod == "tabs-copy" || strings.HasSuffix(mod, "-tabs")
		})
		if parent == nil {
			return false, fail("it has no tab bar block to put the kitt button beside")
		}
		children := parent["children"].([]any)
		tabs := children[index].(map[string]any)
		toggle := map[string]any{"id": toggleNodeID, "type": "block", "content": map[string]any{"mod": modName, "props": map[string]any{"view": "toggle"}}, "size": map[string]any{"px": toggleWidth}}
		// Left of the tabs, on every system. On a Mac the traffic lights reach
		// over it only while the sidebar is folded; the button then makes room
		// for them itself.
		if parent["type"] == "row" {
			parent["children"] = slices.Insert(children, index, any(toggle))
		} else {
			row := map[string]any{"id": tabRowNodeID, "type": "row", "children": []any{toggle, tabs}}
			if size, ok := tabs["size"]; ok {
				row["size"] = size
				delete(tabs, "size")
			}
			children[index] = row
		}
		changed = true
	}
	if existing := findNodeByID(tree, boardNodeID); existing != nil {
		if contentMod(existing) != modName {
			return changed, fail("a node %q is there already and shows something else", boardNodeID)
		}
	} else {
		parent, index := findParentOf(tree, func(n map[string]any) bool {
			content, _ := n["content"].(map[string]any)
			return content != nil && content["tab"] == "active"
		})
		if parent == nil {
			return changed, fail("it has no block for the active tab to put the dashboard beside")
		}
		board := map[string]any{"id": boardNodeID, "type": "block", "content": map[string]any{"mod": modName, "props": map[string]any{"view": "board", "slot": true}}, "hidden": true}
		parent["children"] = slices.Insert(parent["children"].([]any), index+1, any(board))
		changed = true
	}
	return changed, nil
}

// patchSidebar puts kitt's list into the sidebar (on) or takes it out. The app's
// two lists stay in the layout, hidden beside it, with their sizes: taking kitt's
// node out and showing them again gives the sidebar back as it was. A sidebar that
// is not the app's own pair of lists is someone's own work and stays as it is. It
// reports whether it changed the tree, and what to tell the person.
func patchSidebar(tree map[string]any, on bool) (bool, string) {
	if findNodeByID(tree, sidebarNodeID) != nil {
		if on {
			return false, "✓ sidebar  pinned agents on top, the spaces with their agents under them"
		}
		return unpatchSidebar(tree), "✓ sidebar  the app's own lists (kitt herdr install --sidebar puts kitt's list there)"
	}
	if !on {
		return false, "· sidebar  the app's own lists stay (kitt herdr install --sidebar puts kitt's list there)"
	}
	parent, at := findParentOf(tree, func(n map[string]any) bool { return isAppList(n, "spaces") })
	var children []any
	if parent != nil {
		children = parent["children"].([]any)
	}
	if parent == nil || parent["type"] != "column" || len(children) != 2 || at != 0 {
		return false, "· sidebar  left as it is: it is not the app's own spaces and agents lists, one above the other"
	}
	spaces := children[0].(map[string]any)
	agents, _ := children[1].(map[string]any)
	if agents == nil || !isAppList(agents, "agents") || spaces["hidden"] == true || agents["hidden"] == true {
		return false, "· sidebar  left as it is: it is not the app's own spaces and agents lists, one above the other"
	}
	spaces["hidden"], agents["hidden"] = true, true
	parent["children"] = append(slices.Clone(children), map[string]any{"id": sidebarNodeID, "type": "block", "content": map[string]any{"mod": sidebarMod}})
	return true, "✓ sidebar  pinned agents on top, the spaces with their agents under them (--no-sidebar keeps the app's own lists)"
}

// unpatchSidebar takes kitt's list out and shows the app's two again.
func unpatchSidebar(tree map[string]any) bool {
	parent, at := findParentOf(tree, func(n map[string]any) bool { return n["id"] == sidebarNodeID && contentMod(n) == sidebarMod })
	if parent == nil {
		return false
	}
	children := slices.Delete(slices.Clone(parent["children"].([]any)), at, at+1)
	parent["children"] = children
	for _, c := range children {
		if n, _ := c.(map[string]any); n != nil && (isAppList(n, "spaces") || isAppList(n, "agents")) {
			delete(n, "hidden")
		}
	}
	return true
}

// isAppList is whether a node shows the app's own list of spaces or agents.
func isAppList(n map[string]any, part string) bool {
	content, _ := n["content"].(map[string]any)
	props, _ := content["props"].(map[string]any)
	return contentMod(n) == "sheet-side" && props["part"] == part
}

// findSidebar is whether a layout shows kitt's list.
func findSidebar(home, layout string) bool {
	var tree map[string]any
	data, err := os.ReadFile(filepath.Join(home, "layouts", layout+".json"))
	return err == nil && json.Unmarshal(data, &tree) == nil && findNodeByID(tree, sidebarNodeID) != nil
}

// moveToggleLeft puts the button before the tab bar block it stands beside,
// when it stands after it. It reports whether it moved it.
func moveToggleLeft(tree map[string]any) bool {
	parent, at := findParentOf(tree, func(n map[string]any) bool { return n["id"] == toggleNodeID })
	if parent == nil {
		return false
	}
	children := parent["children"].([]any)
	for i := 0; i < at; i++ {
		if child, _ := children[i].(map[string]any); child != nil && child["id"] != toggleNodeID {
			toggle := children[at]
			children = slices.Delete(children, at, at+1)
			parent["children"] = slices.Insert(children, i, toggle)
			return true
		}
	}
	return false
}

// unpatchLayout takes kitt's nodes out of a layout tree again.
func unpatchLayout(tree map[string]any) bool {
	changed := unpatchSidebar(tree)
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		children, _ := n["children"].([]any)
		var kept []any
		for _, c := range children {
			child, _ := c.(map[string]any)
			switch {
			case child == nil:
				kept = append(kept, c)
			case child["id"] == toggleNodeID || (child["id"] == boardNodeID && contentMod(child) == modName):
				changed = true
			case child["id"] == tabRowNodeID:
				// The row kitt wrapped the tab bar in: the tab bar goes back, with its size.
				changed = true
				for _, inner := range child["children"].([]any) {
					node, _ := inner.(map[string]any)
					if node == nil || node["id"] == toggleNodeID {
						continue
					}
					if size, ok := child["size"]; ok {
						node["size"] = size
					}
					walk(node)
					kept = append(kept, node)
				}
			default:
				walk(child)
				kept = append(kept, child)
			}
		}
		if children != nil {
			if kept == nil {
				kept = []any{}
			}
			n["children"] = kept
		}
	}
	walk(tree)
	return changed
}

func contentMod(n map[string]any) string {
	content, _ := n["content"].(map[string]any)
	if content == nil {
		return ""
	}
	mod, _ := content["mod"].(string)
	return mod
}

func findNodeByID(n map[string]any, id string) map[string]any {
	if n["id"] == id {
		return n
	}
	children, _ := n["children"].([]any)
	for _, c := range children {
		if child, ok := c.(map[string]any); ok {
			if found := findNodeByID(child, id); found != nil {
				return found
			}
		}
	}
	return nil
}

func findParentOf(n map[string]any, match func(map[string]any) bool) (map[string]any, int) {
	children, _ := n["children"].([]any)
	for i, c := range children {
		child, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if match(child) {
			return n, i
		}
		if parent, at := findParentOf(child, match); parent != nil {
			return parent, at
		}
	}
	return nil, -1
}

// editKeys changes keys.json through fn, which says whether it changed
// anything; the file is only written then.
func editKeys(home string, dry bool, fn func(map[string]map[string]any) bool) (bool, error) {
	file := filepath.Join(home, "keys.json")
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		data = []byte("{}")
	} else if err != nil {
		return false, err
	}
	var keys map[string]map[string]any
	if err := json.Unmarshal(data, &keys); err != nil {
		return false, fail("keys.json does not parse: %v", err)
	}
	if keys == nil {
		keys = map[string]map[string]any{}
	}
	if !fn(keys) {
		return false, nil
	}
	if dry {
		return true, nil
	}
	out, _ := json.MarshalIndent(keys, "", "  ")
	return true, writeAtomic(file, append(out, '\n'))
}

// addKey binds ctrl-shift-j to the dashboard, unless the key does something else already.
func addKey(home string, dry bool) (bool, string, error) {
	note := ""
	added, err := editKeys(home, dry, func(keys map[string]map[string]any) bool {
		global := keys["global"]
		if global == nil {
			global = map[string]any{}
			keys["global"] = global
		}
		switch current, _ := global[kittKey].(string); {
		case current == kittKeyAction:
			note = "✓ key  " + kittKey + " opens the dashboard"
			return false
		case current != "":
			note = fmt.Sprintf("· key  %s does %q already: left as it is; the kitt button and the palette open the dashboard", kittKey, current)
			return false
		}
		global[kittKey] = kittKeyAction
		note = "✓ key  " + kittKey + " opens the dashboard (keys.json)"
		return true
	})
	return added, note, err
}

func cmdHerdrUninstall(args []string) error {
	home := appHome()
	st, _ := readStamp()
	// The layouts kitt put nodes into lose them; a copy kitt made goes, the window back on what it copied.
	entries, _ := os.ReadDir(filepath.Join(home, "layouts"))
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".json")
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || isShipped(home, name) {
			continue
		}
		file := filepath.Join(home, "layouts", e.Name())
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var tree map[string]any
		if json.Unmarshal(data, &tree) != nil || !unpatchLayout(tree) {
			continue
		}
		if name == st.Layout && st.Base != "" {
			if shownLayout() == name {
				_ = appDo("layout.switch", map[string]string{"name": st.Base})
				time.Sleep(layoutSettle)
			}
			_ = os.Remove(file)
			fmt.Printf("✓ layout %s removed (kitt made it from %s); the window shows %s\n", name, st.Base, st.Base)
			continue
		}
		out, _ := json.MarshalIndent(tree, "", "  ")
		if err := writeAtomic(file, append(out, '\n')); err != nil {
			return err
		}
		fmt.Printf("✓ layout %s: the kitt button, the dashboard and the sidebar list are out\n", name)
	}
	if st.Key {
		if removed, err := editKeys(home, false, func(keys map[string]map[string]any) bool {
			if global := keys["global"]; global != nil && global[kittKey] == kittKeyAction {
				delete(global, kittKey)
				return true
			}
			return false
		}); err != nil {
			return err
		} else if removed {
			fmt.Println("✓ key " + kittKey + " is free again")
		}
	}
	if pid := servePID(); pid > 0 {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	}
	for _, name := range herdrapp.Names {
		dir := filepath.Join(home, "mods", name)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		time.Sleep(500 * time.Millisecond)
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		fmt.Printf("✓ mod %s removed\n", name)
	}
	return nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
