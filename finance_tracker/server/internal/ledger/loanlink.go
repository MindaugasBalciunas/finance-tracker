package ledger

import (
	"encoding/json"
	"regexp"
	"strings"

	"ft/internal/merchant"
)

// LinkLoan points a principal repayment that has no destination at the loan
// it repays, so the loan's balance moves when the row is saved. SEB's PSD2
// rows read only "SEB": the bank classifier can't tell principal from
// interest, the ledger's history then files the principal as transfer.debt,
// and nothing set the loan, so from Oct 2026 the mortgage stayed at the
// month before until it was linked by hand. The loan is the one active loan
// whose lender (or institution) is named in the merchant or note, as a
// whole word; none or several and the row is left as it is. transfer.debt
// also pays people back (Evelina, 2025), which name no lender and stay
// unlinked. Reports whether it linked one.
func LinkLoan(q querier, t *Tx) bool {
	if t.Kind != "transfer" || t.Category != "transfer.debt" || t.ToAccountID != "" {
		return false
	}
	text := merchant.Fold(t.Merchant + " " + t.Note)
	if strings.TrimSpace(text) == "" {
		return false
	}
	rows, err := q.Query(`SELECT id, institution, details FROM accounts WHERE kind='loan' AND archived=0`)
	if err != nil {
		return false
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var id, inst, raw string
		if rows.Scan(&id, &inst, &raw) != nil || id == t.AccountID {
			continue
		}
		var d LoanDetails
		json.Unmarshal([]byte(raw), &d)
		for _, name := range []string{d.Lender, inst} {
			if NamesWord(text, merchant.Fold(strings.TrimSpace(name))) {
				found = append(found, id)
				break
			}
		}
	}
	if len(found) != 1 {
		return false
	}
	t.ToAccountID = found[0]
	return true
}

// NamesWord: name appears in text as a whole word ("SEB" in "SEB BANKAS",
// not in "SEBASTIAN").
func NamesWord(text, name string) bool {
	if name == "" {
		return false
	}
	return regexp.MustCompile(`(^|[^\pL\pN])` + regexp.QuoteMeta(name) + `([^\pL\pN]|$)`).MatchString(text)
}
