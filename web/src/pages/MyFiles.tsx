// Dosyalarım: her kullanıcının kişisel dosyaları (kota ile), paylaşım, çöp kutusu.
// Telefonda: üstte görünüm çipleri, tek sütun liste veya ızgara, uzun basınca çoklu seçim.
// Geniş ekranda: solda gezinme ve kota, sürükle-bırak ile yükleme.
import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type MouseEvent as RMouseEvent, type PointerEvent as RPointerEvent, type ReactNode } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import {
  ArrowDownAZ, ArrowUpAZ, Check, ChevronLeft, ChevronRight, Clock, Code2, Copy, Download, EllipsisVertical, Eye, Folder, FolderInput,
  FolderOpen, FolderPlus, HardDrive, Info, LayoutGrid, List, Pencil, Plus, RotateCcw, Search, Share2, Trash2, Upload, Users, X,
} from 'lucide-react'
import { ApiError, api } from '../lib/api'
import { bytes, dateTime } from '../lib/format'
import { isAdmin, usePerm, useMe } from '../lib/me'
import {
  downloadItem, filesUrl, isConflict, isForbiddenErr, isPdf, isQuota, QUOTA_HINT, isTextFile, listFiles, type FileItem, type FileListResp, type FilesView,
} from '../lib/myfiles'
import { enqueueUploads, onUploaded } from '../lib/upload'
import { Button, Dialog, ErrorBox, Input, Menu, MenuItem, Sheet, Skeleton, cn, toast } from '../components/ui'
import { FileIcon, NoAccessCard, NotReady, Thumb, kindLabel, useMedia } from '../components/myfiles/common'
import { ConflictDialog, DetailsDialog, FolderPicker, NameDialog, ShareDialog } from '../components/myfiles/dialogs'
import { Viewer } from '../components/myfiles/Viewer'

const viewParam: Record<string, FilesView> = { paylasilan: 'shared', cop: 'trash', son: 'recent' }
const viewSlug: Record<FilesView, string> = { files: '', shared: 'paylasilan', trash: 'cop', recent: 'son' }
const viewTitle: Record<FilesView, string> = { files: 'Dosyalarım', shared: 'Benimle paylaşılanlar', recent: 'Son kullanılanlar', trash: 'Çöp kutusu' }
const viewIcon = { files: HardDrive, shared: Users, recent: Clock, trash: Trash2 }

type SortKey = 'name' | 'size' | 'updated'
type Sort = { key: SortKey; desc: boolean }
const sortLabel: Record<SortKey, string> = { name: 'Ad', size: 'Boyut', updated: 'Değiştirilme' }

function readLS<T>(k: string, d: T): T {
  try { const v = localStorage.getItem(k); return v ? (JSON.parse(v) as T) : d } catch { return d }
}
function writeLS(k: string, v: unknown) { try { localStorage.setItem(k, JSON.stringify(v)) } catch { /* yoksay */ } }

const collator = new Intl.Collator('tr', { numeric: true, sensitivity: 'base' })

function sortItems(items: FileItem[], s: Sort) {
  const dir = s.desc ? -1 : 1
  return [...items].sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
    let c = 0
    if (s.key === 'size') c = a.size - b.size
    else if (s.key === 'updated') c = a.updatedAt - b.updatedAt
    if (c === 0) c = collator.compare(a.name, b.name)
    return c * dir
  })
}

type Conflict = { message: string; retry: () => Promise<void> }
type Picker = { mode: 'move' | 'copy'; items: FileItem[] }

