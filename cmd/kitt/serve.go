package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// kitt serve keeps the view model (viewmodel.go) up to date in view.json, for
// the UIs to read when it changes: the herdr app's mod watches its folder. It
// reads the lanes every few seconds and GitHub through the shared PR cache,
// and wakes at once when kitt act pokes it. One runs at a time.
//
//   kitt serve              run in this terminal (until ctrl-c)
//   kitt serve --detach     start one in the background, unless one runs
//   kitt serve --status     {"running", "pid", "view", "generated_at"} as JSON
//   kitt serve --stop       end the one that runs
//   kitt view               the view model once, without a daemon

const (
	serveInterval  = 3 * time.Second
	serveKeepAlive = 20 * time.Second
)

// uiDir is where kitt keeps what its UIs read: view.json, the last act's
// result, what runs now, the daemon's pid and log.
func uiDir() string { return filepath.Join(configDir(), "ui") }

func uiFile(name string) string { return filepath.Join(uiDir(), name) }

// uiPrefs are the few choices a UI makes that kitt remembers for every UI.
type uiPrefs struct {
	ShowAll bool `json:"show_all"`
}

func loadPrefs() uiPrefs {
	var p uiPrefs
	if data, err := os.ReadFile(uiFile("prefs.json")); err == nil {
		_ = json.Unmarshal(data, &p)
	}
	return p
}

func savePrefs(p uiPrefs) error {
	data, _ := json.MarshalIndent(p, "", "  ")
	return writeAtomic(uiFile("prefs.json"), append(data, '\n'))
}

// actNote is the last act's result, and busy what runs now: the status line.
type actNote struct {
	At      time.Time `json:"at"`
	Message string    `json:"message"`
	Tone    Tone      `json:"tone"`
}

func readNote(name string) *actNote {
	data, err := os.ReadFile(uiFile(name))
	if err != nil {
		return nil
	}
	var n actNote
	if json.Unmarshal(data, &n) != nil {
		return nil
	}
	return &n
}

func writeNote(name, message string, tone Tone) {
	data, _ := json.Marshal(actNote{At: time.Now().UTC(), Message: message, Tone: tone})
	_ = writeAtomic(uiFile(name), data)
}

// poke wakes a running daemon: it reads again at once.
func poke() {
	_ = writeAtomic(uiFile("poke"), []byte(time.Now().UTC().Format(time.RFC3339Nano)))
}

// statusOf is the status line: what runs now, else the last act's result for a
// minute, else nothing.
func statusOf() StatusLine {
	if busy := readNote("busy.json"); busy != nil && time.Since(busy.At) < 15*time.Minute {
		return StatusLine{Text: "… " + busy.Message, Tone: toneWarn}
	}
	if last := readNote("act.json"); last != nil && time.Since(last.At) < time.Minute {
		return StatusLine{Text: last.Message, Tone: last.Tone}
	}
	return StatusLine{Text: "", Tone: toneFg}
}

