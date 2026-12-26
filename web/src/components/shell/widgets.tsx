// Ana ekran widget'ları (umbrelOS düzeni): sabit boyutlu, saydam cam kutular; altında etiket.
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import {
  CheckCircle2, Clapperboard, Clock, Cpu, Folder, HardDrive, Images, MemoryStick, MessagesSquare, Share2, ShieldAlert, SquareKanban,
  type LucideIcon,
} from 'lucide-react'
import { api, type Overview } from '../../lib/api'
import { can, useMe } from '../../lib/me'
import { bytes, daysLeft } from '../../lib/format'
import { tasksApi, dueLabel, isOverdue, type MineTask } from '../../lib/tasks'
import { listFiles } from '../../lib/myfiles'
import { useChats, useUnread } from '../../lib/chat'
import type { WidgetKey } from '../../lib/desktop'
import { cn } from '../ui'

function useData<T>(key: string | null, fn: () => Promise<T>, everyMs: number) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState(false)
  const f = useRef(fn); f.current = fn
  const load = useCallback(async () => {
    try { setData(await f.current()); setError(false) } catch { setError(true) }
  }, [])
  useEffect(() => {
    if (!key) return
    load()
    const t = window.setInterval(() => { if (!document.hidden) load() }, everyMs)
    return () => window.clearInterval(t)
  }, [key, everyMs, load])
  return { data, error }
}

// Kutu + altındaki etiket. Kutunun tamamı uygulamayı açar.
function Box({ label, to, children, className }: { label: string; to: string; children: ReactNode; className?: string }) {
  return (
    <div className="flex w-[calc(50%-0.5rem)] flex-col items-center gap-2 sm:w-[17.5rem]">
      <Link to={to} className={cn('cam block h-[8.5rem] w-full overflow-hidden rounded-[1.6rem] p-3 text-white outline-none transition-transform duration-200 hover:scale-[1.02] focus-visible:ring-[3px] focus-visible:ring-white/60 sm:h-[9.25rem]', className)}>
        {children}
      </Link>
      <span className="yazi-golge text-[13px] font-medium text-white/90">{label}</span>
    </div>
  )
}

const Muted = ({ children }: { children: ReactNode }) => <p className="text-sm text-white/70">{children}</p>

// ---------- Dosyalar: dört kısayol ----------

function FilesWidget() {
  const { me } = useMe()
  const tiles: { label: string; icon: LucideIcon; to: string }[] = [
    { label: 'Son', icon: Clock, to: '/dosyalarim?gorunum=son' },
    { label: 'Paylaşılan', icon: Share2, to: '/dosyalarim?gorunum=paylasilan' },
    ...(can(me, 'gallery', 'view') ? [{ label: 'Galeri', icon: Images, to: '/galeri' }] : [{ label: 'Dosyalar', icon: Folder, to: '/dosyalarim' }]),
    ...(can(me, 'media', 'view') ? [{ label: 'Medya', icon: Clapperboard, to: '/medya' }] : [{ label: 'Çöp', icon: Folder, to: '/dosyalarim?gorunum=cop' }]),
  ]
  return (
    <div className="flex w-[calc(50%-0.5rem)] flex-col items-center gap-2 sm:w-[17.5rem]">
      <div className="cam grid h-[8.5rem] w-full grid-cols-2 gap-2 rounded-[1.6rem] p-2.5 sm:h-[9.25rem]">
        {tiles.map((t) => (
          <Link key={t.label} to={t.to} className="cam-ic flex min-w-0 flex-col items-center justify-center gap-1 rounded-2xl px-1 text-[11px] text-white sm:flex-row sm:justify-start sm:gap-2 sm:px-2.5 sm:text-[13px] outline-none hover:bg-white/20 focus-visible:ring-2 focus-visible:ring-white/60">
            <span className="grid size-6 shrink-0 place-items-center rounded-lg sm:size-7 bg-gradient-to-b from-orange-400 to-orange-600 shadow-sm"><t.icon size={15} /></span>
            <span className="max-w-full truncate">{t.label}</span>
          </Link>
        ))}
      </div>
      <span className="yazi-golge text-[13px] font-medium text-white/90">Dosyalar</span>
    </div>
  )
}

// ---------- Depolama ----------

