package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The test card is how a lane hands its change to the person who decides on the
// merge: one comment on the ticket that says what is new, how to try it and what
// was not checked. The agent writes it as Markdown; kitt holds it to a size a
// person reads, hosts its pictures, and keeps it one comment per lane.

const cardUsage = `usage: kitt card init [lane]                    start the lane's card (or keep the one there) and print what belongs on it
       kitt card post [file.md] [--lane l]     put it on the ticket, or on the pull request without one; again: the same comment, edited
             [--dry-run] [--not-visible why]     --dry-run: print it · --not-visible: why a card has no picture where [proof] mode = "required"
       kitt card pair <before.png> <after.png>  both side by side as one picture
             [--crop x,y,w,h] [--out f.png]      --crop: only this part of each, in the file's pixels
       kitt card [status] [lane]               where the lane's card is, and whether the code changed since`

const (
	cardMaxPictures = 3
	cardMaxText     = 2500
	// A phone's screenshot is about 2.2 times as high as wide. What is taller is
	// scaled down to nothing in a ticket's column.
	cardMaxTall = 2.6
)

// CardState is the lane's card as kitt last posted it.
type CardState struct {
	ID string `json:"id"`
	// On is what the comment is on: ENG-123, #412, or PR #566.
	On       string    `json:"on"`
	Commit   string    `json:"commit"`
	Tree     string    `json:"tree,omitempty"`
	Pictures int       `json:"pictures,omitempty"`
	At       time.Time `json:"at"`
}

// proofModes is [proof] mode: what a repo wants of pictures on a card.
var proofModes = []string{"off", "suggest", "required"}

func checkProofMode(mode string) error {
	for _, m := range proofModes {
		if mode == "" || mode == m {
			return nil
		}
	}
	return fail("[proof] mode %q is not known: use \"off\", \"suggest\" or \"required\"", mode)
}

// mode is [proof] mode with its default.
func (p ProofCfg) mode() string { return orText(p.Mode, "suggest") }

// cardModeHint tells the agent what its repo wants of pictures.
func cardModeHint(mode string) string {
	switch mode {
	case "off":
		return "pictures: none in this repo ([proof] mode = \"off\")."
	case "required":
		return "pictures: a change a person can see needs one to three ([proof] mode = \"required\"). For one nobody can see: --not-visible \"why\"."
	}
	return "pictures: post the card without any ([proof] mode = \"suggest\"). When the change is one to look at, tell the person in one line which picture you would add and why; take it only when they say yes."
}

// cardHints are the template's lines to be replaced: a card that still has one is not written yet.
var cardHints = []string{
	"(what changed for the person using the app, in one line)",
	"(two to four sentences: how it was, how it is now, what stays as it was)",
	"(do this: this is what you see)",
	"(the edge case worth trying: this is what you see)",
	"(which tests cover what, and whether CI is green)",
	"(what nobody has looked at yet, such as the look on an iPhone)",
	"(a choice you made that the person may want otherwise; leave the line out when there is none)",
}

var cardTemplate = fmt.Sprintf(`**Ready to test: %s**

**What is new?** %s

**How to test it:**
1. %s
2. %s

**Checked:** %s
**Not checked:** %s
**Please decide:** %s
`, cardHints[0], cardHints[1], cardHints[2], cardHints[3], cardHints[4], cardHints[5], cardHints[6])

const cardGuide = `Write it for the person who tests the change, who has not read the code:
- in the ticket's language, the headings too, in plain words: no file names, no function names
- three to five steps at most, each with what is to be seen
- say what was not checked; a card that hides it is worth nothing
- a picture is a line ![what it shows](file.png), its path relative to the card: at most three, each large and cut to what changed
  (kitt card pair before.png after.png --crop x,y,w,h puts two side by side)`

func cmdCard(args []string) error {
	sub := "status"
	if len(args) > 0 {
		switch args[0] {
		case "init", "post", "pair", "status":
			sub, args = args[0], args[1:]
		case "help":
			args = []string{"--help"}
		}
	}
	for _, a := range args {
		if a == "--help" || a == "-h" {
			fmt.Println(cardUsage)
			return nil
		}
	}
	rest, opts := flags(args, "dry-run")
	if sub == "pair" {
		return cardPair(stdout{}, rest, opts)
	}
	name := strings.Join(rest, "")
	if sub == "post" {
		name = opts["lane"]
	}
	lane, err := findLane(name)
	if err != nil {
		return err
	}
	if !lane.Managed || lane.State == nil {
		return fail("%s is not a lane yet: kitt adopt %s", lane.Name, lane.Name)
	}
	switch sub {
	case "init":
		return cardInit(stdout{}, lane)
	case "post":
		if len(rest) > 1 {
			return fail("%s", cardUsage)
		}
		return cardPost(stdout{}, lane, strings.Join(rest, ""), opts)
	}
	fmt.Println(cardStatus(lane))
	return nil
}

