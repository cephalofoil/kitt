package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

// SheetCfg is `[proof.sheet]`: how a repo's proof sheets look. Every key is
// optional; without the section a sheet is drawn in kitt's own dark look.
//
//	[proof.sheet]
//	theme   = "dark"                                 # or "light": kitt's two looks, the base for colors
//	subject = "Athlete"                              # the label of the spec's subject
//	footer  = "Proof sheet for {issue}"              # {issue} and {version} are filled in
//	logo    = false                                  # no kitt wordmark in the footer
//	tokens  = "packages/design-tokens/colors.json"   # a JSON file colors may name values of
//
//	[proof.sheet.colors]                             # a hex value, or a dotted path into tokens
//	canvas = "dark.background"
//	accent = "#c8f560"
//
//	[proof.sheet.fonts]                              # font files, relative to the repo
//	regular = "assets/fonts/Inter-Regular.otf"
//	medium  = "assets/fonts/Inter-Medium.otf"
//	bold    = "assets/fonts/Inter-Bold.otf"
//	badge   = "assets/fonts/Mono-Bold.otf"           # the numbers on marks and the labels
type SheetCfg struct {
	Theme   string            `toml:"theme"`
	Subject string            `toml:"subject"`
	Footer  string            `toml:"footer"`
	Logo    *bool             `toml:"logo"`
	Tokens  string            `toml:"tokens"`
	Colors  map[string]string `toml:"colors"`
	Fonts   SheetFontCfg      `toml:"fonts"`
}

type SheetFontCfg struct {
	Regular string `toml:"regular"`
	Medium  string `toml:"medium"`
	Bold    string `toml:"bold"`
	Badge   string `toml:"badge"`
}

// sheetColorNames are the colors a sheet is drawn with, in the order they are listed.
// pass colors a Pass and a proven check; left out, it is the accent.
var sheetColorNames = []string{"canvas", "panel", "ink", "secondary", "tertiary", "border", "rim", "accent", "accentInk", "pass", "warning", "danger"}

// sheetThemes are kitt's own looks: the terminal's blue on a dark ground, and the same on paper.
var sheetThemes = map[string]map[string]string{
	"dark": {
		"canvas": "#0b0e14", "panel": "#121722", "ink": "#e8ecf3", "secondary": "#a3adbb", "tertiary": "#6e7888",
		"border": "#262d3a", "rim": "#3a4354", "accent": "#4c8dff", "accentInk": "#050b18",
		"warning": "#f2b84b", "danger": "#ff6b6b",
	},
	"light": {
		"canvas": "#f6f7f9", "panel": "#ffffff", "ink": "#11151c", "secondary": "#4b5563", "tertiary": "#7d8694",
		"border": "#dde1e7", "rim": "#c4cad3", "accent": "#2563eb", "accentInk": "#ffffff",
		"warning": "#a86a00", "danger": "#cf2e2e",
	},
}

// SheetLook is a resolved [proof.sheet]: colors as CSS values, fonts as file URLs
// ("" for the system's), labels as text.
type SheetLook struct {
	Colors  map[string]string
	Fonts   SheetFontCfg
	Subject string
	Footer  string
	Logo    bool
}

var sheetHex = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

// cssColor is a color a sheet may be drawn with: a hex value, or rgb()/hsl()/oklch().
// Nothing else reaches the page's stylesheet.
var sheetFunc = regexp.MustCompile(`^(rgb|rgba|hsl|hsla|oklch|oklab)\([0-9.,%/ a-z-]+\)$`)

func cssColor(v string) bool { return sheetHex.MatchString(v) || sheetFunc.MatchString(v) }

