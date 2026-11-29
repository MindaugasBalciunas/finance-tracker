import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { HashRouter, Navigate, NavLink, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { api, ApiError } from './lib/api'
import { Icon } from './components/Icon'
import { Logo, LogoMark } from './components/Logo'
import { useDemo, usePrefs } from './lib/hooks'
import type { Overview } from './lib/types'
import { SITEMAP } from './lib/sitemap'
import { useExitDemo } from './components/ExitDemo'
import { NotificationsButton } from './components/Notifications'
import { QuickActionsButton, useAutoSync } from './components/QuickActions'
import { SyncIndicator } from './components/SyncIndicator'
import { PullToRefresh } from './components/PullToRefresh'
import { setUsageEnabled, startUsage, trackView } from './lib/usage'
import { hue, Loading, ToastProvider } from './components/ui'
import Lock from './pages/Lock'
import { TxEditorProvider } from './components/TxEditor'

const Home = lazy(() => import('./pages/Home'))
const Ledger = lazy(() => import('./pages/Ledger'))
const Plan = lazy(() => import('./pages/Plan'))
const Wealth = lazy(() => import('./pages/Wealth'))
const Insights = lazy(() => import('./pages/Insights'))
const Assistant = lazy(() => import('./pages/Assistant'))
const Settings = lazy(() => import('./pages/Settings'))
const Connect = lazy(() => import('./pages/Connect'))

const qc = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30_000,
      refetchOnWindowFocus: false,
      retry: (n, e) => !(e instanceof ApiError && e.status < 500) && n < 2,
    },
  },
})

// The card tint of each section, matching the sidebar's colours.
const SECTION_HUE: Record<string, string> = { '': 'var(--hue-home)', ledger: 'var(--hue-ledger)', plan: 'var(--hue-plan)', wealth: 'var(--hue-wealth)',
  insights: 'var(--hue-insights)', ai: 'var(--hue-ai)', settings: 'var(--hue-settings)', connect: 'var(--hue-settings)' }

const NAV = [
  { to: '/', label: 'Home', icon: 'home', color: 'var(--s1)' },
  { to: '/ledger', label: 'Ledger', icon: 'list', color: 'var(--s2)' },
  { to: '/plan', label: 'Plan', icon: 'target', color: 'var(--s3)' },
  { to: '/wealth', label: 'Wealth', icon: 'bank', color: 'var(--s7)' },
  { to: '/insights', label: 'Insights', icon: 'chart', color: 'var(--s5)' },
]
// Each section has its own hue when active (tinted pill on desktop, coloured icon on mobile).
const activeStyle = (color: string) => ({ color: `color-mix(in oklab, ${color} 85%, rgb(var(--ink)))`, background: `color-mix(in oklab, ${color} var(--tint), transparent)` })

/** A sidebar entry: icon + label, or just the icon (with a tooltip) on the rail. */
function SideLink({ to, icon, label, color, collapsed = false, badge = 0 }: { to: string; icon: string; label: string; color: string; collapsed?: boolean; badge?: number }) {
  return (
    <NavLink to={to} end={to === '/'} title={collapsed ? label : undefined} style={({ isActive }) => (isActive ? activeStyle(color) : undefined)}
      className={({ isActive }) => clsx('relative flex h-10 items-center gap-3 rounded-xl text-sm font-medium transition', collapsed ? 'justify-center px-0' : 'px-3', isActive ? '' : 'text-ink2 hover:bg-sunken')}>
      <Icon name={icon} />
      {!collapsed && label}
      {!!badge && (collapsed
        ? <span className="absolute right-1.5 top-1.5 h-2 w-2 rounded-full bg-accent" />
        : <span className="ml-auto rounded-full bg-accent px-1.5 text-[11px] font-semibold text-white">{badge}</span>)}
    </NavLink>
  )
}

/** A section's pages, indented under its entry: every view findable from
 *  the menu, including ones that share a tab (Merchants, Trips, Drift). */
