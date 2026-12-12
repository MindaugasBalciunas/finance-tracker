// Package wealth answers "what do I own and owe": balances, net worth over
// time, investments and loans.
package wealth

import (
	"database/sql"
	"errors"
	"sort"
	"time"

	"ft/internal/db"
	"ft/internal/ledger"
	"ft/internal/money"
)

// Point is one account value on one day.
type Point struct {
	AccountID string       `json:"account_id"`
	Date      string       `json:"date"`
	Value     money.Cents  `json:"value"`
	Quantity  *float64     `json:"quantity,omitempty"`
	Price     *money.Cents `json:"price,omitempty"`
	Source    string       `json:"source"`
	// At is when the value was recorded (RFC3339), set only when that was
	// on the day itself — an import made later has no meaningful time.
	At string `json:"at,omitempty"`
}

// Book is every balance point, indexed for carry-forward lookups.
type Book struct {
	Accounts map[string]ledger.Account
	series   map[string][]Point // per account, ascending by date
}

// LoadBook reads every account and balance.
func LoadBook(d *sql.DB) (*Book, error) {
	accts, err := ledger.ListAccounts(d)
	if err != nil {
		return nil, err
	}
	b := &Book{Accounts: map[string]ledger.Account{}, series: map[string][]Point{}}
	for _, a := range accts {
		b.Accounts[a.ID] = a
	}
	rows, err := d.Query(`SELECT account_id,date,value,quantity,price,source,updated_at FROM balances ORDER BY account_id, date`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Point
		var q sql.NullFloat64
		var pr sql.NullInt64
		var upd string
		if err := rows.Scan(&p.AccountID, &p.Date, &p.Value, &q, &pr, &p.Source, &upd); err != nil {
			return nil, err
		}
		if p.Source != "import" && p.Source != "computed" {
			if t, err := time.Parse(time.RFC3339, upd); err == nil && t.Local().Format("2006-01-02") == p.Date {
				p.At = upd
			}
		}
		if q.Valid {
			v := q.Float64
			p.Quantity = &v
		}
		if pr.Valid {
			v := money.Cents(pr.Int64)
			p.Price = &v
		}
		b.series[p.AccountID] = append(b.series[p.AccountID], p)
	}
	return b, rows.Err()
}

// At returns an account's latest point on or before date.
func (b *Book) At(account, date string) (Point, bool) {
	s := b.series[account]
	i := sort.Search(len(s), func(i int) bool { return s[i].Date > date })
	if i == 0 {
		return Point{}, false
	}
	return s[i-1], true
}

// lastReadingAt is the date of the account's latest non-market point on or
// before date ("" when none).
func (b *Book) lastReadingAt(account, date string) string {
	s := b.series[account]
	for i := len(s) - 1; i >= 0; i-- {
		if s[i].Date <= date && s[i].Source != "market" {
			return s[i].Date
		}
	}
	return ""
}

// Series returns all points of one account.
func (b *Book) Series(account string) []Point { return b.series[account] }

// FirstDate is the earliest balance on record.
func (b *Book) FirstDate() string {
	first := ""
	for _, s := range b.series {
		if len(s) > 0 && (first == "" || s[0].Date < first) {
			first = s[0].Date
		}
	}
	return first
}

// Snapshot is net worth on one day.
type Snapshot struct {
	Date      string                 `json:"date"`
	NetWorth  money.Cents            `json:"net_worth"`
	Liquid    money.Cents            `json:"liquid"` // liquid accounts only (cash, brokers, pensions, crypto)
	Assets    money.Cents            `json:"assets"`
	Debt      money.Cents            `json:"debt"` // positive number
	ByGroup   map[string]money.Cents `json:"by_group"`
	ByAccount map[string]money.Cents `json:"by_account,omitempty"`
	Stale     map[string]string      `json:"stale,omitempty"` // account → date of its last value, when older than 45 days
}

