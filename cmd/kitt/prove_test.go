package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestJourneyConfig(t *testing.T) {
	cfg := configFrom(t, "[[journey]]\nname = \"plan-week\"\nrun = \"maestro test flow.yaml\"\nnote = \"the week as an athlete sees it\"\n[journey.env]\nUSER = \"athlete-{slot}\"\n[[journey]]\nname = \"other\"\nrun = \"true\"\n")
	if cfg.JourneyErr != nil || len(cfg.Journeys) != 2 {
		t.Fatalf("%+v %v", cfg.Journeys, cfg.JourneyErr)
	}
	j := cfg.Journeys[0]
	if j.Name != "plan-week" || j.Run != "maestro test flow.yaml" || j.Note != "the week as an athlete sees it" || j.Env["USER"] != "athlete-{slot}" {
		t.Fatalf("%+v", j)
	}
	for name, tc := range map[string]struct{ toml, want string }{
		"unknown key": {"[[journey]]\nname = \"a\"\nrun = \"x\"\nshots = \"d\"\n", "shots"},
		"duplicate":   {"[[journey]]\nname = \"a\"\nrun = \"x\"\n[[journey]]\nname = \"a\"\nrun = \"y\"\n", "twice"},
		"no run":      {"[[journey]]\nname = \"a\"\n", "needs `run`"},
		"no name":     {"[[journey]]\nrun = \"x\"\n", "needs `name`"},
	} {
		t.Run(name, func(t *testing.T) {
			bad := configFrom(t, tc.toml)
			if bad.JourneyErr == nil || !strings.Contains(bad.JourneyErr.Error(), tc.want) || !strings.Contains(bad.JourneyErr.Error(), "[[journey]]") {
				t.Fatalf("%v, want %q", bad.JourneyErr, tc.want)
			}
		})
	}
}

// proveWorld is a lane with a journey that writes two PNGs, a fake screenshot, and the state of the proof.
func proveWorld(t *testing.T, toml string) (Lane, RepoConfig) {
	t.Helper()
	lane, cfg := testLane(t, toml)
	old, oldHas := proveScreenshot, proveHasDevice
	proveScreenshot = func(Lane, RepoConfig) ([]byte, error) { return []byte("PNG-final"), nil }
	proveHasDevice = func(Lane, RepoConfig) bool { return true }
	t.Cleanup(func() { proveScreenshot, proveHasDevice = old, oldHas })
	return lane, cfg
}

func setTicket(t *testing.T, lane Lane, ticket string, issue int) {
	t.Helper()
	if err := updateState(func(s *State) {
		e := s.laneEntry(lane)
		e.Ticket, e.Issue = ticket, issue
	}); err != nil {
		t.Fatal(err)
	}
}

func proofOfLane(lane Lane) *ProofState {
	if e := loadState().Lanes[lane.key()]; e != nil {
		return e.Proof
	}
	return nil
}

var twoShots = `[[journey]]
name = "plan-week"
note = "the week as an athlete sees it"
run = ` + tomlLine("write", "{shots}/b-second.png", "one", "write", "{shots}/a-first.png", "two", "write", "{shots}/notes.txt", "x",
	"env", "WHO", "print", "in {lane}", "print", "journey-output") + `
[journey.env]
WHO = "athlete-{slot}"
`

func TestProveRunsTheJourneyAndCollectsItsShotsInOrder(t *testing.T) {
	lane, _ := proveWorld(t, twoShots)
	var out bytes.Buffer
	if err := proveLane(&out, lane, "plan-week", map[string]string{"no-post": "true"}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	p := proofOfLane(lane)
	if p == nil || p.Status != "pass" || p.Shots != 3 {
		t.Fatalf("proof %+v", p)
	}
	entries, _ := os.ReadDir(p.Dir)
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".png") {
			names = append(names, e.Name())
		}
	}
	want := []string{"01-a-first.png", "02-b-second.png", "03-plan-week-final-screen.png"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("shots %v, want %v: name order, then the final screen", names, want)
	}
	if data, _ := os.ReadFile(filepath.Join(p.Dir, "01-a-first.png")); string(data) != "two" {
		t.Fatalf("a-first holds %q", data)
	}
	for _, line := range []string{"the week as an athlete sees it", "athlete-2", "in " + lane.Name, "journey-output"} {
		if !strings.Contains(p.Note, line) {
			t.Errorf("the note lacks %q:\n%s", line, p.Note)
		}
	}
}

