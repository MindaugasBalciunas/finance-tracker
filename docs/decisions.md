# Decisions

Product, design and technical decisions, newest first, each with the reason. Add one when a choice would otherwise get re-argued in a later refactor. Format: what was decided, why, what it rules out.

---

## 2026-11-24 · 3.2.0 · Mortgage principal from the balance history; habits, not shops

**Decided:** (1) Old one-row mortgage payments (Sep 2022 – Apr 2026) are split by migration 22: principal = that month's drop in the loan balance (production's history on 2026-11-24), interest = the rest of the payment (the owner's rule, also for payments to Evelina that exceeded the bank's instalment). The fix replays on restoring a pre-22 JSON backup. (2) Insights → Optional judges habits only — paid in 6+ of the last 12 months — as Keep / Cut back; no one-off shops, no guessed "leak" labels. (3) Month review opens on the current month.
**Why:** the owner asked for the principal back to the loan's start, and found "Worth it or a leak?" meaningless: it graded shops like bigbox (one-off electronics) and called DIY runs leaks because they came late in a month. None of its 20 rows had been answered.
**Rules out:** inferring "leak" from timing; asking for a verdict on a single purchase.

## 2026-11-24 · Home: what you see, not what to move

**Decided:** the app is a visualization tool, not the place money is managed — the banks do that. Top-up suggestions are `info` notes, left out of Home's "Needs you" and shown only in the payday card; the "pay yourself first" reminder is a note too. Home gains: an Investments row with today's move in the net-worth panel, saved & invested against the plan and over-budget lines in the month card, the emergency fund under target as a to-do, and "New since you last looked" (rows added since Home was marked seen, `prefs.home_seen`) instead of a fixed six. The "budgets differ from your last 12 months" note shows only in the month's first week.
**Why:** the owner, 2026-11-24: transfer suggestions shouldn't be the focus. Usage: Ledger is the most-tapped exit from Home (rows annotated there), Investments the most hunted-for page, and Insights → Summary (where saving moved in 3.0) is barely opened.
**Rules out:** a "Move €X" strip or headline on Home; Record-a-transfer buttons in "Needs you".
**Also:** for "how much went out, investing included" Home shows Insights → Spending's "This month so far, with investing" chart (`OutPaceCard`) rather than a text line of its own — the owner preferred the chart. It is the one panel shown in two places, by request, like the month chart in 3.0.1.

## 2026-11-23 · 3.0.1 · The month chart stays on Home

**Decided:** Home's month card keeps the day-by-day chart (same chart as Plan → Budget). On Home its short-pay note is left to the card's headline.
**Why:** the owner missed it after 3.0.0 moved it to Plan only. Together with the full-size net-worth panel, it is part of what Home is opened for.
**Rules out:** moving Home's charts elsewhere to "simplify" without asking.

## 2026-11-23 · 3.0.0 · Home is a one-page review

**Decided:** Home reads top to bottom: the full-size net-worth panel with its chart (the owner's favourite part; a compact version was reverted), a **Today** card (verdict: cash risk first, then the month; then "Needs you": the bell's actions, most urgent first), this month, cash until payday, the last 6 transactions.
**Why:** Home is the most-used page (~1,100 views in 60 days, ~5 min each), but it gave a big chart and four cards equal weight, so nothing said what needed attention.
**Rules out:** adding panels to Home that don't answer "what needs me today" or "where do I stand".

## 2026-11-23 · 3.0.0 · Pages by job, not by feature

**Decided:** Home = today, Plan = this month and ahead, Insights = looking back, Wealth = where money ends up. Each panel lives in one place. Insights 9 → 5 tabs, Wealth 8 → 7, Plan gains Cash.
**Why:** 60 days of usage showed Home (1,116 views, ~5 min each) as the daily page, and Investments as the most hunted-for page (25 hunts, ~5 hops). The same panels (left to spend, free money, emergency fund, "plan ended over") appeared on 2–4 pages each.
**Rules out:** copying a panel to a second page. Link to it instead.

