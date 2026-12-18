package ledger_test

import (
	"testing"

	"ft/internal/ledger"

	. "ft/internal/testutil"
)

func TestLinkLoanOnlyForTheLenderNamed(t *testing.T) {
	d := DB(t)
	d.Exec(`UPDATE accounts SET details=json_set(details,'$.lender','SEB') WHERE id='mortgage'`)
	cases := []struct {
		tx   ledger.Tx
		want string
	}{
		{ledger.Tx{Kind: "transfer", Category: "transfer.debt", AccountID: "seb", Merchant: "Seb", Note: "SEB"}, "mortgage"},
		{ledger.Tx{Kind: "transfer", Category: "transfer.debt", AccountID: "swed", Merchant: "Evelina"}, ""},                // paying a person back
		{ledger.Tx{Kind: "transfer", Category: "transfer.debt", AccountID: "swed", Merchant: "Sebastian"}, ""},              // not a whole word
		{ledger.Tx{Kind: "transfer", Category: "transfer.internal", AccountID: "swed", Merchant: "SEB"}, ""},                // not principal
		{ledger.Tx{Kind: "transfer", Category: "transfer.debt", AccountID: "swed", ToAccountID: "cash", Merchant: "SEB"}, "cash"}, // already chosen
	}
	for i, c := range cases {
		tx := c.tx
		ledger.LinkLoan(d, &tx)
		if tx.ToAccountID != c.want {
			t.Errorf("%d: to %q want %q", i, tx.ToAccountID, c.want)
		}
	}
}
