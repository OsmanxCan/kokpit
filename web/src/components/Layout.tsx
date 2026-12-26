// Masaüstü kabuğu (1.1, umbrelOS benzeri): duvar kağıdı, ana ekran üst çubuğu, dock ve
// uygulama penceresi. Eski uzun kenar çubuğu yok; Sunucu'nun sayfaları kendi penceresinde.
import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Link, NavLink, useLocation, useNavigate } from 'react-router-dom'
import {
  ChevronDown, ChevronLeft, Download, ImageIcon, Search, KeyRound, LayoutGrid, LogOut, Monitor, Moon, Pin, PinOff, Settings, Sun, UserRound, X, ExternalLink,
} from 'lucide-react'
import { api } from '../lib/api'
import { isAdmin, useMe } from '../lib/me'
import { getTheme, setTheme, type Theme } from '../lib/theme'
import { appAllowed, appOrder, useDesktop, wallpaperCSS, type AppKey } from '../lib/desktop'
import { useUnread } from '../lib/chat'
import { cn, Menu, MenuItem } from './ui'
import { promptInstall, setBadge, useCanInstall } from '../lib/pwa'
import { closeApp, inApp } from '../lib/app'
import { Avatar } from './people'
import { NotificationBell } from './Notifications'
import { useChatEnabled } from './chat/ChatRuntime'
import { AppIcon, appDefs, appForPath, serverNav, serverPageTitle } from './shell/apps'
import { ContextMenu, WallpaperDialog, WidgetsDialog, type CtxItem, type MenuPos } from './shell/menus'

export function Logo({ size = 28 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" aria-hidden className="shrink-0">
      <rect width="32" height="32" rx="8" className="fill-foreground" />
      <circle cx="16" cy="16" r="8.5" fill="none" stroke="var(--brand)" strokeWidth="2.6" strokeDasharray="40 14" strokeLinecap="round" transform="rotate(-90 16 16)" />
      <circle cx="16" cy="16" r="2.8" className="fill-background" />
    </svg>
  )
}

interface ShellCtx { openWallpaper: () => void; openWidgets: () => void }
const Shell = createContext<ShellCtx>({ openWallpaper: () => {}, openWidgets: () => {} })
export const useShell = () => useContext(Shell)

const themeLabel: Record<Theme, string> = { dark: 'Koyu tema', light: 'Açık tema', system: 'Sistem teması' }
const themeNext: Record<Theme, Theme> = { dark: 'light', light: 'system', system: 'dark' }

function UserMenu({ onLogout, align = 'end' }: { onLogout: () => void; align?: 'start' | 'end' }) {
  const { me } = useMe()
  const nav = useNavigate()
  const shell = useShell()
  const [t, setT] = useState<Theme>(getTheme())
  const ThemeIcon = { dark: Moon, light: Sun, system: Monitor }[t]
  const canInstall = useCanInstall()
  const name = me.displayName || me.username
  const logout = async () => { try { await api.post('/api/auth/logout') } finally { onLogout() } }
  return (
    <Menu align={align} trigger={(open) => (
      <button onClick={open} aria-label="Hesap menüsü" className="grid size-9 place-items-center rounded-full cursor-pointer outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50">
        <Avatar username={me.username} name={name} has={me.avatar} size={32} className="rounded-full bg-black/45 ring-1 ring-white/35 backdrop-blur [&>span]:!text-white" />
      </button>
    )}>
      {(c) => (
        <>
          <div className="px-2 py-1.5 text-sm">
            <div className="truncate font-medium">{name}</div>
            <div className="truncate text-xs text-muted-foreground">@{me.username} · {me.role?.name ?? ''}</div>
          </div>
          <div className="-mx-1 my-1 h-px bg-border" />
          <MenuItem onClick={() => { c(); shell.openWallpaper() }}><ImageIcon size={16} /> Duvar kağıdı</MenuItem>
          <MenuItem onClick={() => { c(); shell.openWidgets() }}><LayoutGrid size={16} /> Widget'ları düzenle</MenuItem>
          <MenuItem onClick={() => { const n = themeNext[t]; setTheme(n); setT(n) }}><ThemeIcon size={16} /> {themeLabel[t]}</MenuItem>
          <div className="-mx-1 my-1 h-px bg-border" />
          <MenuItem onClick={() => { c(); nav('/ayarlar?sekme=profil') }}><UserRound size={16} /> Profil</MenuItem>
          <MenuItem onClick={() => { c(); nav('/ayarlar?sekme=guvenlik') }}><KeyRound size={16} /> Güvenlik</MenuItem>
          <MenuItem onClick={() => { c(); nav('/ayarlar') }}><Settings size={16} /> Ayarlar</MenuItem>
          {canInstall && <MenuItem onClick={() => { c(); promptInstall() }}><Download size={16} /> Uygulamayı yükle</MenuItem>}
          <div className="-mx-1 my-1 h-px bg-border" />
          <MenuItem onClick={logout}><LogOut size={16} /> Çıkış yap</MenuItem>
        </>
      )}
    </Menu>
  )
}

