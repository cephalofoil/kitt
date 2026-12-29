package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const plugin = "../../plugin"

// A run proves it read the plugin only if the marker is nowhere else in what it was given.
func TestFactoryMarkerIsOnlyInItsFile(t *testing.T) {
	raw, err := os.ReadFile(plugin + "/skills/factory/marker.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Marker string }
	if err := json.Unmarshal(raw, &m); err != nil || m.Marker == "" {
		t.Fatalf("no marker: %v", err)
	}
	for _, path := range []string{plugin + "/skills/factory/SKILL.md", plugin + "/skills/factory-setup/SKILL.md",
		plugin + "/skills/factory-setup/task-prompt.txt", "../../docs/cloud-plugin.md", "../../README.md"} {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), m.Marker) {
			t.Errorf("%s gives the marker away", path)
		}
	}
}

// The task's prompt is copied as it is: without the payload's name a run gets no ticket,
// and without the skill's full name it starts nothing.
func TestFactoryTaskPrompt(t *testing.T) {
	raw, err := os.ReadFile(plugin + "/skills/factory-setup/task-prompt.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, need := range []string{"routine-fire-payload", "skill kitt:factory ", "Never merge"} {
		if !strings.Contains(string(raw), need) {
			t.Errorf("the prompt does not say %q", need)
		}
	}
}

// The button's file is described twice, for the skill and by hand: both have to give
// Linear the same call, and one kitt takes.
func TestLinearButtonIsTheSameByHand(t *testing.T) {
	block := regexp.MustCompile("(?s)```json\n(.*?)\n```")
	var calls []string
	for _, path := range []string{plugin + "/skills/factory-setup/linear-button.md", "../../README.md"} {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range block.FindAllStringSubmatch(strings.ReplaceAll(string(text), "\r\n", "\n"), -1) {
			var file struct{ OpenIssue struct{ Args []string } }
			if err := json.Unmarshal([]byte(m[1]), &file); err != nil {
				t.Errorf("%s: %v in\n%s", path, err, m[1])
			}
			if args := file.OpenIssue.Args; len(args) > 0 && args[0] == "cloud" {
				calls = append(calls, strings.Join(args, " "))
			}
		}
	}
	want := "cloud {{issue.identifier}} --open"
	if len(calls) != 2 || calls[0] != want || calls[1] != want {
		t.Errorf("the skill and the README call %q", calls)
	}
}

// pictures.mjs is run by a cloud session in the middle of its work: it has to add to
// the pictures' branch and leave the checkout as it is.
func TestPicturesGoToTheirOwnBranch(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	script, err := filepath.Abs(plugin + "/skills/factory/pictures.mjs")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	origin, repo := filepath.Join(root, "owner", "app.git"), filepath.Join(root, "work")
	run := func(dir, name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com",
			"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := run(repo, "git", args...)
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return out
	}
	if out, err := run(root, "git", "init", "-q", "--bare", origin); err != nil {
		t.Fatal(out)
	}
	if out, err := run(root, "git", "clone", "-q", origin, repo); err != nil {
		t.Fatal(out)
	}
	git("checkout", "-q", "-b", "claude/kitt-42")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(repo, "a.txt"), "a")
	git("add", ".")
	git("commit", "-q", "-m", "a")
	write(filepath.Join(repo, "staged.txt"), "b")
	git("add", "staged.txt")
	before, head := git("status", "--porcelain"), git("rev-parse", "HEAD")

	png := "\x89PNG\r\n\x1a\n"
	one, two := filepath.Join(root, "before.png"), filepath.Join(root, "after.png")
	write(one, png+"1\r\n")
	write(two, png+"2")

	out, err := run(repo, "node", script, "KITT-42", one)
	if err != nil {
		t.Fatal(out)
	}
	first := git("ls-remote", "origin", "refs/heads/kitt-pictures")[:40]
	want := "![before](https://github.com/owner/app/blob/" + first + "/kitt-42/" + git("rev-parse", "--short", "HEAD") + "/before.png?raw=true)"
	if out != want {
		t.Errorf("got  %s\nwant %s", out, want)
	}
	if out, err = run(repo, "node", script, "KITT-42", two); err != nil {
		t.Fatal(out)
	}
	files := git("ls-tree", "-r", "--name-only", git("ls-remote", "origin", "refs/heads/kitt-pictures")[:40])
	if !regexp.MustCompile(`^kitt-42/\w+/after\.png\nkitt-42/\w+/before\.png$`).MatchString(files) {
		t.Errorf("the branch holds %q", files)
	}
	if git("status", "--porcelain") != before || git("rev-parse", "HEAD") != head {
		t.Error("the checkout changed")
	}

	text := filepath.Join(root, "text.png")
	write(text, "no picture")
	for _, bad := range [][]string{{"KITT-42"}, {"nonsense", one}, {"KITT-42", text}, {"KITT-42", one, one}} {
		if out, err := run(repo, "node", append([]string{script}, bad...)...); err == nil {
			t.Errorf("%v was accepted: %s", bad, out)
		}
	}
}
