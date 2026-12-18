package bank_test

import (
	"context"
	"testing"

	"ft/internal/bank"
	"ft/internal/bank/openbanking"
	"ft/internal/ledger"
	"ft/internal/wealth"

	. "ft/internal/testutil"
)

// sebLeg is a leg of SEB's monthly instalment as PSD2 sends it: creditor
// "SEB" and nothing that says interest or principal.
func sebLeg(ref, date, amount string) openbanking.Transaction {
	return openbanking.Transaction{EntryReference: ref, Status: "BOOK", CreditDebitIndicator: "DBIT", BookingDate: date,
		TransactionAmount: openbanking.Amount{Currency: "EUR", Amount: amount}, Creditor: openbanking.PartyName{Name: "SEB"}}
}

// The 17 Dec 2026 instalment: €499.80 principal + €861.86 interest =
// €1,361.66. History says Seb is mortgage interest, which filed both legs as
// interest and left the mortgage where it was. The pair must split, the
// principal must go into the loan, and committing it must lower what's owed.
func TestSEBInstalmentSplitsIntoPrincipalAndInterest(t *testing.T) {
	d, s, fb := setup(t)
	d.Exec(`UPDATE accounts SET institution='SEB' WHERE id='mortgage'`)
	Bal(t, d, "mortgage", today(-30), -261630.22)
	Tx(t, d, ledger.Tx{Date: today(-60), Amount: E(834.80), Category: "housing.mortgage_interest", Merchant: "Seb", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: today(-90), Amount: E(922.71), Category: "housing.mortgage_interest", Merchant: "Seb", AccountID: "swed"})
	fb.booked["u1"] = []openbanking.Transaction{sebLeg("p", today(-1), "499.80"), sebLeg("i", today(-1), "861.86")}
	if _, err := s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0); err != nil {
		t.Fatal(err)
	}
	rows := inbox(t, s, "open")
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	var ids []int64
	for _, r := range rows {
		ids = append(ids, r.ID)
		switch r.Amount {
		case E(499.80):
			if r.Kind != "transfer" || r.Category != "transfer.debt" || r.ToAccountID != "mortgage" || r.Guessed {
				t.Fatalf("principal: %+v", r)
			}
		case E(861.86):
			if r.Kind != "expense" || r.Category != "housing.mortgage_interest" || r.ToAccountID != "" || r.Guessed {
				t.Fatalf("interest: %+v", r)
			}
		}
	}
	if _, err := s.Commit(ids); err != nil {
		t.Fatal(err)
	}
	book, _ := wealth.LoadBook(d)
	if p, _ := book.At("mortgage", today(0)); p.Value != E(-261130.42) {
		t.Fatalf("mortgage should drop by the principal: %v", p.Value)
	}
}

