package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	sentinelToken = "sk-ant-oat01-SENTINELTOKEN0123456789"
	cloudSession  = "https://claude.ai/code/session_01ABC"
	firedFine     = `{"type":"routine_fire","claude_code_session_id":"session_01ABC","claude_code_session_url":"` + cloudSession + `"}`
	eng42         = `{"identifier":"ENG-42","title":"Empty state","url":"https://linear.app/x/issue/ENG-42","state":{"name":"Todo","type":"unstarted"}}`
)

// cloudWorld is a registered repo on "GitHub" whose default branch has a kitt.toml,
// a stand-in for the API, for Linear and for gh, and a token kitt keeps.
type cloudWorld struct {
	*laneWorld
	status  int
	reply   string
	header  map[string]string
	calls   []string
	request *http.Request
	issues  string // the nodes Linear answers a ticket's number with
	linked  string // and those it links to the first open pull request
}

func newCloudWorld(t *testing.T) *cloudWorld {
	t.Helper()
	w := &cloudWorld{laneWorld: newLaneWorld(t), status: 200, reply: firedFine, issues: eng42}

	// A folder whose path reads like GitHub's address is the remote.
	origin := filepath.Join(w.root, "github.com", "acme", "app.git")
	git(t, w.root, "clone", "-q", "--bare", w.origin, origin)
	git(t, w.repo, "remote", "set-url", "origin", filepath.ToSlash(origin))
	git(t, w.seed, "remote", "set-url", "origin", filepath.ToSlash(origin))
	w.push(linearToml)

	api := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.calls, w.request = append(w.calls, string(body)), r
		for k, v := range w.header {
			rw.Header().Set(k, v)
		}
		rw.WriteHeader(w.status)
		_, _ = io.WriteString(rw, w.reply)
	}))
	t.Cleanup(api.Close)
	oldAPI := cloudAPI
	cloudAPI = api.URL
	t.Cleanup(func() { cloudAPI = oldAPI })

	lin := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "attachmentsForURL") {
			_, _ = io.WriteString(rw, `{"data":{"p0":{"nodes":[`+w.linked+`]}}}`)
			return
		}
		_, _ = io.WriteString(rw, `{"data":{"issues":{"nodes":[`+w.issues+`]}}}`)
	}))
	t.Cleanup(lin.Close)
	oldLinear := linearEndpoint
	linearEndpoint = lin.URL
	t.Cleanup(func() { linearEndpoint = oldLinear })
	t.Setenv("LINEAR_API_KEY", sentinelKey)
	w.prs(`[]`)

	w.typed("https://api.anthropic.com/v1/claude_code/routines/trig_01XYZ/fire", sentinelToken)
	if out, err := w.run("login"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return w
}

// push puts a kitt.toml on the default branch at "GitHub", not into the checkout.
func (w *cloudWorld) push(toml string) {
	w.t.Helper()
	writeToml(w.t, w.seed, toml)
	git(w.t, w.seed, "add", "kitt.toml")
	git(w.t, w.seed, "commit", "-q", "-m", "kitt.toml")
	git(w.t, w.seed, "push", "-q", "origin", "main")
}

func (w *cloudWorld) prs(list string) {
	useFakeProgram(w.t, "gh", fakeProgram{Replies: []fakeReply{{"pr list", list}}})
}

// typed is what the person answers at the terminal.
func (w *cloudWorld) typed(line, hidden string) {
	old := cloudAsk
	cloudAsk.there = func() bool { return true }
	cloudAsk.line = func() (string, error) { return line, nil }
	cloudAsk.hidden = func() (string, error) { return hidden, nil }
	w.t.Cleanup(func() { cloudAsk = old })
}

// run is one `kitt cloud`: all it says, its error too. The token is never in it.
func (w *cloudWorld) run(args ...string) (string, error) {
	w.t.Helper()
	forgetLinked()
	var err error
	out := captureBoth(w.t, func() { err = cmdCloud(args) })
	if err != nil {
		out += err.Error()
	}
	if strings.Contains(out, "SENTINEL") {
		w.t.Errorf("kitt cloud %v printed a secret:\n%s", args, out)
	}
	return out, err
}

// refused runs a start that must not reach the API, and wants all of the words in what it says.
func (w *cloudWorld) refused(args []string, want ...string) {
	w.t.Helper()
	before := len(w.calls)
	out, err := w.run(args...)
	if err == nil || len(w.calls) != before {
		w.t.Fatalf("kitt cloud %v started: %v, %d calls\n%s", args, err, len(w.calls)-before, out)
	}
	for _, s := range want {
		if !strings.Contains(out, s) {
			w.t.Errorf("kitt cloud %v does not say %q:\n%s", args, s, out)
		}
	}
}