// Ana ekranın sağ üst köşesi: sunucu adı (yönetici), bildirimler ve profil
function Corner({ onLogout }: { onLogout: () => void }) {
  const { me } = useMe()
  const admin = isAdmin(me)
  return (
    <div className="dark absolute right-3 top-[max(0.75rem,env(safe-area-inset-top))] z-20 flex items-center gap-1.5 text-white sm:right-5">
      {admin && me.hostname && (
        <span className="cam hidden h-9 items-center gap-1.5 rounded-full px-3 text-xs text-white/90 sm:inline-flex">
          <span className="nabiz size-1.5 rounded-full bg-success" /> {me.hostname}
        </span>
      )}
      <span className="zil-cam cam grid size-9 place-items-center rounded-full [&_button]:text-white"><NotificationBell /></span>
      <UserMenu onLogout={onLogout} />
    </div>
  )
}

// ---------- Arama (Ctrl+K) ----------

interface Hit { key: string; label: string; sub: string; to: string; app: AppKey }

function useHits(): Hit[] {
  const { me } = useMe()
  const out: Hit[] = []
  for (const id of appOrder) {
    if (!appAllowed(me, id)) continue
    const d = appDefs[id]
    out.push({ key: id, label: d.name, sub: d.desc, to: d.to, app: id })
  }
  if (isAdmin(me)) for (const g of serverNav) for (const it of g.items) out.push({ key: it.to, label: it.label, sub: `Sunucu · ${g.label}`, to: it.to, app: 'server' })
  out.push(
    { key: 'profil', label: 'Profil', sub: 'Ayarlar', to: '/ayarlar?sekme=profil', app: 'settings' },
    { key: 'guv', label: 'Şifre ve 2FA', sub: 'Ayarlar', to: '/ayarlar?sekme=guvenlik', app: 'settings' },
  )
  return out
}

const fold = (t: string) => t.toLocaleLowerCase('tr').normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/ı/g, 'i')

function Spotlight({ open, onClose }: { open: boolean; onClose: () => void }) {
  const nav = useNavigate()
  const all = useHits()
  const [q, setQ] = useState('')
  const [sel, setSel] = useState(0)
  const hits = q.trim() ? all.filter((h) => fold(h.label + ' ' + h.sub).includes(fold(q.trim()))) : all.filter((h) => h.key === h.app)
  if (!open) return null
  const go = (h?: Hit) => { if (!h) return; onClose(); setQ(''); nav(h.to) }
  return createPortal(
    <div className="fixed inset-0 z-50 flex justify-center bg-black/30 px-4 pt-[12vh]" onMouseDown={() => { onClose(); setQ('') }}>
      <div role="dialog" aria-label="Ara" onMouseDown={(e) => e.stopPropagation()}
        className="dark cam cam-koyu sayfa-gir flex h-fit max-h-[70dvh] w-full max-w-xl flex-col overflow-hidden rounded-3xl text-white">
        <div className="flex items-center gap-3 border-b border-white/10 px-5">
          <Search size={18} className="text-white/60" />
          <input autoFocus value={q} placeholder="Uygulama veya sayfa ara"
            onChange={(e) => { setQ(e.target.value); setSel(0) }}
            onKeyDown={(e) => {
              if (e.key === 'ArrowDown') { e.preventDefault(); setSel((s) => Math.min(s + 1, hits.length - 1)) }
              else if (e.key === 'ArrowUp') { e.preventDefault(); setSel((s) => Math.max(s - 1, 0)) }
              else if (e.key === 'Enter') go(hits[sel])
              else if (e.key === 'Escape') { onClose(); setQ('') }
            }}
            className="h-14 flex-1 bg-transparent text-base outline-none placeholder:text-white/45" />
        </div>
        <ul className="overflow-y-auto p-2">
          {hits.length === 0 && <li className="px-3 py-6 text-center text-sm text-white/55">Sonuç yok</li>}
          {hits.map((h, i) => (
            <li key={h.key}>
              <button onMouseEnter={() => setSel(i)} onClick={() => go(h)}
                className={cn('flex w-full items-center gap-3 rounded-2xl px-3 py-2 text-left cursor-pointer', i === sel && 'bg-white/12')}>
                <AppIcon app={appDefs[h.app]} className="size-8 rounded-[10px]" />
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-medium">{h.label}</span>
                  <span className="block truncate text-xs text-white/55">{h.sub}</span>
                </span>
              </button>
            </li>
          ))}
        </ul>
      </div>
    </div>,
    document.body,
  )
}

