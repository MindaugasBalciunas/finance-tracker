package backup_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"ft/internal/backup"
	"ft/internal/db"
	"ft/internal/ledger"
	"ft/internal/plan"
	. "ft/internal/testutil"
)

func seed(t *testing.T, d *sql.DB) {
	Tx(t, d, ledger.Tx{Date: "2026-09-01", Amount: E(23.45), Category: "food.groceries", Merchant: "Lidl", AccountID: "swed", Tags: []string{"kids"}})
	Tx(t, d, ledger.Tx{Date: "2026-09-17", Amount: E(466.21), Category: "transfer.debt", AccountID: "seb", ToAccountID: "mortgage"})
	Bal(t, d, "swed", "2026-09-30", 1234.56)
	r := ledger.Rule{Pattern: "lidl", SetCategory: "food.groceries", AddTags: []string{"x"}, Enabled: true}
	ledger.SaveRule(d, &r)
	season := [12]float64{2, 2, 1.5, 1, 1, 0.5, 0.5, 0.5, 0.5, 0.5, 1, 1}
	b := plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(400), Season: &season}
	plan.Save(d, &b, "")
	if err := plan.SaveOverride(d, b.ID, "2027-03", E(500)); err != nil {
		t.Fatal(err)
	}
	d.Exec(`INSERT INTO settings(key,value) VALUES('ai','{"api_key":"sk-secret","model":"claude-opus-5-5","enabled":true}')`)
	d.Exec(`INSERT INTO settings(key,value) VALUES('auth','{"pin_hash":"h","enabled":true}')`)
	d.Exec(`INSERT INTO settings(key,value) VALUES('bank','{"private_key_pem":"PEM"}')`)
	d.Exec(`INSERT INTO settings(key,value) VALUES('ai_context','"brief"')`)
	d.Exec(`INSERT INTO webauthn_credentials(name,credential,created_at) VALUES('iPhone',X'00FF10','2026-01-01')`)
	d.Exec(`INSERT INTO trades(date,action,ticker,shares,price,currency,created_at) VALUES('2026-01-01','buy','VWCE',1.5,120.25,'EUR','x')`)
	// The wish list holding money in an account, and a trip in history.
	d.Exec(`INSERT INTO goals(id,name,target,created_at,updated_at) VALUES(1,'Sauna',600000,'x','x')`)
	// A trip paid from the Food line's fund (any line id: no foreign key).
	if _, err := d.Exec(`INSERT INTO goals(id,name,target,tag,funding_line_id,created_at,updated_at) VALUES(2,'Italy',335200,'trip:italy',` + fmt.Sprint(b.ID) + `,'x','x')`); err != nil {
		t.Fatal(err)
	}
	// A planned one-off on the Food line, matched to a payment.
	if _, err := d.Exec(`INSERT INTO planned_items(line_id,date,amount,label,tags,recurrence,status,matched_tx_ids,actual,created_at,updated_at) VALUES(?,'2026-12-20',43000,'Present',',x,','yearly','matched','1',43000,'x','x')`, b.ID); err != nil {
		t.Fatal(err)
	}
	d.Exec(`INSERT INTO goal_moves(goal_id,month,amount,kind,account_id,created_at) VALUES(1,'2026-09',150000,'manual','swed','x')`)
	d.Exec(`INSERT INTO trip_history(tag,state,updated_at) VALUES('trip:egypt','done','x')`)
	// A recurring item and the payment marked as it (Lidl's row, id 1).
	if _, err := d.Exec(`INSERT INTO recurring_items(id,merchant,category,cadence,amount,next_date,note,kind,from_account,day,created_at,updated_at) VALUES(7,'Lidl','food.groceries','monthly',2345,'','','bill','swed',1,'x','x')`); err != nil {
		t.Fatal(err)
	}
	if res, err := d.Exec(`UPDATE transactions SET recurring_id=7 WHERE merchant='Lidl'`); err != nil {
		t.Fatal(err)
	} else if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("marked %d rows", n)
	}
	// The same payment marked a must by the owner (Ledger swipe).
	if _, err := d.Exec(`UPDATE transactions SET need='must' WHERE merchant='Lidl'`); err != nil {
		t.Fatal(err)
	}
	// A decision in the journal: bought, rated.
	d.Exec(`INSERT INTO decisions(title,amount,category,status,cool_until,decided_on,review_on,worth,note,created_at) VALUES('Bike',89900,'leisure.hobbies','bought','2026-09-01','2026-09-05','2026-11-04','yes','commute','x')`)
	// Verdicts on optional spending: a place to cut, a category worth it.
	if _, err := d.Exec(`INSERT INTO forecast_snapshots(date,mode,month,end_cash,end_low,end_high,projected_left) VALUES('2026-12-11','plan','2026-12',833976,683981,894749,-110219),('2026-12-11','history','2027-01',621205,NULL,NULL,NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO optional_verdicts(kind,key,name,verdict,usual,judged_on,updated_at) VALUES('merchant','wolt','Wolt','cut',12000,'2026-10-02','x'),('category','dating','Dating','worth',31391,'2026-10-02','x')`); err != nil {
		t.Fatal(err)
	}
}