export default function MyFiles() {
  const { me } = useMe()
  const perm = usePerm('files')
  const nav = useNavigate()
  const lg = useMedia('(min-width: 1024px)')
  const [params, setParams] = useSearchParams()
  const view: FilesView = viewParam[params.get('gorunum') ?? ''] ?? 'files'
  const klasor = params.get('klasor')
  const parent = klasor && /^\d+$/.test(klasor) ? Number(klasor) : null
  const dosya = params.get('dosya')

  const [data, setData] = useState<FileListResp | null>(null)
  const [err, setErr] = useState('')
  const [notReady, setNotReady] = useState(false)
  const [noAccess, setNoAccess] = useState(false)
  const [q, setQ] = useState('')
  const [dq, setDq] = useState('')
  const [layout, setLayout] = useState<'list' | 'grid'>(() => readLS('kokpit-dosyalar-gorunum', 'list'))
  const [sort, setSort] = useState<Sort>(() => readLS('kokpit-dosyalar-sira', { key: 'name', desc: false }))
  const [sel, setSel] = useState<Set<number>>(new Set())
  const [selectMode, setSelectMode] = useState(false)
  const [dragging, setDragging] = useState(false)

  // pencereler
  const [actions, setActions] = useState<FileItem | null>(null)
  const [rename, setRename] = useState<FileItem | null>(null)
  const [newFolder, setNewFolder] = useState(false)
  const [picker, setPicker] = useState<Picker | null>(null)
  const [share, setShare] = useState<FileItem | null>(null)
  const [details, setDetails] = useState<FileItem | null>(null)
  const [conflict, setConflict] = useState<Conflict | null>(null)
  const [viewer, setViewer] = useState<{ items: FileItem[]; index: number } | null>(null)
  const [del, setDel] = useState<{ items: FileItem[]; permanent: boolean } | null>(null)
  const [emptyTrash, setEmptyTrash] = useState(false)
  const [plusOpen, setPlusOpen] = useState(false)
  const [moveBlocked, setMoveBlocked] = useState<{ items: FileItem[]; target: number | null } | null>(null)

  const fileInput = useRef<HTMLInputElement>(null)
  const seq = useRef(0)

  // arama: kısa gecikmeyle
  useEffect(() => { const t = window.setTimeout(() => setDq(q.trim()), 300); return () => window.clearTimeout(t) }, [q])

  const load = useCallback(async () => {
    const my = ++seq.current
    try {
      const r = await listFiles({ parent, view: parent !== null && view !== 'trash' ? 'files' : view, q: dq || undefined })
      if (my !== seq.current) return
      setData(r); setErr(''); setNotReady(false); setNoAccess(false)
    } catch (e) {
      if (my !== seq.current) return
      if (e instanceof ApiError && e.status === 503) setNotReady(true)
      else if (e instanceof ApiError && (e.status === 404 || e.status === 403) && parent !== null) setNoAccess(true)
      else setErr((e as Error).message)
    }
  }, [parent, view, dq])

  useEffect(() => { setData(null); load() }, [parent, view]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { load() }, [dq]) // eslint-disable-line react-hooks/exhaustive-deps

  // Görünüm değişince seçim ve arama sıfırlanır
  useEffect(() => { setSel(new Set()); setSelectMode(false) }, [parent, view])
  useEffect(() => { setQ(''); setDq('') }, [view, parent])

  // Bu klasöre bir yükleme bitince listeyi yenile (art arda gelenleri birleştir)
  useEffect(() => {
    let t = 0
    return onUploaded((f) => {
      if (view !== 'files' && view !== 'recent') return
      if (view === 'files' && (f.parentId ?? null) !== parent) return
      window.clearTimeout(t)
      t = window.setTimeout(load, 400)
    })
  }, [parent, view, load])

  const folder = data?.folder ?? null
  const inSharedTree = !!folder && folder.owner !== me.username
  const canWriteHere = perm.edit && view === 'files' && (folder ? folder.canEdit : true) && !dq
  const items = useMemo(() => {
    const list = data?.items ?? []
    return view === 'recent' || view === 'trash' ? list : sortItems(list, sort)
  }, [data, sort, view])
  const selected = useMemo(() => items.filter((f) => sel.has(f.id)), [items, sel])

  const go = (o: { klasor?: number | null; view?: FilesView }) => {
    const p = new URLSearchParams()
    const v = o.view ?? (o.klasor != null ? (inSharedTree || view === 'shared' ? 'shared' : 'files') : view)
    if (v !== 'files' && viewSlug[v] && o.klasor == null) p.set('gorunum', viewSlug[v])
    if (o.klasor != null) p.set('klasor', String(o.klasor))
    setParams(p)
  }

  const canEditItem = (f: FileItem) => perm.edit && f.canEdit && view !== 'trash'
  const ownItem = (f: FileItem) => f.owner === me.username

  // ------------------------------------------------ açma

  const openInCode = (f: FileItem) => {
    const p = new URLSearchParams()
    const parentKnown = f.parentId !== null && (folder?.id === f.parentId || ownItem(f))
    if (parentKnown) p.set('klasor', String(f.parentId))
    p.set('dosya', String(f.id))
    nav(`/kod?${p}`)
  }

  const openFile = (f: FileItem, list: FileItem[] = items) => {
    if (view === 'trash') return setActions(f)
    if (f.isDir) return go({ klasor: f.id })
    if (f.kind === 'image') {
      const imgs = list.filter((x) => x.kind === 'image')
      return setViewer({ items: imgs, index: Math.max(0, imgs.findIndex((x) => x.id === f.id)) })
    }
    if (f.kind === 'video' || f.kind === 'audio') return setViewer({ items: [f], index: 0 })
    if (isPdf(f)) { window.open(filesUrl.content(f.id), '_blank', 'noopener'); return }
    if (isTextFile(f)) return openInCode(f)
    setActions(f)
  }

  // ?dosya=<id>: bildirimden veya bağlantıdan gelen tek dosya
  useEffect(() => {
    if (!dosya || !/^\d+$/.test(dosya)) return
    let alive = true
    api.get<FileItem>(`/api/myfiles/${dosya}`).then((f) => {
      if (!alive) return
      const p = new URLSearchParams(params)
      p.delete('dosya')
      if (f.isDir) p.set('klasor', String(f.id))
      else if (ownItem(f) && f.parentId !== null && !p.get('klasor')) p.set('klasor', String(f.parentId))
      else if (!ownItem(f) && !p.get('klasor')) p.set('gorunum', 'paylasilan')
      setParams(p, { replace: true })
      if (!f.isDir) openFile(f, [f])
    }).catch((e) => {
      if (!alive) return
      if (e instanceof ApiError && e.status === 503) setNotReady(true)
      else setNoAccess(true)
    })
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dosya])

  // ------------------------------------------------ işlemler

  const upload = (files: FileList | File[] | null) => {
    if (!files || !files.length) return
    if (!canWriteHere) { toast.err('Bu klasöre yükleme iznin yok.'); return }
    enqueueUploads(Array.from(files), parent, { folderName: folder?.name ?? 'Dosyalarım' })
  }

  const onDrop = (e: DragEvent) => {
    e.preventDefault()
    setDragging(false)
    const dt = e.dataTransfer
    const files: File[] = []
    let dirs = 0
    for (let i = 0; i < dt.items.length; i++) {
      const it = dt.items[i]
      if (it.kind !== 'file') continue
      const entry = it.webkitGetAsEntry?.()
      if (entry?.isDirectory) { dirs++; continue }
      const f = it.getAsFile()
      if (f) files.push(f)
    }
    if (!dt.items.length) files.push(...Array.from(dt.files))
    if (dirs) toast.err('Klasörler sürükleyerek yüklenemiyor; klasörü açıp içindeki dosyaları seç.')
    upload(files)
  }

  // Taşı / kopyala / geri yükle: çakışan öğeler için "otomatik yeniden adlandır", sahibinin ağacı dışına taşınamayanlar için "kopyala" önerilir.
  // Kota dolarsa (413) kalan öğeler denenmez.
  const runBatch = async (list: FileItem[], fn: (f: FileItem, autoRename: boolean) => Promise<unknown>, okText: string,
    o: { autoRename?: boolean; onForbidden?: (items: FileItem[]) => void } = {}) => {
    const conflicts: FileItem[] = []
    const forbidden: FileItem[] = []
    const errors: string[] = []
    let quota = ''
    for (const f of list) {
      try { await fn(f, !!o.autoRename) } catch (e) {
        if (isConflict(e) && !o.autoRename) conflicts.push(f)
        else if (isForbiddenErr(e) && o.onForbidden) forbidden.push(f)
        else if (isQuota(e)) { quota = (e as Error).message || 'Depolama kotası doldu'; break }
        else errors.push(`${f.name}: ${(e as Error).message}`)
      }
    }
    const ok = list.length - conflicts.length - forbidden.length - errors.length
    if (ok > 0 && !quota) toast.ok(okText.replace('{n}', String(ok)))
    if (quota) toast.err(`${quota}. ${QUOTA_HINT}`)
    if (errors.length) toast.err(errors.slice(0, 3).join('\n'))
    load()
    if (forbidden.length) o.onForbidden?.(forbidden)
    if (conflicts.length) {
      setConflict({
        message: conflicts.length === 1 ? `Hedef klasörde “${conflicts[0].name}” adında bir öğe var.` : `Hedef klasörde aynı adda ${conflicts.length} öğe var.`,
        retry: () => runBatch(conflicts, fn, okText, { ...o, autoRename: true }),
      })
    }
  }

  const copyTo = (list: FileItem[], target: number | null) =>
    runBatch(list, (f) => api.post(`/api/myfiles/${f.id}/copy`, { parentId: target }), list.length === 1 ? 'Kopyalandı' : '{n} öğe kopyalandı')

  const doPick = async (target: number | null) => {
    if (!picker) return
    const list = picker.items
    if (picker.mode === 'move') {
      const moving = list.filter((f) => (f.parentId ?? null) !== target)
      if (!moving.length) return
      await runBatch(moving, (f, autoRename) => api.send('PATCH', `/api/myfiles/${f.id}`, { parentId: target, ...(autoRename ? { autoRename: true } : {}) }),
        moving.length === 1 ? 'Taşındı' : '{n} öğe taşındı', { onForbidden: (items) => setMoveBlocked({ items, target }) })
    } else {
      await copyTo(list, target)
    }
    clearSel()
  }

  // Yeni klasör / yeniden adlandırma: ad çakışırsa otomatik yeniden adlandırma önerilir
  const withConflict = async (run: (autoRename: boolean) => Promise<unknown>, message: string, ok?: string) => {
    try { await run(false); if (ok) toast.ok(ok); load() } catch (e) {
      if (!isConflict(e)) throw e
      setConflict({ message, retry: async () => { await run(true); if (ok) toast.ok(ok); load() } })
    }
  }

  const doDelete = async () => {
    if (!del) return
    const { items: list, permanent } = del
    let ok = 0, freed = 0
    const errors: string[] = []
    for (const f of list) {
      try {
        const r = await api.del<{ ok: boolean; freed?: number }>(`/api/myfiles/${f.id}${permanent ? '?permanent=1' : ''}`)
        ok++; freed += r?.freed ?? 0
      } catch (e) { errors.push(`${f.name}: ${(e as Error).message}`) }
    }
    if (ok) toast.ok(permanent ? `${ok === 1 ? 'Kalıcı olarak silindi' : `${ok} öğe kalıcı olarak silindi`}${freed ? ` · ${bytes(freed)} yer açıldı` : ''}` : (ok === 1 ? 'Çöp kutusuna taşındı' : `${ok} öğe çöp kutusuna taşındı`))
    if (errors.length) toast.err(errors.slice(0, 3).join('\n'))
    setDel(null)
    clearSel()
    load()
  }

  const restore = async (list: FileItem[]) => {
    await runBatch(list, (f, autoRename) => api.post(`/api/myfiles/${f.id}/restore`, autoRename ? { autoRename: true } : {}), list.length === 1 ? `“${list[0].name}” geri yüklendi` : '{n} öğe geri yüklendi')
    // Asıl klasör silinmişse öğe Dosyalarım'ın köküne döner (sunucu karar verir)
    clearSel()
  }

  const doEmptyTrash = async () => {
    try {
      const r = await api.post<{ ok: boolean; freed?: number }>('/api/myfiles/trash/empty')
      toast.ok(r.freed ? `Çöp kutusu boşaltıldı · ${bytes(r.freed)} yer açıldı` : 'Çöp kutusu boşaltıldı')
      setEmptyTrash(false)
      load()
    } catch (e) { toast.err((e as Error).message) }
  }

  const downloadMany = (list: FileItem[]) => {
    // Tarayıcılar art arda indirmeleri engelleyebilir: aralarında kısa bekleme
    list.forEach((f, i) => window.setTimeout(() => downloadItem(f), i * 400))
  }

  // ------------------------------------------------ seçim

  const clearSel = () => { setSel(new Set()); setSelectMode(false) }
  const toggle = (id: number) => setSel((s) => {
    const n = new Set(s)
    if (n.has(id)) n.delete(id); else n.add(id)
    if (n.size === 0) setSelectMode(false)
    return n
  })
  const selecting = selectMode || sel.size > 0
  const allSelected = items.length > 0 && sel.size === items.length

  // Esc seçimi temizler
  useEffect(() => {
    if (!selecting) return
    const k = (e: KeyboardEvent) => { if (e.key === 'Escape' && !document.querySelector('[role="dialog"]')) clearSel() }
    window.addEventListener('keydown', k)
    return () => window.removeEventListener('keydown', k)
  }, [selecting])

  if (notReady || (me.workspace && me.workspace.enabled && !me.workspace.ready)) return <NotReady admin={isAdmin(me)} />
  if (noAccess) return <NoAccessCard />

  const usage = data?.usage
  const title = dq ? `“${dq}” için sonuçlar` : folder ? folder.name : viewTitle[view]
  const navView: FilesView = inSharedTree ? 'shared' : view
  const path = data?.path ?? []
  const upTarget = path.length >= 2 ? path[path.length - 2].id : null
  const canUp = !!folder && !dq

  const selCanEdit = selected.length > 0 && selected.every(canEditItem)

  return (
    <div className="relative flex min-h-0 flex-1 flex-col lg:-my-6 lg:-mx-6 lg:flex-row"
      onDragEnter={(e) => { if (canWriteHere && e.dataTransfer.types.includes('Files')) { e.preventDefault(); setDragging(true) } }}
      onDragOver={(e) => { if (canWriteHere && e.dataTransfer.types.includes('Files')) { e.preventDefault(); e.dataTransfer.dropEffect = 'copy' } }}
      onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setDragging(false) }}
      onDrop={canWriteHere ? onDrop : undefined}>

      {/* Geniş ekran: sol gezinme */}
      {lg && (
        <aside className="sticky top-0 flex max-h-[calc(var(--app-h)-1rem)] w-60 shrink-0 flex-col gap-1 self-start border-r p-3">
          {canWriteHere ? (
            <Menu align="start" trigger={(open) => <Button variant="default" className="mb-2 w-full justify-start" onClick={open}><Plus size={16} /> Yeni</Button>}>
              {(c) => <>
                <MenuItem onClick={() => { c(); fileInput.current?.click() }}><Upload size={16} /> Dosya yükle</MenuItem>
                <MenuItem onClick={() => { c(); setNewFolder(true) }}><FolderPlus size={16} /> Yeni klasör</MenuItem>
              </>}
            </Menu>
          ) : <div className="mb-2 h-9" />}
          {(['files', 'shared', 'recent', 'trash'] as FilesView[]).map((v) => {
            const I = viewIcon[v]
            return (
              <button key={v} onClick={() => go({ view: v, klasor: null })} aria-current={navView === v || undefined}
                className={cn('flex h-9 items-center gap-2.5 rounded-md px-2.5 text-sm cursor-pointer',
                  navView === v ? 'bg-accent font-medium' : 'text-foreground/80 hover:bg-accent/60')}>
                <I size={16} strokeWidth={1.75} /> {viewTitle[v]}
              </button>
            )
          })}
          <div className="mt-auto pt-4"><Quota usage={usage} /></div>
        </aside>
      )}

      <section className="flex min-w-0 flex-1 flex-col lg:px-6 lg:py-5">
        {/* Telefon: görünüm çipleri */}
        {!lg && (
          <div className="-mx-4 mb-3 flex gap-1.5 overflow-x-auto px-4 pb-1 [scrollbar-width:none]" role="tablist" aria-label="Görünüm">
            {(['files', 'shared', 'recent', 'trash'] as FilesView[]).map((v) => (
              <button key={v} role="tab" aria-selected={navView === v} aria-label={viewTitle[v]} onClick={() => go({ view: v, klasor: null })}
                className={cn('inline-flex h-9 shrink-0 items-center rounded-full border px-3 text-sm cursor-pointer',
                  navView === v ? 'border-transparent bg-primary font-medium text-primary-foreground' : 'bg-card text-foreground/80')}>
                {{ files: 'Dosyalarım', shared: 'Paylaşılan', recent: 'Son', trash: 'Çöp kutusu' }[v]}
              </button>
            ))}
          </div>
        )}

        {/* Başlık satırı veya seçim çubuğu */}
        {selecting ? (
          <div className="mb-3 flex min-h-11 items-center gap-1 rounded-lg border bg-accent/50 px-1.5 py-1">
            <Button size="icon" variant="ghost" className="size-9" onClick={clearSel} aria-label="Seçimi kaldır"><X size={17} /></Button>
            <span className="min-w-0 flex-1 truncate text-sm font-medium">{sel.size} seçili</span>
            <Button size="sm" variant="ghost" className="h-9 px-2" onClick={() => setSel(allSelected ? new Set() : new Set(items.map((f) => f.id)))}>
              {allSelected ? 'Hiçbiri' : 'Tümü'}
            </Button>
            {view === 'trash' ? (
              <>
                <IconBtn label="Geri yükle" onClick={() => restore(selected)} disabled={!selected.length}><RotateCcw size={17} /></IconBtn>
                <IconBtn label="Kalıcı olarak sil" onClick={() => setDel({ items: selected, permanent: true })} disabled={!selected.length} danger><Trash2 size={17} /></IconBtn>
              </>
            ) : (
              <>
                <IconBtn label="İndir" onClick={() => downloadMany(selected)} disabled={!selected.length}><Download size={17} /></IconBtn>
                {selCanEdit && <IconBtn label="Taşı" onClick={() => setPicker({ mode: 'move', items: selected })}><FolderInput size={17} /></IconBtn>}
                {perm.edit && selected.length > 0 && <IconBtn label="Kopyala" onClick={() => setPicker({ mode: 'copy', items: selected })}><Copy size={17} /></IconBtn>}
                {selCanEdit && <IconBtn label="Sil" onClick={() => setDel({ items: selected, permanent: false })} danger><Trash2 size={17} /></IconBtn>}
              </>
            )}
          </div>
        ) : (
          <div className="mb-3 flex min-h-11 items-center gap-1">
            {canUp && (
              <Button size="icon" variant="ghost" className="size-9 shrink-0" aria-label="Üst klasör"
                onClick={() => go(upTarget !== null ? { klasor: upTarget } : { klasor: null, view: inSharedTree ? 'shared' : 'files' })}>
                <ChevronLeft size={18} />
              </Button>
            )}
            <div className="min-w-0 flex-1">
              {lg && !dq && (view === 'files' || inSharedTree) && path.length > 0 ? (
                <Breadcrumb path={path} rootLabel={inSharedTree ? 'Benimle paylaşılanlar' : 'Dosyalarım'}
                  onRoot={() => go({ klasor: null, view: inSharedTree ? 'shared' : 'files' })} onPick={(id) => go({ klasor: id })} />
              ) : (
                <h2 className="truncate text-lg font-semibold tracking-tight">{title}</h2>
              )}
              {folder && !folder.canEdit && <p className="flex items-center gap-1 text-xs text-muted-foreground"><Eye size={12} /> Sadece görüntüleyebilirsin</p>}
              {folder && folder.canEdit && inSharedTree && perm.edit && (
                <p className="truncate text-xs text-muted-foreground" title="Bu klasöre eklediğin dosyalar klasörün sahibine ait olur ve onun kotasına sayılır.">
                  Eklediklerin {folder.ownerName || folder.owner} kişisine ait olur
                </p>
              )}
            </div>
            {view === 'trash' && (data?.items?.length ?? 0) > 0 && (
              <Button size="sm" variant="ghost" className="h-9 text-destructive hover:bg-destructive/10 hover:text-destructive" onClick={() => setEmptyTrash(true)}>
                <Trash2 size={15} /> <span className="hidden sm:inline">Çöp kutusunu boşalt</span><span className="sm:hidden">Boşalt</span>
              </Button>
            )}
            {canWriteHere && !lg && (
              <Button variant="default" size="sm" className="h-9" onClick={() => setPlusOpen(true)} aria-label="Yükle veya klasör oluştur"><Plus size={16} /> Yeni</Button>
            )}
            {canWriteHere && lg && (
              <>
                <Button size="sm" className="h-9" onClick={() => setNewFolder(true)}><FolderPlus size={15} /> Klasör</Button>
                <Button size="sm" variant="default" className="h-9" onClick={() => fileInput.current?.click()}><Upload size={15} /> Yükle</Button>
              </>
            )}
          </div>
        )}

        {/* Arama, sıralama, görünüm */}
        {view !== 'trash' && (
          <div className="mb-3 flex items-center gap-2">
            <div className="relative min-w-0 flex-1">
              <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" />
              <Input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={view === 'shared' ? 'Paylaşılanlarda ara' : 'Dosyalarında ara'}
                aria-label="Dosyalarda ara" className="h-10 pl-9 text-base sm:text-sm" />
            </div>
            {view !== 'recent' && (
              <Menu trigger={(open) => (
                <Button variant="outline" className="h-10 gap-1.5 px-3" onClick={open} aria-label={`Sırala: ${sortLabel[sort.key]}`}>
                  {sort.desc ? <ArrowUpAZ size={16} /> : <ArrowDownAZ size={16} />}<span className="hidden sm:inline">{sortLabel[sort.key]}</span>
                </Button>
              )}>
                {(c) => <>
                  {(Object.keys(sortLabel) as SortKey[]).map((k) => (
                    <MenuItem key={k} onClick={() => {
                      c()
                      const s = { key: k, desc: sort.key === k ? !sort.desc : k !== 'name' }
                      setSort(s); writeLS('kokpit-dosyalar-sira', s)
                    }}>
                      <span className="w-4">{sort.key === k && <Check size={15} />}</span> {sortLabel[k]}
                      {sort.key === k && <span className="ml-auto text-xs text-muted-foreground">{sort.desc ? 'azalan' : 'artan'}</span>}
                    </MenuItem>
                  ))}
                </>}
              </Menu>
            )}
            <div className="flex h-10 shrink-0 items-center rounded-md border p-0.5">
              {(['list', 'grid'] as const).map((l) => (
                <button key={l} onClick={() => { setLayout(l); writeLS('kokpit-dosyalar-gorunum', l) }} aria-pressed={layout === l}
                  aria-label={l === 'list' ? 'Liste görünümü' : 'Izgara görünümü'}
                  className={cn('grid h-full w-9 place-items-center rounded cursor-pointer', layout === l ? 'bg-accent text-foreground' : 'text-muted-foreground')}>
                  {l === 'list' ? <List size={16} /> : <LayoutGrid size={16} />}
                </button>
              ))}
            </div>
          </div>
        )}
        {view === 'trash' && (
          <p className="mb-3 text-[13px] text-muted-foreground">Çöp kutusundaki öğeler 30 gün sonra kalıcı olarak silinir ve o zamana kadar kotana sayılır.</p>
        )}

        {err && <div className="mb-3"><ErrorBox>{err}</ErrorBox></div>}

        {data === null && !err ? <ListSkeleton grid={layout === 'grid'} /> : items.length === 0 ? (
          <EmptyState view={view} q={dq} canWrite={canWriteHere} inFolder={!!folder} onUpload={() => fileInput.current?.click()} />
        ) : layout === 'grid' ? (
          <ul className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-6 sm:gap-3">
            {items.map((f) => (
              <GridItem key={f.id} f={f} me={me.username} selected={sel.has(f.id)} selecting={selecting}
                onOpen={() => (selecting ? toggle(f.id) : openFile(f))} onToggle={() => toggle(f.id)}
                onLongPress={() => { setSelectMode(true); toggle(f.id) }} onMore={() => setActions(f)} />
            ))}
          </ul>
        ) : (
          <ul className="-mx-2 divide-y divide-border/60 sm:mx-0 sm:rounded-lg sm:border">
            {lg && (
              <li className="hidden h-9 items-center gap-3 px-3 text-xs font-medium text-muted-foreground md:flex" aria-hidden>
                <span className="w-5" /><span className="w-9" /><span className="flex-1">Ad</span>
                <span className="w-24 text-right">Boyut</span><span className="w-32">{view === 'trash' ? 'Silinme' : 'Değiştirilme'}</span><span className="w-9" />
              </li>
            )}
            {items.map((f) => (
              <ListRow key={f.id} f={f} me={me.username} view={view} wide={lg} selected={sel.has(f.id)} selecting={selecting}
                onOpen={() => (selecting ? toggle(f.id) : openFile(f))} onToggle={() => toggle(f.id)}
                onLongPress={() => { setSelectMode(true); toggle(f.id) }} onMore={() => setActions(f)} />
            ))}
          </ul>
        )}

        {!lg && usage && <div className="mt-6"><Quota usage={usage} /></div>}
      </section>

      <input ref={fileInput} type="file" multiple hidden onChange={(e) => { upload(e.target.files); e.target.value = '' }} />

      {dragging && (
        <div className="pointer-events-none absolute inset-0 z-30 grid place-items-center rounded-xl border-2 border-dashed border-brand bg-brand/10">
          <div className="flex flex-col items-center gap-2 rounded-xl bg-popover px-6 py-4 text-sm font-medium shadow-lg">
            <Upload size={22} className="text-brand" /> Bırak, “{folder?.name ?? 'Dosyalarım'}” klasörüne yüklensin
          </div>
        </div>
      )}

      {/* Telefon: + menüsü */}
      <Sheet open={plusOpen} onClose={() => setPlusOpen(false)} label="Yeni">
        <div className="p-2 pt-5">
          <SheetItem icon={Upload} onClick={() => { setPlusOpen(false); fileInput.current?.click() }}>Dosya yükle</SheetItem>
          <SheetItem icon={FolderPlus} onClick={() => { setPlusOpen(false); setNewFolder(true) }}>Yeni klasör</SheetItem>
        </div>
      </Sheet>

      <ActionsSheet f={actions} view={view} me={me.username} canEdit={actions ? canEditItem(actions) : false} appEdit={perm.edit} onClose={() => setActions(null)}
        onOpen={(f) => openFile(f)} onCode={openInCode} onCodeFolder={(f) => nav(`/kod?klasor=${f.id}`)} onDownload={downloadItem} onRename={setRename} onShare={setShare} onDetails={setDetails}
        onMove={(f) => setPicker({ mode: 'move', items: [f] })} onCopy={(f) => setPicker({ mode: 'copy', items: [f] })}
        onDelete={(f) => setDel({ items: [f], permanent: view === 'trash' })} onRestore={(f) => restore([f])} onSelect={(f) => { setSelectMode(true); toggle(f.id) }} />

      <NameDialog open={newFolder} title="Yeni klasör" label="Klasör adı" initial="" submit="Oluştur" onClose={() => setNewFolder(false)}
        onDone={(name) => withConflict((autoRename) => api.post('/api/myfiles/folders', { parentId: parent, name, ...(autoRename ? { autoRename } : {}) }),
          `Bu klasörde “${name}” adında bir öğe var.`, 'Klasör oluşturuldu')} />
      <NameDialog open={!!rename} title="Yeniden adlandır" label="Yeni ad" initial={rename?.name ?? ''} submit="Kaydet" selectBase={!rename?.isDir}
        onClose={() => setRename(null)}
        onDone={async (name) => {
          const f = rename
          if (f && name !== f.name) await withConflict((autoRename) => api.send('PATCH', `/api/myfiles/${f.id}`, { name, ...(autoRename ? { autoRename } : {}) }), `Bu klasörde “${name}” adında bir öğe var.`)
        }} />

      <FolderPicker open={!!picker} title={picker?.mode === 'copy' ? (picker.items.length > 1 ? `${picker.items.length} öğeyi kopyala` : `“${picker.items[0]?.name}” kopyala`) : picker ? (picker.items.length > 1 ? `${picker.items.length} öğeyi taşı` : `“${picker.items[0]?.name}” taşı`) : ''}
        action={picker?.mode === 'copy' ? 'Buraya kopyala' : 'Buraya taşı'}
        start={picker?.mode === 'copy' ? (inSharedTree ? null : parent) : parent}
        shared={picker?.mode === 'move' && (inSharedTree || (picker.items[0] && !ownItem(picker.items[0])))}
        exclude={new Set(picker?.mode === 'move' ? picker.items.filter((f) => f.isDir).map((f) => f.id) : [])}
        onClose={() => setPicker(null)} onPick={doPick} />

      <ShareDialog open={!!share} file={share} me={me.username} onClose={() => setShare(null)} onSaved={() => load()} />
      <DetailsDialog file={details} me={me.username} onClose={() => setDetails(null)} />
      <ConflictDialog open={!!conflict} message={conflict?.message ?? ''} onClose={() => setConflict(null)} onAutoRename={async () => { await conflict?.retry() }} />

      <Dialog open={!!del} onClose={() => setDel(null)}
        title={del?.permanent ? 'Kalıcı olarak silinsin mi?' : 'Çöp kutusuna taşınsın mı?'}
        description={del ? (del.items.length === 1 ? `“${del.items[0].name}”` : `${del.items.length} öğe`) : ''}
        footer={<><Button onClick={() => setDel(null)}>Vazgeç</Button><AsyncButton variant="destructive" onClick={doDelete}>{del?.permanent ? 'Kalıcı olarak sil' : 'Sil'}</AsyncButton></>}>
        <p className="text-sm text-muted-foreground">
          {del?.permanent ? 'Bu işlem geri alınamaz.'
            : del?.items.some((f) => !ownItem(f)) ? 'Başkasına ait öğeler sahibinin çöp kutusuna gider; geri yüklemeyi sadece sahibi yapabilir.'
              : 'Çöp kutusundan 30 gün içinde geri yükleyebilirsin.'}
        </p>
      </Dialog>
      <Dialog open={!!moveBlocked} onClose={() => setMoveBlocked(null)} title="Taşınamıyor"
        description={moveBlocked ? (moveBlocked.items.length === 1 ? `“${moveBlocked.items[0].name}”` : `${moveBlocked.items.length} öğe`) : ''}
        footer={<><Button onClick={() => setMoveBlocked(null)}>Vazgeç</Button>
          <AsyncButton variant="default" onClick={async () => { const m = moveBlocked; setMoveBlocked(null); if (m) await copyTo(m.items, m.target) }}><Copy size={15} /> Kopyala</AsyncButton></>}>
        <p className="text-sm text-muted-foreground">Bir öğe sadece sahibinin klasörleri arasında taşınabilir. İstersen hedef klasöre bir kopyasını oluşturabilirsin; kopya o klasörün sahibine ait olur ve onun kotasına sayılır.</p>
      </Dialog>
      <Dialog open={emptyTrash} onClose={() => setEmptyTrash(false)} title="Çöp kutusu boşaltılsın mı?"
        footer={<><Button onClick={() => setEmptyTrash(false)}>Vazgeç</Button><AsyncButton variant="destructive" onClick={doEmptyTrash}>Kalıcı olarak sil</AsyncButton></>}>
        <p className="text-sm text-muted-foreground">Çöp kutusundaki her şey kalıcı olarak silinir. Bu işlem geri alınamaz.</p>
      </Dialog>

      {viewer && (
        <Viewer items={viewer.items} index={viewer.index} onIndex={(i) => setViewer({ ...viewer, index: i })} onClose={() => setViewer(null)}
          onDownload={downloadItem} onMore={(f) => setActions(f)} />
      )}
    </div>
  )
}