// ---------- Dock ----------

function Dock({ active, hiddenOnMobile, onSearch }: { active: AppKey | null; hiddenOnMobile: boolean; onSearch: () => void }) {
  const { me } = useMe()
  const { dock, togglePin } = useDesktop()
  const chatOn = useChatEnabled()
  const { total } = useUnread()
  const nav = useNavigate()
  const [menu, setMenu] = useState<{ pos: MenuPos; items: CtxItem[] } | null>(null)
  const extra = active && !dock.includes(active) ? active : null
  // Uygulama ikonundaki rozet: okunmamış sohbet mesajları
  useEffect(() => { setBadge(chatOn ? total : 0) }, [chatOn, total])

  const item = (id: AppKey) => {
    const app = appDefs[id]
    const badge = id === 'chat' && chatOn ? total : 0
    const dot = id === 'server' && !!me.updateAvailable
    return (
      <li key={id} className="group relative">
        <Link to={app.to} aria-label={app.name} aria-current={active === id ? 'page' : undefined}
          onContextMenu={(e) => {
            e.preventDefault()
            setMenu({ pos: { x: e.clientX, y: e.clientY - 90 }, items: [
              { label: 'Aç', icon: <ExternalLink />, onClick: () => nav(app.to) },
              dock.includes(id)
                ? { label: "Dock'tan çıkar", icon: <PinOff />, onClick: () => togglePin(id) }
                : { label: "Dock'ta tut", icon: <Pin />, onClick: () => togglePin(id) },
            ] })
          }}
          className="dock-ikon relative block select-none rounded-[14px] outline-none [-webkit-touch-callout:none] focus-visible:ring-[3px] focus-visible:ring-white/60">
          <AppIcon app={app} className="size-11 rounded-[13px] sm:size-[3.25rem] sm:rounded-[15px]" />
          {badge > 0 && <span className="absolute -right-1.5 -top-1.5 min-w-[18px] rounded-full bg-red-500 px-1 text-center text-[10px] font-semibold leading-[18px] text-white ring-2 ring-black/20 tabular-nums">{badge > 99 ? '99+' : badge}</span>}
          {dot && <span className="absolute -right-0.5 -top-0.5 size-2.5 rounded-full bg-[var(--brand)] ring-2 ring-black/25" />}
        </Link>
        <span className={cn('absolute -bottom-1.5 left-1/2 size-1 -translate-x-1/2 rounded-full bg-white/90 transition-opacity', active === id ? 'opacity-100' : 'opacity-0')} />
        <span role="tooltip" className="cam cam-koyu pointer-events-none absolute -top-10 left-1/2 hidden -translate-x-1/2 whitespace-nowrap rounded-lg px-2 py-1 text-xs text-white opacity-0 transition-opacity group-hover:opacity-100 md:block">{app.name}</span>
      </li>
    )
  }

  return (
    <nav aria-label="Dock" className={cn('pointer-events-none fixed inset-x-0 bottom-0 z-30 flex-col items-center gap-3 px-2 pb-[max(0.75rem,env(safe-area-inset-bottom))]', hiddenOnMobile ? 'hidden md:flex' : 'flex')}>
      {!active && (
        <button onClick={onSearch} className="dark cam pointer-events-auto flex h-9 items-center gap-2 rounded-full pl-2 pr-3 text-sm text-white/90 hover:bg-white/20 cursor-pointer">
          <span className="grid size-6 place-items-center rounded-full bg-white/20"><Search size={13} /></span>
          Ara
          <kbd className="hidden font-sans text-xs text-white/60 sm:inline">Ctrl K</kbd>
        </button>
      )}
      <ul className="dark cam pointer-events-auto flex max-w-full items-center gap-1.5 overflow-x-auto rounded-[24px] p-2 sm:gap-2.5 [scrollbar-width:none]">
        <li className={cn('group relative', !active && 'hidden')}>
          <Link to="/" aria-label="Ana ekran" aria-current={!active ? 'page' : undefined}
            className="dock-ikon grid size-11 place-items-center rounded-[13px] bg-white/15 text-white ring-1 ring-inset ring-white/20 outline-none focus-visible:ring-[3px] focus-visible:ring-white/60 sm:size-12 sm:rounded-[14px]">
            <LayoutGrid size={22} strokeWidth={1.75} />
          </Link>
          <span className={cn('absolute -bottom-1.5 left-1/2 size-1 -translate-x-1/2 rounded-full bg-white/90', !active ? 'opacity-100' : 'opacity-0')} />
          <span role="tooltip" className="cam cam-koyu pointer-events-none absolute -top-10 left-1/2 hidden -translate-x-1/2 whitespace-nowrap rounded-lg px-2 py-1 text-xs text-white opacity-0 transition-opacity group-hover:opacity-100 md:block">Ana ekran</span>
        </li>
        {dock.length > 0 && <li aria-hidden className={cn('mx-0.5 h-8 w-px bg-white/25', !active && 'hidden')} />}
        {dock.map(item)}
        {extra && <><li aria-hidden className="mx-0.5 h-8 w-px bg-white/20" />{item(extra)}</>}
      </ul>
      <ContextMenu pos={menu?.pos ?? null} items={menu?.items ?? []} onClose={() => setMenu(null)} />
    </nav>
  )
}

