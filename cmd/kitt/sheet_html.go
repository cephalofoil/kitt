package main

import (
	"fmt"
	"html"
	"math"
	"net/url"
	"path/filepath"
	"strings"
)

// sheetFile is a shot as the sheet draws it: its URL and its size on disk.
type sheetFile struct {
	URL           string
	Width, Height int
}

// sheetInput is everything a sheet is drawn from. Grid draws a coordinate grid in
// the shot's own pixels over every shot, for placing marks.
type sheetInput struct {
	Spec  SheetSpec
	Shots map[string]sheetFile
	Look  SheetLook
	Grid  bool
}

const (
	sheetMargin    = 64
	sheetGap       = 32
	sheetShotH     = 760
	sheetShotMaxW  = 720
	sheetMinWidth  = 1280
	sheetStepGap   = 56
	sheetBadge     = 28
	sheetHistoryOn = 3 // the History table shows this many versions, newest last
)

var sheetVerdictLabel = map[string]string{"pass": "Pass", "partial": "Partial", "fail": "Fail"}

func esc(s string) string { return html.EscapeString(s) }

// fileURL is a file:// address for a local path, on every platform.
func fileURL(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	slashed := filepath.ToSlash(abs)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // C:/Users/... on Windows
	}
	return (&url.URL{Scheme: "file", Path: slashed}).String()
}

// displaySize is the drawn size of a shot: phone shots at one height, wide shots capped in width.
func displaySize(width, height int) (int, int) {
	w := int(math.Round(float64(width) / float64(height) * sheetShotH))
	if w <= sheetShotMaxW {
		return w, sheetShotH
	}
	return sheetShotMaxW, int(math.Round(float64(height) / float64(width) * sheetShotMaxW))
}

func (in sheetInput) file(src string) sheetFile {
	return in.Shots[src]
}

func (in sheetInput) rowWidth(p SheetPanel) int {
	var shots []SheetShot
	gap := sheetGap
	if p.Layout == "compare" {
		shots = []SheetShot{*p.Before, *p.After}
	} else {
		shots = p.Shots
	}
	if p.Layout == "sequence" {
		gap = sheetStepGap
	}
	total := gap * (len(shots) - 1)
	for _, s := range shots {
		f := in.file(s.Src)
		w, _ := displaySize(f.Width, f.Height)
		total += w
	}
	return total
}

// sheetWidth is the widest row of shots plus the margins, never narrower than sheetMinWidth.
func (in sheetInput) sheetWidth() int {
	widest := 0
	for _, p := range in.Spec.Panels {
		widest = max(widest, in.rowWidth(p))
	}
	return max(sheetMinWidth, widest+2*sheetMargin)
}

// markTone is the color a mark is drawn in: its own tone, else accent on an after
// shot and dashed ink on a before shot.
func markTone(m SheetMark, after bool) (tone string, dashed bool) {
	switch {
	case m.Tone != "":
		return m.Tone, !after && m.Tone == "ink"
	case after:
		return "accent", false
	default:
		return "ink", true
	}
}

func num(v float64) string { return fmt.Sprintf("%g", math.Round(v*10)/10) }

