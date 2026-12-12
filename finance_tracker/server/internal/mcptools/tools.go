// Package mcptools is the Finance Tracker's MCP tool set — tools, shared
// instructions and ready-made prompts — used by the stdio server
// (cmd/mcp) and by the app's remote MCP endpoint for Claude's custom
// connectors. Every tool is a call to the app's HTTP API, so what a client
// can reach is exactly its token's scope.
package mcptools

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Caller performs one API request (path without the /api prefix) and
// returns the response body, or an error the client can read.
type Caller func(method, path string, q url.Values, body any) ([]byte, error)

func text(b []byte, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	if len(b) > 200_000 {
		b = append(b[:200_000], []byte("… [truncated — narrow the query]")...)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
}

func vals(kv ...string) url.Values {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			v.Set(kv[i], kv[i+1])
		}
	}
	return v
}

const model = " Amounts are EUR. Transactions are income | expense | transfer; categories are two-level ids (food.groceries); transfer.invest/pension/debt/asset build wealth (a payout back to cash counts against invested), transfer.internal moves cash between own accounts; mortgage principal is transfer.debt, interest is housing.mortgage_interest. Tags are people (kids, evelina, kristina), properties and trips (trip:…)."

type none struct{}

type dipArgs struct {
	Plan string `json:"plan,omitempty" jsonschema:"funds (default: the index ETFs), bets (the single-stock bets at Revolut) or crypto (bitcoin, BTC-EUR); same ladder, and each plan's reserve comes after the ones before it in that order"`
}

type searchArgs struct {
	From       string   `json:"from,omitempty" jsonschema:"YYYY-MM-DD inclusive"`
	To         string   `json:"to,omitempty" jsonschema:"YYYY-MM-DD inclusive"`
	Kind       string   `json:"kind,omitempty" jsonschema:"income | expense | transfer"`
	Need       string   `json:"need,omitempty" jsonschema:"essential | optional: free-spending expenses by the owner's own mark on the payment (the row's need: must | optional), else their category's essential flag; fixed lines left out (the Free money card's split)"`
	Categories []string `json:"categories,omitempty" jsonschema:"category ids; a parent includes its children"`
	Accounts   []string `json:"accounts,omitempty" jsonschema:"account ids"`
	Tags       []string `json:"tags,omitempty" jsonschema:"any of these tags"`
	Merchant   string   `json:"merchant,omitempty" jsonschema:"exact merchant"`
	Query      string   `json:"query,omitempty" jsonschema:"free text over merchant, note and tags"`
	Min        float64  `json:"min,omitempty" jsonschema:"minimum amount EUR"`
	Max        float64  `json:"max,omitempty" jsonschema:"maximum amount EUR"`
	Sort       string   `json:"sort,omitempty" jsonschema:"date (default) | amount | +date"`
	Limit      int      `json:"limit,omitempty" jsonschema:"rows, default 100, max 500"`
}

type windowArgs struct {
	From   string `json:"from,omitempty" jsonschema:"YYYY-MM-DD"`
	To     string `json:"to,omitempty" jsonschema:"YYYY-MM-DD"`
	Preset string `json:"preset,omitempty" jsonschema:"month | last_month | 3m | ytd | 12m | last_year | all (used when from/to are empty)"`
}

type flowArgs struct {
	From        string `json:"from,omitempty" jsonschema:"YYYY-MM-DD"`
	To          string `json:"to,omitempty" jsonschema:"YYYY-MM-DD"`
	Granularity string `json:"granularity,omitempty" jsonschema:"month (default) | year"`
}

type nwArgs struct {
	Date        string `json:"date,omitempty" jsonschema:"snapshot date, default today"`
	HistoryFrom string `json:"history_from,omitempty" jsonschema:"when set, month-end history from this date instead of one snapshot"`
}

type monthArgs struct {
	Month string `json:"month,omitempty" jsonschema:"YYYY-MM, default current"`
}

type tickerArgs struct {
	Ticker string `json:"ticker" jsonschema:"ticker symbol, e.g. VWCE or AAPL"`
}

type refArgs struct {
	What string `json:"what" jsonschema:"categories | accounts | tags | rules | merchants"`
}

type txArgs struct {
	ID          int64    `json:"id,omitempty" jsonschema:"transaction id (update only)"`
	Date        string   `json:"date,omitempty" jsonschema:"YYYY-MM-DD"`
	Amount      float64  `json:"amount,omitempty" jsonschema:"EUR, positive"`
	Category    string   `json:"category,omitempty" jsonschema:"category id"`
	Merchant    *string  `json:"merchant,omitempty" jsonschema:"on update an empty string clears it"`
	Note        *string  `json:"note,omitempty" jsonschema:"on update an empty string clears it"`
	AccountID   string   `json:"account_id,omitempty" jsonschema:"bank/cash account paid from or into"`
	ToAccountID string   `json:"to_account_id,omitempty" jsonschema:"transfers only"`
	Tags        []string `json:"tags,omitempty"`
}

type ruleArgs struct {
	ID           int64    `json:"id,omitempty" jsonschema:"rule id (update/delete)"`
	Pattern      string   `json:"pattern,omitempty" jsonschema:"text in merchant or note; ^ anchors to the start"`
	WhenCategory string   `json:"when_category,omitempty"`
	SetCategory  string   `json:"set_category,omitempty"`
	SetMerchant  string   `json:"set_merchant,omitempty"`
	AddTags      []string `json:"add_tags,omitempty"`
	Disabled     bool     `json:"disabled,omitempty"`
	// Also fix the transactions already in the ledger.
	ApplyToHistory bool `json:"apply_to_history,omitempty" jsonschema:"also re-file existing transactions the rule matches"`
}

type renameArgs struct {
	From string `json:"from" jsonschema:"tag to rename"`
	To   string `json:"to,omitempty" jsonschema:"new name; empty removes the tag everywhere"`
}

type budgetArgs struct {
	ID         int64      `json:"id,omitempty" jsonschema:"budget line id from get_budget_status; omit to create"`
	Name       *string    `json:"name,omitempty"`
	Kind       *string    `json:"kind,omitempty" jsonschema:"fixed | spending | saving"`
	Categories *[]string  `json:"categories,omitempty" jsonschema:"category ids the line covers"`
	Tag        *string    `json:"tag,omitempty" jsonschema:"tag the line covers, e.g. kids or trip:rome"`
	Amount     *float64   `json:"amount,omitempty" jsonschema:"EUR per period"`
	Period     *string    `json:"period,omitempty" jsonschema:"monthly | yearly"`
	Fund       *bool      `json:"fund,omitempty" jsonschema:"spending lines: carry unspent money over (sinking fund)"`
	FromMonth  string     `json:"from_month,omitempty" jsonschema:"YYYY-MM the new amount starts (default: this month)"`
	AllMonths  bool       `json:"all_months,omitempty" jsonschema:"rewrite the amount for every month"`
	StartMonth *string    `json:"start_month,omitempty" jsonschema:"YYYY-MM the line starts; a fund sets money aside from this month, before it the line is a plain monthly envelope"`
	Archived   *bool      `json:"archived,omitempty" jsonschema:"retire the line, keeping its history"`
	Season     *[]float64 `json:"season,omitempty" jsonschema:"monthly lines: 12 weights, January first, scaled to average 1.00 — the amount is the base × the month's weight every year (suggest_season gives one)"`
	NoSeason   bool       `json:"no_season,omitempty" jsonschema:"remove the seasonal profile"`
	Override   bool       `json:"override,omitempty" jsonschema:"amount is for from_month only (no profile; the month after goes back to the base); without amount it removes that month's override"`
}

