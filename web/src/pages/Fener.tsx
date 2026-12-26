// Dosya Feneri (1.3): diskte ne, nerede, ne kadar yer kaplıyor. Sadece yönetici.
import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import {
  ChevronRight, File as FileIcon, FolderOpen, Folder, HardDrive, Lightbulb, LoaderCircle, RefreshCw, Search, Square, Trash2, Unplug, AlertCircle,
} from 'lucide-react'
import { api } from '../lib/api'
import { inApp } from '../lib/app'
import { usePoll } from '../lib/hooks'
import { bytes, dateTime } from '../lib/format'
import { Button, Card, ConfirmButton, ErrorBox, Loading, Tag, cn, toast } from '../components/ui'

interface Target { root: string; rel: string; deletable: boolean }
interface Disk { mount: string; fstype: string; total: number; used: number; free: number }
interface Progress { files: number; dirs: number; bytes: number; current: string }
interface Status {
  state: 'idle' | 'running' | 'done' | 'error'; root?: string; started?: number; finished?: number
  progress?: Progress; error?: string; size?: number; files?: number; errors?: number; skipped?: string[]
}
interface DirItem { name: string; path: string; size: number; files: number; mtime: number; mount?: boolean; error?: string; target?: Target }
interface FileItem { name: string; path: string; size: number; mtime: number; target?: Target }
interface DirResp {
  path: string; name: string; size: number; files: number; parent?: string; root: string; error?: string; target?: Target
  dirs: DirItem[]; fileList: FileItem[]; otherFiles: { count: number; size: number }
}
interface TypeItem { type: string; size: number; count: number }
interface Insight { id: string; title: string; desc: string; size: number; path?: string; action?: string }

const typeNames: Record<string, string> = {
  video: 'Video', gorsel: 'Görsel', ses: 'Ses', arsiv: 'Arşiv ve paket', belge: 'Belge', veri: 'Veritabanı ve yedek', kod: 'Kod',
  program: 'Program ve kütüphane', bagimlilik: 'Bağımlılıklar (node_modules…)', docker: 'Docker', log: 'Log', onbellek: 'Önbellek', diger: 'Diğer',
}
const palette = [210, 150, 25, 285, 55, 190, 330, 100, 250, 0, 170, 70]
const color = (i: number, l = 0.68) => `oklch(${l} 0.13 ${palette[i % palette.length]})`

type Tab = 'klasor' | 'buyuk' | 'tur' | 'oneri'