// SnapshotAt computes net worth on a date, carrying each account's latest
// value forward. Archived accounts count only up to their last value.
func (b *Book) SnapshotAt(date string, withAccounts bool) Snapshot {
	s := Snapshot{Date: date, ByGroup: map[string]money.Cents{}}
	if withAccounts {
		s.ByAccount = map[string]money.Cents{}
	}
	d, _ := time.Parse("2006-01-02", date)
	for id, a := range b.Accounts {
		p, ok := b.At(id, date)
		if !ok {
			continue
		}
		v := p.Value
		s.NetWorth += v
		s.ByGroup[a.Group] += v
		if v < 0 {
			s.Debt -= v
		} else {
			s.Assets += v
		}
		if a.Liquid && v > 0 {
			s.Liquid += v
		}
		if withAccounts {
			s.ByAccount[id] = v
			if !a.Archived && a.Kind != "property" && a.Kind != "vehicle" && v != 0 {
				// A broker account carried forward by prices is as old as its
				// last real reading: the estimate doesn't refresh it.
				read := p.Date
				if p.Source == "market" && a.Kind == "brokerage" {
					read = b.lastReadingAt(id, date)
				}
				if pd, err := time.Parse("2006-01-02", read); err == nil && d.Sub(pd) > 45*24*time.Hour {
					if s.Stale == nil {
						s.Stale = map[string]string{}
					}
					s.Stale[id] = read
				}
			}
		}
	}
	return s
}

// History samples net worth at month ends (and today) from..to.
func (b *Book) History(from, to string, step string) []Snapshot {
	if from == "" {
		from = b.FirstDate()
	}
	if to == "" {
		to = time.Now().Format("2006-01-02")
	}
	start, err1 := time.Parse("2006-01-02", from)
	end, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil || start.After(end) {
		return nil
	}
	var out []Snapshot
	switch step {
	case "day":
		for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
			out = append(out, b.SnapshotAt(d.Format("2006-01-02"), false))
		}
	case "week":
		for d := start; !d.After(end); d = d.AddDate(0, 0, 7) {
			out = append(out, b.SnapshotAt(d.Format("2006-01-02"), false))
		}
		// Always end on the last day, so a balance updated today shows up.
		if last := end.Format("2006-01-02"); len(out) > 0 && out[len(out)-1].Date != last {
			out = append(out, b.SnapshotAt(last, false))
		}
	default: // month ends
		cur := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
		for !cur.After(end) {
			me := cur.AddDate(0, 1, -1)
			if me.After(end) {
				me = end
			}
			out = append(out, b.SnapshotAt(me.Format("2006-01-02"), false))
			cur = cur.AddDate(0, 1, 0)
		}
	}
	return out
}

// SetBalance records an account value for a day (upsert).
func SetBalance(e interface {
	Exec(string, ...any) (sql.Result, error)
}, account, date string, value money.Cents, qty *float64, price *money.Cents, source string) error {
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return errors.New("invalid date")
	}
	if source == "" {
		source = "manual"
	}
	var q, p any
	if qty != nil {
		q = *qty
	}
	if price != nil {
		p = int64(*price)
	}
	_, err := e.Exec(`INSERT INTO balances(account_id,date,value,quantity,price,source,updated_at) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(account_id,date) DO UPDATE SET value=excluded.value, quantity=excluded.quantity, price=excluded.price,
		source=excluded.source, updated_at=excluded.updated_at`, account, date, int64(value), q, p, source, db.Now())
	if err != nil || date != time.Now().Format("2006-01-02") {
		return err
	}
	// Today's value: keep the reading with its time, unless it repeats the
	// last one logged today (a sync every half hour adds nothing new).
	_, err = e.Exec(`INSERT INTO balance_log(account_id,date,at,value,quantity,price,source)
		SELECT ?,?,?,?,?,?,? WHERE NOT EXISTS (
			SELECT 1 FROM (SELECT value, source FROM balance_log WHERE account_id=? AND date=? ORDER BY id DESC LIMIT 1) WHERE value=? AND source=?)`,
		account, date, db.Now(), int64(value), q, p, source, account, date, int64(value), source)
	return err
}

// Reading is one logged value of an account at a moment of the day.
type Reading struct {
	AccountID string      `json:"account_id"`
	At        string      `json:"at"`
	Value     money.Cents `json:"value"`
	Source    string      `json:"source"`
}

