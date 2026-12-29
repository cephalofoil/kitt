package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// `kitt cloud KITT-42` starts a repo's cloud run for a ticket: it calls the API
// trigger of the scheduled task /kitt:factory-setup made (docs/cloud-plugin.md).

// cloudAPI and cloudTransport are swapped in tests. The token goes to this host
// and to no other: kitt keeps the task's id, not an address it would follow.
var (
	cloudAPI                         = "https://api.anthropic.com"
	cloudTransport http.RoundTripper = http.DefaultTransport
)

const (
	cloudTasksPage    = "https://claude.ai/code/routines"
	cloudSessionsPage = "https://claude.ai/code"
	// cloudRecent is how long a start counts as one that may still run: the token
	// starts sessions and cannot ask after them.
	cloudRecent = 2 * time.Hour
	cloudUsage  = "usage: kitt cloud <ticket> [--again] [--open] [--repo r] | kitt cloud login [--repo r] | kitt cloud [--repo r]"
)

var (
	// cloudTicket is what the skill kitt:factory takes for a ticket number.
	cloudTicket = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,9}-[1-9][0-9]{0,6}$`)
	fireURL     = regexp.MustCompile(`^https://api\.anthropic\.com/v1/claude_code/routines/([A-Za-z0-9_-]+)/fire/?$`)
	cloudToken  = regexp.MustCompile(`^[A-Za-z0-9_.~+/=-]{20,}$`)
)

// cloudAccess is a repo's scheduled task and its token, as one person's account
// has them. Both sit in one file of kitt's own folder: they belong to the account
// and are replaced together. GitHub is the repo they were given for.
type cloudAccess struct {
	GitHub string `json:"github"`
	Task   string `json:"task"`
	Token  string `json:"token"`
}

func (a cloudAccess) page() string { return cloudTasksPage + "/" + a.Task }

// clean is text from outside, fit to print: no token, no escape sequences, one line.
func (a cloudAccess) clean(text string) string {
	if a.Token != "" {
		text = strings.ReplaceAll(text, a.Token, "[token]")
	}
	return ansi.Truncate(firstLine(strings.TrimSpace(ansi.Strip(text))), 300, "…")
}

func cloudFile(repo string) string { return filepath.Join(configDir(), "cloud", repo+".json") }

func cloudStartsFile(repo string) string {
	return filepath.Join(configDir(), "cloud", repo+".starts.json")
}

// cloudHint is how a command names the repo again when it was given one.
func cloudHint(command, repoFlag string) string {
	if repoFlag != "" {
		command += " --repo " + repoFlag
	}
	return command
}

func loadCloudAccess(repo RepoRef, repoFlag string) (cloudAccess, error) {
	login := cloudHint("kitt cloud login", repoFlag)
	path := cloudFile(repo.Name)
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return cloudAccess{}, fail("cloud runs are not set up for %s on this machine: /kitt:factory-setup in Claude Code makes the scheduled task; when there is one, type `%s` in a terminal and give it the task's Fire URL and token", repo.Name, login)
	}
	if err != nil {
		return cloudAccess{}, err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return cloudAccess{}, fail("%s can be read by others: chmod 600 %s", path, path)
	}
	var a cloudAccess
	if err := readJSON(path, &a); err != nil || a.Task == "" || a.Token == "" {
		return cloudAccess{}, fail("%s does not hold a task and its token: type `%s` in a terminal", path, login)
	}
	if !strings.EqualFold(a.GitHub, remoteSlug(repo.Path)) {
		return cloudAccess{}, fail("the scheduled task kitt knows for %s is for %s, and this repo is %s: type `%s` in a terminal, or /kitt:factory-setup in Claude Code when it has no task yet",
			repo.Name, a.GitHub, orText(remoteSlug(repo.Path), "not on GitHub"), login)
	}
	return a, nil
}

