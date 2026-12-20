package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const sheetUsage = `usage:
  kitt proof sheet init [lane] [--issue ENG-123]     the issue's sheet folder from the lane's last proof: its shots
                                                      copied in, proof.json started (or moved to the next version)
  kitt proof sheet [render] <spec|folder|issue>      draw the sheet to <issue>-v<n>.png next to proof.json
        [--out file.png] [--grid]                     --grid: a coordinate grid over every shot, for placing marks
  kitt proof sheet marks <before.png> <after.png>     boxes around what differs between two shots, as marks to paste
        [--all] [--out preview.png] [--json]          --all: the status bar too
  kitt proof sheet grid <shot.png> [--out file.png]   one shot with its coordinate grid
  kitt proof sheet post <spec|folder|issue>           the sheet on the issue: one comment, edited on each version
  kitt proof sheet status [spec|folder|issue] [--check]  is the sheet's current version on the issue? --check exits 1 when not
  kitt proof sheet prune [--dry-run] [--repo r]       remove the proofs of finished issues ([proof] prune: kitt rm does it too)`

func sheetsDir(repo string) string { return filepath.Join(configDir(), "proofs", repo, "sheets") }

func cmdProofSheet(args []string) error {
	if len(args) == 0 {
		return fail("%s", sheetUsage)
	}
	sub := args[0]
	switch sub {
	case "init":
		return sheetInit(stdout{}, args[1:])
	case "marks":
		return sheetMarks(stdout{}, args[1:])
	case "grid":
		return sheetGrid(stdout{}, args[1:])
	case "post":
		return sheetPost(stdout{}, args[1:])
	case "status":
		return sheetStatus(stdout{}, args[1:])
	case "prune":
		return sheetPrune(stdout{}, args[1:])
	case "render":
		return sheetRender(stdout{}, args[1:])
	case "help", "--help", "-h":
		fmt.Println(sheetUsage)
		return nil
	}
	return sheetRender(stdout{}, args)
}

// noSheetError: there is no sheet to find, as opposed to a sheet that cannot be read.
type noSheetError struct{ msg string }

func (e noSheetError) Error() string { return e.msg }

func noSheet(format string, args ...any) error { return noSheetError{fmt.Sprintf(format, args...)} }

// sheetPlace is a spec and the repo it belongs to: its config and the checkout
// its [proof.sheet] paths are relative to.
type sheetPlace struct {
	Spec string
	Repo string
	Root string
	Cfg  RepoConfig
}