## 2026-11-23 · Sub-views look like Ledger's

**Decided:** views that share a tab use the small segmented control (`SubNav`), the same as Ledger → Bank inbox. Every page is also listed in the menu.
**Why:** a first version used pill chips; the owner couldn't find Stress test and the rows looked unlike Ledger's. Stress test went back to its own tab.
**Rules out:** filter-looking controls for navigation; renaming tabs the owner knows ("Recurring" stayed, "Bills" was reverted).

## 2026-11-23 · Salary counts in the month it arrives (Vialet)

**Decided:** rule `{from: 2026-11-01, paid_by_day: 10, in_month: true}`. The owner sets it on prod after 3.0.0.
**Why:** pay lands around the 5th–10th, so each month gets one pay. The standing orders (IBKR on the 1st, SEB on the 16th, Evelina on the 17th) land in the same month as the pay, and the month matches the bank. The old "month before" rule moved only the salary, not the saving done from it.
**Cost accepted:** October 2026 reads low (one pay), with a note on that month.
**Technical:** `paid_by_day` used to mean both "counts for the month before" and "payday". The `in_month` flag splits them, so the cash plan keeps its payday. It's JSON in the plan settings: no migration, ignored by 2.x on rollback.

## 2026-11-23 · A short month is measured against the pay that came

