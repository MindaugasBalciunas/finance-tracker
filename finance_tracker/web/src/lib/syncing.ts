import { useSyncExternalStore } from 'react'

/** Which syncs are running right now, app-wide: the auto sync on opening the
 *  app, the Sync tile, the bank inbox and IBKR all report here, so the
 *  indicator shows on every page and a second tap can't start a second run. */
/** all = POST /sync (banks, IBKR and crypto); banks = the inbox; ibkr = IBKR alone. */
export type SyncKind = 'all' | 'banks' | 'ibkr'

const running = new Map<number, SyncKind>()
let snapshot: SyncKind[] = []
let next = 0
const listeners = new Set<() => void>()
const emit = () => { snapshot = [...running.values()]; listeners.forEach((l) => l()) }

/** Marks a sync as running until the promise settles; returns it unchanged. */
export function trackSync<T>(kind: SyncKind, p: Promise<T>): Promise<T> {
  const id = ++next
  running.set(id, kind)
  emit()
  const done = () => { running.delete(id); emit() }
  p.then(done, done)
  return p
}

const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }
const get = () => snapshot

/** The kinds running now (empty when idle). */
export function useSyncing(): SyncKind[] {
  return useSyncExternalStore(subscribe, get, get)
}

/** True while a sync that covers this source runs: POST /sync covers all. */
export function useSyncBusy(kind: SyncKind): boolean {
  const kinds = useSyncing()
  return kind === 'all' ? kinds.length > 0 : kinds.some((k) => k === kind || k === 'all')
}

export function syncLabel(kinds: SyncKind[]): string {
  const has = (k: SyncKind) => kinds.includes(k)
  if (has('all') || (has('banks') && has('ibkr'))) return 'Syncing your accounts…'
  return has('ibkr') ? 'Syncing IBKR…' : 'Syncing banks…'
}