func cardFile(lane Lane) string {
	return filepath.Join(configDir(), "cards", lane.Repo, lane.Name+".md")
}

func cardStatus(lane Lane) string {
	c := lane.State.Card
	if c == nil {
		return lane.Name + ": no test card yet: kitt card init"
	}
	old := ""
	if treeOf(lane.Path) != c.Tree {
		old = "  (the code changed since)"
	}
	return fmt.Sprintf("%s: test card on %s, %s ago, of %s%s", lane.Name, c.On, ago(c.At), shortSHA(c.Commit), old)
}

func shortSHA(sha string) string { return sha[:min(7, len(sha))] }

// cardInit starts the card's file, outside the repo. One written for this lane is
// kept; one older than the lane was another lane's of the same name.
func cardInit(out io.Writer, lane Lane) error {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if cfg.ProofErr != nil {
		return cfg.ProofErr
	}
	path := cardFile(lane)
	said := "started"
	if info, err := os.Stat(path); err == nil && info.ModTime().After(lane.State.Created) {
		said = "kept the lane's card"
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(cardTemplate), 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "%s  %s\n\n%s\n- %s\n\nthen: kitt card post\n", said, path, cardGuide, cardModeHint(cfg.Proof.mode()))
	return nil
}

// --- posting ---------------------------------------------------------------------

// cardPicture is ![alt](path) or ![alt](<path with spaces>).
var cardPicture = regexp.MustCompile(`!\[([^\]\n]*)\]\((?:<([^>\n]+)>|([^)\n]+))\)`)

// cardFooter is a card's last line; it tells a card from every other comment.
var cardFooter = regexp.MustCompile("kitt test card · `?([^`·]+?)`? ·[^\n]*$")

// cardBranch is the branch a card is of, "" for any other comment.
func cardBranch(body string) string {
	if m := cardFooter.FindStringSubmatch(strings.TrimSpace(body)); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// Swapped in tests: both ask GitHub.
var (
	cardPRs    = branchPR
	cardLinked = laneLinked
)

// cardImage is a picture of the card on this machine.
type cardImage struct {
	path, mime string
	data       []byte
}

// readCard checks a card's text and pictures; images are keyed by the path as written.
func readCard(text, dir, mode, notVisible string) (map[string]cardImage, int, error) {
	if strings.TrimSpace(text) == "" {
		return nil, 0, fail("the card is empty")
	}
	for _, hint := range cardHints {
		if strings.Contains(text, hint) {
			return nil, 0, fail("the card still has a line of the template: %s", hint)
		}
	}
	if n := utf8.RuneCountInString(cardPicture.ReplaceAllString(text, "")); n > cardMaxText {
		return nil, 0, fail("the card has %d characters, at most %d: it is read in a minute; the details belong in the pull request", n, cardMaxText)
	}
	images := map[string]cardImage{}
	found := cardPicture.FindAllStringSubmatch(text, -1)
	switch {
	case len(found) > 0 && mode == "off":
		return nil, 0, fail("this repo wants no pictures on a card ([proof] mode = \"off\")")
	case len(found) == 0 && mode == "required" && notVisible == "":
		return nil, 0, fail("this repo wants a picture of what changed ([proof] mode = \"required\"): add one, or --not-visible \"why nobody can see the change\"")
	case len(found) > cardMaxPictures:
		return nil, 0, fail("the card has %d pictures, at most %d: keep those that show the change", len(found), cardMaxPictures)
	}
	for _, m := range found {
		src := strings.TrimSpace(m[2] + m[3])
		if strings.HasPrefix(src, "https://") {
			continue // hosted already
		}
		path := filepath.FromSlash(src)
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, 0, fail("the card's picture %s could not be read: %v", src, err)
		}
		mime := http.DetectContentType(data)
		if mime != "image/png" && mime != "image/jpeg" {
			return nil, 0, fail("the card's picture %s is no PNG or JPEG", src)
		}
		w, h, err := imageSize(path)
		if err != nil {
			return nil, 0, err
		}
		if float64(h) > cardMaxTall*float64(w) {
			return nil, 0, fail("the card's picture %s is %d x %d px: so tall that nothing on it can be read in the ticket; cut it to what changed", src, w, h)
		}
		images[src] = cardImage{path: path, mime: mime, data: data}
	}
	return images, len(found), nil
}