// ---------- Uygulama penceresi ----------

function ServerNav({ onPick }: { onPick?: () => void }) {
  const { me } = useMe()
  return (
    <>
      {serverNav.map((g) => (
        <div key={g.label} className="flex flex-col">
          <div className="flex h-8 items-center px-2 text-xs font-medium text-muted-foreground">{g.label}</div>
          {g.items.map((it) => (
            <NavLink key={it.to} to={it.to} onClick={onPick}
              className={({ isActive }) => cn('flex h-8 items-center gap-2 rounded-md px-2 text-sm outline-none [&_svg]:size-4 [&_svg]:shrink-0',
                isActive ? 'bg-accent font-medium text-foreground' : 'text-foreground/80 hover:bg-accent hover:text-foreground')}>
              <it.icon strokeWidth={1.75} />
              <span className="truncate">{it.label}</span>
              {it.to === '/guncellemeler' && me.updateAvailable && <span className="ml-auto size-2 rounded-full bg-brand" />}
            </NavLink>
          ))}
        </div>
      ))}
    </>
  )
}

function AppWindow({ app, children }: { app: AppKey; children: ReactNode }) {
  const loc = useLocation()
  const nav = useNavigate()
  const { me } = useMe()
  const def = appDefs[app]
  const server = app === 'server'
  const page = server ? serverPageTitle(loc.pathname) : undefined
  return (
    <div key={app} role="region" aria-label={def.name}
      className="pencere pencere-gir inset-0 z-20 flex flex-col overflow-hidden text-foreground md:inset-x-3 md:bottom-[5.75rem] md:top-3 md:rounded-[20px] md:border md:border-white/15 md:shadow-[0_30px_80px_-20px_rgb(0_0_0/0.55)] lg:inset-x-6">
      <header className="shrink-0 border-b pt-[env(safe-area-inset-top)] md:pt-0">
        <div className="flex h-13 items-center gap-2 px-2 md:px-3">
          <Link to="/" aria-label="Ana ekrana dön" onClick={(e) => { if (inApp) { e.preventDefault(); closeApp() } }} className="grid size-9 place-items-center rounded-md hover:bg-accent md:hidden"><ChevronLeft size={20} /></Link>
          <AppIcon app={def} className="hidden size-7 rounded-lg md:grid" />
          {server ? (
            <>
              <span className="hidden text-[15px] font-semibold md:inline">{def.name}</span>
              {page && <span className="hidden text-[15px] text-muted-foreground md:inline">/ {page}</span>}
              {/* Telefonda Sunucu'nun sayfaları başlıktaki açılır menüde */}
              <div className="md:hidden">
                <Menu align="start" trigger={(open) => (
                  <button onClick={open} className="flex items-center gap-1 rounded-md px-1.5 py-1 text-[15px] font-semibold hover:bg-accent cursor-pointer">
                    {page ?? def.name} <ChevronDown size={16} className="text-muted-foreground" />
                  </button>
                )}>
                  {(c) => <div className="max-h-[70dvh] overflow-y-auto"><ServerNav onPick={c} /></div>}
                </Menu>
              </div>
            </>
          ) : <h1 className="truncate text-[15px] font-semibold">{def.name}</h1>}
          <div className="ml-auto flex items-center gap-1">
            {server && me.hostname && (
              <span className="hidden items-center gap-1.5 pr-2 text-xs text-muted-foreground lg:inline-flex">
                <span className="nabiz size-1.5 rounded-full bg-success" /> {me.hostname}
              </span>
            )}
            <NotificationBell />
            <button onClick={() => nav('/')} aria-label="Pencereyi kapat" title="Kapat"
              className="hidden size-8 place-items-center rounded-full text-muted-foreground hover:bg-accent hover:text-foreground md:grid cursor-pointer">
              <X size={17} />
            </button>
          </div>
        </div>
      </header>
      <div className="flex min-h-0 flex-1">
        {server && (
          <aside className="hidden w-52 shrink-0 flex-col gap-1 overflow-y-auto border-r p-2 md:flex">
            <ServerNav />
          </aside>
        )}
        <div className="min-w-0 flex-1 overflow-y-auto">
          <div key={loc.pathname} className="flex min-h-full flex-col px-4 py-4 md:py-6 lg:px-6">{children}</div>
        </div>
      </div>
    </div>
  )
}

