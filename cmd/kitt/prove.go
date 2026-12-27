package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/BurntSushi/toml"
)

// Journey is a `[[journey]]`: one proof kitt can make by itself. Run is a command line
// from the lane's root that drives the app and writes PNGs into {shots}.
type Journey struct {
	Name string            `toml:"name"`
	Run  string            `toml:"run"`
	Env  map[string]string `toml:"env"`
	// Note says what the journey shows, for the proof page.
	Note string `toml:"note"`
}

func checkJourneys(list []Journey, meta toml.MetaData) error {
	for _, key := range meta.Undecoded() {
		if len(key) > 0 && key[0] == "journey" {
			return fail("[[journey]] has a key kitt does not know: %s", key.String())
		}
	}
	seen := map[string]bool{}
	for i, j := range list {
		switch {
		case j.Name == "":
			return fail("[[journey]] number %d needs `name`", i+1)
		case j.Run == "":
			return fail("[[journey]] %s needs `run`, the command line that drives the app", j.Name)
		case seen[j.Name]:
			return fail("[[journey]] %s is named twice", j.Name)
		}
		seen[j.Name] = true
	}
	return nil
}

// The seams of `kitt prove`: proof begin, the device, and whether there is one.
var (
	proofBeginFn    = proofBegin
	proveHasDevice  = func(lane Lane, cfg RepoConfig) bool { return lane.hasExpo(cfg) }
	proveScreenshot = func(lane Lane, cfg RepoConfig) ([]byte, error) {
		dev, err := laneDevice(lane, cfg)
		if err != nil {
			return nil, err
		}
		return dev.screenshot()
	}
)

func cmdProve(args []string) error {
	rest, opts := flags(args, "keep-db", "hosted", "no-post")
	if len(rest) == 0 {
		return fail("usage: kitt prove <journey> [lane] [--keep-db] [--hosted] [--no-post]")
	}
	lane, err := findLane(strings.Join(rest[1:], ""))
	if err != nil {
		return err
	}
	return proveLane(stdout{}, lane, rest[0], opts)
}