function StorageWidget() {
  const { data, error } = useData('files', () => listFiles({ view: 'recent' }), 120000)
  const u = data?.usage
  const p = u && u.quota > 0 ? (u.used / u.quota) * 100 : 0
  return (
    <Box label="Depolama" to="/dosyalarim" className="flex flex-col p-4">
      <span className="text-xs text-white/70">Depolama</span>
      {!u ? <div className="mt-2"><Muted>{error ? 'Alınamadı' : '…'}</Muted></div> : (
        <>
          <div className="mt-1 flex items-baseline gap-1.5">
            <span className="text-[1.65rem] font-semibold tabular-nums">{bytes(u.used)}</span>
            {u.quota > 0 && <span className="text-sm text-white/65">/ {bytes(u.quota)}</span>}
          </div>
          <div className="mt-auto">
            <div className="mb-2 text-xs text-white/75">{u.quota > 0 ? `${bytes(Math.max(0, u.quota - u.used))} boş` : 'Sınırsız kota'}</div>
            <div className="h-1.5 overflow-hidden rounded-full bg-white/20">
              <div className={cn('h-full rounded-full', p >= 90 ? 'bg-red-400' : 'bg-white')} style={{ width: `${u.quota > 0 ? Math.max(2, Math.min(100, p)) : 4}%` }} />
            </div>
          </div>
        </>
      )}
    </Box>
  )
}

// ---------- Sunucu: canlı kullanım ----------

function Meter({ icon: Icon, label, value, detail }: { icon: LucideIcon; label: string; value: number; detail: string }) {
  const v = Math.max(0, Math.min(100, value || 0))
  const tone = v >= 90 ? 'bad' : v >= 75 ? 'warn' : 'ok'
  return (
    <div className="flex items-center gap-2.5">
      <span className={cn('grid size-7 shrink-0 place-items-center rounded-lg',
        tone === 'bad' ? 'bg-red-500 text-white' : tone === 'warn' ? 'bg-amber-400 text-black/80' : 'bg-white/18 text-white')}>
        <Icon size={14} />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline justify-between gap-2 text-xs leading-none">
          <span className="font-medium text-white/90">{label}</span>
          <span className="truncate tabular-nums text-white/70">{detail}</span>
        </div>
        <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-black/25">
          <div className={cn('h-full rounded-full transition-[width] duration-700',
            tone === 'bad' ? 'bg-red-400' : tone === 'warn' ? 'bg-amber-300' : 'bg-white')} style={{ width: `${Math.max(3, v)}%` }} />
        </div>
      </div>
      <span className={cn('w-9 shrink-0 text-right text-[13px] font-semibold tabular-nums', tone === 'bad' && 'text-red-200')}>{Math.round(v)}%</span>
    </div>
  )
}

function ServerWidget({ ov }: { ov: Overview | null }) {
  const s = ov?.system
  const root = s?.disks?.find((d) => d.mount === '/')
  return (
    <Box label="Canlı kullanım" to="/sistem" className="flex flex-col justify-between px-3.5 py-3">
      {!s ? <div className="m-auto"><Muted>…</Muted></div> : (
        <>
          <Meter icon={Cpu} label="İşlemci" value={s.cpu} detail={`${s.cores} çekirdek`} />
          <Meter icon={MemoryStick} label="Bellek" value={s.memPct} detail={`${bytes(s.memUsed)} / ${bytes(s.memTotal)}`} />
          <Meter icon={HardDrive} label="Disk" value={s.rootDisk} detail={root ? `${bytes(Math.max(0, root.total - root.used))} boş` : ''} />
        </>
      )}
    </Box>
  )
}

// ---------- Uyarılar ----------

