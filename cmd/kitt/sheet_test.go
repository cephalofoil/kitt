package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func goodSpec() SheetSpec {
	return SheetSpec{
		Issue: "ENG-12", Title: "Dismiss on the Undo bar", Verdict: "pass",
		Summary: "The Undo bar has a Dismiss.", Subject: "runner-a", Journey: "undo",
		Before: "main 5919fc9c", After: "feat/dismiss 98699ddc",
		Panels: []SheetPanel{
			{
				Layout: "compare", Title: "Plan, right after a move",
				Before:  &SheetShot{Src: "shots/before.png", Marks: []SheetMark{{Kind: "box", X: 10, Y: 20, W: 30, H: 40, N: 1}}},
				After:   &SheetShot{Src: "shots/after.png", Marks: []SheetMark{{Kind: "circle", X: 10, Y: 20, W: 30, H: 40, N: 1}}},
				Changes: []string{"A Dismiss sits after Undo."},
			},
			{
				Layout: "sequence", Title: "Dismiss keeps the edit",
				Shots: []SheetShot{{Src: "shots/a.png"}, {Src: "shots/wide.png", Marks: []SheetMark{
					{Kind: "highlight", X: 0, Y: 0, W: 10, H: 10, N: 1},
					{Kind: "path", Points: [][]float64{{0, 0}, {5, 5}, {9, 2}}, Tone: "warning"},
					{Kind: "note", X: 4, Y: 4, Text: "44 pt target", Tone: "danger"},
					{Kind: "redact", X: 1, Y: 1, W: 2, H: 2},
					{Kind: "arrow", From: []float64{0, 0}, To: []float64{8, 8}},
				}}},
				Notes: []string{"The move is kept."},
			},
		},
		Checks: []SheetCheck{{AC: "AC1", Result: "proven", Note: "Undo still restores <the> edit."}},
	}
}

func goodShots() map[string]sheetFile {
	phone := sheetFile{URL: "file:///p.png", Width: 1080, Height: 2400}
	return map[string]sheetFile{
		"shots/before.png": phone, "shots/after.png": phone, "shots/a.png": phone,
		"shots/wide.png": {URL: "file:///w.png", Width: 2880, Height: 1800},
	}
}

func TestSheetSpecValid(t *testing.T) {
	if errs := goodSpec().validate(nil, ""); len(errs) > 0 {
		t.Fatalf("a complete spec has errors: %v", errs)
	}
}

func TestSheetSpecNamesEveryBadField(t *testing.T) {
	s := goodSpec()
	s.Verdict = "ok"
	s.Summary = " "
	s.After = ""
	s.Panels[0].Layout = "grid"
	s.Panels[1].Shots[0].Src = ""
	s.Checks[0].Result = "maybe"
	errs := strings.Join(s.validate(nil, ""), "\n")
	for _, want := range []string{
		"verdict: one of pass, partial, fail",
		"summary: a non-empty string",
		"after: a non-empty string",
		"panels[0].layout: one of compare, feature, sequence",
		"panels[1].shots[0].src: a non-empty string",
		"checks[0].result: one of proven, not proven, not visible",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("missing %q in:\n%s", want, errs)
		}
	}
}

func TestSheetMarks(t *testing.T) {
	cases := []struct {
		name string
		mark SheetMark
		want string
	}{
		{"numbered past the list", SheetMark{Kind: "box", X: 1, Y: 1, W: 1, H: 1, N: 2}, "mark 2 has no item 2 in notes"},
		{"an arrow needs two points", SheetMark{Kind: "arrow", From: []float64{1}}, ".from: [x, y]"},
		{"a path needs two points", SheetMark{Kind: "path", Points: [][]float64{{1, 1}}}, ".points: two points or more"},
		{"a note needs text", SheetMark{Kind: "note", X: 1, Y: 1}, ".text: a non-empty string"},
		{"a box has a size", SheetMark{Kind: "box", X: 1, Y: 1}, "w and h above 0"},
		{"a redact has no number", SheetMark{Kind: "redact", X: 1, Y: 1, W: 1, H: 1, N: 1}, "a redact hides something"},
		{"a tone kitt knows", SheetMark{Kind: "box", X: 1, Y: 1, W: 1, H: 1, Tone: "lime"}, ".tone: one of accent, ink, warning, danger"},
		{"a kind kitt knows", SheetMark{Kind: "star"}, ".kind: one of box, circle, arrow, highlight, path, note, redact"},
	}
	for _, c := range cases {
		s := goodSpec()
		s.Panels[1].Shots[0].Marks = []SheetMark{c.mark}
		if errs := strings.Join(s.validate(nil, ""), "\n"); !strings.Contains(errs, c.want) {
			t.Errorf("%s: want %q in %q", c.name, c.want, errs)
		}
	}
}

func TestSheetSpecRefusesUnknownFields(t *testing.T) {
	_, err := parseSheetSpec([]byte(`{"issue":"ENG-1","panles":[]}`))
	if err == nil || !strings.Contains(err.Error(), "panles") {
		t.Fatalf("a misspelt field passes: %v", err)
	}
}

