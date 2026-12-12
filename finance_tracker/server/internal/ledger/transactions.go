package ledger

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"ft/internal/db"
	"ft/internal/merchant"
	"ft/internal/money"
)

type Tx struct {
	ID          int64       `json:"id"`
	Date        string      `json:"date"`
	Kind        string      `json:"kind"` // income | expense | transfer
	Amount      money.Cents `json:"amount"`
	AccountID   string      `json:"account_id"`
	ToAccountID string      `json:"to_account_id"`
	Category    string      `json:"category"`
	Merchant    string      `json:"merchant"`
	Note        string      `json:"note"`
	Tags        []string    `json:"tags"`
	ExternalID  string      `json:"external_id,omitempty"`
	SplitOf     int64       `json:"split_of,omitempty"`
	Source      string      `json:"source"`
	Pending     bool        `json:"pending,omitempty"` // a card reservation the bank hasn't booked yet
	// RecurringID: the recurring item this pays (0 = none). Set only through
	// SetRecurring — edits and bank updates leave it as it is.
	RecurringID int64 `json:"recurring_id,omitempty"`
	// Need: the owner's own call on an expense — "must" or "optional" —
	// which wins over its category's essential flag in the split of free
	// spending (Free money card, Ledger filter, Insights → Optional; cash
	// flow's essential figure stays by category); "" = not marked. Set
	// only through SetNeed, so edits and bank updates leave it as it is.
	Need string `json:"need,omitempty"`
	// Fixed: a fixed line of the plan claims this expense (the loan,
	// alimony), so it is in neither half of the essential/optional split.
	// Not stored — the Ledger list fills it in for the row.
	Fixed     bool   `json:"fixed,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	// Kinds of the two accounts (filled by the queries here), so totals can
	// tell money going into wealth from money coming back out of it.
	FromKind string `json:"-"`
	ToKind   string `json:"-"`
}

// WealthDirection says which way a wealth transfer (invest, pension, debt,
// asset) moves money: +1 into wealth, −1 back out to cash (a €17,198
// 3rd-pillar payout into Swedbank is not €17,198 invested), 0 when it only
// moves between wealth accounts or isn't a wealth transfer. Rows whose
// accounts aren't known count as going in, as they always did.
func (t Tx) WealthDirection() int {
	if t.Kind != "transfer" || Top(t.Category) != "transfer" || t.Category == "transfer.internal" {
		return 0
	}
	from := t.FromKind == "brokerage" || t.FromKind == "pension" || t.FromKind == "crypto"
	toCash := t.ToKind == "checking" || t.ToKind == "savings" || t.ToKind == "cash"
	switch {
	case t.AccountID == "" && toCash:
		return -1 // a bank row for money arriving from outside, e.g. a pension payout
	case !from:
		return 1
	case t.ToKind == "brokerage" || t.ToKind == "pension" || t.ToKind == "crypto" || t.ToKind == "loan" || t.ToKind == "property" || t.ToKind == "vehicle":
		return 0
	}
	return -1
}

// Signed is the amount as it affects the owner's net cash: income +,
// expense −, transfers 0.
func (t Tx) Signed() money.Cents {
	switch t.Kind {
	case "income":
		return t.Amount
	case "expense":
		return -t.Amount
	}
	return 0
}

const txCols = `id,date,kind,amount,COALESCE(account_id,''),COALESCE(to_account_id,''),category,merchant,note,tags,COALESCE(external_id,''),COALESCE(split_of,0),source,pending,created_at,recurring_id,need,
	COALESCE((SELECT kind FROM accounts WHERE id=transactions.account_id),''),COALESCE((SELECT kind FROM accounts WHERE id=transactions.to_account_id),'')`

func scanTx(s interface{ Scan(...any) error }) (Tx, error) {
	var t Tx
	var tags string
	err := s.Scan(&t.ID, &t.Date, &t.Kind, &t.Amount, &t.AccountID, &t.ToAccountID, &t.Category, &t.Merchant, &t.Note, &tags, &t.ExternalID, &t.SplitOf, &t.Source, &t.Pending, &t.CreatedAt, &t.RecurringID, &t.Need, &t.FromKind, &t.ToKind)
	t.Tags = SplitTags(tags)
	if t.Tags == nil {
		t.Tags = []string{}
	}
	return t, err
}

// Filter narrows a transaction query. Zero values mean "any".
type Filter struct {
	From, To   string   // inclusive dates
	Kind       string   // income | expense | transfer
	Categories []string // ids; a parent id includes its children
	Accounts   []string
	Tags       []string
	TagsAll    bool // all tags must be present (default: any)
	Merchant   string
	Query      string // free text over merchant + note
	Min, Max   money.Cents
	Source     string
	// CreatedAfter: only rows added after this timestamp (RFC3339, as
	// created_at) — Home's "new since you last looked".
	CreatedAfter string
	Limit        int
	Offset       int
	Sort         string // date | amount (desc); prefix '+' for ascending
	// Choices: leave out obligations (Obligation) — what the insights call
	// spending by choice.
	Choices bool
	// Commitments: only the fixed commitments — the expenses Choices leaves
	// out — so a "Fixed commitments" total opens exactly its own rows.
	Commitments bool
	// Salary: dates count a salary in the month it pays for under these
	// rules (paid by day N of the next month), as cash flow does.
	Salary []SalaryWindow
	// Need: "essential" or "optional" — expenses the owner marked a must or
	// optional (Tx.Need), and unmarked ones whose own category is (or isn't)
	// marked essential: the split the Free money card shows. A category the
	// tree doesn't know counts as optional, as there.
	Need string
	// NotMatching leaves out rows any of these match (with Need: the fixed
	// lines, so alimony and the mortgage don't show among the month's
	// essential choices).
	NotMatching []Match
}

// Match is what a budget line claims: rows under one of Categories (or
// their children), carrying Tag when one is set; a tag-only line claims
// every row with the tag. The same rule as plan.Budget.Matches.
type Match struct {
	Categories []string
	Tag        string
}

// SalaryWindow: from date From (YYYY-MM-DD, "" = always), a salary paid on
// or before day By of a month counts for the month before.
type SalaryWindow struct {
	From string
	By   int
}

// Obligation: money that isn't a choice — alimony, family support, the
// mortgage, finance costs.
func Obligation(cat string) bool {
	return cat == "kids.alimony" || cat == "other.family" || strings.HasPrefix(cat, "housing.mortgage") || Top(cat) == "finance"
}

// ObligationPayees: merchant keys (merchant.Key) of everyone ever paid an
// obligation (PaysAPerson) — the same people the "choices" filter leaves
// out, over all history.
func ObligationPayees(q querier) (map[string]bool, error) {
	rows, err := q.Query(`SELECT DISTINCT merchant FROM transactions WHERE kind='expense' AND merchant <> ''
		AND (category IN ('kids.alimony','other.family') OR category LIKE 'housing.mortgage%')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out[merchant.Key(m)] = true
	}
	return out, rows.Err()
}

