package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeTracker is the tracker boundary for every test above the HTTP layer.
type fakeTracker struct {
	issues   map[string]Issue
	listed   []Issue
	listedIn []string
	moved    [][2]string
	moveErr  error
	notes    [][2]string
}

func (f *fakeTracker) kind() string { return "fake" }
func (f *fakeTracker) issue(id string) (Issue, error) {
	if it, ok := f.issues[id]; ok {
		return it, nil
	}
	return Issue{}, fail("no issue %s", id)
}
func (f *fakeTracker) list(state string) ([]Issue, error) {
	f.listedIn = append(f.listedIn, state)
	return f.listed, nil
}
func (f *fakeTracker) setState(id, state string) error {
	f.moved = append(f.moved, [2]string{id, state})
	return f.moveErr
}
func (f *fakeTracker) comment(id, body string) error {
	f.notes = append(f.notes, [2]string{id, body})
	return nil
}

// useTracker makes every repo's tracker the fake.
func useTracker(t *testing.T, f *fakeTracker) {
	t.Helper()
	old := trackerFor
	trackerFor = func(RepoConfig, string) (tracker, error) { return f, nil }
	t.Cleanup(func() { trackerFor = old })
}

func noTracker(t *testing.T) {
	t.Helper()
	old := trackerFor
	trackerFor = func(cfg RepoConfig, dir string) (tracker, error) {
		if cfg.Tracker.Kind == "linear" {
			t.Fatal("a repo with no [tracker] asked for a tracker")
		}
		return old(cfg, dir)
	}
	t.Cleanup(func() { trackerFor = old })
}

const linearToml = "[tracker]\nkind = \"linear\"\nteam = \"ENG\"\n"

func writeToml(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "kitt.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTrackerConfig(t *testing.T) {
	cfg := configFrom(t, "name = \"example-app\"\n")
	if cfg.TrackerErr != nil || cfg.Tracker.Kind != "github" {
		t.Fatalf("no [tracker] is github: %+v %v", cfg.Tracker, cfg.TrackerErr)
	}
	cfg = configFrom(t, linearToml)
	if cfg.TrackerErr != nil || cfg.Tracker.Team != "ENG" || cfg.Tracker.Ready != "Todo" || cfg.Tracker.Started != "In Progress" {
		t.Fatalf("linear defaults: %+v %v", cfg.Tracker, cfg.TrackerErr)
	}
	cfg = configFrom(t, "[tracker]\nkind = \"linear\"\nteam = \"ENG\"\nready = \"Ready\"\nstarted = \"Doing\"\n")
	if cfg.Tracker.Ready != "Ready" || cfg.Tracker.Started != "Doing" {
		t.Fatalf("states given: %+v", cfg.Tracker)
	}
	for name, tc := range map[string]struct{ toml, want string }{
		"unknown key":       {"[tracker]\nkind = \"linear\"\nteam = \"ENG\"\ntoken = \"x\"\n", "token"},
		"no team":           {"[tracker]\nkind = \"linear\"\n", "needs `team`"},
		"unknown kind":      {"[tracker]\nkind = \"jira\"\n", "not known"},
		"github with team":  {"[tracker]\nkind = \"github\"\nteam = \"ENG\"\n", "only for kind = \"linear\""},
		"team without kind": {"[tracker]\nteam = \"ENG\"\n", "only for kind = \"linear\""},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := configFrom(t, tc.toml)
			if cfg.TrackerErr == nil || !strings.Contains(cfg.TrackerErr.Error(), tc.want) {
				t.Fatalf("error %v, want it to say %q", cfg.TrackerErr, tc.want)
			}
			if !strings.Contains(cfg.TrackerErr.Error(), "[tracker]") {
				t.Fatalf("error does not name the section: %v", cfg.TrackerErr)
			}
		})
	}
}

// --- the token ---------------------------------------------------------------

const sentinelKey = "lin_api_SENTINELKEY0123456789"

