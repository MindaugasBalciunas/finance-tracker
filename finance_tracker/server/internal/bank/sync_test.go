package bank_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"ft/internal/bank"
	"ft/internal/bank/openbanking"
	"ft/internal/db"
	"ft/internal/entry"
	"ft/internal/ledger"
	"ft/internal/money"
	. "ft/internal/testutil"
	"ft/internal/wealth"
)

// fakeBank serves the Enable Banking endpoints a sync uses.
type fakeBank struct {
	mu       sync.Mutex
	booked   map[string][]openbanking.Transaction // uid → rows
	pending  map[string][]openbanking.Transaction
	balances map[string]string
	expired  bool
}

func (f *fakeBank) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		w.WriteHeader(401)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	parts := strings.Split(r.URL.Path, "/")
	switch {
	case r.URL.Path == "/aspsps":
		json.NewEncoder(w).Encode(map[string]any{"aspsps": []map[string]any{{"name": "Swedbank", "country": "LT"}}})
	case len(parts) == 4 && parts[1] == "accounts" && parts[3] == "transactions":
		if f.expired {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":"EXPIRED_SESSION","message":"expired"}`))
			return
		}
		rows := f.booked[parts[2]]
		if r.URL.Query().Get("transaction_status") == "PDNG" {
			rows = f.pending[parts[2]]
		}
		json.NewEncoder(w).Encode(map[string]any{"transactions": rows})
	case len(parts) == 4 && parts[1] == "accounts" && parts[3] == "balances":
		json.NewEncoder(w).Encode(map[string]any{"balances": []map[string]any{{"balance_type": "ITBD", "balance_amount": map[string]string{"currency": "EUR", "amount": f.balances[parts[2]]}}}})
	default:
		w.WriteHeader(404)
	}
}

func card(ref, status, date, amount, merchant string) openbanking.Transaction {
	d, _ := time.Parse("2006-01-02", date)
	return openbanking.Transaction{EntryReference: ref, Status: status, CreditDebitIndicator: "DBIT", BookingDate: date,
		TransactionAmount:     openbanking.Amount{Currency: "EUR", Amount: amount},
		RemittanceInformation: []string{"PIRKINYS 516793******2669 " + d.Format("02.01.06") + " 12:00 " + amount + " EUR (1) " + merchant + "/X-1 " + merchant + " Vilnius"}}
}

func setup(t *testing.T) (*sql.DB, *bank.Service, *fakeBank) {
	d := DB(t)
	fb := &fakeBank{booked: map[string][]openbanking.Transaction{}, pending: map[string][]openbanking.Transaction{}, balances: map[string]string{"u1": "1000.00", "u2": "250.50"}}
	srv := httptest.NewServer(http.HandlerFunc(fb.handler))
	t.Cleanup(srv.Close)
	old := openbanking.BaseURL
	openbanking.BaseURL = srv.URL
	t.Cleanup(func() { openbanking.BaseURL = old })

	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	bank.SaveSettings(d, bank.Settings{ApplicationID: "app", PrivateKeyPEM: string(pemKey), RedirectURL: "https://x/", OwnerNames: []string{"MINDAUGAS BALCIUNAS"}})
	now := db.Now()
	d.Exec(`INSERT INTO bank_connections(id,aspsp_name,session_id,status,valid_until,created_at,updated_at) VALUES(1,'Swedbank','s1','authorized',?,?,?)`,
		time.Now().Add(90*24*time.Hour).UTC().Format(time.RFC3339), now, now)
	d.Exec(`INSERT INTO bank_accounts(id,connection_id,identification_hash,uid,iban,display_name,account_id,created_at,updated_at) VALUES(1,1,'h1','u1','LT1','Main','swed',?,?)`, now, now)
	d.Exec(`INSERT INTO bank_accounts(id,connection_id,identification_hash,uid,iban,display_name,account_id,created_at,updated_at) VALUES(2,1,'h2','u2','LT2','Second','swed',?,?)`, now, now)
	return d, &bank.Service{DB: d}, fb
}

func today(off int) string { return time.Now().AddDate(0, 0, off).Format("2006-01-02") }

