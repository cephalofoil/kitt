package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// A test's command lines go through the real shell: cmd.exe on Windows, sh
// elsewhere. The two share little (cmd has no `;`, no `true`, no `touch`), so a
// line calls the test binary itself, which does the same on every system. Go's
// os/exec tests do it this way.

const lineMarker = "kitt-test-line"

// line is a command line that does steps in order, each a verb and its values:
//
//	print X        X on stdout         warn X        X on stderr
//	env NAME       a variable's value  ignore X      nothing
//	write PATH X   X into a file       remove PATH   a file gone
//	need PATH      exit 1 without it   equal A B     exit 1 when they differ
//	exit N         end with that code
//
// No steps is a line that passes.
func line(steps ...string) string {
	self, _ := os.Executable()
	words := []string{`"` + filepath.ToSlash(self) + `"`, lineMarker}
	for _, s := range steps {
		words = append(words, `"`+s+`"`)
	}
	return strings.Join(words, " ")
}

// tomlLine is line as a TOML value: a literal string, its quotes as they are.
func tomlLine(steps ...string) string { return "'" + line(steps...) + "'" }

// runAsProgram is the test binary as a line's command or as a fake program. It
// comes back only when it is neither.
func runAsProgram() {
	if self, err := os.Executable(); err == nil {
		if data, err := os.ReadFile(self + ".json"); err == nil {
			runFakeProgram(self, data)
		}
	}
	if len(os.Args) > 1 && os.Args[1] == lineMarker {
		runSteps(os.Args[2:])
		os.Exit(0)
	}
}

func runSteps(words []string) {
	stop := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
		os.Exit(1)
	}
	next := func() string {
		if len(words) == 0 {
			fmt.Fprintln(os.Stderr, "a step of the test's line lacks a value")
			os.Exit(99)
		}
		word := words[0]
		words = words[1:]
		return word
	}
	for len(words) > 0 {
		switch verb := next(); verb {
		case "print":
			fmt.Println(next())
		case "warn":
			fmt.Fprintln(os.Stderr, next())
		case "env":
			fmt.Println(os.Getenv(next()))
		case "ignore":
			next()
		case "write":
			path, text := next(), next()
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				stop("%v", err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				stop("%v", err)
			}
		case "remove":
			if err := os.Remove(next()); err != nil {
				stop("%v", err)
			}
		case "need":
			if path := next(); !exists(path) {
				stop("no %s", path)
			}
		case "equal":
			if a, b := next(), next(); a != b {
				stop("%q is not %q", a, b)
			}
		case "exit":
			code, err := strconv.Atoi(next())
			if err != nil {
				code = 99
			}
			os.Exit(code)
		default:
			fmt.Fprintf(os.Stderr, "the test's line has no step %q\n", verb)
			os.Exit(99)
		}
	}
}

// fakeProgram is what a fake gh or herdr does: it notes its arguments, answers
// with the first reply whose If they contain, and ends with Exit.
type fakeProgram struct {
	Replies []fakeReply
	Exit    int
}

type fakeReply struct{ If, Print string }

// useFakeProgram puts a program of this name first on PATH. It answers with what
// it was called with, a line for each call.
func useFakeProgram(t *testing.T, name string, does fakeProgram) func() string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if err := copyProgram(self, path); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(does)
	if err := os.WriteFile(path+".json", data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		data, _ := os.ReadFile(path + ".log")
		return strings.TrimSpace(string(data))
	}
}

// copyProgram is a copy, not a link: Windows does not delete a link to a
// program that runs, and the test's folder has to go.
func copyProgram(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func runFakeProgram(self string, data []byte) {
	var does fakeProgram
	if err := json.Unmarshal(data, &does); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	args := strings.Join(os.Args[1:], " ")
	log, err := os.OpenFile(self+".log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	fmt.Fprintln(log, args)
	log.Close()
	for _, r := range does.Replies {
		if strings.Contains(args, r.If) {
			fmt.Println(r.Print)
			break
		}
	}
	os.Exit(does.Exit)
}

func TestShellWarnsAboutCmdSeparators(t *testing.T) {
	for _, input := range []string{"echo a; echo b", `echo "a;b"; echo c; echo d`, "echo 'a;b'"} {
		got := captureBoth(t, func() { shell(t.TempDir(), input) })
		if runtime.GOOS != "windows" {
			if got != "" {
				t.Errorf("unexpected warning: %s", got)
			}
			continue
		}
		if strings.Count(got, input) != 1 || !strings.Contains(got, "&&") || !strings.Contains(got, " & ") {
			t.Errorf("want one warning naming %q and both alternatives, got %q", input, got)
		}
	}
	for _, input := range []string{`echo "a;b" && echo "c;d"`, "echo a & echo b", "echo a && echo b"} {
		if got := captureBoth(t, func() { shell(t.TempDir(), input) }); got != "" {
			t.Errorf("unexpected warning for %q: %s", input, got)
		}
	}
}

func TestCmdSeparatorLeavesLineUntouched(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd.exe only")
	}
	var out []byte
	var err error
	captureBoth(t, func() { out, err = shell(t.TempDir(), "echo a; echo b").Output() })
	if err != nil || strings.TrimSpace(string(out)) != "a; echo b" {
		t.Fatalf("output %q, error %v", out, err)
	}
}

func TestCmdSeparatorWarningKeepsDBPlaceholder(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd.exe only")
	}
	lane := scopedLane(t, "checks = ['echo {db:SECRET}; echo b']\n[db]\nkind = \"supabase\"\n")
	useFake(t, secretFake())
	got := captureBoth(t, func() { check(lane, true, "", false) })
	noSentinel(t, "separator warning", got)
	if !strings.Contains(got, "echo {db:SECRET}; echo b") {
		t.Errorf("expected the line as written, got %q", got)
	}
}

// What a line may rely on in both shells.
func TestShellRunsALineAsWritten(t *testing.T) {
	for name, c := range map[string]struct {
		line string
		out  string
		code int
	}{
		"passes":                  {line(), "", 0},
		"its exit code":           {line("print", "boom", "exit", "3"), "boom", 3},
		"quotes keep a word":      {line("print", "a  b & c"), "a  b & c", 0},
		"&& goes on":              {line("print", "a") + " && " + line("print", "b"), "a\nb", 0},
		"&& stops at a failure":   {line("exit", "4") + " && " + line("print", "b"), "", 4},
		"|| exit 0 is lenient":    {line("exit", "4") + " || exit 0", "", 0},
		"stderr into the output":  {line("warn", "oops") + " 2>&1", "oops", 0},
		"a file takes the output": {line("print", "x") + " > out.txt && " + line("need", "out.txt"), "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := shell(t.TempDir(), c.line).Output()
			code := 0
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")); got != c.out || code != c.code {
				t.Errorf("%q, exit %d; want %q, exit %d", got, code, c.out, c.code)
			}
		})
	}
}
