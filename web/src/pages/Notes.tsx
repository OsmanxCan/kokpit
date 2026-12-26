// Notlar: Markdown notlar, klasörler, etiketler ve paylaşım.
// Geniş ekranda üç sütun (filtreler | liste | not), telefonda tek seviye ve geri tuşu.
// Seçili not adres çubuğunda ?not=<id> olarak durur (bildirimlerden doğrudan açılabilir).
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import {
  Archive, ChevronLeft, Database, Folder, FolderInput, FolderPlus, Hash, Inbox, MoreHorizontal, NotebookPen, Pencil, Pin, Plus,
  Search, Trash2, Users, X,
} from 'lucide-react'
import { api, ApiError } from '../lib/api'
import { ago } from '../lib/format'
import { isAdmin, useMe, usePerm } from '../lib/me'
import { Button, Dialog, Input, Menu, MenuItem, Skeleton, cn, toast } from '../components/ui'
import { FolderPicker, NoteView } from '../components/notes/NoteView'
import { descendants, folderTree, type Note, type NoteFilter, type NoteFolder, type NoteListItem, type NoteTag } from '../components/notes/types'

function useMedia(q: string) {
  const [m, setM] = useState(() => window.matchMedia(q).matches)
  useEffect(() => {
    const mq = window.matchMedia(q)
    const f = () => setM(mq.matches)
    mq.addEventListener('change', f)
    return () => mq.removeEventListener('change', f)
  }, [q])
  return m
}

const filterKey = (f: NoteFilter) => f.kind === 'folder' ? `folder:${f.id}` : f.kind === 'tag' ? `tag:${f.tag}` : f.kind

function listUrl(f: NoteFilter, q: string) {
  const p = new URLSearchParams()
  p.set('folder', f.kind === 'folder' ? String(f.id) : 'all')
  if (f.kind === 'tag') p.set('tag', f.tag)
  if (f.kind === 'archived') p.set('archived', '1')
  if (f.kind === 'shared') p.set('shared', '1')
  if (q) p.set('q', q)
  return `/api/notes?${p}`
}

