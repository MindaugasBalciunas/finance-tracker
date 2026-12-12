package plan

import (
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"ft/internal/db"
	"ft/internal/ledger"
	"ft/internal/merchant"
	"ft/internal/money"
)

// A planned item is a one-off expense the owner knows is coming — Kristina's
// Christmas present in December, the car service in October — on the budget
// line that pays for it. On a monthly line it raises that month's limit by
// its amount, so the line's base no longer has to be padded by hand for the
// month (and padded back afterwards). On a fund line it is spent from the
// fund, and the line says what it must add a month to have enough by then.
// A yearly item comes back next year at what it really cost.

type PlannedItem struct {
	ID           int64       `json:"id"`
	LineID       int64       `json:"line_id"`
	Line         string      `json:"line,omitempty"` // the line's name, for reading
	Date         string      `json:"date"`           // YYYY-MM-DD, or YYYY-MM when the day isn't known
	Amount       money.Cents `json:"amount"`
	Label        string      `json:"label"`
	Category     string      `json:"category"`
	Tags         []string    `json:"tags"`
	Merchant     string      `json:"merchant"`
	Recurrence   string      `json:"recurrence"` // none | yearly
	Status       string      `json:"status"`     // planned | matched | skipped
	MatchedTxIDs []int64     `json:"matched_tx_ids"`
	Actual       money.Cents `json:"actual,omitempty"` // what the matched payments came to
}

// Month is the item's month (YYYY-MM).
func (p PlannedItem) Month() string {
	if len(p.Date) >= 7 {
		return p.Date[:7]
	}
	return ""
}

// Counted is what the item puts on its line: the plan until it is paid,
// then what it really cost; nothing once skipped.
func (p PlannedItem) Counted() money.Cents {
	switch p.Status {
	case "skipped":
		return 0
	case "matched":
		return p.Actual
	}
	return p.Amount
}

const plannedCols = `id,line_id,date,amount,label,category,tags,merchant,recurrence,status,matched_tx_ids,actual`

func scanPlanned(s interface{ Scan(...any) error }) (PlannedItem, error) {
	var p PlannedItem
	var tags, ids string
	err := s.Scan(&p.ID, &p.LineID, &p.Date, &p.Amount, &p.Label, &p.Category, &tags, &p.Merchant, &p.Recurrence, &p.Status, &ids, &p.Actual)
	p.Tags = ledger.NormalizeTags(strings.Split(tags, ","))
	if p.Tags == nil {
		p.Tags = []string{}
	}
	p.MatchedTxIDs = []int64{}
	for _, x := range strings.Split(ids, ",") {
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			p.MatchedTxIDs = append(p.MatchedTxIDs, n)
		}
	}
	return p, err
}

// ListPlanned returns every planned item, by date.
func ListPlanned(q interface {
	Query(string, ...any) (*sql.Rows, error)
}) ([]PlannedItem, error) {
	rows, err := q.Query(`SELECT ` + plannedCols + ` FROM planned_items ORDER BY date, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlannedItem{}
	for rows.Next() {
		p, err := scanPlanned(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func GetPlanned(d *sql.DB, id int64) (PlannedItem, error) {
	return scanPlanned(d.QueryRow(`SELECT `+plannedCols+` FROM planned_items WHERE id=?`, id))
}

// SavePlanned creates (ID 0) or updates an item. The status and matches
// are kept from the stored row: they change through Match and Skip.
func SavePlanned(d *sql.DB, p *PlannedItem) error {
	p.Label = strings.TrimSpace(p.Label)
	if p.Label == "" || len(p.Label) > 120 {
		return errors.New("name the planned expense")
	}
	if p.Amount <= 0 {
		return errors.New("the amount must be more than zero")
	}
	if _, err := time.Parse("2006-01-02", p.Date); err != nil {
		if _, err := time.Parse("2006-01", p.Date); err != nil {
			return errors.New("the date is YYYY-MM-DD, or YYYY-MM if the day isn't known")
		}
	}
	var kind string
	var archived bool
	if err := d.QueryRow(`SELECT kind, archived FROM budgets WHERE id=?`, p.LineID).Scan(&kind, &archived); err != nil || archived || kind == "saving" {
		return errors.New("pay it from a spending or fixed line in the plan")
	}
	if y := p.Date[:4]; y < "2000" || y > "2100" {
		return errors.New("the date's year looks wrong")
	}
	if len(p.Merchant) > 120 || len(p.Tags) > 10 || len(p.Category) > 60 {
		return errors.New("keep the shop, tags and category short")
	}
	if p.Category != "" {
		if cats, err := ledger.CategoryMap(d); err == nil {
			if _, ok := cats[p.Category]; !ok {
				return errors.New("unknown category " + p.Category)
			}
		}
	}
	if p.Recurrence == "" {
		p.Recurrence = "none"
	}
	if p.Recurrence != "none" && p.Recurrence != "yearly" {
		return errors.New("it repeats yearly or not at all")
	}
	p.Tags = ledger.NormalizeTags(p.Tags)
	if p.Tags == nil {
		p.Tags = []string{}
	}
	p.Merchant = strings.TrimSpace(p.Merchant)
	now := db.Now()
	tags := strings.Join(p.Tags, ",")
	if p.ID == 0 {
		p.Status, p.MatchedTxIDs, p.Actual = "planned", []int64{}, 0
		res, err := d.Exec(`INSERT INTO planned_items(line_id,date,amount,label,category,tags,merchant,recurrence,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			p.LineID, p.Date, p.Amount, p.Label, p.Category, tags, p.Merchant, p.Recurrence, p.Status, now, now)
		if err != nil {
			return err
		}
		p.ID, _ = res.LastInsertId()
		return nil
	}
	res, err := d.Exec(`UPDATE planned_items SET line_id=?,date=?,amount=?,label=?,category=?,tags=?,merchant=?,recurrence=?,updated_at=? WHERE id=?`,
		p.LineID, p.Date, p.Amount, p.Label, p.Category, tags, p.Merchant, p.Recurrence, now, p.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("no planned expense with that id")
	}
	cur, err := GetPlanned(d, p.ID)
	if err == nil {
		*p = cur
	}
	return err
}

