import { Fragment, useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { Area, CartesianGrid, ComposedChart, Line, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../../lib/api'
import type { PlanSettings } from '../../lib/types'
import { addMonths, eur, eurk, monthLabel, thisMonth } from '../../lib/format'
import { AskCFO, Card, ErrorBox, Loading, NumberInput, Segmented, useToast } from '../../components/ui'
import { axisProps, gridProps, Legend, TooltipBox } from '../../components/charts'
import { Icon } from '../../components/Icon'

type Item = { id?: number; label: string; kind: 'bill' | 'yearly' | 'tax' | 'goal' | 'fund' | 'purchase'; month?: string; amount: number }
type PlanAmount = { name: string; kind: 'fixed' | 'saving' | 'spending' | 'other'; amount: number; source: string }
type Month = { month: string; income: number; fixed: number; saving: number; everyday: number; one_offs: number; spending?: number; other?: number; lines?: PlanAmount[] | null; dated?: Item[] | null; net: number; end: number; end_low?: number; end_high?: number }
type LineCompare = { name: string; plan: number; history: number; diff: number }
type Forecast = {
  mode: 'plan' | 'history'; compare?: LineCompare[] | null
  start: string; cash: number; floor: number; months: Month[]; lowest: number; lowest_on: string; below_floor?: string; negative?: string; invested: number; unscheduled?: Item[] | null
  /** Plan mode: how the 10th–90th percentile range was made, its lowest low and first month under the target. */
  band?: string; lowest_low?: number; below_floor_low?: string
  assumed: { income: number; gross?: number; fixed: number; saving: number; everyday: number; one_offs: number; spending?: number; other?: number }
}
type Comparison = { baseline: Forecast; scenario?: Forecast; summary?: string[] }
type Scenario = { gross?: number; saving?: number; everyday_pct?: number; from?: string; purchases?: Item[]; skip_goals?: number[] }

const MODES = [{ value: 'plan', label: 'From the plan' }, { value: 'history', label: 'From the past year' }]
/** Everything going out of a month. */
const outOf = (m: Month) => m.fixed + m.saving + m.everyday + m.one_offs + (m.spending ?? 0) + (m.other ?? 0) + (m.dated ?? []).reduce((a, x) => a + x.amount, 0)

const PCT = [{ value: '-20', label: '−20%' }, { value: '-10', label: '−10%' }, { value: '0', label: 'as usual' }, { value: '10', label: '+10%' }]

/** The year ahead: cash month by month at the current plan, and a what-if
 *  beside it — a new salary, a different saving amount, leaner months, a
 *  purchase, a goal left out. The same arithmetic both ways, done on the
 *  server, so the app and Ask CFO agree. */
export function ForecastView() {
  const [sc, setSc] = useState<Scenario>({})
  const [mode, setMode] = useState<'plan' | 'history'>('plan')
  const [open, setOpen] = useState<string | null>(null)
  const [buy, setBuy] = useState<{ label: string; month: string; amount?: number }>({ label: '', month: addMonths(thisMonth(), 2) })
  const active = !!(sc.gross || sc.saving !== undefined || sc.everyday_pct || sc.purchases?.length || sc.skip_goals?.length)
  const { data, isLoading, error } = useQuery({
    queryKey: ['forecast', mode, active ? sc : null],
    queryFn: () => (active ? api.post<Comparison>(`/forecast?mode=${mode}`, sc) : api.get<Comparison>('/forecast', { mode })),
    placeholderData: (prev) => prev,
  })
  const qc = useQueryClient()
  const toast = useToast()
  const months = useMemo(() => Array.from({ length: 12 }, (_, i) => addMonths(thisMonth(), i)), [])
  if (isLoading && !data) return <Loading />
  if (error || !data) return <ErrorBox error={error} />
  const b = data.baseline
  const s = data.scenario
  const show = s ?? b
  const goals = [...b.months.flatMap((m) => (m.dated ?? []).filter((x) => x.kind === 'goal').map((x) => ({ ...x, month: m.month })))]
  // The range: 1 in 10 futures like the past year end below it, 1 in 10 above.
  const rows = b.months.map((m, i) => ({ month: m.month, base: m.end, alt: s?.months[i]?.end,
    range: m.end_low != null && m.end_high != null ? [m.end_low, m.end_high] as [number, number] : undefined }))
  const lo = Math.min(0, ...rows.map((r) => Math.min(r.base, r.alt ?? r.base, !s && r.range ? r.range[0] : r.base)))
  const set = (p: Partial<Scenario>) => setSc((x) => ({ ...x, ...p }))
  const applySalary = async () => {
    try {
      // From a month on: a dated change, so this month and the past keep today's salary.
      const changes = sc.from ? (await api.get<{ settings: PlanSettings }>('/plan/settings')).settings.gross_changes ?? [] : []
      await api.patch('/plan/settings', sc.from
        ? { income_mode: 'gross', gross_changes: [...changes.filter((c) => c.from !== sc.from), { from: sc.from, gross: sc.gross }] }
        : { income_mode: 'gross', gross_salary: sc.gross })
      qc.invalidateQueries()
      setSc((x) => ({ ...x, gross: undefined }))
      toast(sc.from ? `${eur(sc.gross!)} gross from ${monthLabel(sc.from, true)} saved` : `Plan income now from ${eur(sc.gross!)} gross`, 'good')
    } catch (e) { toast((e as Error).message, 'bad') }
  }

  const verdict = show.negative
    ? { tone: 'text-bad', icon: 'alert', text: <>Cash runs out in <b>{monthLabel(show.negative, true)}</b>{show.below_floor && show.below_floor !== show.negative && <> — below your {eur(show.floor)} emergency target from {monthLabel(show.below_floor, true)}</>}.</> }
    : show.below_floor
      ? { tone: 'text-warn', icon: 'alert', text: <>Cash drops below your <b className="tnum">{eur(show.floor)}</b> emergency target in <b>{monthLabel(show.below_floor, true)}</b>; lowest <b className="tnum">{eur(show.lowest)}</b> in {monthLabel(show.lowest_on)}.</> }
      : { tone: 'text-good', icon: 'check', text: <>Cash stays above your <b className="tnum">{eur(show.floor)}</b> emergency target all year — lowest <b className="tnum">{eur(show.lowest)}</b> in {monthLabel(show.lowest_on)}.</> }

  return (
    <div className="space-y-4">
      {/* The next 60 days, day by day, are on Plan → Cash. */}
      <section className="hero p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="text-xs text-ink2">{s ? 'With your what-if' : b.mode === 'plan' ? 'From your budget lines' : 'From the past year\'s averages'} · cash in checking, savings and cash</div>
          <Segmented size="sm" value={mode} onChange={(v) => setMode(v as 'plan' | 'history')} options={MODES} />
        </div>
        <div className={clsx('mt-1 flex items-start gap-2 text-sm font-medium', verdict.tone)}><Icon name={verdict.icon} size={18} className="mt-0.5 shrink-0" /><span>{verdict.text}</span></div>
        {b.band && !s && b.lowest_low != null && (
          <div className="mt-1 text-xs text-ink2">If the months go like the past year's, 1 in 10 futures ends some month at or below <b className="tnum">{eur(b.lowest_low)}</b>{b.below_floor_low && <> and below the target from {monthLabel(b.below_floor_low, true)}</>}.</div>
        )}
        {data.summary?.length ? <ul className="mt-2 space-y-0.5 text-xs text-ink2">{data.summary.map((x) => <li key={x}>· {x}</li>)}</ul> : null}
        <div className="mt-3 h-56 sm:h-64">
          <ResponsiveContainer>
            <ComposedChart data={rows} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
              <CartesianGrid {...gridProps} />
              <XAxis dataKey="month" {...axisProps} tickFormatter={(m) => monthLabel(m).split(' ')[0]} interval={0} />
              <YAxis {...axisProps} tickFormatter={eurk} width={48} domain={[lo * 1.1, 'auto']} />
              <Tooltip content={({ active, payload, label }) => active && payload?.length ? (
                <TooltipBox title={monthLabel(label as string, true)} rows={[{ color: 'var(--s1)', label: 'Current plan', value: eur(payload[0].payload.base) },
                  ...(payload[0].payload.range && !s ? [{ color: 'var(--s1)', label: '1 in 10 / 9 in 10', value: `${eur(payload[0].payload.range[0])} – ${eur(payload[0].payload.range[1])}` }] : []),
                  ...(payload[0].payload.alt != null ? [{ color: 'var(--s3)', label: 'What-if', value: eur(payload[0].payload.alt), bold: true }] : [])]} />) : null} />
              <ReferenceLine y={0} stroke="rgb(var(--bad))" strokeOpacity={0.6} />
              {b.floor > 0 && <ReferenceLine y={b.floor} stroke="rgb(var(--warn))" strokeDasharray="4 3" label={{ value: `emergency target ${eurk(b.floor)}`, position: 'insideTopLeft', fontSize: 10, fill: 'rgb(var(--warn))' }} />}
              {b.band && !s && <Area dataKey="range" stroke="none" fill="var(--s1)" fillOpacity={0.14} isAnimationActive={false} activeDot={false} />}
              <Line dataKey="base" stroke="var(--s1)" strokeWidth={2} dot={{ r: 2.5 }} isAnimationActive={false} strokeOpacity={s ? 0.5 : 1} />
              {s && <Line dataKey="alt" stroke="var(--s3)" strokeWidth={2.5} dot={{ r: 3 }} isAnimationActive={false} />}
            </ComposedChart>
          </ResponsiveContainer>
        </div>
        <div className="mt-2"><Legend items={[{ color: 'var(--s1)', label: 'Current plan' }, ...(b.band && !s ? [{ color: 'color-mix(in srgb, var(--s1) 30%, transparent)', label: 'Range like the past year' }] : []), ...(s ? [{ color: 'var(--s3)', label: 'What-if' }] : []), { color: 'rgb(var(--warn))', label: 'Emergency target' }]} /></div>
      </section>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card icon="spark" color="var(--s3)" title="What if…" action={active && <button className="btn-ghost h-8 px-2 text-xs" onClick={() => setSc({})}>Reset</button>}>
          <div className="space-y-3 text-sm">
            <label className="block">
              <span className="text-xs text-muted">Gross salary per month{b.assumed.gross ? ` (now ${eur(b.assumed.gross)})` : ''}</span>
              <div className="mt-1 flex items-center gap-2">
                <NumberInput className="input tnum w-32" value={sc.gross} onChange={(v) => set({ gross: v })} placeholder={b.assumed.gross ? String(b.assumed.gross) : 'e.g. 10000'} aria-label="Gross salary" />
                <select className="input h-9 w-auto text-xs" value={sc.from ?? ''} onChange={(e) => set({ from: e.target.value || undefined })} aria-label="From month">
                  <option value="">from now</option>
                  {months.slice(1).map((m) => <option key={m} value={m}>from {monthLabel(m)}</option>)}
                </select>
                {!!sc.gross && <button className="chip shrink-0 hover:bg-sunken" onClick={applySalary}>Use in plan</button>}
              </div>
            </label>
            <label className="block">
              <span className="text-xs text-muted">Saving & investing per month (now {eur(b.assumed.saving)})</span>
              <NumberInput className="input tnum mt-1 w-32" value={sc.saving} onChange={(v) => set({ saving: v })} placeholder={String(Math.round(b.assumed.saving))} aria-label="Saving per month" />
            </label>
            <div>
              <span className="text-xs text-muted">{b.mode === 'plan' ? `Spending (planned ${eur((b.assumed.spending ?? 0) + (b.assumed.other ?? 0))}/month)` : `Everyday spending (usually ${eur(b.assumed.everyday)}/month)`}</span>
              <div className="mt-1"><Segmented size="sm" value={String(sc.everyday_pct ?? 0)} onChange={(v) => set({ everyday_pct: Number(v) || undefined })} options={PCT} /></div>
            </div>
            <div>
              <span className="text-xs text-muted">A purchase</span>
              <div className="mt-1 flex flex-wrap items-center gap-2">
                <input className="input h-9 w-36" value={buy.label} onChange={(e) => setBuy({ ...buy, label: e.target.value })} placeholder="What" aria-label="Purchase" />
                <select className="input h-9 w-auto text-xs" value={buy.month} onChange={(e) => setBuy({ ...buy, month: e.target.value })} aria-label="Purchase month">
                  {months.map((m) => <option key={m} value={m}>{monthLabel(m)}</option>)}
                </select>
                <NumberInput className="input tnum h-9 w-24" value={buy.amount} onChange={(v) => setBuy({ ...buy, amount: v })} placeholder="€" aria-label="Purchase amount" />
                <button className="chip hover:bg-sunken" disabled={!buy.amount} onClick={() => { set({ purchases: [...(sc.purchases ?? []), { label: buy.label || 'Purchase', kind: 'purchase', month: buy.month, amount: buy.amount! }] }); setBuy({ label: '', month: buy.month }) }}>Add</button>
              </div>
              {(sc.purchases ?? []).map((p, i) => (
                <div key={i} className="mt-1 flex items-center gap-2 text-xs text-ink2">
                  <span className="flex-1">{p.label} · {monthLabel(p.month!)} · <span className="tnum">{eur(p.amount)}</span></span>
                  <button className="text-muted" aria-label={`Remove ${p.label}`} onClick={() => set({ purchases: sc.purchases!.filter((_, j) => j !== i) })}><Icon name="x" size={12} /></button>
                </div>
              ))}
            </div>
            {goals.length > 0 && (
              <div>
                <span className="text-xs text-muted">Wish-list goals in this year</span>
                <div className="mt-1 flex flex-wrap gap-1.5">
                  {goals.map((g) => {
                    const off = sc.skip_goals?.includes(g.id!)
                    return <button key={g.id} className={off ? 'chip line-through opacity-60' : 'chip-on'} aria-pressed={!off}
                      onClick={() => set({ skip_goals: off ? sc.skip_goals!.filter((x) => x !== g.id) : [...(sc.skip_goals ?? []), g.id!] })}>{g.label} · {monthLabel(g.month!).split(' ')[0]} · {eur(g.amount)}</button>
                  })}
                </div>
              </div>
            )}
          </div>
        </Card>

        <Card icon="list" color="var(--s1)" title={b.mode === 'plan' ? `Planned for ${monthLabel(b.months[1]?.month ?? b.start)}` : 'Assumed every month'}>
          <div className="space-y-1.5 text-sm">
            {(b.mode === 'plan'
              ? [['Income', b.assumed.gross ? `net of ${eur(b.assumed.gross)} gross` : 'the plan\'s income base', b.assumed.income],
                ['Fixed commitments', 'alimony, loan — with their steps', -b.assumed.fixed],
                ['Saving & investing', 'the saving lines', -b.assumed.saving],
                ['Spending lines', 'at what each usually uses of its limit', -(b.assumed.spending ?? 0)],
                ...(b.assumed.other ? [['Not in a line', 'the usual rest, plus unplanned extras: half of what real months ran over the plan', -b.assumed.other]] : [])]
              : [['Income', b.assumed.gross ? `net of ${eur(b.assumed.gross)} gross` : 'the plan\'s income base', b.assumed.income],
                ['Fixed commitments', 'alimony, loan', -b.assumed.fixed],
                ['Saving & investing', 'leaves cash for investments', -b.assumed.saving],
                ['Everyday spending', 'a usual month, payments under €250', -b.assumed.everyday],
                ['One-offs', 'average of the past year, beyond dated ones', -b.assumed.one_offs]]).map(([l, sub, v]) => (
              <div key={l as string} className="flex items-baseline gap-2">
                <span className="min-w-0 flex-1">{l}<span className="block text-xs text-muted sm:inline sm:pl-1.5">{sub}</span></span>
                <span className={clsx('tnum', (v as number) < 0 ? '' : 'text-good')}>{(v as number) < 0 ? '−' : '+'}{eur(Math.abs(v as number))}</span>
              </div>
            ))}
            <div className="flex items-baseline gap-2 border-t border-line pt-1.5 font-semibold">
              <span className="flex-1">A usual month</span>
              {(() => { const n = b.assumed.income - b.assumed.fixed - b.assumed.saving - b.assumed.everyday - b.assumed.one_offs - (b.assumed.spending ?? 0) - (b.assumed.other ?? 0); return <span className={clsx('tnum', n < 0 ? 'text-bad' : 'text-good')}>{n < 0 ? '−' : '+'}{eur(Math.abs(n))}</span> })()}
            </div>
            {b.mode === 'plan' && <p className="pt-1 text-xs text-muted">Months ahead follow each line's steps, so they differ — tap a month below to see where its numbers come from.</p>}
            <p className="pt-1 text-xs text-muted">Not included: bonuses, side income and investing beyond the plan — add them as a what-if. Tested on the past year, the month-to-month trend held; single big moves (a bonus, a €10k top-up) are what it can't know.</p>
            {(b.unscheduled ?? []).length > 0 && <p className="text-xs text-muted">Goals with no date this year: {b.unscheduled!.map((g) => `${g.label} (${eur(g.amount)})`).join(', ')}.</p>}
          </div>
        </Card>
      </div>

      <Card pad={false} title="Month by month" action={<AskCFO q="Look at my 12-month cash forecast (get_forecast). What is the smallest change that keeps cash above my emergency target all year?" label="Ask CFO" />}>
        <div className="overflow-x-auto">
          <table className="w-full text-xs tnum sm:text-sm [&_td]:px-2 [&_td:first-child]:pl-4 [&_td:last-child]:pr-4 [&_th]:px-2 [&_th:first-child]:pl-4 [&_th:last-child]:pr-4">
            <thead className="text-xs text-muted"><tr className="border-y border-line">
              <th className="py-2 text-left font-medium">Month</th><th className="py-2 text-right font-medium">In</th><th className="py-2 text-right font-medium">Out</th>
              <th className="hidden py-2 text-left font-medium sm:table-cell">Dated</th><th className="py-2 text-right font-medium">Cash</th>{s && <th className="py-2 text-right font-medium">What-if</th>}
            </tr></thead>
            <tbody className="divide-y divide-line">
              {b.months.map((m, i) => {
                const out = outOf(m)
                const alt = s?.months[i]
                const tone = (v: number, f: number) => (v < 0 ? 'text-bad' : v < f ? 'text-warn' : '')
                const lines = (m.lines ?? []).filter((x) => x.amount !== 0)
                const shown = open === m.month && lines.length > 0
                return (
                  <Fragment key={m.month}>
                  <tr className={clsx(lines.length > 0 && 'cursor-pointer hover:bg-sunken')} onClick={() => lines.length > 0 && setOpen(shown ? null : m.month)}>
                    <td className="whitespace-nowrap py-1.5 font-medium">{lines.length > 0
                      ? <button className="inline-flex items-center gap-1 text-left" aria-expanded={shown} aria-label={`${monthLabel(m.month, true)}: where the numbers come from`} onClick={(e) => { e.stopPropagation(); setOpen(shown ? null : m.month) }}>
                          <Icon name="chevronD" size={12} className={clsx('text-muted', !shown && '-rotate-90')} />{monthLabel(m.month)}</button>
                      : monthLabel(m.month)}{(m.dated ?? []).length > 0 && <span className="text-warn sm:hidden" title={(m.dated ?? []).map((x) => `${x.label} ${eur(x.amount)}`).join(', ')}> •</span>}</td>
                    <td className="py-1.5 text-right text-good">{eur(m.income)}</td>
                    <td className="py-1.5 text-right">{eur(out)}</td>
                    <td className="hidden max-w-[10rem] truncate py-1.5 text-muted sm:table-cell">{(m.dated ?? []).map((x) => `${x.label} ${eurk(x.amount)}`).join(', ')}</td>
                    <td className={clsx('py-1.5 text-right font-medium', tone(m.end, b.floor))}>{eur(m.end)}</td>
                    {s && <td className={clsx('py-1.5 text-right font-semibold', tone(alt!.end, b.floor))}>{eur(alt!.end)}</td>}
                  </tr>
                  {shown && (
                    <tr className="bg-sunken/50"><td colSpan={s ? 6 : 5} className="py-2">
                      <ul className="space-y-0.5 text-xs">
                        {lines.map((x, k) => (
                          <li key={`${k}-${x.kind}-${x.name}`} className="flex items-baseline gap-2">
                            <span className="min-w-0 flex-1 truncate">{x.name} <span className="text-muted">· {x.source}</span></span>
                            <span className="tnum">−{eur(x.amount)}</span>
                          </li>
                        ))}
                        {(m.dated ?? []).map((x, k) => (
                          <li key={`d${k}-${x.kind}-${x.label}`} className="flex items-baseline gap-2">
                            <span className="min-w-0 flex-1 truncate">{x.label} <span className="text-muted">· dated</span></span>
                            <span className="tnum">−{eur(x.amount)}</span>
                          </li>
                        ))}
                      </ul>
                    </td></tr>
                  )}
                  </Fragment>
                )
              })}
            </tbody>
          </table>
        </div>
      </Card>

      {b.mode === 'plan' && (b.compare ?? []).length > 0 && (
        <Card icon="chart" color="var(--s2)" title="Plan against the past year">
          <p className="-mt-1 mb-2 text-xs text-muted">A month on average: what the plan expects beside what the last 12 months really took. A plan well under the past is where it may not hold.</p>
          <div className="space-y-1 text-sm">
            {b.compare!.map((c, k) => (
              <div key={`${k}-${c.name}`} className="flex items-baseline gap-2">
                <span className="min-w-0 flex-1 truncate">{c.name}</span>
                <span className="tnum w-14 shrink-0 whitespace-nowrap text-right">{eur(Math.round(c.plan))}</span>
                <span className="tnum w-14 shrink-0 whitespace-nowrap text-right text-muted">{eur(Math.round(c.history))}</span>
                <span className={clsx('tnum w-14 shrink-0 whitespace-nowrap text-right', c.diff < -10 ? 'text-warn' : 'text-muted')}>{c.diff >= 0 ? '+' : '−'}{eur(Math.round(Math.abs(c.diff)))}</span>
              </div>
            ))}
            <div className="flex gap-2 border-t border-line pt-1 text-[11px] text-muted"><span className="flex-1" /><span className="w-14 text-right">plan</span><span className="w-14 text-right">past</span><span className="w-14 text-right">gap</span></div>
          </div>
        </Card>
      )}
    </div>
  )
}
