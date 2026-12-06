import { useState } from 'react'
import { api } from '../../lib/api'
import { eur } from '../../lib/format'
import { NumberInput, Toggle } from '../../components/ui'

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

type Suggestion = { weights: number[]; months_used: number; basis: string; enough: boolean }

/** A seasonal profile: 12 weights, January first, the base multiplied by
 *  the month's weight every year. The server scales them to average 1.00,
 *  so the year stays 12 × the base; the euros shown here are scaled the
 *  same way. "Suggest" reads it from the line's past — it fills the
 *  months, nothing is saved until the line is. */
export function SeasonEditor({ id, base, fund, season, onChange }: { id?: number; base: number; fund: boolean; season: number[] | null | undefined; onChange: (s: number[] | null) => void }) {
  const [sugg, setSugg] = useState<Suggestion | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const on = !!season
  // Stored weights are scaled to average 1.00 (1.4412…): two decimals to
  // read and edit; saving scales them again.
  const w = (season ?? Array(12).fill(1)).map((x) => Math.round(x * 100) / 100)
  const sum = w.reduce((a, x) => a + (Number(x) || 0), 0)
  const scaled = (i: number) => (sum > 0 ? base * (Number(w[i]) || 0) * 12 / sum : 0)
  const suggest = async () => {
    if (!id) return
    setBusy(true); setErr('')
    try {
      const s = await api.get<Suggestion>(`/budgets/${id}/season-suggestion`)
      setSugg(s)
      if (s.enough) onChange(s.weights) // too sparse: say so, leave the months as they are
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <div className="rounded-xl border border-line p-3">
      <Toggle checked={on} onChange={(v) => onChange(v ? w : null)} label="Changes with the season" />
      {!on && <p className="mt-1 text-xs text-muted">Heating in winter, less in summer: the amount follows the month every year, and the year stays 12 × the amount.</p>}
      {on && (
        <div className="mt-2 space-y-2">
          <div className="grid grid-cols-4 gap-2 sm:grid-cols-6">
            {MONTHS.map((m, i) => (
              <label key={m} className="block text-center">
                <span className="text-[11px] text-muted">{m}</span>
                <NumberInput className="input tnum h-9 px-1 text-center" value={w[i]} aria-label={`${m} weight`}
                  onChange={(v) => onChange(w.map((x, j) => (j === i ? v ?? 0 : x)))} />
                <span className="tnum block text-[11px] text-ink2">{eur(scaled(i))}</span>
              </label>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {id && <button type="button" className="btn-outline h-8 text-xs" disabled={busy} onClick={suggest}>Suggest from the past</button>}
            <span className="text-xs text-muted">{fund
              ? 'Weights average to 1.00 when saved. A fund still puts the same amount aside every month; the euros are what the forecast expects it to spend.'
              : 'Weights average to 1.00 when saved; the euros under each are what that month gets.'}</span>
          </div>
          {sugg && <p className={sugg.enough ? 'text-xs text-muted' : 'text-xs text-warn'}>{sugg.enough ? `From ${sugg.basis}.` : `${sugg.basis[0].toUpperCase()}${sugg.basis.slice(1)}.`}</p>}
          {err && <p className="text-xs text-bad">{err}</p>}
        </div>
      )}
    </div>
  )
}