// ---------- Kabuk ----------

export function Layout({ children, onLogout }: { children: ReactNode; onLogout: () => void }) {
  const loc = useLocation()
  const { wallpaper } = useDesktop()
  const [dlg, setDlg] = useState<'' | 'wallpaper' | 'widgets' | 'search'>('')
  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() === 'k' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); setDlg((d) => (d === 'search' ? '' : 'search')) }
    }
    window.addEventListener('keydown', k)
    return () => window.removeEventListener('keydown', k)
  }, [])
  const app = appForPath(loc.pathname)
  const ctx: ShellCtx = { openWallpaper: () => setDlg('wallpaper'), openWidgets: () => setDlg('widgets') }

  return (
    <Shell.Provider value={ctx}>
      <div aria-hidden className="duvar fixed inset-0 z-0" style={{ background: wallpaperCSS(wallpaper) }} />
      {app ? (
        <AppWindow app={app}>{children}</AppWindow>
      ) : (
        <div className="relative z-10 flex min-h-svh flex-col">
          <Corner onLogout={onLogout} />
          <main className="flex flex-1 flex-col px-4 pb-40 pt-6 lg:px-6">{children}</main>
        </div>
      )}
      {!inApp && <Dock active={app} hiddenOnMobile={!!app} onSearch={() => setDlg('search')} />}
      {!inApp && <Spotlight open={dlg === 'search'} onClose={() => setDlg('')} />}
      <WallpaperDialog open={dlg === 'wallpaper'} onClose={() => setDlg('')} />
      <WidgetsDialog open={dlg === 'widgets'} onClose={() => setDlg('')} />
    </Shell.Provider>
  )
}
