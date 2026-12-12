package cfo

import (
	"database/sql"
	"fmt"
	"math"
	"sort"
	"time"

	"ft/internal/money"
	"ft/internal/plan"
	"ft/internal/wealth"
)

// snapshotMonths is how far ahead each day's forecast is kept: enough to
// judge it 1, 2 and 3+ months out.
const snapshotMonths = 6

// SnapshotForecasts keeps what the forecast says today, once a day (the
// first sync of the day): month-end cash in both modes, plan mode's range,
// and Home's projected left for this month. Nothing changes if today is
// already kept.
func SnapshotForecasts(d *sql.DB, now time.Time) error {
	today := now.Format("2006-01-02")
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM forecast_snapshots WHERE date=?`, today).Scan(&n); err != nil || n > 0 {
		return err
	}
	pf, err := PlanForecast(d, now, snapshotMonths, nil, PlanOptions{})
	if err != nil {
		return err
	}
	hf, err := ForecastFrom(d, now, snapshotMonths, nil)
	if err != nil {
		return err
	}
	var left any
	if ov, err := BuildOverview(d, now, 0); err == nil {
		left = int64(ov.Plan.ProjectedLeft)
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	thisM := now.Format("2006-01")
	for _, f := range []*Forecast{pf, hf} {
		for _, m := range f.Months {
			var lo, hi, pl any
			if m.EndLow != nil {
				lo, hi = int64(*m.EndLow), int64(*m.EndHigh)
			}
			if m.Month == thisM && f.Mode == ModePlan {
				pl = left
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO forecast_snapshots(date,mode,month,end_cash,end_low,end_high,projected_left) VALUES(?,?,?,?,?,?,?)`,
				today, f.Mode, m.Month, int64(m.End), lo, hi, pl); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// AccuracyRow is how one mode did at one distance: months ahead 0 is a
// forecast made during the month it predicts, 3 means three or more.
type AccuracyRow struct {
	Mode    string      `json:"mode"`
	Ahead   int         `json:"months_ahead"`
	N       int         `json:"n"`    // forecasts judged (one a day)
	Bias    money.Cents `json:"bias"` // average predicted − actual: above 0 = too optimistic
	MAE     money.Cents `json:"mae"`  // average miss, either way
	InRange *float64    `json:"in_range,omitempty"`
}

// Accuracy is the forecast held to what happened, from the kept snapshots.
type Accuracy struct {
	From  string        `json:"from,omitempty"` // first day kept
	Cash  []AccuracyRow `json:"cash"`           // month-end cash, by mode and distance
	Left  *AccuracyRow  `json:"projected_left,omitempty"`
	Notes []string      `json:"notes,omitempty"`
}