// gather reads everything the view is built from: the lanes (with GitHub when
// withPRs), the open pull requests without a lane, the phone.
func gather(withPRs bool) viewIn {
	prefs := loadPrefs()
	in := viewIn{ShowAll: prefs.ShowAll, Ready: true, Interval: int(serveInterval / time.Second), Kinds: installed(), Status: statusOf()}
	global := loadGlobal()
	for _, repo := range global.Repos {
		in.Repos = append(in.Repos, repo.Name)
	}
	lanes := views(withPRs)
	hasLane := map[string]bool{}
	configs := map[string]RepoConfig{}
	for _, lane := range lanes {
		cfg, ok := configs[lane.Main+"\x00"+lane.Path]
		if !ok {
			cfg = loadRepoConfig(lane.Main, lane.Path)
			configs[lane.Main+"\x00"+lane.Path] = cfg
		}
		item := laneIn{View: lane, Usual: laneUsualKind(lane, cfg), Team: cfg.Tracker.linearTeam()}
		if lane.Managed {
			item.Sheet = laneSheet(lane.Lane, item.Team)
			hasLane[lane.Repo+"\x00"+lane.Branch] = true
			item.Blocked = blockingLease(lane.Repo, lane.key())
			item.Openings, item.Chosen = laneOpenings(lane, cfg, item.Blocked)
		}
		in.Lanes = append(in.Lanes, item)
	}
	links := map[string]linkRepo{}
	phoneApp := false
	in.Trackers = map[string]string{}
	in.NoStatus = map[string]bool{}
	in.Bases = map[string]string{}
	bySlug := map[string]string{}
	for _, repo := range global.Repos {
		cfg := loadRepoConfig(repo.Path, "")
		links[repo.Name] = linkRepo{cfg.Tracker.linearTeam(), repo.Path}
		in.Bases[repo.Name] = cfg.Base
		in.Trackers[repo.Name] = cmp.Or(cfg.Tracker.Kind, "github")
		if !cfg.Tracker.showStatus() {
			in.NoStatus[repo.Name] = true
		}
		if slug := repoSlug(repo.Path); slug != "" {
			bySlug[slug] = repo.Name
		}
		if withPRs {
			for _, pr := range openPRsOf(repo.Path, 45*time.Second) {
				if !hasLane[repo.Name+"\x00"+pr.Branch] {
					in.PRs = append(in.PRs, prRow{Repo: repo.Name, PR: pr})
				}
			}
		}
		phoneApp = phoneApp || cfg.expo() != nil
	}
	if withPRs {
		shown := map[string]bool{}
		for _, repo := range global.Repos {
			shown[repo.Name] = !in.NoStatus[repo.Name]
		}
		// Your pull requests across GitHub: those no lane holds.
		me, mine, _ := myPRs(time.Minute)
		in.Me = me
		for _, m := range mine {
			m.Repo = bySlug[strings.ToLower(m.PR.Repo)]
			if m.Repo != "" && hasLane[m.Repo+"\x00"+m.PR.Branch] {
				continue
			}
			in.Mine = append(in.Mine, m)
		}
		of := make([]*LaneView, len(in.Lanes))
		for i := range in.Lanes {
			of[i] = &in.Lanes[i].View
		}
		fillLinked(links, of, in.PRs, in.Mine)
		in.Yours = readYours(global.Repos, links)
		fillKin(links, in.Lanes, in.PRs, in.Mine, in.Yours)
		addSubs(&in)
		for i := range in.Yours {
			t := &in.Yours[i]
			t.Openings, t.Chosen = newOpeningsFor(t.Ticket.ID, t.Repo, blockingLease(t.Repo, ""), true)
			t.Usual = repoUsualKind(t.Repo)
		}
		fillTicketStates(in.Lanes, global.Repos, shown, in.Trackers)
	}
	if phoneApp {
		in.Phone = phoneHeader(loadState().Device)
	}
	in.Sources = []Source{
		{Name: "github", OK: hasTool("gh")},
		{Name: "herdr", OK: hasHerdr()},
	}
	return in
}

// viewNow builds the view model from what is there now.
func viewNow() View {
	v := buildView(gather(true))
	v.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	return v
}

func cmdView(args []string) error {
	v := viewNow()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// --- the writer -------------------------------------------------------------------

// viewWriter writes view.json atomically, and only when it changed (the clock
// aside), or when it is older than the keep-alive: a UI that sees an old
// generated_at knows the daemon is gone.
type viewWriter struct {
	path string
	last []byte
	at   time.Time
}

func newViewWriter(path string) *viewWriter {
	w := &viewWriter{path: path}
	if data, err := os.ReadFile(path); err == nil {
		var v View
		if json.Unmarshal(data, &v) == nil {
			w.last = clockless(v)
			if t, err := time.Parse(time.RFC3339, v.GeneratedAt); err == nil {
				w.at = t
			}
		}
	}
	return w
}

func clockless(v View) []byte {
	v.GeneratedAt = ""
	data, _ := json.Marshal(v)
	return data
}

// write reports whether it wrote.
func (w *viewWriter) write(v View, now time.Time) (bool, error) {
	same := bytes.Equal(clockless(v), w.last)
	if same && now.Sub(w.at) < serveKeepAlive {
		return false, nil
	}
	v.GeneratedAt = now.UTC().Format(time.RFC3339)
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return false, err
	}
	if err := writeAtomic(w.path, append(data, '\n')); err != nil {
		return false, err
	}
	w.last, w.at = clockless(v), now
	return true, nil
}

// writeAtomic replaces a file by renaming a temporary one over it. On Windows a
// reader holding the file open can refuse the rename for a moment: it is tried
// again a few times.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	for try := 0; ; try++ {
		err = os.Rename(name, path)
		if err == nil || try == 10 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// --- the daemon -------------------------------------------------------------------

type serveStatus struct {
	Running     bool   `json:"running"`
	PID         int    `json:"pid"`
	View        string `json:"view"`
	Dir         string `json:"dir"`
	GeneratedAt string `json:"generated_at"`
}

func servePID() int {
	data, err := os.ReadFile(uiFile("serve.pid"))
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	if pid == os.Getpid() || !processAlive(pid) {
		return 0
	}
	return pid
}

func currentServeStatus() serveStatus {
	st := serveStatus{View: uiFile("view.json"), Dir: uiDir()}
	st.PID = servePID()
	st.Running = st.PID > 0
	if data, err := os.ReadFile(st.View); err == nil {
		var v struct {
			GeneratedAt string `json:"generated_at"`
		}
		_ = json.Unmarshal(data, &v)
		st.GeneratedAt = v.GeneratedAt
	}
	return st
}

