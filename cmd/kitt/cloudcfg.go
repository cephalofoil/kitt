package main

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// CloudCfg is a repo's `[cloud]` section: how the project runs in a Claude cloud
// session. The plugin's skill kitt:factory and its stack.py run it there; on this
// machine kitt only checks it. The lines run through `sh -c`, from the repo's root.
type CloudCfg struct {
	// Install is what the stack needs on the machine (a CLI, images). It becomes the
	// setup script of the cloud environment, which keeps the result, and runs there
	// without the repo's own placeholders.
	Install []string `toml:"install"`
	// Start brings the stack up (database, api) and returns; Ready exits 0 once it answers.
	Start []string `toml:"start"`
	Ready []string `toml:"ready"`
	Stop  []string `toml:"stop"`
	// StackWait is how long Start and Ready may take together, ChecksWait how long a
	// run waits for the checks of its pull request. Both default to 10m.
	StackWait  string `toml:"stack_wait"`
	ChecksWait string `toml:"checks_wait"`
}

// cloudDuration is the part of Go's durations stack.py reads as well.
var cloudDuration = regexp.MustCompile(`^(\d+h)?(\d+m)?(\d+s)?$`)

// checkCloud says what is wrong with [cloud], nil for nothing. apps are the file's
// own: stack.py does not see the ones kitt detects.
func checkCloud(cfg CloudCfg, apps []App, meta toml.MetaData) error {
	if err := unknownKeys(meta, "cloud"); err != nil {
		return err
	}
	for _, list := range []struct {
		key   string
		lines []string
	}{{"install", cfg.Install}, {"start", cfg.Start}, {"ready", cfg.Ready}, {"stop", cfg.Stop}} {
		for _, line := range list.lines {
			if strings.TrimSpace(line) == "" {
				return fail("[cloud] %s has an empty line", list.key)
			}
			if strings.ContainsAny(line, "\r\n") {
				return fail("[cloud] %s: one command per entry, without a line break in it", list.key)
			}
			for _, m := range placeholder.FindAllStringSubmatch(line, -1) {
				if list.key == "install" {
					return fail("[cloud] install cannot use %s: it runs before there is a checkout", m[0])
				}
				if m[1] == "port" && !slices.ContainsFunc(apps, func(a App) bool { return a.Name == m[2] && a.Port != 0 }) {
					return fail("[cloud] %s cannot use %s: write {port:<app>}, with an [[app]] of kitt.toml that has a port", list.key, m[0])
				}
				if m[1] == "db" || m[1] == "shots" {
					return fail("[cloud] %s cannot use %s: nothing fills it in the cloud", list.key, m[0])
				}
			}
		}
	}
	if len(cfg.Start) > 0 && len(cfg.Ready) == 0 {
		return fail("[cloud] start needs ready: a command that exits 0 once the stack answers")
	}
	if len(cfg.Start) == 0 && len(cfg.Ready)+len(cfg.Stop) > 0 {
		return fail("[cloud] ready and stop need start")
	}
	for _, wait := range [][2]string{{"stack_wait", cfg.StackWait}, {"checks_wait", cfg.ChecksWait}} {
		if wait[1] == "" {
			continue
		}
		if d, err := time.ParseDuration(wait[1]); err != nil || d <= 0 || !cloudDuration.MatchString(wait[1]) {
			return fail("[cloud] %s is a time such as 20m or 1h30m, not %q", wait[0], wait[1])
		}
	}
	return nil
}
