# Changelog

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

## 3.21.1 — The same names in the app and the widgets

- **This month widget:** Bills, Saved and Funds are now Fixed, Saving and In funds, as in the app, and spending is orange as on Plan. The day's amount keeps its cents, and the forecast usually ends with how much over or left.
- **Home:** the salary card uses Plan's names too: Fixed, Saving, In funds, Left to spend.
- The widget changes come with Android app 1.2.1.

## 3.21.0 — An assistant can enter your Sodra figures

### AI connections
- **An assistant connected with read and write access can save the 2nd pillar's two figures**: its value on a day and what goes back to Sodra. Saving the value also updates the pension's balance. It can't change any other balance, and read-only connections can't save anything.
- Ask CFO now also asks before changing a trip's dates.
- Reconnect the connector in your AI app if the new tool doesn't show up.