export default function Notes() {
  const { me } = useMe()
  const perm = usePerm('notes')
  const [params, setParams] = useSearchParams()
  const loc = useLocation()
  const nav = useNavigate()
  const xl = useMedia('(min-width: 1280px)')
  const lg = useMedia('(min-width: 1024px)')

  const [filter, setFilter] = useState<NoteFilter>({ kind: 'all' })
  const [q, setQ] = useState('')
  const [dq, setDq] = useState('')
  const [notes, setNotes] = useState<NoteListItem[] | null>(null)
  const [listErr, setListErr] = useState<string | null>(null)
  const [notReady, setNotReady] = useState(false)
  const [folders, setFolders] = useState<NoteFolder[]>([])
  const [tags, setTags] = useState<NoteTag[]>([])
  const [navOpen, setNavOpen] = useState(false)
  const [newCount, setNewCount] = useState(0)
  const seq = useRef(0)
  const justCreated = useRef<{ id: string; key: string } | null>(null)

  const sel = params.get('not')

  // Arama yazarken her harfte istek atılmaz
  useEffect(() => { const t = window.setTimeout(() => setDq(q.trim()), 300); return () => window.clearTimeout(t) }, [q])

  const loadList = useCallback(async (quiet = false) => {
    const my = ++seq.current
    if (!quiet) setNotes(null)
    try {
      let d = await api.get<NoteListItem[] | null>(listUrl(filter, dq))
      d = d ?? []
      if (filter.kind === 'pinned') d = d.filter((n) => n.pinned)
      if (my !== seq.current) return
      setNotes(d)
      setListErr(null)
      setNotReady(false)
    } catch (e) {
      if (my !== seq.current) return
      if (e instanceof ApiError && e.status === 503) setNotReady(true)
      else setListErr((e as Error).message)
      if (!quiet) setNotes([])
    }
  }, [filter, dq])

  const loadSide = useCallback(async () => {
    const [f, t] = await Promise.allSettled([api.get<NoteFolder[] | null>('/api/notes/folders'), api.get<NoteTag[] | null>('/api/notes/tags')])
    if (f.status === 'fulfilled') setFolders(f.value ?? [])
    if (t.status === 'fulfilled') setTags(t.value ?? [])
  }, [])

  useEffect(() => { loadList() }, [loadList])
  useEffect(() => { loadSide() }, [loadSide])

  // Kaydedilen notlar listeye birkaç saniye içinde yansır (her tuşta yeniden çekilmez)
  const refreshTimer = useRef(0)
  const refreshSoon = useCallback(() => {
    window.clearTimeout(refreshTimer.current)
    refreshTimer.current = window.setTimeout(() => { loadList(true); loadSide() }, 1200)
  }, [loadList, loadSide])
  useEffect(() => () => window.clearTimeout(refreshTimer.current), [])

  const onSaved = useCallback((n: Note) => {
    setNotes((l) => l?.map((x) => x.id === n.id ? { ...x, title: n.title, tags: n.tags, pinned: n.pinned, archived: n.archived, folderId: n.folderId, updatedAt: n.updatedAt } : x) ?? l)
    refreshSoon()
  }, [refreshSoon])

  const open = (id: string | null, replace = false) => {
    const p = new URLSearchParams(params)
    if (id) p.set('not', id); else p.delete('not')
    setParams(p, { replace, state: id && !replace ? { fromList: true } : undefined })
  }
  const back = () => {
    if ((loc.state as { fromList?: boolean } | null)?.fromList) nav(-1)
    else open(null, true)
  }

  const onCreated = useCallback((n: Note) => {
    justCreated.current = { id: String(n.id), key: `yeni-${newCount}` }
    const p = new URLSearchParams(window.location.search)
    p.set('not', String(n.id))
    setParams(p, { replace: true, state: (window.history.state?.usr ?? undefined) })
    refreshSoon()
  }, [newCount, setParams, refreshSoon])

  const onDeleted = useCallback((id: number) => {
    setNotes((l) => l?.filter((x) => x.id !== id) ?? l)
    back()
    refreshSoon()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refreshSoon, loc.state])

  const newNote = () => {
    setNewCount((c) => c + 1)
    open('yeni', sel === 'yeni')
  }

  const pickFilter = (f: NoteFilter) => {
    setFilter(f)
    setNavOpen(false)
    if (!lg && sel) open(null, true)
  }

  // Yeni nota bulunduğun klasör / etiket otomatik verilir
  const defaults = useMemo(() => ({
    folderId: filter.kind === 'folder' && filter.id !== 'none' ? filter.id : null,
    tags: filter.kind === 'tag' ? [filter.tag] : [],
    pinned: filter.kind === 'pinned',
  }), [filter])

  if (notReady) return <NotReady admin={isAdmin(me)} />

  const viewKey = sel === 'yeni' ? `yeni-${newCount}` : sel && justCreated.current?.id === sel ? justCreated.current.key : sel ?? ''
  const noteId = sel && sel !== 'yeni' && /^\d+$/.test(sel) ? Number(sel) : null

  const showFilters = xl || (navOpen && (lg || !sel))
  const showList = xl || (lg && !navOpen) || (!lg && !navOpen && !sel)
  const showEditor = lg || !!sel

  const title = filterTitle(filter, folders)

  return (
    <div className="-mx-4 -my-4 flex h-[var(--app-h)] min-h-0 md:-my-6 lg:-mx-6">
      {showFilters && (
        <aside className={cn('flex min-h-0 flex-col border-r', xl ? 'w-56 shrink-0' : lg ? 'w-80 shrink-0' : 'w-full')}>
          <FilterPane filter={filter} onPick={pickFilter} folders={folders} tags={tags} canEdit={perm.edit}
            onBack={!xl ? () => setNavOpen(false) : undefined} reload={() => { loadSide(); loadList(true) }}
            onFolderGone={(id) => { if (filter.kind === 'folder' && filter.id === id) setFilter({ kind: 'all' }) }} />
        </aside>
      )}

      {showList && (
        <section className={cn('flex min-h-0 flex-col', lg ? 'w-80 shrink-0 border-r' : 'w-full')}>
          <div className="flex h-12 shrink-0 items-center gap-1 border-b px-2">
            {!xl && (
              <Button variant="ghost" size="sm" className="h-9 min-w-0 gap-1 px-2" onClick={() => setNavOpen(true)} aria-label="Klasörler ve etiketler">
                <ChevronLeft size={17} className="shrink-0" /> <span className="truncate">{title}</span>
              </Button>
            )}
            {xl && <h2 className="truncate px-2 text-sm font-semibold">{title}</h2>}
            {perm.edit && filter.kind !== 'shared' && filter.kind !== 'archived' && (
              <Button variant="default" size="sm" className="ml-auto h-9" onClick={newNote}><Plus size={15} /> Yeni not</Button>
            )}
          </div>
          <div className="shrink-0 p-2">
            <div className="relative">
              <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" />
              <Input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder="Notlarda ara" aria-label="Notlarda ara" className="h-10 pl-9 text-base sm:text-sm" />
            </div>
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-6">
            <NoteList notes={notes} err={listErr} sel={noteId} me={me.username} q={dq} filter={filter} canCreate={perm.edit}
              onOpen={(id) => open(String(id), lg && !!sel)} onNew={newNote} />
          </div>
        </section>
      )}

      {showEditor && (
        <section className="flex min-h-0 min-w-0 flex-1 flex-col">
          {sel ? (
            <NoteView key={viewKey} id={noteId} defaults={defaults} folders={folders} canCreate={perm.edit} wide={xl}
              onBack={!lg ? back : undefined} onSaved={onSaved} onCreated={onCreated} onDeleted={onDeleted} />
          ) : (
            <div className="grid flex-1 place-items-center p-6 text-center">
              <div>
                <div className="mx-auto mb-3 grid size-12 place-items-center rounded-xl bg-muted text-muted-foreground"><NotebookPen size={22} /></div>
                <p className="text-sm text-muted-foreground">Okumak veya düzenlemek için bir not seç.</p>
                {perm.edit && <Button className="mt-4" onClick={newNote}><Plus size={15} /> Yeni not</Button>}
              </div>
            </div>
          )}
        </section>
      )}
    </div>
  )
}

