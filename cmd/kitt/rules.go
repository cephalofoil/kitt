package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// rulesHint is how an agent learns of the repo's rules. It names the command,
// not the text: a rule changed later reaches the lanes already at work.
const rulesHint = "This repo has its own rules for work in a lane: run `kitt rules` and read them before you start, " +
	"and again before you hand over. Where they differ from kitt's instructions, the repo's rules win."

// readRules is the text of the file [agent] rules names, "" when it names none.
// It is the main checkout's, for every lane: a rule has one place, and a pull
// request does not bring rules of its own.
func readRules(mainRoot, name string) (string, error) {
	if name = strings.TrimSpace(name); name == "" {
		return "", nil
	}
	path := filepath.Join(mainRoot, filepath.FromSlash(name))
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fail("[agent] rules names %s, which is not in the main checkout (%s)", name, mainRoot)
		}
		return "", fail("[agent] rules: %v", err)
	}
	text := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if text == "" {
		return "", fail("[agent] rules names %s, which is empty", name)
	}
	return text, nil
}

// rulesOf are a lane's rules, by the main checkout's kitt.toml.
func rulesOf(lane Lane) (string, error) {
	if lane.Main == "" {
		return "", nil
	}
	return readRules(lane.Main, loadRepoConfig(lane.Main, "").Agent.Rules)
}

// withRules puts the hint under a prompt kitt hands over, when the repo has rules.
func withRules(lane Lane, prompt string) string {
	if prompt == "" || strings.Contains(prompt, rulesHint) {
		return prompt
	}
	if text, _ := rulesOf(lane); text == "" {
		return prompt
	}
	return prompt + "\n\n" + rulesHint
}

// noteRules says it when the rules a lane's agent should get cannot be read.
func noteRules(lane Lane) {
	if _, err := rulesOf(lane); err != nil {
		fmt.Printf("  note    %s: the agent works without them\n", strings.TrimPrefix(err.Error(), "kitt: "))
	}
}

// cmdRules prints the repo's rules for work in a lane. --hint prints only the
// sentence that points to them, and nothing outside a lane or without rules:
// the plugins put it into the system prompt.
func cmdRules(args []string) error {
	rest, opts := flags(args, "hint")
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	text, err := rulesOf(lane)
	if err != nil {
		return err
	}
	switch {
	case opts["hint"] != "":
		if text != "" && lane.Managed && !lane.IsMain {
			fmt.Println(rulesHint)
		}
	case text == "":
		fmt.Printf("%s has no rules of its own: [agent] rules in kitt.toml names the file\n", lane.Repo)
	default:
		fmt.Println(text)
	}
	return nil
}