// A lone SEB debit, or two that don't add up to the payment (a fee beside
// the interest), stays as the classifier and history read it.
func TestSEBDebitsThatAreNotTheInstalmentAreLeftAlone(t *testing.T) {
	d, s, fb := setup(t)
	d.Exec(`UPDATE accounts SET institution='SEB' WHERE id='mortgage'`)
	Bal(t, d, "mortgage", today(-30), -261630.22)
	fb.booked["u1"] = []openbanking.Transaction{sebLeg("f", today(-1), "2.50"), sebLeg("i", today(-1), "861.86")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	for _, r := range inbox(t, s, "open") {
		if r.Kind == "transfer" || r.ToAccountID != "" {
			t.Fatalf("paired a non-instalment: %+v", r)
		}
	}
}

// A principal row that history filed as transfer.debt with no loan (how the
// 17 Dec row arrived) is linked to the loan whose lender it names, at commit.
func TestCommittedPrincipalReachesTheLenderLoan(t *testing.T) {
	d, s, fb := setup(t)
	d.Exec(`UPDATE accounts SET institution='SEB' WHERE id='mortgage'`)
	Bal(t, d, "mortgage", today(-30), -1000)
	fb.booked["u1"] = []openbanking.Transaction{sebLeg("p", today(-1), "100.00")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	rows := inbox(t, s, "open")
	kind, cat := "transfer", "transfer.debt"
	if _, err := s.Update(rows[0].ID, bank.Edit{Kind: &kind, Category: &cat}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit([]int64{rows[0].ID}); err != nil {
		t.Fatal(err)
	}
	book, _ := wealth.LoadBook(d)
	if p, _ := book.At("mortgage", today(0)); p.Value != E(-900) {
		t.Fatalf("mortgage %v", p.Value)
	}
}

func legs(t *testing.T, s *bank.Service, state string) (principal, interest []bank.InboxRow) {
	t.Helper()
	for _, r := range inbox(t, s, state) {
		if r.Kind == "transfer" && r.Category == "transfer.debt" && r.ToAccountID == "mortgage" {
			principal = append(principal, r)
		} else if r.Category == "housing.mortgage_interest" {
			interest = append(interest, r)
		}
	}
	return
}

// After the 17 Feb 2027 reset the instalment grows (€1,361.66 → about
// €1,416.58) before the saved payment is updated: the legs must still split.
func TestSEBInstalmentSplitsAfterARateResetWithAStalePayment(t *testing.T) {
	d, s, fb := setup(t)
	d.Exec(`UPDATE accounts SET institution='SEB' WHERE id='mortgage'`)
	Bal(t, d, "mortgage", today(-30), -261130.42)
	fb.booked["u1"] = []openbanking.Transaction{sebLeg("p", today(-1), "455.00"), sebLeg("i", today(-1), "961.58")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	p, i := legs(t, s, "open")
	if len(p) != 1 || p[0].Amount != E(455) || len(i) != 1 || i[0].Amount != E(961.58) {
		t.Fatalf("principal %+v interest %+v", p, i)
	}
}

// With no rate saved, interest can't be told from principal: nothing is
// moved into the loan on a guess.
func TestNoLoanRateMeansNoSplit(t *testing.T) {
	d, s, fb := setup(t)
	d.Exec(`UPDATE accounts SET institution='SEB', details=json_set(details,'$.base_rate',0,'$.margin',0) WHERE id='mortgage'`)
	Bal(t, d, "mortgage", today(-30), -261630.22)
	fb.booked["u1"] = []openbanking.Transaction{sebLeg("p", today(-1), "499.80"), sebLeg("i", today(-1), "861.86")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	if p, _ := legs(t, s, "open"); len(p) != 0 {
		t.Fatalf("split without a rate: %+v", p)
	}
}

// Reserved and booked legs of the same instalment in one fetch pair among
// themselves: the booked principal never ends up as interest.
func TestBookedAndReservedLegsPairSeparately(t *testing.T) {
	d, s, fb := setup(t)
	d.Exec(`UPDATE accounts SET institution='SEB' WHERE id='mortgage'`)
	Bal(t, d, "mortgage", today(-30), -261630.22)
	hp, hi := sebLeg("hp", today(-1), "499.80"), sebLeg("hi", today(-1), "861.86")
	hp.Status, hi.Status = "PDNG", "PDNG"
	fb.pending["u1"] = []openbanking.Transaction{hp, hi}
	fb.booked["u1"] = []openbanking.Transaction{sebLeg("p", today(-1), "499.80"), sebLeg("i", today(-1), "861.86")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	for _, state := range []string{"open", "superseded"} {
		for _, r := range inbox(t, s, state) {
			if (r.Amount == E(499.80)) != (r.Category == "transfer.debt" && r.ToAccountID == "mortgage") {
				t.Fatalf("%s row filed wrong: %+v", state, r)
			}
		}
	}
}

// Rows staged before the loan named its lender are re-proposed untouched on
// the next sync, and split then.
func TestUntouchedOpenLegsSplitOnTheNextSync(t *testing.T) {
	d, s, fb := setup(t)
	Bal(t, d, "mortgage", today(-30), -261630.22)
	Tx(t, d, ledger.Tx{Date: today(-60), Amount: E(834.80), Category: "housing.mortgage_interest", Merchant: "Seb", AccountID: "swed"})
	fb.booked["u1"] = []openbanking.Transaction{sebLeg("p", today(-1), "499.80"), sebLeg("i", today(-1), "861.86")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	if p, i := legs(t, s, "open"); len(p) != 0 || len(i) != 2 {
		t.Fatalf("before: both legs read as interest, got principal %+v interest %+v", p, i)
	}
	d.Exec(`UPDATE accounts SET institution='SEB' WHERE id='mortgage'`)
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	if p, i := legs(t, s, "open"); len(p) != 1 || len(i) != 1 {
		t.Fatalf("after: principal %+v interest %+v", p, i)
	}
}

// Paying a person back (transfer.debt naming no lender) stays unlinked.
func TestPersonalDebtRepaymentStaysUnlinkedAtCommit(t *testing.T) {
	d, s, fb := setup(t)
	d.Exec(`UPDATE accounts SET institution='SEB' WHERE id='mortgage'`)
	Bal(t, d, "mortgage", today(-30), -1000)
	leg := sebLeg("e", today(-1), "330.00")
	leg.Creditor.Name = "EVELINA"
	fb.booked["u1"] = []openbanking.Transaction{leg}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	rows := inbox(t, s, "open")
	kind, cat := "transfer", "transfer.debt"
	s.Update(rows[0].ID, bank.Edit{Kind: &kind, Category: &cat})
	if res, err := s.Commit([]int64{rows[0].ID}); err != nil || len(res.Imported) != 1 {
		t.Fatalf("commit %+v %v", res, err)
	}
	var to string
	if err := d.QueryRow(`SELECT COALESCE(to_account_id,'') FROM transactions WHERE external_id=?`, rows[0].ExternalID).Scan(&to); err != nil {
		t.Fatal(err)
	}
	book, _ := wealth.LoadBook(d)
	if p, _ := book.At("mortgage", today(0)); to != "" || p.Value != E(-1000) {
		t.Fatalf("to %q, mortgage %v", to, p.Value)
	}
}