// cloudRepo is the repo a ticket is started in, and its name for the commands kitt
// suggests, "" where they work without it. Linear's button runs kitt in whatever
// folder it has, so the ticket's team picks the repo; --repo wins, and of several
// with that team the one kitt is called in.
func cloudRepo(ticket, repoFlag string) (RepoRef, string, error) {
	here, err := findRepo(repoFlag)
	if repoFlag != "" {
		return here, repoFlag, err
	}
	team, _, _ := strings.Cut(strings.ToUpper(ticket), "-")
	var found []RepoRef
	var names []string
	for _, repo := range loadGlobal().Repos {
		cfg := loadRepoConfig(repo.Path, "")
		if cfg.TrackerErr != nil || !cfg.Tracker.linear() || !strings.EqualFold(cfg.Tracker.Team, team) {
			continue
		}
		if err == nil && repo.Name == here.Name {
			return here, "", nil
		}
		found, names = append(found, repo), append(names, repo.Name)
	}
	switch {
	case len(found) == 1:
		return found[0], found[0].Name, nil
	case len(found) > 1:
		return RepoRef{}, "", fail("several registered repos have the Linear team %s (%s): pass --repo <name>", team, strings.Join(names, ", "))
	case err == nil || len(loadGlobal().Repos) == 0:
		return here, "", err
	}
	return RepoRef{}, "", fail("no registered repo has the Linear team %s: run `kitt repo add` in the repo, and its kitt.toml needs [tracker] kind = \"linear\", team = \"%s\" (/kitt:setup in Claude Code writes it)", team, team)
}

// cmdCloud: `kitt cloud <ticket>` starts a run, `kitt cloud login` keeps the
// task's address and token, `kitt cloud` says what is kept.
func cmdCloud(args []string) error {
	rest, opts := flags(args, "again", "open")
	for name := range opts {
		if name != "again" && name != "open" && name != "repo" {
			// Not its value: somebody may have tried to pass the token.
			return fail("kitt cloud has no such option\n%s", cloudUsage)
		}
	}
	if len(rest) > 1 || (len(rest) == 0 || rest[0] == "login") && (opts["again"] != "" || opts["open"] != "") {
		return fail(cloudUsage)
	}
	if len(rest) == 1 && rest[0] != "login" && !cloudTicket.MatchString(rest[0]) {
		return fail("that is no ticket number: it takes one like KITT-42\n%s", cloudUsage)
	}
	if len(rest) == 1 && rest[0] != "login" {
		repo, repoFlag, err := cloudRepo(rest[0], opts["repo"])
		if err != nil {
			return err
		}
		return cloudStartTicket(repo, strings.ToUpper(rest[0]), repoFlag, opts["again"] != "", opts["open"] != "")
	}
	repo, err := findRepo(opts["repo"])
	if err != nil {
		return err
	}
	if len(rest) == 1 {
		return cloudLogin(repo)
	}
	a, err := loadCloudAccess(repo, opts["repo"])
	if err != nil {
		return err
	}
	fmt.Printf("repo   %s (%s)\ntask   %s\ntoken  kept in %s\n", repo.Name, a.GitHub, a.page(), cloudFile(repo.Name))
	return nil
}

// --- login -----------------------------------------------------------------------

// cloudAsk is the person at the terminal, swapped in tests. Unlike a tracker's key
// the token is never taken from a pipe: only a person types it.
var cloudAsk = struct {
	there  func() bool
	line   func() (string, error)
	hidden func() (string, error)
}{
	there: func() bool { return term.IsTerminal(os.Stdin.Fd()) },
	line:  func() (string, error) { return readTyped(os.Stdin) },
	hidden: func() (string, error) {
		raw, err := term.ReadPassword(os.Stdin.Fd())
		return string(raw), err
	},
}

// readTyped reads one line a byte at a time, so that nothing typed ahead for the
// hidden question after it is taken.
func readTyped(r io.Reader) (string, error) {
	var line []byte
	for b := make([]byte, 1); ; {
		n, err := r.Read(b)
		if n == 1 && b[0] == '\n' {
			return string(line), nil
		}
		line = append(line, b[:n]...)
		if err != nil {
			return "", fail("nothing was given")
		}
	}
}