func TestSheetIssueFollowsTracker(t *testing.T) {
	linear := RepoConfig{Tracker: TrackerCfg{Kind: "linear", Team: "STG"}}
	p, hint := issuePattern(linear)
	if !p.MatchString("STG-123") || p.MatchString("ENG-123") || hint != "a Linear id like STG-123" {
		t.Errorf("linear pattern %v %q", p, hint)
	}
	gh, _ := issuePattern(RepoConfig{Tracker: TrackerCfg{Kind: "github"}})
	if !gh.MatchString("#412") || !gh.MatchString("412") || gh.MatchString("STG-1") {
		t.Errorf("github pattern %v", gh)
	}
	if p, _ := issuePattern(RepoConfig{}); p != nil {
		t.Errorf("no repo: any id, got %v", p)
	}
	s := goodSpec()
	if errs := s.validate(nil, ""); len(errs) != 0 {
		t.Errorf("no pattern still checks: %v", errs)
	}
	lp, lh := issuePattern(linear)
	if errs := s.validate(lp, lh); len(errs) != 1 || errs[0] != "issue: a Linear id like STG-123" {
		t.Errorf("ENG-12 on an STG repo: %v", errs)
	}
}

func TestSheetVersions(t *testing.T) {
	s := goodSpec()
	if s.version() != 1 {
		t.Fatal("no history is v1")
	}
	s.History = []SheetRevision{{Date: "2026-11-30", After: s.After, Verdict: s.Verdict, Note: "First proof"}}
	if errs := strings.Join(s.validate(nil, ""), "\n"); !strings.Contains(errs, "at least two entries") {
		t.Errorf("one history entry passes: %s", errs)
	}

	next, changed := advanceSheet(goodSpec(), "feat/dismiss abcdef12", "fail", "2026-12-06", "2026-12-01")
	if !changed || next.version() != 2 || next.After != "feat/dismiss abcdef12" || next.Verdict != "fail" {
		t.Fatalf("advance: %+v", next)
	}
	if next.History[0] != (SheetRevision{Date: "2026-12-01", After: "feat/dismiss 98699ddc", Verdict: "pass", Note: "First proof"}) {
		t.Errorf("v1 kept as %+v", next.History[0])
	}
	if next.Summary != "" || next.Checks[0] != (SheetCheck{AC: "AC1"}) {
		t.Fatal("new revision inherited claims", next)
	}
	if _, changed := advanceSheet(next, next.After, "pass", "2026-12-07", ""); changed {
		t.Error("the same commit twice made a version")
	}
	if got := sheetOut("/x/proof.json", next, false); got != filepath.Join("/x", "ENG-12-v2.png") {
		t.Errorf("v2 goes to %s", got)
	}
	gh := goodSpec()
	gh.Issue = "#412"
	if got := sheetOut("/x/proof.json", gh, true); got != filepath.Join("/x", "412-v1.grid.png") {
		t.Errorf("a grid render goes to %s", got)
	}
}

func TestSheetHistoryTable(t *testing.T) {
	var hist []SheetRevision
	for i := 0; i < 5; i++ {
		hist = append(hist, SheetRevision{Date: "2026-12-0" + string(rune('1'+i)), After: "b", Verdict: "pass", Note: "n"})
	}
	html := historyHTML(hist)
	if strings.Count(html, "<tr") != 3 || !strings.Contains(html, ">v5<") || strings.Contains(html, ">v2<") {
		t.Errorf("the last three versions: %s", html)
	}
	if !strings.Contains(html, "v1 to v2 are in proof.json.") {
		t.Errorf("says where the rest are: %s", html)
	}
}

func TestSheetSizes(t *testing.T) {
	if w, h := displaySize(1080, 2400); h != sheetShotH || w != 342 {
		t.Errorf("phone %dx%d", w, h)
	}
	if w, h := displaySize(2880, 1800); w != sheetShotMaxW || h != 450 {
		t.Errorf("wide %dx%d", w, h)
	}
	in := sheetInput{Spec: goodSpec(), Shots: goodShots()}
	// the sequence: 342 + 56 + 720, plus the margins
	if got := in.sheetWidth(); got != max(sheetMinWidth, 342+sheetStepGap+720+2*sheetMargin) {
		t.Errorf("width %d", got)
	}
}

