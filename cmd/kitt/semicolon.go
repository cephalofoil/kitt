package main

import (
	"fmt"
	"os"
	"runtime"
	"sync"
)

// On Windows kitt runs a line of kitt.toml through cmd, where `;` separates
// nothing: `echo a; echo b` prints "a; echo b" and exits 0, so a check can be
// green although its second part never ran. kitt says so and runs the line as it is.

var semicolonsNamed sync.Map

// warnSemicolon is called by whoever hands a line to shell(), with the line as
// kitt.toml has it: the filled one can hold a database's password, or a `;` of a
// value. It writes to stderr, so output that is read (--json) stays whole, and
// names a line once per run of kitt.
func warnSemicolon(written string) {
	text := semicolonWarning(runtime.GOOS, written)
	if text == "" {
		return
	}
	if _, named := semicolonsNamed.LoadOrStore(written, true); !named {
		fmt.Fprintln(os.Stderr, text)
	}
}

// warnDevLine is warnSemicolon for an app's dev line, which only the herdr app
// runs through shell() (kitt run-env); a herdr terminal runs it in the person's own shell.
func warnDevLine(app App) {
	if herdrNow().kind() == herdrApp {
		warnSemicolon(app.Dev)
	}
}

// semicolonWarning is what to say about a line on a system, "" for nothing.
func semicolonWarning(goos, written string) string {
	if goos != "windows" || !bareSemicolon(written) {
		return ""
	}
	return fmt.Sprintf("warning: `;` does not separate commands on Windows, in the kitt.toml line `%s`: use && (stop at a failure) or & (go on anyway)", written)
}

// bareSemicolon says whether a line has a `;` outside double quotes. Single
// quotes are plain characters to cmd. A \" within quotes does not end them: that
// is how a program is given a quote inside its argument.
func bareSemicolon(line string) bool {
	quoted := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			if quoted && i+1 < len(line) && (line[i+1] == '"' || line[i+1] == '\\') {
				i++
			}
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				return true
			}
		}
	}
	return false
}