func DeletePlanned(d *sql.DB, id int64) error {
	_, err := d.Exec(`DELETE FROM planned_items WHERE id=?`, id)
	return err
}

// SetPlannedStatus skips an item (its limit goes back to the line's base
// and it leaves the forecast) or puts a skipped or matched one back to
// planned (its matches are let go).
func SetPlannedStatus(d *sql.DB, id int64, status string) error {
	if status != "planned" && status != "skipped" {
		return errors.New("status is planned or skipped (a match confirms payments)")
	}
	res, err := d.Exec(`UPDATE planned_items SET status=?, matched_tx_ids='', actual=0, updated_at=? WHERE id=?`, status, db.Now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("no planned expense with that id")
	}
	return nil
}

// Matching: a payment can be an item's when it counts toward the item's line
// (and its category, if the item names one), names the item's merchant or
// carries one of its tags, falls within 45 days of its date, and the
// payments together come within 30% of the amount. Several payments can
// make one item (a deposit and the rest). An item that names no merchant
// or tag is matched more strictly — a single payment within 10 days and
// 10% — or any €106 gift a fortnight early was offered as the sister's
// present. The owner confirms each match: none is applied quietly.
const (
	matchDays = 45
	matchTol  = 0.30
	looseDays = 10
	looseTol  = 0.10
)

// Candidate is a set of payments that look like an item paid. Sure: one
// payment, the merchant or a tag agrees, and the amount within 2% — the
// screen offers it first.
type Candidate struct {
	ItemID int64       `json:"item_id"`
	TxIDs  []int64     `json:"tx_ids"`
	Total  money.Cents `json:"total"`
	Txs    []ledger.Tx `json:"txs"`
	Sure   bool        `json:"sure"`
}

// Candidates finds, for each planned item, the payments that may be it.
// taken: transaction ids already matched to another item.
func Candidates(items []PlannedItem, lines map[int64]Budget, txs []ledger.Tx) []Candidate {
	taken := map[int64]bool{}
	for _, p := range items {
		for _, id := range p.MatchedTxIDs {
			taken[id] = true
		}
	}
	out := []Candidate{}
	for _, p := range items {
		b, ok := lines[p.LineID]
		if !ok || p.Status != "planned" {
			continue
		}
		at, err := itemDate(p.Date)
		if err != nil {
			continue
		}
		loose := len(p.Tags) == 0 && p.Merchant == ""
		days, tol := matchDays, matchTol
		if loose {
			days, tol = looseDays, looseTol
		}
		var hits []ledger.Tx
		for _, t := range txs {
			if taken[t.ID] || !paysOn(b, &t) {
				continue
			}
			if p.Category != "" && t.Category != p.Category && !strings.HasPrefix(t.Category, p.Category+".") {
				continue
			}
			if !namesItem(p, &t) {
				continue
			}
			d, err := time.Parse("2006-01-02", t.Date)
			if err != nil || absDays(d.Sub(at)) > days {
				continue
			}
			hits = append(hits, t)
		}
		pick := bestSet(hits, p.Amount, tol, !loose)
		if len(pick) == 0 {
			continue
		}
		var total money.Cents
		for _, t := range pick {
			total += t.Amount
			taken[t.ID] = true // offered here: not offered again for another item
		}
		hits = pick
		c := Candidate{ItemID: p.ID, Total: total, Txs: hits}
		for _, t := range hits {
			c.TxIDs = append(c.TxIDs, t.ID)
		}
		c.Sure = len(hits) == 1 && absF(total.Float()-p.Amount.Float()) <= p.Amount.Float()*0.02
		out = append(out, c)
	}
	return out
}