// Readings returns the intraday trail for the days from..to (inclusive),
// by day, oldest reading first.
func Readings(d *sql.DB, from, to string) (map[string][]Reading, error) {
	rows, err := d.Query(`SELECT date, account_id, at, value, source FROM balance_log WHERE date>=? AND date<=? ORDER BY date, at, id`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Reading{}
	for rows.Next() {
		var day string
		var r Reading
		if err := rows.Scan(&day, &r.AccountID, &r.At, &r.Value, &r.Source); err != nil {
			return nil, err
		}
		out[day] = append(out[day], r)
	}
	return out, rows.Err()
}

// DeleteBalance removes one point.
func DeleteBalance(e interface {
	Exec(string, ...any) (sql.Result, error)
}, account, date string) error {
	if _, err := e.Exec(`DELETE FROM balances WHERE account_id=? AND date=?`, account, date); err != nil {
		return err
	}
	_, err := e.Exec(`DELETE FROM balance_log WHERE account_id=? AND date=?`, account, date)
	return err
}

// ClosedSource marks the €0 written when an account is hidden.
const ClosedSource = "closed"

// CloseAccount records €0 for today when the account still holds (or owes)
// something, so a hidden account stops counting from today on.
func CloseAccount(d *sql.DB, account string, now time.Time) error {
	var v int64
	if d.QueryRow(`SELECT value FROM balances WHERE account_id=? AND date<=? ORDER BY date DESC LIMIT 1`, account, now.Format("2006-01-02")).Scan(&v) != nil || v == 0 {
		return nil
	}
	return SetBalance(d, account, now.Format("2006-01-02"), 0, nil, nil, ClosedSource)
}

// ReopenAccount removes the closing €0 written by CloseAccount, if it is
// still the account's latest value.
func ReopenAccount(d *sql.DB, account string) error {
	var date, src string
	if d.QueryRow(`SELECT date, source FROM balances WHERE account_id=? ORDER BY date DESC LIMIT 1`, account).Scan(&date, &src) != nil || src != ClosedSource {
		return nil
	}
	return DeleteBalance(d, account, date)
}

// ApplyDelta moves an account's balance for a manual transaction, as v1 did:
// a transaction dated on or after the latest recorded value shifts it (a
// new point on the transaction's date); one dated earlier is already
// inside that recorded value and changes nothing. Bank-synced accounts are
// left alone — the bank's own balance is the truth there. Returns whether
// the balance moved.
func ApplyDelta(d interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}, account, date string, delta money.Cents) (bool, error) {
	if account == "" || delta == 0 {
		return false, nil
	}
	var synced int
	d.QueryRow(`SELECT COUNT(*) FROM bank_accounts WHERE account_id=? AND uid != ''`, account).Scan(&synced)
	if synced > 0 {
		return false, nil
	}
	var kind string
	if d.QueryRow(`SELECT kind FROM accounts WHERE id=?`, account).Scan(&kind) != nil {
		return false, nil
	}
	switch kind {
	case "property", "vehicle", "crypto":
		return false, nil
	}
	// The latest real reading decides: a market value (a broker account
	// carried forward by prices each sync) is an estimate, and a transfer
	// dated before it must still move the account.
	lastDate := lastReading(d, account)
	if lastDate == "" {
		return false, nil // never recorded: nothing to move
	}
	if date < lastDate {
		return false, nil
	}
	// From the value on that day, its price moves so far included; market
	// values after it didn't know of this move: the next sync prices again
	// from here.
	var base int64
	d.QueryRow(`SELECT value FROM balances WHERE account_id=? AND date<=? ORDER BY date DESC LIMIT 1`, account, date).Scan(&base)
	if _, err := d.Exec(`DELETE FROM balances WHERE account_id=? AND date>? AND source='market'`, account, date); err != nil {
		return false, err
	}
	return true, SetBalance(d, account, date, money.Cents(base)+delta, nil, nil, "manual")
}

// lastReading is the date of an account's latest value that isn't a market
// estimate ("" when it has none).
func lastReading(d interface {
	QueryRow(string, ...any) *sql.Row
}, account string) string {
	var date string
	d.QueryRow(`SELECT date FROM balances WHERE account_id=? AND source!='market' ORDER BY date DESC LIMIT 1`, account).Scan(&date)
	return date
}

// TxDeltas lists the balance moves a transaction implies.
func TxDeltas(kind, account, to string, amount money.Cents) map[string]money.Cents {
	out := map[string]money.Cents{}
	switch kind {
	case "expense":
		out[account] -= amount
	case "income":
		out[account] += amount
	case "transfer":
		out[account] -= amount
		out[to] += amount
	}
	delete(out, "")
	return out
}