func TestProveShotsDirectoryIsFreshAndOutsideTheRepo(t *testing.T) {
	lane, _ := proveWorld(t, "[[journey]]\nname = \"j\"\nrun = \"echo {shots} > where.txt\"\n")
	for i := 0; i < 2; i++ {
		if err := proveLane(&bytes.Buffer{}, lane, "j", map[string]string{"no-post": "true"}); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(filepath.Join(lane.Path, "where.txt"))
	dir := strings.TrimSpace(string(data))
	if within(dir, lane.Path) || !within(dir, configDir()) {
		t.Fatalf("{shots} is %q: it belongs in kitt's folder, not the repo", dir)
	}
}

func TestProveFailsOnANonZeroExitAndReleasesTheStack(t *testing.T) {
	lane, _ := proveWorld(t, "[stack]\nmode = \"single\"\n[[journey]]\nname = \"j\"\nrun = "+tomlLine("write", "{shots}/s.png", "x", "print", "it broke here", "exit", "3")+"\n")
	var out bytes.Buffer
	err := proveLane(&out, lane, "j", map[string]string{"no-post": "true"})
	if err == nil || !strings.Contains(err.Error(), "fail") {
		t.Fatalf("a failing journey is a failing command: %v", err)
	}
	p := proofOfLane(lane)
	if p.Status != "fail" || p.Shots != 2 || !strings.Contains(p.Note, "it broke here") {
		t.Fatalf("%+v", p)
	}
	if held, ok := readLease(lane.Repo); ok && held.Kind == "hard" {
		t.Fatalf("the hard lease is still held: %+v", held)
	}
}

func TestProveEndsTheProofWhenTheJourneyCannotStart(t *testing.T) {
	lane, _ := proveWorld(t, "[stack]\nmode = \"single\"\n[[journey]]\nname = \"j\"\nrun = \"{db:NOPE}\"\n")
	err := proveLane(&bytes.Buffer{}, lane, "j", map[string]string{"no-post": "true"})
	if err == nil {
		t.Fatal("a journey that cannot be filled fails")
	}
	if p := proofOfLane(lane); p == nil || p.Status == "running" {
		t.Fatalf("a proof left running holds the emulator: %+v", p)
	}
	if held, ok := readLease(lane.Repo); ok && held.Kind == "hard" {
		t.Fatal("the hard lease is still held")
	}
}

func TestProveUnknownJourneyNamesTheOnesThereAre(t *testing.T) {
	lane, _ := proveWorld(t, twoShots)
	err := proveLane(&bytes.Buffer{}, lane, "nope", map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "plan-week") {
		t.Fatalf("%v", err)
	}
	if p := proofOfLane(lane); p != nil {
		t.Fatalf("nothing began: %+v", p)
	}
}

func TestProveKeepDBAndHostedPassThroughToProofBegin(t *testing.T) {
	toml := "[db]\nkind = \"supabase\"\n[[journey]]\nname = \"j\"\nrun = " + tomlLine() + "\n"
	for _, keep := range []bool{false, true} {
		lane, _ := proveWorld(t, toml)
		f := localFake()
		useFake(t, f)
		var got map[string]string
		old := proofBeginFn
		proofBeginFn = func(l Lane, opts map[string]string) error { got = opts; return old(l, opts) }
		opts := map[string]string{"no-post": "true", "hosted": "true"}
		if keep {
			opts["keep-db"] = "true"
		}
		if err := proveLane(&bytes.Buffer{}, lane, "j", opts); err != nil {
			t.Fatal(err)
		}
		proofBeginFn = old
		resets := 0
		for _, c := range f.calls {
			if c == "reset" {
				resets++
			}
		}
		if got["hosted"] == "" || (got["keep-db"] != "") != keep || (resets == 1) == keep {
			t.Fatalf("keep=%v: begin got %v, %d resets", keep, got, resets)
		}
	}
}

func TestProveFillsDBValuesButNeverShowsThem(t *testing.T) {
	lane, _ := proveWorld(t, "[db]\nkind = \"supabase\"\n[[journey]]\nname = \"j\"\nrun = "+tomlLine("write", "url.txt", "{db:DB_URL}", "print", "{db:DB_URL}")+"\n")
	useFake(t, localFake())
	var out bytes.Buffer
	if err := proveLane(&out, lane, "j", map[string]string{"no-post": "true"}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(lane.Path, "url.txt")); strings.TrimSpace(string(data)) != localDBURL {
		t.Fatalf("url.txt %q", data)
	}
	if p := proofOfLane(lane); strings.Contains(p.Note, "pw@") || strings.Contains(out.String(), "pw@") {
		t.Fatalf("a database value was shown:\n%s\n%s", p.Note, out.String())
	}
}

// --- posting ----------------------------------------------------------------------

type linearWorld struct {
	mu      sync.Mutex
	queries []string
	vars    []map[string]any
	puts    map[string]string
	putHdr  []http.Header
	failUp  bool
}

const signedQuery = "X-Goog-Signature=SECRETSIG123"

func newLinearWorld(t *testing.T) *linearWorld {
	t.Helper()
	w := &linearWorld{puts: map[string]string{}}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if r.Method == http.MethodPut {
			body := new(bytes.Buffer)
			_, _ = body.ReadFrom(r.Body)
			w.puts[r.URL.Path] = body.String()
			w.putHdr = append(w.putHdr, r.Header.Clone())
			return
		}
		var call linearCall
		_ = json.NewDecoder(r.Body).Decode(&call)
		w.queries = append(w.queries, call.Query)
		w.vars = append(w.vars, call.Variables)
		switch {
		case strings.Contains(call.Query, "fileUpload"):
			if w.failUp {
				_, _ = rw.Write([]byte(`{"errors":[{"message":"upload refused for ` + srv.URL + `/put/x?` + signedQuery + `"}]}`))
				return
			}
			n := len(w.puts) + len(w.queries)
			path := "/put/" + string(rune('a'+n))
			_ = json.NewEncoder(rw).Encode(map[string]any{"data": map[string]any{"fileUpload": map[string]any{"success": true, "uploadFile": map[string]any{
				"uploadUrl": srv.URL + path + "?" + signedQuery, "assetUrl": "https://uploads.linear.app/asset" + path + ".png",
				"headers": []map[string]string{{"key": "x-goog-meta-a", "value": "v"}}}}}})
		case strings.Contains(call.Query, "commentCreate"):
			_, _ = rw.Write([]byte(`{"data":{"commentCreate":{"success":true}}}`))
		default:
			_, _ = rw.Write([]byte(`{"data":{"issue":{"id":"uuid-1","identifier":"ENG-1","title":"t","state":{"name":"Todo"},"labels":{"nodes":[]}}}}`))
		}
	}))
	t.Cleanup(srv.Close)
	old := linearEndpoint
	linearEndpoint = srv.URL
	t.Cleanup(func() { linearEndpoint = old })
	return w
}

