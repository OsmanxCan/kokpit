// Notun kendisi: başlık, Markdown editörü / önizleme, otomatik kaydetme, çakışma uyarısı,
// etiketler, klasör, sabitleme, arşiv, ekler, paylaşım ve silme.
import { lazy, Suspense, useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import {
  Archive, ArchiveRestore, ArrowLeft, Bold, Check, CloudOff, Code, Download, Eye, Folder, Heading, ImagePlus, Italic, Link2,
  List, ListTodo, LoaderCircle, Lock, MoreHorizontal, Paperclip, PenLine, Pin, PinOff, Plus, Share2, Trash2, TriangleAlert, Users, X, Columns2,
} from 'lucide-react'
import { api, ApiError, upload } from '../../lib/api'
import { ago, bytes, dateTime } from '../../lib/format'
import { Markdown } from '../Markdown'
import { Button, Dialog, ErrorBox, Menu, MenuItem, Select, Sheet, Skeleton, Tag, cn, toast } from '../ui'
import type { EditorApi } from './MarkdownEditor'
import { folderTree, type Attachment, type Note, type NoteFolder } from './types'
import { ShareDialog } from './ShareDialog'

const MarkdownEditor = lazy(() => import('./MarkdownEditor'))

const MAX_FILE = 20 * 1024 * 1024
type SaveState = 'idle' | 'dirty' | 'saving' | 'saved' | 'error' | 'conflict'
type Field = 'title' | 'body' | 'tags' | 'folderId' | 'pinned' | 'archived'
export type Mode = 'edit' | 'preview' | 'split'

interface Draft { title: string; body: string; tags: string[]; folderId: number | null; pinned: boolean; archived: boolean }

const emptyDraft = (d?: Partial<Draft>): Draft => ({ title: '', body: '', tags: [], folderId: null, pinned: false, archived: false, ...d })
const fromNote = (n: Note): Draft => ({ title: n.title, body: n.body, tags: n.tags ?? [], folderId: n.folderId, pinned: n.pinned, archived: n.archived })

// Markdown'da köşeli parantez ve satır sonu bağlantıyı bozmasın
const altText = (name: string) => name.replace(/\.[a-z0-9]{1,5}$/i, '').replace(/[[\]\\\n\r]/g, ' ').trim() || 'resim'
const isImage = (f: { type?: string; mime?: string }) => /^image\/(png|jpe?g|gif|webp)$/i.test(f.type ?? f.mime ?? '')

export function NoteView({ id: initialId, defaults, folders, canCreate, wide, onBack, onSaved, onCreated, onDeleted }: {
  id: number | null // null: yeni not (ilk değişiklikte oluşturulur)
  defaults?: Partial<Draft>
  folders: NoteFolder[]
  canCreate: boolean
  wide: boolean // yan yana önizleme seçeneği
  onBack?: () => void
  onSaved: (n: Note) => void
  onCreated: (n: Note) => void
  onDeleted: (id: number) => void
}) {
  const [id, setId] = useState(initialId)
  const [note, setNote] = useState<Note | null>(null)
  const [draft, setDraft] = useState<Draft>(() => emptyDraft(defaults))
  const [loadErr, setLoadErr] = useState<string | null>(null)
  const [state, setState] = useState<SaveState>('idle')
  const [saveErr, setSaveErr] = useState('')
  const [conflict, setConflict] = useState<Note | null>(null)
  // Yan yana tercihi hatırlanır; önizleme sadece o not için geçerlidir (yeni not her zaman yazma modunda açılır)
  const [mode, setModeRaw] = useState<Mode>(() => { try { return localStorage.getItem('kokpit-not-gorunum') === 'split' ? 'split' : 'edit' } catch { return 'edit' } })
  const [share, setShare] = useState(false)
  const [files, setFiles] = useState(false)
  const [del, setDel] = useState(false)
  const [folderPick, setFolderPick] = useState(false)
  const [uploading, setUploading] = useState(0)
  const editor = useRef<EditorApi | null>(null)
  const filePick = useRef<HTMLInputElement>(null)
  const imgPick = useRef<HTMLInputElement>(null)

  // Kaydetme sırası ref'lerde: zamanlayıcı ve ağ yanıtları her zaman en güncel değeri görür
  const s = useRef({ id: initialId, version: 0, draft, dirty: new Set<Field>(), saving: false, again: false, timer: 0, conflict: false, creating: null as Promise<number | null> | null })
  s.current.draft = draft
  const cbs = useRef({ onCreated, onSaved })
  cbs.current = { onCreated, onSaved }

  const setMode = (m: Mode) => { setModeRaw(m); if (m !== 'preview') try { localStorage.setItem('kokpit-not-gorunum', m) } catch { /* yoksay */ } }
  const canEdit = id === null ? canCreate : !!note?.canEdit
  const isOwner = id === null ? true : !!note?.isOwner
  const effMode: Mode = !canEdit ? 'preview' : mode === 'split' && !wide ? 'edit' : mode

  // ---- yükleme ----
  useEffect(() => {
    if (initialId === null) return
    let alive = true
    api.get<Note>(`/api/notes/${initialId}`)
      .then((n) => { if (!alive) return; setNote(n); setDraft(fromNote(n)); s.current.version = n.version })
      .catch((e: Error) => { if (alive) setLoadErr(e instanceof ApiError && e.status === 404 ? 'Bu not bulunamadı. Silinmiş ya da artık seninle paylaşılmıyor olabilir.' : e.message) })
    return () => { alive = false }
  }, [initialId])

  // ---- kaydetme ----
  const flush = useCallback(async (): Promise<number | null> => {
    const c = s.current
    window.clearTimeout(c.timer)
    if (c.conflict) return c.id
    if (c.saving) { c.again = true; return c.creating ? c.creating : c.id }
    if (c.dirty.size === 0) return c.id
    const fields = [...c.dirty]
    c.dirty.clear()
    c.saving = true
    setState('saving')
    const d = c.draft
    const body: Record<string, unknown> = {}
    for (const f of fields) body[f] = d[f]
    // Başlıksız not listede kaybolmasın
    if ('title' in body || c.id === null) body.title = d.title.trim() || 'Adsız not'
    const run = async (): Promise<number | null> => {
      try {
        let n: Note
        if (c.id === null) {
          n = await api.post<Note>('/api/notes', { title: body.title, body: d.body, tags: d.tags, folderId: d.folderId ?? undefined, pinned: d.pinned })
          c.id = n.id
          setId(n.id)
          cbs.current.onCreated(n)
        } else {
          n = await api.put<Note>(`/api/notes/${c.id}`, { ...body, version: c.version })
          cbs.current.onSaved(n)
        }
        c.version = n.version
        // Sunucudan gelen meta bilgiler (kimin değiştirdiği, paylaşım, ekler); yazılan metne dokunulmaz
        setNote((old) => ({ ...n, attachments: n.attachments ?? old?.attachments, shares: n.shares ?? old?.shares }))
        setState(c.dirty.size ? 'dirty' : 'saved')
        setSaveErr('')
      } catch (e) {
        for (const f of fields) c.dirty.add(f)
        if (e instanceof ApiError && e.status === 409 && e.data?.current) {
          c.conflict = true
          setConflict(e.data.current as Note)
          setState('conflict')
        } else {
          setState('error')
          setSaveErr((e as Error).message)
        }
      } finally {
        c.saving = false
        c.creating = null
      }
      if (c.again && !c.conflict) { c.again = false; if (c.dirty.size) schedule(400) }
      return c.id
    }
    const p = run()
    if (c.id === null) c.creating = p
    return p
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const schedule = (ms = 1000) => {
    const c = s.current
    window.clearTimeout(c.timer)
    c.timer = window.setTimeout(() => { flush() }, ms)
  }

  const change = (patch: Partial<Draft>, now = false) => {
    if (!canEdit) return
    const next = { ...s.current.draft, ...patch }
    s.current.draft = next
    setDraft(next)
    for (const k of Object.keys(patch) as Field[]) s.current.dirty.add(k)
    if (s.current.conflict) return
    setState('dirty')
    if (now) flush()
    else schedule()
  }

  // Ayrılırken bekleyen değişiklikler kaydedilir; sayfa kapatılırken uyarı verilir
  useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => { if (s.current.dirty.size || s.current.saving) { flush(); e.preventDefault() } }
    const hide = () => { if (document.visibilityState === 'hidden') flush() }
    window.addEventListener('beforeunload', warn)
    document.addEventListener('visibilitychange', hide)
    return () => { window.removeEventListener('beforeunload', warn); document.removeEventListener('visibilitychange', hide); flush() }
  }, [flush])

  // ---- çakışma ----
  const loadTheirs = () => {
    if (!conflict) return
    const c = s.current
    c.dirty.clear()
    c.conflict = false
    c.version = conflict.version
    setNote((old) => ({ ...conflict, attachments: conflict.attachments ?? old?.attachments, shares: conflict.shares ?? old?.shares }))
    setDraft(fromNote(conflict))
    setConflict(null)
    setState('saved')
  }
  const keepMine = () => {
    if (!conflict) return
    const c = s.current
    c.version = conflict.version
    c.conflict = false
    for (const f of ['title', 'body', 'tags'] as Field[]) c.dirty.add(f)
    setConflict(null)
    flush()
  }

  // ---- ekler ----
  const ensureId = async () => {
    if (s.current.id !== null) return s.current.id
    if (s.current.creating) return s.current.creating
    s.current.dirty.add('body')
    return flush()
  }

  const uploadFiles = async (list: File[], pos?: number, asLink = true) => {
    if (!canEdit || !list.length) return
    const ok = list.filter((f) => {
      if (f.size > MAX_FILE) { toast.err(`${f.name}: dosya 20 MB'tan büyük olamaz.`); return false }
      return true
    })
    if (!ok.length) return
    const noteId = await ensureId()
    if (noteId === null) { toast.err('Not kaydedilemediği için dosya eklenemedi.'); return }
    for (const f of ok) {
      setUploading((n) => n + 1)
      try {
        const form = new FormData()
        form.append('file', f, f.name || 'resim.png')
        const a = await upload<Attachment>(`/api/attachments?kind=note&ref=${noteId}`, form)
        setNote((n) => n ? { ...n, attachments: [...(n.attachments ?? []), a] } : n)
        if (asLink) {
          const url = a.url || `/api/attachments/${a.id}`
          const md = isImage(f) || isImage(a) ? `![${altText(a.filename || f.name)}](${url})` : `[${altText(a.filename || f.name)}](${url})`
          if (editor.current && effMode !== 'preview') editor.current.insert(md, pos)
          else change({ body: (s.current.draft.body.replace(/\n*$/, '') + '\n\n' + md + '\n').replace(/^\n+/, '') })
        }
      } catch (e) {
        toast.err(`${f.name}: ${(e as Error).message}`)
      } finally {
        setUploading((n) => n - 1)
      }
    }
  }

  const removeAttachment = async (a: Attachment) => {
    try {
      await api.del(`/api/attachments/${a.id}`)
      setNote((n) => n ? { ...n, attachments: (n.attachments ?? []).filter((x) => x.id !== a.id) } : n)
      toast.ok('Ek silindi')
    } catch (e) { toast.err((e as Error).message) }
  }

  // ---- diğer işlemler ----
  const remove = async () => {
    if (!s.current.id) return
    try {
      window.clearTimeout(s.current.timer)
      s.current.dirty.clear()
      await api.del(`/api/notes/${s.current.id}`)
      toast.ok('Not silindi')
      onDeleted(s.current.id)
    } catch (e) { toast.err((e as Error).message) }
  }

  if (loadErr) return (
    <Pane onBack={onBack}>
      <div className="p-6"><ErrorBox>{loadErr}</ErrorBox></div>
    </Pane>
  )
  if (id !== null && !note) return (
    <Pane onBack={onBack}>
      <div className="space-y-3 p-4 sm:p-6"><Skeleton className="h-8 w-2/3" /><Skeleton className="h-4 w-1/3" /><Skeleton className="h-40 w-full" /></div>
    </Pane>
  )

  const atts = note?.attachments ?? []
  const shares = note?.shares ?? []
  const folderName = draft.folderId ? folders.find((f) => f.id === draft.folderId)?.name ?? 'Klasör' : 'Klasör yok'

  const modeTabs = canEdit && (
    <div className="inline-flex h-8 items-center rounded-lg bg-muted p-[3px] text-muted-foreground" role="tablist" aria-label="Görünüm">
      {([['edit', 'Düzenle', PenLine], ['preview', 'Önizleme', Eye], ...(wide ? [['split', 'Yan yana', Columns2]] : [])] as [Mode, string, typeof Eye][]).map(([m, l, I]) => (
        <button key={m} type="button" role="tab" aria-selected={effMode === m} onClick={() => setMode(m)} title={l}
          className={cn('inline-flex h-full items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium cursor-pointer',
            effMode === m ? 'bg-background text-foreground shadow-sm dark:bg-input/40' : 'hover:text-foreground')}>
          <I size={14} className={cn(m !== 'split' && 'hidden sm:block')} /> <span className={cn(m === 'split' && 'hidden 2xl:inline')}>{l}</span>
        </button>
      ))}
    </div>
  )

  const tool = (label: string, Icon: typeof Bold, run: () => void) => (
    <button type="button" aria-label={label} title={label}
      // Dokunurken editör odağını kaybetmesin (telefonda klavye kapanmasın)
      onMouseDown={(e) => e.preventDefault()}
      onClick={run}
      className="inline-flex size-9 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground active:bg-accent cursor-pointer">
      <Icon size={17} />
    </button>
  )

  const editorEl = (
    <Suspense fallback={<div className="p-4"><Skeleton className="h-32 w-full" /></div>}>
      <MarkdownEditor value={draft.body} onChange={(v) => change({ body: v })} apiRef={editor}
        onFiles={(f, pos) => uploadFiles(f, pos)} placeholder="Yazmaya başla… Markdown kullanabilirsin." />
    </Suspense>
  )
  const previewEl = (
    <div className="h-full overflow-y-auto px-4 py-3 pb-24">
      {draft.body.trim() ? <Markdown text={draft.body} className="max-w-[72ch] text-[15px]" /> : <p className="text-sm text-muted-foreground">Bu not boş.</p>}
    </div>
  )

  return (
    <Pane
      onBack={onBack}
      header={<>
        {modeTabs}
        {!canEdit && <Tag tone="amber"><Lock size={12} className="mr-1 inline" />Sadece görüntüleme</Tag>}
        <div className="ml-auto flex items-center gap-1">
          <SaveBadge state={state} err={saveErr} uploading={uploading} onRetry={() => flush()} />
          {isOwner && id !== null && (
            <Button variant="ghost" size="icon" className="size-9" title="Paylaş" aria-label="Paylaş" onClick={() => setShare(true)}>
              <Share2 size={17} />
            </Button>
          )}
          {(atts.length > 0 || canEdit) && (
            <Button variant="ghost" size="icon" className="relative size-9" title="Ekler" aria-label="Ekler" onClick={() => setFiles(true)}>
              <Paperclip size={17} />
              {atts.length > 0 && <span className="absolute right-0.5 top-0.5 min-w-4 rounded-full bg-primary px-1 text-[10px] leading-4 text-primary-foreground">{atts.length}</span>}
            </Button>
          )}
          {isOwner && canEdit && (
            <Menu trigger={(open) => <Button variant="ghost" size="icon" className="size-9" aria-label="Diğer işlemler" onClick={open}><MoreHorizontal size={17} /></Button>}>
              {(close) => <>
                <MenuItem onClick={() => { close(); change({ pinned: !draft.pinned }, true) }}>{draft.pinned ? <><PinOff size={16} /> Sabitlemeyi kaldır</> : <><Pin size={16} /> Sabitle</>}</MenuItem>
                <MenuItem onClick={() => { close(); setFolderPick(true) }}><Folder size={16} /> Klasöre taşı</MenuItem>
                {id !== null && <MenuItem onClick={() => { close(); change({ archived: !draft.archived }, true); toast.ok(draft.archived ? 'Not arşivden çıkarıldı' : 'Not arşivlendi') }}>
                  {draft.archived ? <><ArchiveRestore size={16} /> Arşivden çıkar</> : <><Archive size={16} /> Arşivle</>}
                </MenuItem>}
                {id !== null && <>
                  <div className="-mx-1 my-1 h-px bg-border" />
                  <MenuItem danger onClick={() => { close(); setDel(true) }}><Trash2 size={16} /> Notu sil</MenuItem>
                </>}
              </>}
            </Menu>
          )}
        </div>
      </>}
    >
      {conflict && (
        <div className="mx-3 mt-3 rounded-lg border border-warning/40 bg-warning/10 px-3 py-2.5 text-sm sm:mx-4">
          <div className="flex items-start gap-2">
            <TriangleAlert size={16} className="mt-0.5 shrink-0 text-warning" />
            <div className="min-w-0 flex-1">
              <b className="font-medium">Bu not başka bir yerde değiştirildi</b>
              <p className="text-[13px] text-muted-foreground">
                {conflict.updatedBy ? `${conflict.updatedBy} ` : ''}{ago(conflict.updatedAt)} kaydetti. Değişikliklerin henüz kaydedilmedi.
              </p>
              <div className="mt-2 flex flex-wrap gap-2">
                <Button size="sm" onClick={loadTheirs}>Onların sürümünü yükle</Button>
                <Button size="sm" variant="default" onClick={keepMine}>Benimkini yine de kaydet</Button>
              </div>
            </div>
          </div>
        </div>
      )}

      <div className="px-4 pt-3">
        {canEdit ? (
          <input value={draft.title} onChange={(e) => change({ title: e.target.value })} placeholder="Başlık" maxLength={200} aria-label="Not başlığı"
            className="w-full bg-transparent text-xl font-semibold tracking-tight outline-none placeholder:text-muted-foreground/60 sm:text-2xl" />
        ) : (
          <h2 className="text-xl font-semibold tracking-tight sm:text-2xl">{draft.title || 'Adsız not'}</h2>
        )}
        <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-muted-foreground">
          {isOwner && canEdit ? (
            <button type="button" onClick={() => setFolderPick(true)} className="inline-flex items-center gap-1 rounded hover:text-foreground cursor-pointer">
              <Folder size={13} /> {folderName}
            </button>
          ) : note && !note.isOwner ? (
            <span className="inline-flex items-center gap-1"><Users size={13} /> {note.ownerName || note.owner}</span>
          ) : null}
          {draft.pinned && <span className="inline-flex items-center gap-1"><Pin size={13} /> Sabit</span>}
          {draft.archived && <span className="inline-flex items-center gap-1"><Archive size={13} /> Arşivde</span>}
          {isOwner && shares.length > 0 && (
            <button type="button" onClick={() => setShare(true)} className="inline-flex items-center gap-1 hover:text-foreground cursor-pointer">
              <Users size={13} /> {shares.length} kişiyle paylaşılıyor
            </button>
          )}
          {note && <span title={dateTime(note.updatedAt)}>{ago(note.updatedAt)}{note.updatedBy && note.updatedBy !== note.owner ? ` · ${note.updatedBy}` : ''}</span>}
        </div>
        <TagEditor tags={draft.tags} canEdit={canEdit} onChange={(tags) => change({ tags })} />
      </div>

      {canEdit && effMode !== 'preview' && (
        <div className="mt-2 flex items-center gap-0.5 overflow-x-auto border-y px-2 py-0.5 [scrollbar-width:none]" role="toolbar" aria-label="Biçimlendirme">
          {tool('Başlık', Heading, () => editor.current?.linePrefix('## '))}
          {tool('Kalın', Bold, () => editor.current?.wrap('**', 'kalın'))}
          {tool('İtalik', Italic, () => editor.current?.wrap('*', 'italik'))}
          {tool('Liste', List, () => editor.current?.linePrefix('- '))}
          {tool('Yapılacak listesi', ListTodo, () => editor.current?.linePrefix('- [ ] '))}
          {tool('Bağlantı', Link2, () => editor.current?.link())}
          {tool('Kod', Code, () => editor.current?.code())}
          {tool('Resim ekle', ImagePlus, () => imgPick.current?.click())}
        </div>
      )}
      {(!canEdit || effMode === 'preview') && <div className="mt-2 border-t" />}

      <div className={cn('min-h-0 flex-1', effMode === 'split' && 'grid grid-cols-2 divide-x')}>
        {effMode === 'edit' && editorEl}
        {effMode === 'preview' && previewEl}
        {effMode === 'split' && <>{editorEl}{previewEl}</>}
      </div>

      <input ref={imgPick} type="file" accept="image/png,image/jpeg,image/gif,image/webp" multiple hidden
        onChange={(e) => { uploadFiles(Array.from(e.target.files ?? [])); e.target.value = '' }} />
      <input ref={filePick} type="file" multiple hidden
        onChange={(e) => { uploadFiles(Array.from(e.target.files ?? [])); e.target.value = '' }} />

      <Sheet open={files} onClose={() => setFiles(false)} label="Ekler">
        <div className="p-5 pt-4">
          <h3 className="mb-1 font-semibold">Ekler</h3>
          <p className="mb-3 text-[13px] text-muted-foreground">Resimler nota eklenir, diğer dosyalar bağlantı olarak. En fazla 20 MB.</p>
          {atts.length === 0 ? <p className="py-4 text-center text-sm text-muted-foreground">Henüz ek yok.</p> : (
            <ul className="divide-y rounded-lg border">
              {atts.map((a) => (
                <li key={a.id} className="flex items-center gap-3 px-3 py-2">
                  {isImage(a)
                    ? <img src={a.url || `/api/attachments/${a.id}`} alt="" className="size-10 shrink-0 rounded object-cover bg-muted" loading="lazy" />
                    : <span className="grid size-10 shrink-0 place-items-center rounded bg-muted text-muted-foreground"><Paperclip size={16} /></span>}
                  <span className="grid min-w-0 flex-1">
                    <span className="truncate text-sm">{a.filename}</span>
                    <span className="text-xs text-muted-foreground">{bytes(a.size)} · {ago(a.createdAt)}</span>
                  </span>
                  <a href={a.url || `/api/attachments/${a.id}`} download={a.filename} aria-label={`${a.filename} indir`}
                    className="inline-flex size-9 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground"><Download size={16} /></a>
                  {canEdit && <DeleteAttachment onConfirm={() => removeAttachment(a)} />}
                </li>
              ))}
            </ul>
          )}
          {canEdit && (
            <Button className="mt-3 w-full" onClick={() => filePick.current?.click()} loading={uploading > 0}><Plus size={15} /> Dosya ekle</Button>
          )}
        </div>
      </Sheet>

      {isOwner && id !== null && note && (
        <ShareDialog open={share} onClose={() => setShare(false)} noteId={id} shares={shares} owner={note.owner}
          onSaved={(list) => setNote((n) => n ? { ...n, shares: list } : n)} />
      )}

      <FolderPicker open={folderPick} onClose={() => setFolderPick(false)} folders={folders} value={draft.folderId}
        onPick={(folderId) => { setFolderPick(false); change({ folderId }, true) }} />

      <Dialog open={del} onClose={() => setDel(false)} title="Not silinsin mi?"
        description={`“${draft.title || 'Adsız not'}” ve ekleri kalıcı olarak silinir${shares.length ? `; paylaştığın ${shares.length} kişi de artık göremez` : ''}. Bu işlem geri alınamaz.`}
        footer={<><Button onClick={() => setDel(false)}>Vazgeç</Button><Button variant="destructive" onClick={() => { setDel(false); remove() }}><Trash2 size={15} /> Sil</Button></>}>
        <p className="text-sm text-muted-foreground">Sadece saklamak istiyorsan arşivleyebilirsin.</p>
      </Dialog>
    </Pane>
  )
}

// Editör panelinin çerçevesi: üst çubuk (geri, görünüm, işlemler) ve içerik
function Pane({ onBack, header, children }: { onBack?: () => void; header?: ReactNode; children: ReactNode }) {
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-12 shrink-0 items-center gap-2 border-b px-2 sm:px-3">
        {onBack && (
          <Button variant="ghost" size="icon" className="size-9" onClick={onBack} aria-label="Notlara dön" title="Notlara dön"><ArrowLeft size={18} /></Button>
        )}
        {header}
      </div>
      {children}
    </div>
  )
}

