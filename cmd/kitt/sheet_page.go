package main

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The sheet as a page to look through: one HTML file that holds its shots and
// fonts, so it opens anywhere and can be published as it is. The PNG is for a
// tracker's comment; this one fits its window, and a click shows a shot at full size.

// sheetPageCSS lets the drawn sheet's fixed layout flow with the window.
const sheetPageCSS = `
body{width:auto;max-width:1500px;margin:0 auto;padding:clamp(16px,4vw,64px)}
h1{font-size:clamp(28px,4vw,48px);overflow-wrap:anywhere}
.row{flex-wrap:wrap}
.row-sequence{row-gap:32px}
figure{max-width:100%}
.shot-label .ref{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.shot{width:100%!important;height:auto!important;cursor:zoom-in}
.shot img{height:auto}
section{overflow-x:auto}
td.ac{white-space:normal;min-width:180px}
dialog{border:0;padding:24px;margin:auto;max-width:96vw;max-height:96vh;overflow:auto;background:var(--canvas);color:var(--ink);cursor:zoom-out}
dialog::backdrop{background:rgba(0,0,0,.75)}
dialog .shot{width:var(--full)!important;max-width:none;cursor:zoom-out}
@media(max-width:700px){.step-arrow{display:none}.row{gap:32px}}`

const sheetPageScript = `<dialog aria-label="Shot at full size"></dialog><script>
const d=document.querySelector("dialog");
document.querySelectorAll(".shot").forEach(s=>{
  s.tabIndex=0;s.setAttribute("role","button");s.setAttribute("aria-label","Show at full size");
  const show=()=>{const c=s.cloneNode(true);c.removeAttribute("tabindex");c.style.setProperty("--full",s.querySelector("img").naturalWidth+"px");d.replaceChildren(c);d.showModal()};
  s.addEventListener("click",show);
  s.addEventListener("keydown",e=>{if(e.key==="Enter"||e.key===" "){e.preventDefault();show()}});
});
d.addEventListener("click",()=>d.close());
</script>`

var sheetFixedWidth = regexp.MustCompile(`body\{width:\d+px;`)

// sheetPagePath is where a version's page goes: ENG-123-v2.html next to its spec.
func sheetPagePath(specPath string, spec SheetSpec) string {
	return strings.TrimSuffix(sheetOut(specPath, spec, false), ".png") + ".html"
}

// sheetPage is the sheet as one self-contained page.
func sheetPage(in sheetInput) (string, error) {
	embedded := map[string]sheetFile{}
	var err error
	for src, f := range in.Shots {
		if f.URL, err = dataURL(f.URL); err != nil {
			return "", err
		}
		embedded[src] = f
	}
	in.Shots = embedded
	for _, font := range []*string{&in.Look.Fonts.Regular, &in.Look.Fonts.Medium, &in.Look.Fonts.Bold, &in.Look.Fonts.Badge} {
		if *font, err = dataURL(*font); err != nil {
			return "", err
		}
	}
	page := sheetHTML(in)
	page = strings.Replace(page, "<!doctype html>", "<!DOCTYPE html>", 1)
	page = strings.Replace(page, `<meta charset="utf-8">`, `<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">`, 1)
	page = sheetFixedWidth.ReplaceAllString(page, "body{")
	page = strings.Replace(page, "</style>", sheetPageCSS+"</style>", 1)
	return strings.Replace(page, measure, sheetPageScript, 1), nil
}

// dataURL is a file:// address as its content; "" stays "".
func dataURL(address string) (string, error) {
	if address == "" {
		return "", nil
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	path := u.Path
	if len(path) > 2 && path[2] == ':' {
		path = path[1:] // /C:/Users/... on Windows
	}
	data, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		return "", err
	}
	return "data:" + http.DetectContentType(data) + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// sheetPageCmd: `kitt proof sheet html`. It needs no Chrome.
func sheetPageCmd(out io.Writer, args []string) error {
	rest, opts := flags(args)
	p, err := findSheet(strings.Join(rest, " "), opts["repo"])
	if err != nil {
		return err
	}
	spec, in, err := sheetInputOf(p.Spec, p.Cfg, p.Root)
	if err != nil {
		return err
	}
	path := orText(opts["out"], sheetPagePath(p.Spec, spec))
	if err := writeSheetPage(path, in); err != nil {
		return err
	}
	fmt.Fprintln(out, path)
	if exists(filepath.Join(filepath.Dir(p.Spec), ".hosted")) {
		fmt.Fprintln(out, "its shots are from a hosted database and show real people's data: keep the page on this machine")
	}
	return nil
}

func writeSheetPage(path string, in sheetInput) error {
	page, err := sheetPage(in)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(page), 0o644)
}