func TestSheetHTML(t *testing.T) {
	look, err := sheetLook(RepoConfig{}, "")
	if err != nil {
		t.Fatal(err)
	}
	html := sheetHTML(sheetInput{Spec: goodSpec(), Shots: goodShots(), Look: look})
	figs := strings.Split(html, "<figure")
	before, after := figs[1], figs[2]
	if !strings.Contains(before, `stroke="var(--ink)" stroke-dasharray="10 7"`) || strings.Contains(before, "var(--accent)") {
		t.Errorf("a before mark is dashed ink: %s", before)
	}
	if !strings.Contains(after, `stroke="var(--accent)" class="line"`) || strings.Contains(after, "stroke-dasharray") {
		t.Errorf("an after mark is accent: %s", after)
	}
	// The badge sits at the mark's corner, in percent of the shot.
	if !strings.Contains(after, `left:0.926%;top:0.833%`) {
		t.Errorf("badge position: %s", after)
	}
	wide := figs[4]
	for _, want := range []string{`class="marker"`, `<polyline points="0,0 5,5 9,2"`, `stroke="var(--warning)"`,
		`class="shot-note note-danger"`, `>44 pt target<`, `class="redact"`, `<polygon`} {
		if !strings.Contains(wide, want) {
			t.Errorf("wide shot lacks %s", want)
		}
	}
	if strings.Index(wide, `class="redact"`) > strings.Index(wide, `class="marker"`) {
		t.Error("a redaction is drawn after other marks and could hide them")
	}
	for _, want := range []string{"<dt>Subject</dt><dd>runner-a</dd>", "<dt>Journey</dt><dd>undo</dd>",
		"Undo still restores &lt;the&gt; edit.", "<h3>What changed</h3>", "made with kitt", `class="logo"`, "--accent:#4c8dff"} {
		if !strings.Contains(html, want) {
			t.Errorf("the sheet lacks %s", want)
		}
	}
	if strings.Contains(html, `class="grid-label`) {
		t.Error("a grid without --grid")
	}
	grid := sheetHTML(sheetInput{Spec: goodSpec(), Shots: goodShots(), Look: look, Grid: true})
	if !strings.Contains(grid, `class="grid-label grid-y" style="top:`) || !strings.Contains(grid, ">200<") {
		t.Error("--grid draws no labelled grid")
	}

	old := goodSpec()
	old.Subject, old.Athlete = "", "marathon-lifter"
	if html := sheetHTML(sheetInput{Spec: old, Shots: goodShots(), Look: look}); !strings.Contains(html, "<dt>Athlete</dt><dd>marathon-lifter</dd>") {
		t.Error("a spec with athlete keeps its label")
	}
}

func decodeToml(t *testing.T, text string) (RepoConfig, toml.MetaData) {
	t.Helper()
	var cfg RepoConfig
	meta, err := toml.Decode(text, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, meta
}

func TestSheetLook(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "tokens"), 0o755)
	os.WriteFile(filepath.Join(root, "tokens/colors.json"), []byte(`{"dark":{"background":"#0a0b0a"},"semantic":{"accent":"#c8f560","name":"lime"}}`), 0o644)
	os.WriteFile(filepath.Join(root, "Sans.otf"), []byte("x"), 0o644)

	cfg, meta := decodeToml(t, `
[proof.sheet]
subject = "Athlete"
footer = "Proof for {issue}, v{version}"
logo = false
tokens = "tokens/colors.json"
[proof.sheet.colors]
canvas = "dark.background"
accent = "semantic.accent"
danger = "#ff0000"
[proof.sheet.fonts]
regular = "Sans.otf"
`)
	if err := checkSheet(cfg.Proof.Sheet, meta); err != nil {
		t.Fatal(err)
	}
	look, err := sheetLook(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	if look.Colors["canvas"] != "#0a0b0a" || look.Colors["accent"] != "#c8f560" || look.Colors["danger"] != "#ff0000" || look.Colors["ink"] != sheetThemes["dark"]["ink"] {
		t.Errorf("colors %v", look.Colors)
	}
	if look.Colors["pass"] != "#c8f560" {
		t.Errorf("pass left out is %q, not the accent", look.Colors["pass"])
	}
	cfg.Proof.Sheet.Colors["pass"] = "#e8ecf3"
	if own, _ := sheetLook(cfg, root); own.Colors["pass"] != "#e8ecf3" || own.Colors["accent"] != "#c8f560" {
		t.Errorf("pass set: %v", own.Colors)
	}
	if look.Subject != "Athlete" || look.Logo || !strings.HasPrefix(look.Fonts.Regular, "file://") || look.Fonts.Bold != "" {
		t.Errorf("look %+v", look)
	}
	if got := look.footerText(goodSpec()); got != "Proof for ENG-12, v1" {
		t.Errorf("footer %q", got)
	}

	for _, bad := range []struct{ toml, want string }{
		{"[proof.sheet]\ncolour = \"x\"", "[proof.sheet] has a key kitt does not know: proof.sheet.colour"},
		{"[proof.sheet]\ntheme = \"neon\"", `theme "neon" is not known`},
		{"[proof.sheet.colors]\nlime = \"#fff\"", "lime is not a sheet color"},
	} {
		c, m := decodeToml(t, bad.toml)
		if err := checkSheet(c.Proof.Sheet, m); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%q: %v", bad.toml, err)
		}
	}
	for _, bad := range []struct{ toml, want string }{
		{"[proof.sheet.colors]\naccent = \"semantic.accent\"", "a hex color, or a path into `tokens`"},
		{"[proof.sheet]\ntokens = \"tokens/colors.json\"\n[proof.sheet.colors]\naccent = \"semantic.nope\"", `has no "semantic.nope"`},
		{"[proof.sheet]\ntokens = \"tokens/colors.json\"\n[proof.sheet.colors]\naccent = \"semantic.name\"", `is "lime", not a color`},
		{"[proof.sheet.colors]\naccent = \"red;}body{display:none\"", "a hex color"},
		{"[proof.sheet.fonts]\nbold = \"Missing.otf\"", "bold: no file"},
	} {
		c, _ := decodeToml(t, bad.toml)
		if _, err := sheetLook(c, root); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%q: %v", bad.toml, err)
		}
	}

	light, _ := decodeToml(t, "[proof.sheet]\ntheme = \"light\"")
	if look, _ := sheetLook(light, root); look.Colors["canvas"] != sheetThemes["light"]["canvas"] {
		t.Error("theme light")
	}
}

