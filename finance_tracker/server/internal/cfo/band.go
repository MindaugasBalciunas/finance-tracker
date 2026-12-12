package cfo

import (
	"fmt"
	"math/rand/v2"
	"sort"

	"ft/internal/money"
)

// bandPaths is how many futures the range is drawn from. The seed is fixed,
// so the same data gives the same range every time.
const bandPaths = 2000

// addBand puts a range around the plan forecast's month-end cash: how far
// real months spread around it. Each future month is off the line by one of
// the past year's misses (what was spent outside the fixed lines less what
// the lines gave) less their average, drawn at random. The level stays the
// line's: the backtest chose half the average miss for it (the unplanned
// extras), and keeping the whole miss here would put even the good futures
// below the line within a year. Summed
// month by month over 2,000 futures, the 10th and 90th percentile of the
// running total give EndLow and EndHigh. The first month counts the share
// of it still to come. A trip month and a quiet one were both real, so the
// range is as wide as the past year was uneven; the line itself stays the
// forecast. Needs as many months as the extras line does.
func addBand(f *Forecast, misses []money.Cents, firstShare float64) {
	if len(misses) < extrasMinMonths || len(f.Months) == 0 {
		return
	}
	var sum money.Cents
	for _, m := range misses {
		sum += m
	}
	avg := sum.Float() / float64(len(misses))
	r := rand.New(rand.NewPCG(20261211, uint64(len(misses))))
	n := len(f.Months)
	cum := make([][]float64, n) // per month, the running extra spending of every path
	for k := range cum {
		cum[k] = make([]float64, bandPaths)
	}
	for p := 0; p < bandPaths; p++ {
		var run float64
		for k := 0; k < n; k++ {
			e := misses[r.IntN(len(misses))].Float() - avg
			if k == 0 {
				e *= firstShare
			}
			run += e
			cum[k][p] = run
		}
	}
	f.LowestLow = f.Lowest
	for k := range f.Months {
		c := cum[k]
		sort.Float64s(c)
		p10, p90 := c[bandPaths/10], c[bandPaths*9/10]
		lo := f.Months[k].End - money.FromFloat(p90)
		hi := f.Months[k].End - money.FromFloat(p10)
		f.Months[k].EndLow, f.Months[k].EndHigh = &lo, &hi
		if lo < f.LowestLow {
			f.LowestLow = lo
		}
		if f.BelowFloorLow == "" && f.Floor > 0 && lo < f.Floor {
			f.BelowFloorLow = f.Months[k].Month
		}
	}
	f.Band = fmt.Sprintf("10th–90th percentile of %d futures, each month missing the plan by one of the last %d real months' misses, spread around the line", bandPaths, len(misses))
}