func inbox(t *testing.T, s *bank.Service, state string) []bank.InboxRow {
	rows, err := s.Inbox(state)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestSyncStagesIdempotentlyAndAppliesBalances(t *testing.T) {
	d, s, fb := setup(t)
	fb.booked["u1"] = []openbanking.Transaction{card("a", "BOOK", today(-2), "23.40", "LIDL"), card("b", "BOOK", today(-1), "9.99", "WOLT")}
	res, err := s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 2 || res.Failed != 0 || len(inbox(t, s, "open")) != 2 {
		t.Fatalf("%+v", res)
	}
	// Both bank accounts feed "swed": the balance sheet gets their sum, today.
	book, _ := wealth.LoadBook(d)
	if p, ok := book.At("swed", today(0)); !ok || p.Value != E(1250.50) || p.Source != "bank" {
		t.Fatalf("bank balance %+v", p)
	}
	// Re-sync: nothing new.
	res, _ = s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	if res.New != 0 || len(inbox(t, s, "open")) != 2 {
		t.Fatalf("resync %+v", res)
	}
}

func TestDismissedStaysDismissedAndCommitMarksDuplicate(t *testing.T) {
	d, s, fb := setup(t)
	fb.booked["u1"] = []openbanking.Transaction{card("a", "BOOK", today(-2), "23.40", "LIDL"), card("b", "BOOK", today(-1), "9.99", "WOLT")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	rows := inbox(t, s, "open")
	var lidl, wolt bank.InboxRow
	for _, r := range rows {
		if r.Merchant == "Lidl" {
			lidl = r
		} else {
			wolt = r
		}
	}
	s.SetState([]int64{wolt.ID}, "dismissed")
	cat := "food.groceries"
	if _, err := s.Update(lidl.ID, bank.Edit{Category: &cat}); err != nil {
		t.Fatal(err)
	}
	res, err := s.Commit([]int64{lidl.ID})
	if err != nil || len(res.Imported) != 1 {
		t.Fatal(res, err)
	}
	tx, _ := ledger.Get(d, res.Imported[0])
	if tx.Category != "food.groceries" || tx.ExternalID != "eb:1:a" || tx.Source != "bank" || tx.AccountID != "swed" {
		t.Fatalf("%+v", tx)
	}
	// Committing again is a no-op with a note.
	again, _ := s.Commit([]int64{lidl.ID})
	if len(again.Imported) != 0 || again.Skipped != 1 {
		t.Fatal(again)
	}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	if len(inbox(t, s, "open")) != 0 {
		t.Fatal("dismissed or imported rows came back")
	}
	if len(inbox(t, s, "dismissed")) != 1 {
		t.Fatal("dismissal lost")
	}
	// Restore brings it back.
	s.SetState([]int64{wolt.ID}, "open")
	if len(inbox(t, s, "open")) != 1 {
		t.Fatal("restore")
	}
}

func TestReservationSupersededOrReleased(t *testing.T) {
	d, s, fb := setup(t)
	st := bank.LoadSettings(d)
	st.KeepReservedInInbox = true // the review-first path
	bank.SaveSettings(d, st)
	fb.pending["u1"] = []openbanking.Transaction{card("hold-1", "PDNG", today(-3), "60.00", "NESTE"), card("hold-2", "PDNG", today(-3), "15.00", "CAFE")}
	res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	if res.Pending != 2 {
		t.Fatalf("%+v", res)
	}
	// Kept in the inbox: nothing reached the ledger on its own.
	rows := inbox(t, s, "open")
	if res.ReservedAdded != 0 || len(rows) != 2 {
		t.Fatalf("review-first: %+v", res)
	}
	// The fuel hold books for a different amount under a new reference; the
	// café hold disappears.
	var holdID int64
	for _, r := range rows {
		if r.RawPayee == "NESTE" {
			holdID = r.ID
		}
	}
	tags := []string{"car"}
	s.Update(holdID, bank.Edit{Tags: &tags})
	fb.pending["u1"] = nil
	fb.booked["u1"] = []openbanking.Transaction{card("book-1", "BOOK", today(-1), "58.20", "NESTE")}
	res, _ = s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	if res.Superseded != 1 || res.Released != 1 || res.New != 1 {
		t.Fatalf("%+v", res)
	}
	open := inbox(t, s, "open")
	if len(open) != 1 || open[0].Amount != E(58.20) || len(open[0].Tags) == 0 || open[0].Tags[0] != "car" {
		t.Fatalf("booking inherits the edits made on its hold: %+v", open)
	}
}

func TestLinksToHandEnteredTransaction(t *testing.T) {
	d, s, fb := setup(t)
	mine := Tx(t, d, ledger.Tx{Date: today(-2), Amount: E(23.40), Category: "food.groceries", Merchant: "Lidl", Note: "weekly shop", AccountID: "swed"})
	fb.booked["u1"] = []openbanking.Transaction{card("a", "BOOK", today(-2), "23.40", "LIDL")}
	res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	if res.AutoLinked != 1 || len(inbox(t, s, "open")) != 0 {
		t.Fatalf("certain match must auto-link: %+v", res)
	}
	got, _ := ledger.Get(d, mine.ID)
	if got.ExternalID != "eb:1:a" || got.Note != "weekly shop" {
		t.Fatalf("the hand-entered row keeps its fields and gains the bank id: %+v", got)
	}
	// Unlink returns the row to the inbox.
	imp := inbox(t, s, "imported")
	if err := s.Unlink(imp[0].ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := ledger.Get(d, mine.ID); got.ExternalID != "" {
		t.Error("unlink kept the bank id")
	}
	if open := inbox(t, s, "open"); len(open) != 1 || open[0].Match == nil {
		t.Fatalf("back in the inbox with the match suggested: %+v", open)
	}
}

func TestAmbiguousMatchIsOnlySuggested(t *testing.T) {
	d, s, fb := setup(t)
	Tx(t, d, ledger.Tx{Date: today(-2), Amount: E(10), Category: "food", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: today(-3), Amount: E(10), Category: "food", AccountID: "swed"})
	fb.booked["u1"] = []openbanking.Transaction{card("a", "BOOK", today(-2), "10.00", "KIOSK")}
	res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	if res.AutoLinked != 0 {
		t.Fatal("two candidates: never auto-link")
	}
	if open := inbox(t, s, "open"); open[0].Match == nil || open[0].Preticked() {
		t.Fatal("suggested, not preticked")
	}
}

func TestRulesAndHistoryRefineProposals(t *testing.T) {
	d, s, fb := setup(t)
	Tx(t, d, ledger.Tx{Date: today(-40), Amount: E(5), Category: "food.coffee", Merchant: "Caffeine", AccountID: "swed"})
	r := ledger.Rule{Pattern: "caffeine", AddTags: []string{"work"}, Enabled: true}
	ledger.SaveRule(d, &r)
	fb.booked["u1"] = []openbanking.Transaction{card("a", "BOOK", today(-1), "4.50", "CAFFEINE")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	open := inbox(t, s, "open")
	if open[0].Category != "food.coffee" || open[0].Guessed || len(open[0].Tags) != 1 {
		t.Fatalf("history category + rule tags: %+v", open[0])
	}
}

func TestExpiredConsentReported(t *testing.T) {
	d, s, fb := setup(t)
	fb.expired = true
	res, err := s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	// The first account learns the consent is dead; the second is skipped
	// with a reason rather than failing again.
	if err != nil || res.Failed != 1 || res.Accounts[1].Skipped == "" {
		t.Fatalf("%+v %v", res, err)
	}
	var status string
	d.QueryRow(`SELECT status FROM bank_connections WHERE id=1`).Scan(&status)
	if status != "expired" {
		t.Fatal(status)
	}
	res, _ = s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	if res.Accounts[0].Skipped == "" {
		t.Fatal("expired connection skipped with a reason")
	}
}

func TestNotConfigured(t *testing.T) {
	d := DB(t)
	s := &bank.Service{DB: d}
	if _, err := s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0); err != bank.ErrNotConfigured {
		t.Fatal(err)
	}
	if bank.LoadSettings(d).ConsentDays != 180 {
		t.Error("defaults")
	}
}

// Default: reservations go straight into the ledger as pending, the booking
// settles the same transaction (owner's edits kept), a release removes it.
func TestReservationsAddedSettledReleased(t *testing.T) {
	d, s, fb := setup(t)
	fb.pending["u1"] = []openbanking.Transaction{card("hold-1", "PDNG", today(-3), "60.00", "NESTE"), card("hold-2", "PDNG", today(-3), "15.00", "CAFE")}
	res, err := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	if err != nil {
		t.Fatal(err)
	}
	pending, _ := ledger.All(d, ledger.Filter{})
	if res.ReservedAdded != 2 || len(pending) != 2 || !pending[0].Pending || !pending[1].Pending {
		t.Fatalf("reservations should be in the ledger at once: %+v / %+v", res, pending)
	}
	var fuel ledger.Tx
	for _, x := range pending {
		if x.Amount == E(60) {
			fuel = x
		}
	}
	// The owner files the fuel hold while it is pending.
	fuel.Category, fuel.Tags = "transport.fuel", []string{"car"}
	if err := ledger.Update(d, &fuel); err != nil {
		t.Fatal(err)
	}
	// It books for less under a new reference; the café hold is released.
	fb.pending["u1"] = nil
	fb.booked["u1"] = []openbanking.Transaction{card("book-1", "BOOK", today(-1), "58.20", "NESTE")}
	res, err = s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	if err != nil {
		t.Fatal(err)
	}
	all, _ := ledger.All(d, ledger.Filter{})
	if res.Settled != 1 || res.Released != 1 || len(all) != 1 {
		t.Fatalf("settle + release: %+v / %+v", res, all)
	}
	got := all[0]
	if got.ID != fuel.ID || got.Pending || got.Amount != E(58.20) || got.Date != today(-1) || got.Category != "transport.fuel" || len(got.Tags) != 1 {
		t.Fatalf("booking settles the same transaction, keeping edits: %+v", got)
	}
	if n := len(inbox(t, s, "open")); n != 0 {
		t.Fatalf("nothing left to review, got %d", n)
	}
	// A later sync changes nothing.
	res, _ = s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	if again, _ := ledger.All(d, ledger.Filter{}); len(again) != 1 || res.New != 0 {
		t.Fatalf("idempotent: %+v %+v", res, again)
	}
}

// Deleting a pending transaction dismisses its reservation (sync must not add
// it back), and when it later books the booking waits in the inbox rather
// than vanishing into a transaction that no longer exists.
func TestDeletedReservationStaysGoneAndBookingSurvives(t *testing.T) {
	d, s, fb := setup(t)
	fb.pending["u1"] = []openbanking.Transaction{card("hold-9", "PDNG", today(-2), "42.00", "NESTE")}
	if res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0); res.ReservedAdded != 1 {
		t.Fatalf("%+v", res)
	}
	txs, _ := ledger.All(d, ledger.Filter{})
	if err := entry.Do(d, func(tx *sql.Tx) error { return entry.Delete(tx, txs[0].ID) }); err != nil {
		t.Fatal(err)
	}
	// Still reserved at the bank: not re-added.
	res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	if again, _ := ledger.All(d, ledger.Filter{}); len(again) != 0 || res.ReservedAdded != 0 {
		t.Fatalf("a deleted reservation came back: %+v %+v", res, again)
	}
	// It books: the booking is staged for review, not lost.
	fb.pending["u1"] = nil
	fb.booked["u1"] = []openbanking.Transaction{card("book-9", "BOOK", today(-1), "42.00", "NESTE")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	open := inbox(t, s, "open")
	if len(open) != 1 || open[0].Pending || open[0].Amount != E(42) {
		t.Fatalf("booking should wait in the inbox: %+v", open)
	}
}

func TestBookedTransferMovesAnUnsyncedOwnAccount(t *testing.T) {
	d, s, fb := setup(t)
	Bal(t, d, "revolut", today(-5), 100)
	fb.booked["u1"] = []openbanking.Transaction{card("t1", "BOOK", today(-1), "40.00", "REVOLUT TOP UP")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0)
	rows := inbox(t, s, "open")
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	kind, to, cat := "transfer", "revolut", "transfer.internal"
	if _, err := s.Update(rows[0].ID, bank.Edit{Kind: &kind, ToAccountID: &to, Category: &cat}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit([]int64{rows[0].ID}); err != nil {
		t.Fatal(err)
	}
	book, _ := wealth.LoadBook(d)
	if p, _ := book.At("revolut", today(0)); p.Value != E(140) {
		t.Fatalf("Revolut should hold the €40 moved in: %+v", p)
	}
	// The synced side keeps whatever its bank states.
	if p, _ := book.At("swed", today(-1)); p.Source == "manual" {
		t.Fatalf("synced account moved by hand: %+v", p)
	}
}

// The bank rewrites the payee when it books a card payment. The reservation
// in the ledger must still be settled in place — never dropped and re-added —
// and a split made while it was pending must still add up to the charge.
func TestBookingSettlesReservationDespiteNewPayeeText(t *testing.T) {
	d, s, fb := setup(t)
	fb.pending["u1"] = []openbanking.Transaction{
		card("h-yt", "PDNG", today(-2), "10.99", "WLGOOGLE Dublin"),
		card("h-park", "PDNG", today(-2), "2.80", "UNIPARK VL"),
		card("h-norfa", "PDNG", today(-1), "38.00", "NORFA BT"),
	}
	if res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0); res.ReservedAdded != 3 {
		t.Fatalf("%+v", res)
	}
	all, _ := ledger.All(d, ledger.Filter{})
	ids := map[money.Cents]int64{}
	for _, x := range all {
		ids[x.Amount] = x.ID
	}
	yt, _ := ledger.Get(d, ids[E(10.99)])
	yt.Category, yt.Merchant = "subscriptions.media", "YouTube Premium"
	ledger.Update(d, &yt)
	if _, err := ledger.Split(d, ids[E(38)], []ledger.SplitPart{{Amount: E(13.99), Category: "kids.general", Note: "water bottle"}}); err != nil {
		t.Fatal(err)
	}
	// Booked two days later under different payee text.
	fb.pending["u1"] = nil
	fb.booked["u1"] = []openbanking.Transaction{
		card("b-yt", "BOOK", today(0), "10.99", "YOUTUBEPREM D02"),
		card("b-park", "BOOK", today(0), "2.80", "UNIPARK LT"),
		card("b-norfa", "BOOK", today(0), "38.00", "NORFA BT"),
	}
	res, err := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Settled != 3 || res.Released != 0 || len(inbox(t, s, "open")) != 0 {
		t.Fatalf("all three settle in place: %+v open=%d", res, len(inbox(t, s, "open")))
	}
	got, _ := ledger.Get(d, yt.ID)
	if got.Pending || got.Category != "subscriptions.media" || got.Merchant != "YouTube Premium" {
		t.Fatalf("same row, edits kept: %+v", got)
	}
	parent, _ := ledger.Get(d, ids[E(38)])
	var total money.Cents
	after, _ := ledger.All(d, ledger.Filter{})
	for _, x := range after {
		if x.ID == parent.ID || x.SplitOf == parent.ID {
			total += x.Amount
		}
	}
	if parent.Pending || parent.Amount != E(24.01) || total != E(38) {
		t.Fatalf("split parts must still add up to the charge: parent %v total %v", parent.Amount, total)
	}
}

// A top-up the bank lists as reserved has already left: the unsynced
// account it went to (Revolut, the mortgage) moves at once. The booking
// then moves it only by what changed, and a release gives it back. Settling
// used to skip balances entirely, so the owner had to fix Revolut and the
// mortgage by hand after every top-up and instalment.
func TestReservedTransferMovesUnsyncedAccountOnce(t *testing.T) {
	newHolds(t)
	d, s, fb := setup(t)
	Bal(t, d, "revolut", today(-5), 100)
	revolut := func() money.Cents {
		book, _ := wealth.LoadBook(d)
		p, _ := book.At("revolut", "2099-12-31")
		return p.Value
	}
	fb.pending["u1"] = []openbanking.Transaction{card("hold-a", "PDNG", today(-2), "40.00", "REVOLUT"), card("hold-b", "PDNG", today(-2), "25.00", "REVOLUT")}
	if res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0); res.ReservedAdded != 2 {
		t.Fatalf("%+v", res)
	}
	txs, _ := ledger.All(d, ledger.Filter{})
	for _, cur := range txs {
		next := cur
		next.Kind, next.Category, next.ToAccountID = "transfer", "transfer.internal", "revolut"
		if err := entry.Do(d, func(tx *sql.Tx) error { return entry.Update(tx, cur, &next) }); err != nil {
			t.Fatal(err)
		}
	}
	if got := revolut(); got != E(165) {
		t.Fatalf("reserved top-ups should reach Revolut at once: %v", got)
	}
	// €40 books unchanged, €25 is released.
	fb.pending["u1"] = nil
	fb.booked["u1"] = []openbanking.Transaction{card("book-a", "BOOK", today(-1), "40.00", "REVOLUT")}
	res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	if res.Settled != 1 || res.Released != 1 {
		t.Fatalf("%+v", res)
	}
	if got := revolut(); got != E(140) {
		t.Fatalf("booking must not count the top-up twice, release gives back: %v", got)
	}
}

// A booking for a different amount moves the account by the difference.
func TestSettledTransferMovesByTheDifference(t *testing.T) {
	newHolds(t)
	d, s, fb := setup(t)
	Bal(t, d, "revolut", today(-5), 100)
	fb.pending["u1"] = []openbanking.Transaction{card("hold-c", "PDNG", today(-2), "40.00", "REVOLUT")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	txs, _ := ledger.All(d, ledger.Filter{})
	next := txs[0]
	next.Kind, next.Category, next.ToAccountID = "transfer", "transfer.internal", "revolut"
	if err := entry.Do(d, func(tx *sql.Tx) error { return entry.Update(tx, txs[0], &next) }); err != nil {
		t.Fatal(err)
	}
	fb.pending["u1"] = nil
	fb.booked["u1"] = []openbanking.Transaction{card("book-c", "BOOK", today(-1), "40.20", "REVOLUT")}
	if res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0); res.Settled != 1 {
		t.Fatalf("%+v", res)
	}
	book, _ := wealth.LoadBook(d)
	if p, _ := book.At("revolut", "2099-12-31"); p.Value != E(140.20) {
		t.Fatalf("Revolut should hold €140.20: %+v", p)
	}
}

// A reservation added before reservations moved balances moved nothing,
// and the owner set the balance by hand. Its booking must leave that alone.
func TestSettlingAnOldReservationKeepsTheHandSetBalance(t *testing.T) {
	d, s, fb := setup(t)
	fb.pending["u1"] = []openbanking.Transaction{card("hold-d", "PDNG", today(-2), "110.00", "REVOLUT")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	txs, _ := ledger.All(d, ledger.Filter{})
	// As the old code left it: re-filed as a transfer straight in the table.
	if _, err := d.Exec(`UPDATE transactions SET kind='transfer', category='transfer.internal', to_account_id='revolut' WHERE id=?`, txs[0].ID); err != nil {
		t.Fatal(err)
	}
	Bal(t, d, "revolut", today(-2), 26.07)
	fb.pending["u1"] = nil
	fb.booked["u1"] = []openbanking.Transaction{card("book-d", "BOOK", today(-1), "110.00", "REVOLUT")}
	if res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0); res.Settled != 1 {
		t.Fatalf("%+v", res)
	}
	book, _ := wealth.LoadBook(d)
	if p, _ := book.At("revolut", "2099-12-31"); p.Value != E(26.07) {
		t.Fatalf("the hand-set €26.07 must stay: %+v", p)
	}
}

// newHolds runs a test as after HoldsMoveSince, whatever today's date.
func newHolds(t *testing.T) {
	old := wealth.HoldsMoveSince
	wealth.HoldsMoveSince = "2000-01-01T00:00:00Z"
	t.Cleanup(func() { wealth.HoldsMoveSince = old })
}

// heldTopUp syncs one €40 reservation and files it as a top-up to Revolut.
func heldTopUp(t *testing.T, d *sql.DB, s *bank.Service, fb *fakeBank, ref string) ledger.Tx {
	t.Helper()
	fb.pending["u1"] = []openbanking.Transaction{card(ref, "PDNG", today(-3), "40.00", "REVOLUT")}
	s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0)
	txs, _ := ledger.All(d, ledger.Filter{})
	next := txs[0]
	next.Kind, next.Category, next.ToAccountID = "transfer", "transfer.internal", "revolut"
	if err := entry.Do(d, func(tx *sql.Tx) error { return entry.Update(tx, txs[0], &next) }); err != nil {
		t.Fatal(err)
	}
	got, _ := ledger.Get(d, next.ID)
	return got
}

func revolutNow(d *sql.DB) money.Cents {
	book, _ := wealth.LoadBook(d)
	p, _ := book.At("revolut", "2099-12-31")
	return p.Value
}

// A release gives the money back even when Revolut was recorded after the
// reservation's day — the reversal used to be skipped then.
func TestReleaseAfterALaterBalanceGivesBack(t *testing.T) {
	newHolds(t)
	d, s, fb := setup(t)
	Bal(t, d, "revolut", today(-5), 100)
	heldTopUp(t, d, s, fb, "hold-r")
	Bal(t, d, "revolut", today(-1), 130) // the owner records it later (€10 spent meanwhile)
	fb.pending["u1"] = nil
	if res, _ := s.SyncAll(context.Background(), openbanking.PSU{}, 7, 0); res.Released != 1 {
		t.Fatalf("%+v", res)
	}
	if got := revolutNow(d); got != E(90) {
		t.Fatalf("the €40 never arrived: want €90, got %v", got)
	}
}

// Deleting a reserved top-up gives back what it moved; deleting or editing
// one from before reservations moved balances leaves the hand-set value.
func TestDeletingHoldsNewAndOld(t *testing.T) {
	newHolds(t)
	d, s, fb := setup(t)
	Bal(t, d, "revolut", today(-5), 100)
	hold := heldTopUp(t, d, s, fb, "hold-x")
	if got := revolutNow(d); got != E(140) {
		t.Fatalf("reserved top-up: %v", got)
	}
	if err := entry.Do(d, func(tx *sql.Tx) error { return entry.Delete(tx, hold.ID) }); err != nil {
		t.Fatal(err)
	}
	if got := revolutNow(d); got != E(100) {
		t.Fatalf("delete gives it back: %v", got)
	}

	old := heldTopUp(t, d, s, fb, "hold-y") // moves Revolut to €140
	d.Exec(`UPDATE transactions SET created_at='2026-01-01T00:00:00Z' WHERE id=?`, old.ID)
	wealth.HoldsMoveSince = "2026-11-21T00:00:00Z"
	Bal(t, d, "revolut", today(0), 77) // the owner's own figure
	old, _ = ledger.Get(d, old.ID)
	next := old
	next.Amount = E(45)
	if err := entry.Do(d, func(tx *sql.Tx) error { return entry.Update(tx, old, &next) }); err != nil {
		t.Fatal(err)
	}
	if err := entry.Do(d, func(tx *sql.Tx) error { return entry.Delete(tx, old.ID) }); err != nil {
		t.Fatal(err)
	}
	if got := revolutNow(d); got != E(77) {
		t.Fatalf("an old reservation must leave the hand-set €77: %v", got)
	}
}

// An IBAN saved on a brokerage account reaches the classifier with that
// account's kind: a top-up from the synced checking account is proposed as
// invested, not as a cash shuffle.
func TestOwnIBANOnBrokerageProposesInvest(t *testing.T) {
	d, s, fb := setup(t)
	if _, err := d.Exec(`UPDATE accounts SET details='{"iban":"LT99 0000 0000 0000 0001"}' WHERE id='ibkr'`); err != nil {
		t.Fatal(err)
	}
	tx := openbanking.Transaction{EntryReference: "own1", Status: "BOOK", CreditDebitIndicator: "DBIT", BookingDate: today(-1),
		TransactionAmount: openbanking.Amount{Currency: "EUR", Amount: "250.00"}, RemittanceInformation: []string{"Pervedimas"}}
	tx.Creditor.Name = "Somebody"
	tx.CreditorAccount.IBAN = "LT990000000000000001"
	fb.booked["u1"] = []openbanking.Transaction{tx}
	if _, err := s.SyncAll(context.Background(), openbanking.PSU{}, 0, 0); err != nil {
		t.Fatal(err)
	}
	rows := inbox(t, s, "open")
	if len(rows) != 1 || rows[0].Kind != "transfer" || rows[0].Category != "transfer.invest" || rows[0].ToAccountID != "ibkr" {
		t.Fatalf("want a transfer.invest to ibkr, got %+v", rows)
	}
}