// dump renders every table for comparison.
func dump(t *testing.T, d *sql.DB, skip ...string) map[string][]string {
	out := map[string][]string{}
	rows, _ := d.Query(`SELECT name FROM sqlite_master WHERE type='table'`)
	var tables []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	for _, tb := range tables {
		if strings.Contains(strings.Join(skip, ","), tb) {
			continue
		}
		r, _ := d.Query(`SELECT * FROM ` + tb + ` ORDER BY 1`)
		cols, _ := r.Columns()
		for r.Next() {
			v := make([]any, len(cols))
			p := make([]any, len(cols))
			for i := range v {
				p[i] = &v[i]
			}
			r.Scan(p...)
			out[tb] = append(out[tb], fmt.Sprintf("%v", v))
		}
		r.Close()
	}
	return out
}

func TestRoundTripWithSecretsIsExact(t *testing.T) {
	src := DB(t)
	seed(t, src)
	f, err := backup.Export(src, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(f)
	dst, _ := db.OpenMemory()
	defer dst.Close()
	if _, err := backup.Restore(dst, raw); err != nil {
		t.Fatal(err)
	}
	a, b := dump(t, src, "auth_sessions"), dump(t, dst, "auth_sessions")
	if !reflect.DeepEqual(a, b) {
		for k := range a {
			if !reflect.DeepEqual(a[k], b[k]) {
				t.Errorf("table %s differs:\n%v\n%v", k, a[k], b[k])
			}
		}
	}
	// Export → restore → export is a fixed point.
	f2, _ := backup.Export(dst, true)
	f.ExportedAt, f2.ExportedAt = "", ""
	j1, _ := json.Marshal(f)
	j2, _ := json.Marshal(f2)
	if string(j1) != string(j2) {
		t.Error("second export differs from the first")
	}
}

func TestBackupWithoutSecrets(t *testing.T) {
	src := DB(t)
	seed(t, src)
	f, _ := backup.Export(src, false)
	raw, _ := json.Marshal(f)
	for _, secret := range []string{"sk-secret", "PEM", `"pin_hash"`} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("secret %q leaked into a plain backup", secret)
		}
	}
	if _, ok := f.Tables["webauthn_credentials"]; ok {
		t.Error("passkeys in a plain backup")
	}
	// Restoring it onto an instance keeps that instance's own secrets.
	dst := DB(t)
	dst.Exec(`INSERT INTO settings(key,value) VALUES('ai','{"api_key":"sk-mine","model":"old"}')`)
	dst.Exec(`INSERT INTO settings(key,value) VALUES('auth','{"pin_hash":"mine","enabled":true}')`)
	dst.Exec(`INSERT INTO webauthn_credentials(name,credential,created_at) VALUES('Mac',X'01','x')`)
	counts, err := backup.Restore(dst, raw)
	if err != nil {
		t.Fatal(err)
	}
	if counts["transactions"] != 2 || counts["decisions"] != 1 || counts["optional_verdicts"] != 2 || counts["forecast_snapshots"] != 2 {
		t.Fatal(counts)
	}
	var ai, au string
	dst.QueryRow(`SELECT value FROM settings WHERE key='ai'`).Scan(&ai)
	dst.QueryRow(`SELECT value FROM settings WHERE key='auth'`).Scan(&au)
	if !strings.Contains(ai, "sk-mine") || !strings.Contains(ai, "claude-opus-5-5") {
		t.Error("restored AI settings must keep this instance's key and take the backup's model:", ai)
	}
	if !strings.Contains(au, "mine") {
		t.Error("PIN replaced by a plain restore", au)
	}
	var n int
	dst.QueryRow(`SELECT COUNT(*) FROM webauthn_credentials`).Scan(&n)
	if n != 1 {
		t.Error("passkeys wiped", n)
	}
}

func TestRestoreRejects(t *testing.T) {
	d := DB(t)
	if _, err := backup.Restore(d, []byte(`{"transactions":[]}`)); err == nil || !strings.Contains(err.Error(), "v1") {
		t.Error("a v1 file must be pointed at the v1 importer", err)
	}
	if _, err := backup.Restore(d, []byte(`{"format":"finance-tracker-backup","schema":999}`)); err == nil {
		t.Error("newer schema accepted")
	}
	if _, err := backup.Restore(d, []byte(`not json`)); err == nil {
		t.Error("garbage accepted")
	}
}