function SubLinks({ section, color }: { section: string; color: string }) {
  const pages = SITEMAP[section]
  if (!pages) return null
  return (
    <div className="mb-1 ml-[1.375rem] flex flex-col border-l border-line pl-2">
      {pages.map((p) => (
        <NavLink key={p.to} to={p.to} end style={({ isActive }) => (isActive ? { color: `color-mix(in oklab, ${color} 85%, rgb(var(--ink)))` } : undefined)}
          className={({ isActive }) => clsx('flex h-10 items-center rounded-lg px-2 text-[13px] sm:h-8 transition', isActive ? 'font-semibold' : 'text-ink2 hover:bg-sunken hover:text-ink')}>
          {p.label}
        </NavLink>
      ))}
    </div>
  )
}

export function applyTheme() {
  let t: string | null = null
  try {
    t = localStorage.getItem('theme')
  } catch {}
  if (t === 'light' || t === 'dark') document.documentElement.dataset.theme = t
  else delete document.documentElement.dataset.theme
  syncThemeColor()
}

// The installed app's status and navigation bars take their colour from
// theme-color: keep it equal to the page background in the theme actually
// shown (a forced light/dark setting beats the system preference).
const darkQuery = typeof window !== 'undefined' && window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null
function syncThemeColor() {
  const forced = document.documentElement.dataset.theme
  const dark = forced ? forced === 'dark' : !!darkQuery?.matches
  const color = dark ? '#0d0d0d' : '#f9f9f7'
  document.querySelectorAll('meta[name="theme-color"]').forEach((m) => m.remove())
  const meta = document.createElement('meta')
  meta.name = 'theme-color'
  meta.content = color
  document.head.appendChild(meta)
}
darkQuery?.addEventListener('change', syncThemeColor)