function SaveBadge({ state, err, uploading, onRetry }: { state: SaveState; err: string; uploading: number; onRetry: () => void }) {
  if (uploading > 0) return <span className="inline-flex items-center gap-1.5 px-1 text-xs text-muted-foreground"><LoaderCircle size={13} className="animate-spin" /> Yükleniyor…</span>
  if (state === 'saving' || state === 'dirty') return <span className="inline-flex items-center gap-1.5 px-1 text-xs text-muted-foreground" aria-live="polite"><LoaderCircle size={13} className="animate-spin" /> <span className="hidden sm:inline">Kaydediliyor…</span></span>
  if (state === 'saved') return <span className="inline-flex items-center gap-1 px-1 text-xs text-muted-foreground" aria-live="polite"><Check size={13} className="text-success" /> <span className="hidden sm:inline">Kaydedildi</span></span>
  if (state === 'error') return (
    <button onClick={onRetry} title={err} className="inline-flex items-center gap-1 rounded px-1 text-xs text-destructive cursor-pointer">
      <CloudOff size={13} /> <span className="hidden sm:inline">Kaydedilemedi ·</span> Tekrar dene
    </button>
  )
  if (state === 'conflict') return <span className="inline-flex items-center gap-1 px-1 text-xs text-warning"><TriangleAlert size={13} /> <span className="hidden sm:inline">Çakışma</span></span>
  return null
}

