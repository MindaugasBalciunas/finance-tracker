# Changelog

## 3.15.1 — SEB's mortgage payment splits into principal and interest again

### Bank sync → Inbox
- **The principal goes into the mortgage by itself.** SEB sends the monthly payment as two rows that both say only "SEB". Both were read as mortgage interest, and the mortgage balance never moved unless you fixed the principal by hand (October and November). The two rows now split: the one that matches a month's interest is interest, and the other is a principal transfer into the Mortgage, which lowers what you owe. On 17 Dec that is €499.80 principal and €861.86 interest.
- **It keeps working after the rate reset.** From March the payment rises (about €1,416.58). The split still works before you update the payment on the loan.
- A principal payment filed as "Debt" with no account chosen now goes to the loan whose bank it names (SEB → Mortgage). Paying a person back stays as you file it.

### Wealth → Mortgage
- **17 Dec's €499.80 principal is counted.** On restart, the 17 Dec payment is linked to the Mortgage, which goes from €261,630.22 to €261,130.42. Nothing to do.

## 3.15.0 — Home reads the month from your salary

### Home → this month
- **What is left of your salary, the way you count it.** The month card now starts from the salary: bills & obligations, paid yourself first, and spent come off it, leaving what is **not used yet** (€971.59 on 15 Dec). That figure is split into **kept in funds** (€733.75) and **free to spend** (€237.84, the same left to spend as before). Left to spend alone hid the fund money, so it looked like less was left than there is.
- **Where the fund money is.** Tap "Kept in funds" to see each fund's balance today, with how much came from this salary and how much was saved in earlier months.
- **When your lines show more than is free.** If your spending lines show more left than you have free to spend, a note says so in euros and why. For example: lines show €739.78 left, but only €237.84 is free, because the plan is €408.91 over your salary (Travel €650, a €440 present) and Gifts went €93.03 over. Spending that no line counts is named too.
- The striped month bar and the separate "Saved & invested" line are gone. The waterfall shows the same things in order. The month-end outlook and the day-by-day chart stay.

## 3.14.0 — One emergency figure, the plan's overage named, and the month judged at its end

### Emergency fund (Wealth → Independence, Summary, Ask CFO)
- **One figure everywhere.** The FI page, the summary, the decision check and the AI tools said 4.4 months from all the cash there is, while Home and milestones said 3.0 after what leaves before payday. All of them now say the fund after what leaves before payday and the wish list's set-asides (3.0 months on 12 Dec).
- **Without the notes.** The emergency card adds a line for the bank alone, without the notes in the Cash account: €2,543, 0.9 months on 12 Dec.

### Plan → Budget
- **What takes the plan past its income.** "The plan allocates €648.91 more than the income base" now names what weighs most in it: the Travel set-aside €650, Kristina's present €440, Transport €250 and so on.

### Insights → Month review
- **The month in progress is judged at its end.** On the 12th the savings rate read 82% before the fixed bills on the 17th. The bar now shows "so far" and "by month end ≈ 28%", and the headline says "Heading for about 28% of your income kept by month end" instead of "A strong month".

### Cash flow
- **"Essential" follows your own mark.** A payment you marked must or optional counts that way in cash flow too, as on the Free money card (December: €543.84 essential, not €410.37). The emergency fund's monthly essentials follow, so its target moves slightly (€8,503 → €8,509).

## 3.13.3 — Claude shows the app's logo for the connector

### Claude connector (MCP)
- **A public address without https:// works.** The add-on's `public_url` set to `Budget.pzm.lt` made every address the app gives Claude a bare `Budget.pzm.lt/…`, so Claude couldn't load the logo and showed a generic icon. The app now adds `https://` and lower-cases the host itself.

**After updating:** in Claude, remove the Finance Tracker connector and add it again so Claude reads the logo afresh (Claude keeps the icon it saw when the connector was added). To be explicit, you can also set the add-on's `public_url` option to `https://budget.pzm.lt`.

## 3.13.2 — The mortgage pays off in its last month

### Wealth → Mortgage
- **Payoff and schedule months are right.** The schedule counted from this month and labelled each payment a month late: December's payment showed under January, and a loan ending 17 Jul 2052 paid off in "Aug 2052". Each row and the payoff now carry the month the payment is made in, starting from the next due date, and a payment estimated from the end date ends exactly in the contract's last month.
- **The payment field says what belongs there.** "Monthly payment" is your bank's amount; left empty, the app only estimates it from the end date.