// cardTicket is the ticket a card goes on: the lane's own, else the one the tracker
// itself links to the lane's pull request. A ticket only the branch names is a guess
// and gets nothing. nil when there is none in the repo's tracker.
func cardTicket(lane Lane, cfg RepoConfig) *laneTicket {
	t := ownTicket(lane.State)
	if t == nil {
		if linked := cardLinked(lane, cfg); linked.known() {
			t = &laneTicket{ID: linked.ID, On: linked.On}
		}
	}
	if t == nil || (t.On == "linear") != cfg.Tracker.linear() {
		return nil
	}
	return t
}

func cardPost(out io.Writer, lane Lane, file string, opts map[string]string) error {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if cfg.ProofErr != nil {
		return cfg.ProofErr
	}
	if lane.IsMain || lane.Branch == "" {
		return fail("a test card is of a lane's branch")
	}
	if file == "" {
		file = cardFile(lane)
	}
	raw, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return fail("no card at %s: kitt card init starts it", file)
	} else if err != nil {
		return err
	}
	text := strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n"))
	images, pictures, err := readCard(text, filepath.Dir(file), cfg.Proof.mode(), opts["not-visible"])
	if err != nil {
		return err
	}
	// Screens of a hosted database show real people's data: they never go to a third party.
	if st := lane.State; pictures > 0 && (st.Hosted != nil || (st.Proof != nil && len(st.Proof.Hosted) > 0)) {
		return fail("this lane ran on a hosted database: its screens show real people's data and are not posted; take the pictures out of the card")
	}
	dirty, err := run(lane.Path, "git", "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return err
	}
	if strings.TrimSpace(dirty) != "" {
		return fail("tracked files have uncommitted changes: commit them first, the card is of a commit")
	}
	head, err := run(lane.Path, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}

	pr, prErr := cardPRs(lane.Main, lane.Branch)
	ticket := cardTicket(lane, cfg)
	var tr tracker
	var id, on string
	switch {
	case ticket != nil:
		if tr, err = trackerFor(cfg, lane.Path); err != nil {
			return err
		}
		id, on = strings.TrimPrefix(ticket.ID, "#"), ticket.ID
	case prErr != nil:
		return fail("%s has no ticket, and its pull request could not be read: %v", lane.Name, prErr)
	case pr == nil:
		return fail("%s has no ticket and no pull request to put the card on: open the pull request first", lane.Name)
	default:
		tr, id, on = cardPRTracker(lane.Path), strconv.Itoa(pr.Number), fmt.Sprintf("PR #%d", pr.Number)
	}

	foot := "kitt test card · `" + lane.Branch + "` · "
	if pr != nil {
		foot += fmt.Sprintf("[PR #%d](%s) · ", pr.Number, pr.URL)
	}
	foot += "commit " + shortSHA(head)
	// host fills in where each picture is; nothing is uploaded for a dry run.
	compose := func(host func(src string, img cardImage) (string, error)) (string, error) {
		var failed error
		body := cardPicture.ReplaceAllStringFunc(text, func(whole string) string {
			m := cardPicture.FindStringSubmatch(whole)
			src := strings.TrimSpace(m[2] + m[3])
			img, local := images[src]
			if !local || failed != nil {
				return whole
			}
			url, err := host(src, img)
			if err != nil {
				failed = err
				return whole
			}
			if url == "" {
				return fmt.Sprintf("*(picture: %s; it stays on the machine that made it)*", orText(m[1], filepath.Base(img.path)))
			}
			return "![" + m[1] + "](" + url + ")"
		})
		return scrubProof(cfg, body+"\n\n---\n"+foot), failed
	}
	up, hosts := tr.(imageUploader)
	if opts["dry-run"] != "" {
		body, _ := compose(func(src string, _ cardImage) (string, error) {
			if !hosts {
				return "", nil
			}
			return src, nil
		})
		fmt.Fprintf(out, "dry run: would go on %s\n\n%s\n", on, body)
		return nil
	}
	ed, ok := tr.(commentEditor)
	if !ok {
		return fail("the %s tracker cannot keep a comment up to date", tr.kind())
	}

	// The comment there already: the one kitt remembers, else this branch's on the
	// ticket (the lane was made anew). Not knowing is an error: it would post a second one.
	comment := ""
	if c := lane.State.Card; c != nil && c.On == on {
		comment = c.ID
	} else {
		list, err := ed.comments(id)
		if err != nil {
			return fail("the comments of %s could not be read, so the card was not posted: %v", on, err)
		}
		for _, c := range list {
			if c.Mine && cardBranch(c.Body) == lane.Branch {
				comment = c.ID
			}
		}
	}

	sent := map[string]string{}
	body, err := compose(func(src string, img cardImage) (string, error) {
		if !hosts {
			return "", nil
		}
		if sent[src] == "" {
			url, err := up.upload(filepath.Base(img.path), img.data, img.mime)
			if err != nil {
				return "", err
			}
			sent[src] = url
		}
		return sent[src], nil
	})
	if err != nil {
		return err
	}
	verb := "updated"
	if comment != "" {
		if err := ed.editComment(comment, body); err != nil {
			fmt.Fprintf(out, "the card could not be edited (%s): posting a new one\n", firstLine(err.Error()))
			comment = ""
		}
	}
	if comment == "" {
		verb = "posted"
		if comment, err = ed.postComment(id, body); err != nil {
			return err
		}
	}
	card := &CardState{ID: comment, On: on, Commit: head, Tree: treeOf(lane.Path), Pictures: pictures, At: time.Now()}
	if err := updateState(func(s *State) { s.laneEntry(lane).Card = card }); err != nil {
		return err
	}
	fmt.Fprintf(out, "test card %s on %s\n", verb, on)
	if pr == nil {
		fmt.Fprintln(out, "it names no pull request: there is none yet, or GitHub did not say; post it again once there is")
	}
	if pictures > 0 && !hosts {
		fmt.Fprintln(out, "GitHub takes no pictures from kitt: the card says they stay on this machine")
	}
	return nil
}

