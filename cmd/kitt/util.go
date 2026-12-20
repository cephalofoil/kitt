package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// run executes a program and returns its trimmed stdout. A non-zero exit is an
// error carrying the first line of stderr.
func run(dir string, name string, args ...string) (string, error) {
	return runTimeout(dir, 30*time.Second, name, args...)
}

func runTimeout(dir string, limit time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return strings.TrimSpace(out.String()), fmt.Errorf("%s %s: %s", name, firstWord(args), lastLines(msg, errorTail))
	}

	return strings.TrimSpace(out.String()), nil
}

// runBytes is run for binary output (a screenshot).
func runBytes(limit time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	return exec.CommandContext(ctx, name, args...).Output()
}

// Check the line as written. The expanded line can contain database secrets.
func warnCmdSeparator(line string) {
	if runtime.GOOS != "windows" {
		return
	}
	quoted := false
	for _, ch := range line {
		switch ch {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				fmt.Fprintf(os.Stderr, "kitt: warning: cmd does not split commands at ';' in %s\n  Use && to stop on failure or & to continue anyway.\n", line)
				return
			}
		}
	}
}

func shell(dir, line string) *exec.Cmd {
	warnCmdSeparator(line)
	return shellCommand(dir, line)
}

// shellLine checks a kitt.toml command before filling {db:KEY}. Pass the
// result to shellCommand, which runs the line untouched on both platforms.
func (c RepoConfig) shellLine(text string, app App, lane Lane) string {
	warnCmdSeparator(text)
	return c.expand(text, app, lane)
}

func shellCommand(dir, line string) *exec.Cmd {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd")
		setRawCmdLine(cmd, `cmd /S /C "`+line+`"`)
	} else {
		cmd = exec.Command("sh", "-c", line)
	}
	cmd.Dir = dir

	return cmd
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

func firstWord(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// norm makes a path comparable: absolute, forward slashes, lower case on Windows.
func norm(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	path = filepath.ToSlash(filepath.Clean(path))
	path = strings.TrimPrefix(path, "//?/")
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// within reports whether path is dir or lies beneath it.
func within(path, dir string) bool {
	p, d := norm(path), norm(dir)
	return p == d || strings.HasPrefix(p, d+"/")
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func listening(port int) bool {
	if port <= 0 {
		return false
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 250*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slug turns a title into a branch-safe name: lower case ASCII, dashes, capped.
func slug(s string, max int) string {
	s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "ae", "Ö", "oe", "Ü", "ue").Replace(s)
	s = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > max {
		s = strings.Trim(s[:max], "-")
		if i := strings.LastIndex(s, "-"); i > max/2 {
			s = s[:i]
		}
	}
	return s
}

// treeOf names the content of a checkout as it stands, committed or not: the
// id of the tree a commit of everything would have. Committing the same files
// leaves it unchanged, which is what keeps a proof valid across the commit.
func treeOf(dir string) string {
	if status, err := run(dir, "git", "status", "--porcelain"); err == nil && status == "" {
		tree, _ := run(dir, "git", "rev-parse", "HEAD^{tree}")
		return tree
	}
	index, err := run(dir, "git", "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return ""
	}
	// A copy of the index keeps its stat cache, so staging into it is quick and
	// the real index is never touched.
	data, err := os.ReadFile(filepath.FromSlash(index))
	if err != nil {
		return ""
	}
	scratch := filepath.Join(os.TempDir(), fmt.Sprintf("kitt-index-%d-%d", os.Getpid(), time.Now().UnixNano()))
	if os.WriteFile(scratch, data, 0o600) != nil {
		return ""
	}
	defer os.Remove(scratch)

	for _, args := range [][]string{{"add", "-A"}, {"write-tree"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+scratch)
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		if args[0] == "write-tree" {
			return strings.TrimSpace(string(out))
		}
	}
	return ""
}

func readJSON(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

// writeJSON replaces the file in one step, so a reader never sees half of it.
func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func fail(format string, args ...any) error {
	return errors.New(fmt.Sprintf(format, args...))
}

// flags splits arguments into positionals and --name[=value] options. Names in
// `bools` take no value.
func flags(args []string, bools ...string) ([]string, map[string]string) {
	isBool := map[string]bool{}
	for _, b := range bools {
		isBool[b] = true
	}
	var rest []string
	opts := map[string]string{}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "--") || arg == "--" {
			rest = append(rest, arg)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		switch {
		case hasValue:
			opts[name] = value
		case isBool[name]:
			opts[name] = "true"
		case i+1 < len(args):
			i++
			opts[name] = args[i]
		default:
			opts[name] = "true"
		}
	}

	return rest, opts
}

// lastLines is the last n non-empty lines of s: a command prints progress first and
// what went wrong last.
func lastLines(s string, n int) string {
	var kept []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			kept = append(kept, line)
		}
	}
	if len(kept) > n {
		kept = kept[len(kept)-n:]
	}
	return strings.Join(kept, "\n")
}

// errorTail is how many lines of a failed command's output an error carries.
const errorTail = 5