// markShape is a mark's SVG in the shot's pixels. scale is the shot file's pixels per
// drawn pixel, so an arrow's head is the same size on every shot.
func markShape(m SheetMark, scale float64, after bool) string {
	tone, dashed := markTone(m, after)
	stroke := "var(--" + toneVar(tone) + ")"
	dash := ""
	if dashed {
		dash = ` stroke-dasharray="10 7"`
	}
	// A halo under the line keeps it readable on any screen.
	halo := func(shape string) string {
		return strings.Replace(shape, "/>", ` class="halo"/>`, 1) +
			strings.Replace(shape, "/>", fmt.Sprintf(` stroke="%s"%s class="line"/>`, stroke, dash), 1)
	}
	switch m.Kind {
	case "box":
		return halo(fmt.Sprintf(`<rect x="%s" y="%s" width="%s" height="%s"/>`, num(m.X), num(m.Y), num(m.W), num(m.H)))
	case "circle":
		return halo(fmt.Sprintf(`<ellipse cx="%s" cy="%s" rx="%s" ry="%s"/>`, num(m.X+m.W/2), num(m.Y+m.H/2), num(m.W/2), num(m.H/2)))
	case "highlight":
		return fmt.Sprintf(`<rect x="%s" y="%s" width="%s" height="%s" fill="%s" class="marker"/>`, num(m.X), num(m.Y), num(m.W), num(m.H), stroke)
	case "redact":
		return fmt.Sprintf(`<rect x="%s" y="%s" width="%s" height="%s" class="redact"/>`, num(m.X), num(m.Y), num(m.W), num(m.H))
	case "path":
		pts := make([]string, len(m.Points))
		for i, p := range m.Points {
			pts[i] = num(p[0]) + "," + num(p[1])
		}
		return halo(fmt.Sprintf(`<polyline points="%s"/>`, strings.Join(pts, " ")))
	case "arrow":
		x1, y1, x2, y2 := m.From[0], m.From[1], m.To[0], m.To[1]
		angle := math.Atan2(y2-y1, x2-x1)
		head := 18 * scale
		wing := func(a float64) string {
			return num(x2-head*math.Cos(angle+a)) + "," + num(y2-head*math.Sin(angle+a))
		}
		tip := fmt.Sprintf(`<polygon points="%s,%s %s %s" fill="%s"/>`, num(x2), num(y2), wing(0.45), wing(-0.45), stroke)
		return halo(fmt.Sprintf(`<line x1="%s" y1="%s" x2="%s" y2="%s"/>`, num(x1), num(y1), num(x2), num(y2))) + tip
	}
	return ""
}

func toneVar(tone string) string {
	if tone == "" {
		return "accent"
	}
	return tone
}

// badgeAnchor is where a mark's number sits: the top-left corner, an arrow's or a path's start.
func badgeAnchor(m SheetMark) (float64, float64) {
	switch m.Kind {
	case "arrow":
		return m.From[0], m.From[1]
	case "path":
		return m.Points[0][0], m.Points[0][1]
	}
	return m.X, m.Y
}

func badge(n int, tone, extra string) string {
	return fmt.Sprintf(`<span class="badge badge-%s"%s>%d</span>`, tone, extra, n)
}

func pct(v float64, of int) string { return fmt.Sprintf("%.3f%%", v/float64(of)*100) }

// gridStep is the spacing of the coordinate grid: about a dozen lines down a phone shot.
func gridStep(width, height int) int {
	longest := max(width, height)
	for _, step := range []int{25, 50, 100, 200, 250, 500} {
		if longest/step <= 16 {
			return step
		}
	}
	return 1000
}

func gridHTML(f sheetFile) (svg, labels string) {
	step := gridStep(f.Width, f.Height)
	var lines, marks strings.Builder
	for x := step; x < f.Width; x += step {
		major := x%(step*2) == 0
		fmt.Fprintf(&lines, `<line x1="%d" y1="0" x2="%d" y2="%d" class="grid%s"/>`, x, x, f.Height, map[bool]string{true: " grid-major"}[major])
		fmt.Fprintf(&marks, `<span class="grid-label grid-x" style="left:%s">%d</span>`, pct(float64(x), f.Width), x)
	}
	for y := step; y < f.Height; y += step {
		major := y%(step*2) == 0
		fmt.Fprintf(&lines, `<line x1="0" y1="%d" x2="%d" y2="%d" class="grid%s"/>`, y, f.Width, y, map[bool]string{true: " grid-major"}[major])
		fmt.Fprintf(&marks, `<span class="grid-label grid-y" style="top:%s">%d</span>`, pct(float64(y), f.Height), y)
	}
	return lines.String(), marks.String()
}