type salaryRule struct {
	From      string `json:"from" jsonschema:"YYYY-MM-DD the rule applies from; empty = always"`
	PaidByDay int    `json:"paid_by_day" jsonschema:"the day salary is paid by; it counts for the month before when booked on or before this day, unless in_month; 0 = unknown"`
	InMonth   bool   `json:"in_month,omitempty" jsonschema:"salary counts in the month it arrives; paid_by_day then only sets payday"`
}

type grossChange struct {
	From  string  `json:"from" jsonschema:"YYYY-MM the new salary starts"`
	Gross float64 `json:"gross" jsonschema:"EUR gross per month"`
}

type planSettingsArgs struct {
	IncomeMode           *string            `json:"income_mode,omitempty" jsonschema:"median | manual | gross"`
	ManualIncome         *float64           `json:"manual_income,omitempty" jsonschema:"EUR net per month"`
	GrossSalary          *float64           `json:"gross_salary,omitempty" jsonschema:"EUR gross per month — the salary before any gross_changes"`
	GrossChanges         *[]grossChange     `json:"gross_changes,omitempty" jsonschema:"a raise or new salary from a later month (the months before keep the old one); replaces the list — send every change, [] clears it"`
	MonthlyDeductions    *float64           `json:"monthly_deductions,omitempty"`
	SalaryRules          *[]salaryRule      `json:"salary_rules,omitempty" jsonschema:"replaces the whole list — send every rule, [] clears it"`
	SalaryAccount        *string            `json:"salary_account,omitempty" jsonschema:"account id salary is paid into"`
	Buffers              map[string]float64 `json:"buffers,omitempty" jsonschema:"account id → EUR floor; merges per account, 0 removes one"`
	EmergencyMonths      *float64           `json:"emergency_months,omitempty"`
	EmergencyExcludeCash *bool              `json:"emergency_exclude_cash,omitempty" jsonschema:"true = notes and coins (Cash accounts) don't count toward the emergency fund"`
	TargetAge            *int               `json:"target_age,omitempty"`
	BirthYear            *int               `json:"birth_year,omitempty"`
	FIMonthlySpend       *float64           `json:"fi_monthly_spend,omitempty"`
	WithdrawalRate       *float64           `json:"withdrawal_rate,omitempty"`
	ExpectedReturn       *float64           `json:"expected_return,omitempty"`
}

type tripArgs struct {
	Name string  `json:"name" jsonschema:"trip name, e.g. rome-2026"`
	IDs  []int64 `json:"ids" jsonschema:"transaction ids"`
}

type recurringArgs struct {
	ID          int64   `json:"id,omitempty" jsonschema:"item id to update or delete; omit to add (an existing name is updated)"`
	Name        string  `json:"name,omitempty" jsonschema:"e.g. IBKR top-up"`
	Kind        string  `json:"kind,omitempty" jsonschema:"transfer | bill | income"`
	Amount      float64 `json:"amount,omitempty" jsonschema:"EUR, positive"`
	Day         int     `json:"day,omitempty" jsonschema:"usual day of month 1–31"`
	FromAccount string  `json:"from_account,omitempty"`
	ToAccount   string  `json:"to_account,omitempty"`
	Category    string  `json:"category,omitempty"`
	Cadence     string  `json:"cadence,omitempty" jsonschema:"monthly | quarterly | yearly"`
	Note        string  `json:"note,omitempty"`
	Hidden      bool    `json:"hidden,omitempty" jsonschema:"true = not really recurring, stop counting it"`
}

// goalArgs: on a change only the fields given are written; an empty string
// clears one.
type goalArgs struct {
	ID          int64    `json:"id,omitempty" jsonschema:"goal id; omit to add"`
	Name        *string  `json:"name,omitempty"`
	Target      *float64 `json:"target,omitempty" jsonschema:"price in EUR"`
	TargetDate  *string  `json:"target_date,omitempty" jsonschema:"YYYY-MM-DD, optional"`
	Note        *string  `json:"note,omitempty"`
	URL         *string  `json:"url,omitempty"`
	Status      *string  `json:"status,omitempty" jsonschema:"active | bought | dropped"`
	Tag         *string  `json:"tag,omitempty" jsonschema:"trip:<name> makes it a planned trip"`
	FundingLine *int64   `json:"funding_line_id,omitempty" jsonschema:"budget line id whose fund pays for it (Travel for a trip); 0 = funded from the month's left over"`
	PriorityIDs []int64  `json:"priority_ids,omitempty" jsonschema:"goal ids first to last, to reorder"`
}

type idArgs struct {
	ID int64 `json:"id" jsonschema:"the id"`
}

type plannedArgs struct {
	ID         int64    `json:"id,omitempty" jsonschema:"planned expense id; omit to add"`
	LineID     *int64   `json:"line_id,omitempty" jsonschema:"budget line id that pays it (get_budget_status)"`
	Date       *string  `json:"date,omitempty" jsonschema:"YYYY-MM-DD, or YYYY-MM if the day isn't known"`
	Amount     *float64 `json:"amount,omitempty" jsonschema:"EUR"`
	Label      *string  `json:"label,omitempty" jsonschema:"e.g. Christmas present for Kristina"`
	Category   *string  `json:"category,omitempty" jsonschema:"optional category id, for matching"`
	Tags       []string `json:"tags,omitempty" jsonschema:"optional tags, for matching"`
	Merchant   *string  `json:"merchant,omitempty" jsonschema:"optional merchant, for matching"`
	Recurrence *string  `json:"recurrence,omitempty" jsonschema:"none | yearly"`
	Status     string   `json:"status,omitempty" jsonschema:"skipped to drop it this time, planned to plan it again"`
	MatchTxIDs []int64  `json:"match_tx_ids,omitempty" jsonschema:"transaction ids that paid it (from get_planned_items candidates)"`
}

type fundArgs struct {
	Month       string `json:"month" jsonschema:"YYYY-MM, a finished month"`
	Allocations []struct {
		GoalID int64   `json:"goal_id"`
		Amount float64 `json:"amount" jsonschema:"EUR"`
	} `json:"allocations,omitempty" jsonschema:"omit to use the suggested split by priority"`
}

type periodArgs struct {
	From string `json:"from,omitempty" jsonschema:"YYYY-MM-DD"`
	To   string `json:"to,omitempty" jsonschema:"YYYY-MM-DD"`
}

type historyArgs struct {
	AccountID string `json:"account_id" jsonschema:"account id"`
	From      string `json:"from,omitempty" jsonschema:"YYYY-MM-DD, optional"`
}

type stressArgs struct {
	Months      int     `json:"months,omitempty" jsonschema:"how long the crisis lasts, months (0 = all 24)"`
	IncomePct   float64 `json:"income_pct,omitempty" jsonschema:"change to pay while it lasts, % (-100 = none)"`
	Benefit     float64 `json:"benefit,omitempty" jsonschema:"EUR a month coming in on top while it lasts (benefit, sick pay)"`
	EverydayPct float64 `json:"everyday_pct,omitempty" jsonschema:"change to everyday spending, %"`
	FixedPct    float64 `json:"fixed_pct,omitempty" jsonschema:"change to obligations, %"`
	OneOff      float64 `json:"one_off,omitempty" jsonschema:"an unexpected bill next month, EUR"`
	RatePP      float64 `json:"rate_pp,omitempty" jsonschema:"base rate rise on variable loans, points"`
	StocksPct   float64 `json:"stocks_pct,omitempty" jsonschema:"brokerage value change, %"`
	CryptoPct   float64 `json:"crypto_pct,omitempty" jsonschema:"crypto value change, %"`
	PensionPct  float64 `json:"pension_pct,omitempty" jsonschema:"pension fund change, %"`
	PropertyPct float64 `json:"property_pct,omitempty" jsonschema:"property value change, %"`
	PauseSaving bool    `json:"pause_saving,omitempty" jsonschema:"stop saving and investing while it lasts"`
	PauseGoals  bool    `json:"pause_goals,omitempty" jsonschema:"put off wish-list goals due meanwhile"`
}