// ---------------------------------------------------------------- parçalar

function IconBtn({ label, onClick, children, disabled, danger }: { label: string; onClick: () => void; children: ReactNode; disabled?: boolean; danger?: boolean }) {
  return (
    <Button size="icon" variant="ghost" className={cn('size-9', danger && 'text-destructive hover:bg-destructive/10 hover:text-destructive')}
      onClick={onClick} disabled={disabled} aria-label={label} title={label}>
      {children}
    </Button>
  )
}

function AsyncButton({ onClick, children, variant }: { onClick: () => Promise<void>; children: ReactNode; variant?: 'destructive' | 'default' }) {
  const [busy, setBusy] = useState(false)
  return <Button variant={variant} loading={busy} onClick={async () => { setBusy(true); try { await onClick() } finally { setBusy(false) } }}>{children}</Button>
}

function Quota({ usage }: { usage?: { used: number; quota: number } }) {
  if (!usage) return <Skeleton className="h-10" />
  const pct = usage.quota ? Math.min(100, (usage.used / usage.quota) * 100) : 0
  const color = pct >= 95 ? 'var(--destructive)' : pct >= 80 ? 'var(--warning)' : 'var(--brand)'
  return (
    <div className="space-y-1.5 text-xs text-muted-foreground">
      <div className="flex items-center gap-1.5"><HardDrive size={13} /> Depolama</div>
      {usage.quota > 0 && (
        <div className="h-1.5 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100} aria-label="Kota kullanımı">
          <div className="h-full rounded-full" style={{ width: `${Math.max(pct, 1)}%`, background: color }} />
        </div>
      )}
      <div className="text-foreground/80">
        {usage.quota > 0 ? `${bytes(usage.used)} / ${bytes(usage.quota)} kullanılıyor` : `${bytes(usage.used)} kullanılıyor · sınırsız`}
      </div>
    </div>
  )
}

