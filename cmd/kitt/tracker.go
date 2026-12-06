package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/charmbracelet/x/term"
)

// tracker is the boundary to wherever a repo's issues live: GitHub through gh,
// or Linear through its GraphQL API.
type tracker interface {
	kind() string
	// issue reads one issue by its id: a GitHub number or a ticket (ENG-123).
	issue(id string) (Issue, error)
	// list is the issues in a state (a Linear state name; GitHub lists open ones).
	list(state string) ([]Issue, error)
	setState(id, state string) error
	comment(id, body string) error
}

// trackerFor is swapped in tests: nothing in a test reaches gh or Linear.
var trackerFor = func(cfg RepoConfig, dir string) (tracker, error) {
	if cfg.TrackerErr != nil {
		return nil, cfg.TrackerErr
	}
	if cfg.Tracker.linear() {
		key, _, err := linearKey()
		if err != nil {
			return nil, err
		}
		return newLinear(key, cfg.Tracker.Team), nil
	}
	return ghTracker{dir: dir}, nil
}

// TrackerCfg is a repo's `[tracker]` section.
type TrackerCfg struct {
	Kind string `toml:"kind"`
	// Team, Ready and Started are for Linear: the team's key, the state kitt's
	// backlog lists and the one a new lane moves its issue to.
	Team    string `toml:"team"`
	Ready   string `toml:"ready"`
	Started string `toml:"started"`
	// Status shows each lane's ticket status on the board (on unless false):
	// Linear's workflow state, or a GitHub issue's open / in progress / in
	// review / done.
	Status *bool `toml:"status"`
}

func (t TrackerCfg) linear() bool { return t.Kind == "linear" }

func (t TrackerCfg) showStatus() bool { return t.Status == nil || *t.Status }

// checkTracker validates [tracker], names a key kitt does not know, and fills the defaults.
func checkTracker(t *TrackerCfg, meta toml.MetaData) error {
	for _, key := range meta.Undecoded() {
		if len(key) > 0 && key[0] == "tracker" {
			return fail("[tracker] has a key kitt does not know: %s", key.String())
		}
	}
	switch t.Kind {
	case "", "github":
		t.Kind = "github"
		if t.Team != "" || t.Ready != "" || t.Started != "" {
			return fail("[tracker] team, ready and started are only for kind = \"linear\"")
		}
	case "linear":
		if t.Team == "" {
			return fail("[tracker] kind = \"linear\" needs `team`, the team's key (team = \"ENG\")")
		}
		if t.Ready == "" {
			t.Ready = "Todo"
		}
		if t.Started == "" {
			t.Started = "In Progress"
		}
	default:
		return fail("[tracker] kind %q is not known: use \"github\" or \"linear\"", t.Kind)
	}
	return nil
}

// --- GitHub --------------------------------------------------------------------

type ghTracker struct{ dir string }

func (ghTracker) kind() string { return "github" }