func paint(img *image.RGBA, x0, y0, x1, y1 int, c color.Color) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.Set(x, y, c)
		}
	}
}

func TestDiffMarks(t *testing.T) {
	const W, H = 540, 1200
	before := image.NewRGBA(image.Rect(0, 0, W, H))
	paint(before, 0, 0, W, H, color.Black)
	after := image.NewRGBA(image.Rect(0, 0, W, H))
	copy(after.Pix, before.Pix)

	if marks := diffMarks(before, after, 0); len(marks) != 0 {
		t.Fatalf("the same shot differs: %v", marks)
	}
	paint(after, 400, 900, 480, 960, color.White) // the new button
	paint(after, 40, 300, 200, 330, color.White)  // a changed label
	paint(after, 10, 10, 200, 40, color.White)    // the status bar's clock
	marks := diffMarks(before, after, statusBand(W, H))
	if len(marks) != 2 {
		t.Fatalf("two regions, got %v", marks)
	}
	inside := func(m SheetMark, x0, y0, x1, y1 float64) bool {
		return m.X <= x0 && m.Y <= y0 && m.X+m.W >= x1 && m.Y+m.H >= y1 && m.W < (x1-x0)+60 && m.H < (y1-y0)+60
	}
	if !inside(marks[0], 40, 300, 200, 330) || marks[0].N != 1 {
		t.Errorf("first, top to bottom: the label %+v", marks[0])
	}
	if !inside(marks[1], 400, 900, 480, 960) || marks[1].N != 2 {
		t.Errorf("second: the button %+v", marks[1])
	}
	if all := diffMarks(before, after, 0); len(all) != 3 {
		t.Errorf("--all keeps the status bar: %v", all)
	}
	if statusBand(1920, 1080) != 0 {
		t.Error("a wide shot has no status bar")
	}
}

func TestSheetMarksCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, img image.Image) string {
		var b bytes.Buffer
		png.Encode(&b, img)
		path := filepath.Join(dir, name)
		os.WriteFile(path, b.Bytes(), 0o644)
		return path
	}
	a := image.NewRGBA(image.Rect(0, 0, 200, 200))
	b := image.NewRGBA(image.Rect(0, 0, 200, 200))
	paint(b, 50, 50, 100, 100, color.White)
	var out bytes.Buffer
	if err := sheetMarks(&out, []string{write("a.png", a), write("b.png", b), "--json"}); err != nil {
		t.Fatal(err)
	}
	var marks []SheetMark
	if err := json.Unmarshal(out.Bytes(), &marks); err != nil || len(marks) != 1 || marks[0].Kind != "box" || marks[0].N != 1 {
		t.Fatalf("%s: %v", out.String(), err)
	}
	small := image.NewRGBA(image.Rect(0, 0, 100, 100))
	if err := sheetMarks(&out, []string{write("a.png", a), write("s.png", small)}); err == nil || !strings.Contains(err.Error(), "differ in size") {
		t.Errorf("sizes: %v", err)
	}
}

func TestSetSpecComment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proof.json")
	data, _ := json.MarshalIndent(goodSpec(), "", "    ")
	os.WriteFile(path, data, 0o644)
	if err := setSpecComment(path, "c-1"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if !strings.HasSuffix(string(got), "\"comment\": \"c-1\"\n}") || !strings.Contains(string(got), "\n    \"issue\": \"ENG-12\"") {
		t.Errorf("added at the end, the rest as it was:\n%s", got)
	}
	if err := setSpecComment(path, "c-2"); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(path)
	if strings.Count(string(got), `"comment"`) != 1 || !strings.Contains(string(got), `"comment": "c-2"`) {
		t.Errorf("replaced in place:\n%s", got)
	}
}

// editorTracker is a fake tracker that keeps comments and hosts images.
type editorTracker struct {
	fakeTracker
	posted, edited, deleted []string
	thread                  []trackerComment
	editErr                 error
	uploads                 int
	listsPosted             bool // the tracker lists the comment it was given
}

func (e *editorTracker) postComment(issue, body string) (string, error) {
	e.posted = append(e.posted, issue+": "+body)
	return "new-1", nil
}
func (e *editorTracker) editComment(id, body string) error {
	if e.editErr != nil {
		return e.editErr
	}
	e.edited = append(e.edited, id+": "+body)
	return nil
}
func (e *editorTracker) deleteComment(id string) error {
	e.deleted = append(e.deleted, id)
	return nil
}
func (e *editorTracker) comments(string) ([]trackerComment, error) {
	if !e.listsPosted {
		return e.thread, nil
	}
	return append([]trackerComment{{ID: "new-1", Body: "**Proof sheet**", Mine: true}}, e.thread...), nil
}
func (e *editorTracker) upload(name string, data []byte, contentType string) (string, error) {
	e.uploads++
	return "https://uploads/" + name, nil
}