// cardPRTracker is where a pull request's comments are, whatever the repo's tracker:
// to gh a pull request is an issue. Swapped in tests.
var cardPRTracker = func(dir string) tracker { return ghTracker{dir: dir} }

// --- the pair --------------------------------------------------------------------

func parseCrop(text string) (image.Rectangle, error) {
	bad := fail("--crop %q: x,y,w,h in the file's pixels", text)
	parts := strings.Split(text, ",")
	if len(parts) != 4 {
		return image.Rectangle{}, bad
	}
	var n [4]int
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || v < 0 {
			return image.Rectangle{}, bad
		}
		n[i] = v
	}
	if n[2] == 0 || n[3] == 0 {
		return image.Rectangle{}, bad
	}
	return image.Rect(n[0], n[1], n[0]+n[2], n[1]+n[3]), nil
}

// cardPair puts two shots side by side, each cut to the same part.
func cardPair(out io.Writer, rest []string, opts map[string]string) error {
	if len(rest) != 2 {
		return fail("usage: kitt card pair <before.png> <after.png> [--crop x,y,w,h] [--out file.png]")
	}
	const gap = 32
	var parts [2]image.Image
	var areas [2]image.Rectangle
	for i, path := range rest {
		img, err := decodeImage(path)
		if err != nil {
			return err
		}
		parts[i], areas[i] = img, img.Bounds()
		if opts["crop"] != "" {
			crop, err := parseCrop(opts["crop"])
			if err != nil {
				return err
			}
			if crop = crop.Add(img.Bounds().Min); !crop.In(img.Bounds()) {
				return fail("--crop %s is outside %s, which is %d x %d px", opts["crop"], path, img.Bounds().Dx(), img.Bounds().Dy())
			}
			areas[i] = crop
		}
	}
	both := image.NewRGBA(image.Rect(0, 0, areas[0].Dx()+gap+areas[1].Dx(), max(areas[0].Dy(), areas[1].Dy())))
	draw.Draw(both, both.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	x := 0
	for i := range parts {
		draw.Draw(both, image.Rect(x, 0, x+areas[i].Dx(), areas[i].Dy()), parts[i], areas[i].Min, draw.Over)
		x += areas[i].Dx() + gap
	}
	path := opts["out"]
	if path == "" {
		path = strings.TrimSuffix(rest[1], filepath.Ext(rest[1])) + "-pair.png"
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(file, both); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s  %d x %d\n", path, both.Bounds().Dx(), both.Bounds().Dy())
	return nil
}