export function Fener() {
  const { data, reload, error } = usePoll<{ status: Status; disks: Disk[] }>('/api/fener', 4000)
  const [tab, setTab] = useState<Tab>('klasor')
  const [path, setPath] = useState<string | null>(null)
  const [mount, setMount] = useState<string>('/')
  const [epoch, setEpoch] = useState(0) // tarama bitince alt listeleri yenile
  const prev = useRef<string>('')

  const st = data?.status
  const running = st?.state === 'running'
  useEffect(() => {
    if (!st) return
    if (prev.current === 'running' && st.state === 'done') { setEpoch((x) => x + 1); setPath(null) }
    prev.current = st.state
  }, [st])
  // tarama sürerken daha sık yenile
  useEffect(() => {
    if (!running) return
    const t = window.setInterval(reload, 800)
    return () => window.clearInterval(t)
  }, [running, reload])

  if (error && !data) return <ErrorBox>{error}</ErrorBox>
  if (!data || !st) return <Loading />
  const disks = data.disks
  const disk = disks.find((d) => d.mount === (st.root && st.state !== 'idle' ? st.root : mount)) ?? disks.find((d) => d.mount === '/') ?? disks[0]

  async function scan(root: string) {
    try { await api.post('/api/fener/scan', { root }); reload() } catch (e) { toast.err((e as Error).message) }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold tracking-tight">Dosya Feneri</h1>
          <p className="text-sm text-muted-foreground">Diskte ne, nerede, ne kadar yer kaplıyor. Klasörlere tıklayarak içine in.</p>
        </div>
        {!running && (
          <Button variant="default" onClick={() => scan(disk?.mount ?? '/')}>
            {st.state === 'done' ? <><RefreshCw size={15} /> Yeniden tara</> : <><Search size={15} /> Diski tara</>}
          </Button>
        )}
      </div>

      {disks.length > 1 && !running && (
        <div className="flex flex-wrap gap-1.5" role="tablist" aria-label="Disk">
          {disks.map((d) => (
            <button key={d.mount} role="tab" aria-selected={disk?.mount === d.mount} onClick={() => setMount(d.mount)}
              className={cn('h-8 rounded-full border px-3 text-xs font-medium cursor-pointer', disk?.mount === d.mount ? 'border-foreground/30 bg-muted' : 'text-muted-foreground hover:bg-muted/60')}>
              {d.mount}
            </button>
          ))}
        </div>
      )}
      {disk && <DiskBar d={disk} scanned={st.state === 'done' && st.root === disk.mount ? st.size : undefined} />}

      {running && st.progress && <Scanning p={st.progress} started={st.started} />}
      {st.state === 'error' && <ErrorBox>Tarama başarısız: {st.error}</ErrorBox>}
      {st.state === 'idle' && (
        <Card className="flex flex-col items-center gap-3 px-6 py-10 text-center">
          <img src="/ikon/fener.svg" alt="" className="size-16" />
          <div className="text-base font-medium">Henüz tarama yapılmadı</div>
          <p className="max-w-md text-sm text-muted-foreground">Tarama diskteki bütün klasörleri gezip boyutlarını ölçer; birkaç saniye ile birkaç dakika sürebilir ve dosyaların içeriğini açmaz. Öneriler sekmesi taramasız da çalışır.</p>
          <div className="flex gap-2">
            <Button variant="default" onClick={() => scan(disk?.mount ?? '/')}><Search size={15} /> {disk?.mount ?? '/'} diskini tara</Button>
            <Button variant="outline" onClick={() => setTab('oneri')}><Lightbulb size={15} /> Öneriler</Button>
          </div>
        </Card>
      )}

      {(st.state === 'done' || tab === 'oneri') && (
        <>
          <div className="flex gap-1 overflow-x-auto border-b" role="tablist">
            {([['klasor', 'Klasörler'], ['buyuk', 'En büyük dosyalar'], ['tur', 'Türler'], ['oneri', 'Öneriler']] as [Tab, string][]).map(([id, label]) => (
              <button key={id} role="tab" aria-selected={tab === id} onClick={() => setTab(id)} disabled={st.state !== 'done' && id !== 'oneri'}
                className={cn('-mb-px shrink-0 border-b-2 px-3 py-2 text-sm cursor-pointer disabled:opacity-40 disabled:cursor-default',
                  tab === id ? 'border-primary font-medium text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground')}>
                {label}
              </button>
            ))}
          </div>
          {st.state === 'done' && st.finished && tab !== 'oneri' && (
            <p className="text-xs text-muted-foreground">
              {st.root} · {bytes(st.size ?? 0)} · {(st.files ?? 0).toLocaleString('tr-TR')} dosya · {dateTime(st.finished)}
              {(st.errors ?? 0) > 0 && ` · ${st.errors} klasör okunamadı`}
              {(st.skipped?.length ?? 0) > 0 && ` · başka diskler atlandı: ${st.skipped!.slice(0, 3).join(', ')}${st.skipped!.length > 3 ? '…' : ''}`}
            </p>
          )}
          {tab === 'klasor' && st.state === 'done' && <Folders key={epoch} path={path} onPath={setPath} />}
          {tab === 'buyuk' && st.state === 'done' && <TopFiles key={epoch} onOpenDir={(p) => { setPath(p); setTab('klasor') }} />}
          {tab === 'tur' && st.state === 'done' && <Types key={epoch} total={st.size ?? 0} />}
          {tab === 'oneri' && <Insights key={epoch} />}
        </>
      )}
    </div>
  )
}

