package wealth

import (
	"database/sql"
	"encoding/json"
	"math"
	"time"

	"ft/internal/db"

	"ft/internal/ledger"
	"ft/internal/money"
)

// LoanView is a loan's position: balance, rate, what is left to pay and how
// the next payment splits. Interest is computed on the current balance at
// the contracted rate (base + margin).
type LoanView struct {
	AccountID       string             `json:"account_id"`
	Name            string             `json:"name"`
	Details         ledger.LoanDetails `json:"details"`
	Balance         money.Cents        `json:"balance"` // positive amount owed
	BalanceDate     string             `json:"balance_date"`
	Rate            float64            `json:"rate"` // % p.a.
	MonthsLeft      int                `json:"months_left"`
	NextInterest    money.Cents        `json:"next_interest"`
	NextPrincipal   money.Cents        `json:"next_principal"`
	NextDate        string             `json:"next_date,omitempty"` // when the next payment is debited (payment day, weekend → Monday)
	TotalInterest   money.Cents        `json:"total_interest_left"`
	PayoffDate      string             `json:"payoff_date"`
	AssetValue      money.Cents        `json:"asset_value,omitempty"`
	Equity          money.Cents        `json:"equity,omitempty"`
	LTV             float64            `json:"ltv,omitempty"`
	DaysToReset     int                `json:"days_to_reset,omitempty"`
	Schedule        []SchedulePoint    `json:"schedule"`
	PaidPrincipal12 money.Cents        `json:"paid_principal_12m"`
	StartPrincipal  money.Cents        `json:"start_principal,omitempty"`
	Repaid          money.Cents        `json:"repaid,omitempty"` // original principal − owed now
	RepaidPct       float64            `json:"repaid_pct,omitempty"`
	// Where the equity came from: own money at purchase, principal repaid,
	// and the asset's change in value since purchase (sums to Equity).
	PurchasePrice  money.Cents `json:"purchase_price,omitempty"`
	DownPayment    money.Cents `json:"down_payment,omitempty"`
	Appreciation   money.Cents `json:"appreciation,omitempty"`
	PaidInterest12 money.Cents `json:"paid_interest_12m"`
}

type SchedulePoint struct {
	Month     string      `json:"month"`
	Balance   money.Cents `json:"balance"`
	Interest  money.Cents `json:"interest"`
	Principal money.Cents `json:"principal"`
}