func (w *cloudWorld) starts(args ...string) string {
	w.t.Helper()
	before := len(w.calls)
	out, err := w.run(args...)
	if err != nil || len(w.calls) != before+1 || !strings.Contains(out, cloudSession) {
		w.t.Fatalf("kitt cloud %v: %v, %d calls\n%s", args, err, len(w.calls)-before, out)
	}
	return out
}

func TestCloudStartsARunAndPrintsItsLink(t *testing.T) {
	w := newCloudWorld(t)
	if out := w.starts("eng-42"); !strings.Contains(out, "ENG-42") || !strings.Contains(out, "Empty state") {
		t.Errorf("%s", out)
	}
	r := w.request
	if w.calls[0] != `{"text":"ENG-42"}` || r.Method != "POST" || r.URL.Path != "/v1/claude_code/routines/trig_01XYZ/fire" {
		t.Errorf("%s %s %s", r.Method, r.URL, w.calls[0])
	}
	if r.Header.Get("Authorization") != "Bearer "+sentinelToken || r.Header.Get("anthropic-version") == "" {
		t.Errorf("headers %v", r.Header)
	}
}

func TestCloudWarnsBeforeASecondStart(t *testing.T) {
	w := newCloudWorld(t)
	w.starts("ENG-42")
	w.refused([]string{"ENG-42"}, "was started", cloudSession, "kitt cloud ENG-42 --again")
	if out := w.starts("ENG-42", "--again"); !strings.Contains(out, "note: a run was started") {
		t.Errorf("--again still says what it goes past:\n%s", out)
	}

	// Another ticket is free, and so is this one when the start is long ago.
	w.issues = strings.ReplaceAll(eng42, "42", "43")
	w.starts("ENG-43")
	w.issues = eng42
	if err := writeJSON(cloudStartsFile("r"), map[string]cloudStart{"ENG-42": {At: time.Now().Add(-cloudRecent - time.Minute), URL: cloudSession}}); err != nil {
		t.Fatal(err)
	}
	w.starts("ENG-42")
}

func TestCloudWarnsOfALane(t *testing.T) {
	w := newCloudWorld(t)
	if err := w.new("eng-42-empty", "--branch", "tom/eng-42-empty"); err != nil {
		t.Fatal(err)
	}
	w.refused([]string{"ENG-42", "--repo", "r"}, "the lane eng-42-empty has it", "kitt cloud ENG-42 --again --repo r")
	w.starts("ENG-42", "--again")
}

func TestCloudWarnsOfAnOpenPullRequest(t *testing.T) {
	w := newCloudWorld(t)
	w.prs(`[{"number":7,"url":"https://github.com/acme/app/pull/7","state":"OPEN","headRefName":"claude/eng-42"}]`)
	w.refused([]string{"ENG-42"}, "pull request #7 is open", "--again")
	w.starts("ENG-42", "--again")

	// One whose branch says nothing, linked to the ticket in Linear.
	w = newCloudWorld(t)
	w.prs(`[{"number":8,"url":"https://github.com/acme/app/pull/8","state":"OPEN","headRefName":"fix-it"}]`)
	w.linked = `{"metadata":{"linkKind":"closes"},"issue":` + eng42 + `}`
	w.refused([]string{"ENG-42"}, "pull request #8 is open")
	w.linked = `{"metadata":{"linkKind":"closes"},"issue":` + strings.ReplaceAll(eng42, "42", "4") + `}`
	w.starts("ENG-42")

	// What GitHub did not say is not "none".
	w = newCloudWorld(t)
	useFakeProgram(t, "gh", fakeProgram{Exit: 1})
	w.refused([]string{"ENG-42"}, "could not be read", "--again")
}

func TestCloudChecksTheTicketAndTheRepo(t *testing.T) {
	w := newCloudWorld(t)
	w.refused([]string{"ENG-0"}, "no ticket number")
	w.refused([]string{"empty state"}, "no ticket number")
	w.refused([]string{"OPS-1"}, "not a ticket of r", "ENG")
	w.issues = ""
	w.refused([]string{"ENG-42"}, "Linear has no ticket ENG-42")
	w.issues = strings.Replace(eng42, `"Todo","type":"unstarted"`, `"Done","type":"completed"`, 1)
	w.refused([]string{"ENG-42"}, "ENG-42 is Done")
	w.issues = eng42

	// The kitt.toml at GitHub counts; the one in the checkout is no help.
	writeToml(t, w.repo, linearToml)
	w.push("name = \"r\"\n")
	w.refused([]string{"ENG-42"}, "main, the default branch", "linear", "/kitt:factory-setup")
	git(t, w.seed, "rm", "-q", "kitt.toml")
	git(t, w.seed, "commit", "-q", "-m", "none")
	git(t, w.seed, "push", "-q", "origin", "main")
	w.refused([]string{"ENG-42"}, "no kitt.toml", "/kitt:factory-setup")
}