func (in sheetInput) shotHTML(s SheetShot, after bool, label string) string {
	f := in.file(s.Src)
	w, h := displaySize(f.Width, f.Height)
	scale := float64(f.Width) / float64(w)
	var shapes, badges, notes strings.Builder
	// Redactions first: nothing drawn later may be hidden by one.
	for _, m := range s.Marks {
		if m.Kind == "redact" {
			shapes.WriteString(markShape(m, scale, after))
		}
	}
	for _, m := range s.Marks {
		if m.Kind == "redact" {
			continue
		}
		tone, _ := markTone(m, after)
		if m.Kind == "note" {
			fmt.Fprintf(&notes, `<span class="shot-note note-%s" style="left:%s;top:%s">%s</span>`,
				tone, pct(m.X, f.Width), pct(m.Y, f.Height), esc(m.Text))
		} else {
			shapes.WriteString(markShape(m, scale, after))
		}
		if m.N > 0 {
			x, y := badgeAnchor(m)
			badges.WriteString(badge(m.N, tone, fmt.Sprintf(` style="left:%s;top:%s"`, pct(x, f.Width), pct(y, f.Height))))
		}
	}
	grid, gridLabels := "", ""
	if in.Grid {
		grid, gridLabels = gridHTML(f)
	}
	head := ""
	if label != "" {
		head = `<div class="shot-label">` + label + `</div>`
	}
	caption := ""
	if s.Caption != "" {
		caption = "<figcaption>" + esc(s.Caption) + "</figcaption>"
	}
	class := "shot"
	if after {
		class += " shot-after"
	}
	return fmt.Sprintf(`<figure style="width:%dpx">%s<div class="%s" style="width:%dpx;height:%dpx"><img src="%s" alt=""/>`+
		`<svg viewBox="0 0 %d %d" preserveAspectRatio="none">%s%s</svg>%s%s%s</div>%s</figure>`,
		w, head, class, w, h, esc(f.URL), f.Width, f.Height, grid, shapes.String(), gridLabels, notes.String(), badges.String(), caption)
}

func numbered(items []string) string {
	var b strings.Builder
	b.WriteString(`<ol class="changes">`)
	for i, t := range items {
		fmt.Fprintf(&b, `<li>%s<span>%s</span></li>`, badge(i+1, "accent", ` data-static="1"`), esc(t))
	}
	b.WriteString(`</ol>`)
	return b.String()
}

func (in sheetInput) panelHTML(p SheetPanel) string {
	spec := in.Spec
	head := "<h2>" + esc(p.Title) + "</h2>"
	if p.Note != "" {
		head += `<p class="note">` + esc(p.Note) + "</p>"
	}
	ref := func(r string) string {
		if r == "" {
			return ""
		}
		return `<span class="ref">` + esc(r) + "</span>"
	}
	switch p.Layout {
	case "compare":
		before := "<span>Before</span>" + ref(spec.Before)
		if p.Before.Label != "" {
			before = "<span>" + esc(p.Before.Label) + "</span>"
		}
		after := "<span>After</span>" + ref(spec.After)
		if p.After.Label != "" {
			after = "<span>" + esc(p.After.Label) + "</span>"
		}
		return `<section class="panel">` + head + `<div class="row">` + in.shotHTML(*p.Before, false, before) +
			in.shotHTML(*p.After, true, after) + `</div><h3>What changed</h3>` + numbered(p.Changes) + `</section>`
	case "feature":
		var shots strings.Builder
		for _, s := range p.Shots {
			shots.WriteString(in.shotHTML(s, true, ""))
		}
		notes := ""
		if len(p.Notes) > 0 {
			notes = numbered(p.Notes)
		}
		return `<section class="panel">` + head + `<div class="row">` + shots.String() + `</div>` + notes + `</section>`
	}
	steps := make([]string, len(p.Shots))
	for i, s := range p.Shots {
		label := fmt.Sprintf("<span>Step %d</span>", i+1)
		if s.Label != "" {
			label += ref(s.Label)
		}
		steps[i] = in.shotHTML(s, true, label)
	}
	chevron := `<div class="step-arrow" aria-hidden="true"><svg viewBox="0 0 24 24"><path d="M9 5l7 7-7 7"/></svg></div>`
	notes := ""
	if len(p.Notes) > 0 {
		notes = numbered(p.Notes)
	}
	return `<section class="panel">` + head + `<div class="row row-sequence">` + strings.Join(steps, chevron) + `</div>` + notes + `</section>`
}