function Breadcrumb({ path, rootLabel, onRoot, onPick }: { path: { id: number; name: string }[]; rootLabel: string; onRoot: () => void; onPick: (id: number) => void }) {
  // Çok derin yollarda baştaki parçalar "…" olur
  const shown = path.length > 4 ? [path[0], null, ...path.slice(-2)] : path
  return (
    <nav aria-label="Konum" className="flex min-w-0 items-center gap-0.5 text-sm">
      <button onClick={onRoot} className="shrink-0 rounded px-1.5 py-1 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">{rootLabel}</button>
      {shown.map((p, i) => (
        <span key={p ? p.id : `x${i}`} className="flex min-w-0 items-center gap-0.5">
          <ChevronRight size={14} className="shrink-0 text-muted-foreground" />
          {p === null ? <span className="px-1 text-muted-foreground">…</span>
            : i === shown.length - 1 ? <span className="truncate px-1.5 py-1 text-base font-semibold" aria-current="page">{p.name}</span>
              : <button onClick={() => onPick(p.id)} className="max-w-40 truncate rounded px-1.5 py-1 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">{p.name}</button>}
        </span>
      ))}
    </nav>
  )
}

// Uzun basma (dokunmatik): 500 ms bekler, parmak kayarsa iptal olur. Sonraki tıklamayı yutar.
function useLongPress(onLong: () => void) {
  const t = useRef(0)
  const start = useRef<{ x: number; y: number } | null>(null)
  const fired = useRef(false)
  return {
    onPointerDown: (e: RPointerEvent) => {
      if (e.pointerType !== 'touch') return
      fired.current = false
      start.current = { x: e.clientX, y: e.clientY }
      t.current = window.setTimeout(() => { fired.current = true; navigator.vibrate?.(15); onLong() }, 500)
    },
    onPointerMove: (e: RPointerEvent) => {
      const s = start.current
      if (s && Math.hypot(e.clientX - s.x, e.clientY - s.y) > 10) { window.clearTimeout(t.current); start.current = null }
    },
    onPointerUp: () => { window.clearTimeout(t.current); start.current = null },
    onPointerCancel: () => { window.clearTimeout(t.current); start.current = null },
    onContextMenu: (e: RMouseEvent) => { if (fired.current || start.current) e.preventDefault() },
    consume: () => { if (fired.current) { fired.current = false; return true } return false },
  }
}