// Without a Linear key the ticket is not looked up, and a run starts.
func TestCloudWithoutALinearKey(t *testing.T) {
	w := newCloudWorld(t)
	t.Setenv("LINEAR_API_KEY", "")
	if out := w.starts("ENG-42"); !strings.Contains(out, "was not looked up") {
		t.Errorf("%s", out)
	}
}

func TestCloudSaysWhatTheAPIRefused(t *testing.T) {
	apiError := func(message string) string {
		data, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": "x", "message": message}})
		return string(data)
	}
	w := newCloudWorld(t)
	for name, c := range map[string]struct {
		status int
		reply  string
		header map[string]string
		want   []string
		kept   bool // it may have started, so the next start is warned
	}{
		"token":      {401, apiError("bad token " + sentinelToken), nil, []string{"token does not fit", "kitt cloud login"}, false},
		"paused":     {400, apiError("The routine is paused."), nil, []string{"paused", "routines/trig_01XYZ"}, false},
		"limit":      {429, apiError("hourly limit for " + sentinelToken), map[string]string{"Retry-After": "600"}, []string{"limit", "in 10 min", "[token]"}, false},
		"gone":       {404, apiError("no"), nil, []string{"not there any more", "/kitt:factory-setup"}, false},
		"no access":  {403, apiError("no"), nil, []string{"may not start"}, false},
		"other":      {400, apiError("\x1b[31modd"), nil, []string{"refused", "400 odd"}, false},
		"overloaded": {503, `x`, nil, []string{"overloaded"}, false},
		"redirect":   {302, ``, map[string]string{"Location": "/elsewhere"}, []string{"302"}, false},
		"broken":     {500, apiError("oops"), nil, []string{"may have started", cloudSessionsPage}, true},
		"no link":    {200, `{}`, nil, []string{"without a link", "may have started"}, true},
		"odd link":   {200, `{"claude_code_session_url":"https://evil.example/x"}`, nil, []string{"without a link"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			_ = os.Remove(cloudStartsFile("r"))
			w.calls, w.status, w.reply, w.header = nil, c.status, c.reply, c.header
			out, err := w.run("ENG-42")
			if err == nil || len(w.calls) != 1 {
				t.Fatalf("%v, %d calls\n%s", err, len(w.calls), out)
			}
			for _, s := range c.want {
				if !strings.Contains(out, s) {
					t.Errorf("does not say %q:\n%s", s, out)
				}
			}
			w.status, w.reply, w.header = 200, firedFine, nil
			if c.kept {
				w.refused([]string{"ENG-42"}, "without a link", "--again")
			} else {
				w.starts("ENG-42")
			}
		})
	}

	_ = os.Remove(cloudStartsFile("r"))
	good := cloudAPI
	cloudAPI = "http://127.0.0.1:1"
	w.refused([]string{"ENG-42"}, "not reached")
	cloudAPI = good
	w.starts("ENG-42")
}

func TestCloudRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	for value, want := range map[string]string{
		"": "Try again later", "soon": "Try again later", "30": "Try again in 1 min", "3600": "Try again in 60 min",
		now.Add(5 * time.Minute).Format(http.TimeFormat): "Try again in 5 min",
	} {
		if got := retryAfter(value, now); got != want {
			t.Errorf("%q: %q, want %q", value, got, want)
		}
	}
}

