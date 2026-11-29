import { useEffect, useState } from 'react'
import { syncLabel, useSyncing } from '../lib/syncing'
import { Spinner } from './ui'

/** While a bank or broker sync runs — started by you or by opening the app —
 *  a thin moving bar across the top of the screen and a small "Syncing…" pill,
 *  on every page. It waits a moment before showing, so an auto sync the
 *  server skips (one ran recently) doesn't flash. */
export function SyncIndicator({ delay = 300 }: { delay?: number }) {
  const kinds = useSyncing()
  const active = kinds.length > 0
  const [shown, setShown] = useState(false)
  useEffect(() => {
    if (!active) { setShown(false); return }
    const t = setTimeout(() => setShown(true), delay)
    return () => clearTimeout(t)
  }, [active, delay])
  // The live region stays mounted (empty when idle) so screen readers
  // announce the label when it appears.
  return (
    <>
      {shown && <div className="pointer-events-none fixed inset-x-0 top-0 z-[60] h-0.5 overflow-hidden bg-accent/15" aria-hidden>
        <div className="sync-bar h-full w-1/3 rounded-full bg-accent" />
      </div>}
      <div role="status" aria-live="polite"
        className={shown ? 'pointer-events-none fixed left-1/2 z-[60] flex -translate-x-1/2 items-center gap-2 whitespace-nowrap rounded-full border border-line bg-surface px-3 py-1.5 text-xs font-medium text-ink2 shadow-md top-[calc(env(safe-area-inset-top)+3.5rem)] sm:left-auto sm:right-6 sm:top-auto sm:bottom-6 sm:translate-x-0' : 'sr-only'}>
        {shown && <><Spinner className="h-3.5 w-3.5" />{syncLabel(kinds)}</>}
      </div>
    </>
  )
}