type ItemProps = {
  f: FileItem; me: string; selected: boolean; selecting: boolean
  onOpen: () => void; onToggle: () => void; onLongPress: () => void; onMore: () => void
}

function Checkbox({ checked, onClick, label, className }: { checked: boolean; onClick: () => void; label: string; className?: string }) {
  return (
    <button type="button" role="checkbox" aria-checked={checked} aria-label={label} onClick={(e) => { e.stopPropagation(); onClick() }}
      className={cn('grid size-5 shrink-0 place-items-center rounded border transition-colors cursor-pointer',
        checked ? 'border-primary bg-primary text-primary-foreground' : 'border-input bg-background', className)}>
      {checked && <Check size={13} strokeWidth={3} />}
    </button>
  )
}

function sub(f: FileItem, me: string, view: FilesView) {
  const parts: string[] = []
  if (!f.isDir) parts.push(bytes(f.size))
  parts.push(view === 'trash' && f.deletedAt ? `silindi ${dateTime(f.deletedAt)}` : dateTime(f.updatedAt))
  if (f.owner !== me) parts.push(f.ownerName || f.owner)
  return parts.join(' · ')
}

function ListRow({ f, me, view, wide, selected, selecting, onOpen, onToggle, onLongPress, onMore }: ItemProps & { view: FilesView; wide: boolean }) {
  const lp = useLongPress(onLongPress)
  const { consume, ...handlers } = lp
  return (
    <li className={cn('group relative flex min-h-14 items-center gap-3 px-3 transition-colors select-none', selected ? 'bg-accent' : 'hover:bg-muted/50')}>
      <Checkbox checked={selected} onClick={onToggle} label={`${f.name} seç`}
        className={cn(!selecting && !selected && (wide ? 'opacity-0 group-hover:opacity-100 focus-visible:opacity-100' : 'hidden'))} />
      <button type="button" {...handlers}
        onClick={(e) => { if (consume()) return; if (e.ctrlKey || e.metaKey) onToggle(); else onOpen() }}
        className="flex min-w-0 flex-1 items-center gap-3 py-2 text-left outline-none cursor-pointer focus-visible:underline [-webkit-touch-callout:none]">
        <span className="relative grid size-9 shrink-0 place-items-center overflow-hidden rounded-md bg-muted/60">
          {f.hasThumb ? <Thumb f={f} iconSize={18} /> : <FileIcon f={f} size={20} />}
        </span>
        <span className="grid min-w-0 flex-1">
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="truncate text-sm font-medium">{f.name}</span>
            {(f.sharedWith ?? 0) > 0 && <Users size={13} className="shrink-0 text-muted-foreground" aria-label={`${f.sharedWith} kişiyle paylaşılıyor`} />}
            {f.shared && !f.canEdit && f.owner !== me && <Eye size={13} className="shrink-0 text-muted-foreground" aria-label="Sadece görüntüleme" />}
          </span>
          <span className="truncate text-xs text-muted-foreground md:hidden">{sub(f, me, view)}</span>
          {f.owner !== me && <span className="hidden truncate text-xs text-muted-foreground md:block">{f.ownerName || f.owner}</span>}
        </span>
        <span className="hidden w-24 shrink-0 text-right text-[13px] tabular-nums text-muted-foreground md:block">{f.isDir ? '—' : bytes(f.size)}</span>
        <span className="hidden w-32 shrink-0 text-[13px] text-muted-foreground md:block">{dateTime(view === 'trash' && f.deletedAt ? f.deletedAt : f.updatedAt)}</span>
      </button>
      <button type="button" onClick={onMore} aria-label={`${f.name} işlemleri`}
        className="grid size-9 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
        <EllipsisVertical size={17} />
      </button>
    </li>
  )
}

