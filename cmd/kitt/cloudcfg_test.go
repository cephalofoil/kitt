package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const goodCloud = "[cloud]\ninstall = [\"docker pull x\"]\nstart = [\"up {port:api}\"]\nready = [\"curl {root}\"]\nstop = [\"down\"]\nstack_wait = \"15m\"\nchecks_wait = \"1h30m\"\n"

func TestCloudConfig(t *testing.T) {
	cfg := configFrom(t, goodCloud+"[[app]]\nname = \"api\"\nport = 8000\n[[app]]\nname = \"m\"\nkind = \"web\"\ncloud_dev = \"vite\"\n")
	if cfg.CloudErr != nil || cfg.Cloud.Start[0] != "up {port:api}" || cfg.Cloud.ChecksWait != "1h30m" || cfg.Apps[1].CloudDev != "vite" {
		t.Fatalf("%v %+v", cfg.CloudErr, cfg)
	}
	for _, good := range []string{"", "[cloud]\ninstall = [\"x\"]\n", "[cloud]\nchecks_wait = \"25m\"\n"} {
		if cfg := configFrom(t, good); cfg.CloudErr != nil {
			t.Errorf("%q: %v", good, cfg.CloudErr)
		}
	}
	for text, want := range map[string]string{
		"instal = [\"x\"]":                          "instal",
		"start = [\"x\"]":                           "start needs ready",
		"ready = [\"x\"]":                           "need start",
		"stop = [\"x\"]":                            "need start",
		"install = [\"  \"]":                        "empty line",
		"install = [\"a\\nb\"]":                     "line break",
		"install = [\"cd {root}\"]":                 "{root}",
		"start = [\"x {db:URL}\"]\nready = [\"y\"]": "{db:URL}",
		"start = [\"x {port}\"]\nready = [\"y\"]":   "{port}",
		"start = [\"x {port:b}\"]\nready = [\"y\"]": "{port:b}",
		"checks_wait = \"20\"":                      "checks_wait",
		"stack_wait = \"1.5h\"":                     "stack_wait",
		"stack_wait = \"0m\"":                       "stack_wait",
		"stack_wait = \"-5m\"":                      "stack_wait",
	} {
		cfg := configFrom(t, "[cloud]\n"+text+"\n")
		if cfg.CloudErr == nil || !strings.Contains(cfg.CloudErr.Error(), want) {
			t.Errorf("%s: got %v, want something about %q", text, cfg.CloudErr, want)
			continue
		}
		found := false
		for _, issue := range configIssues(cfg) {
			found = found || issue.Key == "cloud" && issue.Severity == "error"
		}
		if !found {
			t.Errorf("%s: kitt config test does not say it", text)
		}
	}
}

// stackRun runs the factory skill's stack.py in a repo with this kitt.toml.
func stackRun(t *testing.T, toml string) (repo string, run func(args ...string) (string, bool)) {
	t.Helper()
	python := ""
	for _, name := range []string{"python3", "python"} {
		if exec.Command(name, "-c", "import tomllib").Run() == nil {
			python = name
			break
		}
	}
	if _, err := exec.LookPath("sh"); err != nil || python == "" {
		t.Skip("needs sh and python 3.11")
	}
	script, err := filepath.Abs(plugin + "/skills/factory/stack.py")
	if err != nil {
		t.Fatal(err)
	}
	repo = t.TempDir()
	logs := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	writeToml(t, repo, toml)
	return repo, func(args ...string) (string, bool) {
		cmd := exec.Command(python, append([]string{script}, args...)...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "KITT_STACK="+logs, "KITT_INSTALLED="+filepath.Join(repo, "installed"), "PYTHONUTF8=1")
		out, err := cmd.CombinedOutput()
		return strings.ReplaceAll(strings.TrimSpace(string(out)), "\r\n", "\n"), err == nil
	}
}

func lastLine(text string) string { return text[strings.LastIndex(text, "\n")+1:] }