// Loans builds a view of every loan account.
func Loans(book *Book, txs []ledger.Tx, now time.Time) []LoanView {
	var out []LoanView
	today := now.Format("2006-01-02")
	yearAgo := now.AddDate(-1, 0, 0).Format("2006-01-02")
	for id, a := range book.Accounts {
		if a.Kind != "loan" || a.Archived {
			continue
		}
		var d ledger.LoanDetails
		json.Unmarshal(a.Details, &d)
		p, ok := book.At(id, today)
		if !ok {
			continue
		}
		v := LoanView{AccountID: id, Name: a.Name, Details: d, Balance: -p.Value, BalanceDate: p.Date, Rate: d.BaseRate + d.Margin}
		if d.StartPrincipal > 0 {
			v.StartPrincipal = money.FromFloat(d.StartPrincipal)
			v.Repaid = v.StartPrincipal - v.Balance
			v.RepaidPct = math.Round(v.Repaid.Float()/d.StartPrincipal*1000) / 1000
		}
		if d.AssetID != "" {
			if ap, ok := book.At(d.AssetID, today); ok {
				v.AssetValue = ap.Value
				v.Equity = ap.Value - v.Balance
				if asset, ok := book.Accounts[d.AssetID]; ok {
					var ad struct {
						PurchasePrice float64 `json:"purchase_price"`
					}
					json.Unmarshal(asset.Details, &ad)
					if ad.PurchasePrice > 0 {
						v.PurchasePrice = money.FromFloat(ad.PurchasePrice)
						v.Appreciation = ap.Value - v.PurchasePrice
						if d.StartPrincipal > 0 {
							v.DownPayment = v.PurchasePrice - money.FromFloat(d.StartPrincipal)
						}
					}
				}
				if ap.Value > 0 {
					v.LTV = math.Round(v.Balance.Float()/ap.Value.Float()*1000) / 1000
				}
			}
		}
		if d.RateResetDate != "" {
			if t, err := time.Parse("2006-01-02", d.RateResetDate); err == nil {
				v.DaysToReset = int(t.Sub(now).Hours() / 24)
			}
		}
		for _, t := range txs {
			if t.Date <= yearAgo {
				continue
			}
			if t.Kind == "transfer" && t.ToAccountID == id {
				v.PaidPrincipal12 += t.Amount
			}
			if t.Category == "housing.mortgage_interest" {
				v.PaidInterest12 += t.Amount
			}
		}
		// Forward schedule at today's rate, one row per payment from the
		// next one. Its month is the next due date's when the loan has a
		// payment day (paid this month already → next month), else this
		// month. Rows and the payoff carry the month the payment is made in:
		// counting from this month and labelling after it put December's
		// payment under January and the payoff a month past the contract's
		// end (Aug 2052 for a loan ending 17 Jul 2052).
		r := v.Rate / 100 / 12
		bal := v.Balance.Float()
		first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		if d.PaymentDay > 0 {
			_, next := loanPeriod(txs, id, d.PaymentDay, now)
			first = time.Date(next.Year(), next.Month(), 1, 0, 0, 0, 0, time.UTC)
		}
		pay := d.MonthlyPayment
		if pay <= 0 && d.EndDate != "" {
			// No contract payment: the annuity that ends on the end date's
			// month, counting payments from the first one.
			if end, err := time.Parse("2006-01-02", d.EndDate); err == nil {
				n := (end.Year()-first.Year())*12 + int(end.Month()-first.Month()) + 1
				if r > 0 && n > 0 {
					pay = bal * r / (1 - math.Pow(1+r, -float64(n)))
				}
			}
		}
		var totalInt float64
		for m := 0; bal > 0.005 && m < 600 && pay > 0; m++ {
			interest := bal * r
			principal := math.Min(pay-interest, bal)
			if principal <= 0 {
				break // payment does not cover interest
			}
			if m == 0 {
				v.NextInterest, v.NextPrincipal = money.FromFloat(interest), money.FromFloat(principal)
			}
			bal -= principal
			totalInt += interest
			if m%12 == 0 || bal <= 0.005 {
				v.Schedule = append(v.Schedule, SchedulePoint{Month: first.AddDate(0, m, 0).Format("2006-01"), Balance: money.FromFloat(bal),
					Interest: money.FromFloat(interest), Principal: money.FromFloat(principal)})
			}
			v.MonthsLeft = m + 1
		}
		// The bank counts the next payment's interest on the actual days
		// since the last one, over 360 (actual/360), and a due day on a
		// weekend moves to the Monday: 17 Oct 2026 was a Saturday, so October
		// was paid on the 19th over 32 days (€922.71) and November over 29
		// (€834.80). A twelfth of the yearly rate is right only for 30 days.
		// SEB's convention, assumed for any loan with a payment day; bank
		// holidays aren't known, and the yearly schedule stays at a twelfth.
		if d.PaymentDay > 0 && pay > 0 {
			prev, next := loanPeriod(txs, id, d.PaymentDay, now)
			days := next.Sub(prev).Hours() / 24
			interest := v.Balance.Float() * v.Rate / 100 * days / 360
			if principal := math.Min(pay-interest, v.Balance.Float()); principal > 0 {
				v.NextInterest, v.NextPrincipal, v.NextDate = money.FromFloat(interest), money.FromFloat(principal), next.Format("2006-01-02")
			}
		}
		v.TotalInterest = money.FromFloat(totalInt)
		if v.MonthsLeft > 0 {
			v.PayoffDate = first.AddDate(0, v.MonthsLeft-1, 0).Format("2006-01")
		}
		out = append(out, v)
	}
	return out
}