function GridItem({ f, me, selected, selecting, onOpen, onToggle, onLongPress, onMore }: ItemProps) {
  const lp = useLongPress(onLongPress)
  const { consume, ...handlers } = lp
  return (
    <li className={cn('group relative overflow-hidden rounded-xl border bg-card transition-shadow select-none', selected && 'ring-2 ring-primary')}>
      <button type="button" {...handlers}
        onClick={(e) => { if (consume()) return; if (e.ctrlKey || e.metaKey) onToggle(); else onOpen() }}
        className="block w-full text-left outline-none cursor-pointer focus-visible:ring-[3px] focus-visible:ring-ring/40 [-webkit-touch-callout:none]">
        <span className="block aspect-[4/3] overflow-hidden bg-muted/50">
          <Thumb f={f} iconSize={f.isDir ? 40 : 32} />
        </span>
        <span className="flex min-w-0 items-center gap-1.5 px-2.5 py-2 pr-9">
          {!f.hasThumb ? null : <FileIcon f={f} size={14} />}
          <span className="grid min-w-0">
            <span className="truncate text-[13px] font-medium">{f.name}</span>
            <span className="truncate text-[11px] text-muted-foreground">{f.isDir ? (f.owner !== me ? f.ownerName || f.owner : 'Klasör') : bytes(f.size)}</span>
          </span>
        </span>
      </button>
      <Checkbox checked={selected} onClick={onToggle} label={`${f.name} seç`}
        className={cn('absolute left-2 top-2 shadow-sm', !selecting && !selected && 'opacity-0 group-hover:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:hidden')} />
      {(f.sharedWith ?? 0) > 0 && <span className="absolute right-2 top-2 grid size-6 place-items-center rounded-full bg-background/85 text-muted-foreground shadow-sm"><Users size={13} /></span>}
      <button type="button" onClick={onMore} aria-label={`${f.name} işlemleri`}
        className="absolute bottom-1.5 right-1 grid size-8 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
        <EllipsisVertical size={16} />
      </button>
    </li>
  )
}