function AlertsWidget({ ov, error }: { ov: Overview | null; error: boolean }) {
  const { me } = useMe()
  const rows: { bad: boolean; text: string }[] = []
  if (ov) {
    if (ov.uptime?.down) rows.push({ bad: true, text: `${ov.uptime.down} site erişilemiyor` })
    for (const p of ov.problems ?? []) rows.push({ bad: true, text: `${p.name} çalışmıyor` })
    for (const x of (ov.sites ?? []).filter((x) => x.certExpiry > 0 && daysLeft(x.certExpiry) < 21))
      rows.push({ bad: false, text: `${x.names?.[0] ?? x.file}: SSL bitiyor` })
    const failed = ov.security.failed?.length ?? 0
    if (failed) rows.push({ bad: false, text: `${failed} güvenlik önerisi` })
    if (me.updateAvailable) rows.push({ bad: false, text: `Kokpit ${me.latestVersion} yayında` })
  }
  const bad = rows.some((r) => r.bad)
  return (
    <Box label="Uyarılar" to={bad ? '/sunucu' : '/guvenlik'} className="flex flex-col p-4">
      {!ov ? <Muted>{error ? 'Sunucu durumu alınamadı' : '…'}</Muted> : rows.length === 0 ? (
        <div className="m-auto flex flex-col items-center gap-2 text-center">
          <CheckCircle2 size={30} className="text-emerald-300" />
          <div className="text-sm font-medium">Her şey yolunda</div>
          <div className="text-xs text-white/65">Güvenlik skoru {ov.security.score}</div>
        </div>
      ) : (
        <>
          <div className="mb-2 flex items-center gap-2">
            <ShieldAlert size={18} className={bad ? 'text-red-300' : 'text-amber-200'} />
            <span className="text-sm font-medium">{rows.length} uyarı</span>
          </div>
          <ul className="space-y-1">
            {rows.slice(0, 3).map((r) => (
              <li key={r.text} className="flex items-center gap-2 text-[13px] text-white/90">
                <span className={cn('size-1.5 shrink-0 rounded-full', r.bad ? 'bg-red-400' : 'bg-amber-300')} />
                <span className="truncate">{r.text}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </Box>
  )
}

// ---------- Görevler ----------

function TasksWidget() {
  const { data, error } = useData<MineTask[]>('tasks', () => tasksApi.mine('all'), 120000)
  const open = (data ?? []).filter((t) => !t.completedAt).sort((a, b) => (a.dueAt ?? Infinity) - (b.dueAt ?? Infinity))
  const overdue = open.filter(isOverdue).length
  const next = open[0]
  return (
    <Box label="Görevler" to={next ? `/gorevler?proje=${next.projectId}&gorev=${next.id}` : '/gorevler'} className="flex flex-col p-4">
      <div className="flex items-center gap-2 text-xs text-white/70"><SquareKanban size={14} /> Bana atanan</div>
      {!data ? <div className="mt-2"><Muted>{error ? 'Alınamadı' : '…'}</Muted></div> : (
        <>
          <div className="mt-1 flex items-baseline gap-1.5">
            <span className="text-[1.65rem] font-semibold tabular-nums">{open.length}</span>
            <span className="text-sm text-white/65">açık{overdue ? ` · ${overdue} gecikmiş` : ''}</span>
          </div>
          {next && (
            <div className="cam-ic mt-auto flex items-center gap-2 rounded-xl px-2.5 py-1.5 text-[13px]">
              <span className="min-w-0 flex-1 truncate">{next.title}</span>
              {next.dueAt && <span className={cn('shrink-0 text-xs', isOverdue(next) ? 'text-amber-200' : 'text-white/65')}>{dueLabel(next.dueAt)}</span>}
            </div>
          )}
        </>
      )}
    </Box>
  )
}

// ---------- Sohbet ----------

function ChatWidget() {
  const { list } = useChats()
  const { total, chats } = useUnread()
  const recent = [...(list ?? [])].filter((c) => !c.hidden).sort((a, b) => (chats[b.id] ?? 0) - (chats[a.id] ?? 0) || b.updatedAt - a.updatedAt).slice(0, 2)
  return (
    <Box label="Sohbet" to="/sohbet" className="flex flex-col p-4">
      <div className="flex items-center gap-2 text-xs text-white/70"><MessagesSquare size={14} /> Okunmamış</div>
      <span className="mt-1 text-[1.65rem] font-semibold tabular-nums">{total}</span>
      <div className="mt-auto space-y-1">
        {recent.map((c) => (
          <div key={c.id} className="flex items-center gap-2 text-[13px]">
            <span className="min-w-0 flex-1 truncate text-white/85">{c.name}</span>
            {(chats[c.id] ?? 0) > 0 && !c.muted && <span className="rounded-full bg-white/90 px-1.5 text-[11px] font-semibold text-black tabular-nums">{chats[c.id]}</span>}
          </div>
        ))}
      </div>
    </Box>
  )
}

export function Widgets({ ids }: { ids: WidgetKey[] }) {
  const needOv = ids.includes('alerts') || ids.includes('server')
  const ov = useData<Overview>(needOv ? 'ov' : null, () => api.get<Overview>('/api/overview'), 30000)
  if (!ids.length) return null
  return (
    <div className="flex flex-wrap justify-center gap-x-4 gap-y-5 sm:gap-x-5">
      {ids.map((id) => {
        switch (id) {
          case 'files': return <FilesWidget key={id} />
          case 'storage': return <StorageWidget key={id} />
          case 'server': return <ServerWidget key={id} ov={ov.data} />
          case 'alerts': return <AlertsWidget key={id} ov={ov.data} error={ov.error} />
          case 'tasks': return <TasksWidget key={id} />
          case 'chat': return <ChatWidget key={id} />
        }
      })}
    </div>
  )
}