function Shell() {
  useAutoSync()
  const loc = useLocation()
  const nav = useNavigate()
  // Desktop sidebar: full or icon rail (a per-device choice).
  const [collapsed, setCollapsedState] = useState(() => { try { return localStorage.getItem('nav-collapsed') === '1' } catch { return false } })
  const setCollapsed = (v: boolean) => { setCollapsedState(v); try { localStorage.setItem('nav-collapsed', v ? '1' : '0') } catch {} }
  const [drawer, setDrawer] = useState(false)
  useEffect(() => setDrawer(false), [loc.pathname])
  // --bleed-w: the full width next to the sidebar (minus the page gutters), so
  // a wide table can break out of the page's max width without moving the header.
  const shellRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = shellRef.current
    if (!el) return
    const update = () => {
      const cs = getComputedStyle(el)
      const main = el.querySelector('main')
      const gutter = main ? parseFloat(getComputedStyle(main).paddingLeft) : 16
      const w = el.clientWidth - parseFloat(cs.paddingLeft) - 2 * gutter
      document.documentElement.style.setProperty('--bleed-w', `${Math.max(0, w)}px`)
    }
    update()
    const ro = new ResizeObserver(update)
    ro.observe(el)
    return () => ro.disconnect()
  }, [collapsed])
  const { data: inbox } = useQuery({ queryKey: ['overview'], queryFn: () => api.get<Overview>('/overview'), select: (o) => o?.inbox_open ?? 0 })
  useEffect(() => {
    window.scrollTo(0, 0)
    trackView(loc.pathname)
  }, [loc.pathname])
  const { prefs } = usePrefs()
  const demo = useDemo()
  const exitDemo = useExitDemo()
  useEffect(() => { setUsageEnabled(!prefs.usage_off); startUsage() }, [prefs.usage_off])
  // Bank consent redirect lands on ?code=&state= before the hash.
  useEffect(() => {
    const p = new URLSearchParams(window.location.search)
    if (p.get('code') || p.get('error')) {
      window.history.replaceState(null, '', window.location.pathname + window.location.hash)
      nav('/settings/banks?' + p.toString())
    }
  }, [nav])
  return (
    <div ref={shellRef} className={clsx('min-h-dvh transition-[padding]', collapsed ? 'sm:pl-16' : 'sm:pl-56')}>
      <PullToRefresh />
      <SyncIndicator />
      {/* Desktop sidebar — collapses to an icon rail */}
      <aside className={clsx('fixed inset-y-0 left-0 z-30 hidden flex-col border-r border-line bg-surface transition-[width] sm:flex', collapsed ? 'w-16' : 'w-56')}>
        <div className={clsx('flex h-16 items-center', collapsed ? 'justify-center' : 'justify-between pl-4 pr-2')}>
          {!collapsed && <Logo />}
          <button className="btn-ghost h-9 w-9 px-0" onClick={() => setCollapsed(!collapsed)} aria-label={collapsed ? 'Expand menu' : 'Collapse menu'} title={collapsed ? 'Expand menu' : 'Collapse menu'}>
            {collapsed ? <LogoMark size={28} /> : <Icon name="menu" />}
          </button>
        </div>
        <nav className={clsx('flex min-h-0 flex-1 flex-col gap-0.5 overflow-y-auto', collapsed ? 'px-2' : 'px-3')}>
          {NAV.map((n) => <div key={n.to}>
            <SideLink to={n.to} icon={n.icon} label={n.label} color={n.color} collapsed={collapsed} badge={n.to === '/ledger' ? inbox : 0} />
            {/* The open section lists its pages under it. */}
            {!collapsed && n.to !== '/' && (loc.pathname === n.to || loc.pathname.startsWith(n.to + '/')) && <SubLinks section={n.to} color={n.color} />}
          </div>)}
          <div className="my-2 border-t border-line" />
          <SideLink to="/ai" icon="spark" label="Ask CFO" color="var(--s4)" collapsed={collapsed} />
          <NotificationsButton variant="sidebar" collapsed={collapsed} />
        </nav>
        <div className={clsx('pb-4', collapsed ? 'px-2' : 'px-3')}>
          <SideLink to="/settings" icon="settings" label="Settings" color="var(--s-other)" collapsed={collapsed} />
        </div>
      </aside>

      {/* Mobile top bar with a hamburger menu */}
      <header className="sticky top-0 z-30 flex h-12 items-center justify-between border-b border-line bg-page/90 px-2 backdrop-blur sm:hidden">
        <div className="flex items-center gap-1">
          <button className="btn-ghost h-9 w-9 px-0" onClick={() => setDrawer(true)} aria-label="Open menu"><Icon name="menu" /></button>
          <Logo />
        </div>
        <div className="flex items-center gap-1">
          <NotificationsButton variant="header" />
          <NavLink to="/settings" className="btn-ghost h-9 w-9 px-0" aria-label="Settings"><Icon name="settings" /></NavLink>
        </div>
      </header>
      {drawer && (
        <div className="fixed inset-0 z-50 sm:hidden" role="dialog" aria-modal>
          <div className="absolute inset-0 bg-black/40" onClick={() => setDrawer(false)} />
          <div className="absolute inset-y-0 left-0 flex w-72 max-w-[85vw] flex-col bg-surface shadow-xl">
            <div className="flex h-14 items-center justify-between border-b border-line pl-4 pr-2">
              <Logo />
              <button className="btn-ghost h-9 w-9 px-0" onClick={() => setDrawer(false)} aria-label="Close menu"><Icon name="x" /></button>
            </div>
            <nav className="flex flex-1 flex-col gap-0.5 overflow-y-auto p-3" onClick={() => setDrawer(false)}>
              {/* The phone menu is the site map: every page under its section. */}
              {NAV.map((n) => <div key={n.to}>
                <SideLink to={n.to} icon={n.icon} label={n.label} color={n.color} badge={n.to === '/ledger' ? inbox : 0} />
                <SubLinks section={n.to} color={n.color} />
              </div>)}
              <div className="my-2 border-t border-line" />
              <SideLink to="/ai" icon="spark" label="Ask CFO" color="var(--s4)" />
              <div className="mt-auto" />
              <SideLink to="/settings" icon="settings" label="Settings" color="var(--s-other)" />
            </nav>
          </div>
        </div>
      )}

      {/* One width for every page (no jumps between tabs); wide enough for tables. */}
      {demo.on && (
        <div className="sticky top-12 z-20 flex items-center justify-center gap-3 border-b border-warn/30 bg-warn/15 px-4 py-1.5 text-xs text-ink sm:top-0">
          <Icon name="spark" size={14} className="text-warn" />
          <span><b>Demo mode</b> — fictional data. Your real data is untouched.</span>
          <button className="rounded-md px-2 py-0.5 font-medium text-accent hover:bg-sunken" onClick={exitDemo.exit}>Exit demo</button>
        </div>
      )}
      {/* Cards take the section's hue unless they carry a meaning of their own. */}
      <main className="mx-auto max-w-screen-2xl px-4 pb-28 pt-4 sm:px-6 sm:pt-8 sm:pb-12 lg:px-8" style={hue(SECTION_HUE[loc.pathname.split('/')[1]] ?? 'var(--hue-home)')}>
        <Suspense fallback={<Loading />}>
          <Routes>
            <Route path="/" element={<Home />} />
            <Route path="/ledger/*" element={<Ledger />} />
            <Route path="/plan/*" element={<Plan />} />
            <Route path="/wealth/*" element={<Wealth />} />
            <Route path="/insights/*" element={<Insights />} />
            <Route path="/ai" element={<Assistant />} />
            <Route path="/settings/*" element={<Settings />} />
            <Route path="/connect" element={<Connect />} />
            {/* v1 bookmarks */}
            <Route path="/banking" element={<Navigate to="/settings/banks" replace />} />
            <Route path="/transactions" element={<Navigate to="/ledger" replace />} />
            <Route path="/budget" element={<Navigate to="/plan" replace />} />
            <Route path="/balances" element={<Navigate to="/wealth" replace />} />
            <Route path="/stocks" element={<Navigate to="/wealth/investments" replace />} />
            <Route path="/reports" element={<Navigate to="/insights" replace />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </Suspense>
      </main>

      {/* Mobile tab bar */}
      <nav className="tabbar fixed inset-x-0 bottom-0 z-30 border-t border-line bg-surface/95 backdrop-blur pb-safe sm:hidden">
        <div className="grid grid-cols-6">
          {NAV.flatMap((n, i) => [...(i === 2 ? [<QuickActionsButton key="quick" inboxOpen={inbox ?? 0} />] : []), (
            <NavLink key={n.to} to={n.to} end={n.to === '/'}
              className={({ isActive }) => clsx('relative flex h-14 flex-col items-center justify-center gap-0.5 text-[11px] font-medium', isActive ? 'text-ink' : 'text-muted')}>
              {({ isActive }) => (<>
                <span className="grid h-7 w-12 place-items-center rounded-full transition" style={isActive ? activeStyle(n.color) : undefined}><Icon name={n.icon} size={20} /></span>
                {n.label}
                {n.to === '/ledger' && !!inbox && <span className="absolute right-[22%] top-1.5 rounded-full bg-accent px-1 text-[10px] font-semibold leading-4 text-white">{inbox}</span>}
              </>)}
            </NavLink>
          )])}
        </div>
      </nav>
      {exitDemo.sheet}
    </div>
  )
}

