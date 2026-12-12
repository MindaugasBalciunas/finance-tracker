import { useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { Bar, BarChart, CartesianGrid, Cell, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../../lib/api'
import { catColor, useCats } from '../../lib/categories'
import { addMonths, eur, eurc, eurk, monthLabel, pct, thisMonth } from '../../lib/format'
import type { Flow, MonthReview as MonthReviewData, Tx } from '../../lib/types'
import { Card, CountUp, Delta, hue, Loading, Meter, Segmented, Stat } from '../../components/ui'
import { axisProps, gridProps, Legend, TooltipBox } from '../../components/charts'
import { TxRow, useTxEditor } from '../../components/TxEditor'
import { Icon } from '../../components/Icon'
import { CommitmentsLine } from '../../components/CommitmentsLine'
import { monthEnd } from '../../lib/links'
import { Review } from './YearReview'
import { CashFlow } from './CashFlow'

// ── month review ──

/** Insights → Review: one month, the whole year, or cash flow month by
 *  month. Cash flow keeps its own route (/insights/cashflow) for old links. */
export function ReviewTabs({ mode: start }: { mode?: 'cashflow' }) {
  const nav = useNavigate()
  const [sp] = useSearchParams()
  // Year rides in the URL (?view=year): leaving Cash flow for Year mounts a
  // fresh Review, which would otherwise open on Month.
  const [mode, setMode] = useState<'month' | 'year' | 'cashflow'>(start ?? (sp.get('view') === 'year' ? 'year' : 'month'))
  const pick = (m: typeof mode) => {
    setMode(m)
    if (m === 'cashflow') { if (start !== 'cashflow') nav('/insights/cashflow') }
    else if (start === 'cashflow') nav(m === 'year' ? '/insights/review?view=year' : '/insights/review')
  }
  return (
    <div className="space-y-4">
      <Segmented size="sm" value={mode} onChange={pick} options={[{ value: 'month', label: 'Month' }, { value: 'year', label: 'Year' }, { value: 'cashflow', label: 'Cash flow' }]} />
      {mode === 'month' ? <MonthReviewView /> : mode === 'year' ? <Review /> : <CashFlow />}
    </div>
  )
}

function MonthReviewView() {
  const [sp] = useSearchParams()
  // Opens on the month in progress (the owner's choice, 2026-11-24); a link
  // with ?month= — "your October review is ready" — opens that month.
  const [month, setMonth] = useState(sp.get('month') || thisMonth())
  const { data: r, isLoading } = useQuery({ queryKey: ['month-review', month], queryFn: () => api.get<MonthReviewData>('/insights/month', { month }) })
  const cats = useCats()
  const editor = useTxEditor()
  if (isLoading || !r) return <Loading />
  const f = r.flow
  const avg = r.six_month_avg
  const prev = r.previous
  // Pay still to come (salary due by the rule's day) counts, as on Cash flow.
  const due = f.expected_salary ?? 0
  const fRate = f.expected_savings_rate ?? f.savings_rate
  const saved = f.saved + due
  const rate = Math.max(0, Math.min(1, fRate))
  const vs = (cur: number, ref: number, goodUp: boolean) => ref ? <Delta value={cur - ref} goodWhenUp={goodUp} /> : null
  const maxCat = Math.max(...r.categories.map((c) => Math.max(c.spent, c.average)), 1)
  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between">
        <button className="btn-ghost h-9 w-9 px-0" onClick={() => setMonth(addMonths(month, -1))} aria-label="Previous month"><Icon name="chevronL" /></button>
        <div className="text-base font-semibold">{monthLabel(month, true)}{!r.complete && <span className="ml-2 text-xs font-normal text-muted">in progress</span>}</div>
        <button className="btn-ghost h-9 w-9 px-0" onClick={() => setMonth(addMonths(month, 1))} disabled={month >= thisMonth()} aria-label="Next month"><Icon name="chevronR" /></button>
      </div>
      {/* Wide screens: closing the month beside how it went. */}
      <div className={clsx('grid grid-cols-1 gap-4', r.complete && 'xl:grid-cols-2 xl:items-start')}>
      {r.complete && <MonthClose month={month} />}
      <section className="card p-4" style={hue(r.tone === 'good' ? 'var(--hue-good)' : r.tone === 'bad' ? 'var(--hue-bad)' : undefined)}>
        <div className="section-title">The month in one line</div>
        <h2 className="mt-1 text-lg font-semibold">{r.verdict}</h2>
        <Link to={`/plan?month=${r.month}`} className="mt-1 inline-flex items-center text-xs text-accent">Against the plan<Icon name="chevronR" size={14} /></Link>
        {r.salary_note && <p role="note" className="mt-1 flex items-start gap-1.5 text-xs text-warn"><Icon name="alert" size={14} className="mt-0.5 shrink-0" /><span>{r.salary_note}</span></p>}
        {f.income + due > 0 && (
          <div className="mt-3">
            <div className="flex flex-wrap justify-between gap-x-3 text-xs text-muted"><span>Savings rate{due > 0 ? ', with pay still to come' : f.projected_savings_rate != null ? ' so far' : ''} <b className="text-ink">{pct(fRate)}</b>{f.projected_savings_rate != null && <> · by month end ≈ <b className="text-ink">{pct(f.projected_savings_rate)}</b></>}</span><span>usual {pct(avg.savings_rate)}</span></div>
            <div className="relative mt-1 h-2 rounded-full bg-sunken">
              <div className={clsx('h-full rounded-full', fRate < avg.savings_rate ? 'bg-warn' : 'bg-good')} style={{ width: `${rate * 100}%` }} />
              <div className="absolute -top-1 h-4 w-0.5 rounded bg-ink" style={{ left: `${Math.max(0, Math.min(1, avg.savings_rate)) * 100}%` }} />
            </div>
          </div>
        )}
        {r.highlights?.length > 0 && (
          <ul className="mt-3 space-y-1.5">
            {r.highlights.map((h) => (
              <li key={h.text} className="flex items-start gap-2 text-sm">
                <Icon name={h.tone === 'good' ? 'check' : h.tone === 'bad' ? 'alert' : 'refresh'} size={16} className={clsx('mt-0.5 shrink-0', h.tone === 'good' ? 'text-good' : h.tone === 'bad' ? 'text-bad' : 'text-muted')} />
                <span>{h.text}</span>
              </li>
            ))}
          </ul>
        )}
      </section>
      </div>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat label="Income" value={<CountUp value={f.income} format={eur} />} sub={due > 0 ? <>+ {eur(due)} still to come</> : <>vs last month {vs(f.income, prev.income, true)}</>} />
        <Stat label="Spending" value={<CountUp value={f.spending} format={eur} />} sub={<>vs 6-mo avg {vs(f.spending, avg.spending, false)}</>} />
        <Stat label="Saved" value={<CountUp value={saved} format={eur} />} tone={saved < 0 ? 'bad' : undefined} sub={due > 0 ? <>with pay still to come</> : <>vs 6-mo avg {vs(f.saved, avg.saved, true)}</>} />
        <Stat label="Net worth" value={<CountUp value={r.net_worth.end} format={eur} />} sub={<Delta value={r.net_worth.change} />} />
      </div>
      <div className="columns-1 gap-4 lg:columns-2 [&>*]:mb-4 [&>*]:break-inside-avoid">
        <Card title="Where it went" action={<span className="text-xs text-muted">tick = 6-month average</span>}>
          <div className="space-y-2.5">
            {r.categories.slice(0, 10).map((c) => (
              <a key={c.category} href={`#/ledger?category=${c.category}&from=${month}-01&to=${month}-31`} className="block">
                <div className="flex justify-between text-sm"><span className="flex items-center gap-2"><span className="h-2.5 w-2.5 rounded-[3px]" style={{ background: catColor(c.category) }} />{cats.name(c.category)}</span>
                  <span className="tnum">{eur(c.spent)} <span className={clsx('text-xs', c.delta > 0 ? 'text-bad' : 'text-good')}>{c.average > 0 ? `${c.delta > 0 ? '+' : '−'}${eur(Math.abs(c.delta))}` : 'new'}</span></span></div>
                <div className="relative mt-1 h-1.5 rounded-full bg-sunken">
                  <div className="h-full rounded-full" style={{ width: `${(c.spent / maxCat) * 100}%`, background: catColor(c.category) }} />
                  {c.average > 0 && <div className="absolute -top-0.5 h-2.5 w-0.5 bg-ink" style={{ left: `${(c.average / maxCat) * 100}%` }} />}
                </div>
              </a>
            ))}
          </div>
        </Card>
        <Card title="Day by day">
          <SpendCalendar days={r.daily} />
          {r.budget && (
            <div className="mt-4 border-t border-line pt-3">
              <div className="mb-2 text-sm"><b>{r.budget.within_count}</b> budgets within limit{r.budget.over?.length ? <>, <b className="text-bad">{r.budget.over.length}</b> over</> : ''}</div>
              <div className="space-y-2">
                {(r.budget.lines ?? []).slice(0, 6).map((l) => (
                  <div key={l.name}><div className="flex justify-between text-xs"><span>{l.name}</span><span className="tnum">{eur(l.spent)} / {eur(l.budgeted)}</span></div><Meter className="mt-1" value={l.spent} max={l.budgeted} /></div>
                ))}
              </div>
            </div>
          )}
          {r.owed_to_you > 0 && <div className="mt-3 text-sm">Owed to you: <b className="tnum">{eurc(r.owed_to_you)}</b></div>}
        </Card>
      </div>
      <div className="columns-1 gap-4 lg:columns-2 [&>*]:mb-4 [&>*]:break-inside-avoid">
        <Card pad={false} title="Biggest expenses"><div className="divide-y divide-line border-t border-line">{r.top_expenses.map((t: Tx) => <TxRow key={t.id} t={t} showDate onClick={() => editor.open(t)} />)}</div><CommitmentsLine items={r.commitments} from={`${r.month}-01`} to={monthEnd(r.month)} /></Card>
        <Card pad={false} title="Money in"><div className="divide-y divide-line border-t border-line">{(r.top_income ?? []).map((t: Tx) => <TxRow key={t.id} t={t} showDate onClick={() => editor.open(t)} />)}</div></Card>
        {(r.planned ?? []).length > 0 && (
          <Card title="Planned one-offs">
            <div className="space-y-1.5 text-sm">
              {r.planned!.map((p) => (
                <div key={p.id} className="flex items-baseline gap-2">
                  <span className={clsx('min-w-0 flex-1 break-words', p.status === 'skipped' && 'text-muted line-through')}>{p.label}<span className="block text-xs text-muted">{p.line}</span></span>
                  <span className="tnum shrink-0 text-muted">{eurc(p.plan)}</span>
                  <span className={clsx('tnum w-24 shrink-0 text-right', p.status !== 'matched' ? 'text-muted' : p.diff < 0 ? 'text-warn' : 'text-good')}>
                    {p.status === 'matched' ? `${eurc(p.actual)} paid` : p.status === 'skipped' ? 'skipped' : 'not yet'}
                  </span>
                </div>
              ))}
              {r.planned!.some((p) => p.status === 'matched' && p.diff !== 0) && (
                <div className="border-t border-line pt-1.5 text-xs text-muted">
                  {(() => { const d = r.planned!.filter((p) => p.status === 'matched').reduce((a, p) => a + p.diff, 0); return d >= 0 ? `${eurc(d)} under plan` : `${eurc(-d)} over plan` })()}
                </div>
              )}
            </div>
          </Card>
        )}
      </div>
      <Card title="Twelve months">
        <div className="h-44">
          <ResponsiveContainer>
            <BarChart data={r.trend} margin={{ top: 8, right: 4, bottom: 0, left: 0 }}>
              <CartesianGrid {...gridProps} />
              <XAxis dataKey="period" {...axisProps} tickFormatter={(m) => monthLabel(m).slice(0, 3)} />
              <YAxis {...axisProps} tickFormatter={eurk} width={44} />
              <Tooltip cursor={{ fill: 'rgb(var(--sunken))' }} content={({ active, payload }) => active && payload?.length ? <TooltipBox title={monthLabel(payload[0].payload.period, true)} rows={[{ color: 'var(--s1)', label: 'Income', value: eur(payload[0].payload.income) }, { color: 'var(--s2)', label: 'Spending', value: eur(payload[0].payload.spending) }]} /> : null} />
              <Bar dataKey="income" fill="var(--s1)" radius={[4, 4, 0, 0]} isAnimationActive={false}>{r.trend.map((x: Flow) => <Cell key={x.period} fillOpacity={x.period === month ? 1 : 0.35} />)}</Bar>
              <Bar dataKey="spending" fill="var(--s2)" radius={[4, 4, 0, 0]} isAnimationActive={false}>{r.trend.map((x: Flow) => <Cell key={x.period} fillOpacity={x.period === month ? 1 : 0.35} />)}</Bar>
            </BarChart>
          </ResponsiveContainer>
        </div>
        <div className="mt-2"><Legend items={[{ color: 'var(--s1)', label: 'Income' }, { color: 'var(--s2)', label: 'Spending' }]} /></div>
      </Card>
      <Checks checks={r.checks} />
    </div>
  )
}

type Close = { month: string; done: number; closed: boolean; closed_at?: string; steps: { key: string; title: string; detail: string; link: string; done: boolean; manual: boolean }[] }

/** Closing the month: the data first (inbox, categories, balances), then the
 *  decisions (the review, the plan, the wish list). Data steps tick
 *  themselves; the decisions are ticked here. */
function MonthClose({ month }: { month: string }) {
  const qc = useQueryClient()
  const { data: c } = useQuery({ queryKey: ['close', month], queryFn: () => api.get<Close>('/close', { month }) })
  const [open, setOpen] = useState(false)
  if (!c) return null
  const update = (next: Close) => { qc.setQueryData(['close', month], next); qc.invalidateQueries({ queryKey: ['overview'] }) }
  const tick = async (step: string, done: boolean) => update(await api.put<Close>('/close', { month, step, done }))
  const finish = async () => update(await api.post<Close>('/close/finish', { month }))
  const name = monthLabel(month, true).split(' ')[0]
  if (c.closed && !open) {
    return (
      <button className="flex w-full items-center gap-2 rounded-xl border border-good/30 bg-good/5 px-3 py-2 text-left text-sm text-good" onClick={() => setOpen(true)}>
        <Icon name="check" size={16} />{name} is closed{c.closed_at && <span className="text-xs text-muted"> · {new Date(c.closed_at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}</span>}
        <span className="ml-auto text-xs text-accent">Show</span>
      </button>
    )
  }
  const all = c.done === c.steps.length
  return (
    <section className="card p-4">
      <div className="flex items-baseline justify-between gap-2">
        <div className="font-semibold">Close {name}</div>
        <span className={clsx('text-xs tnum', all ? 'text-good' : 'text-muted')}>{c.done} of {c.steps.length} done</span>
      </div>
      <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-sunken"><div className="h-full rounded-full bg-good transition-all" style={{ width: `${(c.done / c.steps.length) * 100}%` }} /></div>
      <ol className="mt-3 space-y-2">
        {c.steps.map((s, i) => (
          <li key={s.key} className="flex items-start gap-3">
            {s.manual ? (
              <button onClick={() => tick(s.key, !s.done)} aria-pressed={s.done} aria-label={`${s.title}: ${s.done ? 'done' : 'mark done'}`}
                className={clsx('mt-0.5 grid h-5 w-5 shrink-0 place-items-center rounded-full border', s.done ? 'border-good bg-good text-white' : 'border-axis hover:border-accent')}>
                {s.done && <Icon name="check" size={12} />}
              </button>
            ) : (
              <span className={clsx('mt-0.5 grid h-5 w-5 shrink-0 place-items-center rounded-full text-[10px]', s.done ? 'bg-good text-white' : 'border border-warn text-warn')}>{s.done ? <Icon name="check" size={12} /> : i + 1}</span>
            )}
            <span className="min-w-0 flex-1">
              <span className={clsx('block text-sm', s.done && 'text-muted line-through decoration-muted/50')}>{s.title}</span>
              <span className="block text-xs text-muted">{s.detail}</span>
            </span>
            {!s.done && <Link to={s.link} className="shrink-0 text-xs text-accent">Open</Link>}
          </li>
        ))}
      </ol>
      <div className="mt-3 flex items-center justify-end gap-2">
        {c.closed && <button className="btn-ghost h-8 text-xs" onClick={() => setOpen(false)}>Hide</button>}
        {!c.closed && <button className={all ? 'btn-primary h-8 text-xs' : 'btn-ghost h-8 text-xs'} onClick={finish}>{all ? `Close ${name}` : `Close ${name} anyway`}</button>}
      </div>
    </section>
  )
}

/** Daily spending as a month calendar in the spending colour, lighter →
 *  darker with the amount. A refund comes off its own day (a day with only
 *  money back reads "+€7" in green); other money in is a green dot, never
 *  spending. */
export function SpendCalendar({ days }: { days: { date: string; spent: number; in?: number }[] }) {
  const max = Math.max(...days.map((d) => d.spent), 1)
  const first = new Date(days[0].date + 'T00:00:00').getDay()
  const lead = (first + 6) % 7 // Monday-first
  const shade = (v: number) => (v <= 0 ? 'rgb(var(--sunken))' : `color-mix(in oklab, var(--hue-spending) ${Math.round(18 + 82 * Math.sqrt(v / max))}%, rgb(var(--surface)))`)
  const short = (v: number) => (v >= 1000 ? eurk(v) : `€${Math.round(v)}`)
  const tip = (d: { date: string; spent: number; in?: number }) =>
    [d.spent > 0 ? `${eurc(d.spent)} spent` : d.spent < 0 ? `${eurc(-d.spent)} back` : 'nothing spent', d.in ? `${eurc(d.in)} in` : ''].filter(Boolean).join(' · ')
  const anyIn = days.some((d) => (d.in ?? 0) > 0)
  return (
    <div>
      <div className="grid grid-cols-7 gap-1 text-center text-[10px] text-muted">{['M', 'T', 'W', 'T', 'F', 'S', 'S'].map((d, i) => <div key={i}>{d}</div>)}</div>
      <div className="mt-1 grid grid-cols-7 gap-1">
        {Array.from({ length: lead }).map((_, i) => <div key={'x' + i} />)}
        {days.map((d) => (
          <div key={d.date} title={`${d.date}: ${tip(d)}`} className="relative flex aspect-square flex-col items-center justify-center rounded-md text-[10px]" style={{ background: shade(d.spent), color: d.spent / max > 0.55 ? 'white' : undefined }}>
            {(d.in ?? 0) > 0 && <span data-in className="absolute right-1 top-1 h-1.5 w-1.5 rounded-full bg-good" />}
            <span>{Number(d.date.slice(8))}</span>
            {d.spent > 0 && <span className="tnum text-[8px] leading-none sm:text-[10px]">{short(d.spent)}</span>}
            {d.spent < 0 && <span className="tnum text-[8px] leading-none text-good sm:text-[10px]">+{short(-d.spent)}</span>}
          </div>
        ))}
      </div>
      <p className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted">
        <span>Spent each day, refunds taken off</span>
        {anyIn && <span className="inline-flex items-center gap-1"><span className="h-1.5 w-1.5 rounded-full bg-good" />money in, on the day it arrived</span>}
      </p>
    </div>
  )
}

export function Checks({ checks }: { checks: { level: string; text: string; link: string }[] }) {
  if (!checks?.length) return null
  return (
    <Card title="Worth a look">
      <div className="space-y-2">
        {checks.map((c) => (
          <a key={c.text} href={`#${c.link}`} className="flex items-start gap-2 text-sm hover:text-accent">
            <Icon name={c.level === 'warn' ? 'alert' : 'refresh'} size={16} className={clsx('mt-0.5 shrink-0', c.level === 'warn' ? 'text-warn' : 'text-muted')} />
            <span className="flex-1">{c.text}</span>
            <Icon name="chevronR" size={14} className="mt-1 text-muted" />
          </a>
        ))}
      </div>
    </Card>
  )
}