// proveLane makes one proof: begin, the journey, its shots and a final screen, end.
// The proof always ends, and with it the emulator and the stack are released.
func proveLane(out io.Writer, lane Lane, name string, opts map[string]string) error {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if cfg.JourneyErr != nil {
		return cfg.JourneyErr
	}
	var journey *Journey
	var names []string
	for i := range cfg.Journeys {
		names = append(names, cfg.Journeys[i].Name)
		if cfg.Journeys[i].Name == name {
			journey = &cfg.Journeys[i]
		}
	}
	if journey == nil {
		if len(names) == 0 {
			return fail("kitt.toml has no [[journey]] named %q (and no journeys at all): see Prove in kitt's README", name)
		}
		return fail("no journey named %q: kitt.toml has %s", name, strings.Join(names, ", "))
	}
	if !lane.Managed {
		return fail("%s is not a lane yet: kitt adopt %s", lane.Name, lane.Name)
	}

	if err := proofBeginFn(lane, opts); err != nil {
		return err
	}
	_ = updateState(func(s *State) {
		if entry := s.Lanes[lane.key()]; entry != nil && entry.Proof != nil {
			entry.Proof.Journey = journey.Name
		}
	})
	// Screens of a hosted database show real people's data: they never go to a third party.
	noPost := opts["no-post"] != ""
	if opts["hosted"] != "" {
		noPost = true
		fmt.Fprintln(out, "hosted proof: the shots and the note are not posted to the tracker (--hosted implies --no-post)")
	}
	ended := false
	defer func() {
		if !ended {
			_, _ = proofEnd(lane, "fail", "the journey did not finish")
		}
	}()

	shots := filepath.Join(configDir(), "shots")
	if err := os.MkdirAll(shots, 0o755); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(shots, lane.Name+"-")
	if err != nil {
		return err
	}
	// What a failed journey wrote (Maestro's failure screenshots) explains the failure: it is kept.
	keepShots := false
	defer func() {
		if !keepShots {
			_ = os.RemoveAll(dir)
		}
	}()
	cfg.shotsDir = dir

	verdict, output := "pass", ""
	texts := []string{journey.Run}
	for _, v := range journey.Env {
		texts = append(texts, v)
	}
	filled, err := cfg.withDB(lane, texts)
	if err != nil {
		verdict, output = "fail", err.Error()
	} else {
		var runErr error
		if output, runErr = runJourney(out, lane, filled, *journey); runErr != nil {
			verdict = "fail"
			output += "\n" + runErr.Error()
		}
	}
	output = scrubProof(filled, output)

	renewStack(lane)
	proof := loadState().Lanes[lane.key()].Proof
	// Tools write into dated subfolders (Maestro: <date>/<flow>/screenshots): every PNG
	// counts, in the order of its path under {shots}.
	var pngs []string
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.ToLower(filepath.Ext(path)) == ".png" {
			if rel, err := filepath.Rel(dir, path); err == nil {
				pngs = append(pngs, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	sort.Strings(pngs)
	for _, rel := range pngs {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		name := filepath.Base(rel)
		if err := proofStore(lane, proof, slug(strings.TrimSuffix(name, filepath.Ext(name)), 48), ".png", data); err != nil {
			return err
		}
	}
	if proveHasDevice(lane, cfg) {
		if png, err := proveScreenshot(lane, cfg); err != nil {
			fmt.Fprintf(out, "warning: no final screen: %v\n", err)
		} else if err := proofStore(lane, proof, slug(journey.Name+" final screen", 48), ".png", png); err != nil {
			return err
		}
	}

	note := journey.Note
	if tail := lastLines(output, 15); tail != "" {
		note = strings.TrimSpace(note + "\n\n" + tail)
	}
	done, err := proofEnd(lane, verdict, scrubProof(filled, note))
	ended = true
	if err != nil {
		return err
	}
	if !noPost {
		postProof(out, lane, filled, *journey, done)
	}
	if verdict != "pass" {
		keepShots = true
		return fail("the journey %s failed: the proof is marked fail; what it wrote is kept in %s", journey.Name, dir)
	}
	return nil
}

// runJourney runs the journey's line from the lane's root with its env. An interrupt
// goes on to the command, and the proof is ended by the caller all the same.
func runJourney(out io.Writer, lane Lane, cfg RepoConfig, j Journey) (string, error) {
	warnSemicolon(j.Run)
	cmd := shell(lane.Path, cfg.expand(j.Run, App{}, lane))
	cmd.Env = os.Environ()
	for key, value := range j.Env {
		cmd.Env = append(cmd.Env, key+"="+cfg.expand(value, App{}, lane))
	}
	var buf bytes.Buffer
	sw := &scrubWriter{w: out, scrub: func(text string) string { return scrubProof(cfg, text) }}
	cmd.Stdout, cmd.Stderr = io.MultiWriter(&buf, sw), io.MultiWriter(&buf, sw)

	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupted)
	if err := cmd.Start(); err != nil {
		return "", err
	}
	finished := make(chan struct{})
	go func() {
		select {
		case <-interrupted:
			_ = cmd.Process.Signal(os.Interrupt)
		case <-finished:
		}
	}()
	err := cmd.Wait()
	close(finished)
	sw.flush()
	select {
	case <-interrupted:
		return buf.String(), fail("interrupted")
	default:
	}
	return buf.String(), err
}

// scrubProof is text on its way to the tracker or the proof page: the database's values
// as {db:KEY}, and the tracker's API key gone.
func scrubProof(cfg RepoConfig, text string) string {
	text = cfg.scrub(text)
	if key, _, err := linearKey(); err == nil {
		text = scrubKey(text, key)
	}
	return text
}

// postProof puts the proof on the lane's ticket through the tracker: Linear hosts the
// shots and shows them, GitHub gets the verdict and note and is told the images stay
// local. A failure only warns: the proof stands as it is.
func postProof(out io.Writer, lane Lane, cfg RepoConfig, j Journey, p ProofState) {
	if len(p.Hosted) > 0 {
		return
	}
	entry := loadState().Lanes[lane.key()]
	if entry == nil {
		return
	}
	id := entry.Ticket
	if id == "" && entry.Issue > 0 {
		id = strconv.Itoa(entry.Issue)
	}
	if id == "" {
		return
	}
	warn := func(err error) {
		fmt.Fprintf(out, "warning: the proof was not posted to %s: %s\n", id, scrubSecrets(err.Error(), ""))
	}
	tr, err := trackerFor(cfg, lane.Path)
	if err != nil {
		warn(err)
		return
	}

	var body strings.Builder
	fmt.Fprintf(&body, "**Proof %s: %s**\n\n%d shots, finished %s (%s ago), on %s.\n", p.Status, j.Name, p.Shots,
		p.Ended.UTC().Format("2006-01-02 15:04 UTC"), ago(p.Ended), orText(lane.Branch, lane.Name))
	if p.Note != "" {
		fmt.Fprintf(&body, "\n%s\n", p.Note)
	}
	up, hosts := tr.(imageUploader)
	if !hosts {
		fmt.Fprintf(&body, "\nThe screenshots stay local: %s\n", p.Dir)
	} else {
		entries, _ := os.ReadDir(p.Dir)
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		body.WriteString("\n")
		for _, e := range entries {
			if strings.ToLower(filepath.Ext(e.Name())) != ".png" {
				continue
			}
			data, err := os.ReadFile(filepath.Join(p.Dir, e.Name()))
			if err != nil {
				warn(err)
				return
			}
			url, err := up.upload(e.Name(), data, "image/png")
			if err != nil {
				warn(err)
				return
			}
			label := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
			fmt.Fprintf(&body, "![%s](%s)\n\n", label, url)
		}
	}
	if err := tr.comment(id, scrubProof(cfg, body.String())); err != nil {
		warn(err)
		return
	}
	fmt.Fprintf(out, "proof posted on %s\n", id)
}
