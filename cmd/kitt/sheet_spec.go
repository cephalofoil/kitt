package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
)

// A proof sheet is one picture per issue that says what a change does: the shots of
// a proof laid out in panels, the changes drawn onto them and numbered, the
// acceptance criteria with a verdict each, and the versions the proof went through.
// An agent writes its spec (proof.json) after reading its shots; kitt renders it.

// SheetSpec is proof.json. Shot paths are relative to the spec file; mark
// coordinates are pixels of the shot file as it is on disk.
type SheetSpec struct {
	Issue   string `json:"issue"`
	Title   string `json:"title"`
	Verdict string `json:"verdict"`
	Summary string `json:"summary"`
	// Subject is whose app the proof runs as (a test account, a persona). Athlete is
	// the older name of the same field.
	Subject string          `json:"subject,omitempty"`
	Athlete string          `json:"athlete,omitempty"`
	Journey string          `json:"journey,omitempty"`
	Before  string          `json:"before,omitempty"`
	After   string          `json:"after"`
	Panels  []SheetPanel    `json:"panels"`
	Checks  []SheetCheck    `json:"checks,omitempty"`
	History []SheetRevision `json:"history,omitempty"`
	// Sources lists the shots imported by init for the current revision.
	Sources []string `json:"sources,omitempty"`
	// Comment is the tracker comment that carries the sheet, edited on each new version.
	Comment string `json:"comment,omitempty"`
}

// SheetPanel is one row of the sheet: compare (the same screen before and after),
// feature (shots of something new) or sequence (the steps of a flow).
type SheetPanel struct {
	Layout  string      `json:"layout"`
	Title   string      `json:"title"`
	Note    string      `json:"note,omitempty"`
	Before  *SheetShot  `json:"before,omitempty"`
	After   *SheetShot  `json:"after,omitempty"`
	Changes []string    `json:"changes,omitempty"`
	Shots   []SheetShot `json:"shots,omitempty"`
	Notes   []string    `json:"notes,omitempty"`
}

// SheetShot is one screenshot. Label names its state when it is not the sheet's
// before or after, such as "Proof v1".
type SheetShot struct {
	Src     string      `json:"src"`
	Caption string      `json:"caption,omitempty"`
	Label   string      `json:"label,omitempty"`
	Marks   []SheetMark `json:"marks,omitempty"`
}

// SheetMark is something drawn onto a shot, in the shot file's pixels:
//
//	box, circle, highlight, redact  x, y, w, h
//	arrow                           from, to
//	path                            points (a freehand line: an underline, a stroke around something)
//	note                            x, y, text (a short label written onto the shot)
//
// N draws a numbered badge that points at item N of the panel's changes or notes.
// Tone is accent, ink, warning or danger; a mark on an after shot is accent and one
// on a before shot is dashed ink unless it says otherwise.
type SheetMark struct {
	Kind   string      `json:"kind"`
	X      float64     `json:"x,omitempty"`
	Y      float64     `json:"y,omitempty"`
	W      float64     `json:"w,omitempty"`
	H      float64     `json:"h,omitempty"`
	From   []float64   `json:"from,omitempty"`
	To     []float64   `json:"to,omitempty"`
	Points [][]float64 `json:"points,omitempty"`
	Text   string      `json:"text,omitempty"`
	N      int         `json:"n,omitempty"`
	Tone   string      `json:"tone,omitempty"`
}

// SheetCheck is one acceptance criterion and what the shots say about it.
type SheetCheck struct {
	Evidence string `json:"evidence,omitempty"`
	AC       string `json:"ac"`
	Result   string `json:"result"`
	Note     string `json:"note"`
}

// For revisions prepared by init, historical shots belong on the before side.
// A check can cite only current evidence that the reviewer can actually see.
func (s SheetSpec) revisionEvidence() error {
	if s.version() < 2 {
		return nil
	}
	if len(s.Sources) == 0 {
		return fmt.Errorf("v%d has no imported shot list; prepare the revision with sheet init before posting", s.version())
	}
	current := map[string]bool{}
	for _, src := range s.Sources {
		current[src] = true
	}
	shown := map[string]bool{}
	for _, p := range s.Panels {
		shots := p.Shots
		if p.Layout == "compare" && p.After != nil {
			shots = []SheetShot{*p.After}
		}
		for _, shot := range shots {
			if !current[shot.Src] {
				return fmt.Errorf("%s: use a current shot or move the historical shot to compare.before", shot.Src)
			}
			shown[shot.Src] = true
		}
	}
	for _, c := range s.Checks {
		if c.Result != "not visible" && !shown[c.Evidence] {
			return fmt.Errorf("%s: set evidence to a current shot shown in the sheet", c.AC)
		}
		if s.Verdict == "pass" && c.Result != "proven" {
			return fmt.Errorf("%s: a pass needs every listed criterion proven; revise the sheet and history verdict", c.AC)
		}
	}
	return nil
}