func TestStackStartsInOrderAndStops(t *testing.T) {
	repo, run := stackRun(t, `base = "main"
[cloud]
install = ["echo install >> log"]
start = ["echo start {port:api} {base} {slot} >> log"]
ready = ["echo ready >> log"]
stop = ["false", "echo stop >> log"]
[[app]]
name = "api"
port = 8000
`)
	out, ok := run("start")
	if !ok || !strings.HasPrefix(lastLine(out), "STACK READY after ") || !strings.Contains(out, "not from the environment") {
		t.Fatal(out)
	}
	if out, ok := run("start"); !ok || !strings.Contains(out, "install: done earlier in this session") {
		t.Fatal(out)
	}
	// With the list the environment's setup script leaves, nothing is installed again.
	if err := os.WriteFile(filepath.Join(repo, "installed"), []byte("echo install >> log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, ok := run("start"); !ok || !strings.Contains(out, "install: the environment has it") {
		t.Fatal(out)
	}
	if out, ok := run("stop"); !ok || lastLine(out) != "STACK STOPPED, 1 of 2 lines failed" {
		t.Fatal(out)
	}
	log, _ := os.ReadFile(filepath.Join(repo, "log"))
	start := "start 8000 origin/main 0\nready\n"
	if got := strings.ReplaceAll(string(log), "\r\n", "\n"); got != "install\n"+start+start+start+"stop\n" {
		t.Errorf("ran %q", got)
	}
}

func TestStackSaysWhatFailed(t *testing.T) {
	for name, c := range map[string]struct{ toml, want, output string }{
		"start": {"start = [\"echo no such image; exit 3\", \"echo second > second\"]\nready = [\"true\"]",
			"STACK NOT READY: start 1/2 exited 3 after 0s: echo no such image; exit 3", "no such image"},
		"install": {"install = [\"exit 4\"]\nstart = [\"echo second > second\"]\nready = [\"true\"]",
			"STACK NOT READY: install 1/1 exited 4 after 0s: exit 4", "(it printed nothing)"},
		"ready": {"start = [\"true\"]\nready = [\"echo api is down; exit 7\"]\nstack_wait = \"2s\"",
			"STACK NOT READY: ready 1/1 exited 7 after ", "api is down"},
		"slow": {"start = [\"echo pulling; sleep 20\"]\nready = [\"true\"]\nstack_wait = \"2s\"",
			"STACK NOT READY: start 1/1 was not done in time after 2s", "pulling"},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "slow" && runtime.GOOS == "windows" {
				t.Skip("only sh is stopped there, not what it started")
			}
			t.Parallel()
			repo, run := stackRun(t, "[cloud]\n"+c.toml+"\n")
			out, ok := run("start")
			if ok || !strings.HasPrefix(lastLine(out), c.want) || !strings.Contains(out, c.output) {
				t.Fatalf("ok %v\n%s", ok, out)
			}
			if exists(filepath.Join(repo, "second")) {
				t.Error("it went on after the failure")
			}
		})
	}
}

// ready may be a plain curl: it is asked again until the stack answers.
func TestStackWaitsUntilReady(t *testing.T) {
	_, run := stackRun(t, "[cloud]\nstart = [\"true\"]\nready = [\"test -f there || { touch there; exit 1; }\"]\n")
	if out, ok := run("start"); !ok || !strings.HasPrefix(lastLine(out), "STACK READY") {
		t.Fatal(out)
	}
}

// kitt finds the base branch by itself when the file does not name it; so does the stack.
func TestStackDetectsTheBase(t *testing.T) {
	repo, run := stackRun(t, "[cloud]\nstart = [\"echo {base} > log\"]\nready = [\"true\"]\n")
	if out, err := exec.Command("git", "-C", repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	if out, ok := run("start"); !ok {
		t.Fatal(out)
	}
	if log, _ := os.ReadFile(filepath.Join(repo, "log")); strings.TrimSpace(string(log)) != "origin/develop" {
		t.Errorf("got %q", log)
	}
}

// A server that start leaves in the background keeps its output open.
func TestStackDoesNotWaitForAServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the open log keeps the test's folder there")
	}
	_, run := stackRun(t, "[cloud]\nstart = [\"sleep 15 &\"]\nready = [\"true\"]\nstack_wait = \"5s\"\n")
	if out, ok := run("start"); !ok {
		t.Fatal(out)
	}
}

func TestStackWithoutACloudSection(t *testing.T) {
	for _, toml := range []string{"name = \"x\"\n", "[cloud]\ninstall = [\"true\"]\n"} {
		_, run := stackRun(t, toml)
		if out, ok := run("start"); !ok || !strings.HasPrefix(lastLine(out), "STACK NONE") {
			t.Errorf("%s: %s", toml, out)
		}
	}
	_, run := stackRun(t, "[cloud\n")
	if out, ok := run("start"); ok || !strings.HasPrefix(out, "STACK NOT READY: kitt.toml cannot be read") {
		t.Error(out)
	}
}
