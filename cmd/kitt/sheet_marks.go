package main

import (
	"image"
	"sort"
)

// diffMarks finds where two shots of the same screen differ and gives a box per
// region, numbered top to bottom: the start of a compare panel's marks, for the
// agent to keep, merge, drop or redraw. skipTop is a band at the top (a phone's
// status bar, whose clock always differs) left out.
func diffMarks(before, after image.Image, skipTop int) []SheetMark {
	b := before.Bounds()
	W, H := b.Dx(), b.Dy()
	cell := max(4, min(W, H)/90)
	cols, rows := (W+cell-1)/cell, (H+cell-1)/cell
	changed := make([]bool, cols*rows)
	ab := after.Bounds()

	for cy := 0; cy < rows; cy++ {
		for cx := 0; cx < cols; cx++ {
			x0, y0 := cx*cell, cy*cell
			if y0+cell <= skipTop {
				continue
			}
			x1, y1 := min(x0+cell, W), min(y0+cell, H)
			count, area := 0, (x1-x0)*(y1-y0)
			for y := max(y0, skipTop); y < y1; y++ {
				for x := x0; x < x1; x++ {
					r1, g1, b1, _ := before.At(b.Min.X+x, b.Min.Y+y).RGBA()
					r2, g2, b2, _ := after.At(ab.Min.X+x, ab.Min.Y+y).RGBA()
					if absDiff(r1, r2)+absDiff(g1, g2)+absDiff(b1, b2) > 3*24*257 {
						count++
					}
				}
			}
			changed[cy*cols+cx] = count >= max(2, area/50)
		}
	}

	// Regions: changed cells two cells apart or nearer belong together.
	const reach = 2
	seen := make([]bool, len(changed))
	type box struct{ x0, y0, x1, y1, cells int }
	var boxes []box
	for i, on := range changed {
		if !on || seen[i] {
			continue
		}
		bx := box{x0: i % cols, y0: i / cols, x1: i % cols, y1: i / cols}
		queue := []int{i}
		seen[i] = true
		for len(queue) > 0 {
			c := queue[0]
			queue = queue[1:]
			cx, cy := c%cols, c/cols
			bx.cells++
			bx.x0, bx.y0, bx.x1, bx.y1 = min(bx.x0, cx), min(bx.y0, cy), max(bx.x1, cx), max(bx.y1, cy)
			for dy := -reach; dy <= reach; dy++ {
				for dx := -reach; dx <= reach; dx++ {
					nx, ny := cx+dx, cy+dy
					if nx < 0 || ny < 0 || nx >= cols || ny >= rows {
						continue
					}
					if n := ny*cols + nx; changed[n] && !seen[n] {
						seen[n] = true
						queue = append(queue, n)
					}
				}
			}
		}
		if bx.cells >= 2 {
			boxes = append(boxes, bx)
		}
	}

	pad := cell
	toMark := func(bx box) SheetMark {
		x0, y0 := max(0, bx.x0*cell-pad), max(0, bx.y0*cell-pad)
		x1, y1 := min(W, (bx.x1+1)*cell+pad), min(H, (bx.y1+1)*cell+pad)
		return SheetMark{Kind: "box", X: float64(x0), Y: float64(y0), W: float64(x1 - x0), H: float64(y1 - y0)}
	}
	marks := make([]SheetMark, 0, len(boxes))
	for _, bx := range boxes {
		marks = append(marks, toMark(bx))
	}
	marks = mergeOverlapping(marks)

	// Too many regions is a screen that changed as a whole: keep the largest nine.
	if len(marks) > 9 {
		sort.Slice(marks, func(i, j int) bool { return marks[i].W*marks[i].H > marks[j].W*marks[j].H })
		marks = marks[:9]
	}
	sort.Slice(marks, func(i, j int) bool {
		if marks[i].Y != marks[j].Y {
			return marks[i].Y < marks[j].Y
		}
		return marks[i].X < marks[j].X
	})
	for i := range marks {
		marks[i].N = i + 1
	}
	return marks
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

// mergeOverlapping joins boxes that overlap until none do.
func mergeOverlapping(marks []SheetMark) []SheetMark {
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(marks) && !merged; i++ {
			for j := i + 1; j < len(marks); j++ {
				a, b := marks[i], marks[j]
				if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
					x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
					x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
					marks[i] = SheetMark{Kind: "box", X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
					marks = append(marks[:j], marks[j+1:]...)
					merged = true
					break
				}
			}
		}
	}
	return marks
}

// statusBand is the top band of a phone shot that holds its status bar: the clock
// and the battery differ between any two shots and are no change of the app's.
func statusBand(width, height int) int {
	if height < width*16/10 {
		return 0
	}
	return height * 65 / 1000
}