// paysOn: the payment can pay a planned item on line b — spending on a
// spending line, any outgoing payment on a fixed line, and what the line
// itself counts.
func paysOn(b Budget, t *ledger.Tx) bool {
	if t.Kind == "income" || (b.Kind == "spending" && t.Kind != "expense") {
		return false
	}
	return b.Matches(t)
}

// bestSet picks the payments that look like the item paid: the single one
// closest to its amount when one is within tolerance, else (when several
// may make it — a deposit and the rest) the smallest set of up to three,
// closest in amount. Never every payment in the window: a tagged trip has
// its flights, hotel and taxis in it too.
func bestSet(hits []ledger.Tx, amount money.Cents, tol float64, allowSets bool) []ledger.Tx {
	off := func(c money.Cents) float64 { return absF(c.Float() - amount.Float()) }
	limit := amount.Float() * tol
	var best []ledger.Tx
	bestOff := limit
	for i := range hits {
		if o := off(hits[i].Amount); o <= bestOff {
			best, bestOff = []ledger.Tx{hits[i]}, o
		}
	}
	if best != nil || !allowSets {
		return best
	}
	if len(hits) > 12 {
		hits = hits[:12]
	}
	for i := range hits {
		for j := i + 1; j < len(hits); j++ {
			if o := off(hits[i].Amount + hits[j].Amount); o <= bestOff {
				best, bestOff = []ledger.Tx{hits[i], hits[j]}, o
			}
		}
	}
	if best != nil {
		return best
	}
	for i := range hits {
		for j := i + 1; j < len(hits); j++ {
			for k := j + 1; k < len(hits); k++ {
				if o := off(hits[i].Amount + hits[j].Amount + hits[k].Amount); o <= bestOff {
					best, bestOff = []ledger.Tx{hits[i], hits[j], hits[k]}, o
				}
			}
		}
	}
	return best
}

// namesItem: the payment carries one of the item's tags or is to its
// merchant. An item with neither matches on its line, date and amount alone.
func namesItem(p PlannedItem, t *ledger.Tx) bool {
	if len(p.Tags) == 0 && p.Merchant == "" {
		return true
	}
	for _, tag := range p.Tags {
		for _, x := range t.Tags {
			if x == tag {
				return true
			}
		}
	}
	if p.Merchant != "" {
		m := merchant.Fold(p.Merchant)
		if f := merchant.Fold(t.Merchant); f != "" && (strings.Contains(f, m) || (len(f) >= 4 && strings.Contains(m, f))) {
			return true
		}
		if strings.Contains(merchant.Fold(t.Note), m) {
			return true
		}
	}
	return false
}