function DiskBar({ d, scanned }: { d: Disk; scanned?: number }) {
  // df ile aynı hesap: ext4'ün root için ayırdığı alan (genelde %5) dolu sayılmaz
  const used = d.used
  const p = used + d.free ? (used / (used + d.free)) * 100 : 0
  return (
    <Card className="p-4">
      <div className="mb-2 flex flex-wrap items-baseline gap-x-2 text-sm">
        <HardDrive size={15} className="self-center text-muted-foreground" />
        <span className="font-medium">{d.mount}</span>
        <span className="text-muted-foreground">%{Math.round(p)} ({bytes(used)} / {bytes(d.total)}) dolu</span>
        <span className={cn('ml-auto font-medium tabular-nums', p >= 90 ? 'text-destructive' : p >= 75 ? 'text-warning' : '')}>{bytes(d.free)} boş</span>
      </div>
      <div className="h-2.5 overflow-hidden rounded-full bg-muted">
        <div className={cn('h-full rounded-full', p >= 90 ? 'bg-destructive' : p >= 75 ? 'bg-warning' : 'bg-primary')} style={{ width: `${Math.max(1, p)}%` }} />
      </div>
      {scanned !== undefined && Math.abs(scanned - used) > used * 0.1 && (
        <p className="mt-2 text-xs text-muted-foreground">
          Taramada bulunan {bytes(scanned)}, diskte görünen {bytes(used)}. Fark genellikle silinmiş ama hâlâ bir program tarafından açık tutulan dosyalardan (örneğin büyük bir log) veya sistemin ayırdığı alandan gelir; ilgili servisi yeniden başlatmak alanı geri verir.
        </p>
      )}
    </Card>
  )
}

function Scanning({ p, started }: { p: Progress; started?: number }) {
  const secs = started ? Math.max(0, Math.round(Date.now() / 1000 - started)) : 0
  return (
    <Card className="p-4">
      <div className="flex items-center gap-3">
        <LoaderCircle size={18} className="shrink-0 animate-spin text-brand" />
        <div className="min-w-0 flex-1">
          <div className="text-sm font-medium">Taranıyor… <span className="font-normal text-muted-foreground tabular-nums">{p.files.toLocaleString('tr-TR')} dosya · {bytes(p.bytes)} · {secs} sn</span></div>
          <div className="truncate font-mono text-xs text-muted-foreground" title={p.current}>{p.current}</div>
        </div>
        <Button variant="outline" size="sm" onClick={() => api.post('/api/fener/cancel').catch(() => {})}><Square size={13} /> Durdur</Button>
      </div>
    </Card>
  )
}

// ---------------------------------------------------------------- klasörler

interface Box { key: string; label: string; size: number; i: number; dir?: DirItem; other?: boolean }
interface Rect { x: number; y: number; w: number; h: number; b: Box }

// Squarified treemap: kutuları olabildiğince kareye yakın yerleştirir.
function squarify(items: Box[], W: number, H: number): Rect[] {
  const total = items.reduce((s, b) => s + b.size, 0)
  if (!total || !W || !H) return []
  const scale = (W * H) / total
  const nodes = items.map((b) => ({ b, a: b.size * scale }))
  const out: Rect[] = []
  let x = 0, y = 0, w = W, h = H
  let row: typeof nodes = []
  const worst = (r: typeof nodes, side: number) => {
    const s = r.reduce((t, n) => t + n.a, 0)
    let max = 0, min = Infinity
    for (const n of r) { max = Math.max(max, n.a); min = Math.min(min, n.a) }
    return Math.max((side * side * max) / (s * s), (s * s) / (side * side * min))
  }
  const layout = (r: typeof nodes) => {
    const s = r.reduce((t, n) => t + n.a, 0)
    if (w >= h) {
      const cw = s / h
      let cy = y
      for (const n of r) { const ch = n.a / cw; out.push({ x, y: cy, w: cw, h: ch, b: n.b }); cy += ch }
      x += cw; w -= cw
    } else {
      const ch = s / w
      let cx = x
      for (const n of r) { const cw = n.a / ch; out.push({ x: cx, y, w: cw, h: ch, b: n.b }); cx += cw }
      y += ch; h -= ch
    }
  }
  for (const n of nodes) {
    const side = Math.min(w, h)
    if (!row.length || worst([...row, n], side) <= worst(row, side)) row.push(n)
    else { layout(row); row = [n] }
  }
  if (row.length) layout(row)
  return out
}