function Gate() {
  const [locked, setLocked] = useState<boolean | null>(null)
  // Opening the app (a new tab, a reopened phone app) asks for the fingerprint
  // again: a session left from before this page load is ended. Refreshing an
  // unlocked page keeps it unlocked, and moving between pages never asks.
  const check = () => {
    if (!unlockedThisLoad && resumedUnlock()) unlockedThisLoad = true
    return api.get<{ enabled: boolean; unlocked: boolean }>('/auth/status').then(async (s) => {
      if (s.enabled && s.unlocked && !unlockedThisLoad) {
        await api.post('/auth/logout').catch(() => {})
        return setLocked(true)
      }
      setLocked(s.enabled && !s.unlocked)
    }).catch(() => setLocked(false))
  }
  const lockNow = () => { unlockedThisLoad = false; clearUnlockMark(); api.post('/auth/logout').catch(() => {}); setLocked(true) }
  useEffect(() => {
    check()
    // Anything that locks kills the mark: it is the one thing that can skip
    // the fingerprint, so it must never outlive the unlocked state.
    const on = () => { unlockedThisLoad = false; clearUnlockMark(); setLocked(true) }
    window.addEventListener('ft:locked', on)
    return () => window.removeEventListener('ft:locked', on)
  }, [])
  // 15 minutes without a tap, key or scroll locks it (the server ends the
  // session at the same time); coming back to a hidden app checks too.
  useEffect(() => {
    if (locked !== false || !unlockedThisLoad) return
    let last = Date.now()
    const touch = () => { last = Date.now() }
    // Keep the mark fresh while the app is in use, so a refresh minutes later
    // is still inside the window the server allows.
    const idle = () => { if (Date.now() - last > IDLE_MS) lockNow(); else markUnlocked() }
    const vis = () => { if (document.visibilityState === 'visible') idle() }
    const evs = ['pointerdown', 'keydown', 'scroll', 'wheel', 'touchstart']
    evs.forEach((e) => window.addEventListener(e, touch, { passive: true }))
    document.addEventListener('visibilitychange', vis)
    const t = window.setInterval(idle, 30_000)
    return () => { evs.forEach((e) => window.removeEventListener(e, touch)); document.removeEventListener('visibilitychange', vis); window.clearInterval(t) }
  }, [locked])
  if (locked === null) return <Loading />
  if (locked) return <Lock onUnlock={() => { unlockedThisLoad = true; markUnlocked(); setLocked(false); qc.invalidateQueries() }} />
  return (
    <TxEditorProvider>
      <Shell />
    </TxEditorProvider>
  )
}