// findSheet resolves what names a sheet: a spec file, its folder, or an issue whose
// folder kitt keeps (the current lane's issue when nothing is named).
func findSheet(arg, repoFlag string) (sheetPlace, error) {
	var p sheetPlace
	lane, laneErr := findLane("")
	switch {
	case arg == "":
		if laneErr != nil {
			return p, fail("name the sheet: a proof.json, its folder or an issue")
		}
		issue := laneIssue(lane)
		if issue == "" {
			return p, fail("%s has no ticket: name the sheet's issue", lane.Name)
		}
		p.Spec = filepath.Join(sheetsDir(lane.Repo), issueFolder(issue), "proof.json")
	case isFile(arg):
		p.Spec = arg
	case isDir(arg):
		p.Spec = filepath.Join(arg, "proof.json")
	default:
		pattern := filepath.Join(configDir(), "proofs", "*", "sheets", issueFolder(arg), "proof.json")
		if repoFlag != "" {
			pattern = filepath.Join(sheetsDir(repoFlag), issueFolder(arg), "proof.json")
		}
		found, _ := filepath.Glob(pattern)
		switch len(found) {
		case 0:
			return p, noSheet("no sheet for %s: kitt proof sheet init in its lane starts one", arg)
		case 1:
			p.Spec = found[0]
		default:
			return p, fail("%s has a sheet in more than one repo: --repo r", arg)
		}
	}
	if !exists(p.Spec) {
		return p, noSheet("no %s: kitt proof sheet init starts it", p.Spec)
	}
	abs, err := filepath.Abs(p.Spec)
	if err != nil {
		return p, err
	}
	p.Spec = abs

	// The repo: the one whose sheets folder holds the spec, else the lane here, else --repo.
	if rel, err := filepath.Rel(filepath.Join(configDir(), "proofs"), abs); err == nil && !strings.HasPrefix(rel, "..") {
		if parts := strings.Split(filepath.ToSlash(rel), "/"); len(parts) > 2 && parts[1] == "sheets" {
			p.Repo = parts[0]
		}
	}
	if p.Repo == "" && repoFlag != "" {
		p.Repo = repoFlag
	}
	if p.Repo == "" && laneErr == nil {
		p.Repo = lane.Repo
	}
	p.Cfg = RepoConfig{}
	for _, r := range loadGlobal().Repos {
		if r.Name == p.Repo {
			p.Root = r.Path
			lanePath := ""
			if laneErr == nil && lane.Repo == r.Name {
				p.Root, lanePath = lane.Path, lane.Path
			}
			p.Cfg = loadRepoConfig(r.Path, lanePath)
			return p, p.Cfg.SheetErr
		}
	}
	return p, nil // no repo: any issue id, kitt's own look
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// laneIssue is the lane's issue as its tracker names it: ENG-123, or #412.
func laneIssue(lane Lane) string {
	entry := loadState().Lanes[lane.key()]
	switch {
	case entry == nil:
		return ""
	case entry.Ticket != "":
		return entry.Ticket
	case entry.Issue > 0:
		return "#" + strconv.Itoa(entry.Issue)
	}
	return ""
}

func sheetRender(out io.Writer, args []string) error {
	rest, opts := flags(args, "grid")
	p, err := findSheet(strings.Join(rest, " "), opts["repo"])
	if err != nil {
		return err
	}
	png, w, h, err := renderSheet(p.Spec, opts["out"], p.Cfg, p.Root, opts["grid"] != "")
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s  %d x %d\n", png, w*2, h*2)
	if opts["grid"] != "" {
		fmt.Fprintln(out, "the grid is in each shot's own pixels: read the marks' coordinates off it; this file is not posted")
	} else {
		fmt.Fprintln(out, "read it before posting: every mark on its target, nothing cut off")
	}
	return nil
}

func sheetGrid(out io.Writer, args []string) error {
	rest, opts := flags(args, "json")
	if len(rest) != 1 {
		return fail("usage: kitt proof sheet grid <shot.png> [--out file.png]")
	}
	return gridPreview(out, rest[0], opts["out"], nil)
}

// gridPreview draws one shot with its grid and the given marks.
func gridPreview(out io.Writer, shot, png string, marks []SheetMark) error {
	w, h, err := imageSize(shot)
	if err != nil {
		return err
	}
	if png == "" {
		png = strings.TrimSuffix(shot, filepath.Ext(shot)) + ".grid.png"
	}
	look, _ := sheetLook(RepoConfig{}, "")
	if _, _, err := capture(gridPageHTML(sheetFile{URL: fileURL(shot), Width: w, Height: h}, look, marks), png); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s  (%s is %d x %d px)\n", png, filepath.Base(shot), w, h)
	return nil
}

func sheetMarks(out io.Writer, args []string) error {
	rest, opts := flags(args, "all", "json")
	if len(rest) != 2 {
		return fail("usage: kitt proof sheet marks <before.png> <after.png> [--all] [--out preview.png] [--json]")
	}
	before, err := decodeImage(rest[0])
	if err != nil {
		return err
	}
	after, err := decodeImage(rest[1])
	if err != nil {
		return err
	}
	bw, bh := before.Bounds().Dx(), before.Bounds().Dy()
	aw, ah := after.Bounds().Dx(), after.Bounds().Dy()
	if bw != aw || bh != ah {
		return fail("the shots differ in size (%d x %d and %d x %d): marks compares two shots of one screen on one device; draw the marks by hand with kitt proof sheet grid", bw, bh, aw, ah)
	}
	skip := 0
	if opts["all"] == "" {
		skip = statusBand(aw, ah)
	}
	marks := diffMarks(before, after, skip)
	if opts["json"] != "" {
		data, _ := json.Marshal(marks)
		fmt.Fprintln(out, string(data))
	} else {
		switch {
		case len(marks) == 0:
			fmt.Fprintln(out, "the shots do not differ")
		default:
			fmt.Fprintf(out, "%d changed region(s), in the shots' pixels (%d x %d):\n", len(marks), aw, ah)
			for _, m := range marks {
				fmt.Fprintf(out, "  %d  x %g  y %g  w %g  h %g\n", m.N, m.X, m.Y, m.W, m.H)
			}
			data, _ := json.Marshal(marks)
			fmt.Fprintf(out, "\nas marks (one per item of the panel's changes; merge, drop or redraw them as the change reads best):\n%s\n", data)
		}
		if skip > 0 {
			fmt.Fprintf(out, "the status bar (the top %d px) is left out: --all includes it\n", skip)
		}
	}
	if opts["out"] != "" {
		return gridPreview(out, rest[1], opts["out"], marks)
	}
	return nil
}

// sheetInit starts or advances an issue's sheet from the lane's last proof.
func sheetInit(out io.Writer, args []string) error {
	rest, opts := flags(args, "hosted")
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	return sheetInitLane(out, lane, opts)
}

func sheetInitLane(out io.Writer, lane Lane, opts map[string]string) error {
	entry := loadState().Lanes[lane.key()]
	if entry == nil || entry.Proof == nil {
		return fail("%s has no proof yet: kitt prove <journey>, or kitt proof begin ... end", lane.Name)
	}
	proof := *entry.Proof
	if proof.Status == "running" {
		return fail("the proof of %s is still running: kitt proof end first", lane.Name)
	}
	if len(proof.Hosted) > 0 && opts["hosted"] == "" {
		return fail("this proof ran on a hosted database: its shots show real people's data. --hosted makes a sheet of it anyway, which kitt then never posts")
	}
	issue := opts["issue"]
	if issue == "" {
		issue = laneIssue(lane)
	}
	if issue == "" {
		return fail("%s has no ticket: --issue names the issue the sheet is for", lane.Name)
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if pattern, hint := issuePattern(cfg); pattern != nil && !pattern.MatchString(issue) {
		return fail("--issue %s: %s", issue, hint)
	}
	dir := filepath.Join(sheetsDir(lane.Repo), issueFolder(issue))
	specPath := filepath.Join(dir, "proof.json")
	if err := os.MkdirAll(filepath.Join(dir, "shots"), 0o755); err != nil {
		return err
	}
	if len(proof.Hosted) > 0 {
		_ = os.WriteFile(filepath.Join(dir, ".hosted"), []byte("shots from a hosted database: never posted\n"), 0o644)
	}

	after := sheetCommitRef(lane, proof.Commit)
	verdict := map[string]string{"pass": "pass", "fail": "fail"}[proof.Status]
	if verdict == "" {
		verdict = "partial"
	}
	today := time.Now().Format("2006-01-02")

	var spec SheetSpec
	version := 1
	fresh := !exists(specPath)
	changed := fresh
	if !fresh {
		data, err := os.ReadFile(specPath)
		if err != nil {
			return err
		}
		if spec, err = parseSheetSpec(data); err != nil {
			return fail("%s: %v", specPath, err)
		}
		v1Date := today
		if info, err := os.Stat(specPath); err == nil {
			v1Date = info.ModTime().Format("2006-01-02")
		}
		spec, changed = advanceSheet(spec, after, verdict, today, v1Date)
		version = spec.version()
	}

	shots, err := copyProofShots(proof.Dir, filepath.Join(dir, "shots"), version)
	if err != nil {
		return err
	}
	if len(shots) == 0 && changed {
		return fail("the proof in %s has no shots", proof.Dir)
	}

	if fresh {
		title := lane.Name
		if entry.Title != "" {
			title = entry.Title
		}
		panel := SheetPanel{Layout: "sequence", Title: "The run"}
		for _, s := range shots {
			panel.Shots = append(panel.Shots, SheetShot{Src: "shots/" + s, Caption: shotCaption(s)})
		}
		spec = SheetSpec{Issue: issue, Title: title, Verdict: verdict, Journey: proof.Journey, After: after, Panels: []SheetPanel{panel}}
	}
	if changed || (version > 1 && len(spec.Sources) == 0 && len(shots) > 0) {
		for _, name := range shots {
			spec.Sources = append(spec.Sources, "shots/"+name)
		}
		if err := writeSheetSpec(specPath, spec); err != nil {
			return err
		}
	}

	fmt.Fprintf(out, "%s  v%d\n  %d shots copied to %s\n", specPath, version, len(shots), filepath.Join(dir, "shots"))
	for _, s := range shots {
		fmt.Fprintf(out, "    shots/%s\n", s)
	}
	switch {
	case fresh:
		fmt.Fprintln(out, `
next: read every shot, then write the sheet in proof.json:
  summary     one or two sentences on what changed for the person using the app (needed)
  subject     whose account the proof ran as, when it matters
  before      "main <sha>" for a change to an existing screen, with a compare panel per screen
  panels      compare (before, after, changes), feature (shots, notes) or sequence (shots, notes);
              the shot list of "The run" is where to start, drop the shots that show nothing
  marks       draw what changed onto the shots: box, circle, arrow, highlight, path, note, redact;
              n numbers a mark after its line in changes or notes
  checks      one row per visible acceptance criterion: proven, not proven or not visible
then: kitt proof sheet render --grid to place the marks, kitt proof sheet to draw it, kitt proof sheet post`)
	case version > 1 && spec.History[len(spec.History)-1].Note == "":
		fmt.Fprintf(out, `
proof.json is v%d now: after and verdict are this proof's, and history has a line for it.
next: write history's last note (what changed since v%d), point the panels at the new shots
(a compare panel with the old shot labelled "Proof v%d" and the new one "Proof v%d" shows a fix),
rewrite the summary and each check's result and note; cite a displayed current shot in evidence unless not visible. Render and post: the same comment is edited.
`, version, version-1, version-1, version)
	default:
		fmt.Fprintln(out, "\nproof.json already is this commit's version: only new shots were copied")
	}
	return nil
}

// advanceSheet moves a spec to the next version for a proof on a new commit: v1
// goes into the history first (dated v1Date) when there is none, then a line for
// this version, whose note the agent writes. The same commit again changes nothing.
func advanceSheet(spec SheetSpec, after, verdict, today, v1Date string) (SheetSpec, bool) {
	if spec.After == after {
		return spec, false
	}
	if len(spec.History) == 0 {
		spec.History = append(spec.History, SheetRevision{Date: v1Date, After: spec.After, Verdict: spec.Verdict, Note: "First proof"})
	}
	spec.History = append(spec.History, SheetRevision{Date: today, After: after, Verdict: verdict})
	spec.After, spec.Verdict = after, verdict
	spec.Sources = nil
	spec.Summary = ""
	for i, c := range spec.Checks {
		spec.Checks[i] = SheetCheck{AC: c.AC}
	}
	return spec, true
}

// sheetCommitRef names a commit for the sheet: the lane's branch and the short sha.
func sheetCommitRef(lane Lane, commit string) string {
	if len(commit) > 8 {
		commit = commit[:8]
	}
	branch := lane.Branch
	if branch == "" {
		branch = lane.Name
	}
	if commit == "" {
		return branch
	}
	return branch + " " + commit
}

// copyProofShots copies a proof's images into the sheet's shots folder as
// v<version>-<name>, never over one already there.
func copyProofShots(from, to string, version int) ([]string, error) {
	entries, err := os.ReadDir(from)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".png", ".jpg", ".jpeg":
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var copied []string
	for _, name := range names {
		target := fmt.Sprintf("v%d-%s", version, name)
		path := filepath.Join(to, target)
		if exists(path) {
			copied = append(copied, target)
			continue
		}
		data, err := os.ReadFile(filepath.Join(from, name))
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return nil, err
		}
		copied = append(copied, target)
	}
	return copied, nil
}

var shotNumber = regexp.MustCompile(`^v\d+-\d+-`)

// shotCaption is a shot's label from its file name: v1-04-plan-moved.png reads "plan moved".
func shotCaption(name string) string {
	label := strings.TrimSuffix(name, filepath.Ext(name))
	label = shotNumber.ReplaceAllString(label, "")
	return strings.ReplaceAll(label, "-", " ")
}

func writeSheetSpec(path string, spec SheetSpec) error {
	data, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

var specComment = regexp.MustCompile(`"comment"\s*:\s*"(?:[^"\\]|\\.)*"`)

// setSpecComment writes the comment id into the spec as text, so the rest of the
// file stays as its author wrote it.
func setSpecComment(path, id string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	quoted, _ := json.Marshal(id)
	text := string(data)
	if specComment.MatchString(text) {
		text = specComment.ReplaceAllLiteralString(text, `"comment": `+string(quoted))
	} else {
		end := strings.LastIndex(text, "}")
		if end < 0 {
			return fail("%s: not a JSON object", path)
		}
		text = strings.TrimRight(text[:end], " \t\r\n") + ",\n  \"comment\": " + string(quoted) + "\n}" + text[end+1:]
	}
	if _, err := parseSheetSpec([]byte(text)); err != nil {
		return fail("%s: the comment id could not be written: %v", path, err)
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

// isProofComment: a comment kitt posted for a proof, a sheet or loose shots.
func isProofComment(body string) bool {
	return strings.HasPrefix(strings.TrimSpace(body), "**Proof")
}

// sheetComment is the comment that carries a sheet: the verdict, what ran, the
// sheet inline, one line per acceptance criterion.
func sheetComment(spec SheetSpec, look SheetLook, image, local string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**Proof sheet v%d: %s**\n\n", spec.version(), sheetVerdictLabel[spec.Verdict])
	b.WriteString(spec.Summary + "\n\n")
	var ran []string
	if spec.Journey != "" {
		ran = append(ran, "journey `"+spec.Journey+"`")
	}
	if s := spec.subject(); s != "" {
		ran = append(ran, strings.ToLower(look.Subject)+" "+s)
	}
	ran = append(ran, "on "+spec.After)
	b.WriteString(strings.ToUpper(strings.Join(ran, ", ")[:1]) + strings.Join(ran, ", ")[1:] + ".\n\n")
	if image != "" {
		fmt.Fprintf(&b, "![%s proof v%d](%s)\n\n", spec.Issue, spec.version(), image)
	} else {
		fmt.Fprintf(&b, "The sheet stays on the machine that made it: %s\n\n", local)
	}
	for _, c := range spec.Checks {
		fmt.Fprintf(&b, "- %s: %s. %s\n", c.AC, c.Result, c.Note)
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// sheetPost puts the current version on the issue: one comment, created once and
// edited from then on; older proof comments of kitt's on the issue go.
func sheetPost(out io.Writer, args []string) error {
	rest, opts := flags(args)
	p, err := findSheet(strings.Join(rest, " "), opts["repo"])
	if err != nil {
		return err
	}
	if exists(filepath.Join(filepath.Dir(p.Spec), ".hosted")) {
		return fail("this sheet holds shots from a hosted database: they show real people's data and are never posted")
	}
	spec, err := loadSheetSpec(p.Spec, p.Cfg)
	if err != nil {
		return err
	}
	if err := spec.revisionEvidence(); err != nil {
		return err
	}
	png := sheetOut(p.Spec, spec, false)
	if sheetStale(png, p.Spec) {
		if _, _, _, err := renderSheet(p.Spec, png, p.Cfg, p.Root, false); err != nil {
			return err
		}
		fmt.Fprintf(out, "drawn  %s\n", png)
	}
	look, err := sheetLook(p.Cfg, p.Root)
	if err != nil {
		return err
	}
	tr, err := trackerFor(p.Cfg, p.Root)
	if err != nil {
		return err
	}
	ed, ok := tr.(commentEditor)
	if !ok {
		return fail("the %s tracker cannot keep a comment up to date", tr.kind())
	}
	image := ""
	if up, hosts := tr.(imageUploader); hosts {
		data, err := os.ReadFile(png)
		if err != nil {
			return err
		}
		if image, err = up.upload(filepath.Base(png), data, "image/png"); err != nil {
			return err
		}
	}
	body := scrubProof(p.Cfg, sheetComment(spec, look, image, png))

	id := spec.Comment
	if id != "" {
		if err := ed.editComment(id, body); err != nil {
			fmt.Fprintf(out, "the sheet's comment could not be edited (%s): posting a new one\n", firstLine(err.Error()))
			id = ""
		} else {
			fmt.Fprintf(out, "proof sheet v%d on %s: comment edited\n", spec.version(), spec.Issue)
		}
	}
	if id == "" {
		if id, err = ed.postComment(spec.Issue, body); err != nil {
			return err
		}
		if err := setSpecComment(p.Spec, id); err != nil {
			return err
		}
		fmt.Fprintf(out, "proof sheet v%d on %s: comment posted\n", spec.version(), spec.Issue)
	}

	// One proof comment per issue: kitt's older ones go, nobody else's.
	list, err := ed.comments(spec.Issue)
	if err != nil {
		return fail("the sheet's comment %s could not be confirmed on %s (%s): run kitt proof sheet post again", id, spec.Issue, firstLine(err.Error()))
	}
	onIssue := false
	for _, c := range list {
		onIssue = onIssue || c.ID == id
	}
	if !onIssue {
		return fail("the sheet's comment %s is not on %s after posting: nothing is recorded as posted", id, spec.Issue)
	}
	if err := recordPosted(p.Spec, spec.version(), id); err != nil {
		return err
	}
	for _, c := range list {
		if c.ID != id && c.Mine && isProofComment(c.Body) {
			if err := ed.deleteComment(c.ID); err != nil {
				fmt.Fprintf(out, "warning: an older proof comment stays: %s\n", firstLine(err.Error()))
			} else {
				fmt.Fprintln(out, "an older proof comment was removed")
			}
		}
	}
	return nil
}

// --- posted -----------------------------------------------------------------------

// sheetPosted is kitt's record that a version of a sheet is on its issue: the
// version and the spec's hash at that moment, so an edit after the post shows.
type sheetPosted struct {
	Version int       `json:"version"`
	Spec    string    `json:"spec"`
	Comment string    `json:"comment"`
	At      time.Time `json:"at"`
}

func postedPath(specPath string) string { return filepath.Join(filepath.Dir(specPath), "posted.json") }

func specHash(specPath string) (string, error) {
	data, err := os.ReadFile(specPath)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func recordPosted(specPath string, version int, comment string) error {
	hash, err := specHash(specPath)
	if err != nil {
		return err
	}
	data, _ := json.MarshalIndent(sheetPosted{Version: version, Spec: hash, Comment: comment, At: time.Now()}, "", "  ")
	return os.WriteFile(postedPath(specPath), append(data, '\n'), 0o644)
}

// sheetPostState says whether a sheet's current text is on its issue:
// "posted", "unposted" (never), "changed" (edited since it was posted), or
// "hosted" (never posted by design).
func sheetPostState(specPath string) (state string, version int) {
	if exists(filepath.Join(filepath.Dir(specPath), ".hosted")) {
		return "hosted", 0
	}
	if data, err := os.ReadFile(specPath); err == nil {
		if spec, err := parseSheetSpec(data); err == nil {
			version = spec.version()
		}
	}
	var rec sheetPosted
	data, err := os.ReadFile(postedPath(specPath))
	if err != nil || json.Unmarshal(data, &rec) != nil || rec.Comment == "" {
		return "unposted", version
	}
	if hash, err := specHash(specPath); err != nil || hash != rec.Spec || rec.Version != version {
		return "changed", version
	}
	return "posted", version
}

// laneSheetState is where a lane's sheet stands: "none" (nothing to post: no ticket,
// or no proof), "missing" (a proof that has no sheet), or sheetPostState's.
func laneSheetState(lane Lane) (state string, version int, spec string) {
	issue := laneIssue(lane)
	if issue == "" {
		return "none", 0, ""
	}
	spec = filepath.Join(sheetsDir(lane.Repo), issueFolder(issue), "proof.json")
	var proof *ProofState
	if e := loadState().Lanes[lane.key()]; e != nil {
		proof = e.Proof
	}
	if !exists(spec) {
		switch {
		case proof == nil, len(proof.Hosted) > 0:
			return "none", 0, spec
		}
		return "missing", 0, spec
	}
	state, version = sheetPostState(spec)
	return state, version, spec
}

// sheetGapText says why a sheet is not on its issue, "" when it is or owes nothing.
func sheetGapText(state string, version int, lane string) string {
	switch state {
	case "unposted":
		return fmt.Sprintf("proof sheet v%d was never posted: kitt proof sheet post", version)
	case "changed":
		return fmt.Sprintf("proof sheet v%d changed since it was posted: kitt proof sheet post", version)
	case "missing":
		return fmt.Sprintf("proof sheet missing: %s has a proof but no sheet: kitt proof sheet init, draw it, kitt proof sheet post", lane)
	}
	return ""
}

// sheetStatus says whether the sheet is on its issue. With --check and no sheet named it
// is the gate before a change leaves the machine: it exits 1 with a line that begins
// "proof sheet" when the lane owes a sheet that is not posted, and 0 outside a lane,
// without a ticket or without a proof. Any other trouble is an error of its own.
func sheetStatus(out io.Writer, args []string) error {
	rest, opts := flags(args, "check")
	var state, spec, laneName string
	var version int
	if len(rest) == 0 && opts["repo"] == "" {
		lane, err := findLane("")
		if err != nil {
			if opts["check"] != "" {
				return nil // not in a lane: nothing to post
			}
			return fail("name the sheet: a proof.json, its folder or an issue")
		}
		laneName = lane.Name
		state, version, spec = laneSheetState(lane)
	} else {
		p, err := findSheet(strings.Join(rest, " "), opts["repo"])
		if err != nil {
			return err
		}
		spec = p.Spec
		state, version = sheetPostState(spec)
	}
	switch state {
	case "posted":
		fmt.Fprintf(out, "proof sheet v%d is on the issue\n", version)
		return nil
	case "hosted":
		fmt.Fprintln(out, "the sheet is from a hosted database: never posted")
		return nil
	case "none":
		fmt.Fprintln(out, "no proof sheet is owed")
		return nil
	}
	msg := sheetGapText(state, version, laneName)
	if opts["check"] != "" {
		return fail("%s", msg)
	}
	fmt.Fprintln(out, msg)
	return nil
}

// sheetStale: the PNG is missing or older than its spec.
func sheetStale(png, spec string) bool {
	pi, err := os.Stat(png)
	if err != nil {
		return true
	}
	si, err := os.Stat(spec)
	return err != nil || si.ModTime().After(pi.ModTime())
}

// --- prune -----------------------------------------------------------------------

// proofFolder is a folder of proofs: a lane's runs, or an issue's sheet.
type proofFolder struct {
	Name   string // relative to the repo's proofs folder, as it is printed
	Path   string
	Issue  string
	Posted bool   // a sheet carried by a comment; a lane's runs count as posted
	Open   string // the lane that still exists, for a lane's folder
}

// proofIssueStates is swapped in tests: each issue's state from the repo's tracker.
var proofIssueStates = func(cfg RepoConfig, repoPath string, issues []string) (map[string]ticketState, error) {
	got := map[string]ticketState{}
	if len(issues) == 0 {
		return got, nil
	}
	if cfg.Tracker.linear() {
		states := linearTicketStates(issues, 0)
		if states == nil {
			return nil, fail("Linear did not answer")
		}
		return states, nil
	}
	var numbers []int
	for _, id := range issues {
		if n, err := strconv.Atoi(ghIssueNumber(id)); err == nil {
			numbers = append(numbers, n)
		}
	}
	states := githubIssueStates(repoPath, numbers, 0)
	if states == nil {
		return nil, fail("GitHub did not answer")
	}
	for n, is := range states {
		name, kind := "open", "todo"
		if is.State == "CLOSED" {
			name, kind = "closed", "done"
			if is.Reason == "NOT_PLANNED" {
				name, kind = "not planned", "canceled"
			}
		}
		got["#"+strconv.Itoa(n)] = ticketState{Name: name, Kind: kind}
	}
	return got, nil
}

// folderIssue is the issue a proofs folder belongs to, from its name: a sheet's
// folder is the issue (ENG-123, 412), a lane's begins with it (eng-123-..., 412-...).
func folderIssue(name string, sheet bool, cfg RepoConfig) string {
	if cfg.Tracker.linear() {
		team := strings.ToLower(cfg.Tracker.Team)
		m := regexp.MustCompile(`^(?i)` + regexp.QuoteMeta(team) + `-(\d+)(?:-|$)`).FindStringSubmatch(name)
		if m == nil || (sheet && name != strings.ToUpper(team)+"-"+m[1]) {
			return ""
		}
		return cfg.Tracker.Team + "-" + m[1]
	}
	m := regexp.MustCompile(`^(\d+)(?:-|$)`).FindStringSubmatch(name)
	if m == nil || (sheet && name != m[1]) {
		return ""
	}
	return "#" + m[1]
}

func proofFolders(repo RepoRef, cfg RepoConfig, state State) []proofFolder {
	root := filepath.Join(configDir(), "proofs", repo.Name)
	open := map[string]string{}
	for _, l := range state.Lanes {
		if l.Repo == repo.Name && isDir(l.Path) {
			open[l.Name] = l.Name
		}
	}
	var dirs []proofFolder
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "sheets" {
			continue
		}
		dirs = append(dirs, proofFolder{Name: e.Name(), Path: filepath.Join(root, e.Name()),
			Issue: folderIssue(e.Name(), false, cfg), Posted: true, Open: open[e.Name()]})
	}
	sheets, _ := os.ReadDir(filepath.Join(root, "sheets"))
	for _, e := range sheets {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(root, "sheets", e.Name())
		posted := false
		if data, err := os.ReadFile(filepath.Join(path, "proof.json")); err == nil {
			spec, _ := parseSheetSpec(data)
			posted = spec.Comment != ""
		}
		dirs = append(dirs, proofFolder{Name: "sheets/" + e.Name(), Path: path, Issue: folderIssue(e.Name(), true, cfg), Posted: posted})
	}
	return dirs
}

type prunePlan struct {
	Remove []proofFolder
	Keep   []struct {
		Dir    proofFolder
		Reason string
	}
}

// planPrune: a folder goes once its issue is done or canceled, since the tracker
// then holds the proof. Without an issue, of an open or unknown issue, of a lane
// that still exists, or a sheet never posted, it stays.
func planPrune(dirs []proofFolder, states map[string]ticketState) prunePlan {
	var plan prunePlan
	keep := func(d proofFolder, why string) {
		plan.Keep = append(plan.Keep, struct {
			Dir    proofFolder
			Reason string
		}{d, why})
	}
	for _, d := range dirs {
		st, known := states[d.Issue]
		switch {
		case d.Issue == "":
			keep(d, "no issue in the name")
		case d.Open != "":
			keep(d, "the lane is still there")
		case !known:
			keep(d, d.Issue+" not found")
		case st.Kind != "done" && st.Kind != "canceled":
			keep(d, d.Issue+" is "+st.Name)
		case !d.Posted:
			keep(d, "sheet never posted")
		default:
			plan.Remove = append(plan.Remove, d)
		}
	}
	return plan
}

func sheetPrune(out io.Writer, args []string) error {
	_, opts := flags(args, "dry-run")
	state := loadState()
	removed := 0
	for _, repo := range loadGlobal().Repos {
		if opts["repo"] != "" && repo.Name != opts["repo"] {
			continue
		}
		n, err := pruneRepo(out, repo, state, opts["dry-run"] != "", true)
		if err != nil {
			return err
		}
		removed += n
	}
	if removed == 0 {
		fmt.Fprintln(out, "no proofs of finished issues")
	}
	return nil
}

// autoPrune is [proof] prune: after kitt rm took lanes away, the proofs of the
// repo's finished issues go too. Off by default; a failure only says so, since
// the lanes are gone already.
func autoPrune(out io.Writer, repo RepoRef) {
	if !loadRepoConfig(repo.Path, "").Proof.Prune {
		return
	}
	if _, err := pruneRepo(out, repo, loadState(), false, false); err != nil {
		fmt.Fprintf(out, "proofs not pruned: %v\n", err)
	}
}

// pruneRepo removes one repo's proofs of done or canceled issues and says what it
// removed, and with showKept what it kept and why.
func pruneRepo(out io.Writer, repo RepoRef, state State, dryRun, showKept bool) (int, error) {
	if !isDir(filepath.Join(configDir(), "proofs", repo.Name)) {
		return 0, nil
	}
	cfg := loadRepoConfig(repo.Path, "")
	dirs := proofFolders(repo, cfg, state)
	var issues []string
	seen := map[string]bool{}
	for _, d := range dirs {
		if d.Issue != "" && !seen[d.Issue] {
			seen[d.Issue] = true
			issues = append(issues, d.Issue)
		}
	}
	if len(issues) == 0 {
		return 0, nil
	}
	sort.Strings(issues)
	states, err := proofIssueStates(cfg, repo.Path, issues)
	if err != nil {
		fmt.Fprintf(out, "%s: %s; nothing removed\n", repo.Name, err)
		return 0, nil
	}
	plan := planPrune(dirs, states)
	for _, d := range plan.Remove {
		verb := "removed"
		if dryRun {
			verb = "would remove"
		} else if err := os.RemoveAll(d.Path); err != nil {
			return 0, err
		}
		fmt.Fprintf(out, "%s  %s/%s  (%s is %s)\n", verb, repo.Name, d.Name, d.Issue, states[d.Issue].Name)
	}
	if showKept {
		for _, k := range plan.Keep {
			fmt.Fprintf(out, "kept     %s/%s  (%s)\n", repo.Name, k.Dir.Name, k.Reason)
		}
	}
	return len(plan.Remove), nil
}