// PaysAPerson: an obligation paid to a person (an ex-partner, family, the
// mortgage bank) — everything else paid to them isn't a choice either.
func PaysAPerson(cat string) bool {
	return cat == "kids.alimony" || cat == "other.family" || strings.HasPrefix(cat, "housing.mortgage")
}

const (
	obligationSQL = `(category IN ('kids.alimony','other.family','finance') OR category LIKE 'housing.mortgage%' OR category LIKE 'finance.%')`
	// Choices: no obligation, and no payee who is paid one.
	choicesSQL = `NOT ` + obligationSQL + ` AND (merchant = '' OR merchant_key(merchant) NOT IN (SELECT merchant_key(merchant) FROM transactions
		WHERE kind='expense' AND merchant <> '' AND (category IN ('kids.alimony','other.family') OR category LIKE 'housing.mortgage%')))`
)

// flowDate is the SQL for a row's date with salary moved to the month it
// pays for (plan.FlowDate in SQL): the latest rule from on or before the
// payment date decides the day.
func (f Filter) flowDate() (string, []any) {
	if len(f.Salary) == 0 {
		return "date", nil
	}
	ws := append([]SalaryWindow(nil), f.Salary...)
	sort.Slice(ws, func(i, j int) bool { return ws[i].From > ws[j].From })
	by := "CASE"
	var args []any
	for _, w := range ws {
		by += " WHEN date >= ? THEN ?"
		args = append(args, w.From, w.By)
	}
	by += " ELSE 0 END"
	return `(CASE WHEN kind='income' AND (category='salary' OR category LIKE 'salary.%') AND CAST(substr(date,9,2) AS INTEGER) <= (` + by + `)
		THEN date(date,'start of month','-1 day') ELSE date END)`, args
}