// SheetRevision is one version of the proof: the commit it ran on, its verdict and
// what changed since the last.
type SheetRevision struct {
	Date    string `json:"date"`
	After   string `json:"after"`
	Verdict string `json:"verdict"`
	Note    string `json:"note"`
}

var (
	sheetVerdicts = []string{"pass", "partial", "fail"}
	sheetLayouts  = []string{"compare", "feature", "sequence"}
	sheetResults  = []string{"proven", "not proven", "not visible"}
	sheetKinds    = []string{"box", "circle", "arrow", "highlight", "path", "note", "redact"}
	sheetTones    = []string{"accent", "ink", "warning", "danger"}
	sheetDate     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

func (s SheetSpec) subject() string {
	if s.Subject != "" {
		return s.Subject
	}
	return s.Athlete
}

// version is the sheet's version: one per history entry, 1 without a history.
func (s SheetSpec) version() int {
	return max(1, len(s.History))
}

// shotPaths is every shot path in the spec, in reading order.
func (s SheetSpec) shotPaths() []string {
	var paths []string
	for _, p := range s.Panels {
		if p.Layout == "compare" {
			if p.Before != nil {
				paths = append(paths, p.Before.Src)
			}
			if p.After != nil {
				paths = append(paths, p.After.Src)
			}
			continue
		}
		for _, shot := range p.Shots {
			paths = append(paths, shot.Src)
		}
	}
	return paths
}

type sheetErrs []string

func (e *sheetErrs) add(format string, args ...any) { *e = append(*e, fmt.Sprintf(format, args...)) }

func (e *sheetErrs) text(v, at string, optional bool) {
	if strings.TrimSpace(v) == "" && !(optional && v == "") {
		e.add("%s: a non-empty string", at)
	}
}

func (e *sheetErrs) oneOf(v string, options []string, at string) {
	for _, o := range options {
		if v == o {
			return
		}
	}
	e.add("%s: one of %s", at, strings.Join(options, ", "))
}

func (e *sheetErrs) num(v float64, at string) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		e.add("%s: a number >= 0", at)
	}
}

func (e *sheetErrs) point(p []float64, at string) {
	if len(p) != 2 {
		e.add("%s: [x, y]", at)
		return
	}
	e.num(p[0], at+"[0]")
	e.num(p[1], at+"[1]")
}

func (e *sheetErrs) mark(m SheetMark, at string) {
	e.oneOf(m.Kind, sheetKinds, at+".kind")
	if m.Tone != "" {
		e.oneOf(m.Tone, sheetTones, at+".tone")
	}
	switch m.Kind {
	case "box", "circle", "highlight", "redact":
		e.num(m.X, at+".x")
		e.num(m.Y, at+".y")
		if m.W <= 0 || m.H <= 0 {
			e.add("%s: w and h above 0", at)
		}
	case "arrow":
		e.point(m.From, at+".from")
		e.point(m.To, at+".to")
	case "path":
		if len(m.Points) < 2 {
			e.add("%s.points: two points or more", at)
		}
		for i, p := range m.Points {
			e.point(p, fmt.Sprintf("%s.points[%d]", at, i))
		}
	case "note":
		e.num(m.X, at+".x")
		e.num(m.Y, at+".y")
		e.text(m.Text, at+".text", false)
	}
	if m.N < 0 {
		e.add("%s.n: a whole number >= 1", at)
	}
	if m.Kind == "redact" && m.N != 0 {
		e.add("%s.n: a redact hides something and points at no item", at)
	}
}

func (e *sheetErrs) shot(s *SheetShot, at string) {
	if s == nil {
		e.add("%s: a shot", at)
		return
	}
	e.text(s.Src, at+".src", false)
	e.text(s.Caption, at+".caption", true)
	e.text(s.Label, at+".label", true)
	for i, m := range s.Marks {
		e.mark(m, fmt.Sprintf("%s.marks[%d]", at, i))
	}
}

// numbersMatch: a numbered mark points at an item of the panel's list, so the item must exist.
func (e *sheetErrs) numbersMatch(marks []SheetMark, count int, field, at string) {
	for _, m := range marks {
		if m.N > count {
			e.add("%s: mark %d has no item %d in %s", at, m.N, m.N, field)
		}
	}
}

