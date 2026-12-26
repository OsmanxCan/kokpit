// Ana ekran (1.1): selamlama, widget'lar ve uygulama ızgarası. Duvar kağıdının üstünde,
// her zaman koyu cam yüzeylerle çizilir ("dark" sarmalayıcı), tema açık olsa bile.
import { useRef, useState, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { ArrowRight, ChevronLeft, ChevronRight, Database, ExternalLink, ImageIcon, LayoutGrid, Pin, PinOff } from 'lucide-react'
import { isAdmin, useMe } from '../lib/me'
import { appAllowed, appOrder, useDesktop, type AppKey } from '../lib/desktop'
import { useUnread } from '../lib/chat'
import { useChatEnabled } from '../components/chat/ChatRuntime'
import { Button, cn } from '../components/ui'
import { useMedia } from '../components/myfiles/common'
import { AppIcon, appDefs } from '../components/shell/apps'
import { Widgets } from '../components/shell/widgets'
import { ContextMenu, useLongPress, type CtxItem, type MenuPos } from '../components/shell/menus'
import { useShell } from '../components/Layout'

function greeting() {
  const h = new Date().getHours()
  if (h >= 5 && h < 11) return 'Günaydın'
  if (h >= 11 && h < 17) return 'İyi günler'
  if (h >= 17 && h < 22) return 'İyi akşamlar'
  return 'İyi geceler'
}

const PER_PAGE_D = 12 // 6 × 2
const PER_PAGE_M = 16 // 4 × 4

export function Apps() {
  const { me } = useMe()
  const { widgets, dock, togglePin } = useDesktop()
  const shell = useShell()
  const nav = useNavigate()
  const chatOn = useChatEnabled()
  const { total: chatUnread } = useUnread()
  const [menu, setMenu] = useState<{ pos: MenuPos; items: CtxItem[] } | null>(null)

  const name = me.displayName || me.username
  const first = name.split(/\s+/)[0]
  const ws = me.workspace ?? { enabled: false, ready: false }
  const admin = isAdmin(me)
  const apps = appOrder.filter((id) => appAllowed(me, id))

  const bgItems: CtxItem[] = [
    { label: 'Duvar kağıdını değiştir', icon: <ImageIcon />, onClick: shell.openWallpaper },
    { label: "Widget'ları düzenle", icon: <LayoutGrid />, onClick: shell.openWidgets },
  ]
  const appItems = (id: AppKey): CtxItem[] => [
    { label: 'Aç', icon: <ExternalLink />, onClick: () => nav(appDefs[id].to) },
    dock.includes(id)
      ? { label: "Dock'tan çıkar", icon: <PinOff />, onClick: () => togglePin(id) }
      : { label: "Dock'a ekle", icon: <Pin />, onClick: () => togglePin(id) },
  ]
  const bgPress = useLongPress((pos) => setMenu({ pos, items: bgItems }))

  return (
    <div
      className="dark flex w-full flex-1 flex-col text-white"
      onContextMenu={(e) => {
        if ((e.target as HTMLElement).closest('a,button,input,textarea,[role=dialog]')) return
        e.preventDefault()
        setMenu({ pos: { x: e.clientX, y: e.clientY }, items: bgItems })
      }}
      {...bgPress.handlers}
    >
      <div className="mx-auto flex w-full max-w-[60rem] flex-1 flex-col">
        <div className="mb-6 mt-4 flex flex-col items-center text-center sm:mb-8 sm:mt-4">
          <LogoMark className="mb-2.5 size-10 sm:size-12" />
          <h1 className="yazi-golge text-[1.9rem] font-bold tracking-tight sm:text-[2.6rem]">{greeting()}, {first}.</h1>
        </div>

        {admin && (!ws.enabled || !ws.ready) && <WorkspaceCard enabled={ws.enabled} />}
        {!admin && ws.enabled && !ws.ready && (
          <p className="cam mx-auto mb-5 max-w-xl rounded-2xl px-4 py-3 text-center text-sm text-white/85">
            Çalışma alanı veritabanına şu an ulaşılamıyor. Bazı uygulamalar bir süre çalışmayabilir.
          </p>
        )}

        <Widgets ids={widgets} />

        <AppPages className="mt-8 sm:mt-10" ids={apps} render={(id) => (
          <AppTile key={id} id={id} badge={id === 'chat' && chatOn ? chatUnread : 0}
            dot={id === 'server' && !!me.updateAvailable}
            onMenu={(pos) => setMenu({ pos, items: appItems(id) })} />
        )} />
      </div>

      <ContextMenu pos={menu?.pos ?? null} items={menu?.items ?? []} onClose={() => setMenu(null)} />
    </div>
  )
}

// Logo: beyaz, duvar kağıdının üstünde
function LogoMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 32 32" aria-hidden className={cn('drop-shadow-[0_2px_10px_rgb(0_0_0/0.3)]', className)}>
      <circle cx="16" cy="16" r="11.5" fill="none" stroke="white" strokeWidth="3.2" strokeDasharray="54 18" strokeLinecap="round" transform="rotate(-90 16 16)" />
      <circle cx="16" cy="16" r="3.6" fill="white" />
    </svg>
  )
}

