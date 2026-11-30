// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"fmt"
	"strings"
	"time"
)

type mark struct {
	X, Y, Width, Height float64
	Label               string
}
type plot struct {
	Label, Path, Minimum, Maximum, First, Last string
	Marks                                      []mark
}

func pointPlot(label, kind string, points []Point) plot {
	if len(points) == 0 {
		return plot{}
	}
	p := plot{Label: label}
	minY, maxY := min(0, points[0].Value), max(0, points[0].Value)
	for _, point := range points {
		minY = min(minY, point.Value)
		maxY = max(maxY, point.Value)
	}
	first, last := points[0].Time, points[len(points)-1].Time
	p.First = time.UnixMilli(first).UTC().Format("Jan 02")
	p.Last = time.UnixMilli(last).UTC().Format("Jan 02")
	p.Minimum, p.Maximum = fmt.Sprintf("%.4g", minY), fmt.Sprintf("%.4g", maxY)
	width := min(24.0, 340.0/float64(len(points)))
	y := func(v float64) float64 {
		if minY == maxY {
			return 122
		}
		return 122 - (v-minY)/(maxY-minY)*104
	}
	var line []string
	for _, point := range points {
		x := 220.0
		if last > first {
			x = 37 + float64(point.Time-first)/float64(last-first)*366
		}
		pos := y(point.Value)
		m := mark{X: x, Y: pos, Label: fmt.Sprintf("%s · %.6g", stamp(point.Time), point.Value)}
		if kind == "bar" {
			m.X, m.Width, m.Y, m.Height = x-width/2, width, min(y(0), pos), max(1, y(0)-pos, pos-y(0))
		} else {
			line = append(line, fmt.Sprintf("%.2f,%.2f", x, pos))
		}
		p.Marks = append(p.Marks, m)
	}
	p.Path = strings.Join(line, " ")
	return p
}

func countPlot(label string, counts []Count) plot {
	if len(counts) == 0 {
		return plot{}
	}
	points := make([]Point, 0, len(counts))
	for i, x := range counts {
		points = append(points, Point{Time: int64(i), Value: float64(x.Count)})
	}
	p := pointPlot(label, "bar", points)
	p.First, p.Last = "", ""
	for i, x := range counts {
		p.Marks[i].Label = fmt.Sprintf("%s · %d", x.Label, x.Count)
	}
	return p
}