// checkSheet names a key of [proof.sheet] kitt does not know, and a bad theme or color name.
func checkSheet(c SheetCfg, meta toml.MetaData) error {
	for _, key := range meta.Undecoded() {
		if len(key) > 1 && key[0] == "proof" && key[1] == "sheet" {
			return fail("[proof.sheet] has a key kitt does not know: %s", key.String())
		}
	}
	if _, ok := sheetThemes[c.Theme]; c.Theme != "" && !ok {
		return fail("[proof.sheet] theme %q is not known: use \"dark\" or \"light\"", c.Theme)
	}
	for name := range c.Colors {
		known := false
		for _, n := range sheetColorNames {
			known = known || n == name
		}
		if !known {
			return fail("[proof.sheet.colors] %s is not a sheet color: %s", name, strings.Join(sheetColorNames, ", "))
		}
	}
	return nil
}

// sheetLook resolves a repo's [proof.sheet] against its checkout: kitt's theme,
// then every color the repo names, read from its tokens file where it is a path.
func sheetLook(cfg RepoConfig, root string) (SheetLook, error) {
	c := cfg.Proof.Sheet
	theme := c.Theme
	if theme == "" {
		theme = "dark"
	}
	look := SheetLook{Colors: map[string]string{}, Subject: c.Subject, Footer: c.Footer, Logo: c.Logo == nil || *c.Logo}
	for k, v := range sheetThemes[theme] {
		look.Colors[k] = v
	}
	if look.Subject == "" {
		look.Subject = "Subject"
	}
	if look.Footer == "" {
		look.Footer = "Proof sheet for {issue}, made with kitt"
	}

	var tokens any
	if c.Tokens != "" {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.Tokens)))
		if err != nil {
			return look, fail("[proof.sheet] tokens: %v", err)
		}
		if err := json.Unmarshal(data, &tokens); err != nil {
			return look, fail("[proof.sheet] tokens %s: not JSON: %v", c.Tokens, err)
		}
	}
	for name, v := range c.Colors {
		value := strings.TrimSpace(v)
		if !cssColor(value) {
			if tokens == nil {
				return look, fail("[proof.sheet.colors] %s = %q: a hex color, or a path into `tokens` when that is set", name, v)
			}
			found, ok := tokenAt(tokens, value)
			if !ok {
				return look, fail("[proof.sheet.colors] %s: %s has no %q", name, c.Tokens, value)
			}
			if !cssColor(found) {
				return look, fail("[proof.sheet.colors] %s: %q in %s is %q, not a color", name, value, c.Tokens, found)
			}
			value = found
		}
		look.Colors[name] = value
	}
	if _, set := c.Colors["pass"]; !set {
		look.Colors["pass"] = look.Colors["accent"]
	}

	font := func(key, path string) (string, error) {
		if path == "" {
			return "", nil
		}
		abs := filepath.Join(root, filepath.FromSlash(path))
		if !exists(abs) {
			return "", fail("[proof.sheet.fonts] %s: no file %s", key, abs)
		}
		return fileURL(abs), nil
	}
	var err error
	for _, f := range []struct {
		key  string
		in   string
		into *string
	}{{"regular", c.Fonts.Regular, &look.Fonts.Regular}, {"medium", c.Fonts.Medium, &look.Fonts.Medium},
		{"bold", c.Fonts.Bold, &look.Fonts.Bold}, {"badge", c.Fonts.Badge, &look.Fonts.Badge}} {
		if *f.into, err = font(f.key, f.in); err != nil {
			return look, err
		}
	}
	return look, nil
}

// tokenAt follows a dotted path (`semantic.accent`, `layer.dark.panel`) into parsed JSON.
func tokenAt(tokens any, path string) (string, bool) {
	at := tokens
	for _, part := range strings.Split(path, ".") {
		object, ok := at.(map[string]any)
		if !ok {
			return "", false
		}
		if at, ok = object[part]; !ok {
			return "", false
		}
	}
	s, ok := at.(string)
	return strings.TrimSpace(s), ok
}

// footerText fills {issue} and {version} into the footer.
func (l SheetLook) footerText(spec SheetSpec) string {
	r := strings.NewReplacer("{issue}", spec.Issue, "{version}", fmt.Sprint(spec.version()))
	return r.Replace(l.Footer)
}