func cmdServe(args []string) error {
	_, opts := flags(args, "detach", "status", "stop")
	switch {
	case opts["status"] != "":
		return json.NewEncoder(os.Stdout).Encode(currentServeStatus())
	case opts["stop"] != "":
		pid := servePID()
		if pid == 0 {
			fmt.Println("kitt serve is not running")
			return nil
		}
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
		_ = os.Remove(uiFile("serve.pid"))
		fmt.Printf("stopped kitt serve (pid %d)\n", pid)
		return nil
	case opts["detach"] != "":
		if pid := servePID(); pid > 0 {
			return json.NewEncoder(os.Stdout).Encode(currentServeStatus())
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		// It inherits KITT_HERDR, so it drives the same herdr as this one.
		cmd := exec.Command(exe, "serve")
		detach(cmd)
		if err := cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Process.Release()
		// The new one writes its pid as it starts: wait for it, briefly.
		for i := 0; i < 50 && servePID() == 0; i++ {
			time.Sleep(40 * time.Millisecond)
		}
		return json.NewEncoder(os.Stdout).Encode(currentServeStatus())
	}
	return serve()
}

func serve() error {
	if pid := servePID(); pid > 0 {
		fmt.Printf("kitt serve runs already (pid %d)\n", pid)
		return nil
	}
	if err := os.MkdirAll(uiDir(), 0o755); err != nil {
		return err
	}
	// Two starts at once (the board and its button both start it) both find
	// no pid: the lock lets one of them serve. The other leaves quietly.
	release, err := holdLock(uiFile("serve.lock"))
	if err != nil {
		fmt.Println("kitt serve runs already")
		return nil
	}
	defer release()
	if err := writeAtomic(uiFile("serve.pid"), []byte(strconv.Itoa(os.Getpid()))); err != nil {
		return err
	}
	defer func() {
		if data, _ := os.ReadFile(uiFile("serve.pid")); strings.TrimSpace(string(data)) == strconv.Itoa(os.Getpid()) {
			_ = os.Remove(uiFile("serve.pid"))
		}
	}()
	logf := serveLog()
	defer logf.Close()
	logf.Printf("serving %s (pid %d)", uiFile("view.json"), os.Getpid())

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	writer := newViewWriter(uiFile("view.json"))
	lastPoke := pokeStamp()
	self := ownBinary()

	publish := func(fresh bool) {
		if fresh {
			// A refresh asked for reads GitHub and the tracker again, not their caches.
			prMu.Lock()
			prByDir = map[string]prCache{}
			prMu.Unlock()
			forgetLinked()
		}
		v := buildView(gather(true))
		if wrote, err := writer.write(v, time.Now()); err != nil {
			logf.Printf("writing the view: %v", err)
		} else if wrote {
			logf.Printf("view: %d lanes, %d PRs, %d waiting", v.Header.Lanes, v.Header.PRsWithoutLane, v.Header.NeedsMe)
		}
	}
	publish(false)
	for {
		// kitt was built again: this one runs the old code, which would
		// write the old view. It leaves; the mod starts the new one.
		if self.changed() {
			logf.Printf("kitt changed on disk: leaving, so the new kitt serves")
			return nil
		}
		deadline := time.Now().Add(serveInterval)
		fresh := false
		for time.Now().Before(deadline) {
			select {
			case <-stop:
				logf.Printf("stopped")
				return nil
			case <-time.After(150 * time.Millisecond):
			}
			if stamp := pokeStamp(); stamp != lastPoke {
				lastPoke, fresh = stamp, readNote("refresh.json") != nil
				_ = os.Remove(uiFile("refresh.json"))
				break
			}
		}
		publish(fresh)
	}
}

// binaryStamp is what kitt's own executable looked like on disk when it
// started: a rebuild (go build, kitt herdr install after it) changes it.
type binaryStamp struct {
	path string
	mod  time.Time
	size int64
}

func ownBinary() binaryStamp {
	exe, err := os.Executable()
	if err != nil {
		return binaryStamp{}
	}
	return stampOf(exe)
}

func stampOf(path string) binaryStamp {
	fi, err := os.Stat(path)
	if err != nil {
		return binaryStamp{}
	}
	return binaryStamp{path, fi.ModTime(), fi.Size()}
}

// changed says whether the file was replaced since. A file gone for a moment
// (mid-build) is not a change: the next look sees the new one.
func (b binaryStamp) changed() bool {
	if b.path == "" {
		return false
	}
	now := stampOf(b.path)
	return now.path != "" && (!now.mod.Equal(b.mod) || now.size != b.size)
}

func pokeStamp() string {
	data, _ := os.ReadFile(uiFile("poke"))
	return string(data)
}

// logger writes serve.log, kept under 1 MiB (the old half moves to serve.log.1).
type logger struct {
	f io.WriteCloser
}

func serveLog() *logger {
	path := uiFile("serve.log")
	if info, err := os.Stat(path); err == nil && info.Size() > 1<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return &logger{f: nopCloser{io.Discard}}
	}
	return &logger{f: f}
}

func (l *logger) Printf(format string, args ...any) {
	fmt.Fprintf(l.f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

func (l *logger) Close() { l.f.Close() }

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }
