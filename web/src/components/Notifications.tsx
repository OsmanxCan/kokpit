// Üst çubuktaki bildirim zili: çalışma alanı bildirimleri (sadece panel içi).
// Çalışma alanı hazır değilse görünmez. Dakikada bir yenilenir, sekme gizliyken beklenir.
import { useCallback, useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Bell, CheckCheck } from 'lucide-react'
import { api, type NotificationT, type NotificationsResp } from '../lib/api'
import { ago } from '../lib/format'
import { useMe } from '../lib/me'
import { cn, toast } from './ui'

export function NotificationBell() {
  const { me } = useMe()
  const ready = !!me.workspace?.ready
  const [data, setData] = useState<NotificationsResp | null>(null)
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const nav = useNavigate()

  const load = useCallback(async () => {
    try { setData(await api.get<NotificationsResp>('/api/notifications')) } catch { /* sessizce geç: zil kritik değil */ }
  }, [])

  useEffect(() => {
    if (!ready) return
    load()
    const t = window.setInterval(() => { if (!document.hidden) load() }, 60000)
    return () => window.clearInterval(t)
  }, [ready, load])

  useEffect(() => {
    if (!open) return
    const out = (e: MouseEvent) => { if (!ref.current?.contains(e.target as Node)) setOpen(false) }
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    document.addEventListener('mousedown', out)
    window.addEventListener('keydown', esc)
    return () => { document.removeEventListener('mousedown', out); window.removeEventListener('keydown', esc) }
  }, [open])

  // Sunucu çalışma alanının hazır olmadığını söylüyorsa (ready: false) zil gizlenir
  if (!ready || data?.ready === false) return null
  const items = data?.items ?? []
  const unread = data?.unread ?? 0

  async function mark(body: { ids?: number[]; all?: boolean }) {
    try {
      await api.post('/api/notifications/read', body)
      load()
    } catch (e) { toast.err((e as Error).message) }
  }

  function openItem(n: NotificationT) {
    if (!n.readAt) mark({ ids: [n.id] })
    if (n.link && n.link.startsWith('/') && !n.link.startsWith('//')) {
      setOpen(false)
      nav(n.link)
    }
  }

  return (
    <div ref={ref} className="relative">
      <button onClick={() => setOpen((o) => !o)} aria-label={unread ? `Bildirimler, ${unread} okunmamış` : 'Bildirimler'} aria-expanded={open}
        className="relative inline-flex size-8 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
        <Bell size={16} />
        {unread > 0 && (
          <span className="absolute -right-0.5 -top-0.5 grid h-4 min-w-4 place-items-center rounded-full bg-destructive px-1 text-[10px] font-semibold leading-none text-white">
            {unread > 99 ? '99+' : unread}
          </span>
        )}
      </button>
      {open && (
        <div role="dialog" aria-label="Bildirimler"
          className="sayfa-gir fixed inset-x-2 top-14 z-50 rounded-xl border bg-popover shadow-lg sm:absolute sm:inset-x-auto sm:right-0 sm:top-full sm:mt-2 sm:w-96">
          <div className="flex items-center justify-between gap-2 border-b px-4 py-2.5">
            <span className="text-sm font-semibold">Bildirimler</span>
            {unread > 0 && (
              <button onClick={() => mark({ all: true })} className="inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-xs text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
                <CheckCheck size={14} /> Tümünü okundu say
              </button>
            )}
          </div>
          {items.length === 0 ? (
            <div className="px-4 py-10 text-center text-sm text-muted-foreground">Bildirim yok. Yeni bir şey olduğunda burada görünür.</div>
          ) : (
            <ul className="max-h-[min(28rem,70dvh)] divide-y overflow-y-auto">
              {items.map((n) => (
                <li key={n.id}>
                  <button onClick={() => openItem(n)} className={cn('flex w-full items-start gap-3 px-4 py-3 text-left hover:bg-accent/60 cursor-pointer', !n.readAt && 'bg-muted/40')}>
                    <span className={cn('mt-1.5 size-2 shrink-0 rounded-full', n.readAt ? 'bg-transparent' : 'bg-info')} aria-hidden />
                    <span className="grid min-w-0 flex-1 gap-0.5">
                      <span className={cn('text-sm', !n.readAt && 'font-medium')}>{n.title}</span>
                      {n.body && <span className="line-clamp-2 text-[13px] text-muted-foreground">{n.body}</span>}
                      <span className="text-xs text-muted-foreground">{ago(n.createdAt)}</span>
                    </span>
                    {!n.readAt && <span className="sr-only">okunmamış</span>}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  )
}