function ListSkeleton({ grid }: { grid: boolean }) {
  if (grid) return <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-6 sm:gap-3">{Array.from({ length: 8 }, (_, i) => <Skeleton key={i} className="aspect-[4/3.9] rounded-xl" />)}</div>
  return <div className="space-y-2">{Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="h-12 rounded-lg" />)}</div>
}

function EmptyState({ view, q, canWrite, inFolder, onUpload }: { view: FilesView; q: string; canWrite: boolean; inFolder: boolean; onUpload: () => void }) {
  const I = q ? Search : view === 'trash' ? Trash2 : view === 'shared' ? Users : view === 'recent' ? Clock : inFolder ? FolderOpen : Folder
  const msg = q ? `“${q}” ile eşleşen dosya yok.`
    : view === 'trash' ? 'Çöp kutusu boş.'
      : view === 'shared' ? 'Henüz kimse seninle dosya paylaşmadı.'
        : view === 'recent' ? 'Son zamanlarda değişen dosya yok.'
          : inFolder ? 'Bu klasör boş.' : 'Henüz dosyan yok.'
  return (
    <div className="flex flex-col items-center px-4 py-14 text-center">
      <div className="mb-3 grid size-12 place-items-center rounded-xl bg-muted text-muted-foreground"><I size={22} /></div>
      <p className="text-sm text-muted-foreground">{msg}</p>
      {canWrite && !q && view === 'files' && (
        <>
          <p className="mt-1 hidden text-[13px] text-muted-foreground lg:block">Dosyaları buraya sürükleyip bırakabilirsin.</p>
          <Button size="sm" className="mt-4" onClick={onUpload}><Upload size={14} /> Dosya yükle</Button>
        </>
      )}
    </div>
  )
}