**After updating:** in Wealth → Mortgage → edit, put **1361.66** back in Monthly payment. It was emptied when the forecast rate was saved, so the app has been using its own estimate (€1,352.88), and the December split showed €491.68 principal instead of €500.46.

## 3.13.1 — The SEB standing order is seen, the emergency milestone matches Home, and the loan's next payment counts its days

### Home → Cash until payday, payday checklist
- **A one-off transfer no longer hides a standing order.** The €1,400 Swedbank → SEB order on the 16th wasn't recognised because of a €1,000 top-up to SEB on 21 September, so Home asked you to move €1,010 and €340 into SEB that the order was already bringing. It is now on Plan → Recurring as a standing order, SEB needs nothing, and the money is asked for on Swedbank instead, before the 16th.

### Wealth → Milestones
- **The emergency fund milestone is Home's fund.** It said "done, 4.4 months" from all the cash, while Home showed 3.0 months after what leaves before payday. It now uses the same figure, target and months as Home.

### Wealth → Loans
- **The next payment's interest counts the real days.** SEB charges interest on the days since the last payment over 360, and moves a weekend due date to the Monday. The split used a twelfth of the yearly rate, right only for 30-day months: January (17 Dec → Monday 18 Jan, 32 days) would have been about €57 off. It now matches October's and November's debits to within €1. An extra principal payment mid-month or a late bank sync doesn't move the next payment.