// Match confirms payments as the item paid: it is matched at what they came
// to, in the month they were paid (a Christmas present bought on 28
// November counts in November's limit, not December's), and a yearly item
// gets next year's at that amount (the €525 service that cost €769 comes
// back at €769) on its planned date, unless next year's is there already.
// Each payment pays one item, on the item's line.
func Match(d *sql.DB, id int64, txIDs []int64) (PlannedItem, error) {
	p, err := GetPlanned(d, id)
	if err != nil {
		return p, errors.New("no planned expense with that id")
	}
	if len(txIDs) == 0 {
		return p, errors.New("choose the payments that paid it")
	}
	b, err := Get(d, p.LineID)
	if err != nil {
		return p, errors.New("its budget line is gone")
	}
	others, err := ListPlanned(d)
	if err != nil {
		return p, err
	}
	taken := map[int64]string{}
	for _, o := range others {
		if o.ID == id {
			continue
		}
		for _, t := range o.MatchedTxIDs {
			taken[t] = o.Label
		}
	}
	seen := map[int64]bool{}
	var total money.Cents
	ids := []string{}
	paidOn := ""
	for _, tid := range txIDs {
		if seen[tid] {
			continue
		}
		seen[tid] = true
		if who, ok := taken[tid]; ok {
			return p, errors.New("a chosen payment already paid " + who)
		}
		t, err := ledger.Get(d, tid)
		if err != nil {
			return p, errors.New("a chosen payment doesn't exist")
		}
		if !paysOn(b, &t) {
			return p, errors.New("a chosen payment isn't on the " + b.Name + " line")
		}
		total += t.Amount
		ids = append(ids, strconv.FormatInt(tid, 10))
		if t.Date > paidOn {
			paidOn = t.Date
		}
	}
	date := p.Date
	if len(paidOn) >= 7 && paidOn[:7] != p.Month() {
		date = paidOn[:7] + p.Date[7:]
		if len(p.Date) == 10 {
			date = paidOn
		}
	}
	tx, err := d.Begin()
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	now := db.Now()
	if _, err := tx.Exec(`UPDATE planned_items SET status='matched', date=?, matched_tx_ids=?, actual=?, updated_at=? WHERE id=?`, date, strings.Join(ids, ","), total, now, id); err != nil {
		return p, err
	}
	if p.Recurrence == "yearly" {
		next := nextYear(p.Date)
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM planned_items WHERE line_id=? AND label=? AND substr(date,1,4)=?`, p.LineID, p.Label, next[:4]).Scan(&n)
		if n == 0 {
			if _, err := tx.Exec(`INSERT INTO planned_items(line_id,date,amount,label,category,tags,merchant,recurrence,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,'planned',?,?)`,
				p.LineID, next, total, p.Label, p.Category, strings.Join(p.Tags, ","), p.Merchant, "yearly", now, now); err != nil {
				return p, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return p, err
	}
	return GetPlanned(d, id)
}

func nextYear(date string) string {
	if t, err := time.Parse("2006-01-02", date); err == nil {
		return t.AddDate(1, 0, 0).Format("2006-01-02")
	}
	if t, err := time.Parse("2006-01", date); err == nil {
		return t.AddDate(1, 0, 0).Format("2006-01")
	}
	return date
}

// itemDate: a month-only item sits mid-month for matching.
func itemDate(date string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", date); err == nil {
		return t, nil
	}
	t, err := time.Parse("2006-01", date)
	return t.AddDate(0, 0, 14), err
}

func absDays(d time.Duration) int {
	n := int(d.Hours() / 24)
	if n < 0 {
		return -n
	}
	return n
}

func absF(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// plannedByLine sums what each line's items put on it, by month.
func plannedByLine(items []PlannedItem) map[int64]map[string]money.Cents {
	out := map[int64]map[string]money.Cents{}
	for _, p := range items {
		c := p.Counted()
		if c == 0 || p.Month() == "" {
			continue
		}
		if out[p.LineID] == nil {
			out[p.LineID] = map[string]money.Cents{}
		}
		out[p.LineID][p.Month()] += c
	}
	return out
}

// ItemsIn returns the items on a line in a month that still count.
func ItemsIn(items []PlannedItem, lineID int64, ym string) []PlannedItem {
	out := []PlannedItem{}
	for _, p := range items {
		if p.LineID == lineID && p.Month() == ym && p.Status != "skipped" {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

// PlannedByTag is what planned one-offs put toward each tag from month
// `from` on: those still to pay at their amount, and those paid by
// payments that don't carry the tag (matched by the shop) at what the
// payments came to — those left cash but aren't in the tag's spending. A
// trip goal is what its price leaves after this and what is spent under
// its tag: the Italy trip's balance, lessons, ferry and rental are planned
// on Travel and Leisure, so €30 of its €2,972 is still to find — not the
// €2,972 that the wish list, next euro and the history forecast showed.
// txByID finds a matched payment (nil when unknown).
func PlannedByTag(items []PlannedItem, txByID func(int64) *ledger.Tx, from string) map[string]money.Cents {
	out := map[string]money.Cents{}
	for _, p := range items {
		for _, tag := range p.Tags {
			switch {
			case p.Status == "planned" && p.Month() >= from:
				out[tag] += p.Amount
			case p.Status == "matched":
				for _, id := range p.MatchedTxIDs {
					if t := txByID(id); t != nil && !hasTagIn(t.Tags, tag) {
						out[tag] += t.Amount
					}
				}
			}
		}
	}
	return out
}

func hasTagIn(tags []string, tag string) bool {
	for _, t := range tags {
		if t == tag {
			return true
		}
	}
	return false
}

// PaidUnderTag is what matched planned one-offs were paid with by payments
// that carry the tag (so already in the tag's spending): what their lines
// paid of a trip.
func PaidUnderTag(items []PlannedItem, txByID func(int64) *ledger.Tx) map[string]money.Cents {
	out := map[string]money.Cents{}
	for _, p := range items {
		if p.Status != "matched" {
			continue
		}
		for _, tag := range p.Tags {
			for _, id := range p.MatchedTxIDs {
				if t := txByID(id); t != nil && hasTagIn(t.Tags, tag) {
					out[tag] += t.Amount
				}
			}
		}
	}
	return out
}