func checksHTML(checks []SheetCheck) string {
	var rows strings.Builder
	for _, c := range checks {
		fmt.Fprintf(&rows, `<tr><td class="ac">%s</td><td class="result result-%s">%s</td><td>%s</td></tr>`,
			esc(c.AC), strings.ReplaceAll(c.Result, " ", "-"), esc(c.Result), esc(c.Note))
	}
	return `<section class="panel"><h2>Acceptance criteria</h2><table>` + rows.String() + `</table></section>`
}

func historyHTML(history []SheetRevision) string {
	first := max(0, len(history)-sheetHistoryOn)
	var rows strings.Builder
	for i, r := range history[first:] {
		current := ""
		if first+i == len(history)-1 {
			current = ` class="current"`
		}
		fmt.Fprintf(&rows, `<tr%s><td class="ac">v%d</td><td class="nowrap">%s</td><td class="nowrap">%s</td><td class="nowrap verdict-text-%s">%s</td><td>%s</td></tr>`,
			current, first+i+1, esc(r.Date), esc(r.After), r.Verdict, sheetVerdictLabel[r.Verdict], esc(r.Note))
	}
	earlier := ""
	switch {
	case first == 1:
		earlier = `<p class="history-earlier">v1 is in proof.json.</p>`
	case first > 1:
		earlier = fmt.Sprintf(`<p class="history-earlier">v1 to v%d are in proof.json.</p>`, first)
	}
	return `<section class="panel"><h2>History</h2><table class="history">` + rows.String() + `</table>` + earlier + `</section>`
}