// sheetFolder writes a spec and a PNG of it, newer than the spec, so post draws nothing.
func sheetFolder(t *testing.T, spec SheetSpec) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "proof.json")
	if err := writeSheetSpec(path, spec); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(sheetOut(path, spec, false), []byte("png"), 0o644)
	return dir
}

func TestSheetPost(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	ed := &editorTracker{listsPosted: true, thread: []trackerComment{
		{ID: "old-proof", Body: "**Proof pass: undo**\n\n3 shots", Mine: true},
		{ID: "someone", Body: "**Proof** by a person", Mine: false},
		{ID: "chat", Body: "looks good", Mine: true},
	}}
	old := trackerFor
	trackerFor = func(RepoConfig, string) (tracker, error) { return ed, nil }
	t.Cleanup(func() { trackerFor = old })

	dir := sheetFolder(t, goodSpec())
	var out bytes.Buffer
	if err := sheetPost(&out, []string{dir}); err != nil {
		t.Fatal(err)
	}
	if len(ed.posted) != 1 || ed.uploads != 1 {
		t.Fatalf("one comment with the sheet: %v", ed.posted)
	}
	body := ed.posted[0]
	for _, want := range []string{"ENG-12: **Proof sheet v1: Pass**", "Journey `undo`, subject runner-a, on feat/dismiss 98699ddc.",
		"![ENG-12 proof v1](https://uploads/ENG-12-v1.png)", "- AC1: proven. Undo still restores <the> edit."} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Join(ed.deleted, ",") != "old-proof" {
		t.Errorf("only kitt's older proof comment goes: %v", ed.deleted)
	}
	spec, _ := os.ReadFile(filepath.Join(dir, "proof.json"))
	if !strings.Contains(string(spec), `"comment": "new-1"`) {
		t.Errorf("the comment id is kept: %s", spec)
	}

	// The next version edits the same comment.
	ed.posted, ed.deleted = nil, nil
	os.WriteFile(sheetOut(filepath.Join(dir, "proof.json"), goodSpec(), false), []byte("png"), 0o644)
	if err := sheetPost(&out, []string{dir}); err != nil {
		t.Fatal(err)
	}
	if len(ed.posted) != 0 || len(ed.edited) != 1 || !strings.HasPrefix(ed.edited[0], "new-1: ") {
		t.Errorf("edited in place: posted %v edited %v", ed.posted, ed.edited)
	}

	// A comment deleted by hand: a new one, and its id.
	ed.editErr = fail("Entity not found")
	if err := sheetPost(&out, []string{dir}); err != nil {
		t.Fatal(err)
	}
	if len(ed.posted) != 1 {
		t.Errorf("a lost comment is posted again: %v", ed.posted)
	}

	// Recorded as posted; an edit of the spec after that shows as changed.
	spec2 := filepath.Join(dir, "proof.json")
	if state, v := sheetPostState(spec2); state != "posted" || v != 1 {
		t.Errorf("after a post: %s v%d", state, v)
	}
	if err := sheetStatus(&out, []string{"--check", dir}); err != nil {
		t.Errorf("a posted sheet passes the check: %v", err)
	}
	data, _ := os.ReadFile(spec2)
	os.WriteFile(spec2, []byte(strings.Replace(string(data), "Undo", "Redo", 1)), 0o644)
	if err := sheetStatus(&out, []string{"--check", dir}); err == nil || !strings.Contains(err.Error(), "changed since it was posted") {
		t.Errorf("an edited sheet fails the check: %v", err)
	}

	// A comment the tracker does not list was not posted: nothing is recorded.
	lostDir := sheetFolder(t, goodSpec())
	ed.listsPosted = false
	if err := sheetPost(&out, []string{lostDir}); err == nil || !strings.Contains(err.Error(), "not on ENG-12") {
		t.Errorf("an unlisted comment is a failure: %v", err)
	}
	if state, _ := sheetPostState(filepath.Join(lostDir, "proof.json")); state != "unposted" {
		t.Errorf("not recorded: %s", state)
	}
	ed.listsPosted = true

	hosted := sheetFolder(t, goodSpec())
	os.WriteFile(filepath.Join(hosted, ".hosted"), nil, 0o644)
	if err := sheetPost(&out, []string{hosted}); err == nil || !strings.Contains(err.Error(), "hosted database") {
		t.Errorf("a hosted sheet is posted: %v", err)
	}
}

func TestSheetCommentWithoutImageHost(t *testing.T) {
	look, _ := sheetLook(RepoConfig{}, "")
	body := sheetComment(goodSpec(), look, "", "/home/me/ENG-12-v1.png")
	if !strings.Contains(body, "The sheet stays on the machine that made it: /home/me/ENG-12-v1.png") || strings.Contains(body, "![") {
		t.Errorf("%s", body)
	}
}

