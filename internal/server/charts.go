// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Charts are drawn in a fixed 400×120 box that the page stretches to any width
// (preserveAspectRatio="none"); axis labels are HTML so they never scale.
const (
	chartW, chartTop, chartBottom = 400.0, 6.0, 116.0
)

type mark struct {
	X, Y, Width, Height float64
	Label               string
}
type plot struct {
	Label, Path, Area, Minimum, Maximum, First, Last string
	Marks                                            []mark
	Line                                             bool
}

func pointPlot(label, kind string, points []Point) plot {
	if len(points) == 0 {
		return plot{}
	}
	p := plot{Label: label, Line: kind != "bar"}
	minY, maxY := min(0, points[0].Value), max(0, points[0].Value)
	for _, point := range points {
		minY = min(minY, point.Value)
		maxY = max(maxY, point.Value)
	}
	maxY = niceCeil(maxY)
	first, last := points[0].Time, points[len(points)-1].Time
	p.First = time.UnixMilli(first).UTC().Format("Jan 2")
	p.Last = time.UnixMilli(last).UTC().Format("Jan 2")
	p.Minimum, p.Maximum = fmt.Sprintf("%.4g", minY), fmt.Sprintf("%.4g", maxY)
	n := float64(len(points))
	slot := chartW / n
	y := func(v float64) float64 {
		if minY == maxY {
			return chartBottom
		}
		return chartBottom - (v-minY)/(maxY-minY)*(chartBottom-chartTop)
	}
	var line []string
	for i, point := range points {
		x := chartW / 2
		if !p.Line {
			x = slot * (float64(i) + .5)
		} else if last > first {
			x = float64(point.Time-first) / float64(last-first) * chartW
		}
		pos := y(point.Value)
		m := mark{Label: fmt.Sprintf("%s · %.6g", stamp(point.Time), point.Value)}
		if p.Line {
			// Invisible full-height column: hover anywhere near a point to read it.
			m.X, m.Y, m.Width, m.Height = max(0, x-slot/2), 0, slot, chartBottom+4
			line = append(line, fmt.Sprintf("%.2f,%.2f", x, pos))
		} else {
			w := slot * .72
			m.X, m.Width, m.Y, m.Height = x-w/2, w, min(y(0), pos), max(.6, math.Abs(y(0)-pos))
		}
		p.Marks = append(p.Marks, m)
	}
	if p.Line {
		p.Path = strings.Join(line, " ")
		base := fmt.Sprintf("%.2f", y(0))
		firstX, lastX := strings.SplitN(line[0], ",", 2)[0], strings.SplitN(line[len(line)-1], ",", 2)[0]
		p.Area = firstX + "," + base + " " + p.Path + " " + lastX + "," + base
	}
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
	p.First, p.Last = counts[0].Label, counts[len(counts)-1].Label
	for i, x := range counts {
		p.Marks[i].Label = fmt.Sprintf("%s · %d", x.Label, x.Count)
	}
	return p
}

// A route draws version adoption as a line diagram: one station per version,
// oldest to newest, each dot sized by its share of reporting installations.
type station struct {
	X, R              float64
	Version           string
	Count, Percent    int
	Latest, Collapsed bool
}
type route struct {
	Stations []station
	End      float64
}

const routeStations = 8

func versionRoute(counts []Count) route {
	if len(counts) == 0 {
		return route{}
	}
	sorted := slices.Clone(counts)
	slices.SortFunc(sorted, func(a, b Count) int { return compareVersions(a.Label, b.Label) })
	if len(sorted) > routeStations {
		older := Count{Label: fmt.Sprintf("%d older", len(sorted)-routeStations+1)}
		for _, c := range sorted[:len(sorted)-routeStations+1] {
			older.Count += c.Count
		}
		sorted = append([]Count{older}, sorted[len(sorted)-routeStations+1:]...)
	}
	total, most := 0, 0
	for _, c := range sorted {
		total += c.Count
		most = max(most, c.Count)
	}
	r := route{}
	step := 0.0
	if len(sorted) > 1 {
		step = 880.0 / float64(len(sorted)-1)
	}
	for i, c := range sorted {
		s := station{Version: c.Label, Count: c.Count, X: 60 + step*float64(i)}
		if len(sorted) == 1 {
			s.X = 500
		}
		s.R = 6 + 14*math.Sqrt(float64(c.Count)/float64(max(1, most)))
		s.Percent = int(math.Round(100 * float64(c.Count) / float64(max(1, total))))
		s.Collapsed = len(counts) > routeStations && i == 0
		s.Latest = i == len(sorted)-1
		r.Stations = append(r.Stations, s)
	}
	r.End = r.Stations[len(r.Stations)-1].X
	return r
}

// compareVersions orders labels by their numeric runs, so 1.10.0 follows 1.9.2.
func compareVersions(a, b string) int {
	split := func(s string) []string {
		var parts []string
		start := 0
		for i := 1; i <= len(s); i++ {
			if i == len(s) || isDigit(s[i]) != isDigit(s[i-1]) {
				parts = append(parts, s[start:i])
				start = i
			}
		}
		return parts
	}
	pa, pb := split(a), split(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, errX := strconv.Atoi(pa[i])
		y, errY := strconv.Atoi(pb[i])
		if errX == nil && errY == nil {
			if x != y {
				return x - y
			}
		} else if c := strings.Compare(pa[i], pb[i]); c != 0 {
			return c
		}
	}
	return len(pa) - len(pb)
}

// niceCeil rounds a chart maximum up to 1, 2, 2.5 or 5 times a power of ten.
func niceCeil(x float64) float64 {
	if x <= 0 {
		return x
	}
	step := math.Pow(10, math.Floor(math.Log10(x)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*step >= x {
			return m * step
		}
	}
	return x
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// bytes formats a size in binary units: 4194304 → "4.0 MiB".
func humanBytes(n int64) string {
	x, unit := float64(n), "B"
	for _, next := range []string{"KiB", "MiB", "GiB", "TiB"} {
		if x < 1024 {
			break
		}
		x /= 1024
		unit = next
	}
	if unit == "B" {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", x, unit)
}
