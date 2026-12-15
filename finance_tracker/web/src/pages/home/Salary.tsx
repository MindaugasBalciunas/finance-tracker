import clsx from 'clsx'
import { useId, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import type { FreeMoney, Overview } from '../../lib/types'
import { usePlan } from '../../lib/hooks'
import { eur, shortDate } from '../../lib/format'
import { Icon } from '../../components/Icon'
import { ErrorBox, Spinner } from '../../components/ui'

type Pulse = Overview['plan']

/** The month read the way the owner counts it: the salary, less the bills
 *  and what was paid to yourself first, less what was spent — what of
 *  the salary is not used yet — and only then how much of that is kept in
 *  funds and how much is free to spend. Left to spend alone (€237.84 on 15
 *  Dec) hid €733.75 of the same salary sitting in funds, so it read as "where
 *  did my money go". Every figure comes from plan.FreeMoneyOf, so
 *
 *	not used yet = income − fixed − saving − spent = in funds + left to spend
 */
export function SalaryWaterfall({ p, f, ym }: { p: Pulse; f: FreeMoney; ym: string }) {
  const [open, setOpen] = useState(false)
  const notUsed = f.free - f.spent
  const left = f.left_to_spend
  const fundLines = f.spent - p.free_spent
  const fixed = p.fixed ?? []
  const due = fixed.filter((x) => x.spent < x.budgeted - 0.005).sort((a, b) => (a.due ?? '9').localeCompare(b.due ?? '9'))
  const fixedSub = due.length === 0 ? <Done>all paid</Done>
    : <>{due.map((x) => `${x.name}${x.due ? ` ${shortDate(x.due)}` : ''}`).join(', ')} still to pay</>
  const savedDone = p.saved_actual >= p.saving_planned - 0.5
  const savingSub = savedDone
    ? <Done>done{p.saved_actual - p.saving_planned >= 1 && <> · {eur(p.saved_actual - p.saving_planned)} more</>}</Done>
    : <>{eur(p.saving_planned - Math.max(p.saved_actual, 0))} still to move</>
  const unreviewed = f.unreviewed > 0.005 ? ` · incl. ${eur(f.unreviewed)} not reviewed yet` : ''
  // Fund money: kept from this salary, or (a fund paying more than this
  // month added) taken from what earlier months kept. Either opens the
  // balances; no row when there are no funds at all.
  const anyFunds = Math.abs(f.in_funds) > 0.005 || (p.free?.in_funds ?? 0) > 0.005
  const listId = useId()
  return (
    <div className="space-y-1 text-sm" data-testid="salary-waterfall">
      <Row sign="" label="Salary" sub={p.income_actual < f.income - 0.5 ? `${eur(p.income_actual)} received so far` : 'received'} v={f.income} />
      <Row sign="−" label="Bills & obligations" sub={fixedSub} v={f.fixed} />
      <Row sign="−" label="Paid yourself first" sub={savingSub} v={f.saving} />
      <Row sign="−" label="Spent" v={f.spent}
        sub={(fundLines > 0.5 ? `${eur(p.free_spent)} day-to-day · ${eur(fundLines)} on fund lines` : 'day-to-day') + unreviewed} />
      <Row sign="=" label="Not used yet" v={notUsed} strong rule />
      {anyFunds && (
        <button type="button" onClick={() => setOpen(!open)} aria-expanded={open} aria-controls={listId} className="-mx-2 flex min-h-10 w-[calc(100%+1rem)] items-center gap-2 rounded-lg px-2 text-left hover:bg-sunken/50">
          <span className="w-3 shrink-0" />
          <span className="min-w-0 flex-1 pl-3">{f.in_funds >= 0 ? 'Kept in funds' : 'From funds saved earlier'}
            <span className="block text-xs text-muted sm:inline sm:pl-1.5">{f.in_funds >= 0 ? 'trips, car and other lumpy costs' : 'a fund paid more than this month added'}</span>
          </span>
          <span className="tnum">{f.in_funds < 0 && '+'}{eur(Math.abs(f.in_funds))}</span>
          <Icon name="chevronD" size={14} className={clsx('shrink-0 text-muted transition', open && 'rotate-180')} />
        </button>
      )}
      {open && <div id={listId}><FundsHeld ym={ym} fromSalary={f.in_funds} /></div>}
      <Row sign="" indent label={left < 0 ? 'Over' : 'Free to spend'} v={Math.abs(left)} strong className={left < 0 ? 'text-bad' : 'text-good'}
        sub={left > 0 && p.days_left > 0 ? `≈ ${eur(p.per_day_left)}/day · ${p.days_left} days left` : undefined} />
      <Coverage p={p} left={left} />
    </div>
  )
}

/** The fund balances held today, carry-over included: the money "kept in
 *  funds" is real money in the bank, and this says where. */
function FundsHeld({ ym, fromSalary }: { ym: string; fromSalary: number }) {
  const { data, isLoading, error } = usePlan(ym)
  if (isLoading) return <div className="py-1 pl-8"><Spinner /></div>
  if (error) return <ErrorBox error={error} />
  const funds = (data?.lines ?? []).filter((l) => l.fund_state && !l.archived && Math.abs(l.fund_state.available) > 0.005)
    .sort((a, b) => b.fund_state!.available - a.fund_state!.available)
  if (funds.length === 0) return <div className="ml-5 border-l border-line pl-3 text-xs text-muted" data-testid="funds-held">No fund holds money today.</div>
  const held = funds.reduce((a, l) => a + Math.max(l.fund_state!.available, 0), 0)
  // Kept from this salary vs earlier months: only when both are positive
  // (a fund that opened the month overdrawn would make the split read wrong).
  const earlier = fromSalary > 0.005 ? held - fromSalary : 0
  return (
    <div className="ml-5 space-y-0.5 border-l border-line pl-3 text-xs" data-testid="funds-held">
      {funds.map((l) => {
        const v = l.fund_state!.available
        return (
          <div key={l.id} className="flex items-baseline gap-2">
            <span className="min-w-0 flex-1 text-ink2">{l.name}</span>
            <span className={clsx('tnum', v < 0 ? 'text-bad' : 'text-ink')}>{v < 0 ? `${eur(-v)} over` : eur(v)}</span>
          </div>
        )
      })}
      <div className="pt-0.5 text-muted">
        {eur(held)} held in funds today{earlier > 0.5 && <>: {eur(fromSalary)} from this salary, {eur(earlier)} saved in earlier months</>}.
      </div>
    </div>
  )
}

/** When the spending lines show more left than is free: the plan promised
 *  more than the salary (a €440 present on top of the Travel set-aside), a
 *  fund paid beyond what it held, or money went on spending no line counts
 *  (unbudgeted, not reviewed yet). Lines left is the engine's (Plan's own
 *  figures); the note shows only when it is above free to spend. */
function Coverage({ p, left }: { p: Pulse; left: number }) {
  const linesLeft = p.lines_left
  if (linesLeft == null || linesLeft <= 0.5 || linesLeft - left <= 0.5) return null
  const over = p.over_income ?? 0
  const overdrawn = p.fund_overdrawn ?? 0
  // The engine's own figure: a yearly line's year-left is not spending.
  const rest = p.unlined ?? 0
  const funds = (p.funds_over ?? []).map((x) => x.name)
  const parts: ReactNode[] = []
  if (over > 0.5) {
    const items = (p.over_items ?? []).slice(0, 2).map((x) => `${x.name} ${eur(x.amount)}`).join(', ')
    parts.push(<span key="over">the plan is <b className="tnum">{eur(over)}</b> more than your salary{items && <> ({items})</>}</span>)
  }
  if (overdrawn > 0.5) parts.push(<span key="fund">{funds.length ? funds.join(', ') : 'a fund'} went <b className="tnum">{eur(overdrawn)}</b> over</span>)
  if (rest > 0.5) parts.push(<span key="rest"><b className="tnum">{eur(rest)}</b> went on spending no line counts</span>)
  const joined = parts.map((x, i) => <span key={i}>{i > 0 && (i === parts.length - 1 ? ', and ' : ', ')}{x}</span>)
  return (
    <Link to="/plan" className="mt-1.5 flex min-h-10 items-start gap-2 rounded-lg bg-warn/10 px-2.5 py-2 text-xs text-ink2 hover:bg-warn/15" data-testid="salary-coverage">
      <Icon name="alert" size={14} className="mt-px shrink-0 text-warn" />
      <span>
        Your spending lines show <b className="tnum">{eur(linesLeft)}</b> left, but only <b className="tnum">{eur(Math.max(left, 0))}</b> of it is free to spend{parts.length > 0 ? <>: {joined}.</> : '.'}
      </span>
    </Link>
  )
}

function Done({ children }: { children: ReactNode }) {
  return <span className="text-good"><Icon name="check" size={12} className="mr-0.5 inline align-[-1px]" />{children}</span>
}

function Row({ sign, label, sub, v, strong, rule, indent, plus, className }: { sign: '' | '−' | '='; label: string; sub?: ReactNode; v: number; strong?: boolean; rule?: boolean; indent?: boolean; plus?: boolean; className?: string }) {
  return (
    <div className={clsx('flex items-baseline gap-2', rule && 'border-t border-line pt-1', strong && 'font-semibold', className)}>
      <span className="w-3 shrink-0 text-muted">{sign}</span>
      <span className={clsx('min-w-0 flex-1', indent && 'pl-3')}>{label}{sub && <span className="block text-xs font-normal text-muted sm:inline sm:pl-1.5">{sub}</span>}</span>
      <span className="tnum">{plus && '+'}{eur(v)}</span>
    </div>
  )
}
