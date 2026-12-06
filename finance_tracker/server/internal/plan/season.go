package plan

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"ft/internal/ledger"
	"ft/internal/money"
)

// SeasonSuggestion is a line's seasonal profile read from its past: the
// weight of each calendar month, how many complete months it rests on, and
// in words how it was worked out. It is only offered: nothing changes until
// the owner applies it.
type SeasonSuggestion struct {
	Weights    [12]float64 `json:"weights"`
	MonthsUsed int         `json:"months_used"`
	Basis      string      `json:"basis"`
	// Enough: the past shows a season. False when spending is too sparse to
	// read one — a few gifts a year gave January ×0 and December ×3.72;
	// such costs are planned one-offs, not a season. Weights are then even.
	Enough bool `json:"enough"`
}

const (
	seasonMinMonths = 8   // months with spending needed to read a season
	seasonMaxZero   = 0.3 // share of calendar months at zero that means "events, not a season"
)

const (
	seasonMonths = 24 // the most months the profile looks back
	seasonFull   = 18 // fewer than this and weights are pulled toward 1.00
)

// SuggestSeason works out a monthly line's profile from up to 24 complete
// months of what it spent, before now's month:
//   - left out: payments matched to planned one-offs (exclude), trip
//     spending (trip:* tags) and one-offs — single payments of €250 or more
//     above the line's 90th percentile. Not every payment above it: the
//     90th percentile of utilities is €70, and cutting there threw away
//     the winter heating bills that are the season;
//   - each calendar month's median, divided by the average of the twelve,
//     scaled to average 1.00;
//   - on less than 18 months, pulled toward 1.00 by n/24, so one cold
//     January doesn't double every January.
//
// A calendar month with no data keeps 1.00.
//
// fixed: the plan's fixed lines — a payment one of them claims never counts
// against a spending line, so it doesn't shape its season either.
func SuggestSeason(b Budget, fixed []Budget, txs []ledger.Tx, exclude map[int64]bool, now time.Time) SeasonSuggestion {
	end := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, -seasonMonths, 0)
	var picked []*ledger.Tx
	for i := range txs {
		t := &txs[i]
		if t.Kind != "expense" || exclude[t.ID] || !b.Matches(t) || hasTripTag(t.Tags) || claimedBy(fixed, b, t) {
			continue
		}
		d, err := time.Parse("2006-01-02", t.Date)
		if err != nil || d.Before(start) || !d.Before(end) {
			continue
		}
		picked = append(picked, t)
	}
	s := SeasonSuggestion{}
	for i := range s.Weights {
		s.Weights[i] = 1
	}
	if len(picked) == 0 {
		s.Basis = "no spending on this line in the last 24 months"
		return s
	}
	amounts := make([]float64, len(picked))
	for i, t := range picked {
		amounts[i] = t.Amount.Float()
	}
	sort.Float64s(amounts)
	p90 := amounts[int(float64(len(amounts)-1)*0.9)]
	byMonth := map[string]money.Cents{}
	first := ""
	for _, t := range picked {
		if t.Amount >= OneOff && t.Amount.Float() > p90 {
			continue
		}
		m := t.Date[:7]
		byMonth[m] += t.Amount
		if first == "" || m < first {
			first = m
		}
	}
	// The months the line has a history over, from its first payment on;
	// a month with nothing spent in that span counts as 0.
	perCal := make([][]float64, 12)
	n := 0
	for m := start; m.Before(end); m = m.AddDate(0, 1, 0) {
		ym := m.Format("2006-01")
		if ym < first {
			continue
		}
		perCal[m.Month()-1] = append(perCal[m.Month()-1], byMonth[ym].Float())
		n++
	}
	withSpend := 0
	for _, v := range byMonth {
		if v > 0 {
			withSpend++
		}
	}
	if withSpend < seasonMinMonths {
		s.MonthsUsed = n
		s.Basis = fmt.Sprintf("not enough to see a season: spending in %d of %d months — plan the occasional ones as one-offs instead", withSpend, n)
		return s
	}
	var med [12]float64
	var sum float64
	have := 0
	for i := range perCal {
		if len(perCal[i]) == 0 {
			continue
		}
		med[i] = median(perCal[i])
		sum += med[i]
		have++
	}
	if have == 0 || sum <= 0 {
		s.Basis = "not enough spending to see a season"
		s.MonthsUsed = n
		return s
	}
	zero := 0
	for i := range perCal {
		if len(perCal[i]) > 0 && med[i] == 0 {
			zero++
		}
	}
	if float64(zero) > seasonMaxZero*float64(have) {
		s.MonthsUsed = n
		s.Basis = fmt.Sprintf("not enough to see a season: %d of %d calendar months usually have nothing — plan the occasional ones as one-offs instead", zero, have)
		return s
	}
	mean := sum / float64(have)
	for i := range s.Weights {
		if len(perCal[i]) == 0 {
			continue
		}
		s.Weights[i] = med[i] / mean
	}
	if n < seasonFull {
		k := float64(n) / seasonMonths
		for i := range s.Weights {
			s.Weights[i] = 1 + (s.Weights[i]-1)*k
		}
	}
	if w, err := NormalizeSeason(s.Weights[:]); err == nil {
		s.Weights = *w
	}
	for i := range s.Weights {
		s.Weights[i] = min(s.Weights[i], 12) // what a profile can hold
	}
	for i := range s.Weights {
		s.Weights[i] = math.Round(s.Weights[i]*100) / 100
	}
	s.MonthsUsed, s.Enough = n, true
	cut := "one-offs of €250 or more"
	if p90 > OneOff.Float() {
		cut = "one-offs above " + eurPlain(p90)
	}
	s.Basis = fmt.Sprintf("the median of each calendar month over %d months, without trips, planned one-offs and %s", n, cut)
	if n < seasonFull {
		s.Basis += fmt.Sprintf("; pulled toward even by %d/24 as there are fewer than %d months", n, seasonFull)
	}
	return s
}

func claimedBy(fixed []Budget, self Budget, t *ledger.Tx) bool {
	if self.Kind == "fixed" {
		return false
	}
	for _, f := range fixed {
		if f.Kind == "fixed" && f.Matches(t) {
			return true
		}
	}
	return false
}

func hasTripTag(tags []string) bool {
	for _, t := range tags {
		if strings.HasPrefix(t, "trip:") {
			return true
		}
	}
	return false
}

func eurPlain(v float64) string { return fmt.Sprintf("€%.0f", v) }