// A backup missing a column a newer schema has still restores (defaults fill it).
func TestOlderBackupRestoresIntoNewerSchema(t *testing.T) {
	src := DB(t)
	seed(t, src)
	f, _ := backup.Export(src, false)
	tab := f.Tables["budgets"]
	idx := -1
	for i, c := range tab.Columns {
		if c == "period" {
			idx = i
		}
	}
	tab.Columns = append(tab.Columns[:idx], tab.Columns[idx+1:]...)
	for i := range tab.Rows {
		tab.Rows[i] = append(tab.Rows[i][:idx], tab.Rows[i][idx+1:]...)
	}
	f.Tables["budgets"] = tab
	delete(f.Tables, "planned_items") // a backup from before planned one-offs
	raw, _ := json.Marshal(f)
	dst := DB(t)
	// The instance's own planned one-off, on a line id the backup gives to
	// another line: it goes with the instance's budgets.
	dst.Exec(`INSERT INTO budgets(id,name,kind,category,created_at) VALUES(1,'Dating','spending','dating','x')`)
	if _, err := dst.Exec(`INSERT INTO planned_items(line_id,date,amount,label,created_at,updated_at) VALUES(1,'2026-12',43000,'Present','x','x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(dst, raw); err != nil {
		t.Fatal(err)
	}
	var period string
	dst.QueryRow(`SELECT period FROM budgets`).Scan(&period)
	if period != "monthly" {
		t.Error(period)
	}
	var n int
	dst.QueryRow(`SELECT COUNT(*) FROM planned_items`).Scan(&n)
	if n != 0 {
		t.Errorf("%d planned one-offs left on restored budget ids", n)
	}
}

// A JSON backup from before schema 22 still holds the one-row mortgage
// payments; restoring it on a newer version splits them again, as the
// migration did.
func TestOlderBackupGetsTheMortgagePrincipalFix(t *testing.T) {
	src := DB(t)
	if _, err := src.Exec(`INSERT INTO transactions(id,date,kind,amount,account_id,category,merchant,note,tags,source,created_at,updated_at)
		VALUES(265,'2026-04-17','expense',128788,'swed','housing.mortgage','','House payment','','import','2026-07-04T16:31:45Z','2026-07-04T16:31:45Z')`); err != nil {
		t.Fatal(err)
	}
	f, _ := backup.Export(src, false)
	f.Schema = 21
	raw, _ := json.Marshal(f)
	dst := DB(t)
	if _, err := backup.Restore(dst, raw); err != nil {
		t.Fatal(err)
	}
	var interest, principal int
	var cat string
	dst.QueryRow(`SELECT amount, category FROM transactions WHERE id=265`).Scan(&interest, &cat)
	dst.QueryRow(`SELECT amount FROM transactions WHERE split_of=265 AND to_account_id='mortgage'`).Scan(&principal)
	if cat != "housing.mortgage_interest" || principal != 33931 || interest != 128788-33931 {
		t.Fatalf("interest %d (%s), principal %d", interest, cat, principal)
	}
}

// Migration 27: 17 Dec 2026's SEB principal, left with no loan, is linked
// and lowers the mortgage from 18 Nov's balance, once. A backup from before
// schema 27 gets the same on restore.
func TestSEBPrincipalLinkMovesTheMortgageOnce(t *testing.T) {
	row := func(d *sql.DB) {
		if _, err := d.Exec(`INSERT INTO transactions(date,kind,amount,account_id,category,merchant,note,external_id,source,created_at,updated_at)
			VALUES('2026-12-17','transfer',49980,'seb','transfer.debt','Seb','SEB','eb:3:17974617950847550898','bank','x','x')`); err != nil {
			t.Fatal(err)
		}
		Bal(t, d, "mortgage", "2026-11-18", -261630.22)
	}
	check := func(d *sql.DB) {
		t.Helper()
		var to string
		var v int64
		d.QueryRow(`SELECT COALESCE(to_account_id,'') FROM transactions WHERE external_id='eb:3:17974617950847550898'`).Scan(&to)
		d.QueryRow(`SELECT value FROM balances WHERE account_id='mortgage' AND date='2026-12-17'`).Scan(&v)
		if to != "mortgage" || v != -26113042 {
			t.Fatalf("to %q, 17 Dec balance %d", to, v)
		}
	}
	d := DB(t)
	row(d)
	for i := 0; i < 2; i++ { // twice: the second run changes nothing
		if _, err := d.Exec(db.SEBPrincipalLink); err != nil {
			t.Fatal(err)
		}
		check(d)
	}

	src := DB(t)
	row(src)
	f, _ := backup.Export(src, false)
	f.Schema = 26
	raw, _ := json.Marshal(f)
	dst := DB(t)
	if _, err := backup.Restore(dst, raw); err != nil {
		t.Fatal(err)
	}
	check(dst)
}