func useLinearTracker(t *testing.T) {
	t.Helper()
	old := trackerFor
	trackerFor = func(RepoConfig, string) (tracker, error) { return newLinear(sentinelKey, "ENG"), nil }
	t.Cleanup(func() { trackerFor = old })
}

func TestProvePostsOneCommentWithTheUploadedShots(t *testing.T) {
	lane, _ := proveWorld(t, twoShots)
	setTicket(t, lane, "ENG-1", 0)
	w := newLinearWorld(t)
	useLinearTracker(t)
	var out bytes.Buffer
	if err := proveLane(&out, lane, "plan-week", map[string]string{}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	uploads, comments := 0, 0
	var body string
	for i, q := range w.queries {
		switch {
		case strings.Contains(q, "fileUpload"):
			uploads++
			if w.vars[i]["contentType"] != "image/png" || !strings.HasSuffix(w.vars[i]["filename"].(string), ".png") || w.vars[i]["size"] == nil {
				t.Errorf("upload variables %v", w.vars[i])
			}
		case strings.Contains(q, "commentCreate"):
			comments++
			body, _ = w.vars[i]["body"].(string)
		}
	}
	if uploads != 3 || len(w.puts) != 3 || comments != 1 {
		t.Fatalf("%d uploads, %d puts, %d comments", uploads, len(w.puts), comments)
	}
	for _, h := range w.putHdr {
		if h.Get("x-goog-meta-a") != "v" || h.Get("Authorization") != "" {
			t.Fatalf("the upload takes the headers it was given, and never the API key: %v", h)
		}
	}
	if strings.Count(body, "https://uploads.linear.app/asset/put/") != 3 {
		t.Fatalf("the comment carries the three asset URLs:\n%s", body)
	}
	for _, want := range []string{"pass", "plan-week", "the week as an athlete sees it", "![", "3 shots"} {
		if !strings.Contains(body, want) {
			t.Errorf("the comment lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(out.String(), sentinelKey) || strings.Contains(out.String(), "SECRETSIG") || strings.Contains(body, "SECRETSIG") {
		t.Fatalf("a key or a signature was shown:\n%s", out.String())
	}
}

func TestProvePostingFailureWarnsAndKeepsTheProof(t *testing.T) {
	lane, _ := proveWorld(t, twoShots)
	setTicket(t, lane, "ENG-1", 0)
	w := newLinearWorld(t)
	w.failUp = true
	useLinearTracker(t)
	var out bytes.Buffer
	if err := proveLane(&out, lane, "plan-week", map[string]string{}); err != nil {
		t.Fatalf("a posting failure does not fail the proof: %v", err)
	}
	if p := proofOfLane(lane); p.Status != "pass" {
		t.Fatalf("%+v", p)
	}
	text := out.String()
	if !strings.Contains(text, "warning") || strings.Contains(text, "SECRETSIG") || strings.Contains(text, sentinelKey) {
		t.Fatalf("a warning, without the signed address:\n%s", text)
	}
}

func TestProveNoPostAndNoTicketPostNothing(t *testing.T) {
	lane, _ := proveWorld(t, twoShots)
	f := &fakeTracker{}
	useTracker(t, f)
	setTicket(t, lane, "ENG-1", 0)
	if err := proveLane(&bytes.Buffer{}, lane, "plan-week", map[string]string{"no-post": "true"}); err != nil || len(f.notes) != 0 {
		t.Fatalf("--no-post: %v %v", err, f.notes)
	}
	setTicket(t, lane, "", 0)
	if err := proveLane(&bytes.Buffer{}, lane, "plan-week", map[string]string{}); err != nil || len(f.notes) != 0 {
		t.Fatalf("no ticket: %v %v", err, f.notes)
	}
}

func TestProveGitHubCommentsVerdictAndNoteAndSaysImagesStayLocal(t *testing.T) {
	lane, _ := proveWorld(t, twoShots)
	setTicket(t, lane, "", 412)
	f := &fakeTracker{}
	useTracker(t, f)
	var out bytes.Buffer
	if err := proveLane(&out, lane, "plan-week", map[string]string{}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if len(f.notes) != 1 || f.notes[0][0] != "412" {
		t.Fatalf("one comment on the issue: %v", f.notes)
	}
	body := f.notes[0][1]
	for _, want := range []string{"pass", "plan-week", "the week as an athlete sees it", "stay local", "3 shots"} {
		if !strings.Contains(body, want) {
			t.Errorf("the comment lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "![") {
		t.Errorf("GitHub gets no images:\n%s", body)
	}
}

func nestedShots(exit string) string {
	early, late := "{shots}/2026-11-29_100000/flow/screenshots/", "{shots}/2026-11-29_110000/flow/screenshots/"
	return "[[journey]]\nname = \"plan-week\"\nrun = " + tomlLine("write", late+"step-001-again.png", "3", "write", early+"step-011-mid.png", "2",
		"write", early+"step-001-early.png", "1", "write", early+"log.txt", "x", "write", "where.txt", "{shots}", "exit", exit) + "\n"
}

func TestProveCollectsPNGsFromNestedFoldersInPathOrder(t *testing.T) {
	lane, _ := proveWorld(t, nestedShots("0"))
	if err := proveLane(&bytes.Buffer{}, lane, "plan-week", map[string]string{"no-post": "true"}); err != nil {
		t.Fatal(err)
	}
	p := proofOfLane(lane)
	entries, _ := os.ReadDir(p.Dir)
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".png") {
			names = append(names, e.Name())
		}
	}
	want := []string{"01-step-001-early.png", "02-step-011-mid.png", "03-step-001-again.png", "04-plan-week-final-screen.png"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("shots %v, want %v: the dated folders keep their order, labels are the file names", names, want)
	}
	if data, _ := os.ReadFile(filepath.Join(p.Dir, "03-step-001-again.png")); string(data) != "3" {
		t.Fatalf("holds %q", data)
	}
	where, _ := os.ReadFile(filepath.Join(lane.Path, "where.txt"))
	if dir := strings.TrimSpace(string(where)); exists(dir) {
		t.Fatalf("after a pass {shots} is removed: %s", dir)
	}
}

func TestProveKeepsTheShotsDirectoryOfAFailedJourneyAndNamesIt(t *testing.T) {
	lane, _ := proveWorld(t, nestedShots("1"))
	var out bytes.Buffer
	err := proveLane(&out, lane, "plan-week", map[string]string{"no-post": "true"})
	if err == nil {
		t.Fatal("the journey failed")
	}
	where, _ := os.ReadFile(filepath.Join(lane.Path, "where.txt"))
	dir := filepath.FromSlash(strings.TrimSpace(string(where))) // a line gets {shots} with slashes
	if !exists(filepath.Join(dir, "2026-11-29_100000", "flow", "screenshots", "step-001-early.png")) {
		t.Fatalf("the failure's files must survive in %s", dir)
	}
	if !strings.Contains(err.Error(), dir) && !strings.Contains(out.String(), dir) {
		t.Fatalf("the directory %s is named neither in the error (%v) nor the output:\n%s", dir, err, out.String())
	}
	if !strings.Contains(err.Error(), dir) {
		t.Fatalf("the failure message names it: %v", err)
	}
	if p := proofOfLane(lane); p.Shots != 4 {
		t.Fatalf("the shots of a failed journey are in the proof too: %+v", p)
	}
}

func TestProveHostedNeverPostsAndSaysSo(t *testing.T) {
	lane, _ := proveWorld(t, twoShots)
	setTicket(t, lane, "ENG-1", 0)
	w := newLinearWorld(t)
	useLinearTracker(t)
	var out bytes.Buffer
	if err := proveLane(&out, lane, "plan-week", map[string]string{"hosted": "true"}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if len(w.queries) != 0 || len(w.puts) != 0 {
		t.Fatalf("a hosted proof uploads nothing and comments nothing: %v", w.queries)
	}
	if !strings.Contains(out.String(), "hosted proof: the shots and the note are not posted") {
		t.Fatalf("the output says so:\n%s", out.String())
	}
}

func TestPostProofSkipsAProofStampedHosted(t *testing.T) {
	lane, _ := proveWorld(t, twoShots)
	setTicket(t, lane, "ENG-1", 0)
	f := &fakeTracker{}
	useTracker(t, f)
	postProof(&bytes.Buffer{}, lane, RepoConfig{}, Journey{Name: "j"}, ProofState{Status: "pass", Hosted: []HostedUse{{Host: "db.abc.supabase.co"}}})
	if len(f.notes) != 0 {
		t.Fatalf("a proof made against a hosted database is never posted: %v", f.notes)
	}
}

func TestProveScrubsDBValuesAndTheTrackerKeyFromNoteAndComment(t *testing.T) {
	t.Setenv("LINEAR_API_KEY", sentinelKey)
	lane, _ := proveWorld(t, "[db]\nkind = \"supabase\"\n[[journey]]\nname = \"j\"\nrun = "+tomlLine("print", "db {db:DB_URL}", "env", "LINEAR_API_KEY", "exit", "1")+"\nnote = \"shows the week\"\n")
	useFake(t, localFake())
	setTicket(t, lane, "ENG-1", 0)
	f := &fakeTracker{}
	useTracker(t, f)
	var out bytes.Buffer
	_ = proveLane(&out, lane, "j", map[string]string{})
	p := proofOfLane(lane)
	if len(f.notes) != 1 {
		t.Fatalf("one comment: %v", f.notes)
	}
	for name, text := range map[string]string{"proof note": p.Note, "comment": f.notes[0][1], "output": out.String()} {
		if strings.Contains(text, localDBURL) || strings.Contains(text, "pw@") || strings.Contains(text, sentinelKey) {
			t.Errorf("%s leaks a database value or the tracker key:\n%s", name, text)
		}
	}
	if !strings.Contains(p.Note, "[LINEAR_API_KEY]") {
		t.Errorf("the journey printed the tracker key, which shows as its name:\n%s", p.Note)
	}
	if !strings.Contains(p.Note, "{db:DB_URL}") {
		t.Errorf("the database value shows as its key:\n%s", p.Note)
	}
}