func (g ghTracker) issue(id string) (Issue, error) {
	out, err := run(g.dir, "gh", "issue", "view", id, "--json", "number,title,body,url,state,labels")
	if err != nil {
		return Issue{}, fail("issue #%s: %v", id, err)
	}
	var it struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		URL    string `json:"url"`
		State  string `json:"state"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.Unmarshal([]byte(out), &it); err != nil {
		return Issue{}, fail("issue #%s: %v", id, err)
	}
	issue := Issue{Number: it.Number, Title: it.Title, Body: it.Body, URL: it.URL, State: it.State}
	for _, l := range it.Labels {
		issue.Labels = append(issue.Labels, l.Name)
	}
	return issue, nil
}

func (g ghTracker) list(string) ([]Issue, error) { return ghOpenIssues(g.dir) }

func (g ghTracker) setState(id, state string) error {
	verb := map[string]string{"closed": "close", "open": "reopen"}[state]
	if verb == "" {
		return fail("GitHub issues are open or closed, not %q", state)
	}
	if out, err := run(g.dir, "gh", "issue", verb, id); err != nil {
		return fail("%s", firstLine(out+" "+err.Error()))
	}
	return nil
}

func (g ghTracker) comment(id, body string) error {
	if out, err := run(g.dir, "gh", "issue", "comment", id, "--body", body); err != nil {
		return fail("%s", firstLine(out+" "+err.Error()))
	}
	return nil
}

// --- the token -------------------------------------------------------------------

func linearKeyFile() string { return filepath.Join(configDir(), "linear-key") }

// linearKey is the Linear API key: LINEAR_API_KEY, else kitt's own file. It is
// never read from kitt.toml or anything in a repo. source names where it came from.
func linearKey() (key, source string, err error) {
	if key := strings.TrimSpace(os.Getenv("LINEAR_API_KEY")); key != "" {
		return key, "LINEAR_API_KEY", nil
	}
	path := linearKeyFile()
	info, statErr := os.Stat(path)
	if statErr != nil {
		return "", "", fail("no Linear API key: set LINEAR_API_KEY in the environment, or run `kitt tracker login` (a key is made under Linear's Settings, Security & access)")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return "", "", fail("%s can be read by others: chmod 600 %s", path, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", fail("the Linear key file could not be read: %v", err)
	}
	if key := strings.TrimSpace(string(data)); key != "" {
		return key, path, nil
	}
	return "", "", fail("%s is empty: run `kitt tracker login`", path)
}

func saveLinearKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return fail("an empty key")
	}
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		return err
	}
	path := linearKeyFile()
	if err := os.WriteFile(path, []byte(key+"\n"), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// readKey takes the first line of r as the key.
func readKey(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && line == "" {
		return "", fail("no key given")
	}
	if key := strings.TrimSpace(line); key != "" {
		return key, nil
	}
	return "", fail("no key given")
}

// scrubKey takes the key out of text that is about to be printed.
func scrubKey(text, key string) string {
	if key == "" {
		return text
	}
	return strings.ReplaceAll(text, key, "[LINEAR_API_KEY]")
}

var signedURL = regexp.MustCompile(`(https?://[^\s"'?]+)\?[^\s"']*`)

// scrubSecrets takes the key, and the signed query string of any address, out of text about to be printed.
func scrubSecrets(text, key string) string {
	return signedURL.ReplaceAllString(scrubKey(text, key), "$1?...")
}

// imageUploader is a tracker that can host an image for a comment.
type imageUploader interface {
	upload(name string, data []byte, contentType string) (assetURL string, err error)
}

// describeTracker says which tracker a repo uses and where its token comes
// from, never the token.
func describeTracker(cfg RepoConfig) string {
	var b strings.Builder
	if cfg.TrackerErr != nil {
		return "tracker  " + cfg.TrackerErr.Error() + "\n"
	}
	if !cfg.Tracker.linear() {
		return "tracker  github (gh)\n"
	}
	fmt.Fprintf(&b, "tracker  linear, team %s, ready %q, started %q\n", cfg.Tracker.Team, cfg.Tracker.Ready, cfg.Tracker.Started)
	if _, source, err := linearKey(); err != nil {
		fmt.Fprintf(&b, "token    missing: %v\n", err)
	} else {
		fmt.Fprintf(&b, "token    from %s\n", source)
	}
	return b.String()
}

// cmdTracker: `kitt tracker` says what the repo uses, `kitt tracker login` stores the Linear key.
func cmdTracker(args []string) error {
	rest, opts := flags(args)
	if len(rest) > 0 && rest[0] == "login" {
		var key string
		var err error
		if term.IsTerminal(os.Stdin.Fd()) {
			fmt.Fprint(os.Stderr, "Linear API key (not shown): ")
			var raw []byte
			raw, err = term.ReadPassword(os.Stdin.Fd())
			fmt.Fprintln(os.Stderr)
			key = strings.TrimSpace(string(raw))
		} else {
			key, err = readKey(os.Stdin)
		}
		if err != nil {
			return err
		}
		if err := saveLinearKey(key); err != nil {
			return err
		}
		fmt.Printf("key kept in %s (mode 0600)\n", linearKeyFile())
		return nil
	}
	if len(rest) > 0 {
		return fail("usage: kitt tracker [login] [--repo r]")
	}
	text, err := trackerDescription(opts["repo"])
	fmt.Print(text)
	return err
}

// trackerDescription is what `kitt tracker` says: for the lane the command runs in, its
// own kitt.toml; for the repo (--repo, or the main checkout), the main one.
func trackerDescription(repoFlag string) (string, error) {
	repo, err := findRepo(repoFlag)
	if err != nil {
		return "", err
	}
	cfg, _ := configHere(repo, repoFlag != "")
	return describeTracker(cfg), nil
}