// RebuildLoanHistory re-draws a loan's reconstructed ('computed') monthly
// balances so they run exactly from the original principal on the start date
// to the first real balance (bank, manual or imported) after it. Months where
// the bank split out principal use it exactly; the other months are estimated
// from the annuity and scaled so both ends match. Real balances are never
// touched. Returns the number of months written (0 when there is nothing to
// anchor on).
func RebuildLoanHistory(d *sql.DB, loanID string) (int, error) {
	var kind, raw string
	if err := d.QueryRow(`SELECT kind, details FROM accounts WHERE id=?`, loanID).Scan(&kind, &raw); err != nil || kind != "loan" {
		return 0, err
	}
	var det ledger.LoanDetails
	json.Unmarshal([]byte(raw), &det)
	start, err := time.Parse("2006-01-02", det.StartDate)
	if err != nil || det.StartPrincipal <= 0 {
		return 0, nil
	}
	// The first real balance after the start is the anchor.
	var anchorDate string
	var anchorVal int64
	err = d.QueryRow(`SELECT date, value FROM balances WHERE account_id=? AND source<>'computed' AND date>? ORDER BY date LIMIT 1`, loanID, det.StartDate).Scan(&anchorDate, &anchorVal)
	if err != nil {
		return 0, nil
	}
	anchor, _ := time.Parse("2006-01-02", anchorDate)
	owedAtAnchor := -money.Cents(anchorVal).Float()
	day := det.PaymentDay
	if day < 1 || day > 28 {
		day = start.Day()
		if day > 28 {
			day = 28
		}
	}
	// Months with a payment: the month after the start through the anchor's month.
	var months []string
	for m := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0); !m.After(time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, time.UTC)); m = m.AddDate(0, 1, 0) {
		months = append(months, m.Format("2006-01"))
	}
	if len(months) == 0 {
		return 0, nil
	}
	// Recorded principal (transfers into the loan) and combined payments per month.
	known, combined := map[string]float64{}, map[string]float64{}
	rows, err := d.Query(`SELECT substr(date,1,7), kind, COALESCE(to_account_id,''), category, SUM(amount) FROM transactions
		WHERE ((kind='transfer' AND to_account_id=?) OR category='housing.mortgage') AND date>? AND date<=? GROUP BY 1,2,3,4`, loanID, det.StartDate, anchorDate)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var m, k, to, cat string
		var sum int64
		rows.Scan(&m, &k, &to, &cat, &sum)
		if k == "transfer" && to == loanID {
			known[m] += money.Cents(sum).Float()
		} else if cat == "housing.mortgage" {
			combined[m] += money.Cents(sum).Float()
		}
	}
	rows.Close()
	rate := (det.BaseRate + det.Margin) / 100 / 12
	if rate <= 0 {
		rate = 0.04 / 12
	}
	pay := det.MonthlyPayment
	// Estimate principal for months the bank didn't split, walking forward.
	est := map[string]float64{}
	var sumKnown, sumEst float64
	b := det.StartPrincipal
	for _, m := range months {
		if p, ok := known[m]; ok && p > 0 {
			b -= p
			sumKnown += p
			continue
		}
		p := pay
		if c := combined[m]; c > 0 {
			p = c
		}
		pr := math.Max(0, p-b*rate)
		est[m] = pr
		sumEst += pr
		b -= pr
	}
	// Scale the estimates so the path lands exactly on the anchor.
	need := det.StartPrincipal - owedAtAnchor - sumKnown
	scale := 1.0
	switch {
	case sumEst > 0 && need > 0:
		scale = need / sumEst
	case len(est) > 0 && need > 0: // no estimate to scale: spread evenly
		for m := range est {
			est[m] = need / float64(len(est))
		}
	}
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM balances WHERE account_id=? AND source='computed' AND date>=? AND date<?`, loanID, det.StartDate, anchorDate); err != nil {
		return 0, err
	}
	now := db.Now()
	put := func(date string, owed float64) error {
		_, err := tx.Exec(`INSERT INTO balances(account_id,date,value,source,updated_at) VALUES(?,?,?,'computed',?)
			ON CONFLICT(account_id,date) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at WHERE balances.source='computed'`,
			loanID, date, -int64(money.FromFloat(owed)), now)
		return err
	}
	if err := put(det.StartDate, det.StartPrincipal); err != nil {
		return 0, err
	}
	n := 1
	b = det.StartPrincipal
	for _, m := range months[:len(months)-1] { // the anchor month is the real balance itself
		if p, ok := known[m]; ok && p > 0 {
			b -= p
		} else {
			b -= est[m] * scale
		}
		t, _ := time.Parse("2006-01", m)
		if err := put(time.Date(t.Year(), t.Month(), day, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), math.Round(b*100)/100); err != nil {
			return 0, err
		}
		n++
	}
	return n, tx.Commit()
}

// Annuity is the monthly payment that repays bal over n months at ratePct
// a year.
func Annuity(bal, ratePct float64, n int) float64 {
	if n <= 0 {
		return bal
	}
	r := ratePct / 100 / 12
	if r <= 0 {
		return bal / float64(n)
	}
	return bal * r / (1 - math.Pow(1+r, -float64(n)))
}

// PaymentAfterReset is the loan's payment once its base rate resets to
// baseRate (the margin stays): the balance is run forward at today's rate
// and payment through the payments up to the reset date (one on the reset
// day itself is still at the old rate), then repaid by the end date. The new payment counts from the first payment after the
// reset date — a reset on 17 February re-prices the March payment (€1,361.66 → €1,416.58
// at 3.07% + 1.30%). ok is false when the loan has no reset date or no
// terms to compute from.
func PaymentAfterReset(v LoanView, baseRate float64) (from string, pay money.Cents, ok bool) {
	d := v.Details
	reset, err := time.Parse("2006-01-02", d.RateResetDate)
	if err != nil || v.Balance <= 0 || baseRate < 0 {
		return "", 0, false
	}
	bal := v.Balance.Float()
	oldPay := d.MonthlyPayment
	if oldPay <= 0 {
		oldPay = Annuity(bal, v.Rate, v.MonthsLeft)
	}
	day := d.PaymentDay
	if day <= 0 {
		day = 1
	}
	balDate, err := time.Parse("2006-01-02", v.BalanceDate)
	if err != nil {
		return "", 0, false
	}
	r := v.Rate / 100 / 12
	paid := 0
	for m := time.Date(balDate.Year(), balDate.Month(), 1, 0, 0, 0, 0, time.UTC); ; m = m.AddDate(0, 1, 0) {
		payOn := time.Date(m.Year(), m.Month(), min(day, daysIn(m)), 0, 0, 0, 0, time.UTC)
		if payOn.After(reset) {
			break // the reset-day payment is still at the old rate
		}
		if !payOn.After(balDate) {
			continue
		}
		bal -= oldPay - bal*r
		paid++
	}
	// The first payment after the reset date carries the new rate: later
	// the same month when the payment day is after the reset day, else next
	// month (a payment on the reset day itself is still the old one).
	first := time.Date(reset.Year(), reset.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	if min(day, daysIn(reset)) > reset.Day() {
		first = time.Date(reset.Year(), reset.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	n := v.MonthsLeft - paid
	if end, err := time.Parse("2006-01-02", d.EndDate); err == nil {
		n = (end.Year()-first.Year())*12 + int(end.Month()-first.Month()) + 1
	}
	if n <= 0 || bal <= 0 {
		return "", 0, false
	}
	return first.Format("2006-01"), money.FromFloat(Annuity(bal, baseRate+d.Margin, n)), true
}

func daysIn(m time.Time) int {
	return time.Date(m.Year(), m.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// loanDue is the payment day in a month (the month's last day when it is
// shorter), moved to the Monday when it falls on a weekend.
func loanDue(year int, month time.Month, day int) time.Time {
	dim := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	due := time.Date(year, month, min(day, dim), 0, 0, 0, 0, time.UTC)
	switch due.Weekday() {
	case time.Saturday:
		due = due.AddDate(0, 0, 2)
	case time.Sunday:
		due = due.AddDate(0, 0, 1)
	}
	return due
}

// loanPeriod is the interest period of the next payment: from the due date
// before it to the first due date from today on. Counted from due dates,
// not from the last transfer into the loan, so an extra principal payment
// mid-month doesn't stretch or skip a period. When the due date just gone
// shows no payment yet (the bank sync is late), that one is still next.
func loanPeriod(txs []ledger.Tx, loanID string, day int, now time.Time) (prev, next time.Time) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	m := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.UTC)
	for loanDue(m.Year(), m.Month(), day).Before(today) {
		m = m.AddDate(0, 1, 0)
	}
	prev, next = loanDue(m.Year(), m.Month()-1, day), loanDue(m.Year(), m.Month(), day)
	paid := false
	for i := range txs {
		t := &txs[i]
		if t.Kind != "transfer" || t.ToAccountID != loanID {
			continue
		}
		if dt, err := time.Parse("2006-01-02", t.Date); err == nil && !dt.Before(prev.AddDate(0, 0, -5)) && !dt.After(today) {
			paid = true
		}
	}
	if !paid && today.Sub(prev).Hours()/24 <= 10 {
		prev, next = loanDue(m.Year(), m.Month()-2, day), prev
	}
	return prev, next
}