func cloudLogin(repo RepoRef) error {
	github := remoteSlug(repo.Path)
	if github == "" {
		return fail("%s is not on GitHub: cloud runs clone it from there", repo.Name)
	}
	if !cloudAsk.there() {
		return fail("the token is typed by you alone: run `kitt cloud login` yourself in a terminal of your own (PowerShell, Terminal), not through an agent or a pipe")
	}
	fmt.Fprintf(os.Stderr, "The scheduled task of %s: %s, open it, Edit, Trigger, API.\nNo task yet: /kitt:factory-setup in Claude Code makes one.\n\nFire URL: ", github, cloudTasksPage)
	line, err := cloudAsk.line()
	if err != nil {
		return err
	}
	m := fireURL.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		// What was typed is not repeated: it may be the token.
		return fail("that is not a task's Fire URL: it reads https://api.anthropic.com/v1/claude_code/routines/<task>/fire; nothing was kept")
	}
	fmt.Fprint(os.Stderr, "Token (not shown): ")
	token, err := cloudAsk.hidden()
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return fail("the token was not read; nothing was kept")
	}
	token = strings.TrimSpace(token)
	if !cloudToken.MatchString(token) || strings.HasPrefix(token, "https:") {
		return fail("that is not a token: Generate token on the task's page shows it once; nothing was kept")
	}
	a := cloudAccess{GitHub: github, Task: m[1], Token: token}
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cloudFile(repo.Name)), 0o700); err != nil {
		return err
	}
	// writeAtomic's file is 0600 from the start.
	if err := writeAtomic(cloudFile(repo.Name), data); err != nil {
		return err
	}
	fmt.Printf("kept in %s for %s; the first start shows whether the token is right: kitt cloud <ticket>\n", cloudFile(repo.Name), github)
	return nil
}

// --- before a start ----------------------------------------------------------------

func cloudStartTicket(repo RepoRef, ticket, repoFlag string, again, open bool) error {
	access, err := loadCloudAccess(repo, repoFlag)
	if err != nil {
		return err
	}
	team, err := cloudTeam(repo)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(ticket, strings.ToUpper(team)+"-") {
		return fail("%s is not a ticket of %s: its kitt.toml on GitHub names the team %s", ticket, repo.Name, team)
	}

	title := ""
	if found, ok := linearTicketsNamed([]string{ticket}); !ok {
		why := "Linear did not answer"
		if _, _, err := linearKey(); err != nil {
			why = "kitt has no Linear key (kitt tracker login)"
		}
		fmt.Printf("note: %s was not looked up: %s\n", ticket, why)
	} else if t, ok := found[ticket]; !ok {
		return fail("Linear has no ticket %s, or it is archived", ticket)
	} else if t.State.Kind == "done" || t.State.Kind == "canceled" {
		return fail("%s is %s: a run would stop at once. Reopen it first", ticket, ansi.Strip(t.State.Name))
	} else {
		title = "  " + ansi.Strip(t.Title)
	}

	reasons := cloudUnderWay(repo, ticket, team)
	last, claimed, err := claimCloudStart(repo.Name, ticket, again, len(reasons) == 0)
	if err != nil {
		return err
	}
	if last.recent() {
		reasons = append(reasons, "a run was started "+ago(last.At)+" ago"+last.link())
	}
	if !claimed {
		return fail("%s may be under way already, so nothing was started:\n  %s\n\nStart one all the same, such as after a comment on the ticket:\n  %s\nLet a run that is still going end first: two on one branch get in each other's way.",
			ticket, strings.Join(reasons, "\n  "), cloudHint("kitt cloud "+ticket+" --again", repoFlag))
	}
	for _, r := range reasons {
		fmt.Println("note: " + r)
	}

	url, started, err := access.fire(ticket)
	if started {
		err = errors.Join(err, noteCloudStart(repo.Name, ticket, cloudStart{At: time.Now(), URL: url}))
	} else {
		err = errors.Join(err, noteCloudStart(repo.Name, ticket, last))
	}
	if url != "" {
		fmt.Printf("started  %s%s\n%s\n", ticket, title, url)
		if open {
			if openErr := openPage(url); openErr != nil {
				fmt.Println("note: the browser did not open: " + firstLine(openErr.Error()))
			}
		}
	}
	return err
}