**Decided:** with pay counted in its own month, once this month's pay is in (≥ half the plan), left to spend uses it. The plan's fit (Rebalance, Summary, the day chart's line) is still judged by the **usual** month (`income_planned`).
**Why:** a partial first pay (€4,125) otherwise showed €6,050 to spend. Judging the plan by that one month made Rebalance say "the plan leaves −€477" and offered to cut budget lines.
**Rules out:** permanent budget changes driven by one short month.

## 2026-11-23 · One spend number

**Decided:** Left to spend leads; free money and budget lines left are its breakdown, folded, and they add up to it.
**Why:** one screen showed left to spend, per day, projected, committed, free money and income base at once.

## 2026-11-23 · Refunds are money back on spending

**Decided:** refunds reduce spending everywhere, including the Ledger totals (shown as "refunded"). They never count as income.
**Why:** the Ledger was the one view that counted them as income (+€244 in October 2026).

## 2026-11-23 · Every release is checked against the raw data

**Decided:** before a release, `regress_raw.py` recomputes every figure from the raw tables with independently written rules, across all months and both salary settings. `ui_regress.mjs` then checks every page.
**Why:** checks of the app against itself missed bugs (a chart bar that didn't match its label; "12 mo" tiles summing 10 months). Run against 2.87.0, the harness fails 46 checks on the bugs fixed in 3.0.0.

## 2026-11-23 · UX checks are part of the regression

**Decided:** the UI regression also measures layout: columns that end far apart, and text cut off outside lists. It fails on Home and on cut summary text, and notes the rest for a full-size review.
**Why:** checks that the app *works* (errors, NaN, numbers) passed while Home had a large empty right column and cut-off payday text, and Optional, Recurring and Investments had columns ending 650–1,600px apart. The visual review had looked at thumbnails.

## 2026-11-23 · Changelog in the add-on

**Decided:** `finance_tracker/CHANGELOG.md`, one entry per release, in user terms, including what to do after updating.
**Why:** Home Assistant shows it on the add-on's Changelog tab and in the update notice.

## 2026-11-25 · Dip plan: the owner's rules, money above the safety net

**Decided:** Investments → Dip plan turns the owner's written crash plan into limit prices: −10% under the 200-day average buys nothing; the 2-year average, the 4-year average and −44% from the high each release a third of a per-fund reserve, top down by price. A gap beside an average sets the limit at its top. "Buy now" is capped at the cash above the emergency fund's target, never the fund itself. A rung within 3% of the high isn't due, and a "bought" mark lasts until the price is back within 3% of its high. It is a view of Investments, not a tab of its own, and the bell and phone notes are `info`. Bought rungs come from the trades (a buy in the running fall at or under the limit, worth at least half a third), never a "mark bought" button: buying happens at the broker. The same ladder also runs for the single stocks at Revolut ("bets") and bitcoin ("crypto", calendar-day windows), each with its own reserve; the cash above the safety net goes funds → bets → crypto. The page recomputes daily, so there is no monthly check.
**Why:** the owner kept falling into "buy the dip" guesses. The plan's own QQQ numbers (602 / 501) are the tops of the 8 Apr 2026 and 12 May 2025 gaps, which the gap rule reproduces. The reserve is savings beyond the safety net by the plan's first question ("a cushion first"). The app shows the levels; the broker moves the money ([visualization, not a money mover]).


## 2026-11-28 · Fixed commitments stay out of the "biggest" lists

**Decided:** "Biggest / Largest expenses" (Year review, Month review, Spending) and "Top merchants" (Spending, the year's merchants) list choices only. Fixed commitments are left out of both and shown as one line of totals under the biggest-expenses list. Each total opens exactly its own rows, through the Ledger's new "fixed commitments only" filter. Fixed commitments are the obligation categories (`ledger.Obligation`: alimony, family support, the mortgage, finance costs) plus anything else paid to a person who is paid one (an ex-partner, the mortgage bank). This is the same rule fun facts, habits and the Ledger's "choices" filter already used. On screen, "obligations" are now called "Fixed commitments". No new category was added: `kids.alimony` stays where budgets and history expect it.
**Why:** €1,000 of alimony every month filled 8 of Year review's 10 biggest expenses, and the ex-partner was the top merchant at twice the next one. The lists are there to spot one-offs, which they were hiding. The amounts aren't hidden; they move to the line under the biggest-expenses list.

## 2026-12-05 · The forecast follows the plan; stress tests and Plan → Cash stay on history

**Decided:** Plan → Forecast and `get_forecast` default to `mode=plan`: each month is projected from the budget lines with their steps, not from this month's plan repeated with averages. Non-fund spending lines are taken at their usage factor (spent ÷ limit over the last six months, kept to 0.6–1.0); fund lines in full. Spending no line covers is its median month. Income tax due comes out in April, and a refund comes in May. A goal paid from a line's fund (`funding_line_id`) is not added on top of the line. The money its fund already holds for it comes out in the goal's month. `mode=history` keeps the old forecast (since 3.12.0 with the plan's known steps; see 2026-12-12). The stress test and the Plan → Cash calendar still use the history forecast for now.
**Why:** a plan written down step by step (alimony from January, ETF from June) showed a different year in the forecast than on the Budget tab. The stress test asks "what if income stops", and the past year's spending is a more honest basis for that than a plan that may be tight. The Plan → Cash calendar needs a daily spending pace, which the history forecast already gives. Revisit both when planned one-offs (F3) put dated spending on the calendar.

## 2026-12-05 · Planned one-offs on a fund don't add to its amount in the forecast

**Decided:** a monthly line's planned one-off raises that month's limit and is forecast at its full amount. A fund line's planned one-off is forecast on its date, and the fund's regular spending in the forecast is its amount less a twelfth of the year's planned one-offs. The spec said "base × weight + planned one-offs" for funds.
**Why:** a fund's amount is what is set aside for its one-offs. Travel at €650 a month plus Novaturas' €1,526 on top counted the trip twice over the year. Taking the twelfth off keeps the year's total at the line's own amount, while the lumps land in their months.

## 2026-12-05 · A planned one-off is matched only when the owner confirms

**Decided:** payments that look like a planned one-off paid are offered, never applied. The line counts, within 45 days and 30%, when the item names a shop or tag. Without one, a single payment within 10 days and 10% counts. A match moves no money; it only links payments.
**Why:** a wrong match changes the line's limit and, for a yearly one-off, next year's amount. On real data, a €106 gift two weeks early was offered as the sister's €100 present.

## 2026-12-05 · A fund's planned one-offs come before the goals it pays

**Decided:** when a fund line has planned one-offs and also pays a linked goal, the planned ones take the fund first: those due in the year ahead come off what the fund holds for its goals, and those due before the goal's date come off what the line adds by then. In the forecast the goal's held money and each planned one-off then come out once each.
**Why:** a trip goal on Travel and its Novaturas balance planned on Travel both counted the same €1,050, so the forecast took the money out twice and both screens called the fund enough.

## 2026-12-05 · Seasonal profiles: scaled weights, one-offs only left out of the suggestion

**Decided:** a line's 12 seasonal weights are scaled to average exactly 1.00 when saved, so a year's total is 12 × the base whatever was typed. The spec's own utilities table adds to 11.99. The suggestion leaves out trips, payments matched to planned one-offs, and single payments of €250 or more above the line's 90th percentile. A one-month override beats the profile. It shares its month with a new base step (both are kept: override is part of `budget_amounts`' key), and funds and yearly lines take none: a one-off on them is a planned one-off. A fund still puts its flat base aside every month, and the profile shapes only the forecast's expected spending. A seasonal line gets no flat amount suggestion.
**Why:** the spec said to leave out every payment above the 90th percentile. On real utilities data that is €70, so it threw away the winter heating bills (€96–177) that are the season: the suggestion came out flat (Feb 1.16). With only €250+ one-offs left out, it suggests Feb 1.76 and Mar 1.84 against summer 0.6, close to the profile worked out by hand. A flat suggestion on a seasonal line would undo its profile.

## 2026-12-06 · A fund's set-aside is cash until it is spent (supersedes the "twelfth" rule and the linked-goal fund item)

**Decided:** in the plan forecast a fund line spends its planned one-offs on their dates plus its usual unplanned month: the median of the last 12 complete months of what it paid, without trip:* spending, payments matched to planned one-offs and fixed-line claims, at most its amount, times its season. Its contribution is not spending. Every goal with a date comes out in its month for its price less what was spent under its tag, less the one-offs still planned under that tag, whether or not it is linked to a line. Seasonal lines take no usage factor. A planned one-off with category finance.taxes in April or May (the declaration) replaces that year's income tax estimate. A goal linked to a monthly, non-fund line is paid by that line's monthly amount and isn't added.
**Why:** on production data, April forecast about €2,600 in cash against €6,600 on the owner's hand-made sheet. Travel's €650 a month counted as spent, adding €1,680 by March. The Italy goal's €2,972 sat on top of its own planned one-offs. Summer's usage factor cut February's heating. The tax was in April twice. With these fixed, April comes to €6,546.

## 2026-12-12 · History mode takes the plan's known steps; a trip's planned one-offs come off its goal everywhere

**Decided:** `mode=history` still takes variable spending (everyday median and the one-off allowance) from the past year. Fixed costs and saving follow the budget lines' steps, applied on top of today's figures: alimony from January, the ETF from June. The mortgage is re-priced at its reset, as in plan mode. Income tax comes out in April in both modes, because the declaration and the payment are due 1 May. A trip goal's planned one-offs (the ones carrying its tag, from this month on, on lines that aren't archived) come off what the goal needs, in one place, `goals.ListAt`. Its own `Remaining` is still to save: price − saved − planned − planned one-offs already paid under the tag. The forecasts' goal item is still to pay: price − spent − planned. History mode dates the one-offs in their own months. The stress test's baseline is history mode, so it moves with this.
**Why:** a review on 11 Dec found history mode flat at €2,362 fixed in every month (missing the €1,067 alimony and the loan step) and adding Italy at €2,972 in March. Plan mode showed €30, because the balance, lessons, ferry and rental were already planned on Travel and Leisure. Next euro said €2,972 still to save. With the steps in, history mode's low on 11 Dec is −€898 in Nov 2027, not €1,745: the June ETF raise doesn't fit real past spending.

## 2026-12-12 · A hand-valued broker account is carried forward by price; market points are estimates

**Decided:** on each sync, a brokerage account with trades whose last real reading is by hand (not a broker or bank feed, not older than 80 days) gets today's value as that reading plus `wealth.GainSince`: the unrealised gain's change since then plus gains realised since, at today's FX on both days. It is written with source "market", like crypto. Market points are never an anchor. `ApplyDelta`, `MoveForEdit` and the stale flag go by the latest non-market reading. A transfer dated before an estimate lands on its own day, on that day's value, and the estimates after it are deleted, so the next sync prices from there.
**Why:** Revolut Stocks sat at the 8 December figure (€6,592) while its shares moved to about €7,130, so net worth and its daily move disagreed with the portfolio. A first version let daily market points swallow back-dated transfers and hide staleness (found in review).

## 2026-12-12 · The forecast range is spread, not level; the forecast keeps score

**Decided:** plan mode's P10/P90 band resamples the last 12 months' misses less their average, over 2,000 seeded futures, so it shows how uneven months are around the line. The line's level stays the backtested half-miss (Unplanned extras). The first sync of each day keeps both modes' month-end cash (6 months), the band and Home's projected left in `forecast_snapshots`, a backed-up table. `get_forecast_accuracy` judges finished months by mode and months ahead.
**Why:** resampling the raw misses put even the 90th percentile below the line within a year, contradicting the line it surrounds. The review asked for a measured trust figure, not a one-off backtest.


## 2026-12-12 · 3.14.0 · One emergency figure; "essential" is the owner's mark

**Decided:** (1) Every view that states the emergency fund — Home, Wealth, the overview's `emergency`, `/insights/fi`, the FI plan, the summary, the decision check and milestones — uses the net fund: cash after what leaves before payday and the wish list's set-asides (`cfo.EmergencyPlan`). The gross cash survives as `all_cash`; the bank-only figure (without the Cash account's notes) is shown beside it. Earmarked fund balances (Travel etc.) are not subtracted yet: an open decision for the owner. (2) Cash flow's essential/discretionary split, and through it the emergency target's monthly essentials, follow `ledger.Tx.Essential`: the owner's must/optional mark wins over the category. Lifestyle drift keeps the category flag so old and new windows compare alike. (3) A month in progress is judged by its projected month-end savings rate (fixed bills still to come, the usual rest of the month), not the month-to-date rate.
**Why:** the 12 Dec audit found five answers for the emergency fund (4.4 months gross, 3.0 net, "done", below the floor, 1.7 months), two answers for December's essentials (€410.37 by category, €543.84 by mark) and an 81.7% savings rate on the 12th, before €2,361.66 of fixed debits.
**Rules out:** a view computing its own emergency months from gross cash; a second definition of "essential".

## 2026-12-15 · 3.15.0 · Home's month card reads from the salary (amends "One spend number")

**Decided:** Home's month card leads with what of this month's salary is **not used yet** (income − fixed − saving − spent, from `plan.FreeMoneyOf`), split into **kept in funds** and **free to spend**. Free to spend is still Left to spend, the same figure as Plan and the Today card. The waterfall behind it (salary → bills & obligations → paid yourself first → spent) is always in view, not folded. "Kept in funds" opens the fund balances held today, carry-over included. When the non-fund spending lines show more left than is free (`plan.Report.LinesLeft`, the sum of what Plan shows each line has left, against left to spend), one note says so and names the reasons: the plan's overage on the salary (`over_income`), fund overdrafts, and the rest as spending no line counts (unbudgeted, not reviewed yet). Lines left is computed in the engine, not the UI. The note never claims an exact sum: refunds and yearly lines also move it.
**Why:** the owner counts the month from the salary: what is left in the bank after bills, saving and spending. €237.84 left to spend on 15 Dec read as too little. It hid €733.75 of the same salary sitting in funds, and the lines still showed €739.78 left because December's plan was €408.91 over the salary (the €440 present, Travel's €650) and Gifts was €93.03 over.
**Rules out:** a second definition of what is free (the card shows the engine's figures, nothing recomputed in the UI); fund money presented as spent; the old striped "committed" bar and separate "Saved & invested" line on Home, which repeated the waterfall's rows.