func TestCloudLogin(t *testing.T) {
	w := newCloudWorld(t)
	path := cloudFile("r")
	if out, err := w.run(); err != nil || !strings.Contains(out, "acme/app") || !strings.Contains(out, "trig_01XYZ") || !strings.Contains(out, path) {
		t.Errorf("%v\n%s", err, out)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", info, err)
	}
	// Nothing of it is in the repo, nor in anything else kitt keeps.
	w.starts("ENG-42")
	_ = filepath.WalkDir(w.root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && p != path {
			if data, _ := os.ReadFile(p); strings.Contains(string(data), sentinelToken) {
				t.Errorf("the token is in %s", p)
			}
		}
		return nil
	})

	kept, _ := os.ReadFile(path)
	fire := "https://api.anthropic.com/v1/claude_code/routines/trig_02/fire"
	for name, typed := range map[string][2]string{
		"the token as the address": {sentinelToken, ""},
		"another host":             {"https://evil.example/v1/claude_code/routines/trig_02/fire", sentinelToken},
		"a path in the task":       {"https://api.anthropic.com/v1/claude_code/routines/../x/fire", sentinelToken},
		"no token":                 {fire, ""},
		"the address as the token": {fire, fire},
		"two words":                {fire, sentinelToken + " " + sentinelToken},
	} {
		w.typed(typed[0], typed[1])
		if out, err := w.run("login"); err == nil || !strings.Contains(out, "nothing was kept") {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
	// Nor as an argument, nor from a pipe.
	w.refused([]string{sentinelToken}, "no ticket number")
	w.refused([]string{"login", sentinelToken}, "usage")
	w.refused([]string{"login", "--token", sentinelToken}, "no such option")
	cloudAsk.there = func() bool { return false }
	w.refused([]string{"login"}, "typed by you alone")
	if now, _ := os.ReadFile(path); string(now) != string(kept) {
		t.Error("a refused login changed what was kept")
	}
}

func TestCloudNotSetUp(t *testing.T) {
	w := newCloudWorld(t)
	// The repo's name now stands for another repo: its ticket does not go to the old one's task.
	other := cloudAccess{GitHub: "acme/other", Task: "trig_1", Token: sentinelToken}
	if err := writeJSON(cloudFile("r"), other); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		w.refused([]string{"ENG-42"}, "chmod 600")
		_ = os.Chmod(cloudFile("r"), 0o600)
	}
	w.refused([]string{"ENG-42"}, "acme/other", "acme/app", "kitt cloud login")
	if err := os.Remove(cloudFile("r")); err != nil {
		t.Fatal(err)
	}
	w.refused([]string{"ENG-42", "--repo", "r"}, "/kitt:factory-setup", "kitt cloud login --repo r")
}

func TestReadTypedLeavesTheNextLine(t *testing.T) {
	r := strings.NewReader("address\r\ntoken\n")
	line, err := readTyped(r)
	rest, _ := io.ReadAll(r)
	if err != nil || strings.TrimSpace(line) != "address" || string(rest) != "token\n" {
		t.Errorf("%q %v, left %q", line, err, rest)
	}
}

// Linear's button runs kitt outside the repo: the ticket's team picks it.
func TestCloudFromLinearsButton(t *testing.T) {
	w := newCloudWorld(t)
	other := filepath.Join(w.root, "other")
	git(t, w.root, "init", "-q", "-b", "main", other)
	writeToml(t, other, strings.ReplaceAll(linearToml, "ENG", "OPS"))
	writeToml(t, w.repo, linearToml)
	repos := []RepoRef{{Name: "other", Path: other}, {Name: "r", Path: w.repo}}
	if err := saveGlobal(Global{Repos: repos}); err != nil {
		t.Fatal(err)
	}
	t.Chdir(w.root)
	o := useOpener(t, false)

	w.starts("ENG-42", "--open")
	if len(o.pages) != 1 || o.pages[0] != cloudSession {
		t.Errorf("opened %v", o.pages)
	}
	// The window's hints work from where it is, and nothing opens for a refusal.
	w.refused([]string{"ENG-42", "--open"}, cloudSession, "kitt cloud ENG-42 --again --repo r")
	w.refused([]string{"OPS-1", "--open"}, "not set up for other", "/kitt:factory-setup", "kitt cloud login --repo other")
	w.refused([]string{"NEW-1", "--open"}, "no registered repo has the Linear team NEW", "kitt repo add")
	w.refused([]string{"", "--open"}, "no ticket number")
	w.refused([]string{"--open"}, "usage")
	if len(o.pages) != 1 {
		t.Errorf("opened %v", o.pages)
	}

	// In another repo the team still picks; --repo is taken at its word.
	t.Chdir(other)
	w.starts("ENG-42", "--again")
	w.refused([]string{"ENG-42", "--repo", "other"}, "not set up for other")

	// Two repos with the team: the one kitt is called in, else the person says.
	writeToml(t, other, linearToml)
	w.refused([]string{"ENG-42"}, "not set up for other")
	t.Chdir(w.root)
	w.refused([]string{"ENG-42"}, "several registered repos", "other, r", "--repo")
}
