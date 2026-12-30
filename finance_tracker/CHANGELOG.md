# Changelog

## 3.26.0 — Figures that agree with each other

**After updating:** nothing to set. Investment costs switch to each purchase day's exchange rate within a few minutes, once the past rates are read. Several figures change because they were wrong before, most of all the emergency fund and the independence date.

### Cash until payday and the emergency fund
- **Planned one-offs due before payday now count.** A trip's balance was in the calendar on the same page, but not in the suggested top-ups or the emergency fund. What the trip's fund already holds isn't held back twice.
- **Months of emergency fund are rounded down everywhere.** Two pages could show a different tenth.

### Investments
- **What you paid is in the euros of the day you paid it.** Purchases in dollars were converted at today's rate, which hid what the currency did to you. This changes cost, unrealised and realised gain, the chart, yearly returns, the money rule on the size of one stock, and the tax estimate.
- **A holding's gain is in euros**, with the gain by share price under it.

### Independence and goals
- **Mortgage principal no longer counts as money invested toward independence.** It goes into the house. The date and the liquid milestones move later.
- **Wish list:** a trip's planned one-offs were taken off its fund twice, so a covered trip could read as short.

### Forecast and stress test
- **The current month takes only the remaining days' share of each budget**, not all that is left of it.
- **The stress test says when the plan runs out of cash with no crisis at all.**

### Smaller fixes
- Summary no longer flags a budget because of a one-off planned this month.
- Recurring shows the new amount when a budget line changes it from next month.
- A car's untagged costs are a line of their own, and every link opens the figure it stands beside.
- Month review says its comparison is with the six months before.
- Fun facts: the salary is no longer a first partial pay, and pay that comes early isn't next year's.
- Trips no longer offers "Trip's over" for one still ahead.
- The rate reset counts whole days, Taxes names the month the forecast uses, and Merchant logos fits a phone.

## 3.25.1 — Investment returns and sync work again, security updates

- **Investments:** the portfolio's return and its history showed an error whenever you held anything in dollars, since 3.19.0. Both work again.
- **Sync** stopped with an error at its last steps for the same reason: updating the value of stocks at a broker without a live connection, and noting the day's forecast. It now finishes.
- **System packages in the add-on** now get their latest security fixes with every release. This one brings fixes for three of them (busybox, musl and zlib).
- **The libraries behind AI app access, bank sign-in and passwords** are updated to current versions. Nothing changes in how you use the app.

## 3.25.0 — What a usual month costs, per category

### Insights → Trends
- **New card under the chart:** the average and median month, the highest and the lowest, for all spending or the category you pick (Food breakdown, for example). Tap the highest or lowest month for its payments.
- **When one month pulls the average up**, it also shows the average without that month.
- **This month so far**, against the median month.
- **Each subcategory's** average, median and share. Tap one for its payments.
- Only complete months count, so a month that has just begun doesn't lower the figures.

## 3.24.1 — Salary that comes early counts for the right month

**After updating:** nothing to set. With "Month it arrives" chosen in Plan → Settings → Salary timing, pay that lands up to two weeks before the next payday now counts in that payday's month.

### Emergency fund and cash
- **Fixed: a hugely negative emergency fund and a false "savings fall short" warning** after pay arrived in the last days of a month. What was left of that month was taken as daily spending for every day until the next payday.
- **Cash until payday now plans your usual day**, and never more than that.
- When payday is more than a month away, fixed costs are taken off for each month until then, at that month's amount. Bills of €250 or more come on top of the usual day.

### Months, plan and forecasts
- **January's pay that comes at the end of December is January's income** on Home, Cash flow, Plan, the month review and in the Ledger's month totals. December no longer shows two salaries, nor January none. Income tax still goes by the day it was paid.
- **Forecasts and the cash calendar no longer pay the same salary again** in January, and the next payday brings one salary, not two.

## 3.24.0 — One clear warning before cash runs short

### Home, the bell and Plan → Cash
- **All three now say the same sentence:** how much you would be short, on which day, when cash is back above the line, and whether another dip follows.
- **Red only when cash would really run out.** Dipping under your emergency floor is a quiet note on the payday card and in the bell.
- **The calendar looks 90 days ahead** instead of 60, so the low point before the salary after next shows too.

### The calendar's figures
- **Fixed costs and savings follow the steps in your budget.** A line that goes up from January is taken off at the new amount from January; the calendar used to repeat the last payment.
- **Every planned one-off counts.** Those under €250 used to be left out.
- **A one-off with only a month is taken off on the 1st**, not the 15th, because it could be paid any day. Give it a date to place it exactly.
- **What a line has already paid this month isn't taken off again** while another payment on the same line is still open.
- **Small bills on a fixed line no longer lower the everyday figure**, which made cash look higher than it would be.
- A bill on the 31st now falls on February's last day instead of skipping to March.