function filterTitle(f: NoteFilter, folders: NoteFolder[]) {
  switch (f.kind) {
    case 'all': return 'Tüm notlar'
    case 'pinned': return 'Sabitlenenler'
    case 'shared': return 'Benimle paylaşılanlar'
    case 'archived': return 'Arşiv'
    case 'tag': return `#${f.tag}`
    case 'folder': return f.id === 'none' ? 'Klasörsüz' : folders.find((x) => x.id === f.id)?.name ?? 'Klasör'
  }
}

// ---------- liste ----------

function NoteList({ notes, err, sel, me, q, filter, canCreate, onOpen, onNew }: {
  notes: NoteListItem[] | null; err: string | null; sel: number | null; me: string; q: string; filter: NoteFilter; canCreate: boolean
  onOpen: (id: number) => void; onNew: () => void
}) {
  if (notes === null) return <div className="space-y-2">{Array.from({ length: 5 }, (_, i) => <Skeleton key={i} className="h-[88px] rounded-lg" />)}</div>
  if (err && notes.length === 0) return <p className="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">{err}</p>
  if (notes.length === 0) {
    const msg = q ? `“${q}” ile eşleşen not yok.`
      : filter.kind === 'shared' ? 'Henüz kimse seninle not paylaşmadı.'
        : filter.kind === 'archived' ? 'Arşivde not yok.'
          : filter.kind === 'pinned' ? 'Sabitlenmiş not yok. Bir notu menüsünden sabitleyebilirsin.'
            : filter.kind === 'all' ? 'Henüz not yok.' : 'Burada not yok.'
    return (
      <div className="px-4 py-10 text-center">
        <p className="text-sm text-muted-foreground">{msg}</p>
        {canCreate && !q && filter.kind !== 'shared' && filter.kind !== 'archived' && <Button size="sm" className="mt-3" onClick={onNew}><Plus size={14} /> İlk notu yaz</Button>}
      </div>
    )
  }
  return (
    <ul className="space-y-1.5">
      {notes.map((n) => (
        <li key={n.id}>
          <button type="button" onClick={() => onOpen(n.id)} aria-current={sel === n.id || undefined}
            className={cn('block w-full rounded-lg border px-3 py-2.5 text-left transition-colors cursor-pointer',
              sel === n.id ? 'border-ring/50 bg-accent' : 'bg-card hover:bg-accent/60')}>
            <span className="flex items-start gap-2">
              <span className="min-w-0 flex-1 truncate text-sm font-medium">{n.title || 'Adsız not'}</span>
              {n.pinned && <Pin size={13} className="mt-0.5 shrink-0 text-brand" aria-label="Sabit" />}
              {!n.canEdit && <span className="sr-only">Sadece görüntüleme</span>}
            </span>
            {n.excerpt && <span className="mt-0.5 line-clamp-2 text-[13px] leading-snug text-muted-foreground">{n.excerpt}</span>}
            <span className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
              {n.shared && n.owner !== me && <span className="inline-flex items-center gap-1 rounded-full bg-info/10 px-1.5 py-px text-info"><Users size={11} /> {n.ownerName || n.owner}</span>}
              {!n.shared && n.sharedWith > 0 && <span className="inline-flex items-center gap-1"><Users size={11} /> {n.sharedWith}</span>}
              {(n.tags ?? []).slice(0, 3).map((t) => <span key={t} className="rounded-full bg-muted px-1.5 py-px">#{t}</span>)}
              {(n.tags?.length ?? 0) > 3 && <span>+{(n.tags?.length ?? 0) - 3}</span>}
              <span className="ml-auto whitespace-nowrap">{ago(n.updatedAt)}</span>
            </span>
          </button>
        </li>
      ))}
    </ul>
  )
}

// ---------- filtreler, klasörler, etiketler ----------

function FilterPane({ filter, onPick, folders, tags, canEdit, onBack, reload, onFolderGone }: {
  filter: NoteFilter; onPick: (f: NoteFilter) => void; folders: NoteFolder[]; tags: NoteTag[]; canEdit: boolean
  onBack?: () => void; reload: () => void; onFolderGone: (id: number) => void
}) {
  const [edit, setEdit] = useState<{ mode: 'new' | 'rename'; parentId: number | null; folder?: NoteFolder } | null>(null)
  const [move, setMove] = useState<NoteFolder | null>(null)
  const [del, setDel] = useState<NoteFolder | null>(null)
  const active = filterKey(filter)
  const tree = folderTree(folders)

  const item = (f: NoteFilter, label: string, icon: ReactNode, count?: number, extra?: ReactNode, depth = 0) => (
    <div key={filterKey(f)} className={cn('group flex items-center rounded-md', active === filterKey(f) ? 'bg-accent font-medium' : 'hover:bg-accent/60')}>
      <button type="button" onClick={() => onPick(f)} aria-current={active === filterKey(f) || undefined}
        style={{ paddingLeft: 8 + depth * 14 }}
        className="flex h-10 min-w-0 flex-1 items-center gap-2 pr-2 text-left text-sm lg:h-8 cursor-pointer [&_svg]:shrink-0 [&_svg]:text-muted-foreground">
        {icon}
        <span className="truncate">{label}</span>
        {count !== undefined && count > 0 && <span className="ml-auto text-xs text-muted-foreground tabular-nums">{count}</span>}
      </button>
      {extra}
    </div>
  )

  const removeFolder = async (f: NoteFolder) => {
    try {
      await api.del(`/api/notes/folders/${f.id}`)
      toast.ok('Klasör silindi')
      onFolderGone(f.id)
      reload()
    } catch (e) { toast.err((e as Error).message) }
  }
  const moveFolder = async (f: NoteFolder, parentId: number | null) => {
    try {
      await api.put(`/api/notes/folders/${f.id}`, { name: f.name, parentId })
      reload()
    } catch (e) { toast.err((e as Error).message) }
  }

  return (
    <>
      <div className="flex h-12 shrink-0 items-center gap-1 border-b px-2">
        {onBack && <Button variant="ghost" size="icon" className="size-9" onClick={onBack} aria-label="Listeye dön"><X size={17} /></Button>}
        <h2 className="px-1 text-sm font-semibold">Notlar</h2>
      </div>
      <nav className="min-h-0 flex-1 overflow-y-auto p-2 pb-8" aria-label="Not filtreleri">
        <div className="space-y-0.5">
          {item({ kind: 'all' }, 'Tüm notlar', <Inbox size={16} />)}
          {item({ kind: 'pinned' }, 'Sabitlenenler', <Pin size={16} />)}
          {item({ kind: 'shared' }, 'Benimle paylaşılanlar', <Users size={16} />)}
          {item({ kind: 'archived' }, 'Arşiv', <Archive size={16} />)}
        </div>

        <div className="mt-4 flex h-8 items-center justify-between pl-2 text-xs font-medium text-muted-foreground">
          Klasörler
          {canEdit && <button type="button" onClick={() => setEdit({ mode: 'new', parentId: null })} aria-label="Yeni klasör" title="Yeni klasör"
            className="grid size-8 place-items-center rounded-md hover:bg-accent hover:text-foreground cursor-pointer"><FolderPlus size={15} /></button>}
        </div>
        <div className="space-y-0.5">
          {tree.length === 0 && <p className="px-2 py-1 text-xs text-muted-foreground">{canEdit ? 'Henüz klasör yok.' : 'Klasör yok.'}</p>}
          {tree.map(({ f, depth }) => item({ kind: 'folder', id: f.id }, f.name, <Folder size={16} />, f.count, canEdit && (
            <Menu trigger={(open) => (
              <button type="button" onClick={open} aria-label={`${f.name} klasörü işlemleri`}
                className="mr-0.5 grid size-8 place-items-center rounded-md text-muted-foreground hover:bg-background hover:text-foreground lg:opacity-0 lg:group-hover:opacity-100 lg:focus-visible:opacity-100 cursor-pointer">
                <MoreHorizontal size={15} />
              </button>
            )}>
              {(close) => <>
                <MenuItem onClick={() => { close(); setEdit({ mode: 'rename', parentId: f.parentId, folder: f }) }}><Pencil size={16} /> Yeniden adlandır</MenuItem>
                <MenuItem onClick={() => { close(); setEdit({ mode: 'new', parentId: f.id }) }}><FolderPlus size={16} /> Alt klasör</MenuItem>
                <MenuItem onClick={() => { close(); setMove(f) }}><FolderInput size={16} /> Taşı</MenuItem>
                <div className="-mx-1 my-1 h-px bg-border" />
                <MenuItem danger onClick={() => { close(); setDel(f) }}><Trash2 size={16} /> Sil</MenuItem>
              </>}
            </Menu>
          ), depth))}
          {tree.length > 0 && item({ kind: 'folder', id: 'none' }, 'Klasörsüz', <Folder size={16} className="opacity-50" />)}
        </div>

        {tags.length > 0 && <>
          <div className="mt-4 flex h-8 items-center pl-2 text-xs font-medium text-muted-foreground">Etiketler</div>
          <div className="space-y-0.5">
            {tags.map((t) => item({ kind: 'tag', tag: t.tag }, t.tag, <Hash size={16} />, t.count))}
          </div>
        </>}
      </nav>

      <FolderNameDialog state={edit} folders={folders} onClose={() => setEdit(null)} onDone={() => { setEdit(null); reload() }} />
      {move && (
        <FolderPicker open onClose={() => setMove(null)} folders={folders} value={move.parentId} exclude={descendants(folders, move.id)}
          title={`“${move.name}” klasörünü taşı`} noneLabel="En üst seviye"
          onPick={(p) => { const f = move; setMove(null); moveFolder(f, p) }} />
      )}
      <Dialog open={!!del} onClose={() => setDel(null)} title="Klasör silinsin mi?"
        description={del ? `“${del.name}” silinir. İçindeki notlar silinmez, klasörsüz kalır; alt klasörler bir üst seviyeye taşınır.` : ''}
        footer={<><Button onClick={() => setDel(null)}>Vazgeç</Button><Button variant="destructive" onClick={() => { const f = del!; setDel(null); removeFolder(f) }}><Trash2 size={15} /> Sil</Button></>}>
        <span />
      </Dialog>
    </>
  )
}

function FolderNameDialog({ state, folders, onClose, onDone }: {
  state: { mode: 'new' | 'rename'; parentId: number | null; folder?: NoteFolder } | null; folders: NoteFolder[]
  onClose: () => void; onDone: () => void
}) {
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => { if (state) setName(state.folder?.name ?? '') }, [state])
  const parent = state?.parentId ? folders.find((f) => f.id === state.parentId)?.name : null
  const save = async () => {
    const n = name.trim()
    if (!n || !state) return
    setBusy(true)
    try {
      if (state.mode === 'rename' && state.folder) await api.put(`/api/notes/folders/${state.folder.id}`, { name: n, parentId: state.folder.parentId })
      else await api.post('/api/notes/folders', { name: n, parentId: state.parentId ?? undefined })
      onDone()
    } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Dialog open={!!state} onClose={onClose}
      title={state?.mode === 'rename' ? 'Klasörü yeniden adlandır' : 'Yeni klasör'}
      description={state?.mode === 'new' && parent ? `“${parent}” içinde` : undefined}
      footer={<><Button onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={save} loading={busy} disabled={!name.trim()}>{state?.mode === 'rename' ? 'Kaydet' : 'Oluştur'}</Button></>}>
      <form onSubmit={(e) => { e.preventDefault(); save() }}>
        <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} maxLength={100} placeholder="Klasör adı" aria-label="Klasör adı" className="h-10 text-base sm:text-sm" />
      </form>
    </Dialog>
  )
}