// cloudTeam is the Linear team of the kitt.toml a run will read: the one on the
// default branch at GitHub, whatever the checkout here has.
func cloudTeam(repo RepoRef) (string, error) {
	out, err := run(repo.Path, "git", "ls-remote", "--symref", "origin", "HEAD")
	if err != nil {
		return "", fail("GitHub was not reached: %v", err)
	}
	branch, commit := "", ""
	for _, line := range strings.Split(out, "\n") {
		value, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if name != "HEAD" {
			continue
		}
		if ref, ok := strings.CutPrefix(value, "ref: refs/heads/"); ok {
			branch = ref
		} else {
			commit = value
		}
	}
	if branch == "" || commit == "" {
		return "", fail("origin names no default branch")
	}
	if _, err := run(repo.Path, "git", "cat-file", "-e", commit+"^{commit}"); err != nil {
		if _, err := runTimeout(repo.Path, 2*time.Minute, "git", "fetch", "-q", "origin", branch); err != nil {
			return "", fail("%s was not fetched: %v", branch, err)
		}
	}
	cfg, err := configAt(Lane{Path: repo.Path, Main: repo.Path}, commit)
	if err == nil {
		err = cfg.TrackerErr
	}
	if err == nil && !cfg.Tracker.linear() {
		err = fail("it has no [tracker] kind = \"linear\"")
	}
	if err != nil {
		return "", fail("a cloud run works by the kitt.toml on %s, the default branch at GitHub: %v. /kitt:factory-setup in Claude Code says what it needs", branch, err)
	}
	return cfg.Tracker.Team, nil
}

// cloudUnderWay says what already works on the ticket: lanes here, open pull
// requests on GitHub. What could not be read is said too, not taken for nothing.
func cloudUnderWay(repo RepoRef, ticket, team string) []string {
	var reasons []string
	state, err := readState()
	if err != nil {
		reasons = append(reasons, "kitt's lanes could not be read: "+firstLine(err.Error()))
	}
	for _, lane := range lanesOf(repo, state) {
		if !lane.Managed || lane.IsMain {
			continue
		}
		if t := ticketOf(lane.State, lane.Branch, team); t != nil && strings.EqualFold(t.ID, ticket) {
			reasons = append(reasons, "the lane "+lane.Name+" has it")
		}
	}

	prs, err := listPRs(repo.Path, "--state", "open", "--limit", "100")
	if err != nil {
		return append(reasons, "the open pull requests could not be read: "+firstLine(err.Error()))
	}
	var urls []string
	for _, pr := range prs {
		urls = append(urls, pr.URL)
	}
	linked, _ := linearTicketsOfPRs(urls)
	for _, pr := range prs {
		if ticketInBranch(pr.Branch, team) == ticket || linked[pr.URL].ID == ticket {
			reasons = append(reasons, fmt.Sprintf("pull request #%d is open: %s", pr.Number, pr.URL))
		}
	}
	return reasons
}

// cloudStart is the last start of a ticket's run from this machine. Without a URL
// the answer did not arrive, and the run may be there.
type cloudStart struct {
	At  time.Time `json:"at"`
	URL string    `json:"url,omitempty"`
}

func (s cloudStart) recent() bool { return !s.At.IsZero() && time.Since(s.At) < cloudRecent }

func (s cloudStart) link() string {
	if s.URL == "" {
		return ", without a link: look at " + cloudSessionsPage
	}
	return ": " + s.URL
}

func changeCloudStarts(repo string, change func(map[string]cloudStart) bool) error {
	return locked("cloud-"+repo, func() error {
		starts := map[string]cloudStart{}
		if err := readJSON(cloudStartsFile(repo), &starts); err != nil && !os.IsNotExist(err) {
			return fail("%s cannot be read: %v", cloudStartsFile(repo), err)
		}
		if starts == nil {
			starts = map[string]cloudStart{}
		}
		if !change(starts) {
			return nil
		}
		for ticket, s := range starts {
			if !s.recent() {
				delete(starts, ticket)
			}
		}
		return writeJSON(cloudStartsFile(repo), starts)
	})
}