function SheetItem({ icon: I, children, onClick, danger }: { icon: typeof Upload; children: ReactNode; onClick: () => void; danger?: boolean }) {
  return (
    <button onClick={onClick} className={cn('flex min-h-12 w-full items-center gap-3 rounded-lg px-3 text-left text-[15px] cursor-pointer sm:min-h-10 sm:text-sm',
      danger ? 'text-destructive hover:bg-destructive/10' : 'hover:bg-accent')}>
      <I size={18} strokeWidth={1.75} className={danger ? '' : 'text-muted-foreground'} /> {children}
    </button>
  )
}

function ActionsSheet({ f, view, me, canEdit, appEdit, onClose, onOpen, onCode, onCodeFolder, onDownload, onRename, onShare, onDetails, onMove, onCopy, onDelete, onRestore, onSelect }: {
  f: FileItem | null; view: FilesView; me: string; canEdit: boolean; appEdit: boolean; onClose: () => void
  onOpen: (f: FileItem) => void; onCode: (f: FileItem) => void; onCodeFolder: (f: FileItem) => void; onDownload: (f: FileItem) => void; onRename: (f: FileItem) => void
  onShare: (f: FileItem) => void; onDetails: (f: FileItem) => void; onMove: (f: FileItem) => void; onCopy: (f: FileItem) => void
  onDelete: (f: FileItem) => void; onRestore: (f: FileItem) => void; onSelect: (f: FileItem) => void
}) {
  if (!f) return <Sheet open={false} onClose={onClose} label="">{null}</Sheet>
  const act = (fn: (f: FileItem) => void) => () => { onClose(); fn(f) }
  const previewable = f.kind === 'image' || f.kind === 'video' || f.kind === 'audio' || isPdf(f)
  const own = f.owner === me
  return (
    <Sheet open onClose={onClose} label={`${f.name} işlemleri`}>
      <div className="flex items-center gap-3 border-b px-4 pb-3 pt-5 pr-10">
        <span className="grid size-10 shrink-0 place-items-center overflow-hidden rounded-lg bg-muted/60">{f.hasThumb ? <Thumb f={f} iconSize={18} /> : <FileIcon f={f} size={22} />}</span>
        <div className="min-w-0">
          <div className="truncate text-sm font-medium">{f.name}</div>
          <div className="truncate text-xs text-muted-foreground">{kindLabel(f)}{!f.isDir ? ` · ${bytes(f.size)}` : ''}{!own ? ` · ${f.ownerName || f.owner}` : ''}</div>
        </div>
      </div>
      <div className="p-2">
        {view === 'trash' ? (
          <>
            {own && <SheetItem icon={RotateCcw} onClick={act(onRestore)}>Geri yükle</SheetItem>}
            <SheetItem icon={Info} onClick={act(onDetails)}>Ayrıntılar</SheetItem>
            {own && <SheetItem icon={Trash2} danger onClick={act(onDelete)}>Kalıcı olarak sil</SheetItem>}
          </>
        ) : (
          <>
            {f.isDir && <SheetItem icon={FolderOpen} onClick={act(onOpen)}>Aç</SheetItem>}
            {previewable && <SheetItem icon={Eye} onClick={act(onOpen)}>{isPdf(f) ? 'Yeni sekmede aç' : 'Önizle'}</SheetItem>}
            {isTextFile(f) && <SheetItem icon={Code2} onClick={act(onCode)}>{canEdit ? "Kod'da düzenle" : "Kod'da aç"}</SheetItem>}
            {f.isDir && <SheetItem icon={Code2} onClick={act(onCodeFolder)}>Kod'da aç</SheetItem>}
            <SheetItem icon={Download} onClick={act(onDownload)}>{f.isDir ? 'ZIP olarak indir' : 'İndir'}</SheetItem>
            {own && appEdit && <SheetItem icon={Share2} onClick={act(onShare)}>Paylaş{(f.sharedWith ?? 0) > 0 ? ` · ${f.sharedWith} kişi` : ''}</SheetItem>}
            {canEdit && <SheetItem icon={Pencil} onClick={act(onRename)}>Yeniden adlandır</SheetItem>}
            {canEdit && <SheetItem icon={FolderInput} onClick={act(onMove)}>Taşı</SheetItem>}
            {appEdit && <SheetItem icon={Copy} onClick={act(onCopy)}>Kopyala</SheetItem>}
            <SheetItem icon={Check} onClick={act(onSelect)}>Seç</SheetItem>
            <SheetItem icon={Info} onClick={act(onDetails)}>Ayrıntılar</SheetItem>
            {canEdit && <SheetItem icon={Trash2} danger onClick={act(onDelete)}>Sil</SheetItem>}
          </>
        )}
      </div>
    </Sheet>
  )
}