function Treemap({ boxes, onOpen }: { boxes: Box[]; onOpen: (d: DirItem) => void }) {
  const ref = useRef<HTMLDivElement>(null)
  const [size, setSize] = useState({ w: 0, h: 0 })
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const ro = new ResizeObserver(() => setSize({ w: el.clientWidth, h: el.clientHeight }))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const rects = useMemo(() => squarify(boxes.filter((b) => b.size > 0), size.w, size.h), [boxes, size])
  return (
    <div ref={ref} className="relative h-56 w-full overflow-hidden rounded-xl bg-muted sm:h-72" role="img" aria-label="Klasör boyutları haritası">
      {rects.map((r) => {
        const big = r.w > 70 && r.h > 34
        const clickable = !!r.b.dir && !r.b.dir.mount && !r.b.dir.error && r.b.dir.size > 0
        return (
          <button key={r.b.key} type="button" disabled={!clickable} onClick={() => r.b.dir && onOpen(r.b.dir)}
            title={`${r.b.label} · ${bytes(r.b.size)}`}
            style={{ left: r.x, top: r.y, width: r.w, height: r.h, background: r.b.other ? 'var(--muted-foreground)' : color(r.b.i), opacity: r.b.other ? 0.35 : 1 }}
            className="absolute overflow-hidden border border-background/70 p-1.5 text-left text-[11px] leading-tight text-black/80 transition-[filter] enabled:hover:brightness-110 enabled:cursor-pointer disabled:cursor-default">
            {big && <><div className="truncate font-semibold">{r.b.label}</div><div className="truncate opacity-80 tabular-nums">{bytes(r.b.size)}</div></>}
          </button>
        )
      })}
    </div>
  )
}

function filesLink(t: Target, isFile: boolean) {
  const rel = isFile ? t.rel.replace(/\/[^/]*$/, '') || '/' : t.rel
  return `/dosyalar?kok=${encodeURIComponent(t.root)}&yol=${encodeURIComponent(rel)}`
}