// claimCloudStart notes a start before it is made, so that of two commands at once
// one is told of the other. It claims nothing when a recent start, or something
// else (not free), speaks against it and the person did not say --again.
func claimCloudStart(repo, ticket string, again, free bool) (last cloudStart, claimed bool, err error) {
	err = changeCloudStarts(repo, func(starts map[string]cloudStart) bool {
		last = starts[ticket]
		claimed = again || free && !last.recent()
		if claimed {
			starts[ticket] = cloudStart{At: time.Now()}
		}
		return claimed
	})
	return last, claimed && err == nil, err
}

func noteCloudStart(repo, ticket string, s cloudStart) error {
	return changeCloudStarts(repo, func(starts map[string]cloudStart) bool {
		starts[ticket] = s
		return true
	})
}

// --- the call ------------------------------------------------------------------------

// fire calls the task's API trigger. started is also true when kitt cannot tell:
// the call has no key against doubles, so a start that may have worked is kept.
func (a cloudAccess) fire(ticket string) (url string, started bool, err error) {
	unsure := func(why string) (string, bool, error) {
		return "", true, fail("%s. The run may have started all the same: look at %s before you try again", why, cloudSessionsPage)
	}
	body, _ := json.Marshal(map[string]string{"text": ticket})
	req, err := http.NewRequest(http.MethodPost, cloudAPI+"/v1/claude_code/routines/"+a.Task+"/fire", bytes.NewReader(body))
	if err != nil {
		return "", false, fail("%s", a.clean(err.Error()))
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("anthropic-beta", "experimental-cc-routine-2026-04-01")
	client := &http.Client{Timeout: 60 * time.Second, Transport: cloudTransport,
		// The token follows no redirect.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return "", false, fail("Claude was not reached, nothing was started: %s", a.clean(op.Error()))
		}
		return unsure("no answer from Claude: " + a.clean(err.Error()))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode == http.StatusOK {
		var reply struct {
			URL string `json:"claude_code_session_url"`
		}
		_ = json.Unmarshal(raw, &reply)
		if url := a.clean(reply.URL); strings.HasPrefix(url, "https://claude.ai/") {
			return url, true, nil
		}
		return unsure("Claude answered without a link to the session")
	}

	var reply struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &reply)
	said := a.clean(reply.Error.Message)
	switch code := resp.StatusCode; {
	case code == http.StatusBadRequest && strings.Contains(strings.ToLower(said), "paused"):
		return "", false, fail("nothing was started: the scheduled task is paused. Turn it on again at %s", a.page())
	case code == http.StatusUnauthorized:
		return "", false, fail("nothing was started: the token does not fit the task, or a newer one replaced it. Generate one at %s (Edit, Trigger, API) and type `kitt cloud login` in a terminal", a.page())
	case code == http.StatusForbidden:
		return "", false, fail("nothing was started: this account may not start tasks by API (%s)", cmp.Or(said, "403"))
	case code == http.StatusNotFound:
		return "", false, fail("nothing was started: the scheduled task is not there any more. /kitt:factory-setup in Claude Code makes a new one, then `kitt cloud login`")
	case code == http.StatusTooManyRequests:
		return "", false, fail("nothing was started: the limit of starts is reached (%s). %s", cmp.Or(said, "429"), retryAfter(resp.Header.Get("Retry-After"), time.Now()))
	case code == http.StatusServiceUnavailable:
		return "", false, fail("nothing was started: Claude is overloaded. Try again in a few minutes")
	case code >= 500:
		return unsure(fmt.Sprintf("Claude had an error (%d %s)", code, said))
	default:
		return "", false, fail("nothing was started: Claude refused the call (%d %s)", code, said)
	}
}

// retryAfter is the header in words: seconds, or a date.
func retryAfter(value string, now time.Time) string {
	wait := time.Duration(0)
	if seconds, err := strconv.Atoi(value); err == nil {
		wait = time.Duration(seconds) * time.Second
	} else if at, err := http.ParseTime(value); err == nil {
		wait = at.Sub(now)
	}
	if wait <= 0 {
		return "Try again later"
	}
	minutes := int((wait + time.Minute - 1) / time.Minute)
	return fmt.Sprintf("Try again in %d min", slices.Max([]int{1, minutes}))
}