func TestCapture(t *testing.T) {
	var calls [][]string
	old := chromeRun
	chromeRun = func(args []string) (string, error) {
		calls = append(calls, args)
		for _, a := range args {
			if strings.HasPrefix(a, "--screenshot=") {
				os.WriteFile(strings.TrimPrefix(a, "--screenshot="), []byte("png"), 0o644)
				return "", nil
			}
		}
		return `<body data-h="1234">`, nil
	}
	t.Cleanup(func() { chromeRun = old })
	out := filepath.Join(t.TempDir(), "s.png")
	w, h, err := capture(`<style>body{width:1400px}</style>`+measure, out)
	if err != nil || w != 1400 || h != 1234 {
		t.Fatalf("%d %d %v", w, h, err)
	}
	if calls[0][0] != "--window-size=1400,2000" || calls[1][0] != "--window-size=1400,1234" {
		t.Errorf("measured, then shot at its height: %v", calls)
	}
	if !exists(out + ".html") {
		t.Error("the page is kept beside the PNG")
	}
}

func TestMarksInside(t *testing.T) {
	s := goodSpec()
	s.Panels[0].After.Marks = []SheetMark{{Kind: "box", X: 1000, Y: 2300, W: 200, H: 200}}
	errs := checkMarksInside(s, goodShots())
	if len(errs) != 1 || !strings.Contains(errs[0], "panels[0].after.marks[0]: outside the shot, which is 1080 x 2400 px") {
		t.Errorf("%v", errs)
	}
}

func TestShotCaption(t *testing.T) {
	if got := shotCaption("v2-04-plan-moved.png"); got != "plan moved" {
		t.Errorf("%q", got)
	}
}