// MoveForTx applies (sign=1) or reverses (sign=-1) a transaction's effect on
// account balances and lists the accounts that moved.
func MoveForTx(d interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}, t ledger.Tx, sign money.Cents) ([]string, error) {
	var moved []string
	for acct, delta := range balanceMoves(t) {
		ok, err := ApplyDelta(d, acct, t.Date, delta*sign)
		if err != nil {
			return nil, err
		}
		if ok {
			moved = append(moved, acct)
		}
	}
	return moved, nil
}

// balanceMoves is what a transaction does to balances. Hand-entered rows
// move both sides; a bank row only matters when it is a transfer touching
// an account the bank doesn't sync (ApplyDelta never touches synced ones —
// the bank states their balance on every sync). That holds while it is
// still reserved too: a Revolut top-up or a loan instalment the bank lists
// as pending has already left, and waiting for the booking left Revolut
// and the mortgage unchanged for good, since settling never moved them.
// Imports and split parts never move balances: a split carves the parent,
// whose own amount plus its parts is what left the account.
func balanceMoves(t ledger.Tx) map[string]money.Cents {
	if t.Source == "import" || t.SplitOf != 0 || (t.Source == "bank" && t.Kind != "transfer") {
		return nil
	}
	return TxDeltas(t.Kind, t.AccountID, t.ToAccountID, t.Amount)
}

// MoveForEdit moves balances for a transaction edited from cur to next.
// Reversing cur and applying next one after the other went wrong when the
// date moved earlier: creating cur had written a balance point on its date,
// so next — now dated before that point — counted as already inside it and
// the expense vanished from the balance. So, per account: cur is reversed;
// a point it leaves holding the same value as the one before is only cur's
// echo and goes; then next applies by the usual rule. When a real recorded
// value still sits after next's date, next's effect lands on cur's point.
func MoveForEdit(d interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}, cur, next ledger.Tx) error {
	was, now := balanceMoves(cur), balanceMoves(next)
	accts := map[string]bool{}
	for a := range was {
		accts[a] = true
	}
	for a := range now {
		accts[a] = true
	}
	for acct := range accts {
		latest := lastReading(d, acct)
		// curIn: the reversal really moved this account. ApplyDelta leaves
		// valued (crypto, property), bank-synced and unrecorded accounts
		// alone, and their points — an unchanged valuation the owner
		// re-confirmed — must never be taken for cur's echo.
		curIn := false
		if was[acct] != 0 && latest != "" && cur.Date >= latest {
			ok, err := ApplyDelta(d, acct, cur.Date, -was[acct])
			if err != nil {
				return err
			}
			curIn = ok
		}
		if curIn {
			if _, err := d.Exec(`DELETE FROM balances WHERE account_id=? AND date=? AND source='manual'
				AND value = (SELECT p.value FROM balances p WHERE p.account_id=? AND p.date<? ORDER BY p.date DESC LIMIT 1)`, acct, cur.Date, acct, cur.Date); err != nil {
				return err
			}
		}
		if now[acct] == 0 {
			continue
		}
		date := next.Date
		if curIn {
			last := lastReading(d, acct)
			if date < last && last == cur.Date {
				date = cur.Date
			}
		}
		if _, err := ApplyDelta(d, acct, date, now[acct]); err != nil {
			return err
		}
	}
	return nil
}

// HoldsMoveSince is when bank reservations began moving balances (v2.85.0).
// One added before it moved nothing, and the owner set those balances by
// hand, so deleting, editing or releasing it must not take anything back.
var HoldsMoveSince = "2026-11-21T00:00:00Z"

// OldHold reports a reservation from before HoldsMoveSince.
func OldHold(t ledger.Tx) bool {
	return t.Source == "bank" && t.Pending && t.CreatedAt != "" && t.CreatedAt < HoldsMoveSince
}

// applyLatest moves an account on date, or on its latest recorded day when
// that is later: a correction to money already counted (a release, a
// booking for a different amount) must not vanish because the owner
// recorded the account since — ApplyDelta skips any date before that.
func applyLatest(d interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}, account, date string, delta money.Cents) error {
	last := lastReading(d, account)
	if last > date {
		date = last
	}
	_, err := ApplyDelta(d, account, date, delta)
	return err
}

// MoveForSettle moves balances for a reservation the bank booked, from cur
// (pending) to next (booked): only by what the booking changed. The
// reservation already moved them when it arrived; one from before that
// rule moved nothing, and the owner set those balances by hand, so an
// unchanged amount changes nothing either way.
func MoveForSettle(d interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}, cur, next ledger.Tx) error {
	diff := map[string]money.Cents{}
	for a, v := range balanceMoves(next) {
		diff[a] += v
	}
	for a, v := range balanceMoves(cur) {
		diff[a] -= v
	}
	for acct, delta := range diff {
		if err := applyLatest(d, acct, next.Date, delta); err != nil {
			return err
		}
	}
	return nil
}