// logoSVG draws kitt's wordmark from the same pixels the terminal draws it with.
func logoSVG() string {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="logo" viewBox="0 0 %d %d" shape-rendering="crispEdges">`, len(logoWord[0]), len(logoWord))
	for y, row := range logoWord {
		for x, px := range row {
			switch px {
			case 'w':
				fmt.Fprintf(&b, `<rect x="%d" y="%d" width="1" height="1" fill="var(--ink)"/>`, x, y)
			case 'b':
				fmt.Fprintf(&b, `<rect x="%d" y="%d" width="1" height="1" fill="var(--accent)"/>`, x, y)
			}
		}
	}
	b.WriteString(`</svg>`)
	return b.String()
}

func sheetCSS(look SheetLook, width int) string {
	var b strings.Builder
	face := func(family, u string, weight int) {
		if u != "" {
			fmt.Fprintf(&b, `@font-face{font-family:"%s";src:url("%s");font-weight:%d}`, family, u, weight)
		}
	}
	face("SheetBody", look.Fonts.Regular, 400)
	face("SheetBody", look.Fonts.Medium, 500)
	face("SheetBody", look.Fonts.Bold, 700)
	face("SheetBadge", look.Fonts.Badge, 700)
	b.WriteString("\n:root{")
	for _, name := range sheetColorNames {
		fmt.Fprintf(&b, "--%s:%s;", name, look.Colors[name])
	}
	b.WriteString("}\n")
	body := `SheetBody,-apple-system,"Segoe UI",system-ui,"Helvetica Neue",Arial,sans-serif`
	mono := `SheetBadge,ui-monospace,"SF Mono",Menlo,Consolas,"Liberation Mono",monospace`
	fmt.Fprintf(&b, `*{box-sizing:border-box;margin:0;padding:0;border-radius:0}
html,body{background:var(--canvas)}
body{width:%dpx;padding:%dpx;color:var(--ink);font:400 20px/1.45 %s}
header{padding-bottom:40px;border-bottom:1px solid var(--border)}
.top{display:flex;align-items:center;gap:16px;color:var(--secondary);font:500 17px %s}
.verdict{border:1px solid var(--rim);padding:2px 12px;color:var(--ink)}
.verdict-pass{color:var(--accent);border-color:var(--accent)}
.verdict-partial{color:var(--warning);border-color:var(--warning)}
.verdict-fail{color:var(--danger);border-color:var(--danger)}
h1{font:700 48px/1.15 %s;margin:16px 0 12px;max-width:1100px}
.summary{color:var(--secondary);max-width:960px}
dl{display:flex;flex-wrap:wrap;gap:12px 48px;margin-top:28px}
dt{color:var(--tertiary);font:500 14px %s;text-transform:uppercase;letter-spacing:.06em}
dd{font-weight:500}
.panel{padding-top:48px}
h2{font:500 30px/1.2 %s}
h3{font:500 22px/1.3 %s;margin-top:36px}
.note{color:var(--secondary);margin-top:8px;max-width:960px}
.row{display:flex;align-items:flex-start;gap:%dpx;margin-top:28px}
.row-sequence{gap:0}
.step-arrow{width:%dpx;align-self:center;display:flex;justify-content:center}
.step-arrow svg{width:28px;height:28px;fill:none;stroke:var(--tertiary);stroke-width:2}
figure{flex:none}
.shot-label{display:flex;gap:12px;align-items:baseline;font-weight:500;margin-bottom:12px}
.ref{color:var(--tertiary);font:400 15px %s}
.shot{position:relative;border:1px solid var(--border);overflow:visible;background:var(--panel)}
.shot img{display:block;width:100%%;height:100%%}
.shot-after::before{content:"";position:absolute;left:-1px;right:-1px;top:-1px;height:4px;background:var(--accent);z-index:2}
.shot svg{position:absolute;inset:0;width:100%%;height:100%%;overflow:visible}
.shot svg .halo{fill:none;stroke:var(--canvas);stroke-opacity:.7;stroke-width:7;stroke-linejoin:round;stroke-linecap:round;vector-effect:non-scaling-stroke}
.shot svg .line{fill:none;stroke-width:3.5;stroke-linejoin:round;stroke-linecap:round;vector-effect:non-scaling-stroke}
.shot svg .marker{fill-opacity:.28;mix-blend-mode:normal}
.shot svg .redact{fill:var(--tertiary)}
.shot svg .grid{stroke:var(--danger);stroke-opacity:.35;stroke-width:1;vector-effect:non-scaling-stroke}
.shot svg .grid-major{stroke-opacity:.7}
.grid-label{position:absolute;font:700 11px/1 %s;color:var(--canvas);background:var(--danger);padding:1px 3px;z-index:2}
.grid-x{top:0;transform:translateX(-50%%)}
.grid-y{left:0;transform:translateY(-50%%)}
.shot-note{position:absolute;z-index:3;padding:4px 10px;font:500 15px/1.3 %s;max-width:280px;transform:translateY(-50%%);box-shadow:0 0 0 3px var(--canvas)}
.note-accent{background:var(--accent);color:var(--accentInk)}
.note-ink{background:var(--ink);color:var(--canvas)}
.note-warning{background:var(--warning);color:var(--canvas)}
.note-danger{background:var(--danger);color:var(--canvas)}
figcaption{color:var(--secondary);font-size:17px;margin-top:12px}
.badge{display:inline-flex;align-items:center;justify-content:center;width:%dpx;height:%dpx;font:700 16px/1 %s;flex:none}
.shot .badge{position:absolute;transform:translate(-50%%,-50%%);z-index:3}
.badge-accent{background:var(--accent);color:var(--accentInk)}
.badge-ink{background:var(--ink);color:var(--canvas)}
.badge-warning{background:var(--warning);color:var(--canvas)}
.badge-danger{background:var(--danger);color:var(--canvas)}
.changes{list-style:none;margin-top:16px;display:grid;gap:12px;max-width:960px}
.changes li{display:flex;gap:16px;align-items:flex-start}
.changes .badge{margin-top:1px}
table{border-collapse:collapse;margin-top:20px;width:100%%;max-width:1100px}
td{border-top:1px solid var(--border);padding:12px 24px 12px 0;vertical-align:top}
td.ac{font-weight:500;white-space:nowrap}
td.result,td.nowrap{white-space:nowrap}
td.ac,td.result{width:1%%}
.history tr:not(.current) td{color:var(--secondary)}
.history-earlier{color:var(--tertiary);font-size:17px;margin-top:12px}
.verdict-text-pass{color:var(--accent)}
.verdict-text-partial{color:var(--warning)!important}
.verdict-text-fail{color:var(--danger)!important}
.result-proven{color:var(--accent)}
.result-not-proven{color:var(--danger)}
.result-not-visible{color:var(--tertiary)}
footer{margin-top:56px;padding-top:20px;border-top:1px solid var(--border);color:var(--tertiary);font:400 15px %s;display:flex;align-items:center;justify-content:space-between;gap:24px}
.logo{height:20px;width:auto;flex:none}`,
		width, sheetMargin, body, mono, body, mono, body, body, sheetGap, sheetStepGap, mono, mono, body,
		sheetBadge, sheetBadge, mono, mono)
	return b.String()
}

// measure writes the page's height to body[data-h] once the fonts are in: the body's
// own height, since the document is at least as tall as the window it was measured in.
const measure = `<script>document.fonts.ready.then(()=>{document.body.dataset.h=String(Math.ceil(document.body.getBoundingClientRect().height))})</script>`

// sheetHTML is the whole sheet as one page. Its height is written to body[data-h]
// once the fonts are in, so the capture can be cut to it.
func sheetHTML(in sheetInput) string {
	spec := in.Spec
	width := in.sheetWidth()
	type pair struct{ k, v string }
	var meta []pair
	if s := spec.subject(); s != "" {
		label := in.Look.Subject
		if spec.Subject == "" && in.Look.Subject == "Subject" {
			label = "Athlete" // a spec written with the older field name
		}
		meta = append(meta, pair{label, s})
	}
	if spec.Journey != "" {
		meta = append(meta, pair{"Journey", spec.Journey})
	}
	if spec.Before != "" {
		meta = append(meta, pair{"Before", spec.Before})
	}
	meta = append(meta, pair{"After", spec.After})
	var dl strings.Builder
	for _, m := range meta {
		fmt.Fprintf(&dl, `<div><dt>%s</dt><dd>%s</dd></div>`, esc(m.k), esc(m.v))
	}
	version := ""
	if n := len(spec.History); n > 0 {
		version = fmt.Sprintf("<span>Version %d, %s</span>", spec.version(), esc(spec.History[n-1].Date))
	}
	header := fmt.Sprintf(`<header><div class="top"><span>%s</span>%s<span class="verdict verdict-%s">%s</span></div><h1>%s</h1><p class="summary">%s</p><dl>%s</dl></header>`,
		esc(spec.Issue), version, spec.Verdict, sheetVerdictLabel[spec.Verdict], esc(spec.Title), esc(spec.Summary), dl.String())
	var panels strings.Builder
	for _, p := range spec.Panels {
		panels.WriteString(in.panelHTML(p))
	}
	checks, history := "", ""
	if len(spec.Checks) > 0 {
		checks = checksHTML(spec.Checks)
	}
	if len(spec.History) > 0 {
		history = historyHTML(spec.History)
	}
	logo := ""
	if in.Look.Logo {
		logo = logoSVG()
	}
	footer := `<footer><span>` + esc(in.Look.footerText(spec)) + `</span>` + logo + `</footer>`
	return `<!doctype html><html><head><meta charset="utf-8"><title>` + esc(spec.Issue) + ` proof</title><style>` +
		sheetCSS(in.Look, width) + `</style></head><body>` + header + panels.String() + checks + history + footer + measure + `</body></html>`
}

// gridPageHTML is one shot with its coordinate grid, for placing marks before a spec exists.
func gridPageHTML(f sheetFile, look SheetLook, marks []SheetMark) string {
	in := sheetInput{Shots: map[string]sheetFile{"shot": f}, Look: look, Grid: true}
	w, _ := displaySize(f.Width, f.Height)
	width := w + 2*sheetMargin
	shot := in.shotHTML(SheetShot{Src: "shot", Marks: marks}, true, "")
	return `<!doctype html><html><head><meta charset="utf-8"><style>` + sheetCSS(look, width) +
		`</style></head><body><p class="ref" style="margin-bottom:16px">` + fmt.Sprintf("%d x %d px, the grid in the file's pixels", f.Width, f.Height) +
		`</p>` + shot + measure + `</body></html>`
}
