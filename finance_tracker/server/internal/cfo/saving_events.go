package cfo

import (
	"sort"
	"time"

	"ft/internal/insights"
	"ft/internal/ledger"
	"ft/internal/money"
	"ft/internal/plan"
)

// Saving lines on the day they move. The plan knows the ETF line takes
// €1,000 a month, but the day-by-day tools only saw the bills and standing
// orders the recurring list detected — and an ETF transfer whose amount
// varies (€1,000, €2,000, €3,100) is never detected. On 11 Dec the calendar
// had no €1,000 to IBKR on 1 Jan: its low was €8,538, above the €8,503
// floor, when it was really €7,538, below it; and the emergency check
// offered €1,149 "spare" that was going to IBKR before payday.

// savingEvent is one saving line's transfer, on its usual day.
type savingEvent struct {
	Date   string
	Label  string
	From   string // the account it usually leaves
	To     string // where it usually goes
	Amount money.Cents
}

// savingMonths is how many months before this one the usual day and
// accounts are read from.
const savingMonths = 6

// savingEvents lists every saving line's transfer from today until the day
// before `until` (YYYY-MM-DD): each month's amount (with its steps) on the
// line's usual day, this month less what has gone already. A line a
// recurring transfer into wealth already covers (Artea's standing order) is
// left to that item, and a line never paid has no day to put it on. Only
// money going in counts (WealthDirection, as the plan counts saving): since
// v3.10.0 transfer.invest also matches money back out of a fund account,
// and a €1,000 withdrawal would otherwise mark the month's ETF as done, or
// flip its accounts so the calendar booked it as money coming in. kindOf
// gives an account's kind, for the recurring items.
func savingEvents(budgets []plan.Budget, txs []ledger.Tx, rec []insights.Recurring, kindOf func(string) string, now time.Time, until string) []savingEvent {
	today := now.Format("2006-01-02")
	thisM := now.Format("2006-01")
	// This month and the six before it.
	since := time.Date(now.Year(), now.Month()-savingMonths, 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	out := []savingEvent{}
	for _, b := range budgets {
		if b.Kind != "saving" || b.Archived {
			continue
		}
		covered := false
		for _, r := range rec {
			rt := ledger.Tx{Kind: "transfer", Category: r.Category, AccountID: r.FromAccount, ToAccountID: r.ToAccount, FromKind: kindOf(r.FromAccount), ToKind: kindOf(r.ToAccount)}
			if r.Kind == "transfer" && rt.WealthDirection() > 0 && b.Matches(&rt) {
				covered = true
			}
		}
		if covered {
			continue
		}
		// Usual day: the median of each month's first transfer. Accounts: where
		// most of the money went from and to.
		first := map[string]int{}
		from, to := map[string]money.Cents{}, map[string]money.Cents{}
		var done money.Cents
		for i := range txs {
			t := &txs[i]
			if t.Date < since || t.Date > today || !b.Matches(t) {
				continue
			}
			dir := money.Cents(t.WealthDirection()) // 0 for transfer.internal and fund-to-fund moves
			m := t.Date[:7]
			if m == thisM {
				done += dir * t.Amount
			}
			if dir <= 0 {
				continue // money back out sets neither the day nor the accounts
			}
			day, _ := time.Parse("2006-01-02", t.Date)
			if d, ok := first[m]; !ok || day.Day() < d {
				first[m] = day.Day()
			}
			from[t.AccountID] += t.Amount
			to[t.ToAccountID] += t.Amount
		}
		if len(first) == 0 {
			continue
		}
		var days []int
		for _, d := range first {
			days = append(days, d)
		}
		sort.Ints(days)
		day := days[(len(days)-1)/2]
		src, dst := topKey(from), topKey(to)
		for mt := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC); mt.Format("2006-01-02") < until; mt = mt.AddDate(0, 1, 0) {
			m := mt.Format("2006-01")
			amt := b.MonthlyShare(b.AmountFor(m))
			if m == thisM {
				amt -= max(0, done) // money taken back out doesn't make the line send twice
			}
			if amt <= 0 {
				continue
			}
			dim := time.Date(mt.Year(), mt.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
			date := time.Date(mt.Year(), mt.Month(), min(day, dim), 0, 0, 0, 0, time.UTC).Format("2006-01-02")
			if date <= today {
				// Its day has passed and it hasn't gone: it still goes, tomorrow.
				date = now.AddDate(0, 0, 1).Format("2006-01-02")
			}
			if date >= until {
				continue
			}
			out = append(out, savingEvent{Date: date, Label: b.Name, From: src, To: dst, Amount: amt})
		}
	}
	return out
}

// topKey is the key with the largest value (ties: the first by name).
func topKey(m map[string]money.Cents) string {
	best := ""
	for k, v := range m {
		if best == "" || v > m[best] || (v == m[best] && k < best) {
			best = k
		}
	}
	return best
}