func (f Filter) where() (string, []any) {
	var conds []string
	var args []any
	day, dayArgs := f.flowDate()
	if f.From != "" {
		conds = append(conds, day+" >= ?")
		args = append(append(args, dayArgs...), f.From)
	}
	if f.To != "" {
		conds = append(conds, day+" <= ?")
		args = append(append(args, dayArgs...), f.To)
	}
	if f.Choices {
		conds = append(conds, choicesSQL)
	}
	if f.Commitments {
		conds = append(conds, "kind = 'expense' AND NOT ("+choicesSQL+")")
	}
	if f.Kind != "" {
		conds = append(conds, "kind = ?")
		args = append(args, f.Kind)
	}
	switch f.Need {
	case "essential":
		conds = append(conds, "kind = 'expense' AND (need = 'must' OR (need = '' AND category IN (SELECT id FROM categories WHERE essential = 1)))")
	case "optional":
		conds = append(conds, "kind = 'expense' AND (need = 'optional' OR (need = '' AND category NOT IN (SELECT id FROM categories WHERE essential = 1)))")
	}
	for _, m := range f.NotMatching {
		var parts []string
		if tags := NormalizeTags([]string{m.Tag}); m.Tag != "" && len(tags) == 1 {
			parts = append(parts, "tags LIKE ?")
			args = append(args, "%,"+tags[0]+",%")
		}
		if len(m.Categories) > 0 {
			var or []string
			for _, c := range m.Categories {
				or = append(or, "category = ? OR category LIKE ?")
				args = append(args, c, c+".%")
			}
			parts = append(parts, "("+strings.Join(or, " OR ")+")")
		}
		if len(parts) > 0 {
			conds = append(conds, "NOT ("+strings.Join(parts, " AND ")+")")
		}
	}
	if len(f.Categories) > 0 {
		var or []string
		for _, c := range f.Categories {
			or = append(or, "category = ? OR category LIKE ?")
			args = append(args, c, c+".%")
		}
		conds = append(conds, "("+strings.Join(or, " OR ")+")")
	}
	if len(f.Accounts) > 0 {
		var or []string
		for _, a := range f.Accounts {
			or = append(or, "account_id = ? OR to_account_id = ?")
			args = append(args, a, a)
		}
		conds = append(conds, "("+strings.Join(or, " OR ")+")")
	}
	if len(f.Tags) > 0 {
		var parts []string
		for _, t := range NormalizeTags(f.Tags) {
			parts = append(parts, "tags LIKE ?")
			args = append(args, "%,"+t+",%")
		}
		joiner := " OR "
		if f.TagsAll {
			joiner = " AND "
		}
		conds = append(conds, "("+strings.Join(parts, joiner)+")")
	}
	if f.Merchant != "" {
		// One place across spellings: "NESTE" = "Neste", "Švyturys" = "SVYTURYS".
		conds = append(conds, "merchant_key(merchant) = ?")
		args = append(args, merchant.Key(f.Merchant))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		conds = append(conds, "(merchant LIKE ? OR note LIKE ? OR tags LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	if f.Min > 0 {
		conds = append(conds, "amount >= ?")
		args = append(args, int64(f.Min))
	}
	if f.Max > 0 {
		conds = append(conds, "amount <= ?")
		args = append(args, int64(f.Max))
	}
	if f.Source != "" {
		conds = append(conds, "source = ?")
		args = append(args, f.Source)
	}
	if f.CreatedAfter != "" {
		conds = append(conds, "created_at > ?")
		args = append(args, f.CreatedAfter)
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// refundSQL: an income row that is a refund (insights.IsRefund in SQL).
const refundSQL = `(category = 'refunds' OR category LIKE 'refunds.%')`

// ListResult is a page of transactions plus totals over the whole filter.
type ListResult struct {
	Items []Tx `json:"items"`
	Total int  `json:"total"`
	// Income leaves refunds out: everywhere else they are money back on
	// spending, not income (October read €244 more income in the Ledger than
	// in Cash flow, Review and Plan). Refunds holds them.
	Income   money.Cents `json:"income"`
	Refunds  money.Cents `json:"refunds"`
	Expense  money.Cents `json:"expense"`
	Transfer money.Cents `json:"transfer"`
}

func List(q querier, f Filter) (ListResult, error) {
	where, args := f.where()
	var res ListResult
	err := q.QueryRow(`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN kind='income' AND NOT `+refundSQL+` THEN amount END),0),
		COALESCE(SUM(CASE WHEN kind='income' AND `+refundSQL+` THEN amount END),0),
		COALESCE(SUM(CASE WHEN kind='expense' THEN amount END),0),
		COALESCE(SUM(CASE WHEN kind='transfer' THEN amount END),0)
		FROM transactions`+where, args...).Scan(&res.Total, &res.Income, &res.Refunds, &res.Expense, &res.Transfer)
	if err != nil {
		return res, err
	}
	order := "date DESC, id DESC"
	switch f.Sort {
	case "amount":
		order = "amount DESC, date DESC"
	case "+amount":
		order = "amount ASC, date DESC"
	case "+date":
		order = "date ASC, id ASC"
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 20000 {
		limit = 20000
	}
	rows, err := q.Query(`SELECT `+txCols+` FROM transactions`+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, limit, f.Offset)...)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	res.Items = []Tx{}
	for rows.Next() {
		t, err := scanTx(rows)
		if err != nil {
			return res, err
		}
		res.Items = append(res.Items, t)
	}
	return res, rows.Err()
}

// All streams every row matching f (no paging) — for analytics and export.
func All(q querier, f Filter) ([]Tx, error) {
	f.Limit, f.Offset = 1_000_000, 0
	where, args := f.where()
	rows, err := q.Query(`SELECT `+txCols+` FROM transactions`+where+` ORDER BY date, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tx
	for rows.Next() {
		t, err := scanTx(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func Get(q querier, id int64) (Tx, error) {
	return scanTx(q.QueryRow(`SELECT `+txCols+` FROM transactions WHERE id=?`, id))
}

// Validate checks a transaction against the category and account tables.
func Validate(q querier, t *Tx) error {
	t.Merchant = strings.TrimSpace(t.Merchant)
	t.Note = strings.TrimSpace(t.Note)
	t.Tags = NormalizeTags(t.Tags)
	if _, err := time.Parse("2006-01-02", t.Date); err != nil {
		return fmt.Errorf("invalid date %q", t.Date)
	}
	if t.Amount <= 0 {
		return errors.New("amount must be positive")
	}
	var catKind string
	if err := q.QueryRow(`SELECT kind FROM categories WHERE id=?`, t.Category).Scan(&catKind); err != nil {
		return fmt.Errorf("unknown category %q", t.Category)
	}
	if t.Kind == "" {
		t.Kind = catKind
	}
	if t.Kind != catKind {
		return fmt.Errorf("category %q is for %s, not %s", t.Category, catKind, t.Kind)
	}
	// Property and vehicles are tracked by valuation: money is never paid
	// from or into them. Loans and pensions can only receive transfers.
	for i, id := range []string{t.AccountID, t.ToAccountID} {
		if id == "" {
			continue
		}
		var kind string
		if err := q.QueryRow(`SELECT kind FROM accounts WHERE id=?`, id).Scan(&kind); err != nil {
			return fmt.Errorf("unknown account %q", id)
		}
		switch {
		case kind == "property" || kind == "vehicle":
			return fmt.Errorf("%s is valued, not paid from — pick a bank, cash or broker account", id)
		case i == 0 && (kind == "loan" || kind == "pension") && t.Kind != "transfer":
			return fmt.Errorf("%s can't pay for things — pick a bank or cash account", id)
		}
	}
	if t.Kind != "transfer" {
		t.ToAccountID = ""
	}
	if t.Source == "" {
		t.Source = "manual"
	}
	return nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(i int64) any {
	if i == 0 {
		return nil
	}
	return i
}

// Insert writes a validated transaction.
func Insert(e execer, t *Tx) error {
	now := db.Now()
	res, err := e.Exec(`INSERT INTO transactions(date,kind,amount,account_id,to_account_id,category,merchant,note,tags,external_id,split_of,source,pending,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.Date, t.Kind, int64(t.Amount), nullStr(t.AccountID), nullStr(t.ToAccountID), t.Category, t.Merchant, t.Note,
		JoinTags(t.Tags), nullStr(t.ExternalID), nullInt(t.SplitOf), t.Source, t.Pending, now, now)
	if err != nil {
		return err
	}
	t.ID, _ = res.LastInsertId()
	t.CreatedAt = now
	return nil
}

// Update rewrites the editable fields of a transaction.
func Update(e execer, t *Tx) error {
	_, err := e.Exec(`UPDATE transactions SET date=?,kind=?,amount=?,account_id=?,to_account_id=?,category=?,merchant=?,note=?,tags=?,updated_at=? WHERE id=?`,
		t.Date, t.Kind, int64(t.Amount), nullStr(t.AccountID), nullStr(t.ToAccountID), t.Category, t.Merchant, t.Note,
		JoinTags(t.Tags), db.Now(), t.ID)
	return err
}

// SettleReservation turns a pending card reservation into the booked
// transaction: the bank's final amount, date and id; the owner's category,
// merchant, tags and notes stay as they are.
// Reports false when there is no pending transaction to settle (deleted by
// the owner meanwhile) — the booking must then be staged like any other.
func SettleReservation(e execer, id int64, amount money.Cents, date, externalID string) (bool, error) {
	// Split parts carved from the reservation keep their amounts; the main
	// row takes the rest of the booked total, so the parts still add up to
	// what the bank charged.
	res, err := e.Exec(`UPDATE transactions SET
			amount = ? - COALESCE((SELECT SUM(amount) FROM transactions c WHERE c.split_of = transactions.id), 0),
			date=?, external_id=?, pending=0, updated_at=? WHERE id=? AND pending=1`,
		int64(amount), date, externalID, db.Now(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 1 {
		// Parts follow the booking date.
		e.Exec(`UPDATE transactions SET date=?, updated_at=? WHERE split_of=?`, date, db.Now(), id)
	}
	return n == 1, nil
}

// DropReservation removes a reservation the bank released without booking
// (and any split parts made from it). Booked transactions are never touched.
func DropReservation(e execer, id int64) (bool, error) {
	res, err := e.Exec(`DELETE FROM transactions WHERE (id=? OR split_of=?) AND (pending=1 OR split_of=?)
		AND EXISTS (SELECT 1 FROM transactions WHERE id=? AND pending=1)`, id, id, id, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func Delete(e execer, id int64) error {
	_, err := e.Exec(`DELETE FROM transactions WHERE id=?`, id)
	return err
}

// SplitPart is one share of a split transaction.
type SplitPart struct {
	Amount   money.Cents `json:"amount"`
	Category string      `json:"category"`
	Note     string      `json:"note"`
	Tags     []string    `json:"tags"`
	OwedBy   string      `json:"owed_by"` // someone owes you this part
}

// OwedTag marks a part someone owes back.
func OwedTag(person string) string {
	p := strings.ToLower(strings.TrimSpace(person))
	if p == "" {
		return ""
	}
	return "owed:" + p
}

// Split carves parts off a transaction. A part starts without a must/optional
// mark of its own (it may be filed under another category); the parent keeps
// its mark. The parent keeps the remainder, so
// the total — and every balance — is unchanged; each part is a normal row
// that reports and budgets see without knowing splits exist.
func Split(d *sql.DB, id int64, parts []SplitPart) ([]Tx, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	parent, err := Get(tx, id)
	if err != nil {
		return nil, errors.New("transaction not found")
	}
	if parent.SplitOf != 0 {
		return nil, errors.New("split the original transaction, not a part")
	}
	var sum money.Cents
	var out []Tx
	for _, p := range parts {
		if p.Amount <= 0 {
			return nil, errors.New("every part needs a positive amount")
		}
		sum += p.Amount
		child := Tx{
			Date: parent.Date, Kind: parent.Kind, Amount: p.Amount, AccountID: parent.AccountID, ToAccountID: parent.ToAccountID,
			Category: firstNonEmpty(p.Category, parent.Category), Merchant: parent.Merchant,
			Note: firstNonEmpty(p.Note, parent.Note), Tags: p.Tags, SplitOf: parent.ID, Source: parent.Source,
		}
		if ot := OwedTag(p.OwedBy); ot != "" {
			child.Tags = append(child.Tags, ot)
		}
		if err := Validate(tx, &child); err != nil {
			return nil, err
		}
		if err := Insert(tx, &child); err != nil {
			return nil, err
		}
		out = append(out, child)
	}
	if sum >= parent.Amount {
		return nil, errors.New("the parts must add up to less than the original — the original keeps the rest")
	}
	parent.Amount -= sum
	if err := Update(tx, &parent); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

// Unsplit folds every part back into its parent.
func Unsplit(d *sql.DB, id int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sum int64
	tx.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM transactions WHERE split_of=?`, id).Scan(&sum)
	if sum == 0 {
		return errors.New("this transaction has no parts")
	}
	if _, err := tx.Exec(`UPDATE transactions SET amount=amount+?, updated_at=? WHERE id=?`, sum, db.Now(), id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM transactions WHERE split_of=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// TagCount is one tag with its usage.
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
	Last  string `json:"last"`
}

// ListTags aggregates every tag in use.
func ListTags(q querier) ([]TagCount, error) {
	rows, err := q.Query(`SELECT tags, date FROM transactions WHERE tags != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]*TagCount{}
	for rows.Next() {
		var tags, date string
		rows.Scan(&tags, &date)
		for _, t := range SplitTags(tags) {
			c := m[t]
			if c == nil {
				c = &TagCount{Tag: t}
				m[t] = c
			}
			c.Count++
			if date > c.Last {
				c.Last = date
			}
		}
	}
	out := make([]TagCount, 0, len(m))
	for _, c := range m {
		out = append(out, *c)
	}
	return out, nil
}

// RenameTag renames (or with to=="" removes) a tag on every transaction.
func RenameTag(d *sql.DB, from, to string) (int, error) {
	from = strings.ToLower(strings.TrimSpace(from))
	rows, err := d.Query(`SELECT id, tags FROM transactions WHERE tags LIKE ?`, "%,"+from+",%")
	if err != nil {
		return 0, err
	}
	type upd struct {
		id   int64
		tags string
	}
	var ups []upd
	for rows.Next() {
		var u upd
		rows.Scan(&u.id, &u.tags)
		var next []string
		for _, t := range SplitTags(u.tags) {
			if t == from {
				if to != "" {
					next = append(next, to)
				}
				continue
			}
			next = append(next, t)
		}
		u.tags = JoinTags(next)
		ups = append(ups, u)
	}
	rows.Close()
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, u := range ups {
		if _, err := tx.Exec(`UPDATE transactions SET tags=?, updated_at=? WHERE id=?`, u.tags, db.Now(), u.id); err != nil {
			return 0, err
		}
	}
	// A budget counting this tag follows the rename; one whose tag is
	// removed is archived rather than left matching nothing.
	if to != "" {
		tx.Exec(`UPDATE budgets SET tag=? WHERE tag=?`, to, from)
	} else {
		tx.Exec(`UPDATE budgets SET archived=1 WHERE tag=? AND category=''`, from)
	}
	if _, err := tx.Exec(`UPDATE rules SET add_tags = TRIM(REPLACE(','||add_tags||',', ','||?||',', ','||?||','), ',') WHERE add_tags LIKE ?`, from, to, "%"+from+"%"); err != nil {
		return 0, err
	}
	return len(ups), tx.Commit()
}

// MerchantCount aggregates merchants for autocomplete and reports.
type MerchantCount struct {
	Merchant string      `json:"merchant"`
	Count    int         `json:"count"`
	Total    money.Cents `json:"total"`
	Category string      `json:"category"` // most frequent
	Last     string      `json:"last"`
}

func ListMerchants(q querier, from, to string) ([]MerchantCount, error) {
	rows, err := q.Query(`SELECT merchant, COUNT(*), SUM(amount), MAX(date),
		(SELECT category FROM transactions t2 WHERE t2.merchant=t.merchant GROUP BY category ORDER BY COUNT(*) DESC LIMIT 1)
		FROM transactions t WHERE merchant != '' AND kind='expense' AND date >= ? AND date <= ?
		GROUP BY merchant ORDER BY SUM(amount) DESC`, orMin(from), orMax(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MerchantCount
	for rows.Next() {
		var m MerchantCount
		rows.Scan(&m.Merchant, &m.Count, &m.Total, &m.Last, &m.Category)
		out = append(out, m)
	}
	return out, nil
}

// AddMonths is the month (YYYY-MM) n months from t's month. Counted from
// the 1st: Go's t.AddDate(0, -1, 0) on 31 October is "31 September" = 1
// October, so on the 29th–31st "last month" came out as this month and
// charts showed each 30-day month twice.
func AddMonths(t time.Time, n int) string {
	return time.Date(t.Year(), t.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
}

func orMin(s string) string {
	if s == "" {
		return "0000-00-00"
	}
	return s
}

func orMax(s string) string {
	if s == "" {
		return "9999-99-99"
	}
	return s
}

// NoteSuggestion is a note written before, for filling the note field.
type NoteSuggestion struct {
	Note  string `json:"note"`
	Count int    `json:"count"`
	Same  bool   `json:"same_merchant"` // used with this merchant before
}

// SuggestNotes finds notes from earlier transactions that contain q (any
// case): ones used with this merchant first, then those starting with q,
// then the most used and most recent. Bank narratives are left out — the
// merchant repeated, all capitals ("NORFA - BT") or with routing codes;
// only the last three years count. Before anything is typed only the
// merchant's own notes are offered.
func SuggestNotes(q querier, merchant, text string, limit int) ([]NoteSuggestion, error) {
	if limit <= 0 || limit > 20 {
		limit = 6
	}
	text = strings.TrimSpace(text)
	since := time.Now().AddDate(-3, 0, 0).Format("2006-01-02")
	rows, err := q.Query(`SELECT note, COUNT(*) n, MAX(date) last,
			SUM(CASE WHEN ? <> '' AND lower(merchant) = lower(?) THEN 1 ELSE 0 END) same
		FROM transactions
		WHERE trim(note) <> '' AND length(note) <= 80 AND lower(note) <> lower(merchant) AND date >= ?
			AND note GLOB '*[a-z]*' AND instr(note, '\') = 0
			AND (? = '' OR instr(lower(note), lower(?)) > 0) AND lower(note) <> lower(?)
		GROUP BY note
		HAVING ? <> '' OR same > 0
		ORDER BY same > 0 DESC, (? <> '' AND instr(lower(note), lower(?)) = 1) DESC, n DESC, last DESC
		LIMIT ?`, merchant, merchant, since, text, text, text, text, text, text, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NoteSuggestion{}
	for rows.Next() {
		var s NoteSuggestion
		var last string
		var same int
		if err := rows.Scan(&s.Note, &s.Count, &last, &same); err != nil {
			return nil, err
		}
		s.Same = same > 0
		out = append(out, s)
	}
	return out, rows.Err()
}

// SetRecurring marks a transaction as the payment of a recurring item (0
// clears it). Only this changes the link, so saving the transaction from
// the editor, a bulk edit or a bank update never drops it.
func SetRecurring(e execer, id, recurringID int64) error {
	res, err := e.Exec(`UPDATE transactions SET recurring_id=?, updated_at=? WHERE id=?`, recurringID, db.Now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// Essential reports whether an expense counts as a must: the owner's own
// mark on the payment when there is one, else its category's essential flag
// (a category the tree doesn't know is optional). One rule for the Free
// money card, the Ledger's Spending filter and Insights → Optional.
func (t Tx) Essential(cats map[string]Category) bool {
	switch t.Need {
	case "must":
		return true
	case "optional":
		return false
	}
	return cats[t.Category].Essential
}

// SetNeed marks an expense a must or optional ("" clears the mark, back to
// its category's flag). Only this changes the mark, so saving the
// transaction from the editor, a bulk edit or a bank update never drops it.
func SetNeed(e interface {
	execer
	querier
}, id int64, need string) error {
	if need != "" && need != "must" && need != "optional" {
		return errors.New("mark it must or optional")
	}
	res, err := e.Exec(`UPDATE transactions SET need=?, updated_at=? WHERE id=? AND kind='expense'`, need, db.Now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var kind string
		if err := e.QueryRow(`SELECT kind FROM transactions WHERE id=?`, id).Scan(&kind); err != nil {
			return sql.ErrNoRows
		}
		return errors.New("only an expense can be a must or optional")
	}
	return nil
}

// ByIDs reads the given transactions in one query (unknown ids are left
// out). The goal list reads planned one-offs' matched payments this way.
func ByIDs(q querier, ids []int64) (map[int64]*Tx, error) {
	out := map[int64]*Tx{}
	for len(ids) > 0 {
		n := min(len(ids), 500)
		chunk := ids[:n]
		ids = ids[n:]
		args := make([]any, len(chunk))
		marks := make([]string, len(chunk))
		for i, id := range chunk {
			args[i], marks[i] = id, "?"
		}
		rows, err := q.Query(`SELECT `+txCols+` FROM transactions WHERE id IN (`+strings.Join(marks, ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			t, err := scanTx(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out[t.ID] = &t
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