type forecastArgs struct {
	Mode        string   `json:"mode,omitempty" jsonschema:"plan (default: from the budget lines and their steps) | history (from the past year's averages) | both (plan with history beside it)"`
	Gross       float64  `json:"gross,omitempty" jsonschema:"a new gross salary per month, EUR (LT taxes applied)"`
	Income      *float64 `json:"income,omitempty" jsonschema:"or a net income per month, EUR"`
	Saving      *float64 `json:"saving,omitempty" jsonschema:"saving lines per month, EUR"`
	EverydayPct float64  `json:"everyday_pct,omitempty" jsonschema:"-20 = everyday spending 20% lower"`
	From        string   `json:"from,omitempty" jsonschema:"YYYY-MM the change starts"`
	Purchases   []struct {
		Label  string  `json:"label"`
		Month  string  `json:"month" jsonschema:"YYYY-MM"`
		Amount float64 `json:"amount" jsonschema:"EUR"`
	} `json:"purchases,omitempty" jsonschema:"extra one-off buys"`
	SkipGoals []int64 `json:"skip_goals,omitempty" jsonschema:"wish-list goal ids to leave out"`
}

type daysArgs struct {
	Days int `json:"days,omitempty" jsonschema:"7–120, default 60"`
}

type usageArgs struct {
	Days   int  `json:"days,omitempty" jsonschema:"1–180, default 30"`
	Events bool `json:"events,omitempty" jsonschema:"also return the raw event log, oldest first"`
	Limit  int  `json:"limit,omitempty" jsonschema:"newest raw events to return, default 500, max 600"`
}

type habitsArgs struct {
	Months int `json:"months,omitempty" jsonschema:"complete months shown, 1–240, default 24"`
}

type creepArgs struct {
	Years int `json:"years,omitempty" jsonschema:"1 (default) or 3"`
}

type amountArgs struct {
	Amount float64 `json:"amount,omitempty" jsonschema:"euros"`
}

type decisionArgs struct {
	Title    string  `json:"title" jsonschema:"what is being considered"`
	Amount   float64 `json:"amount" jsonschema:"price in euros"`
	Category string  `json:"category,omitempty" jsonschema:"category id, e.g. shopping.electronics"`
	Note     string  `json:"note,omitempty" jsonschema:"why"`
}

type yearArgs struct {
	Year int `json:"year,omitempty" jsonschema:"default this year"`
}

type tripTagArgs struct {
	Tag string `json:"tag" jsonschema:"trip:<name>"`
}

type tripDatesArgs struct {
	Tag   string `json:"tag" jsonschema:"trip:<name>"`
	Start string `json:"start,omitempty" jsonschema:"first day YYYY-MM-DD"`
	End   string `json:"end,omitempty" jsonschema:"last day YYYY-MM-DD"`
	Clear bool   `json:"clear,omitempty" jsonschema:"remove the dates instead"`
}

type ibkrArgs struct {
	What   string `json:"what" jsonschema:"summary | positions | balances | orders | instructions | trades"`
	Period string `json:"period,omitempty" jsonschema:"trades only: TODAY, DAYS_7, DAYS_30 (default), DAYS_90, MONTH_TO_DATE, YEAR_TO_DATE, LAST_QUARTER"`
}

type noteArgs struct {
	Note string `json:"note" jsonschema:"one short sentence"`
}

type inboxArgs struct {
	ID       int64    `json:"id" jsonschema:"inbox row id"`
	Category string   `json:"category,omitempty"`
	Merchant *string  `json:"merchant,omitempty" jsonschema:"an empty string clears it"`
	Note     *string  `json:"note,omitempty" jsonschema:"an empty string clears it"`
	Tags     []string `json:"tags,omitempty"`
}

func getTx(call Caller, id int64) (map[string]any, error) {
	b, err := call("GET", fmt.Sprintf("/transactions/%d", id), nil, nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Transaction map[string]any `json:"transaction"`
	}
	return out.Transaction, json.Unmarshal(b, &out)
}

// getGoal is one goal as the wish list shows it (there is no single-goal route).
func getPlanned(call Caller, id int64) (map[string]any, error) {
	b, err := call("GET", "/planned-items", nil, nil)
	if err != nil {
		return nil, err
	}
	var v struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	for _, p := range v.Items {
		if x, _ := p["id"].(float64); int64(x) == id {
			return p, nil
		}
	}
	return nil, fmt.Errorf("no planned expense %d", id)
}

