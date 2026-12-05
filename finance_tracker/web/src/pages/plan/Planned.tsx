import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { api } from '../../lib/api'
import type { PlannedItem, PlannedView } from '../../lib/types'
import { useBudgets, useRefresh } from '../../lib/hooks'
import { addMonths, eur, eurc, monthLabel, shortDate, thisMonth } from '../../lib/format'
import { Card, Field, NumberInput, Sheet, Toggle, useToast } from '../../components/ui'
import { TagInput } from '../../components/pickers'
import { Icon } from '../../components/Icon'

export const usePlanned = () => useQuery({ queryKey: ['planned-items'], queryFn: () => api.get<PlannedView>('/planned-items') })

const when = (date: string) => (date.length === 7 ? monthLabel(date) : shortDate(date))

/** Planned one-offs: a present in December, the car service in October, a
 *  trip's balance — each on the line that pays it. On a monthly line it
 *  raises that month's limit; on a fund it is spent from the fund. Payments
 *  that look like one paid wait here for a tap to confirm. */
export function PlannedCard({ month }: { month: string }) {
  const { data } = usePlanned()
  const [edit, setEdit] = useState<Partial<PlannedItem> | null>(null)
  const [all, setAll] = useState(false)
  const refresh = useRefresh()
  const toast = useToast()
  const match = useMutation({
    mutationFn: ({ id, tx_ids }: { id: number; tx_ids: number[] }) => api.post(`/planned-items/${id}/match`, { tx_ids }),
    onSuccess: () => { refresh(); toast('Marked as paid', 'good') },
    onError: (e) => toast((e as Error).message, 'bad'),
  })
  if (!data) return null
  const end = addMonths(month, 11)
  const ahead = data.items.filter((p) => p.date.slice(0, 7) >= month && p.date.slice(0, 7) <= end && p.status !== 'matched')
  const shown = all ? data.items : ahead
  const byId = new Map(data.items.map((p) => [p.id, p]))
  return (
    <Card icon="calendar" color="var(--s5)" title="Planned one-offs"
      action={<button className="btn-ghost h-8 px-2 text-xs" onClick={() => setEdit({ date: addMonths(thisMonth(), 1), recurrence: 'none' })}><Icon name="plus" size={14} />Plan one</button>}>
      {data.candidates.length > 0 && (
        <div className="mb-3 space-y-1.5">
          {data.candidates.map((c) => {
            const p = byId.get(c.item_id)
            if (!p) return null
            return (
              <div key={c.item_id} className="flex items-center gap-2 rounded-xl bg-accent/10 px-3 py-2 text-xs">
                <span className="min-w-0 flex-1">Paid? <b>{p.label}</b> — {c.txs.map((t) => `${t.merchant || t.note || 'payment'} ${eurc(t.amount)} ${shortDate(t.date)}`).join(' + ')}</span>
                <button className="chip shrink-0 hover:bg-sunken" disabled={match.isPending} onClick={() => match.mutate({ id: c.item_id, tx_ids: c.tx_ids })}>Yes</button>
              </div>
            )
          })}
        </div>
      )}
      {shown.length === 0 ? (
        <p className="text-sm text-muted">Nothing planned for the next 12 months. A present, the car service or a trip's balance planned here raises its line's limit in that month — no need to change the line and change it back.</p>
      ) : (
        <ul className="divide-y divide-line">
          {shown.map((p) => (
            <li key={p.id}>
              <button className="flex w-full items-baseline gap-2 py-2 text-left" onClick={() => setEdit(p)}>
                <span className="w-16 shrink-0 text-xs text-muted">{when(p.date)}</span>
                <span className={clsx('min-w-0 flex-1 truncate text-sm', p.status === 'skipped' && 'text-muted line-through')}>
                  {p.label}<span className="text-xs text-muted"> · {p.line}{p.recurrence === 'yearly' ? ' · yearly' : ''}</span>
                </span>
                <span className="tnum shrink-0 text-sm">{p.status === 'matched' ? <>{eur(p.actual ?? 0)} <span className="text-xs text-good">paid</span></> : eur(p.amount)}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {data.items.length > ahead.length && (
        <button className="mt-2 text-xs text-accent" onClick={() => setAll(!all)}>{all ? 'Only the next 12 months' : `Show all ${data.items.length}, paid and skipped too`}</button>
      )}
      {edit && <PlannedSheet p={edit} onClose={() => setEdit(null)} />}
    </Card>
  )
}

function PlannedSheet({ p, onClose }: { p: Partial<PlannedItem>; onClose: () => void }) {
  const [v, setV] = useState<Partial<PlannedItem>>(p)
  const { data: budgets } = useBudgets()
  const lines = (budgets ?? []).filter((b) => b.kind !== 'saving' && (!b.archived || b.id === v.line_id))
  const line = lines.find((b) => b.id === v.line_id)
  const refresh = useRefresh()
  const toast = useToast()
  const done = (msg: string) => { refresh(); toast(msg, 'good'); onClose() }
  const fail = (e: unknown) => toast((e as Error).message, 'bad')
  const body = { line_id: v.line_id, date: v.date, amount: v.amount, label: v.label, tags: v.tags ?? [], merchant: v.merchant ?? '', category: v.category ?? '', recurrence: v.recurrence ?? 'none' }
  const save = useMutation({ mutationFn: () => (p.id ? api.put(`/planned-items/${p.id}`, body) : api.post('/planned-items', body)), onSuccess: () => done(p.id ? 'Saved' : 'Planned'), onError: fail })
  const status = useMutation({ mutationFn: (s: 'planned' | 'skipped') => api.post(`/planned-items/${p.id}/status`, { status: s }), onSuccess: (_, s) => done(s === 'skipped' ? 'Skipped this time' : 'Planned again'), onError: fail })
  const del = useMutation({ mutationFn: () => api.del(`/planned-items/${p.id}`), onSuccess: () => done('Removed'), onError: fail })
  const dayKnown = (v.date ?? '').length === 10
  return (
    <Sheet open onClose={onClose} title={p.id ? p.label ?? 'Planned one-off' : 'Plan a one-off'} footer={<>
      {p.id && <button className="btn-danger mr-auto" onClick={() => confirm(`Remove ${p.label} for good?`) && del.mutate()}>Delete</button>}
      <button className="btn-ghost" onClick={onClose}>Cancel</button>
      <button className="btn-primary" disabled={save.isPending || !v.line_id || !v.amount || !v.label || !v.date} onClick={() => save.mutate()}>{p.id ? 'Save' : 'Plan it'}</button>
    </>}>
      <div className="space-y-3">
        <Field label="What"><input className="input" value={v.label ?? ''} onChange={(e) => setV({ ...v, label: e.target.value })} placeholder="e.g. Christmas present" autoFocus={!p.id} /></Field>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Amount"><NumberInput value={v.amount} onChange={(x) => setV({ ...v, amount: x })} placeholder="€" /></Field>
          <Field label={dayKnown ? 'On' : 'In'} hint={<button type="button" className="text-accent" onClick={() => setV({ ...v, date: dayKnown ? v.date!.slice(0, 7) : `${(v.date ?? thisMonth()).slice(0, 7)}-15` })}>{dayKnown ? 'day not known' : 'set a day'}</button>}>
            <input className="input min-w-0" type={dayKnown ? 'date' : 'month'} value={v.date ?? ''} onChange={(e) => setV({ ...v, date: e.target.value })} aria-label="Date" />
          </Field>
        </div>
        <Field label="Paid from" hint={line ? (line.fund ? `Spent from the ${line.name} fund — the line shows what it must add a month to have it by then.` : `${line.name}'s limit rises by it that month.`) : undefined}>
          <select className="input" value={v.line_id ?? ''} onChange={(e) => setV({ ...v, line_id: Number(e.target.value) || undefined })} aria-label="Paid from">
            <option value="">Choose a budget line</option>
            {lines.map((b) => <option key={b.id} value={b.id}>{b.name}{b.fund ? ' (fund)' : ''}</option>)}
          </select>
        </Field>
        <Toggle checked={v.recurrence === 'yearly'} onChange={(on) => setV({ ...v, recurrence: on ? 'yearly' : 'none' })} label="Every year" />
        <details className="rounded-xl border border-line p-3 text-sm">
          <summary className="cursor-pointer text-ink2">Find the payment by…</summary>
          <p className="mt-2 text-xs text-muted">A payment on the line within 45 days and 30% of the amount is offered as this one paid. A shop or tag makes it surer.</p>
          <div className="mt-2 space-y-3">
            <Field label="Shop"><input className="input" value={v.merchant ?? ''} onChange={(e) => setV({ ...v, merchant: e.target.value })} placeholder="optional, e.g. Novaturas" /></Field>
            <Field label="Tags"><TagInput value={v.tags ?? []} onChange={(tags) => setV({ ...v, tags })} /></Field>
          </div>
        </details>
        {p.id && p.status !== 'matched' && (
          <button className="btn-outline h-9 text-xs" disabled={status.isPending} onClick={() => status.mutate(p.status === 'skipped' ? 'planned' : 'skipped')}>
            {p.status === 'skipped' ? 'Plan it again' : 'Skip it this time'}
          </button>
        )}
        {p.status === 'matched' && (
          <div className="text-xs text-muted">Paid {eur(p.actual ?? 0)} against {eur(p.amount ?? 0)} planned{p.recurrence === 'yearly' ? ' — next year’s is planned at what it cost.' : '.'}
            <button className="ml-2 text-accent" onClick={() => status.mutate('planned')}>Not this one</button></div>
        )}
      </div>
    </Sheet>
  )
}