// Çalışma alanı veritabanı hazır değil (503)
function NotReady({ admin }: { admin: boolean }) {
  const nav = useNavigate()
  return (
    <div className="grid flex-1 place-items-center py-10">
      <div className="w-full max-w-sm rounded-xl border bg-card p-6 text-center shadow-sm">
        <div className="mx-auto mb-4 grid size-12 place-items-center rounded-xl bg-muted"><Database size={22} className="text-muted-foreground" /></div>
        <h2 className="text-lg font-semibold">Notlar şu an kullanılamıyor</h2>
        <p className="mt-1.5 text-sm text-muted-foreground">
          {admin
            ? 'Çalışma alanı veritabanı hazır değil ya da ulaşılamıyor. Ayarlar → Çalışma alanı bölümünden durumu kontrol et.'
            : 'Çalışma alanı veritabanına şu an ulaşılamıyor. Biraz sonra tekrar dene; sorun sürerse yöneticine haber ver.'}
        </p>
        <div className="mt-5 flex justify-center gap-2">
          <Button onClick={() => window.location.reload()}>Tekrar dene</Button>
          {admin && <Button variant="default" onClick={() => nav('/ayarlar?sekme=calisma-alani')}>Çalışma alanı</Button>}
        </div>
      </div>
    </div>
  )
}