func getGoal(call Caller, id int64) (map[string]any, error) {
	b, err := call("GET", "/goals", nil, nil)
	if err != nil {
		return nil, err
	}
	var p struct {
		Goals []map[string]any `json:"goals"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	for _, g := range p.Goals {
		if v, _ := g["id"].(float64); int64(v) == id {
			return g, nil
		}
	}
	return nil, fmt.Errorf("goal %d not found", id)
}

// WriteTools change data (their descriptions start with WRITES). A
// read-only connection isn't offered them at all.
var WriteTools = []string{"create_transaction", "update_transaction", "save_rule", "delete_rule", "rename_tag", "update_inbox_row", "save_budget", "delete_budget",
	"update_plan_settings", "tag_trip", "save_recurring", "delete_recurring", "save_goal", "fund_goals", "remember", "set_trip_dates", "log_decision", "save_planned_item", "delete_planned_item"}

// appIcon is the app's logo (a copy of web/public/favicon.svg), sent as the
// server's icon so an AI app shows it for the connector.
//
//go:embed icon.svg
var appIcon []byte

// New is every tool, the shared instructions and the ready-made analyses
// (prompts) over call. The stdio server passes an HTTP client of the API;
// the app's own remote endpoint (/mcp) calls its routes in process with
// the connected app's token, under the same token scope.
func New(call Caller) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "finance-tracker", Title: "Finance Tracker", Version: "2.30.0",
		Icons: []mcp.Icon{{Source: "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(appIcon), MIMEType: "image/svg+xml", Sizes: []string{"any"}}}},
		&mcp.ServerOptions{Instructions: instructions})

	mcp.AddTool(s, &mcp.Tool{Name: "get_user_context", Description: "The owner's own brief (who they are, framework, standing rules, how to advise them) plus decisions they asked to remember. Call FIRST and follow it."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			c, err := call("GET", "/ai/context", nil, nil)
			if err != nil {
				return nil, nil, err
			}
			n, _ := call("GET", "/ai/notes", nil, nil)
			return text([]byte(fmt.Sprintf(`{"context":%s,"notes":%s}`, c, orNull(n))), nil)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_overview", Description: "Today's CFO snapshot: net worth by group, this month vs the trailing average, plan pulse (incl. plan.free_money: the month from the income — free = income − fixed − saving; spent = essential + optional + unreviewed − refunds (essential/optional by the owner's mark on each payment, else its category); free − spent = in_funds + left_to_spend (= safe_to_spend), where in_funds is this month's fund set-asides less what funds paid, negative when funds paid from earlier months' savings; plan.free: the spending lines' budgeted/spent/left with needs and wants apart, its in_funds being the fund balances still held incl. carry-over), emergency fund (emergency and emergency_plan agree: the fund after what leaves before payday and wish-list set-asides; emergency.all_cash is every cash account; emergency_plan.bank_only/bank_months leave out the notes in the Cash account), month.savings_rate month to date and month.projected_savings_rate the month-end estimate, plan.over_income/over_items (the month's plan beyond its income and what weighs most in it), FI progress, anomalies, upcoming recurring charges, bank inbox size." + model},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/overview", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "search_transactions", Description: "Find transactions; returns rows plus income/expense/transfer totals over the whole match." + model},
		func(ctx context.Context, r *mcp.CallToolRequest, a searchArgs) (*mcp.CallToolResult, any, error) {
			if a.Limit <= 0 || a.Limit > 500 {
				a.Limit = 100
			}
			q := vals("from", a.From, "to", a.To, "kind", a.Kind, "need", a.Need, "merchant", a.Merchant, "q", a.Query, "sort", a.Sort, "limit", fmt.Sprint(a.Limit))
			if a.Min > 0 {
				q.Set("min", fmt.Sprint(a.Min))
			}
			if a.Max > 0 {
				q.Set("max", fmt.Sprint(a.Max))
			}
			for _, c := range a.Categories {
				q.Add("category", c)
			}
			for _, c := range a.Accounts {
				q.Add("account", c)
			}
			for _, c := range a.Tags {
				q.Add("tag", c)
			}
			return text(call("GET", "/transactions", q, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "cash_flow", Description: "Income, spending (essential/discretionary), saved, savings rate, invested and mortgage principal per month or year." + model},
		func(ctx context.Context, r *mcp.CallToolRequest, a flowArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/insights/cashflow", vals("from", a.From, "to", a.To, "granularity", a.Granularity), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "spending_breakdown", Description: "Spending by category and subcategory in a window, vs the period before (the previous months for whole months); top merchants and largest expenses (choices: fixed commitments — alimony, family support, the mortgage, finance costs and the people paid them — are totalled apart in commitments)."},
		func(ctx context.Context, r *mcp.CallToolRequest, a windowArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/insights/breakdown", vals("from", a.From, "to", a.To, "preset", a.Preset), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_net_worth", Description: "Net worth on a date by account and group, or month-end history. Includes house, car and mortgage."},
		func(ctx context.Context, r *mcp.CallToolRequest, a nwArgs) (*mcp.CallToolResult, any, error) {
			if a.HistoryFrom != "" {
				return text(call("GET", "/networth/history", vals("from", a.HistoryFrom), nil))
			}
			return text(call("GET", "/networth", vals("date", a.Date), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_budget_status", Description: "The monthly plan: every budget line (fixed/spending/saving, funds, yearly), spent vs budget, suggestions, unbudgeted spending, left to spend (field safe_to_spend)."},
		func(ctx context.Context, r *mcp.CallToolRequest, a monthArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/plan", vals("month", a.Month), nil))
		})
	for _, t := range []struct{ name, desc, path string }{
		{"get_recurring", "Recurring money movements the cash plan uses: bills and subscriptions, standing orders between accounts (transfers) and expected income — amount, monthly cost, accounts, usual day, next date, whether this month's one is done. source: detected, edited or manual (added by the owner).", "/insights/recurring"},
		{"get_fi", "Financial-independence projection: target, investable assets, progress, years to FI, required monthly saving for the target age, emergency fund (the net fund after what leaves before payday and wish-list set-asides, the same months as get_overview; all_cash is every cash account).", "/insights/fi"},
		{"get_portfolio_quality", "Money-weighted annual return of the investment portfolio, the core funds and the hand-picked stocks; the picks' money in the core fund on the same days (are the picks worth it?); single stocks above the concentration limit; where the next monthly contribution goes toward the owner's target mix (buying only — selling makes gains taxable).", "/portfolio/quality"},
		{"get_loans", "Loans (mortgage): balance, rate, next payment split, payoff date, equity and LTV, rate reset, principal/interest paid in the last 12 months.", "/loans"},
		{"get_trips", "Trips (trip:* tags) with totals, per day and category split; their real dates where set (spending inside them gets the trip tag by itself); untagged travel spending that looks like a trip; planned trips being saved for on the wish list.", "/trips"},
		{"get_bank_inbox", "Bank rows waiting for the owner's review (not in the ledger yet), with proposals, likely duplicates and the ids update_inbox_row takes. Accepting them stays with the owner, in the app.", "/bank/inbox"},
		{"get_bank_connections", "Bank connections, consent expiry and mapped accounts.", "/bank/connections"},
		{"get_owed", "Money people owe the owner: per person, expenses tagged owed:<who> minus their repayments. Positive = still owed.", "/owed"},
		{"get_checks", "Data-health to-dos: stale balances or valuations, bank consent running out, inbox rows waiting, vague categories, an overdue backup, loan rate resets — each with a level (warn | info) and where in the app to fix it.", "/checks"},
	} {
		path := t.path
		mcp.AddTool(s, &mcp.Tool{Name: t.name, Description: t.desc}, func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", path, nil, nil))
		})
	}
	mcp.AddTool(s, &mcp.Tool{Name: "get_portfolio", Description: "Investment positions with live prices, cost basis and gains in EUR, plus closed positions."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/portfolio", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_trades", Description: "Every investment trade."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/trades", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_quote", Description: "Live quote with 52-week range and analyst targets."},
		func(ctx context.Context, r *mcp.CallToolRequest, a tickerArgs) (*mcp.CallToolResult, any, error) {
			q, err := call("GET", "/market/quote/"+url.PathEscape(strings.ToUpper(a.Ticker)), nil, nil)
			if err != nil {
				return nil, nil, err
			}
			an, _ := call("GET", "/market/analyst/"+url.PathEscape(strings.ToUpper(a.Ticker)), nil, nil)
			return text([]byte(fmt.Sprintf(`{"quote":%s,"analyst":%s}`, q, orNull(an))), nil)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_reference", Description: "Reference data: categories, accounts (with balances), tags, rules or merchants (used in the last two years)."},
		func(ctx context.Context, r *mcp.CallToolRequest, a refArgs) (*mcp.CallToolResult, any, error) {
			switch a.What {
			case "categories", "accounts", "tags", "rules":
				return text(call("GET", "/"+a.What, nil, nil))
			case "merchants": // the ones still in use, not every name since the first import
				return text(call("GET", "/merchants", vals("from", time.Now().AddDate(-2, 0, 0).Format("2006-01-02")), nil))
			}
			return nil, nil, fmt.Errorf("what must be categories, accounts, tags, rules or merchants")
		})

	// ── writes (read-write token) ─────────────────────────────────────
	mcp.AddTool(s, &mcp.Tool{Name: "create_transaction", Description: "WRITES — read-write token. Adds a transaction. Confirm the details with the owner first. Empty category lets the app's rules decide."},
		func(ctx context.Context, r *mcp.CallToolRequest, a txArgs) (*mcp.CallToolResult, any, error) {
			body := map[string]any{"date": a.Date, "amount": a.Amount, "category": a.Category, "merchant": a.Merchant, "note": a.Note,
				"account_id": a.AccountID, "to_account_id": a.ToAccountID, "tags": a.Tags, "auto_fill": a.Category == ""}
			return text(call("POST", "/transactions", nil, body))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "update_transaction", Description: "WRITES — read-write token. Changes fields of one transaction (only the fields given). Confirm with the owner first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a txArgs) (*mcp.CallToolResult, any, error) {
			cur, err := getTx(call, a.ID)
			if err != nil {
				return nil, nil, err
			}
			for k, v := range map[string]string{"date": a.Date, "category": a.Category, "account_id": a.AccountID, "to_account_id": a.ToAccountID} {
				if v != "" {
					cur[k] = v
					if k == "category" {
						delete(cur, "kind")
					}
				}
			}
			for k, v := range map[string]*string{"merchant": a.Merchant, "note": a.Note} {
				if v != nil {
					cur[k] = *v
				}
			}
			if a.Amount > 0 {
				cur["amount"] = a.Amount
			}
			if a.Tags != nil {
				cur["tags"] = a.Tags
			}
			return text(call("PUT", fmt.Sprintf("/transactions/%d", a.ID), nil, cur))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "save_rule", Description: "WRITES — read-write token. Creates (no id) or replaces (id) a categorisation rule; it applies to future rows, apply_to_history also re-files existing ones. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a ruleArgs) (*mcp.CallToolResult, any, error) {
			body := map[string]any{"pattern": a.Pattern, "when_category": a.WhenCategory, "set_category": a.SetCategory, "set_merchant": a.SetMerchant,
				"add_tags": a.AddTags, "enabled": !a.Disabled}
			var saved []byte
			var err error
			if a.ID > 0 {
				saved, err = call("PUT", fmt.Sprintf("/rules/%d", a.ID), nil, body)
			} else {
				saved, err = call("POST", "/rules", nil, body)
			}
			if err != nil || !a.ApplyToHistory {
				return text(saved, err)
			}
			var rule struct {
				ID int64 `json:"id"`
			}
			if err := json.Unmarshal(saved, &rule); err != nil {
				return nil, nil, err
			}
			applied, err := call("POST", fmt.Sprintf("/rules/%d/apply", rule.ID), nil, nil)
			if err != nil {
				return nil, nil, err
			}
			return text([]byte(fmt.Sprintf(`{"rule":%s,"history":%s}`, saved, applied)), nil)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "delete_rule", Description: "WRITES — read-write token. Deletes a rule by id. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a ruleArgs) (*mcp.CallToolResult, any, error) {
			return text(call("DELETE", fmt.Sprintf("/rules/%d", a.ID), nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "rename_tag", Description: "WRITES — read-write token. Renames a tag everywhere (empty 'to' removes it). Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a renameArgs) (*mcp.CallToolResult, any, error) {
			return text(call("POST", "/tags/rename", nil, map[string]string{"from": a.From, "to": a.To}))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "update_inbox_row", Description: "WRITES — read-write token. Improves one bank-inbox proposal. It does NOT add it to the ledger; the owner accepts rows in the app."},
		func(ctx context.Context, r *mcp.CallToolRequest, a inboxArgs) (*mcp.CallToolResult, any, error) {
			body := map[string]any{}
			if a.Category != "" {
				body["category"] = a.Category
			}
			if a.Merchant != nil {
				body["merchant"] = *a.Merchant
			}
			if a.Note != nil {
				body["note"] = *a.Note
			}
			if a.Tags != nil {
				body["tags"] = a.Tags
			}
			return text(call("PUT", fmt.Sprintf("/bank/inbox/%d", a.ID), nil, body))
		})

	// ── the plan (read-write token) ──────────────────────────────────
	mcp.AddTool(s, &mcp.Tool{Name: "get_plan_settings", Description: "The plan's settings: income basis, salary timing rules, salary account, account buffers, emergency months, FI targets, plus net salary from gross."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/plan/settings", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "save_budget", Description: "WRITES — read-write token. Creates a budget line (no id) or changes one (only the fields given). An amount change starts this month — past months keep theirs — unless from_month or all_months; override makes it that month only. season sets a seasonal profile (12 weights), no_season removes it. Propose changes first and apply the approved ones."},
		func(ctx context.Context, r *mcp.CallToolRequest, a budgetArgs) (*mcp.CallToolResult, any, error) {
			raw, _ := json.Marshal(a)
			body := map[string]any{}
			json.Unmarshal(raw, &body)
			delete(body, "no_season")
			if a.NoSeason {
				body["season"] = nil
			}
			return text(call("PATCH", "/budgets", nil, body))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "suggest_season", Description: "A budget line's seasonal profile read from its last 24 complete months (each calendar month's median against the year's, without trips, planned one-offs and single payments above its 90th percentile; pulled toward even on under 18 months): 12 weights, January first, the months used and how. Read-only — it changes nothing; apply it with save_budget season after the owner agrees; when enough is false the spending is too sparse for a season — don't apply it, suggest planned one-offs instead."},
		func(ctx context.Context, r *mcp.CallToolRequest, a idArgs) (*mcp.CallToolResult, any, error) {
			if a.ID <= 0 {
				return nil, nil, fmt.Errorf("give the budget line's id")
			}
			return text(call("GET", fmt.Sprintf("/budgets/%d/season-suggestion", a.ID), nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "delete_budget", Description: "WRITES — read-write token. Deletes a budget line and its history; prefer save_budget with archived=true. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a budgetArgs) (*mcp.CallToolResult, any, error) {
			return text(call("DELETE", fmt.Sprintf("/budgets/%d", a.ID), nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "update_plan_settings", Description: "WRITES — read-write token. Changes plan settings; only the fields given change. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a planSettingsArgs) (*mcp.CallToolResult, any, error) {
			return text(call("PATCH", "/plan/settings", nil, a))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "tag_trip", Description: "WRITES — read-write token. Puts transactions under one trip tag (trip:<name>), replacing other trip tags on them. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a tripArgs) (*mcp.CallToolResult, any, error) {
			return text(call("POST", "/trips/tag", nil, a))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "save_recurring", Description: "WRITES — read-write token. Adds or updates a recurring item the cash plan counts: a standing order (kind transfer, from → to account), a bill (from account) or expected income (to account); hidden=true stops counting a detected one. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a recurringArgs) (*mcp.CallToolResult, any, error) {
			body := map[string]any{"merchant": a.Name, "kind": a.Kind, "amount": a.Amount, "day": a.Day, "from_account": a.FromAccount,
				"to_account": a.ToAccount, "category": a.Category, "cadence": a.Cadence, "note": a.Note, "hidden": a.Hidden}
			if a.ID > 0 {
				return text(call("PUT", fmt.Sprintf("/recurring/%d", a.ID), nil, body))
			}
			return text(call("POST", "/recurring", nil, body))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "delete_recurring", Description: "WRITES — read-write token. Removes the owner's recurring item (by id); a detected one comes back unless hidden instead. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a recurringArgs) (*mcp.CallToolResult, any, error) {
			return text(call("DELETE", fmt.Sprintf("/recurring/%d", a.ID), nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_planned_items", Description: "Planned one-off expenses (a present, the car service, a trip's balance), each on the budget line that pays it: date, amount, label, status (planned | matched | skipped), the payments that matched it and what they came to (actual). A planned one raises its monthly line's limit that month; on a fund line it is spent from the fund. candidates are payments that look like a planned one paid (sure = one payment, merchant or tag agrees, within 2%), waiting for the owner's confirmation."},
		func(ctx context.Context, r *mcp.CallToolRequest, a none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/planned-items", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "save_planned_item", Description: "WRITES — read-write token. Adds a planned one-off expense on a budget line (no id: line_id, date, amount, label) or changes one (only the fields given change); status skipped drops it this time, planned plans it again; match_tx_ids (with id, alone — other fields are then ignored) confirms the payments that paid it (a yearly one then comes back next year at what it cost). Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a plannedArgs) (*mcp.CallToolResult, any, error) {
			if a.ID > 0 && len(a.MatchTxIDs) > 0 {
				return text(call("POST", fmt.Sprintf("/planned-items/%d/match", a.ID), nil, map[string]any{"tx_ids": a.MatchTxIDs}))
			}
			body := map[string]any{}
			if a.ID > 0 {
				cur, err := getPlanned(call, a.ID)
				if err != nil {
					return nil, nil, err
				}
				body = cur
			}
			for k, v := range map[string]*string{"date": a.Date, "label": a.Label, "category": a.Category, "merchant": a.Merchant, "recurrence": a.Recurrence} {
				if v != nil {
					body[k] = *v
				}
			}
			if a.LineID != nil {
				body["line_id"] = *a.LineID
			}
			if a.Amount != nil {
				body["amount"] = *a.Amount
			}
			if a.Tags != nil {
				body["tags"] = a.Tags
			}
			if a.ID == 0 {
				return text(call("POST", "/planned-items", nil, body))
			}
			if len(body) > 0 && (a.Date != nil || a.Label != nil || a.Category != nil || a.Merchant != nil || a.Recurrence != nil || a.LineID != nil || a.Amount != nil || a.Tags != nil) {
				if _, err := call("PUT", fmt.Sprintf("/planned-items/%d", a.ID), nil, body); err != nil {
					return nil, nil, err
				}
			}
			if a.Status != "" {
				return text(call("POST", fmt.Sprintf("/planned-items/%d/status", a.ID), nil, map[string]any{"status": a.Status}))
			}
			return text(call("GET", "/planned-items", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "delete_planned_item", Description: "WRITES — read-write token. Removes a planned one-off expense (by id) for good; to drop it only this time, save it with status skipped. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a idArgs) (*mcp.CallToolResult, any, error) {
			if a.ID <= 0 {
				return nil, nil, fmt.Errorf("give the planned expense's id")
			}
			return text(call("DELETE", fmt.Sprintf("/planned-items/%d", a.ID), nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_goals", Description: "The wish list: goals in priority order (price, saved, remaining, ETA, per-month need for a target date) and the funding month — income, paid yourself first, spending, left over, available — with the suggested split. Each goal's held is the money set aside for it in a savings account; pots are those accounts with balance, set aside and free."},
		func(ctx context.Context, r *mcp.CallToolRequest, a monthArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/goals", vals("month", a.Month), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "save_goal", Description: "WRITES — read-write token. Adds a wish-list goal (no id) or changes one (only the fields given change); funding_line_id pays it from a budget line's fund (then the forecast doesn't add it on top); priority_ids reorders the list. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a goalArgs) (*mcp.CallToolResult, any, error) {
			if len(a.PriorityIDs) > 0 {
				if _, err := call("POST", "/goals/order", nil, map[string]any{"ids": a.PriorityIDs}); err != nil {
					return nil, nil, err
				}
				if a.ID == 0 && a.Name == nil {
					return text(call("GET", "/goals", nil, nil))
				}
			}
			body := map[string]any{}
			if a.ID > 0 {
				cur, err := getGoal(call, a.ID)
				if err != nil {
					return nil, nil, err
				}
				body = cur
			}
			for k, v := range map[string]*string{"name": a.Name, "target_date": a.TargetDate, "note": a.Note, "url": a.URL, "status": a.Status, "tag": a.Tag} {
				if v != nil {
					body[k] = *v
				}
			}
			if a.Target != nil {
				body["target"] = *a.Target
			}
			if a.FundingLine != nil {
				body["funding_line_id"] = *a.FundingLine
			}
			if a.ID > 0 {
				return text(call("PUT", fmt.Sprintf("/goals/%d", a.ID), nil, body))
			}
			return text(call("POST", "/goals", nil, body))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "fund_goals", Description: "WRITES — read-write token. Puts a finished month's left over into goals (the suggested split unless allocations are given). Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a fundArgs) (*mcp.CallToolResult, any, error) {
			allocs := []map[string]any{}
			if len(a.Allocations) == 0 {
				raw, err := call("GET", "/goals", vals("month", a.Month), nil)
				if err != nil {
					return nil, nil, err
				}
				var p struct {
					Proposal []map[string]any `json:"proposal"`
				}
				json.Unmarshal(raw, &p)
				allocs = p.Proposal
			}
			for _, x := range a.Allocations {
				allocs = append(allocs, map[string]any{"goal_id": x.GoalID, "amount": x.Amount})
			}
			return text(call("POST", "/goals/fund", nil, map[string]any{"month": a.Month, "allocations": allocs}))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "remember", Description: "WRITES — read-write token. Saves a lasting fact (decision, plan, life or income change, preference) to the memory every assistant reads. Use on your own when the owner tells you one."},
		func(ctx context.Context, r *mcp.CallToolRequest, a noteArgs) (*mcp.CallToolResult, any, error) {
			return text(call("POST", "/ai/remember", nil, a))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_reconciliation", Description: "Checks each cash, savings and loan account: recorded balances (bank-synced or entered) vs the transactions dated between them, since a date (default 30 days ago). Per account: reconciles (true = matches, or only a payment the bank booked a few days off its date — late_booking), the unexplained total and gaps — timing ones (undone within days) vs lasting ones (a missing, duplicated or mis-assigned transaction)."},
		func(ctx context.Context, r *mcp.CallToolRequest, a reconArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/insights/reconcile", vals("from", a.From), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "ibkr_live", Description: "Live, read-only data from the owner's Interactive Brokers account (when connected in the app, Settings → Banks): 'summary' (net liquidation, cash, buying power), 'positions' (quantity, price, value, P&L, cost basis), 'balances' (cash by currency), 'orders' (live orders and their status), 'instructions' (saved order instructions — not live until the owner submits them in IBKR), or 'trades' for a period. Prefer it over get_portfolio for what IBKR holds right now. It cannot trade. IBKR ends its sign-in every 7 days; if it has lapsed, tell the owner to connect again in the app."},
		func(ctx context.Context, r *mcp.CallToolRequest, a ibkrArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/ibkr/live", vals("what", a.What, "period", a.Period), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_account_history", Description: "Balance points of one account (recorded or bank-synced), from a date — the latest 400 at most."},
		func(ctx context.Context, r *mcp.CallToolRequest, a historyArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/balances", vals("account", a.AccountID, "from", a.From, "limit", "400"), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_forecast", Description: "Cash (checking, savings, cash) month by month for the next 12 months. Default mode plan: each month from the budget lines with their steps and seasons (income; fixed, with the mortgage re-priced after its rate reset; saving; monthly spending lines at their usual use of the limit, seasonal ones in full; a fund spends only its planned one-offs and its usual unplanned month — what it sets aside stays in cash; planned one-offs in their month; spending no line covers at its median month; unplanned extras: half of what real months ran over the plan on average over the last 12 months, since real months bring trips and repairs no line expects), every amount with its source in lines; plus dated yearly bills, income tax in April (unless planned as a one-off) and wish-list goals for their price less what was spent and what is planned under their tag; compare puts each spending line's plan beside its last 12 months. Plan mode also gives end_low/end_high per month (10th–90th percentile of month-end cash if months spread like the past year's around the line; lowest_low, below_floor_low: say how likely, not just the line). mode history: the past year's averages for variable spending, with the plan's known fixed and saving steps, the loan reset, a trip goal's planned one-offs in their months and the tax in April; both: the plan with history beside it. Says the first month below the emergency target or out of cash. Pass scenario fields to compare a what-if with the baseline (it does the arithmetic — use it instead of calculating). Bonuses and extra investing are not in the baseline."},
		func(ctx context.Context, r *mcp.CallToolRequest, a forecastArgs) (*mcp.CallToolResult, any, error) {
			mode := a.Mode
			if a.Gross == 0 && a.Income == nil && a.Saving == nil && a.EverydayPct == 0 && len(a.Purchases) == 0 && len(a.SkipGoals) == 0 {
				return text(call("GET", "/forecast", vals("mode", mode), nil))
			}
			a.Mode = ""
			b, _ := json.Marshal(a)
			return text(call("GET", "/forecast", vals("scenario", string(b), "mode", mode), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_stress_test", Description: "Crisis stress tests over the next 24 months, from the cash forecast: losing income (job loss 6 months, long job search 12 months, 20% pay cut, long illness, parental leave), markets falling (2008-size crash, crypto winter, housing slump with rates up), costs rising (Euribor +3 points, inflation like 2022, a €10,000 bill) and several at once (deep recession, 1970s stagflation, everything at once). Each says when cash would run short; investing stops first (saving_cut, level pause = nothing to sell), then reserves are sold (investments, crypto, III pillar after ~15% tax — never the II pillar, property or car), whether even those run out (short = deepest shortfall), the cost lost for good (cost) apart from the drop still held on paper (paper_loss; locked_in = the part made real by selling after it), and levers; plus the no-income runway and the emergency target in months of a usual month's cost (floor_months) against the months it was set to (target_months). Pass shock fields to test a crisis of your own (it does the arithmetic — use it instead of calculating)."},
		func(ctx context.Context, r *mcp.CallToolRequest, a stressArgs) (*mcp.CallToolResult, any, error) {
			if a == (stressArgs{}) {
				return text(call("GET", "/wealth/stress", vals("brief", "1"), nil))
			}
			b, _ := json.Marshal(a)
			return text(call("GET", "/wealth/stress", vals("brief", "1", "shock", string(b)), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_fi_plan", Description: "Financial independence as levels, in today's euros: when the safe payout (withdrawal rate) of investable money covers fixed obligations, then essentials, then full spending, then spending +25% — capital needed, progress and date each; coast FI (when contributions could stop and FI still arrives by the target age); yearly projected payout a month; what +€100/250/500 a month does; savings rate; money locked in the II pillar until retirement, and the III pillar balance (cashable early, tax withheld)."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/wealth/fi-plan", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_milestones", Description: "Dated milestones at today's pace: emergency fund full, the next two round figures of liquid wealth, each loan paid off on its schedule, financial independence. Projections from the app's own figures — say so."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/wealth/milestones", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_dip_plan", Description: "The owner's crash plan — for index ETFs (VWCE, VALL, SPYL, SXRV and BCFP by default), or with plan=bets their single stocks at Revolut, or plan=crypto bitcoin (2- and 4-year averages in calendar days): for each fund the price, all-time high and drop from it, 200-day / 2-year / 4-year averages, unfilled price gaps under the price, and the ladder of limit prices — dip (−10% under the 200-day average: nothing extra), then t1, t2, t3 top down by price (2-year average, 4-year average, −44% from the high), each a third of the fund's reserve; a rung backed by an unfilled gap takes the gap's top as its limit. Each rung has a status: order (a limit buy to keep: shares × price), buy (reached in this fall and not bought: put its third in now), bought (a buy in the trades in this fall took it: bought_on, bought_shares, bought_price), hold (plan broken). todo is the fund's one line for today; buy_now is the total to put in now, left the reserve not yet used in this fall, orders the limit buys to keep, monthly the regular amount that never changes, missing the funds whose prices didn't load. Quote these numbers rather than estimating; they are the owner's own rules, not a recommendation."},
		func(ctx context.Context, r *mcp.CallToolRequest, a dipArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/market/dips", vals("brief", "1", "plan", a.Plan), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_forecast_accuracy", Description: "How far to trust the forecast: every day's kept forecast of a month that is over, against what happened. cash: by mode (plan, history) and months ahead (0 = made during that month, 3 = three or more) — n, bias (predicted − actual month-end cash; above 0 = too optimistic), mae (average miss either way) and in_range (share of real month-ends inside plan mode's 10th–90th percentile range, about 0.8 if it is right). projected_left: Home's projected left against what the month really left. Forecasts are kept from the first sync of each day since this was added, so early on there is little to judge — say so."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/forecast/accuracy", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_fees", Description: "What investments cost a year: each fund's ongoing charge plus platform fee (owner's figure, or a typical one for well-known ETFs — say which), € a year, 20-year drag at the expected return, and the saving against a 0.2% index fund; funds without a figure are counted as missing."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/wealth/fees", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_subscriptions", Description: "The subscription audit: regular charges you could cancel (obligations left out) with yearly cost, new ones (first charged within 90 days), ones that began as a free trial, and the owner's keep / cancel-by verdicts — including any charged again after being marked to cancel."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/plan/subscriptions", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_cash_calendar", Description: "Cash (checking, savings, cash) day by day for the next days (default 60): each bill, standing order, transfer and income on its date, the usual everyday spending taken off daily, the lowest day and the first day under the emergency floor or below zero."},
		func(ctx context.Context, r *mcp.CallToolRequest, a daysArgs) (*mcp.CallToolResult, any, error) {
			q := url.Values{}
			if a.Days > 0 {
				q.Set("days", fmt.Sprint(a.Days))
			}
			return text(call("GET", "/plan/calendar", q, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_payday_runbook", Description: "Pay yourself first, as a checklist for the latest salary: each saving line's amount with the account it usually leaves from and goes to, the wish list's share of last month's leftovers, and bill top-ups due this week. Each step says done / partial / todo from the transfers the bank shows since payday. Read-only — it moves nothing."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/plan/payday", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_next_euro", Description: "Where the next sum (default €500) is best put, ranked in the owner's numbers: the emergency buffer while short, the 3rd pillar while this year's 20% refund has room (pre-2025 contracts), a wish-list goal about to miss its date, then extra loan principal at the loan's rate vs investing at the expected return minus 2 points for uncertainty; the sum split down that list. Use it instead of reasoning out returns yourself."},
		func(ctx context.Context, r *mcp.CallToolRequest, a amountArgs) (*mcp.CallToolResult, any, error) {
			q := url.Values{}
			if a.Amount > 0 {
				q.Set("amount", fmt.Sprint(a.Amount))
			}
			return text(call("GET", "/plan/next-euro", q, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_lifestyle_creep", Description: "Lifestyle creep: the last 12 complete months against the same 12 months a year earlier (years=3 for three) — income, spending and essential growth in %, the gap in points, the categories that grew and fell most, and regular bills that started since."},
		func(ctx context.Context, r *mcp.CallToolRequest, a creepArgs) (*mcp.CallToolResult, any, error) {
			q := url.Values{}
			if a.Years > 0 {
				q.Set("years", fmt.Sprint(a.Years))
			}
			return text(call("GET", "/insights/creep", q, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_habits", Description: "Spending habits over complete months, on spending by choice (obligations left out): purchases a month and the usual (median) purchase, buys under €10, days with spending, when in the month (days 1–10 / 11–20 / 21–end) and the week it goes, eating out against groceries, each calendar month's average over three years, and the last three months against the same three a year earlier."},
		func(ctx context.Context, r *mcp.CallToolRequest, a habitsArgs) (*mcp.CallToolResult, any, error) {
			q := url.Values{}
			if a.Months > 0 {
				q.Set("months", fmt.Sprint(a.Months))
			}
			return text(call("GET", "/insights/habits", q, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_price_creep", Description: "Price creep on regular bills: each bill's latest charge against the one about a year earlier (% and € a year), renewals in the next 45 days (yearly ones found over two years), the personal inflation rate (those bills' price change weighted by annual cost) and Lithuania's official HICP rate when available."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/insights/prices", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_decisions", Description: "The decision journal: purchases being considered (with cooling-off date), being saved for on the wish list (status saving, goal_id), bought or skipped, and how bought ones were rated (worth it yes/meh/no); plus the record — money kept by skipping, money regretted, worth-it rate by category."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/plan/decisions", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_decision_impact", Description: "What a purchase of a given amount would do, as plain sentences: share of this month's left to spend, days of usual spending, buffer months after paying from cash, how far the wish list slips, how much later financial independence comes."},
		func(ctx context.Context, r *mcp.CallToolRequest, a amountArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/plan/decisions/impact", vals("amount", fmt.Sprint(a.Amount)), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "log_decision", Description: "WRITES — read-write token. Writes a purchase being considered into the decision journal (title, amount in euros, optional category id and note); it starts 'thinking' with a cooling-off date by size. It never decides, rates or deletes. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a decisionArgs) (*mcp.CallToolResult, any, error) {
			return text(call("POST", "/plan/decisions", nil, map[string]any{"title": a.Title, "amount": a.Amount, "category": a.Category, "note": a.Note}))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_ownership_costs", Description: "True cost of owning each property and vehicle over the last 12 months: running costs (spending tagged with it, by category), loan interest, value lost or gained, and what the owner's equity would earn invested (an estimate); a year and a month; per km for vehicles and a verdict against the owner's alternative (taxi/rental per km, or rent) when set."},
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/wealth/ownership", nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_tax", Description: "Lithuanian income declaration (GPM311, due 1 May) estimate for a year: salary above the 25% bracket left to pay, interest and investment gains above their €500 exemptions, the 3rd-pillar refund (only contracts signed before 2025), dividends note; due and refund totals. Estimates from the ledger — say so; VMI's pre-filled declaration is what counts."},
		func(ctx context.Context, r *mcp.CallToolRequest, a yearArgs) (*mcp.CallToolResult, any, error) {
			q := url.Values{}
			if a.Year > 0 {
				q.Set("year", fmt.Sprint(a.Year))
			}
			return text(call("GET", "/tax", q, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_fun_facts", Description: "Fun statistics from the whole history: employers ranked by what they paid, the first pay cheque, lifetime income, most visited shops and where the most money went, little habits added up (coffees, fast food, fuel…), the biggest purchase and day, the big spending weekday, the priciest trips, the biggest spending year. Obligations are left out. Optional from/to limit it to a period."},
		func(ctx context.Context, r *mcp.CallToolRequest, a periodArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/insights/fun", vals("from", a.From, "to", a.To), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_usage", Description: "How the owner uses this app, from its private on-device analytics (180 days kept; off switch in Settings → Usage): sessions, views and raw event total (events), each page's views, average and total time, bounces (opened and left within seconds) and last visit; the most clicked buttons and links per page; hunts (pages reached only after several quick hops, with the usual entry page and path); views per day; known pages never opened (unused); the app's own layout suggestions; names maps each path to its page title. events=true adds the raw log (view: path, from, dwell_ms; action: path, click label with numbers replaced by #, x/y 0–1 on the page, viewport width vw) — the newest `limit` events, total in summary.events. For improving the app's layout and navigation, not about money."},
		func(ctx context.Context, r *mcp.CallToolRequest, a usageArgs) (*mcp.CallToolResult, any, error) {
			days := ""
			if a.Days > 0 {
				days = fmt.Sprint(min(a.Days, 180))
			}
			sum, err := call("GET", "/usage/summary", vals("days", days), nil)
			if err != nil || !a.Events {
				return text(sum, err)
			}
			limit := 500
			if a.Limit > 0 {
				limit = min(a.Limit, 600) // ≤ ~200 B a click: stays under the 200 kB reply cap
			}
			if days == "" {
				days = "30" // the same window as the summary
			}
			evs, err := call("GET", "/usage/events", vals("days", days, "limit", fmt.Sprint(limit)), nil)
			if err != nil {
				return nil, nil, err
			}
			// Summary first: if the reply cap ever cuts, it cuts the log, not the totals.
			b, err := json.Marshal(struct {
				Summary json.RawMessage `json:"summary"`
				Events  json.RawMessage `json:"events"`
			}{sum, evs})
			return text(b, err)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_market_buzz", Description: "News headlines, public social chatter and Fear & Greed for a ticker. Social chatter is unverified — say so."},
		func(ctx context.Context, r *mcp.CallToolRequest, a tickerArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/market/buzz/"+url.PathEscape(strings.ToUpper(a.Ticker)), nil, nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_month_review", Description: "A month's review as the app shows it: income, spending and saving vs the previous month and the six-month average, a verdict, highlights, the net worth change, categories vs their norm, top expenses (choices; fixed commitments totalled apart in commitments) and income, each day's spending net of refunds (negative = more came back that day) and money in by the date it arrived, a 12-month trend, the budget brief, money owed to the owner and data checks. For the month in progress flow.savings_rate is so far and flow.projected_savings_rate / projected_saved the month-end estimate (fixed bills still to come, usual rest of the month), which the verdict (“Heading for …”) judges by. Default: the current month."},
		func(ctx context.Context, r *mcp.CallToolRequest, a monthArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/insights/month", vals("month", a.Month), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_net_worth_movement", Description: "Which accounts drove net worth between two dates: each account's balance at the start and end and the change, largest first. Default: the last 12 months."},
		func(ctx context.Context, r *mcp.CallToolRequest, a periodArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/networth/movement", vals("from", a.From, "to", a.To), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_trip_untagged", Description: "For a trip with real dates: spending inside the dates that lacks its tag — likely (paid away from home) and maybe (merchants also paid at home) — and travel bookings made before it. Tag the right ones with tag_trip after the owner confirms."},
		func(ctx context.Context, r *mcp.CallToolRequest, a tripTagArgs) (*mcp.CallToolResult, any, error) {
			return text(call("GET", "/trips/untagged", vals("tag", a.Tag), nil))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "set_trip_dates", Description: "WRITES — read-write token. Sets a trip's real first and last day (tag trip:<name>), so new expenses inside them get the tag by themselves; clear=true removes the dates. Confirm first."},
		func(ctx context.Context, r *mcp.CallToolRequest, a tripDatesArgs) (*mcp.CallToolResult, any, error) {
			if a.Clear {
				return text(call("DELETE", "/trips/dates", vals("tag", a.Tag), nil))
			}
			return text(call("PUT", "/trips/dates", nil, map[string]any{"tag": a.Tag, "start": a.Start, "end": a.End}))
		})
	addPrompts(s)
	return s
}

func orNull(b []byte) string {
	if len(bytes.TrimSpace(b)) == 0 {
		return "null"
	}
	return string(b)
}