// ForecastAccuracy compares every kept forecast of a finished month with
// its real month-end cash (checking, savings and cash, as the forecast
// counts it: the last value recorded on or before the month's last day) and Home's projected left with what the month really left.
// Months not over yet aren't judged.
func ForecastAccuracy(d *sql.DB, now time.Time) (*Accuracy, error) {
	thisM := now.Format("2006-01")
	rows, err := d.Query(`SELECT date,mode,month,end_cash,end_low,end_high,projected_left FROM forecast_snapshots WHERE month<? ORDER BY date`, thisM)
	if err != nil {
		return nil, err
	}
	type snap struct {
		date, mode, month string
		end               money.Cents
		lo, hi, left      sql.NullInt64
	}
	var snaps []snap
	for rows.Next() {
		var s snap
		if err := rows.Scan(&s.date, &s.mode, &s.month, &s.end, &s.lo, &s.hi, &s.left); err != nil {
			rows.Close()
			return nil, err
		}
		snaps = append(snaps, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := &Accuracy{Cash: []AccuracyRow{}}
	d.QueryRow(`SELECT COALESCE(MIN(date),'') FROM forecast_snapshots`).Scan(&out.From)
	if len(snaps) == 0 {
		out.Notes = append(out.Notes, "Nothing to judge yet: forecasts are kept from the first sync each day, and a month is judged once it is over.")
		return out, nil
	}
	book, err := wealth.LoadBook(d)
	if err != nil {
		return nil, err
	}
	actualCash := map[string]money.Cents{}
	actualLeft := map[string]money.Cents{}
	monthEnd := func(m string) time.Time {
		t, _ := time.Parse("2006-01", m)
		return t.AddDate(0, 1, -1)
	}
	type acc struct {
		n, in, ranged int
		sum, abs      float64
	}
	byKey := map[[2]string]*acc{}
	var left acc
	salary := plan.LoadSettings(d).Salary()
	leftWaits := false
	for _, s := range snaps {
		if _, ok := actualCash[s.month]; !ok {
			actualCash[s.month] = book.SnapshotAt(monthEnd(s.month).Format("2006-01-02"), false).ByGroup["cash"]
		}
		a := actualCash[s.month]
		ahead := monthsBetween(s.date[:7], s.month)
		if ahead > 3 {
			ahead = 3
		}
		k := [2]string{s.mode, fmt.Sprint(ahead)}
		if byKey[k] == nil {
			byKey[k] = &acc{}
		}
		e := (s.end - a).Float()
		x := byKey[k]
		x.n++
		x.sum += e
		x.abs += math.Abs(e)
		if s.lo.Valid && s.hi.Valid {
			x.ranged++
			if a >= money.Cents(s.lo.Int64) && a <= money.Cents(s.hi.Int64) {
				x.in++
			}
		}
		if s.left.Valid && s.date[:7] == s.month {
			// What the month really left needs its income in: judged once its
			// salary is settled (the paid-by day of the next month), with the
			// report as of now, which then counts the pay that came.
			if !plan.SalarySettled(s.month, salary, now) {
				leftWaits = true
				continue
			}
			if _, ok := actualLeft[s.month]; !ok {
				r, err := BudgetReport(d, s.month, now)
				if err != nil {
					return nil, err
				}
				actualLeft[s.month] = r.SafeToSpend
			}
			e := float64(s.left.Int64)/100 - actualLeft[s.month].Float()
			left.n++
			left.sum += e
			left.abs += math.Abs(e)
		}
	}
	for k, x := range byKey {
		var ahead int
		fmt.Sscan(k[1], &ahead)
		r := AccuracyRow{Mode: k[0], Ahead: ahead, N: x.n, Bias: money.FromFloat(x.sum / float64(x.n)), MAE: money.FromFloat(x.abs / float64(x.n))}
		if x.ranged > 0 {
			v := math.Round(float64(x.in)/float64(x.ranged)*100) / 100
			r.InRange = &v
		}
		out.Cash = append(out.Cash, r)
	}
	sort.Slice(out.Cash, func(i, j int) bool {
		if out.Cash[i].Mode != out.Cash[j].Mode {
			return out.Cash[i].Mode > out.Cash[j].Mode // plan first
		}
		return out.Cash[i].Ahead < out.Cash[j].Ahead
	})
	if leftWaits {
		out.Notes = append(out.Notes, "Last month's projected left is judged once its salary is settled.")
	}
	if left.n > 0 {
		out.Left = &AccuracyRow{Mode: ModePlan, N: left.n, Bias: money.FromFloat(left.sum / float64(left.n)), MAE: money.FromFloat(left.abs / float64(left.n))}
	}
	return out, nil
}

// monthsBetween counts months from a to b (YYYY-MM), 0 when the same.
func monthsBetween(a, b string) int {
	ta, e1 := time.Parse("2006-01", a)
	tb, e2 := time.Parse("2006-01", b)
	if e1 != nil || e2 != nil {
		return 0
	}
	return (tb.Year()-ta.Year())*12 + int(tb.Month()-ta.Month())
}