function DeleteAttachment({ onConfirm }: { onConfirm: () => void }) {
  const [armed, setArmed] = useState(false)
  useEffect(() => { if (!armed) return; const t = window.setTimeout(() => setArmed(false), 3000); return () => window.clearTimeout(t) }, [armed])
  return (
    <button type="button" onClick={() => { if (armed) { setArmed(false); onConfirm() } else setArmed(true) }}
      aria-label={armed ? 'Silmeyi onayla' : 'Eki sil'} title={armed ? 'Silmek için tekrar dokun' : 'Eki sil'}
      className={cn('inline-flex h-9 items-center justify-center rounded-md text-xs cursor-pointer',
        armed ? 'bg-destructive px-2 text-white' : 'w-9 text-muted-foreground hover:bg-destructive/10 hover:text-destructive')}>
      {armed ? 'Sil?' : <Trash2 size={16} />}
    </button>
  )
}

function TagEditor({ tags, canEdit, onChange }: { tags: string[]; canEdit: boolean; onChange: (t: string[]) => void }) {
  const [text, setText] = useState('')
  const [adding, setAdding] = useState(false)
  const add = (raw: string) => {
    const parts = raw.split(',').map((x) => x.trim().replace(/^#/, '').slice(0, 40)).filter(Boolean)
    const next = [...tags]
    for (const p of parts) if (!next.some((t) => t.toLocaleLowerCase('tr') === p.toLocaleLowerCase('tr'))) next.push(p)
    if (next.length !== tags.length) onChange(next.slice(0, 20))
    setText('')
  }
  if (!canEdit && tags.length === 0) return null
  return (
    <div className="mt-2 flex flex-wrap items-center gap-1.5">
      {tags.map((t) => (
        <span key={t} className="inline-flex h-6 items-center gap-0.5 rounded-full bg-muted pl-2 pr-1 text-xs">
          #{t}
          {canEdit && <button type="button" onClick={() => onChange(tags.filter((x) => x !== t))} aria-label={`${t} etiketini kaldır`}
            className="grid size-5 place-items-center rounded-full text-muted-foreground hover:text-foreground cursor-pointer"><X size={11} /></button>}
          {!canEdit && <span className="pr-1" />}
        </span>
      ))}
      {canEdit && (adding ? (
        <input autoFocus value={text} placeholder="etiket" maxLength={40} enterKeyHint="done"
          onChange={(e) => { const v = e.target.value; if (v.includes(',')) add(v); else setText(v) }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') { e.preventDefault(); add(text) }
            if (e.key === 'Escape') { setText(''); setAdding(false) }
            if (e.key === 'Backspace' && !text && tags.length) onChange(tags.slice(0, -1))
          }}
          onBlur={() => { add(text); setAdding(false) }}
          className="h-6 w-28 rounded-full border bg-transparent px-2 text-base outline-none sm:text-xs" />
      ) : (
        <button type="button" onClick={() => setAdding(true)} className="inline-flex h-6 items-center gap-1 rounded-full border border-dashed px-2 text-xs text-muted-foreground hover:text-foreground cursor-pointer">
          <Plus size={11} /> Etiket
        </button>
      ))}
    </div>
  )
}

export function FolderPicker({ open, onClose, folders, value, onPick, exclude, title = 'Klasöre taşı', noneLabel = 'Klasör yok' }: {
  open: boolean; onClose: () => void; folders: NoteFolder[]; value: number | null; onPick: (id: number | null) => void
  exclude?: Set<number>; title?: string; noneLabel?: string
}) {
  const [sel, setSel] = useState<string>(value === null ? '' : String(value))
  useEffect(() => { if (open) setSel(value === null ? '' : String(value)) }, [open, value])
  const tree = folderTree(folders).filter((x) => !exclude?.has(x.f.id))
  return (
    <Dialog open={open} onClose={onClose} title={title}
      footer={<><Button onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={() => onPick(sel === '' ? null : Number(sel))}>Taşı</Button></>}>
      <Select value={sel} onChange={(e) => setSel(e.target.value)} aria-label="Klasör" className="h-10 text-base sm:text-sm">
        <option value="">{noneLabel}</option>
        {tree.map(({ f, depth }) => <option key={f.id} value={f.id}>{'\u00a0\u00a0'.repeat(depth * 2) + (depth ? '↳ ' : '') + f.name}</option>)}
      </Select>
    </Dialog>
  )
}