// Unlocked since this page was loaded.
let unlockedThisLoad = false
// Keep equal to auth.IdleTimeout (server/internal/auth/auth.go): the server
// ends the session at the same moment this screen locks.
const IDLE_MS = 15 * 60_000

// When the app was last unlocked, and when the page was last left. Both are
// per-tab (sessionStorage) and only ever let a *reload* back in.
const UNLOCK_MARK = 'ft-unlocked-at'
const LEFT_MARK = 'ft-left-at'
const stamp = (k: string) => { try { sessionStorage.setItem(k, String(Date.now())) } catch {} }
const markUnlocked = () => stamp(UNLOCK_MARK)
const clearUnlockMark = () => { try { sessionStorage.removeItem(UNLOCK_MARK) } catch {} }
// A reload runs this on the way out and is back within a second; a phone that
// parks the app and restores it later is not.
if (typeof window !== 'undefined') window.addEventListener('pagehide', () => stamp(LEFT_MARK))
const RELOAD_GAP_MS = 10_000

/**
 * Does a refresh of an unlocked page stay unlocked? Pulling to refresh (or F5)
 * shouldn't cost a fingerprint, so all of this must hold: this tab was
 * unlocked, inside the idle window the server honours anyway; the page load is
 * a reload (not a fresh open, and not a restored tab, which arrives as
 * back_forward with sessionStorage restored alongside it); and it followed
 * immediately on leaving the last one.
 */
export function resumedUnlock() {
  try {
    const nav = performance.getEntriesByType('navigation')[0] as PerformanceNavigationTiming | undefined
    if (nav?.type !== 'reload') return false
    const at = Number(sessionStorage.getItem(UNLOCK_MARK) ?? 0)
    if (!at || Date.now() - at > IDLE_MS) return false
    const left = Number(sessionStorage.getItem(LEFT_MARK) ?? 0)
    return !!left && Date.now() - left < RELOAD_GAP_MS
  } catch {
    return false
  }
}

export default function App() {
  return (
    <QueryClientProvider client={qc}>
      <ToastProvider>
        <HashRouter>
          <Gate />
        </HashRouter>
      </ToastProvider>
    </QueryClientProvider>
  )
}