**After updating:** update the mortgage split on Plan → Recurring by hand if you want it exact (the two manual items still hold October's €922.71 / €438.95).

## 3.13.0 — Revolut Stocks follows prices, the forecast has a range, and it keeps score

### Wealth → net worth
- **A broker account you value by hand follows its shares.** Revolut Stocks was €6,592 from your 8 December reading while its shares were worth about €7,130. Each sync now moves it by what its positions gained or lost since your last reading (buys and sales since then included, in euros), so net worth and its daily move follow the market. Your reading stays the starting point: type a new one and it counts from there. A transfer in or out, even one dated a few days back, still moves it. IBKR, which reports its own value, is left alone, and a reading over 80 days old is no longer carried forward. The "not updated" note still goes by your last real reading.

### Plan → Forecast
- **A range around the line.** Plan mode shades where month-end cash lands in 8 futures out of 10 if the months ahead spread like the past year's around the plan. The heading says how low 1 in 10 goes: on today's data about −€670 by October 2027, with the line at €4,100.
- **The forecast keeps score.** Every day, the first sync keeps what the forecast says. Once a month is over, Ask CFO and connected apps can see how far off it was (`get_forecast_accuracy`): by mode and by how many months ahead, on average and either way, plus how often the real month-end landed inside the range, and how Home's "projected left" compared with what the month really left. It starts empty and fills from today.

**After updating:** nothing to do. The app keeps the forecasts in a new table that backups include.

## 3.12.0 — A trip's planned costs come off its goal everywhere, and history mode knows the plan's steps

### Plan → Wish list, next euro
- **A trip goal is what its planned one-offs don't cover.** The Italy trip's balance, lessons, ferry and rental are planned on Travel and Leisure under its tag, so its lines pay them. The wish list and next euro said €2,972 still to save; they now say €30, the same as the forecast. The card shows "€2,942 of it is planned one-offs on its lines". Paying one of them later doesn't put it back on the goal. One-offs from earlier months that were never matched, and ones on archived lines, don't count.

### Plan → Forecast → History
- **History mode follows the plan's known steps.** It still takes everyday and one-off spending from the past year. Fixed costs and saving now step like the budget: alimony €1,067 from January, the loan from March (re-priced at the reset, as in plan mode), the ETF at €1,540 from June. Before, it kept €2,362 of fixed costs every month.
- **A trip leaves in the months it is planned.** The Italy trip comes out in January (€1,822), February (€650) and March (€470 + €30), not as €2,972 in March.
- **Income tax in April,** like the plan: the declaration and payment are due 1 May.
- With past spending and the June ETF raise, history mode's lowest point is now about −€800 in November 2027 (it showed €1,745). The stress test starts from history mode, so its months move too.

## 3.11.2 — IBKR connects again

### Settings → Banks → Interactive Brokers
- **IBKR's wider sign-in is accepted.** Since December IBKR grants `mcp.write` and `mcp.orders.stage` along with read access, whatever the app asks for, so every reconnect was refused ("it granted mcp.orders.stage, mcp.write"). The app now keeps whatever sign-in IBKR grants, order permissions included, and shows the granted permissions. What it does with it is unchanged: it calls IBKR's read tools only and refuses any other tool, so it never places, stages or changes anything.

**After updating:** connect IBKR again (Settings → Banks), from the app's own address rather than inside Home Assistant.

## 3.11.1 — The IBKR error says what IBKR granted

### Settings → Banks → Interactive Brokers
- **A refused sign-in names the permission.** The app accepts read-only access to IBKR and nothing more. On 11 Dec a reconnect was refused with only "IBKR granted more than read-only access", with no way to tell whether a trading permission was ticked on IBKR's page or IBKR had started sending something extra. The message now names what IBKR granted besides read access (for example "it granted mcp.orders.submit besides mcp.read"), and it stays on the connection as its last error. Anything beyond read-only is still refused and revoked.

**After updating:** connect IBKR again. If the message names a trading permission, untick it on IBKR's consent page. If it names something else, send it over.

## 3.11.0 — The forecast counts what real months bring, and the ETF on its day

### Plan → Cash, Home → emergency fund
- **Saving lines leave cash on their day.** The ETF's €1,000 to IBKR is never on the recurring list (its amounts vary: €1,000, €2,000, €3,100), so the daily calendar didn't take it off. It now goes on its usual day (about the 3rd), this month only if it hasn't gone yet. On 11 Dec the calendar's low on 9 Jan was €8,538, above the €8,503 emergency target. It is now €7,580, below it, and the emergency fund's **spare** is €133, not €1,149: the rest is going to IBKR before payday. A line that already has a standing order (Artea) stays on that order. Money taken back out of a fund account doesn't count as the month's transfer.

### Home → Left to spend
- **Says when only the fund set-asides fall short.** "Heading for €1,102 over" read as overspending. December's spending fits the month: before the €1,290 of fund set-asides it ends about €188 up. Home now says "€352 left. Spending fits the month, but at this pace €1,102 of the fund set-asides won't happen." When the spending itself overruns the month, it still says "heading for … over".

### Plan → Forecast
- **Unplanned extras.** The forecast projects only what the lines say, and real months bring trips, repairs and dinners that no line planned. Backtested from six month-ends (May–Oct 2026), the plan came out about €713 a month short. A new line, **Unplanned extras**, adds half of what real months ran over the plan on average in the last 12 months. That is €446 a month today, and each month shows where it comes from. In the backtest it brought the six-month total miss from €3,020 to €659 and the next month's miss from €808 to €670. Income tax and yearly bills the forecast already dates aren't counted again. With it, cash stays under the emergency target from December, and the lowest point is about €4,080 in October 2027 (it showed €6,545 in April).

## 3.10.0 — A transfer to your own fund account counts as invested

### Bank sync
- **A move matched by IBAN is filed by the account it reaches.** If an account in Wealth has its IBAN set, a transfer to or from it was always filed as a plain move between your own accounts. Now money into a broker or crypto account is *invested*, into a pension account is *pension*, into a loan is *debt* (principal is saving), and money back out of a broker or pension counts against investing. Savings and checking stay a plain move. The same transfer reads the same whichever of the two accounts' bank feeds it comes from.

**After updating:** in Wealth, open **Swedbank savings** and add its IBAN, and **Swedbank Robur funds** too if your Swedbank investment account pays for the funds. From the next sync, moves to and from them fill in both accounts by themselves.

## 3.9.1 — The forecast matches your plan: April ≈ €6,550, not €2,600

Six bugs found on real data after 3.9.0, fixed:

### Plan → Forecast
- **A fund's money is spent when it is spent.** Travel's €650 a month used to count as gone every month, although it only spends on its planned dates (Novaturas in January, the rental in March). A fund now spends its planned one-offs and its usual unplanned month (the median of the last 12, without trips). What it puts aside stays in your cash until then.
- **A trip planned as one-offs isn't counted twice.** Italy skiing's balance, lessons, ferry and rental are planned on Travel and Leisure under its tag. The goal now comes out only for what they don't cover (€30, not €2,972).
- **Seasonal lines skip the usage factor.** Summer's 0.60 had cut February's heating to €243. It is now €405 (€230 × 1.76).
- **A planned income tax payment replaces the estimate.** A one-off with category finance.taxes in April or May stands for the year's income tax, so April no longer has €1,412 twice. A property tax planned at another time leaves the estimate in.
- A goal linked to a monthly (non-fund) line is still paid by that line's monthly amount and isn't added on top. A fund that starts later spends its usual month from its start.

### Plan → Budget
- **Changing a month to the same amount as the latest step is saved.** Dating €680 → €250 in December was dropped because April's step was also €250. Setting a month to what it already has no longer touches the latest step either.
- **No season from a few payments.** "Suggest from the past" now says when the spending is too sparse to read a season (under 8 months with spending, or many empty months) and leaves the months as they are. Gifts got January ×0 and December ×3.72 from four gifts; turn its season off and plan the gifts as one-offs.

## 3.9.0 — A budget line can follow the seasons

### Plan → Budget → Edit line
- **Changes with the season.** Give a monthly line 12 weights, January first, and its amount follows the month every year. Utilities at €208 is about €420 in February and €96 in summer, and the year stays 12 × €208. The weights are scaled to average 1.00 when you save, and each month shows the euros it gets.
- **Suggest from the past.** Reads the line's last 24 months: each calendar month's median against the year's, without trips, planned one-offs and one-offs of €250 or more. With fewer than 18 months, the suggestion is pulled toward even. On your utilities it suggests about 1.8 for February–March and 0.6 for summer. Nothing changes until you save.
- **Only this month.** On a monthly line, a new amount can be for the current month only. It beats the season, and next month is back to the line's usual amount. Use it for an exception a planned one-off doesn't fit. Funds and yearly lines take planned one-offs instead.
- A fund with a season still puts the same amount aside every month. The season shapes what the forecast expects it to spend.
- The line shows where the month's amount comes from, e.g. "season × 1.76" or "this month only".

### Plan → Forecast
- Seasonal lines follow their months, e.g. "Utilities · line × 1.76 season".

### Ask CFO and MCP
- `save_budget` takes `season` (or `no_season`) and `override`. The new `suggest_season` reads a line's profile.

### After updating
- Going back to an older version keeps working, but it reads a "this month only" amount as lasting from that month on.
- Utilities has hand-made steps (€420 from February, €150 from April, €120 from May, €400 from November). Set it back to one amount for all months (about €208), then turn on "Changes with the season" and use the suggestion. Otherwise the steps and the season multiply.

## 3.8.0 — Plan one-off expenses on the line that pays them

### Plan → Budget
- **Planned one-offs.** Plan a present, the car service or a trip's balance on the budget line that pays it, with its date and amount. Dating at €250 plus Kristina's €430 Christmas present has a €680 December limit, and January is back at €250. You no longer change the line for one month and change it back.
- **On a fund it is spent from the fund.** The line then says what it must add a month to have enough by the date: "€1,526 planned by Jan — needs €476/month".
- **"Paid?"** When a payment looks like a planned one-off paid (same line, within 45 days and 30%, and the shop or a tag agrees), it waits on the card for a tap. A planned one-off with no shop or tag needs a payment within 10 days and 10%. Nothing is matched without you.
- **Every year:** a yearly one-off comes back next year at what it really cost. The €525 service that cost €769 is planned at €769 next October.
- **Skip it this time** puts the line back to its usual amount.

### Plan → Forecast and Cash
- The forecast takes each planned one-off in its month. A fund's one-offs come out on their dates, and the fund's regular spending is lowered so the year's total stays the line's.
- Plan → Cash puts planned one-offs of €250 or more on their dates.

### Insights → Month review
- **Planned one-offs** for the month: what each was planned at, what it really cost, and the total over or under plan.

### After updating
- Move this year's hand-made steps into planned one-offs, then set the lines back to their usual amounts: Dating €680 in December and €400 in March, Gifts €130 in December. Otherwise the step and the planned one-off count twice.

## 3.7.0 — The forecast follows your plan; a trip can be paid from its budget line

### Plan → Forecast
- **The year ahead comes from your budget lines.** Each month uses the lines' own steps: alimony at €1,067 from January, food at €420, the ETF at €1,340 from June. It used to repeat this month's plan all year and guess spending from the past year's averages, so it showed a different year from the plan you had written.
- **Spending lines count what they usually use.** A line that has used 60% of its limit over the last six months is forecast at 60%. Lines that are funds count in full. Spending no line covers counts at its median month.
- **Tap a month to see where each amount comes from**, e.g. "Alimony · step from 2027-01" or "Utilities · line × 0.60 usage".
- **Income tax comes out in April**, before the 1 May deadline.
- **Plan against the past year:** each spending line's plan beside what the last 12 months really took. Leisure & shopping, planned at €180, has averaged €527.
- "From the past year" switches back to the old forecast from averages.

### Wealth → Loans
- **Base % expected at the reset.** Enter the rate you expect at the next reset (today's 6M EURIBOR), and the forecast re-prices the payment from the month after it: €1,361.66 → €1,416.58 at 3.07% + 1.30%. If you put your own step on the loan line from that month, your step wins.

### Plan → Goals
- **Paid from a budget line.** A goal can be paid from a spending line's fund ("Paid from: Travel"). Its progress then counts the fund and what you spent under its trip tag: €3,352 − €380 spent − €1,050 in Travel = €1,922 to go. It is judged against what the line adds by its date, takes nothing from the month's left over, and the forecast no longer adds the €2,972 on top of the line in March.
- Ask CFO and the MCP tools can read the forecast by mode and link a goal to a line.

### Security
- The web app's router is updated to 7.18.7, which fixes two reported React Router issues. Neither could be exploited in this app, which has no server-side rendering, but `npm audit` is clean again.

## 3.6.2 — Claude shows the app's logo for the Finance Tracker connector

### Connecting an AI app
- **The connector has the app's logo.** Claude showed your domain host's logo (iv.lt) for the connector, because the app had no `/favicon.ico` and the icon was looked up on the parent domain. The app now serves its logo there, and also sends it with the MCP server's details and its sign-in metadata. Remove and re-add the connector in Claude if the old icon stays.
## 3.6.0 — A progress bar shows while your banks are syncing

### Every page
- **You can see a sync running.** While banks, IBKR or crypto sync, a thin bar moves across the top of the screen, and a small "Syncing your accounts…" note shows under the header on a phone (bottom right on a computer). The note goes away when the sync is done. This includes the automatic sync when you open the app, which used to run without any sign.
- **One sync at a time.** While a sync runs, the Sync buttons on Home, the "+" menu, Ledger → Bank inbox and Investments → IBKR show a spinner and wait, so a second tap no longer starts a second sync. An IBKR-only sync doesn't hold up the bank inbox's buttons.

## 3.5.0 — The dip chart zooms to 3M, 6M, 1Y or 3Y; short periods show which months each employer paid

### Wealth → Investments → Dip plan
- **3M · 6M · 1Y · 3Y on the price chart.** Three years at one price a week made today's dip hard to see. The chart now opens on 1Y, and its prices are daily for the last year.
- In 3M–1Y the scale fits the price and its 200-day average, so a fall like November's is clear. Rungs within 5% of the price stay on the chart; deeper ones and the lower averages run off the bottom, and 3Y shows everything. Your buys sit on the day you bought.
- The app remembers the range you picked.

### Insights → Fun facts
- **Who paid you the most:** over two years or less it shows a dot for each month an employer paid, e.g. Nexos.ai Aug–Oct, Vialet Nov. Longer periods keep the year blocks.
- Long shop names in the ranked cards are shortened with "…" again; tap a row for the full list.

## 3.4.0 — Biggest expenses show your one-offs; alimony and the mortgage are totalled under them

### Insights → Review (Month and Year) and Spending
- **Biggest expenses list what you chose to spend.** Alimony used to take 8 of the year's 10 places, and mortgage interest another. Now the list shows the one-offs, such as the €1,113.50 family-reunion dinner or the €920 trip.
- **A "Fixed commitments, not listed" line sits under the list:** e.g. "Mortgage interest €8,694 · Alimony €7,000 · Divorce €717 · other €168". Tap a total to open exactly those payments in the Ledger.
- **Top merchants on Spending** no longer start with the people you pay commitments to, such as an ex-partner or the mortgage bank.
- Fixed commitments are the same ones fun facts and habits already left out: alimony, family support, the mortgage, finance costs, and anything else paid to those people. Categories and totals are unchanged.

### Everywhere
- "Obligations" are now called **Fixed commitments** (Plan, Home, Summary, Forecast, FI, Ledger filters).
- New Ledger filter: **fixed commitments only**.

## 3.3.1 — Your buys show on Bets; the dip plan shows your monthly investing

### Wealth → Investments → Dip plan
- "What to do now" shows the monthly amount that goes on whatever the market does: "Every month, whatever happens: €1,000". It comes from Investments' **Invested each month**. When that is empty, it uses what you usually move into your brokers: the median of the last three complete months, counting only new money. Moves between brokers don't count.
- **Bets showed none of your buys** until its stock list was saved: no dots on the chart, and a rung you had bought still said "buy". Your trades now count from the first visit.
- **Your buys are easier to see:** a larger solid dot ringed in the price colour. Hovering that week shows what you bought, e.g. "You bought 19 Feb · 97 × US$6.000".
- Dollar prices on the chart's axis no longer get cut off.

## 3.3.0 — Dip plans: when to buy and how much, for ETFs, bets and BTC

### Wealth → Investments → Dip plan (new)
- **Your written crash plan for VWCE, VALL, SPYL, SXRV and BCFP.** It sits next to Positions under Investments. Each fund gets a ladder of limit prices from 10 years of daily prices, recomputed every day:
  - **−10% under the 200-day average:** nothing extra; such dips usually mend.
  - **2-year average:** first third of the fund's reserve.
  - **4-year average:** second third.
  - **−44% from the high:** last third.
  The thirds go top down by price.
- When an **unfilled gap** (a range the price jumped over and never came back to) sits by an average, the limit goes to the gap's top. On QQQ that gives 602 and 501, the plan's own numbers.
- **What to do now** answers first:
  - "Buy €1,000 now" when a rung is reached, with shares at today's price.
  - Otherwise "Nothing extra to buy" and your **limit orders to keep**: one line per fund, as shares × price = total, coloured green (buy now), amber (within 5%) or plain.
  - **Copy all** puts the orders on the clipboard.
- **Bought from your trades, nothing to tick.** A buy of the fund in the current fall, at or under a rung's limit and worth at least half its third, counts as that rung bought. The plan stops asking until the next fall. Trades arrive by the IBKR sync or when you add them.
- **The reserve is savings above your safety net.** The card shows the cash above the emergency fund's target and caps "Buy now" at it. Its link opens the emergency fund card.
- **The chart comes first and is bigger:** three years, full width at the top, with the averages, the rungs as dashed lines in their average's colour, and **dots for your own buys**.
- VALL, SPYL and BCFP are too young for a 4-year average, so they borrow VWCE's, SXR8's and SXRV's history (same index), scaled to their own price. Prices in dollars are converted, so share counts are right.
- **Plan broken** shows if a fund stays under its 4-year average for over half a year: hold the reserve and rewrite the plan.

### Investments → Bets and → BTC (new)
- **Bets** puts your single stocks at Revolut on the same ladder: ABIVAX, Intuit, Oklo and Vanda to start, each with its own reserve. A note says the rules were written for index funds.
- **BTC** puts bitcoin (BTC-EUR) on it too. Its 2- and 4-year averages count calendar days, since bitcoin trades every day.
- The cash above the safety net goes to the funds first, then the bets, then BTC.

### Home and phone
- The **Investments** row shows the total gain on what you hold (value against what you paid, e.g. "total −€2,676 (−10.0%)") under today's move.
- When a rung is reached and not bought, the bell shows it as a note with the amount and how much free cash covers it.
- The phone gets one notification per rung and fall, without amounts.

### After updating
- Set each plan's reserve under **Funds & reserve**, **Stocks & reserve** and **Coins & reserve** (they start at €0).
- Ask CFO and connected AI apps read the plans with **get_dip_plan** (plan = funds, bets or crypto).

## 3.2.0 — Mortgage principal back to 2022, habits to keep or cut

### Your data (runs once when the add-on restarts)
- **Mortgage principal back to the start (Sep 2022).** Until April 2026 each mortgage payment, mostly paid to Evelina before the divorce, was one "house payment" expense, so the principal counted as spending instead of wealth built. Each of those 44 payments now keeps its interest and gets a linked split part for the principal, from the loan's monthly balance: €18,925 over Sep 2022 – Apr 2026. Net worth and every balance stay the same. Invested and loan principal go up, spending goes down by the same amount (Insights → Summary's "Invested · 12 mo" rises by about €2,000).
- 13 Jan 2023's €1,170 "Lizingas" payment is now January's mortgage payment, split the same way.
- A payment you edited since is left alone. Restoring an older backup applies the same split.

### Insights
- **Review** opens on the current month. Links to a finished month's review still open that month.
- **Optional spending:** "Worth it or a leak?" is now **Your regular optional spending**: only places and categories you paid in 6 or more of the last 12 months, each with what it costs a month and **Keep** / **Cut back**. One-off shops (bigbox, DIY stores) and guessed "looks like a leak" labels are gone. Earlier "Worth it" and "Cut" choices carry over as Keep and Cut back.

## 3.1.0 — Home shows what came in and where it went

### Home
- **New since you last looked:** the last card lists every row added since you last tapped **Mark seen** (bank syncs and your own entries), so notes, splits and must/optional can be done from Home. With nothing new it shows the last six rows, as before. The first visit after updating starts the clock, so the list begins empty.
- **This month so far, with investing** is on Home too (the same chart as Insights → Spending): spending plus investing day by day against last month and a typical month, with what was spent and invested so far. On desktop it sits under the month card, and cash until payday moves to the left column.
- **Investments** has its own row in the net-worth panel, with today's move, one tap from the Investments page.
- **This month's card** adds:
  - **Saved & invested** against the plan, e.g. "€2,727 · plan €1,200 · €1,527 more".
  - The budget lines that are over, named in one line.
- **Needs you:**
  - Lists the emergency fund when it is under its target.
  - Leaves suggested top-ups to the payday card. Moving money happens in your bank; the app shows where it stands.
- "Budgets differ from your last 12 months" shows only in the first week of the month.
- "pending" on bank rows is grey instead of orange, here and in the Ledger.

### Notifications
- Suggested top-ups and "Pay yourself first" are notes, never amber.

## 3.0.1 — The month chart is back on Home

- Home's "Left to spend" card shows the month day by day again: spending so far against the plan's pace, where this rhythm ends up, and bills due or paid. 3.0.0 had left it only on Plan.
- In a short-pay month the card's headline explains the short pay, so the note under the chart shows only on Plan's full-width chart, not three times on Home.

## 3.0.0 — New layout, salary in the month it arrives

A major version: pages are reorganised by what they're for, and every figure is now checked against the raw data before release. Your data isn't migrated. Going back to 2.87.0 works; there, a salary rule's "month it arrives" choice is ignored, so pay counts for the month before again.

### After updating
- **Choose how salary counts:** Plan → Income & salary → Salary timing. For a payday around the 5th–10th, pick **Month it arrives** on the rule from 1 Nov 2026 (payday by the 10th). Nothing changes until you choose.
- If you switch, October 2026 will read low (one pay instead of two) and is marked as the job-change month. November is measured against the €4,125 that actually came in.

### Finding things
- The phone menu lists every page by section, and the desktop sidebar lists the open section's pages, so every page is one tap from the menu.
- Views that share a tab show as a second row of tabs, in the same small control as Ledger → Bank inbox (To review · Added · Dismissed):
  - Spending → Categories · Merchants · Optional
  - Habits → Trends · Drift
  - Goals → Wish list · Trips
  - Review → Month · Year · Cash flow
- Old links, notifications and bookmarks still open the right page.

### Home
- Home is a one-page review, read top to bottom:
  - **net worth**: the same full-size panel and chart as before
  - **Today**: one sentence on where you stand (cash risk first, then the month), then **Needs you**, the actions due (top-ups, inbox, budgets), each one tap away
  - **this month**: left to spend; in a short-pay month it says the pay was short, not that you overspent
  - **cash until payday**
  - the last 6 transactions, with Add and Scan
- The payday strip leads with cash risk (e.g. "under your €9,020 floor from 17 Dec"), then the next top-up with a Record button. The full plan is on Plan → Cash.
- Tap Investments (or any group) in the net-worth bar to open it directly.
- The savings rate, emergency fund, independence and invested tiles moved to Insights → Summary.

### Plan
- New **Cash** tab: everything until payday (top-ups, buffers, low points) and the next 60 days day by day, which used to be under Forecast.
- **Budget** leads with one number, left to spend:
  - Free money is one line that opens its breakdown.
  - This month shows only the spending lines that need a look ("Show 9 on track" for the rest).
- A past month links to its Month review, and Month review links back to the plan for that month.
- **Goals** holds the wish list and trips. **Income & salary** holds the income base and salary timing, side by side on wide screens.

### Insights
- 5 tabs instead of 9: Summary · Review · Spending · Habits · Fun facts.
- Spending shows the same month cards for **Last month** as for **This month**: the month day by day, with investing, and where the month's income went.
- "Plan ended over" appears once on Summary, as a line pointing to Plan.

### Wealth
- **Property & loans** shows the house, the car and the mortgage on one page.
- **Independence** now includes the emergency fund card and its inputs (birth year, target age, withdrawal rate, emergency months), moved from Plan.
- Stress test keeps its own tab.

### Salary month
- A salary rule can now count pay **in the month it arrives** and still know your payday, so Cash until payday keeps working.
- With that setting, once this month's pay is in, left to spend uses the pay that came, not the planned salary.

### Fixes (from a full QA against the raw data, see docs/qa-3.0.0.md)
- The Ledger's Income total no longer includes refunds. They show as "refunded" under spending, so the Ledger agrees with Cash flow, Review and Plan (October had read €244 more income there).
- Cash until payday plans your usual day's spending when the month is already over budget, instead of €0, so top-ups are big enough.
- Forecast no longer expects pay this month that has already arrived. The month-end and the "under your floor" month now agree with the 60-day calendar.
- Rebalance and Summary judge the plan by its usual month, not by a short one-off pay. A short month no longer offers to cut a budget line.
- The month day by day chart, in a short-pay month, draws the **usual** plan, so it shows whether your spending is on track. A note gives the sum: "€453 left at usual pay − €1,925 short pay = €1,472 over". Its bar and label always agree. (It had drawn a €995 bar labelled "€1,472 over", and "on plan by now €0".)
- "Under your floor" says **today** when cash is already under it.
- Review → Cash flow's "12 mo" tiles always use the last 12 complete months. On "This year" they had summed 10 months and divided by 12.
- The emergency fund rounds down while short: no more "3.0 of 3 months" with €148 short.
- The invested tiles say they are net of money taken out.
- Top-up notifications open Plan → Cash.
- Fun facts → Who paid you the most always lists your current employer. Vialet's first, partial pay ranked 7th and was cut off.
- Two dates ("idle for half a year" on Accounts, chart periods) were worked out in UTC, which is a day off after midnight. They now use your local day.

### Layout
- Desktop columns end together: Home (review column on the right), Optional, Recurring (transfers beside the subscription review) and Investments (closed positions under trades). Before, one column often ended far above the other, leaving large empty areas.
- Summary tiles, Home's "Needs you", the payday card and Wealth's "What moved" rows wrap instead of cutting text off.

### Behind the scenes
- A design system (docs/design-system.md) and a decision log (docs/decisions.md). A test fails when code breaks the core rules: theme colours only, local dates, typed data, the shared header and sub-tab control, and every menu page existing.
- A raw-data regression of about 1,700 checks across all months, under both salary settings, plus a UI regression of every page on phone and desktop in light and dark. Run against 2.87.0, it fails 46 checks on the bugs fixed here.

## 2.87.0
- Spending shows where this month's income went, by account.

## 2.86.1
- Every bank inbox row can be dismissed.

## 2.86.0
- Spending shows this month so far, with investing too.

## 2.85.0
- Revolut and the mortgage follow bank transfers by themselves.

## 2.84.1
- Insights → Optional figures agree with each other and with the Ledger.

## 2.84.0
- A transfer between two of your banks is one transaction.

## 2.83.0
- Mark each payment Must or Optional, by swipe or in the form.