func TestLinearKeySources(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	t.Setenv("LINEAR_API_KEY", "")

	_, _, err := linearKey()
	if err == nil || !strings.Contains(err.Error(), "LINEAR_API_KEY") || !strings.Contains(err.Error(), "kitt tracker login") {
		t.Fatalf("missing key must say how to set it: %v", err)
	}

	if err := saveLinearKey(sentinelKey + "\n"); err != nil {
		t.Fatal(err)
	}
	key, source, err := linearKey()
	if err != nil || key != sentinelKey || source != linearKeyFile() {
		t.Fatalf("file: %q %q %v", key, source, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(linearKeyFile()); info.Mode().Perm() != 0o600 {
			t.Fatalf("the key file is %v, want 0600", info.Mode().Perm())
		}
		if err := os.Chmod(linearKeyFile(), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := linearKey(); err == nil || !strings.Contains(err.Error(), "chmod 600") || strings.Contains(err.Error(), sentinelKey) {
			t.Fatalf("a key file others can read is refused, without printing the key: %v", err)
		}
		_ = os.Chmod(linearKeyFile(), 0o600)
	}

	t.Setenv("LINEAR_API_KEY", "lin_api_FROMENV")
	key, source, err = linearKey()
	if err != nil || key != "lin_api_FROMENV" || source != "LINEAR_API_KEY" {
		t.Fatalf("the environment wins: %q %q %v", key, source, err)
	}
}

func TestTrackerCommandNeverPrintsTheKey(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	t.Setenv("LINEAR_API_KEY", sentinelKey)
	dir := t.TempDir()
	writeToml(t, dir, linearToml)
	cfg := loadRepoConfig(dir, dir)
	text := describeTracker(cfg)
	if strings.Contains(text, sentinelKey) || !strings.Contains(text, "LINEAR_API_KEY") || !strings.Contains(text, "ENG") {
		t.Fatalf("describeTracker:\n%s", text)
	}
}

func TestReadKeyTakesOneLine(t *testing.T) {
	got, err := readKey(strings.NewReader("  " + sentinelKey + "  \nmore\n"))
	if err != nil || got != sentinelKey {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := readKey(strings.NewReader("\n")); err == nil {
		t.Fatal("an empty key is refused")
	}
}

// --- Linear over HTTP ----------------------------------------------------------

type linearCall struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// linearServer answers each request with the next reply and records the calls.
func linearServer(t *testing.T, replies ...string) (*[]linearCall, *[]string) {
	t.Helper()
	var calls []linearCall
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call linearCall
		_ = json.NewDecoder(r.Body).Decode(&call)
		calls = append(calls, call)
		auth = append(auth, r.Header.Get("Authorization"))
		reply := `{"data":{}}`
		if len(calls) <= len(replies) {
			reply = replies[len(calls)-1]
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	old := linearEndpoint
	linearEndpoint = srv.URL
	t.Cleanup(func() { linearEndpoint = old })
	return &calls, &auth
}

func TestLinearIssue(t *testing.T) {
	calls, auth := linearServer(t, `{"data":{"issue":{"id":"uuid-1","identifier":"ENG-123","title":"Fix login","description":"It fails.\n\nOn slow networks.","branchName":"user/eng-123-fix-login","url":"https://linear.app/x/issue/ENG-123","updatedAt":"2026-11-29T10:00:00.000Z","state":{"name":"Todo"},"labels":{"nodes":[{"name":"bug"},{"name":"mobile"}]}}}}`)
	lin := newLinear(sentinelKey, "ENG")
	got, err := lin.issue("ENG-123")
	if err != nil {
		t.Fatal(err)
	}
	if got.Ticket != "ENG-123" || got.Title != "Fix login" || got.Body != "It fails.\n\nOn slow networks." || got.Branch != "user/eng-123-fix-login" ||
		got.State != "Todo" || got.URL != "https://linear.app/x/issue/ENG-123" || strings.Join(got.Labels, ",") != "bug,mobile" {
		t.Fatalf("issue %+v", got)
	}
	if len(*calls) != 1 || (*calls)[0].Variables["id"] != "ENG-123" || (*auth)[0] != sentinelKey {
		t.Fatalf("calls %+v auth %v: Linear takes the key as the whole Authorization header", *calls, *auth)
	}
}

func TestLinearListIsTheTeamsIssuesInOneState(t *testing.T) {
	node := func(id string) string {
		return `{"identifier":"` + id + `","title":"t ` + id + `","description":"d","branchName":"b-` + id + `","url":"https://linear.app/x/` + id + `","updatedAt":"2026-11-29T10:00:00.000Z","createdAt":"2026-11-01T10:00:00.000Z","state":{"name":"Todo"},"labels":{"nodes":[]}}`
	}
	calls, _ := linearServer(t,
		`{"data":{"issues":{"nodes":[`+node("ENG-1")+`,`+node("ENG-2")+`],"pageInfo":{"hasNextPage":true,"endCursor":"c1"}}}}`,
		`{"data":{"issues":{"nodes":[`+node("ENG-3")+`],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}`)
	got, err := newLinear(sentinelKey, "ENG").list("Todo")
	if err != nil || len(got) != 3 || got[2].Ticket != "ENG-3" {
		t.Fatalf("list %+v %v", got, err)
	}
	first, second := (*calls)[0].Variables, (*calls)[1].Variables
	if first["team"] != "ENG" || first["state"] != "Todo" || second["after"] != "c1" {
		t.Fatalf("variables %v then %v", first, second)
	}
}

func TestLinearSetStateLooksTheStateUpByName(t *testing.T) {
	calls, _ := linearServer(t,
		`{"data":{"workflowStates":{"nodes":[{"id":"state-9"}]}}}`,
		`{"data":{"issueUpdate":{"success":true}}}`)
	if err := newLinear(sentinelKey, "ENG").setState("ENG-123", "In Progress"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 || (*calls)[0].Variables["name"] != "In Progress" || (*calls)[0].Variables["team"] != "ENG" ||
		(*calls)[1].Variables["state"] != "state-9" || (*calls)[1].Variables["id"] != "ENG-123" {
		t.Fatalf("calls %+v", *calls)
	}
}

func TestLinearSetStateUnknownState(t *testing.T) {
	linearServer(t, `{"data":{"workflowStates":{"nodes":[]}}}`)
	err := newLinear(sentinelKey, "ENG").setState("ENG-123", "Doing")
	if err == nil || !strings.Contains(err.Error(), `"Doing"`) || !strings.Contains(err.Error(), "ENG") {
		t.Fatalf("%v", err)
	}
}

func TestLinearCommentUsesTheIssuesId(t *testing.T) {
	calls, _ := linearServer(t,
		`{"data":{"issue":{"id":"uuid-1","identifier":"ENG-123","title":"t","state":{"name":"Todo"},"labels":{"nodes":[]}}}}`,
		`{"data":{"commentCreate":{"success":true}}}`)
	if err := newLinear(sentinelKey, "ENG").comment("ENG-123", "proof passed"); err != nil {
		t.Fatal(err)
	}
	if got := (*calls)[1].Variables; got["issue"] != "uuid-1" || got["body"] != "proof passed" {
		t.Fatalf("comment variables %v", got)
	}
}

// The key must not reach anything kitt prints, whatever the server says back.
func TestLinearErrorsNeverCarryTheKey(t *testing.T) {
	linearServer(t, `{"errors":[{"message":"Authentication failed for `+sentinelKey+`"}]}`)
	_, err := newLinear(sentinelKey, "ENG").issue("ENG-1")
	if err == nil || strings.Contains(err.Error(), sentinelKey) || !strings.Contains(err.Error(), "Authentication failed") {
		t.Fatalf("%v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad key "+sentinelKey, http.StatusUnauthorized)
	}))
	defer srv.Close()
	old := linearEndpoint
	linearEndpoint = srv.URL
	defer func() { linearEndpoint = old }()
	_, err = newLinear(sentinelKey, "ENG").issue("ENG-1")
	if err == nil || strings.Contains(err.Error(), sentinelKey) || !strings.Contains(err.Error(), "401") {
		t.Fatalf("%v", err)
	}
}

// --- kitt new ------------------------------------------------------------------

func linearIssue() Issue {
	return Issue{Ticket: "ENG-5", Title: "Empty state", Body: "Show something when empty.", URL: "https://linear.app/x/issue/ENG-5",
		Branch: "user/eng-5-empty-state", State: "Todo"}
}

func TestNewLinearUsesTheIssuesBranchBriefAndMovesIt(t *testing.T) {
	w := newLaneWorld(t)
	writeToml(t, w.repo, linearToml)
	f := &fakeTracker{issues: map[string]Issue{"ENG-5": linearIssue()}}
	useTracker(t, f)

	if err := w.new("ENG-5"); err != nil {
		t.Fatal(err)
	}
	path := w.lanePath("eng-5-empty-state")
	if got := w.out(path, "rev-parse", "--abbrev-ref", "HEAD"); got != "user/eng-5-empty-state" {
		t.Fatalf("lane is on %q: Linear's branch name was not used", got)
	}
	entry := loadState().Lanes[norm(path)]
	if entry == nil || entry.Ticket != "ENG-5" || entry.Title != "Empty state" || entry.URL != "https://linear.app/x/issue/ENG-5" {
		t.Fatalf("state %+v", entry)
	}
	for _, want := range []string{"Empty state", "https://linear.app/x/issue/ENG-5", "Show something when empty.", "ENG-5"} {
		if !strings.Contains(entry.Prompt, want) {
			t.Errorf("the brief lacks %q:\n%s", want, entry.Prompt)
		}
	}
	if len(f.moved) != 1 || f.moved[0] != [2]string{"ENG-5", "In Progress"} {
		t.Fatalf("moved %v", f.moved)
	}
}

func TestNewLinearBranchFlagWinsAndNoAgentStillMoves(t *testing.T) {
	w := newLaneWorld(t)
	writeToml(t, w.repo, "[tracker]\nkind = \"linear\"\nteam = \"ENG\"\nstarted = \"Doing\"\n")
	f := &fakeTracker{issues: map[string]Issue{"ENG-5": linearIssue()}}
	useTracker(t, f)

	if err := w.new("ENG-5", "--branch", "me/eng-5-mine"); err != nil {
		t.Fatal(err)
	}
	if got := w.out(w.lanePath("eng-5-mine"), "rev-parse", "--abbrev-ref", "HEAD"); got != "me/eng-5-mine" {
		t.Fatalf("lane is on %q", got)
	}
	if len(f.moved) != 1 || f.moved[0] != [2]string{"ENG-5", "Doing"} {
		t.Fatalf("moved %v", f.moved)
	}
}

func TestNewLinearBranchNameWithNoAgent(t *testing.T) {
	w := newLaneWorld(t)
	writeToml(t, w.repo, linearToml)
	f := &fakeTracker{issues: map[string]Issue{"ENG-5": linearIssue()}}
	useTracker(t, f)
	// --no-agent is what w.new passes: the lane has no agent to start, and still its branch and state.
	if err := w.new("ENG-5"); err != nil {
		t.Fatal(err)
	}
	if len(f.moved) != 1 {
		t.Fatalf("moved %v", f.moved)
	}
}

func TestNewLinearFailingMoveWarnsAndKeepsTheLane(t *testing.T) {
	w := newLaneWorld(t)
	writeToml(t, w.repo, linearToml)
	f := &fakeTracker{issues: map[string]Issue{"ENG-5": linearIssue()}, moveErr: fail("rate limited")}
	useTracker(t, f)
	if err := w.new("ENG-5"); err != nil {
		t.Fatalf("a move that fails must not fail the lane: %v", err)
	}
	if !exists(w.lanePath("eng-5-empty-state")) || loadState().Lanes[norm(w.lanePath("eng-5-empty-state"))] == nil {
		t.Fatal("the lane was undone")
	}
}

func TestNewLinearUnknownIssueNamesIt(t *testing.T) {
	w := newLaneWorld(t)
	writeToml(t, w.repo, linearToml)
	useTracker(t, &fakeTracker{})
	err := w.new("ENG-404")
	if err == nil || !strings.Contains(err.Error(), "ENG-404") {
		t.Fatalf("%v", err)
	}
}

func TestNewLinearConfigErrorNamesTheProblem(t *testing.T) {
	w := newLaneWorld(t)
	writeToml(t, w.repo, "[tracker]\nkind = \"linear\"\n")
	useTracker(t, &fakeTracker{})
	err := w.new("ENG-5")
	if err == nil || !strings.Contains(err.Error(), "needs `team`") {
		t.Fatalf("%v", err)
	}
}

func TestNewWithoutTrackerSectionNeverAsksATracker(t *testing.T) {
	w := newLaneWorld(t)
	noTracker(t)
	if err := w.new("ENG-1", "--branch", "user/eng-1-fix-login"); err != nil {
		t.Fatal(err)
	}
	if err := w.new("a-plain-name"); err != nil {
		t.Fatal(err)
	}
}

func TestTicketPromptTemplates(t *testing.T) {
	issue := linearIssue()
	got := ticketPrompt(RepoConfig{}, issue)
	if !strings.Contains(got, "Empty state") || !strings.Contains(got, "Show something when empty.") || strings.Contains(got, "gh issue view") {
		t.Fatalf("default brief:\n%s", got)
	}
	cfg := RepoConfig{Agent: AgentCfg{Prompt: "{ticket} / {title} / {url}\n{description}"}}
	got = ticketPrompt(cfg, issue)
	if got != "ENG-5 / Empty state / https://linear.app/x/issue/ENG-5\nShow something when empty." {
		t.Fatalf("template: %q", got)
	}
	issue.Body = ""
	if got := ticketPrompt(RepoConfig{}, issue); !strings.Contains(got, "no description") {
		t.Fatalf("an empty description is said to be empty:\n%s", got)
	}
}

// --- kitt backlog ----------------------------------------------------------------

func TestIssuesOfLinearReadsTheReadyState(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	dir := t.TempDir()
	writeToml(t, dir, "[tracker]\nkind = \"linear\"\nteam = \"ENG\"\nready = \"Ready\"\n")
	f := &fakeTracker{listed: []Issue{linearIssue()}}
	useTracker(t, f)
	issues, err := issuesOf(dir, 0)
	if err != nil || len(issues) != 1 || issues[0].Ticket != "ENG-5" {
		t.Fatalf("%+v %v", issues, err)
	}
	if len(f.listedIn) != 1 || f.listedIn[0] != "Ready" {
		t.Fatalf("listed in %v", f.listedIn)
	}
}

func TestBacklogRenderLinear(t *testing.T) {
	issue := linearIssue()
	issue.Labels = []string{"bug"}
	lanes := map[string]string{"ENG-5": "eng-5-empty-state"}

	text := backlogText([]Issue{issue, {Ticket: "ENG-6", Title: "Other", URL: "https://linear.app/x/issue/ENG-6"}}, lanes)
	for _, want := range []string{"ENG-5", "Empty state", "bug", "https://linear.app/x/issue/ENG-5", "lane eng-5-empty-state", "ENG-6"} {
		if !strings.Contains(text, want) {
			t.Errorf("the backlog lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(strings.Split(text, "\n")[1], "lane") {
		t.Errorf("ENG-6 has no lane:\n%s", text)
	}

	var out []Issue
	if err := json.Unmarshal([]byte(backlogJSON([]Issue{issue})), &out); err != nil || len(out) != 1 || out[0].Ticket != "ENG-5" {
		t.Fatalf("json: %+v %v", out, err)
	}
	var raw []map[string]any
	_ = json.Unmarshal([]byte(backlogJSON([]Issue{issue})), &raw)
	for _, key := range []string{"number", "title", "body", "url", "author", "created", "updated", "comments", "ticket"} {
		if _, ok := raw[0][key]; !ok {
			t.Errorf("--json lost the key %q: %v", key, raw[0])
		}
	}
}

func TestBacklogRenderGitHubUnchanged(t *testing.T) {
	text := backlogText([]Issue{{Number: 412, Title: "Empty state", Labels: []string{"ux"}}}, map[string]string{"412": "412-empty"})
	if !strings.HasPrefix(text, "#412 ") || !strings.Contains(text, "ux") || !strings.Contains(text, "lane 412-empty") || strings.Contains(text, "http") {
		t.Fatalf("%q", text)
	}
}

func TestLaneKeysOfIssues(t *testing.T) {
	cases := map[string]Issue{"#412": {Number: 412}, "ENG-5": {Number: 0, Ticket: "ENG-5"}}
	for want, issue := range cases {
		if issue.label() != want {
			t.Errorf("label %q, want %q", issue.label(), want)
		}
	}
	if (Issue{Number: 412}).arg() != "412" || (Issue{Ticket: "ENG-5"}).arg() != "ENG-5" {
		t.Error("arg is the number or the ticket")
	}
}

func TestActBacklogLooksOneIssueUpInAnyState(t *testing.T) {
	w := newLaneWorld(t)
	writeToml(t, w.repo, linearToml)
	repo, err := findRepo("")
	if err != nil {
		t.Fatal(err)
	}
	other := linearIssue()
	other.Ticket, other.State = "ENG-9", "Backlog"
	useTracker(t, &fakeTracker{listed: []Issue{linearIssue()}, issues: map[string]Issue{"ENG-9": other}})

	list := actBacklog(repo.Name, "").Data.(backlogData)
	if list.State != "Todo" || list.Pattern != "^ENG-[0-9]+$" || len(list.Issues) != 1 || list.Issues[0].State != "Todo" {
		t.Fatalf("list %+v", list)
	}
	res := actBacklog(repo.Name, "eng-9")
	if res.Message != "ENG-9 · Backlog" {
		t.Errorf("message %q", res.Message)
	}
	one := res.Data.(backlogData)
	if len(one.Issues) != 1 || one.Issues[0].Arg != "ENG-9" || one.Issues[0].State != "Backlog" {
		t.Fatalf("one %+v", one)
	}
	for _, input := range []string{"ENG-404", "412"} {
		if res := actBacklog(repo.Name, input); res.OK || res.Message == "" {
			t.Errorf("%s: %+v", input, res)
		}
	}
}
