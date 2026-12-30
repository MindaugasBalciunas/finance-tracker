# Changelog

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

## 3.23.1 — The web password is stored as a hash

**After updating:** choose a new web password in the add-on's settings (Configuration → Web password), save and restart. The old one was kept as plain text in Home Assistant's settings and in its earlier backups. Every device is signed out once; your fingerprint and PIN stay as they are.

### Sign-in
- **Home Assistant no longer keeps your web password.** The app turns what you type into a hash (Argon2id) when it starts and puts a marker, "saved-as-hash:…", in its place. Neither the settings page nor new backups hold the password any more.
- To change it, type a new one over the marker, save and restart. That signs out every device. Emptying the field still turns the web password off.
- **Guessing is slowed down** to about one try every six seconds after the first ten. Your fingerprint and open sessions don't wait for that.
- If the stored hash is ever lost, the site stays closed to passwords until you set a new one. Your fingerprint still opens it.
- The settings page now hides the password and the AI keys.

## 3.22.0 — Percentages on the month widget, one set of colours, and closing old months

### Widgets (Android app 1.2.2)
- **This month** shows each part's share of your income next to its amount. Where there is room it also shows what you average a day, and the three budget lines closest to their limit. Small sizes show the shares alone.
- Spending charts are orange and saving charts green on every widget. Budget bars stay blue until they near their limit.

### Same names and colours on every page
- **Fixed is amber, saving green, spending orange, money in funds a faded green and income blue** on Home, Plan, Insights and Wealth. Insights now also says Fixed where it said bills or obligations.
- Plan's "Actual so far" bars use the same colours, and still turn green when done, amber when ahead of the month and red when over.
- Last month's spending is a fainter orange, and what your investments are worth is violet.
- Plan and Home use the same words when the fund set-asides won't all happen.

### AI connections
- **Ask CFO, or an assistant connected with read and write access, can close finished months, several at once**, instead of you opening each one in Insights → Review. It tells you which steps were still open. Closing only marks the month; no payment, balance or budget changes, and "Read the review" and "Rebalance the plan" stay yours to tick.
- The month in progress can't be closed.
- Reconnect the connector in your AI app if the new tools don't show up.

