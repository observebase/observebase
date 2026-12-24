package queryproxy

import (
	"math"
	"slices"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/spec"
)

const MaxPanelSeries = 50

func CapsSeries(t spec.PanelType) bool {
	return t == spec.Timeseries || t == spec.Trend
}

type seriesUnit struct {
	frame, field int
	peak         float64
}

func CapSeries(frames []datasource.Frame, limit int) (kept []datasource.Frame, shown, total int) {
	var units []seriesUnit
	for i, f := range frames {
		if !f.IsSeries() {
			continue
		}
		for j := 1; j < len(f.Fields); j++ {
			units = append(units, seriesUnit{frame: i, field: j, peak: peak(f.Fields[j])})
		}
	}
	if len(units) <= limit {
		return frames, len(units), len(units)
	}
	ranked := slices.Clone(units)
	slices.SortStableFunc(ranked, func(a, b seriesUnit) int {
		switch {
		case a.peak > b.peak:
			return -1
		case a.peak < b.peak:
			return 1
		}
		return 0
	})
	drop := map[[2]int]bool{}
	for _, u := range ranked[limit:] {
		drop[[2]int{u.frame, u.field}] = true
	}
	for i, f := range frames {
		if !f.IsSeries() {
			kept = append(kept, f)
			continue
		}
		fields := []datasource.Field{f.Fields[0]}
		for j := 1; j < len(f.Fields); j++ {
			if !drop[[2]int{i, j}] {
				fields = append(fields, f.Fields[j])
			}
		}
		if len(fields) > 1 {
			f.Fields = fields
			kept = append(kept, f)
		}
	}
	return kept, limit, len(units)
}

func ShareSeries(counts []int, limit int) []int {
	shares := make([]int, len(counts))
	var open []int
	for i, n := range counts {
		if n > 0 {
			open = append(open, i)
		}
	}
	left := limit
	for len(open) > 0 && left > 0 {
		even := left / len(open)
		if even == 0 {
			for _, i := range open[:left] {
				shares[i]++
			}
			break
		}
		rest := open[:0]
		for _, i := range open {
			if counts[i] <= even {
				left -= counts[i]
				shares[i] = counts[i]
				continue
			}
			rest = append(rest, i)
		}
		if len(rest) == len(open) {
			for _, i := range rest {
				shares[i] += even
			}
			left -= even * len(rest)
			for _, i := range rest[:left] {
				shares[i]++
			}
			break
		}
		open = rest
	}
	return shares
}

func peak(field datasource.Field) float64 {
	best := math.Inf(-1)
	for _, v := range field.Values {
		if n, ok := v.(float64); ok && !math.IsInf(n, 0) && math.Abs(n) > best {
			best = math.Abs(n)
		}
	}
	return best
}