function Folders({ path, onPath }: { path: string | null; onPath: (p: string) => void }) {
  const url = '/api/fener/dir' + (path ? `?path=${encodeURIComponent(path)}` : '')
  const { data, error, reload } = usePoll<DirResp>(url, 0)
  if (error && !data) return <ErrorBox>{error}</ErrorBox>
  if (!data) return <Loading />
  const d = data

  const crumbs: { name: string; path: string }[] = []
  {
    const root = d.root
    crumbs.push({ name: root, path: root })
    if (d.path !== root) {
      const rest = d.path.slice(root === '/' ? 1 : root.length + 1).split('/')
      let acc = root === '/' ? '' : root
      for (const part of rest) { acc += '/' + part; crumbs.push({ name: part, path: acc }) }
    }
  }
  const ownSize = d.fileList.reduce((s, f) => s + f.size, 0) + d.otherFiles.size
  const boxes: Box[] = [
    ...d.dirs.map((x, i) => ({ key: x.path, label: x.name, size: x.size, i, dir: x })),
    ...(ownSize > 0 ? [{ key: '__files', label: 'Bu klasördeki dosyalar', size: ownSize, i: 0, other: true }] : []),
  ]
  type Row = { kind: 'dir'; x: DirItem; i: number } | { kind: 'file'; x: FileItem }
  const rows: Row[] = [...d.dirs.map((x, i) => ({ kind: 'dir' as const, x, i })), ...d.fileList.map((x) => ({ kind: 'file' as const, x }))]
    .sort((a, b) => b.x.size - a.x.size)

  async function del(p: string) {
    try { await api.post('/api/fener/delete', { path: p }); toast.ok('Silindi'); reload() } catch (e) { toast.err((e as Error).message) }
  }

  return (
    <div className="space-y-3">
      <nav aria-label="Konum" className="flex flex-wrap items-center gap-0.5 text-sm">
        {crumbs.map((c, i) => (
          <span key={c.path} className="flex items-center">
            {i > 0 && <ChevronRight size={14} className="text-muted-foreground" />}
            {i === crumbs.length - 1
              ? <span className="px-1.5 py-0.5 font-medium">{c.name}</span>
              : <button onClick={() => onPath(c.path)} className="rounded px-1.5 py-0.5 text-muted-foreground hover:bg-muted hover:text-foreground cursor-pointer">{c.name}</button>}
          </span>
        ))}
        <span className="ml-2 text-xs text-muted-foreground tabular-nums">{bytes(d.size)} · {d.files.toLocaleString('tr-TR')} dosya</span>
      </nav>
      {d.error && <p className="text-sm text-destructive">Bu klasör okunamadı: {d.error}</p>}
      <Treemap boxes={boxes} onOpen={(x) => onPath(x.path)} />
      <Card className="overflow-hidden">
        <ul className="divide-y">
          {rows.map((r) => {
            const pct = d.size ? (r.x.size / d.size) * 100 : 0
            const t = r.x.target
            const isDir = r.kind === 'dir'
            const dir = isDir ? (r.x as DirItem) : null
            const open = isDir && !dir!.mount && !dir!.error && dir!.size > 0
            return (
              <li key={r.x.path} className="flex items-center gap-3 px-3 py-2 sm:px-4">
                <span className="grid size-8 shrink-0 place-items-center rounded-lg" style={{ background: isDir ? color(r.kind === 'dir' ? r.i : 0, 0.9) : 'var(--muted)' }}>
                  {isDir ? <Folder size={15} style={{ color: color(r.kind === 'dir' ? r.i : 0, 0.45) }} /> : <FileIcon size={15} className="text-muted-foreground" />}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    {open
                      ? <button onClick={() => onPath(r.x.path)} className="truncate text-left text-sm font-medium hover:underline cursor-pointer">{r.x.name}</button>
                      : <span className="truncate text-sm">{r.x.name}</span>}
                    {dir?.mount && <Tag><Unplug size={10} /> başka disk</Tag>}
                    {dir?.error && <Tag tone="amber"><AlertCircle size={10} /> {dir.error}</Tag>}
                  </div>
                  <div className="mt-1 flex items-center gap-2">
                    <div className="h-1.5 w-24 overflow-hidden rounded-full bg-muted sm:w-40">
                      <div className="h-full rounded-full" style={{ width: `${Math.max(1, pct)}%`, background: isDir ? color(r.kind === 'dir' ? r.i : 0) : 'var(--muted-foreground)' }} />
                    </div>
                    <span className="text-xs text-muted-foreground tabular-nums">%{pct < 1 ? '<1' : Math.round(pct)}{isDir && ` · ${dir!.files.toLocaleString('tr-TR')} dosya`}</span>
                  </div>
                </div>
                <span className="shrink-0 text-sm font-medium tabular-nums">{bytes(r.x.size)}</span>
                <div className="flex shrink-0 items-center">
                  {t && !inApp && <Link to={filesLink(t, !isDir)} title="Sunucu dosyalarında aç" aria-label={`${r.x.name}: sunucu dosyalarında aç`} className="grid size-8 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground"><FolderOpen size={15} /></Link>}
                  {t?.deletable && (
                    <ConfirmButton variant="ghost" size="icon" confirmText="Sil" onConfirm={() => del(r.x.path)} aria-label={`${r.x.name} sil`}><Trash2 size={15} /></ConfirmButton>
                  )}
                </div>
              </li>
            )
          })}
          {d.otherFiles.count > 0 && (
            <li className="px-4 py-2 text-xs text-muted-foreground">ve {d.otherFiles.count.toLocaleString('tr-TR')} küçük dosya daha · {bytes(d.otherFiles.size)}</li>
          )}
          {rows.length === 0 && d.otherFiles.count === 0 && <li className="px-4 py-6 text-center text-sm text-muted-foreground">Bu klasör boş.</li>}
        </ul>
      </Card>
      <p className="text-xs text-muted-foreground">Silme düğmesi sadece Ayarlar → Dosyalar ve terminal bölümünde silme izni verdiğin klasörlerde görünür. Sistem alanları için Öneriler sekmesindeki güvenli temizliği kullan.</p>
    </div>
  )
}

