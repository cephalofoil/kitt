package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodCard = "**Ready to test: search shows recipes only**\n\n**What is new?** No tags in the list.\n\n1. Type `sau`: only recipes.\n\n**Not checked:** the look on an iPhone"

// cardLane is a lane with one commit, a tracker that keeps comments, and pr as its pull request.
func cardLane(t *testing.T, toml string, st LaneState, pr *PR) (Lane, *editorTracker) {
	t.Helper()
	lane := linkLane(t, toml, st)
	if err := os.WriteFile(filepath.Join(lane.Path, "app.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, lane.Path, "add", "app.txt")
	git(t, lane.Path, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "one")
	lane.Branch = "feat/search"
	ed := &editorTracker{}
	oldTracker, oldPRs, oldPRTracker, oldLinked := trackerFor, cardPRs, cardPRTracker, cardLinked
	cardLinked = func(Lane, RepoConfig) *linkedTicket { return nil }
	trackerFor = func(RepoConfig, string) (tracker, error) { return ed, nil }
	cardPRs = func(string, string) (*PR, error) { return pr, nil }
	t.Cleanup(func() {
		trackerFor, cardPRs, cardPRTracker, cardLinked = oldTracker, oldPRs, oldPRTracker, oldLinked
	})
	return lane, ed
}

func writeCard(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "card.md")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeShot(t *testing.T, path string, w, h int, c color.Color) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	paint(img, 0, 0, w, h, c)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func reread(t *testing.T, lane Lane) Lane {
	t.Helper()
	lane.State = loadState().Lanes[lane.key()]
	return lane
}

func TestCardIsOneCommentOnTheTicket(t *testing.T) {
	lane, ed := cardLane(t, linearToml, LaneState{Ticket: "ENG-12"}, &PR{Number: 566, URL: "https://github.com/o/r/pull/566"})
	file := writeCard(t, goodCard+"\n\n![before and after](<my shot.png>)")
	writeShot(t, filepath.Join(filepath.Dir(file), "my shot.png"), 60, 60, color.White)

	var out bytes.Buffer
	if err := cardPost(&out, lane, file, map[string]string{"dry-run": "true"}); err != nil {
		t.Fatal(err)
	}
	if len(ed.posted) != 0 || ed.uploads != 0 || !strings.Contains(out.String(), "would go on ENG-12") {
		t.Fatalf("a dry run posts and uploads nothing: %v %d\n%s", ed.posted, ed.uploads, out.String())
	}

	if err := cardPost(&out, lane, file, nil); err != nil {
		t.Fatal(err)
	}
	if len(ed.posted) != 1 || ed.uploads != 1 {
		t.Fatalf("one comment, one picture: %v %d", ed.posted, ed.uploads)
	}
	for _, want := range []string{"ENG-12: **Ready to test", "![before and after](https://uploads/my shot.png)", "kitt test card · `feat/search` · [PR #566](https://github.com/o/r/pull/566) · commit "} {
		if !strings.Contains(ed.posted[0], want) {
			t.Errorf("the card lacks %q:\n%s", want, ed.posted[0])
		}
	}
	lane = reread(t, lane)
	if c := lane.State.Card; c == nil || c.ID != "new-1" || c.On != "ENG-12" || c.Pictures != 1 || len(c.Commit) != 40 {
		t.Fatalf("the lane keeps its card: %+v", lane.State.Card)
	}
	if err := cardPost(&out, lane, file, nil); err != nil {
		t.Fatal(err)
	}
	if len(ed.posted) != 1 || len(ed.edited) != 1 || !strings.HasPrefix(ed.edited[0], "new-1: ") {
		t.Errorf("the next one edits the comment: posted %d, edited %v", len(ed.posted), ed.edited)
	}
}

func TestCardFindsItsCommentAgain(t *testing.T) {
	lane, ed := cardLane(t, linearToml, LaneState{Ticket: "ENG-12"}, nil)
	card := func(branch string) string { return "text\n\n---\nkitt test card · `" + branch + "` · commit abc1234" }
	ed.thread = []trackerComment{
		{ID: "other-lane", Body: card("feat/other"), Mine: true},
		{ID: "ours", Body: card("feat/search"), Mine: true},
		{ID: "someone", Body: card("feat/search")},
		{ID: "chat", Body: "is this the kitt test card?", Mine: true},
	}
	if err := cardPost(&bytes.Buffer{}, lane, writeCard(t, goodCard), nil); err != nil {
		t.Fatal(err)
	}
	if len(ed.posted) != 0 || len(ed.edited) != 1 || !strings.HasPrefix(ed.edited[0], "ours: ") {
		t.Errorf("a lane made anew edits its branch's card: posted %v edited %v", ed.posted, ed.edited)
	}
}

func TestCardWithoutATicketGoesOnThePullRequest(t *testing.T) {
	lane, ed := cardLane(t, linearToml, LaneState{Title: "x"}, &PR{Number: 7, URL: "https://github.com/o/r/pull/7"})
	onPR := &editorTracker{}
	cardPRTracker = func(string) tracker { return onPR }
	if err := cardPost(&bytes.Buffer{}, lane, writeCard(t, goodCard), nil); err != nil {
		t.Fatal(err)
	}
	if len(ed.posted) != 0 || len(onPR.posted) != 1 || !strings.HasPrefix(onPR.posted[0], "7: ") {
		t.Errorf("on the pull request: ticket %v, PR %v", ed.posted, onPR.posted)
	}

	// The tracker says which ticket the pull request is for: the card goes there.
	cardLinked = func(Lane, RepoConfig) *linkedTicket { return &linkedTicket{ID: "ENG-9", On: "linear"} }
	if err := cardPost(&bytes.Buffer{}, lane, writeCard(t, goodCard), nil); err != nil {
		t.Fatal(err)
	}
	if len(ed.posted) != 1 || !strings.HasPrefix(ed.posted[0], "ENG-9: ") {
		t.Errorf("on the linked ticket: %v", ed.posted)
	}

	cardLinked = func(Lane, RepoConfig) *linkedTicket { return nil }
	cardPRs = func(string, string) (*PR, error) { return nil, nil }
	if err := cardPost(&bytes.Buffer{}, lane, writeCard(t, goodCard), nil); err == nil || !strings.Contains(err.Error(), "open the pull request first") {
		t.Errorf("neither a ticket nor a pull request: %v", err)
	}
}

func TestCardIsOfACommitAndKeepsHostedScreens(t *testing.T) {
	lane, ed := cardLane(t, linearToml, LaneState{Ticket: "ENG-12", Proof: &ProofState{Hosted: []HostedUse{{Host: "db.example.com"}}}}, nil)
	file := writeCard(t, goodCard+"\n![a](a.png)")
	writeShot(t, filepath.Join(filepath.Dir(file), "a.png"), 60, 60, color.White)
	if err := cardPost(&bytes.Buffer{}, lane, file, nil); err == nil || !strings.Contains(err.Error(), "hosted database") {
		t.Errorf("a hosted screen: %v", err)
	}
	if err := os.WriteFile(filepath.Join(lane.Path, "app.txt"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cardPost(&bytes.Buffer{}, lane, writeCard(t, goodCard), nil); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Errorf("uncommitted changes: %v", err)
	}
	if len(ed.posted)+ed.uploads != 0 {
		t.Errorf("something was posted: %v", ed.posted)
	}
}

func TestReadCard(t *testing.T) {
	dir := t.TempDir()
	writeShot(t, filepath.Join(dir, "ok.png"), 108, 240, color.White)
	writeShot(t, filepath.Join(dir, "tall.png"), 40, 240, color.White)
	os.WriteFile(filepath.Join(dir, "text.png"), []byte("no picture"), 0o644)
	pic := "\n![x](ok.png)"
	for name, tc := range map[string]struct{ text, mode, why, want string }{
		"plain":                  {goodCard, "suggest", "", ""},
		"a picture":              {goodCard + pic, "suggest", "", ""},
		"required, has one":      {goodCard + pic, "required", "", ""},
		"required, none":         {goodCard, "required", "", "wants a picture"},
		"required, not visible":  {goodCard, "required", "an API change", ""},
		"off, none":              {goodCard, "off", "", ""},
		"off, a picture":         {goodCard + pic, "off", "", "wants no pictures"},
		"four pictures":          {goodCard + pic + pic + pic + pic, "suggest", "", "at most 3"},
		"too tall":               {goodCard + "\n![x](tall.png)", "suggest", "", "so tall"},
		"not a picture":          {goodCard + "\n![x](text.png)", "suggest", "", "no PNG or JPEG"},
		"missing":                {goodCard + "\n![x](nope.png)", "suggest", "", "could not be read"},
		"empty":                  {"  \n", "suggest", "", "empty"},
		"the template":           {cardTemplate, "suggest", "", "line of the template"},
		"a novel":                {strings.Repeat("ä", cardMaxText+1), "suggest", "", "at most 2500"},
		"umlauts are one letter": {strings.Repeat("ä", cardMaxText), "suggest", "", ""},
	} {
		_, _, err := readCard(tc.text, dir, tc.mode, tc.why)
		if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

func TestCardInitKeepsWhatWasWritten(t *testing.T) {
	lane, _ := cardLane(t, "[proof]\nmode = \"off\"\n", LaneState{Issue: 4}, nil)
	var out bytes.Buffer
	if err := cardInit(&out, lane); err != nil || !strings.Contains(out.String(), "none in this repo") {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if err := os.WriteFile(cardFile(lane), []byte(goodCard), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cardInit(&out, lane); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(cardFile(lane)); string(text) != goodCard {
		t.Errorf("init wrote over the card:\n%s", text)
	}
	if info, err := os.Stat(cardFile(lane)); err == nil {
		lane.State.Created = info.ModTime().Add(1)
	}
	if err := cardInit(&out, lane); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(cardFile(lane)); string(text) != cardTemplate {
		t.Errorf("the card of an older lane of this name is not this lane's:\n%s", text)
	}
}

func TestProofMode(t *testing.T) {
	if cfg := configFrom(t, "name = \"a\"\n"); cfg.ProofErr != nil || cfg.Proof.mode() != "suggest" {
		t.Errorf("the default is suggest: %q %v", cfg.Proof.mode(), cfg.ProofErr)
	}
	if cfg := configFrom(t, "[proof]\nmode = \"always\"\n"); cfg.ProofErr == nil || !strings.Contains(cfg.ProofErr.Error(), "suggest") {
		t.Errorf("an unknown mode: %v", cfg.ProofErr)
	}
}

func TestCardPair(t *testing.T) {
	dir := t.TempDir()
	a, b, both := filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png"), filepath.Join(dir, "both.png")
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	writeShot(t, a, 100, 200, red)
	writeShot(t, b, 100, 200, blue)
	if err := cardPair(&bytes.Buffer{}, []string{a, b}, map[string]string{"crop": "10,20,50,60", "out": both}); err != nil {
		t.Fatal(err)
	}
	img, err := decodeImage(both)
	if err != nil || img.Bounds().Dx() != 50+32+50 || img.Bounds().Dy() != 60 {
		t.Fatalf("size: %v %v", img.Bounds(), err)
	}
	if img.At(5, 5) != color.Color(red) || img.At(90, 5) != color.Color(blue) {
		t.Errorf("before left, after right: %v %v", img.At(5, 5), img.At(90, 5))
	}
	for _, crop := range []string{"60,0,50,10", "1,2,3", "0,0,0,5", "a,b,c,d"} {
		if err := cardPair(&bytes.Buffer{}, []string{a, b}, map[string]string{"crop": crop, "out": both}); err == nil {
			t.Errorf("crop %s is taken", crop)
		}
	}
}

func TestSheetPageHoldsItsShots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a shot.png")
	writeShot(t, path, 100, 200, color.White)
	in := sheetInput{Spec: goodSpec(), Shots: goodShots()}
	in.Look, _ = sheetLook(RepoConfig{}, "")
	for src, f := range in.Shots {
		f.URL = fileURL(path)
		in.Shots[src] = f
	}
	page, err := sheetPage(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page, "file:") || strings.Contains(page, "body{width:1") || strings.Contains(page, "data-h") {
		t.Error("the page needs this machine, or keeps the picture's fixed width")
	}
	for _, want := range []string{"<!DOCTYPE html>", "data:image/png;base64,", "name=\"viewport\"", "showModal"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}
