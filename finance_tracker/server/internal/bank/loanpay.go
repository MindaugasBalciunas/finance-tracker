package bank

import (
	"database/sql"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"ft/internal/ledger"
	"ft/internal/merchant"
	"ft/internal/money"
	"ft/internal/wealth"
)

// A loan instalment arrives as two debits on the payment day, interest and
// principal, and SEB's PSD2 rows name only "SEB": no "palūkanos" or
// "paskolos grąžinimas" for the classifier to read. Both were left guessed,
// and history (Seb → mortgage interest) filed both as interest, so from Oct
// 2026 the principal was moved to the mortgage by hand each month. The two
// legs add up to the instalment (17 Dec: €499.80 + €861.86 = €1,361.66), so
// the pair is found by that, and the leg nearer to a month's interest on
// what is owed (balance × rate × 30/360) is the interest.

// loanTerms is what pairing needs to know of one loan.
type loanTerms struct {
	id       string
	names    []string  // folded lender and institution
	payments []float64 // what an instalment may sum to, €
	rate     float64   // % a year
	owed     float64   // latest balance, € owed
}

// loanPayTolerance: the two legs must sum to an instalment within this
// share, so a fee on the same day never pairs with the interest.
const loanPayTolerance = 0.02

// loanLegShare: failing a sum, the day's only two lender debits still pair
// when each is at least this share of the instalment — a fee never is.
const loanLegShare = 0.1

func loadLoanTerms(tx *sql.Tx, now time.Time) []loanTerms {
	rows, err := tx.Query(`SELECT a.id, a.institution, a.details,
		COALESCE((SELECT b.value FROM balances b WHERE b.account_id=a.id ORDER BY b.date DESC LIMIT 1), 0)
		FROM accounts a WHERE a.kind='loan' AND a.archived=0`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []loanTerms
	for rows.Next() {
		var id, inst, raw string
		var bal int64
		if rows.Scan(&id, &inst, &raw, &bal) != nil {
			continue
		}
		var d ledger.LoanDetails
		json.Unmarshal([]byte(raw), &d)
		l := loanTerms{id: id, rate: d.BaseRate + d.Margin, owed: -money.Cents(bal).Float()}
		for _, n := range []string{d.Lender, inst} {
			if n = merchant.Fold(strings.TrimSpace(n)); n != "" {
				l.names = append(l.names, n)
			}
		}
		// The saved payment goes stale at a rate reset (17 Feb 2027 makes
		// March €1,416.58, not €1,361.66) until the owner updates it, so the
		// annuity at today's rate and at the expected reset rate count too.
		if d.MonthlyPayment > 0 {
			l.payments = append(l.payments, d.MonthlyPayment)
		}
		if end, err := time.Parse("2006-01-02", d.EndDate); err == nil && l.owed > 0 {
			if n := (end.Year()-now.Year())*12 + int(end.Month()-now.Month()) + 1; n > 0 {
				l.payments = append(l.payments, wealth.Annuity(l.owed, l.rate, n))
				if d.ForecastBaseRate > 0 {
					l.payments = append(l.payments, wealth.Annuity(l.owed, d.ForecastBaseRate+d.Margin, n))
				}
			}
		}
		// Without a rate, interest can't be told from principal: leave it.
		if l.rate > 0 && l.owed > 0 && len(l.names) > 0 && len(l.payments) > 0 {
			out = append(out, l)
		}
	}
	return out
}

// splitLoanPayments files each lender's same-day pair of debits that adds up
// to an instalment as principal (a transfer.debt into the loan) and
// interest. Booked and reserved rows pair only among themselves. Rows the
// classifier read as something else (own transfers, needs review), incoming
// money and rows already sent to an account are left alone.
func splitLoanPayments(tx *sql.Tx, props []Proposal, now time.Time) {
	used := map[int]bool{}
	for _, l := range loadLoanTerms(tx, now) {
		type key struct {
			date    string
			pending bool
		}
		groups := map[key][]int{}
		for i := range props {
			p := &props[i]
			if used[i] || p.Direction != "out" || (p.Verdict != "new" && p.Verdict != "pending") || p.ToAccountID != "" ||
				(p.Kind == "transfer" && p.Category != "transfer.debt") {
				continue
			}
			text := merchant.Fold(p.RawPayee + " " + p.RawDetails + " " + p.Merchant + " " + p.Note)
			for _, n := range l.names {
				if ledger.NamesWord(text, n) {
					k := key{p.Date, p.Pending}
					groups[k] = append(groups[k], i)
					break
				}
			}
		}
		maxPay := 0.0
		for _, pay := range l.payments {
			maxPay = math.Max(maxPay, pay)
		}
		for _, idx := range groups {
			sort.Ints(idx)
			for {
				a, b, gap := -1, -1, math.MaxFloat64
				var free []int
				for _, i := range idx {
					if !used[i] {
						free = append(free, i)
					}
				}
				for x := 0; x < len(free); x++ {
					for y := x + 1; y < len(free); y++ {
						sum := props[free[x]].Amount.Float() + props[free[y]].Amount.Float()
						for _, pay := range l.payments {
							if g := math.Abs(sum-pay) / pay; g < gap {
								a, b, gap = free[x], free[y], g
							}
						}
					}
				}
				if gap > loanPayTolerance {
					a = -1
					if len(free) == 2 && props[free[0]].Amount.Float() >= maxPay*loanLegShare && props[free[1]].Amount.Float() >= maxPay*loanLegShare {
						a, b = free[0], free[1]
					}
				}
				if a < 0 {
					break
				}
				used[a], used[b] = true, true
				est := l.owed * l.rate / 100 * 30 / 360
				interest, principal := &props[a], &props[b]
				if math.Abs(principal.Amount.Float()-est) < math.Abs(interest.Amount.Float()-est) {
					interest, principal = principal, interest
				}
				interest.Kind, interest.Category, interest.ToAccountID, interest.Guessed = "expense", "housing.mortgage_interest", "", false
				principal.Kind, principal.Category, principal.ToAccountID, principal.Guessed = "transfer", "transfer.debt", l.id, false
			}
		}
	}
}