func TestCopyProofShots(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(from, "02-b.png"), []byte("b"), 0o644)
	os.WriteFile(filepath.Join(from, "01-a.png"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(from, "index.html"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(to, "v2-01-a.png"), []byte("kept"), 0o644)
	got, err := copyProofShots(from, to, 2)
	if err != nil || strings.Join(got, ",") != "v2-01-a.png,v2-02-b.png" {
		t.Fatalf("%v %v", got, err)
	}
	if data, _ := os.ReadFile(filepath.Join(to, "v2-01-a.png")); string(data) != "kept" {
		t.Error("a shot was copied over one already there")
	}
}

func TestPrune(t *testing.T) {
	linear := RepoConfig{Tracker: TrackerCfg{Kind: "linear", Team: "STG"}}
	gh := RepoConfig{Tracker: TrackerCfg{Kind: "github"}}
	for _, c := range []struct {
		name  string
		sheet bool
		cfg   RepoConfig
		want  string
	}{
		{"STG-872", true, linear, "STG-872"},
		{"stg-872-dock-undo", false, linear, "STG-872"},
		{"stg-872", false, linear, "STG-872"},
		{"stg-8720x", false, linear, ""},
		{"eng-1-x", false, linear, ""},
		{"notes", true, linear, ""},
		{"412", true, gh, "#412"},
		{"412-checkout", false, gh, "#412"},
		{"412-checkout", true, gh, ""},
	} {
		if got := folderIssue(c.name, c.sheet, c.cfg); got != c.want {
			t.Errorf("%s (sheet %v): %q, want %q", c.name, c.sheet, got, c.want)
		}
	}

	dirs := []proofFolder{
		{Name: "stg-1-a", Issue: "STG-1", Posted: true},
		{Name: "sheets/STG-1", Issue: "STG-1", Posted: true},
		{Name: "sheets/STG-2", Issue: "STG-2", Posted: false},
		{Name: "stg-3-b", Issue: "STG-3", Posted: true},
		{Name: "stg-4-c", Issue: "STG-4", Posted: true, Open: "stg-4-c"},
		{Name: "misc", Posted: true},
		{Name: "sheets/STG-5", Issue: "STG-5", Posted: true},
	}
	states := map[string]ticketState{
		"STG-1": {"Done", "done"}, "STG-2": {"Canceled", "canceled"}, "STG-3": {"In Progress", "progress"}, "STG-4": {"Done", "done"},
	}
	plan := planPrune(dirs, states)
	var removed []string
	for _, d := range plan.Remove {
		removed = append(removed, d.Name)
	}
	if strings.Join(removed, ",") != "stg-1-a,sheets/STG-1" {
		t.Errorf("removed %v", removed)
	}
	reasons := map[string]string{}
	for _, k := range plan.Keep {
		reasons[k.Dir.Name] = k.Reason
	}
	want := map[string]string{"sheets/STG-2": "sheet never posted", "stg-3-b": "STG-3 is In Progress",
		"stg-4-c": "the lane is still there", "misc": "no issue in the name", "sheets/STG-5": "STG-5 not found"}
	for name, why := range want {
		if reasons[name] != why {
			t.Errorf("%s kept for %q, want %q", name, reasons[name], why)
		}
	}
}

func TestSheetPruneCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KITT_HOME", home)
	repo := t.TempDir()
	os.WriteFile(filepath.Join(repo, "kitt.toml"), []byte("[tracker]\nkind = \"linear\"\nteam = \"STG\"\n"), 0o644)
	if err := saveGlobal(Global{Repos: []RepoRef{{Name: "steig", Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	done := filepath.Join(home, "proofs/steig/sheets/STG-1")
	open := filepath.Join(home, "proofs/steig/sheets/STG-2")
	for _, d := range []string{done, open} {
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "proof.json"), []byte(`{"comment":"c"}`), 0o644)
	}
	old := proofIssueStates
	proofIssueStates = func(cfg RepoConfig, _ string, ids []string) (map[string]ticketState, error) {
		if !cfg.Tracker.linear() || strings.Join(ids, ",") != "STG-1,STG-2" {
			t.Errorf("asked %v", ids)
		}
		return map[string]ticketState{"STG-1": {"Done", "done"}, "STG-2": {"Todo", "todo"}}, nil
	}
	t.Cleanup(func() { proofIssueStates = old })

	var out bytes.Buffer
	if err := sheetPrune(&out, []string{"--dry-run"}); err != nil {
		t.Fatal(err)
	}
	if !exists(done) || !strings.Contains(out.String(), "would remove  steig/sheets/STG-1  (STG-1 is Done)") {
		t.Fatalf("dry run: %s", out.String())
	}
	out.Reset()
	if err := sheetPrune(&out, nil); err != nil {
		t.Fatal(err)
	}
	if exists(done) || !exists(open) || !regexp.MustCompile(`kept\s+steig/sheets/STG-2  \(STG-2 is Todo\)`).MatchString(out.String()) {
		t.Errorf("prune: %s", out.String())
	}
}

func TestAutoPrune(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KITT_HOME", home)
	repo := t.TempDir()
	done := filepath.Join(home, "proofs/steig/sheets/STG-1")
	os.MkdirAll(done, 0o755)
	os.WriteFile(filepath.Join(done, "proof.json"), []byte(`{"comment":"c"}`), 0o644)
	asked := 0
	old := proofIssueStates
	proofIssueStates = func(RepoConfig, string, []string) (map[string]ticketState, error) {
		asked++
		return map[string]ticketState{"STG-1": {"Done", "done"}}, nil
	}
	t.Cleanup(func() { proofIssueStates = old })
	ref := RepoRef{Name: "steig", Path: repo}

	// Off unless the repo says so: nothing asked, nothing removed.
	os.WriteFile(filepath.Join(repo, "kitt.toml"), []byte("[tracker]\nkind = \"linear\"\nteam = \"STG\"\n"), 0o644)
	var out bytes.Buffer
	autoPrune(&out, ref)
	if asked != 0 || !exists(done) || out.Len() != 0 {
		t.Fatalf("prune ran while off: asked %d, %q", asked, out.String())
	}

	os.WriteFile(filepath.Join(repo, "kitt.toml"), []byte("[tracker]\nkind = \"linear\"\nteam = \"STG\"\n[proof]\nprune = true\n"), 0o644)
	autoPrune(&out, ref)
	if asked != 1 || exists(done) || !strings.Contains(out.String(), "removed  steig/sheets/STG-1  (STG-1 is Done)") || strings.Contains(out.String(), "kept") {
		t.Errorf("prune on: asked %d, %q", asked, out.String())
	}
}

func TestLinearComments(t *testing.T) {
	calls, _ := linearServer(t,
		`{"data":{"issue":{"id":"uuid-1","identifier":"ENG-1","state":{"name":"Todo"},"labels":{"nodes":[]}}}}`,
		`{"data":{"commentCreate":{"success":true,"comment":{"id":"c-9"}}}}`,
		`{"data":{"commentUpdate":{"success":true}}}`,
		`{"data":{"issue":{"comments":{"nodes":[{"id":"c-1","body":"**Proof pass**","user":{"isMe":true}},{"id":"c-2","body":"hi","user":null}]}}}}`,
		`{"data":{"commentDelete":{"success":false}}}`,
	)
	lin := newLinear(sentinelKey, "ENG")
	id, err := lin.postComment("ENG-1", "body")
	if err != nil || id != "c-9" {
		t.Fatalf("post: %q %v", id, err)
	}
	if (*calls)[1].Variables["issue"] != "uuid-1" {
		t.Errorf("the comment goes on the issue's id: %v", (*calls)[1].Variables)
	}
	if err := lin.editComment("c-9", "v2"); err != nil {
		t.Fatal(err)
	}
	if v := (*calls)[2].Variables; v["id"] != "c-9" || v["body"] != "v2" || !strings.Contains((*calls)[2].Query, "commentUpdate") {
		t.Errorf("edit: %+v", (*calls)[2])
	}
	list, err := lin.comments("ENG-1")
	if err != nil || len(list) != 2 || !list[0].Mine || list[1].Mine {
		t.Fatalf("comments: %+v %v", list, err)
	}
	if err := lin.deleteComment("c-1"); err == nil {
		t.Error("a delete Linear refused passes")
	}
}

func TestSheetSettingsGoToTheirTable(t *testing.T) {
	text := "[proof]\nguide = \"docs/proof.md\"\n"
	out, err := setTOMLKey(text, "proof.sheet", "theme", `"light"`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "[proof]\nguide = \"docs/proof.md\"\n\n[proof.sheet]\ntheme = \"light\"\n" {
		t.Fatalf("%q", out)
	}
	cfg, meta := decodeToml(t, out)
	if err := checkSheet(cfg.Proof.Sheet, meta); err != nil || cfg.Proof.Sheet.Theme != "light" || cfg.Proof.Guide != "docs/proof.md" {
		t.Errorf("%+v %v", cfg.Proof, err)
	}
	if fieldOf("proof.sheet.theme") == nil || fieldOf("proof.sheet.colors") != nil {
		t.Error("the sheet's settings in the schema, its colors map only in the file")
	}
}

func TestRevisionEvidence(t *testing.T) {
	old, now := "shots/v1-undo.png", "shots/v2-undo.png"
	s := SheetSpec{History: make([]SheetRevision, 2), Sources: []string{now}, Verdict: "pass", Panels: []SheetPanel{{Layout: "compare", Before: &SheetShot{Src: old}, After: &SheetShot{Src: now}}}, Checks: []SheetCheck{{AC: "Undo", Result: "proven", Evidence: now}}}
	if err := s.revisionEvidence(); err != nil {
		t.Fatal(err)
	}
	s.Checks[0].Evidence = old
	if s.revisionEvidence() == nil {
		t.Fatal("accepted historical evidence for a current claim")
	}
	s.Checks[0].Evidence = now
	s.Panels[0].After.Src = old
	if s.revisionEvidence() == nil {
		t.Fatal("accepted old screenshot as after")
	}
}

func TestSheetInit(t *testing.T) {
	lane, _ := proveWorld(t, twoShots+"\n[tracker]\nkind = \"linear\"\nteam = \"ENG\"\n")
	lane.Branch = "feat/one"
	setTicket(t, lane, "ENG-7", 0)
	var out bytes.Buffer
	if err := sheetInitLane(&out, lane, nil); err == nil || !strings.Contains(err.Error(), "no proof yet") {
		t.Fatalf("no proof: %v", err)
	}
	if err := proveLane(&out, lane, "plan-week", map[string]string{"no-post": "true"}); err != nil {
		t.Fatal(err)
	}
	setCommit := func(sha string) {
		updateState(func(s *State) { s.Lanes[lane.key()].Proof.Commit = sha })
	}
	setCommit("aaaaaaaa1111")
	out.Reset()
	if err := sheetInitLane(&out, lane, nil); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	dir := filepath.Join(sheetsDir("r"), "ENG-7")
	spec, err := parseSheetSpec(must(os.ReadFile(filepath.Join(dir, "proof.json"))))
	if err != nil {
		t.Fatal(err)
	}
	if spec.Issue != "ENG-7" || spec.Journey != "plan-week" || spec.After != "feat/one aaaaaaaa" || spec.Verdict != "pass" || spec.version() != 1 {
		t.Errorf("started as %+v", spec)
	}
	p := spec.Panels[0]
	if p.Layout != "sequence" || len(p.Shots) != 3 || p.Shots[0].Src != "shots/v1-01-a-first.png" || p.Shots[0].Caption != "a first" {
		t.Errorf("the run as a sequence: %+v", p)
	}
	if errs := spec.validate(nil, ""); strings.Join(errs, ",") != "summary: a non-empty string" {
		t.Errorf("only the summary is left to write: %v", errs)
	}

	// The same commit again: nothing moves, the spec stays as the agent wrote it.
	os.WriteFile(filepath.Join(dir, "proof.json"), []byte(strings.Replace(string(must(os.ReadFile(filepath.Join(dir, "proof.json")))), `"summary": ""`, `"summary": "written"`, 1)), 0o644)
	if err := sheetInitLane(&out, lane, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(must(os.ReadFile(filepath.Join(dir, "proof.json")))), `"summary": "written"`) {
		t.Error("the agent's spec was rewritten")
	}

	// A new commit: v2.
	if err := proveLane(&out, lane, "plan-week", map[string]string{"no-post": "true"}); err != nil {
		t.Fatal(err)
	}
	setCommit("bbbbbbbb2222")
	out.Reset()
	if err := sheetInitLane(&out, lane, nil); err != nil {
		t.Fatal(err)
	}
	spec, _ = parseSheetSpec(must(os.ReadFile(filepath.Join(dir, "proof.json"))))
	if spec.version() != 2 || spec.After != "feat/one bbbbbbbb" || spec.History[0].After != "feat/one aaaaaaaa" || spec.Summary != "" {
		t.Errorf("v2: %+v", spec)
	}
	if !exists(filepath.Join(dir, "shots/v1-01-a-first.png")) || !exists(filepath.Join(dir, "shots/v2-01-a-first.png")) {
		t.Error("v1's shots stay beside v2's")
	}
	if !strings.Contains(out.String(), "proof.json is v2 now") {
		t.Errorf("says what is left: %s", out.String())
	}

	if err := sheetInitLane(&out, lane, map[string]string{"issue": "#4"}); err == nil || !strings.Contains(err.Error(), "a Linear id like ENG-123") {
		t.Errorf("an issue of another tracker: %v", err)
	}
}

func must(data []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return data
}