// Sayfalı uygulama ızgarası: geniş ekranda 6×2, telefonda 4×4. Kaydırarak veya oklarla geçilir.
function AppPages({ ids, render, className }: { ids: AppKey[]; render: (id: AppKey) => ReactNode; className?: string }) {
  const wide = useMedia('(min-width: 640px)')
  const per = wide ? PER_PAGE_D : PER_PAGE_M
  const pages: AppKey[][] = []
  for (let i = 0; i < ids.length; i += per) pages.push(ids.slice(i, i + per))
  const ref = useRef<HTMLDivElement>(null)
  const [page, setPage] = useState(0)
  const go = (i: number) => { const el = ref.current; if (el) el.scrollTo({ left: i * el.clientWidth, behavior: 'smooth' }) }
  return (
    <div className={cn('relative', className)}>
      <div ref={ref} onScroll={(e) => setPage(Math.round(e.currentTarget.scrollLeft / Math.max(1, e.currentTarget.clientWidth)))}
        className="flex snap-x snap-mandatory overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
        {pages.map((p, i) => (
          <ul key={i} className="grid w-full shrink-0 snap-start grid-cols-4 content-start gap-x-2 gap-y-6 px-1 sm:grid-cols-6 sm:gap-x-6 sm:gap-y-6">
            {p.map(render)}
          </ul>
        ))}
      </div>
      {pages.length > 1 && (
        <>
          <button onClick={() => go(page - 1)} disabled={page === 0} aria-label="Önceki sayfa"
            className="cam absolute -left-14 top-1/2 hidden size-9 -translate-y-1/2 place-items-center rounded-full text-white disabled:opacity-0 lg:grid cursor-pointer"><ChevronLeft size={18} /></button>
          <button onClick={() => go(page + 1)} disabled={page === pages.length - 1} aria-label="Sonraki sayfa"
            className="cam absolute -right-14 top-1/2 hidden size-9 -translate-y-1/2 place-items-center rounded-full text-white disabled:opacity-0 lg:grid cursor-pointer"><ChevronRight size={18} /></button>
          <div className="mt-5 flex justify-center gap-1.5">
            {pages.map((_, i) => (
              <button key={i} onClick={() => go(i)} aria-label={`Sayfa ${i + 1}`}
                className={cn('h-1.5 rounded-full transition-all cursor-pointer', i === page ? 'w-4 bg-white' : 'w-1.5 bg-white/45')} />
            ))}
          </div>
        </>
      )}
    </div>
  )
}

function AppTile({ id, badge, dot, onMenu }: { id: AppKey; badge: number; dot: boolean; onMenu: (p: MenuPos) => void }) {
  const app = appDefs[id]
  const lp = useLongPress(onMenu)
  return (
    <li>
      <Link to={app.to}
        onClick={(e) => { if (lp.fired.current) { e.preventDefault(); lp.fired.current = false } }}
        onContextMenu={(e) => { e.preventDefault(); e.stopPropagation(); onMenu({ x: e.clientX, y: e.clientY }) }}
        onPointerDown={(e) => { e.stopPropagation(); lp.handlers.onPointerDown(e) }}
        onPointerMove={lp.handlers.onPointerMove} onPointerUp={lp.handlers.onPointerUp} onPointerCancel={lp.handlers.onPointerCancel}
        className="group flex select-none flex-col items-center gap-2 rounded-2xl p-1 text-center outline-none [-webkit-touch-callout:none] focus-visible:ring-[3px] focus-visible:ring-white/60">
        <span className="relative">
          <AppIcon app={app} className="size-[3.6rem] rounded-[1.05rem] transition-transform duration-200 group-hover:scale-105 group-active:scale-95 sm:size-16 sm:rounded-[1.15rem]" />
          {badge > 0 && <span className="absolute -right-1.5 -top-1.5 min-w-5 rounded-full bg-red-500 px-1.5 text-center text-[11px] font-semibold leading-5 text-white shadow ring-2 ring-black/15 tabular-nums">{badge > 99 ? '99+' : badge}</span>}
          {dot && <span className="absolute -right-0.5 -top-0.5 size-3 rounded-full bg-[var(--brand)] ring-2 ring-black/20" />}
        </span>
        <span className="yazi-golge max-w-full truncate text-xs font-medium text-white sm:text-[13px]">{app.name}</span>
      </Link>
    </li>
  )
}

function WorkspaceCard({ enabled }: { enabled: boolean }) {
  return (
    <div className="cam mx-auto mb-6 flex w-full max-w-2xl flex-col gap-3 rounded-3xl p-4 sm:flex-row sm:items-center sm:gap-4">
      <div className="grid size-10 shrink-0 place-items-center rounded-xl bg-white/12 text-[var(--brand)]"><Database size={18} /></div>
      <div className="min-w-0 flex-1">
        <div className="text-sm font-medium">{enabled ? 'Çalışma alanı veritabanı hazır değil' : 'Çalışma alanı kapalı'}</div>
        <p className="text-[13px] text-white/65">
          {enabled
            ? 'Bir veritabanı seçip kurulumu tamamla. Hazır olana kadar ekip uygulamaları çalışmaz; sunucu paneli etkilenmez.'
            : 'Şu an Kokpit sadece sunucu paneli olarak çalışıyor. Açarsan ekibin Notlar, Görevler ve Sohbet gibi uygulamaları kullanabilir.'}
        </p>
      </div>
      <Link to="/ayarlar?sekme=calisma-alani" className="shrink-0">
        <Button size="sm" className="w-full sm:w-auto">Çalışma alanı <ArrowRight size={14} /></Button>
      </Link>
    </div>
  )
}
