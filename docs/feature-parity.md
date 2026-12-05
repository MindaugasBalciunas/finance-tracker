# v1 → v2 feature parity

Every v1 capability, where it lives in v2, and what was deliberately retired. "Covered by" names the test that guards it.

## Kept (reworked)

| v1 | v2 | Covered by |
|---|---|---|
| Dashboard (net worth, cash flow card, AI insight card, AI spend card) | **Home**: true net worth incl. house/car/mortgage with 30d/YTD/12m deltas and sparkline, month vs typical, saved & savings rate, safe to spend, emergency fund, plan pulse, running-hot categories, upcoming recurring charges, stale balances, recent transactions; "Brief me" asks the CFO | `cfo/TestBuildOverview` |
| Transactions page: filters, labels any/all, amount range, bulk label, delete | **Ledger → Transactions**: search, period chips, category/account/tag (any/all)/merchant/amount filters, sort, bulk category/tags/delete | `ledger/TestListFilters`, `api/TestBulkSplitOwed` |
| Add/edit transaction, category & label suggestions, suppressed rule labels | Transaction editor: merchant → category + tags from rules and history, suppressed tags respected; property/car/loans never offered as "paid from" | `ledger/TestEngineApply`, `ledger/TestValidate` |
| Manual transaction moves the account balance (balance note) | Same, for accounts not synced with a bank; update/delete reverse it | `wealth/TestApplyDelta`, `api/TestTransactionLifecycleMovesCashBalance` |
| Receipt scan (AI vision) | Scan button (camera) → prefilled editor; only real money accounts accepted | `ai/TestScanReceipt` |
| Splits, owed money, repayments | Split in the editor (parts, owed-by), "Owed to you" with one-tap repayment | `ledger/TestSplitAndUnsplit`, `api/TestBulkSplitOwed` |
| Categories (flat) + 135 labels | Two-level categories + merchant field + tags (people, properties, trips) | `importv1/TestMapTx` |
| Label rules, preview, reapply, rename/merge/delete labels, label stats | **Settings → Rules** (preview against the ledger, save & apply to history), **Settings → Tags** (rename/merge/remove incl. rules and budgets) | `ledger/TestPreviewAndApplyRuleToHistory`, `ledger/TestRenameTagUpdatesRulesAndBudgets` |
| Balances page, snapshots, built-in + added accounts, allocation, trend | **Wealth → Net worth**: stacked history by group (liquid-only toggle), accounts by group with stale flags, account history, quick "Update balances" (BTC by quantity × price) | `wealth/TestSnapshotCarriesValuesForward`, `api/TestWealthPlanInsightsEndpoints` |
| Assets page (house, car, solar, loan fields) | Property/vehicle accounts with valuation history; **Wealth → Loans**: balance, rate, next interest/principal, payoff, equity/LTV, rate-reset warning, 12-month paid, reconstructed history | `wealth/TestLoans` |
| Stocks: portfolio, live prices, history, analyst targets, trades | **Wealth → Investments**: positions (avg cost, live value, EUR gains), position chart with your average, analyst targets, trades CRUD | `wealth/TestPortfolioAverageCost`, `market/*` |
| Budget engine (fixed/investment/spending, funds, yearly, dated amounts, suggestions, unbudgeted, safe to spend, income modes incl. LT net from gross) | **Plan** — same engine semantics on the new categories; one-tap "Apply from this month" / "Make it a fund" | `plan/TestCompute*`, `plan/TestIncomeBaseModes` |
| Trips (suggest, assign, rename, summarise) | **Plan → Trips**: per-trip totals and per-day cost (prepaid bookings don't stretch the trip), suggestions with one-tap tagging; rename via Tags | `plan/TestTrips` |
| Reports (category charts, cumulative spending, growth, label chart, balance trend) | **Insights**: cash flow (12M/24M/5Y + every year table), savings rate by month, spending breakdown with change vs previous window and drill-down, month-to-date pace vs typical (spending alone and with net investing), monthly trends by category or subcategory, year review; recurring costs under **Plan → Recurring**, FI projection and the tax estimate under **Wealth → Independence / Taxes** | `insights/*` |
| Review page (monthly highlights) | **Insights → Review (Month/Year)**: verdict, highlights vs last month and the 6-month norm (a salary booked early next month — by the salary rule's paid-by day — is counted, not reported as a bad month), net-worth move, categories vs norm, spend calendar, top expenses/income, budget brief, owed, checks; Home nudges during the first week of a month | `cfo/TestMonthReview`, `cfo/TestLateSalaryIsExplained` |
| Bank (PSD2): settings, bank list, consent, callback (auto + pasted URL), account mapping, sync one/all, 90-day first window + 7-day overlap, reservations, released holds, staged queue, verdicts, edit, dismiss/restore, merge/unmerge, auto-link certain matches, a transfer reported by both banks kept as one transaction, bank balances summed per account | **Ledger → Bank inbox** + **Settings → Banks** — all of it, v1 external ids preserved so nothing re-imports | `bank/sync_test.go` (staging, idempotency, dismissals, reservations, linking, expiry), `bank/adapter_test.go` (captured narratives), `bank/mirror_test.go` (two-bank transfers) |
| AI chat with tools, images, charts, history, web search, market buzz | **Ask CFO**: tools redesigned for v2 (overview, search, cash flow, breakdown, net worth, plan, recurring, FI, loans, portfolio, quote, buzz, trips, reference, inbox) + confirmed writes | `ai/TestChatToolLoopAndHistory`, `ai/TestReadToolsAnswer` |
| AI memory of decisions | `remember` tool → "Remembered decisions" (editable), injected into every chat and MCP context | `ai/TestWriteToolsAndMemory` |
| AI rule review / labeling / view summaries / forecast / generated insights | Ask CFO with the data tools; "Ask CFO" / "Brief me" buttons on Home, Plan, Wealth and Insights open the chat with the question prefilled | `ai/TestReadToolsAnswer` |
| AI settings (Claude API or gateway, model list, test, on/off), context document, spend + top-ups | **Settings → AI** (key never echoed) | `ai/TestGatewayAuthAndErrors`, `api/TestSecretsNeverEchoed` |
| MCP server (read tools, read-write tools incl. the plan) | `finance-tracker-mcp` v2 (same token model; works behind nginx basic auth via `FT_BASIC_AUTH`); sends Ask CFO's shared rules as instructions and offers month_close / budget_review / wishlist_review / reconcile_recent prompts | `api/TestAuthBoundaries` (token scopes), `mcp/TestInstructionsPromptsAndReconciliation` |
| Claude chat custom connector (remote MCP) + live IBKR | `/mcp` with OAuth 2.1 (DCR, PKCE, owner's consent at `#/connect`, read-only or read-write, rotating refresh tokens, revoke in Settings → Security); same tools incl. `ibkr_live` via `GET /api/ibkr/live` | `api/TestMCPConnector`, `api/TestMCPRefusesAPITokens`, `oauth/TestOAuthExpiryAndBinding`, `oauth/TestAllowedRedirect`, `test/nginx_gate.sh` |
| Same tools in Ask CFO and MCP | One name per tool in both (account history, forecast what-ifs, tax by year, fun facts by period, market buzz, month review, data checks, money owed, net worth movement, trip dates and untagged trip spending); writes agree | `ai/TestToolParityWithMCP`, `api/TestMCPConnector` |
| (new) Usage analytics for layout work | Settings → Usage summary; `get_usage` MCP tool (summary + optional raw log, ro/rw tokens and connectors; recording and clearing stay session-only) — MCP only, not in Ask CFO | `usage/TestHuntsBouncesAndPrivacy`, `api/TestAuthBoundaries`, `api/TestMCPConnector` |
| Balances vs ledger reconciliation | `GET /api/insights/reconcile`, `get_reconciliation` in Ask CFO and MCP (timing gaps, late bookings, lasting gaps) | `insights/TestReconcile`, `insights/TestReconcileLateBooking` |
| PIN lock, brute-force throttle, passkeys, API tokens (ro/rw) | Same; sessions now persist across restarts (stored hashed) | `auth/*` |
| Cross-origin write guard, body limits | Same | `api/TestCrossSiteWritesBlocked` |
| Full backup / restore (finances.json), CSV export, AI zip, nightly + pre-migration snapshots | Backup (table dump; secrets only on request; restore keeps this instance's secrets), CSV, AI dataset zip, nightly/pre-migration/pre-restore/manual snapshots, v1 backup import | `backup/*`, `api/TestBackupRestoreThroughAPI`, `api/TestImportV1AndExports`, `db/TestBackupRetention` |
| Startup data repairs | Replaced by a one-time verified conversion (`boot`), then numbered migrations | `boot/*`, `importv1/TestConvertFromV1DatabaseCarriesSecretsAndBankState` |

## Gaps found in the second audit and closed (v2.1)

| v1 | v2.1 | Covered by |
|---|---|---|
| Balance-page allocation and "what changed" | **Wealth → Net worth**: allocation bar + per-account movement over the selected range | `wealth/TestMovementAndScenarios` |
| Stock forecast (portfolio at analyst targets) | **Wealth → Investments → Scenarios**: low/mean/high in EUR, coverage share | `wealth/TestMovementAndScenarios` |
| Budget year view | **Plan → The year at a glance**: line × month grid, over-budget flagged | `plan/*` |
| Label chart / label stats | Spending "By tag" card; tag merge suggestions (plural, separator, one-letter typos) in Settings → Tags | `insights/TestTagTotals`, `ledger/TestSuggestTagMerges` |
| AI labeling / rule review | Editor "describe it" AI fill, "Always file X as Y" rule checkbox; **Ledger → Tidy up** queue for vague categories with history and AI proposals | `ai/TestAssistAndTidy`, `api/TestNewInsightAndTidyEndpoints` |
| Data health warnings | `Checks`: stale balances, old valuations, loan rate reset, consent expiry, inbox, vague categories, backup age — on Home and in the month review | `cfo/TestChecks` |
| AI credit top-ups | Settings → AI: top-ups list (add/delete), spend vs credit | `api/TestNewInsightAndTidyEndpoints` |
| Bank setup help | Settings → Banks step-by-step guide | — |
| Export for sync without touching the backup reminder | `?purpose=export` | `api/TestNewInsightAndTidyEndpoints` |

## Added in v2.1.1–2.2

| Area | Change | Covered by |
|---|---|---|
| Settings | Absolute tab links (stacked `/settings/a/b/c` paths fixed, unknown paths recover); same tab bar as other pages; **Export for AI** zip (PROMPT.md, loans.csv, today.json) with phone share sheet | `test/settings-nav.test.tsx`, `api/TestImportV1AndExports` |
| Net worth | "Liquid only" on Home and Wealth, remembered on the server (`/api/prefs`); II/III pillar pensions count as liquid (migration 2, also applied to older backups on restore) | `api/TestPrefsPersist`, `cfo/TestBuildOverview`, `db/TestPensionsBecomeLiquid` |
| Home | Balance-sheet breakdown (assets − debt = net worth) instead of a sideways-scrolling chip row | — |
| Wealth | Structured loan editor (rates, reset, payment, dates, owed balance); property & car valuations folded away in "Update balances" | — |
| Ask CFO | Model picker in the chat header | — |
| UI | Firefox/mobile: sheet footer padding, consistent select chevrons, tab bars without vertical scrollbars, stable page width (`scrollbar-gutter`) | Firefox Playwright sweep |

## Added in v2.3

| Area | Change | Covered by |
|---|---|---|
| Recurring | Add, edit (amount, cadence incl. quarterly, category, next date, note), mark not recurring, restore, reset to detected; same list feeds Home "Coming up" and the AI (migration 3, `recurring_items`, in backups) | `insights/TestRecurringEditsHideAndManual`, `api/TestRecurringCRUD` |
| Charts | Donuts: spending by category; "Where my money is" — stacked balances per account over time + today's split, with a switch per account (remembered); net worth line over the stacked groups | — |
| Periods | 3M / 6M / YTD added to net worth, cash flow, trends, spending and positions; each chart's choice remembered on the server | `api/TestPrefsPersist` |
| Accounts | Settings → Accounts: hide closed/unused accounts (Luminor) from Update balances, pickers and Wealth lists | — |

## Added in v2.58

| Area | Change | Covered by |
|---|---|---|
| Plan → Budget | Payday checklist on the lines: saving lines show their route (Swedbank → IBKR) and tick off from the bank over the calendar month; fixed lines show paid / due dates | `cfo/TestRunbook*` (incl. salary paid in parts), `test/planning.test.tsx` |
| Wish list | Decision journal folded in: "Thinking of buying…" with live impact, cooling-off by price, Bought / Save for it / Let it go, "worth it?" 60 days after buying; a goal from a decision carries its status back (migration 18, `decisions`, in backups); where the next euros go | `decisions/*`, `goals/TestDecisionFollowsItsWishListGoal`, `cfo/TestNextEuro*`, `backup` round-trip |
| Insights → Drift | Lifestyle creep (1 or 3 years, what grew and fell), price creep with renewals (yearly bills found over two years), personal inflation vs Eurostat HICP (plan changes left out) | `insights/TestLifestyleCreep*`, `TestPriceCreep*`, `TestPersonalInflation*`, `market/TestParseHICP*` |
| Insights → Trends | Habits on spending by choice: now vs a year ago (spent, purchases, usual purchase, buys under €10, eating out, weekends, days), how often you buy, the usual purchase, when in the month, days of the week, eating out vs groceries, your year (3-year seasons); every figure but the weekday chart opens its transactions in the Ledger (which now takes min/max amounts from a link); `get_habits` for Ask CFO and MCP | `insights/TestHabits*`, `api` token + MCP read-only rows, `test/money.test.tsx` |
| Wealth → Ownership | True cost of the car and house: running costs (tag or the only vehicle's untagged car costs), interest, value lost (a property revaluation shown, not counted), money tied up; vs taxi per km or rent | `wealth/TestOwnership*` |
| Home | Desktop: net worth and Recent left, the month (left to spend, payday, tiles incl. due-in-7-days and next payday) right; reminders for payday, decisions and renewals | `cfo` overview tests, Firefox sweep |
| Home, Plan | Free money card: the month from the salary — income − fixed − saving = free money; spent split into essential and optional by each payment's category; kept in funds; left to spend (the same figure as Left to spend). On Home for this month (taps through to Plan), on Plan for whichever month is open | `plan/TestFreeBudget*`, `cfo/TestOverviewFreeBudgetShowsSpendingLinesWithWantsApart`, `cfo/TestEveryMonthsPlanReportCarriesItsSpendingBudget`, `plan/TestFreeMoneyFromSalaryAddsUpToLeftToSpend`, `web freemoney.test.tsx` |
| Ledger | Essential / Optional filter (`need=`): the month's free-spending expenses by their category's essential flag, fixed lines left out — the Free money card's split, to the cent; its rows open it; one total with a switch; `search_transactions` takes `need` too | `api/TestLedgerNeedFilterMatchesTheFreeMoneySplit`, `web ledger-need.test.tsx` |
| Insights → Optional | Optional spending: this month vs a usual month and the last 12; essential/optional by month; top categories and places; leak signals — spent after the month's free money ran out, small and often (<€15, 6+ in 90 days), payday splurge, creeping places, convenience food, big one-offs (€250+, no fund or trip; the whole list) — each opening its payments in the Ledger, each single payment opening itself; every "last 12 months" figure is the twelve complete months with this month apart, a place's or category's monthly figure is its 12 months over 12 (shown only when paid in 6+ months), and a payment in two leak cards says so; Ask CFO asks quality-of-life vs reckless | `cfo/TestOptionalInsightsFindWhereOptionalMoneyLeaks`, `cfo/TestOptionalLeaksIgnoreNoiseAndNewPlaces`, `cfo/TestOptionalFiguresAgreeWithEachOther`, `api/TestOptionalInsightsRoute`, `web optional.test.tsx` |
| Insights → Optional | Worth it or a leak?: your verdict (worth it / cut / not sure) on each place you keep going back to (3+ payments in the 12 months, trip-tagged ones aside) and each big category, with a suggestion and its reason from the data; the 12 months' optional spending by verdict; Cutting back follows each cut against what it cost when judged (migration 20, `optional_verdicts`, in backups) | `cfo/TestOptionalJudgeSumsVerdictsSuggestsAndFollowsUpCuts`, `api/TestOptionalVerdictsAreTheOwnersToSet`, `backup` round-trip fixtures, `web optional.test.tsx` |
| Ledger, Insights → Optional | Must or Optional per payment: swipe a Ledger row left (or press its Must/Optional pill) to mark an expense, Clear to go back to its category; the same choice (By category / Must / Optional) in the add and edit form; the mark wins over the category's essential flag on the Free money card, in the Ledger's Spending filter and in Insights → Optional; rows a fixed line claims carry no mark (migration 21, `transactions.need`; session-only) | `api/TestMarkingAPaymentMustOrOptionalMovesItInEverySplit`, `api/TestLedgerNeedFilterMatchesTheFreeMoneySplit`, `plan/TestFreeMoneyFollowsThePaymentsOwnMark`, `entry/TestEditKeepsTheNeedMarkAndAKindChangeDropsIt`, `backup` round-trip fixtures, `web ledger-mark.test.tsx` |
| Settings → Security | Sync token (`ftsy_`): downloads the plain backup at `/sync/backup.json` and nothing else, so a local copy follows production without a sign-in; past the web password for that one path only | `api/TestSyncTokenDownloadsThePlainBackupAndNothingElse`, `test/nginx_gate.sh`, `web synctoken.test.tsx` |
| UI | One card system (section hue, colour by meaning, gradient rim, pointer spotlight), compact two-column desktop layouts, dates without the current year | Firefox sweep 390px / 1440px, light and dark |
| AI / MCP | Eight planning tools with the same names in Ask CFO and MCP; `log_decision` the only new write (rw tokens) | `ai/TestPlanningTools`, `api/TestMCPConnector`, `api/TestAuthBoundaries` |

## Added in v2.59

| Area | Change | Covered by |
|---|---|---|
| Wealth → Independence | Levels of freedom (obligations, essentials, full, comfortable) with capital, progress and date; when you can stop adding money (coast) for the target age and 55/60/65; projected monthly payouts against obligations, essentials and spending, over 1/3/5/10 years (month by month) or 30 years, with where the span ends; what +€100/250/500 buys; milestones timeline | `cfo/TestFIPlan*`, `cfo/TestMilestones*`, `api/TestFIPlanMonthlyPointsOnlyWhenAsked`, `test/money.test.tsx`, `test/lib.test.ts` |
| Wealth → Stress test | Leads with how many crises you get through (a bar by outcome) and how long money lasts with no income (cash alone, then selling investments, crypto and the III pillar after tax); fourteen ready-made crises in four groups — losing income (job loss, long job search, pay cut, long illness, parental leave), markets falling (crash, crypto winter, housing slump), costs rising (rate rise, inflation like 2022, a €10,000 bill), several at once (deep recession, stagflation, everything at once) — played out on the 24-month cash forecast with when cash runs out (investing stops first; "Invest less" when that is enough), what would be sold, any shortfall, the cost lost for good apart from the drop still on paper, and levers; a warning when the emergency fund covers fewer real months than meant; each crisis a row that opens in place; "Change the numbers" carries a crisis into your own (main fields, more on demand); fine print folded under "How this works" | `cfo/TestJobLoss*`, `cfo/TestDeepRecession*`, `cfo/TestRateRise*`, `cfo/TestCustomShock`, `cfo/TestPresetsAreGroupedAndSane`, `cfo/TestInvestingStopsBeforeAnythingIsSold`, `api/TestStressTestFromThePage`, `test/stress.test.tsx` |
| Wealth → Investments | Fee analyser: each fund's yearly cost and 20-year drag vs a 0.2% index fund; typical figures for well-known ETFs, the owner's for bank and pension funds | `wealth/TestFeeAnalyser*` |
| Plan → Recurring | What it costs a month/year up top, then bills, transfers and income; beside them (below on a phone) the subscription audit — yearly cost, new subscriptions caught early, free trials, keep / cancel-by with reminders and a warning if charged after; only undecided ones stay open, each opens its transactions — and "looks recurring" suggestions; any transaction can be marked a recurring payment in its editor (an existing item, or a new monthly one made from it) — it then counts as that item paid for its month whatever the bank calls the merchant, and isn't counted again under the bank's name | `insights/TestSubscriptionAudit*`, `web/merchants.test`, `insights/TestMarkedPaymentCountsForItsItemOnly`, `insights/TestLinkingRules`, `api/TestMarkingATransactionRecurring` |
| Fun facts → Dating | With a Dating category: what dates cost (count of date days, average) and where that money went (food & drinks, flowers, outings, gifts — read from notes, English or Lithuanian), flowers bought and how often, the biggest date with its note, and spending with the person tagged on most dates outside dating (trips, hotels) | `insights/TestDatingFacts` |
| Insights → Merchants | Who was paid in a period: spend net of refunds, visits, average ticket, trend vs the equal period before, first/last paid, usual category and logo; new places; regulars that stopped; a merchant sheet with 12 months of spend and links into the Ledger (spellings merged as the Ledger's merchant filter matches them) | `insights/TestMerchants*`, `api/TestMerchantInsights`, `web/merchants.test` |
| Plan → Cash | Next 60 days day by day: every bill, transfer and salary on its date, daily balance against the emergency floor | `cfo/TestCashFlowCalendar*` |
| Plan → Forecast | The year ahead from the budget lines with their steps (alimony from January, ETF from June), the mortgage re-priced after its rate reset from the base rate you expect, spending lines at what each usually uses of its limit, what no line covers at its median month, income tax in April; each month opens to every amount and where it comes from; "From the past year" switches to the averages; plan against the past year by line; what-ifs on either | `cfo/TestPlanForecastFollowsTheBudgetLines`, `cfo/TestALoanStepOverridesTheComputedReset`, `cfo/TestPlanForecastUsesUsageAndTheMedianOfUncoveredSpending`, `cfo/TestCashForecast` |
| Plan → Goals: paid from a budget line | A goal (a trip) paid from a line's fund counts the fund and its tagged spending toward its price (€3,352 − €380 − €1,050 = €1,922 to go), is judged against what the line adds by its date, takes nothing from the month's left over and isn't added on top in the forecast | `cfo/TestPlanForecastFollowsTheBudgetLines`, `goals/TestGoalLinksToASpendingLineAndLosesItWithTheLine` |
| Plan → Budget: planned one-offs | A one-off on the line that pays it (date or month, amount, yearly or not): it raises a monthly line's limit that month and is spent from a fund, which says what it must add a month for it; payments that look like it paid wait for a tap (same line, 45 days and 30% when a shop or tag agrees, else 10 days and 10%); a yearly one comes back at what it cost; skip it this time; on the forecast, the cash calendar (€250 or more) and the month review (planned vs paid) | `plan/TestAPlannedOneOffRaisesItsLinesLimitThatMonth`, `plan/TestPlannedOneOffsMatchTheirPayments`, `plan/TestAFundSaysWhatItsPlannedOneOffsNeed`, `plan/TestAnUnnamedPlannedItemMatchesStrictly`, `cfo/TestPlannedOneOffsInTheForecastAndCalendar` |
| Plan → Budget: seasonal lines | 12 calendar-month weights on a monthly line, scaled to average 1.00 so the year stays 12 × the amount; suggested from the last 24 months (median per calendar month, without trips, planned one-offs and €250+ one-offs; pulled toward even under 18 months); a month's own amount ("only this month") beats the season; funds still put the same amount aside; the forecast follows the months | `plan/TestASeasonalProfileShapesTheYear`, `plan/TestSuggestSeasonReadsTheLinesPast`, `api/TestSeasonalProfileThroughTheAPI` |
| Merchants | Logos from a built-in list of merchant sites (server fetch: listed hosts only, public addresses only, images only, cached beside the database), on a white tile (or the logo's own colour); bank fees show their bank, and accounts their bank (never a house or car); shown wherever merchants are listed (Ledger, bank inbox, tidy-up, Recurring bills/income/standing orders and suggestions, yearly bills, Spending, Merchants, subscriptions, price creep, Fun facts rankings, the editor's quick picks); Revolut and McDonald's come from revolut.me / mcdonalds.lv because their main sites refuse automated requests; loan interest shows the bank holding the loan; bank connections and the balance update sheet show their banks; Settings → Logos lists merchants without one and takes your own upload (kept in backups) | `logos/*`, `api/TestAuthBoundaries`, `api/TestLogoServedAsAnImageOnly`, `web/logos.test` |
| Settings | Same card style as the rest: icons, colour by meaning, two columns on desktop | Firefox sweep |

## Added in v3.3

| Area | Change | Covered by |
|---|---|---|
| Wealth | **Investments → Dip plan / Bets / BTC**: a crash-plan ladder per fund (−10% under the 200-day; 2-year, 4-year and −44% rungs, each a third of the reserve; gap tops as limits), recomputed daily from 10 years of prices. "What to do now", limit orders per fund, bought rungs from the trades, reserve capped at cash above the safety net (funds → bets → crypto), buys on the chart, plan broken after half a year under the 4-year average. Young funds borrow a proxy's history; dollar prices are converted; crypto uses calendar-day windows. Bell note and phone alert per rung; `get_dip_plan` (plan = funds, bets, crypto) for Ask CFO and MCP | `dip/*`, `cfo/TestDipRungReachedReachesTheBellAndPhone`, `cfo/TestDipBetLinksToBets`, `market/TestDaily*`, `api/TestDip*`, `cmd/mcp/TestDipPlanTool`, `web/dips.test.ts` |

## Where v2 is better

- One ledger model (income/expense/transfer, two-level categories, merchant, tags) instead of categories + 135 overlapping labels; mortgage principal counts as invested, refunds reduce spending.
- Property, car and loans can no longer be picked as "paid from"; every spend form offers only real money accounts.
- Month review explains itself (verdict + reasons) and doesn't panic over a late salary.
- Sessions survive restarts; read-only vs read-write tokens are route-exact; 0 known npm vulnerabilities, Go 1.26.8.
- Integer-cent money end to end; first start converts and verifies v1 to the cent or refuses to run.
- One Go binary + static web app; unit + integration tests in CI on every push.

## Retired by design

| v1 | Why |
|---|---|
| Swedbank statement CSV import (normal + enrich modes), INVL pension import, Danske salary recovery | History 2010→2026 is complete; new rows arrive over PSD2. A v1 `finances.json` can still be imported. |
| CSV-parity content dedup (byte-identical comments) | Only needed to dedup against CSV-era rows; v2 dedups on bank ids and links hand-entered rows by amount/date/account. |
| Per-boot data repairs (`applyDataCleanups`, `applyCategoryMigrations`, `CanonicalCategory`) | Applied once during conversion; the new category tree makes them unnecessary. |
| Bulk AI label re-index | Superseded by rules with preview + apply-to-history, and the CFO chat's confirmed edits. |
| Partial JSON export, separate balances.csv | The AI dataset zip carries both. |
| Swagger UI | Internal API; the MCP server and tests document it. |

## Data reconciliation (2026-10-04)

Re-checked against production at 18:00 (prod still on v1): 16/16 conversion checks; 6,422 transactions identical to local plus 2 new PSD2 bank fees on prod; every latest balance equal; net worth identical at all 118 month-ends since 2017; 12 integrity checks clean (no orphan accounts/categories, no self-transfers, no spending from property, no duplicate bank ids, no sign errors). Found and fixed in 2.4.2: a v1 JSON export omits zero balances, which made an emptied BTC wallet carry €509 forward for years when importing from the export (the database path was already right).


`importv1.Verify` runs on every first start and in `make convert`. Results on real data:

| Source | Transactions | Balance values | Yearly totals | Latest balance sheet | Settings/secrets/bank state |
|---|---|---|---|---|---|
| Local v1 database | 6,422 / 6,422, 0 altered | 2,416 checked, 0 differ (exact cents) | 17 years preserved | €58,174.36 = €58,174.37 (BTC rounding) | AI key/model, brief, PIN, passkey, bank credentials, 8 connections, 6 bank ids — all carried |
| Production export (finances.json) | 6,424 / 6,424, 0 altered | 2,199 checked, 0 differ | 17 years preserved | €58,174.36 = €58,174.37 | AI settings + brief, 166 bank ids carried (bank/auth secrets are not in the export; the production database itself is converted and verified on the add-on's first start) |