func (e *sheetErrs) panel(p SheetPanel, at string) {
	e.oneOf(p.Layout, sheetLayouts, at+".layout")
	e.text(p.Title, at+".title", false)
	e.text(p.Note, at+".note", true)
	switch p.Layout {
	case "compare":
		e.shot(p.Before, at+".before")
		e.shot(p.After, at+".after")
		if len(p.Changes) == 0 {
			e.add("%s.changes: a non-empty list", at)
		}
		for i, c := range p.Changes {
			e.text(c, fmt.Sprintf("%s.changes[%d]", at, i), false)
		}
		if len(p.Shots) > 0 {
			e.add("%s.shots: a compare panel has before and after, not shots", at)
		}
		var marks []SheetMark
		if p.Before != nil {
			marks = append(marks, p.Before.Marks...)
		}
		if p.After != nil {
			marks = append(marks, p.After.Marks...)
		}
		e.numbersMatch(marks, len(p.Changes), "changes", at)
	case "feature", "sequence":
		if len(p.Shots) == 0 {
			e.add("%s.shots: a non-empty list", at)
		}
		var marks []SheetMark
		for i := range p.Shots {
			e.shot(&p.Shots[i], fmt.Sprintf("%s.shots[%d]", at, i))
			marks = append(marks, p.Shots[i].Marks...)
		}
		for i, n := range p.Notes {
			e.text(n, fmt.Sprintf("%s.notes[%d]", at, i), false)
		}
		if p.Before != nil || p.After != nil {
			e.add("%s: before and after belong to a compare panel", at)
		}
		e.numbersMatch(marks, len(p.Notes), "notes", at)
	}
}

// validate names every problem of a spec, each with its field:
// `panels[0].after.src: a non-empty string`. issue is the pattern the repo's
// tracker gives its issues (nil: any id).
func (s SheetSpec) validate(issue *regexp.Regexp, issueHint string) []string {
	var e sheetErrs
	e.text(s.Issue, "issue", false)
	if issue != nil && s.Issue != "" && !issue.MatchString(s.Issue) {
		e.add("issue: %s", issueHint)
	}
	e.text(s.Title, "title", false)
	e.oneOf(s.Verdict, sheetVerdicts, "verdict")
	e.text(s.Summary, "summary", false)
	e.text(s.Subject, "subject", true)
	e.text(s.Athlete, "athlete", true)
	if s.Subject != "" && s.Athlete != "" {
		e.add("athlete: the older name of subject; give one of them")
	}
	e.text(s.Journey, "journey", true)
	e.text(s.Before, "before", true)
	e.text(s.After, "after", false)
	if len(s.Panels) == 0 {
		e.add("panels: a non-empty list")
	}
	for i, p := range s.Panels {
		e.panel(p, fmt.Sprintf("panels[%d]", i))
	}
	e.text(s.Comment, "comment", true)
	for i, r := range s.History {
		at := fmt.Sprintf("history[%d]", i)
		if !sheetDate.MatchString(r.Date) {
			e.add("%s.date: a date like 2026-11-30", at)
		}
		e.text(r.After, at+".after", false)
		e.oneOf(r.Verdict, sheetVerdicts, at+".verdict")
		e.text(r.Note, at+".note", false)
	}
	// A history holds v1 too; one entry would render as v1 again and overwrite the first sheet.
	if len(s.History) == 1 {
		e.add("history: v1 and every version after it, so at least two entries")
	}
	if n := len(s.History); n > 0 && (s.History[n-1].After != s.After || s.History[n-1].Verdict != s.Verdict) {
		e.add("history: the last version must match the sheet's after and verdict")
	}
	for i, c := range s.Checks {
		at := fmt.Sprintf("checks[%d]", i)
		e.text(c.AC, at+".ac", false)
		e.oneOf(c.Result, sheetResults, at+".result")
		e.text(c.Note, at+".note", false)
	}
	return e
}

// parseSheetSpec reads a spec strictly: a field kitt does not know is named, since a
// misspelt one would otherwise vanish from the sheet without a word.
func parseSheetSpec(data []byte) (SheetSpec, error) {
	var spec SheetSpec
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		return spec, fmt.Errorf("not a proof sheet spec: %v", err)
	}
	return spec, nil
}

// loadSheetSpec reads and checks a spec file; the error names every bad field.
func loadSheetSpec(path string, cfg RepoConfig) (SheetSpec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SheetSpec{}, err
	}
	spec, err := parseSheetSpec(data)
	if err != nil {
		return spec, fail("%s: %v", path, err)
	}
	pattern, hint := issuePattern(cfg)
	if errs := spec.validate(pattern, hint); len(errs) > 0 {
		return spec, fail("%s:\n  %s", path, strings.Join(errs, "\n  "))
	}
	return spec, nil
}

// issuePattern is the shape of the repo's issue ids: ENG-123 for a Linear team ENG,
// #412 or 412 for GitHub.
func issuePattern(cfg RepoConfig) (*regexp.Regexp, string) {
	if cfg.Tracker.linear() && cfg.Tracker.Team != "" {
		team := regexp.QuoteMeta(cfg.Tracker.Team)
		return regexp.MustCompile(`^` + team + `-\d+$`), fmt.Sprintf("a Linear id like %s-123", cfg.Tracker.Team)
	}
	if cfg.Tracker.Kind == "github" {
		return regexp.MustCompile(`^#?\d+$`), "a GitHub issue like #412"
	}
	return nil, ""
}

// issueFolder is the folder name of an issue's sheet: ENG-123, or 412 for #412.
func issueFolder(issue string) string {
	return strings.TrimPrefix(strings.TrimSpace(issue), "#")
}