// MoveForRelease gives back what a reservation the bank released had moved.
func MoveForRelease(d interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}, t ledger.Tx) error {
	if OldHold(t) {
		return nil
	}
	for acct, delta := range balanceMoves(t) {
		if err := applyLatest(d, acct, t.Date, -delta); err != nil {
			return err
		}
	}
	return nil
}

// Move is one account's change across a window.
type Move struct {
	AccountID string      `json:"account_id"`
	Name      string      `json:"name"`
	Group     string      `json:"group"`
	Start     money.Cents `json:"start"`
	End       money.Cents `json:"end"`
	Change    money.Cents `json:"change"`
}

// Movement lists which accounts drove net worth between two dates, largest
// change first.
func (b *Book) Movement(from, to string) []Move {
	s, e := b.SnapshotAt(from, true), b.SnapshotAt(to, true)
	var out []Move
	for id, a := range b.Accounts {
		st, en := s.ByAccount[id], e.ByAccount[id]
		if st == 0 && en == 0 {
			continue
		}
		out = append(out, Move{AccountID: id, Name: a.Name, Group: a.Group, Start: st, End: en, Change: en - st})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Change.Abs() > out[j].Change.Abs() })
	return out
}

// TableCell is one account on one snapshot date: the value in force, and
// whether it was recorded that day (with its source) or carried forward.
type TableCell struct {
	Value    money.Cents `json:"value"`
	Recorded bool        `json:"recorded,omitempty"`
	Source   string      `json:"source,omitempty"`
	At       string      `json:"at,omitempty"`
}

type TableRow struct {
	Date     string               `json:"date"`
	Cells    map[string]TableCell `json:"cells"`
	Readings []Reading            `json:"readings,omitempty"` // every reading that day, with times`
	NetWorth money.Cents          `json:"net_worth"`
	Liquid   money.Cents          `json:"liquid"`
}

// BalanceTable pages through every date any balance was recorded, newest first.
type BalanceTable struct {
	Accounts []string   `json:"accounts"` // accounts with any recorded value
	Rows     []TableRow `json:"rows"`
	Page     int        `json:"page"`
	Pages    int        `json:"pages"`
	Dates    int        `json:"dates"`
	Size     int        `json:"size"`
}

// Table returns page (1-based) of size snapshot dates across all accounts.
func (b *Book) Table(page, size int) BalanceTable {
	if size <= 0 || size > 500 {
		size = 50
	}
	recorded := map[string]map[string]Point{} // account → date → point
	dateSet := map[string]bool{}
	accounts := []string{} // empty, not null: History reads it before any balance is recorded
	for id, s := range b.series {
		if len(s) == 0 {
			continue
		}
		accounts = append(accounts, id)
		m := make(map[string]Point, len(s))
		for _, p := range s {
			m[p.Date] = p
			dateSet[p.Date] = true
		}
		recorded[id] = m
	}
	sort.Strings(accounts)
	dates := make([]string, 0, len(dateSet))
	for d := range dateSet {
		dates = append(dates, d)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	t := BalanceTable{Accounts: accounts, Rows: []TableRow{}, Dates: len(dates), Size: size}
	t.Pages = (len(dates) + size - 1) / size
	if t.Pages == 0 {
		t.Pages = 1
	}
	if page < 1 {
		page = 1
	}
	if page > t.Pages {
		page = t.Pages
	}
	t.Page = page
	lo := (page - 1) * size
	hi := lo + size
	if hi > len(dates) {
		hi = len(dates)
	}
	for _, d := range dates[lo:hi] {
		snap := b.SnapshotAt(d, true)
		row := TableRow{Date: d, Cells: map[string]TableCell{}, NetWorth: snap.NetWorth, Liquid: snap.Liquid}
		for _, id := range accounts {
			c := TableCell{Value: snap.ByAccount[id]}
			if p, ok := recorded[id][d]; ok {
				c.Recorded, c.Source, c.Value, c.At = true, p.Source, p.Value, p.At
			}
			if c.Value != 0 || c.Recorded {
				row.Cells[id] = c
			}
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}
