package main

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// chromeCandidates are where a Chromium-family browser lives when KITT_CHROME does not say.
func chromeCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		}
	case "windows":
		var list []string
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
			if base != "" {
				list = append(list,
					filepath.Join(base, `Google\Chrome\Application\chrome.exe`),
					filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`),
					filepath.Join(base, `Chromium\Application\chrome.exe`))
			}
		}
		return list
	}
	var list []string
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"} {
		if path, err := exec.LookPath(name); err == nil {
			list = append(list, path)
		}
	}
	return list
}

func chromePath() (string, error) {
	if path := os.Getenv("KITT_CHROME"); path != "" {
		if !exists(path) {
			return "", fail("KITT_CHROME is %s, which is not there", path)
		}
		return path, nil
	}
	for _, path := range chromeCandidates() {
		if exists(path) {
			return path, nil
		}
	}
	return "", fail("no Chrome found to draw the sheet with: install Google Chrome, Chromium or Edge, or set KITT_CHROME to its binary")
}

// chromeRun is swapped in tests: it runs headless Chrome and gives back what it printed.
var chromeRun = func(args []string) (string, error) {
	bin, err := chromePath()
	if err != nil {
		return "", err
	}
	profile, err := os.MkdirTemp("", "kitt-chrome-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(profile)
	full := append([]string{
		"--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run", "--no-default-browser-check",
		"--allow-file-access-from-files", "--force-device-scale-factor=2", "--virtual-time-budget=5000",
		"--user-data-dir=" + profile,
	}, args...)
	cmd := exec.Command(bin, full...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fail("Chrome failed: %s", lastLines(errOut.String(), 1))
	}
	return out.String(), nil
}

var (
	sheetBodyWidth = regexp.MustCompile(`body\{width:(\d+)px`)
	sheetHeight    = regexp.MustCompile(`data-h="(\d+)"`)
)

// capture draws a page to a PNG at its full height: Chrome reports the height once
// the fonts are in, then takes the shot at that size.
func capture(page, out string) (int, int, error) {
	m := sheetBodyWidth.FindStringSubmatch(page)
	if m == nil {
		return 0, 0, fail("the page has no width")
	}
	width, _ := strconv.Atoi(m[1])
	htmlPath := out + ".html"
	if err := os.WriteFile(htmlPath, []byte(page), 0o644); err != nil {
		return 0, 0, err
	}
	u := fileURL(htmlPath)
	dom, err := chromeRun([]string{fmt.Sprintf("--window-size=%d,2000", width), "--dump-dom", u})
	if err != nil {
		return 0, 0, err
	}
	hm := sheetHeight.FindStringSubmatch(dom)
	if hm == nil {
		return 0, 0, fail("Chrome did not report the sheet's height")
	}
	height, _ := strconv.Atoi(hm[1])
	abs, err := filepath.Abs(out)
	if err != nil {
		return 0, 0, err
	}
	if _, err := chromeRun([]string{fmt.Sprintf("--window-size=%d,%d", width, height), "--screenshot=" + abs, u}); err != nil {
		return 0, 0, err
	}
	if !exists(abs) {
		return 0, 0, fail("Chrome wrote no screenshot to %s", abs)
	}
	return width, height, nil
}

// imageSize reads a PNG's or JPEG's size from its header.
func imageSize(path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, fail("%s: not a PNG or JPEG image", path)
	}
	return cfg.Width, cfg.Height, nil
}

func decodeImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fail("%s: not a PNG or JPEG image", path)
	}
	return img, nil
}

// loadSheetShots finds every shot of a spec next to it, with its size.
func loadSheetShots(spec SheetSpec, dir string) (map[string]sheetFile, error) {
	shots := map[string]sheetFile{}
	var missing []string
	for _, src := range spec.shotPaths() {
		if _, done := shots[src]; done {
			continue
		}
		path := filepath.Join(dir, filepath.FromSlash(src))
		if !exists(path) {
			missing = append(missing, fmt.Sprintf("shot not found: %s (looked at %s)", src, path))
			continue
		}
		w, h, err := imageSize(path)
		if err != nil {
			return nil, err
		}
		shots[src] = sheetFile{URL: fileURL(path), Width: w, Height: h}
	}
	if len(missing) > 0 {
		return nil, fail("%s", strings.Join(missing, "\n"))
	}
	return shots, nil
}

// checkMarksInside names a mark that lies outside its shot: a box from the scaled
// view the agent read instead of the file's pixels is the usual cause.
func checkMarksInside(spec SheetSpec, shots map[string]sheetFile) []string {
	var errs []string
	check := func(s *SheetShot, at string) {
		if s == nil {
			return
		}
		f, ok := shots[s.Src]
		if !ok {
			return
		}
		W, H := float64(f.Width), float64(f.Height)
		for i, m := range s.Marks {
			out := false
			switch m.Kind {
			case "arrow":
				out = m.From[0] > W || m.From[1] > H || m.To[0] > W || m.To[1] > H
			case "path":
				for _, p := range m.Points {
					out = out || p[0] > W || p[1] > H
				}
			case "note":
				out = m.X > W || m.Y > H
			default:
				out = m.X+m.W > W+1 || m.Y+m.H > H+1
			}
			if out {
				errs = append(errs, fmt.Sprintf("%s.marks[%d]: outside the shot, which is %d x %d px (marks are in the file's pixels)", at, i, f.Width, f.Height))
			}
		}
	}
	for i := range spec.Panels {
		p := &spec.Panels[i]
		at := fmt.Sprintf("panels[%d]", i)
		check(p.Before, at+".before")
		check(p.After, at+".after")
		for j := range p.Shots {
			check(&p.Shots[j], fmt.Sprintf("%s.shots[%d]", at, j))
		}
	}
	return errs
}

// sheetOut is where a version's PNG goes by default: ENG-123-v2.png next to the spec,
// so no version overwrites another. A grid render is ENG-123-v2.grid.png.
func sheetOut(specPath string, spec SheetSpec, grid bool) string {
	name := fmt.Sprintf("%s-v%d", issueFolder(spec.Issue), spec.version())
	if grid {
		name += ".grid"
	}
	return filepath.Join(filepath.Dir(specPath), name+".png")
}

// renderSheet draws a spec to out (sheetOut when empty) and writes the page beside it.
func renderSheet(specPath, out string, cfg RepoConfig, root string, grid bool) (string, int, int, error) {
	spec, err := loadSheetSpec(specPath, cfg)
	if err != nil {
		return "", 0, 0, err
	}
	shots, err := loadSheetShots(spec, filepath.Dir(specPath))
	if err != nil {
		return "", 0, 0, err
	}
	if errs := checkMarksInside(spec, shots); len(errs) > 0 {
		return "", 0, 0, fail("%s:\n  %s", specPath, strings.Join(errs, "\n  "))
	}
	look, err := sheetLook(cfg, root)
	if err != nil {
		return "", 0, 0, err
	}
	if out == "" {
		out = sheetOut(specPath, spec, grid)
	}
	w, h, err := capture(sheetHTML(sheetInput{Spec: spec, Shots: shots, Look: look, Grid: grid}), out)
	if err != nil || grid {
		return out, w, h, err
	}
	// The page is the sheet to review on this machine; the PNG is only for the tracker.
	return out, w, h, writeSheetPage(specPath, spec, shots, look)
}

// sheetPagePath is where a version's page goes: ENG-123-v2.html next to its spec.
func sheetPagePath(specPath string, spec SheetSpec) string {
	return strings.TrimSuffix(sheetOut(specPath, spec, false), ".png") + ".html"
}

// writeSheetPage writes the sheet as a standalone page: the shots are linked by
// their path next to the spec, so the folder opens anywhere.
func writeSheetPage(specPath string, spec SheetSpec, shots map[string]sheetFile, look SheetLook) error {
	linked := map[string]sheetFile{}
	for src, f := range shots {
		f.URL = (&url.URL{Path: src}).String()
		linked[src] = f
	}
	page := sheetHTML(sheetInput{Spec: spec, Shots: linked, Look: look})
	return os.WriteFile(sheetPagePath(specPath, spec), []byte(page), 0o644)
}