function TopFiles({ onOpenDir }: { onOpenDir: (p: string) => void }) {
  const { data, error, reload } = usePoll<FileItem[]>('/api/fener/top', 0)
  if (error && !data) return <ErrorBox>{error}</ErrorBox>
  if (!data) return <Loading />
  async function del(p: string) {
    try { await api.post('/api/fener/delete', { path: p }); toast.ok('Silindi'); reload() } catch (e) { toast.err((e as Error).message) }
  }
  return (
    <Card className="overflow-hidden">
      <ul className="divide-y">
        {data.map((f) => {
          const dir = f.path.slice(0, f.path.length - f.name.length - 1) || '/'
          return (
            <li key={f.path} className="flex items-center gap-3 px-3 py-2 sm:px-4">
              <FileIcon size={15} className="shrink-0 text-muted-foreground" />
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm">{f.name}</div>
                <button onClick={() => onOpenDir(dir)} className="block max-w-full truncate text-left font-mono text-xs text-muted-foreground hover:text-foreground hover:underline cursor-pointer">{dir}</button>
              </div>
              <span className="hidden shrink-0 text-xs text-muted-foreground sm:block">{dateTime(f.mtime)}</span>
              <span className="shrink-0 text-sm font-medium tabular-nums">{bytes(f.size)}</span>
              {f.target && !inApp && <Link to={filesLink(f.target, true)} title="Sunucu dosyalarında aç" aria-label={`${f.name}: sunucu dosyalarında aç`} className="grid size-8 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground"><FolderOpen size={15} /></Link>}
              {f.target?.deletable && <ConfirmButton variant="ghost" size="icon" confirmText="Sil" onConfirm={() => del(f.path)} aria-label={`${f.name} sil`}><Trash2 size={15} /></ConfirmButton>}
            </li>
          )
        })}
      </ul>
    </Card>
  )
}

function Types({ total }: { total: number }) {
  const { data, error } = usePoll<TypeItem[]>('/api/fener/types', 0)
  if (error && !data) return <ErrorBox>{error}</ErrorBox>
  if (!data) return <Loading />
  const max = data[0]?.size || 1
  return (
    <Card className="p-4">
      <ul className="space-y-3">
        {data.map((t, i) => (
          <li key={t.type}>
            <div className="mb-1 flex items-baseline gap-2 text-sm">
              <span className="min-w-0 truncate font-medium">{typeNames[t.type] ?? t.type}</span>
              <span className="hidden shrink-0 text-xs text-muted-foreground tabular-nums sm:inline">{t.count.toLocaleString('tr-TR')} dosya</span>
              <span className="ml-auto shrink-0 whitespace-nowrap font-medium tabular-nums">{bytes(t.size)}</span>
              <span className="w-10 shrink-0 text-right text-xs text-muted-foreground tabular-nums">%{total ? Math.round((t.size / total) * 100) : 0}</span>
            </div>
            <div className="h-2 overflow-hidden rounded-full bg-muted"><div className="h-full rounded-full" style={{ width: `${(t.size / max) * 100}%`, background: color(i) }} /></div>
          </li>
        ))}
      </ul>
    </Card>
  )
}

function Insights() {
  const { data, error, reload } = usePoll<Insight[]>('/api/fener/insights', 0)
  const [busy, setBusy] = useState('')
  if (error && !data) return <ErrorBox>{error}</ErrorBox>
  if (!data) return <Loading />
  async function clean(id: string) {
    setBusy(id)
    try {
      const r = await api.post<{ output: string; freed: number; error?: string }>('/api/fener/clean', { id })
      if (r.error) toast.err(`${r.error}${r.output ? ': ' + r.output.slice(-200) : ''}`)
      else toast.ok(r.freed > 0 ? `${bytes(r.freed)} boşaldı` : (r.output || 'Temizlendi').split('\n').pop()!)
      reload()
    } catch (e) { toast.err((e as Error).message) } finally { setBusy('') }
  }
  const sorted = [...data].sort((a, b) => Number(!!b.action) - Number(!!a.action) || b.size - a.size)
  if (!sorted.length) return <Card className="p-6 text-center text-sm text-muted-foreground">Temizlenecek belirgin bir şey bulunamadı.</Card>
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {sorted.map((x) => (
        <Card key={x.id} className="flex flex-col gap-2 p-4">
          <div className="flex items-baseline gap-2">
            <span className="text-sm font-medium">{x.title}</span>
            <span className="ml-auto shrink-0 text-base font-semibold tabular-nums">{bytes(x.size)}</span>
          </div>
          <p className="flex-1 text-[13px] text-muted-foreground">{x.desc}</p>
          {x.action && (
            <div>
              <ConfirmButton variant="outline" size="sm" loading={busy === x.id} confirmText="Evet, temizle" onConfirm={() => clean(x.id)}>
                <Trash2 size={14} /> {x.action}
              </ConfirmButton>
            </div>
          )}
        </Card>
      ))}
    </div>
  )
}
