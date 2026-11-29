import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { SyncIndicator } from '../components/SyncIndicator'
import { ToastProvider } from '../components/ui'
import { Inbox } from '../pages/ledger/Inbox'
import { syncLabel, trackSync, type SyncKind } from '../lib/syncing'

// The store is app-wide: settle whatever a test left running.
const pending: (() => void)[] = []
function hold(kind: SyncKind) {
  let done!: () => void
  void trackSync(kind, new Promise<void>((r) => { done = r }))
  pending.push(done)
  return done
}
afterEach(async () => {
  await act(async () => { pending.splice(0).forEach((f) => f()) })
  vi.unstubAllGlobals(); vi.restoreAllMocks()
})

// A bank sync running anywhere in the app — the auto sync on opening it, the
// Sync tile, the inbox, IBKR — shows one indicator until it finishes, and
// goes away when it fails too.
describe('SyncIndicator', () => {
  it('shows while a sync runs and hides when it settles', async () => {
    render(<SyncIndicator delay={0} />)
    expect(screen.getByRole('status')).toHaveTextContent('')

    let finish!: () => void
    await act(async () => { finish = hold('banks') })
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Syncing banks…'))

    await act(async () => { finish() })
    expect(screen.getByRole('status')).toHaveTextContent('')
  })

  it('also hides when the sync fails', async () => {
    render(<SyncIndicator delay={0} />)
    let fail!: () => void
    const p = trackSync('all', new Promise<void>((_, rej) => { fail = () => rej(new Error('bank down')) }))
    p.catch(() => {})
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Syncing your accounts…'))
    await act(async () => { fail() })
    expect(screen.getByRole('status')).toHaveTextContent('')
  })

  it('names what is syncing', () => {
    expect(syncLabel(['ibkr'])).toBe('Syncing IBKR…')
    expect(syncLabel(['banks', 'ibkr'])).toBe('Syncing your accounts…')
  })
})

// The inbox's buttons follow a sync started elsewhere (the auto sync on
// opening the app), so a tap can't start a second bank sync — but an IBKR-only
// sync doesn't block them.
describe('Inbox sync buttons', () => {
  function setup() {
    const calls: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      const path = url.replace(/^.*?api/, '').split('?')[0]
      if (init?.method === 'POST') calls.push(path)
      const out = path === '/bank/inbox' ? [] : path === '/bank/connections' ? [{ id: 1, status: 'authorized', accounts: [] }]
        : path === '/bank/sync' ? { new: 0, auto_linked: 0, merged: 0, fetched: 0, accounts: [] } : []
      return new Response(JSON.stringify(out), { status: 200 })
    }))
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider><MemoryRouter><Inbox /></MemoryRouter></ToastProvider>
      </QueryClientProvider>)
    return calls
  }

  it('waits while the auto sync runs', async () => {
    const calls = setup()
    let finish!: () => void
    await act(async () => { finish = hold('all') })
    const btn = screen.getByRole('button', { name: 'Sync banks' })
    expect(btn).toBeDisabled()
    fireEvent.click(btn)
    expect(calls).not.toContain('/bank/sync')
    await act(async () => { finish() })
    expect(screen.getByRole('button', { name: 'Sync banks' })).toBeEnabled()
  })

  it('is not blocked by an IBKR sync', async () => {
    const calls = setup()
    await act(async () => { hold('ibkr') })
    const btn = screen.getByRole('button', { name: 'Sync banks' })
    expect(btn).toBeEnabled()
    fireEvent.click(btn)
    await waitFor(() => expect(calls).toContain('/bank/sync'))
  })
})
