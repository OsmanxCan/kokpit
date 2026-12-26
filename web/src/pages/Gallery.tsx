// Galeri: Dosyalarım'daki fotoğraf ve videoların zaman çizelgesi, albümler ve görüntüleyici.
// Adres çubuğu: ?album=<id> albümü, ?foto=<id> görüntüleyiciyi açar, ?sekme=albumler albüm listesini.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { CheckSquare, FolderOpen, Images, Plus, Settings2, Upload } from 'lucide-react'
import { Link } from 'react-router-dom'
import { ApiError } from '../lib/api'
import { ensurePhotosFolder, is503, PHOTOS_FOLDER, timeline, type GalleryItem, type Source } from '../lib/gallery'
import { can, isAdmin, useMe, usePerm } from '../lib/me'
import { enqueueUploads, onUploaded } from '../lib/upload'
import { Button, ErrorBox, Skeleton, Tabs, cn, toast } from '../components/ui'
import { AlbumsList, AlbumView } from '../components/gallery/Albums'
import { AddToAlbumDialog, SettingsSheet } from '../components/gallery/dialogs'
import { Lightbox } from '../components/gallery/Lightbox'
import { PhotoGrid, SelectionBar } from '../components/gallery/PhotoGrid'
import { EmptyState, NoAccess, NotReady } from '../components/gallery/states'
import { useViewer } from '../components/gallery/useViewer'

const SOURCES: { id: Source; label: string }[] = [
  { id: 'all', label: 'Tümü' },
  { id: 'mine', label: 'Benim' },
  { id: 'shared', label: 'Paylaşılan' },
]

export default function Gallery() {
  const { me } = useMe()
  const perm = usePerm('gallery')
  const canUpload = can(me, 'files', 'edit')
  const canOpenFiles = can(me, 'files', 'view')
  const [params, setParams] = useSearchParams()
  const [notReady, setNotReady] = useState(false)
  const [settings, setSettings] = useState(false)
  const markNotReady = useCallback(() => setNotReady(true), [])

  const albumRaw = params.get('album')
  const albumId = albumRaw && /^\d+$/.test(albumRaw) ? Number(albumRaw) : null
  const tab: 'photos' | 'albums' = albumId || params.get('sekme') === 'albumler' ? 'albums' : 'photos'

  const setTab = (t: 'photos' | 'albums') => {
    const p = new URLSearchParams()
    if (t === 'albums') p.set('sekme', 'albumler')
    setParams(p, { replace: true })
  }
  const openAlbum = (id: number) => setParams(new URLSearchParams({ album: String(id) }))
  const backToAlbums = () => setParams(new URLSearchParams({ sekme: 'albumler' }), { replace: true })

  if (!perm.view) return <NoAccess app="Galeri" />
  if (notReady || (me.workspace && !me.workspace.ready)) return <NotReady app="Galeri" admin={isAdmin(me)} />

  return (
    <div className="mx-auto w-full max-w-[1600px]">
      {!albumId && (
        <div className="mb-4 flex items-center gap-2">
          <Tabs value={tab} onChange={setTab} items={[{ id: 'photos', label: 'Fotoğraflar' }, { id: 'albums', label: 'Albümler' }]} />
          <div className="ml-auto flex items-center gap-1">
            {canUpload && <UploadButton me={me.username} />}
            <Button variant="ghost" size="icon" className="size-9" onClick={() => setSettings(true)} aria-label="Galeri ayarları" title="Galeri ayarları"><Settings2 size={18} /></Button>
          </div>
        </div>
      )}

      {albumId ? (
        <AlbumView key={albumId} id={albumId} me={me.username} canEdit={perm.edit} canOpenFiles={canOpenFiles} onBack={backToAlbums} onNotReady={markNotReady} />
      ) : tab === 'albums' ? (
        <AlbumsList me={me.username} canEdit={perm.edit} onOpen={openAlbum} onNotReady={markNotReady} />
      ) : (
        <Timeline me={me.username} canEdit={perm.edit} canUpload={canUpload} canOpenFiles={canOpenFiles} onNotReady={markNotReady} />
      )}

      <SettingsSheet open={settings} onClose={() => setSettings(false)} />
    </div>
  )
}

// Telefonda galeriden çoklu seçim; dosyalar Dosyalarım → Fotoğraflar klasörüne yüklenir
function UploadButton({ me }: { me: string }) {
  const input = useRef<HTMLInputElement>(null)
  const [busy, setBusy] = useState(false)
  const pick = async (files: FileList | null) => {
    if (!files || files.length === 0) return
    const list = Array.from(files)
    setBusy(true)
    try {
      const folder = await ensurePhotosFolder(me)
      enqueueUploads(list, folder, { autoRename: true, folderName: PHOTOS_FOLDER })
    } catch (e) {
      toast.err(e instanceof ApiError && e.status === 403 ? 'Dosya yükleme iznin yok.' : (e as Error).message)
    } finally {
      setBusy(false)
      if (input.current) input.current.value = ''
    }
  }
  return (
    <>
      <input ref={input} type="file" accept="image/*,video/*" multiple hidden onChange={(e) => pick(e.target.files)} />
      <Button variant="default" size="sm" className="h-9" loading={busy} onClick={() => input.current?.click()} title={`Dosyalarım → ${PHOTOS_FOLDER} klasörüne yüklenir`}>
        {!busy && <Upload size={15} />} Yükle
      </Button>
    </>
  )
}

function Timeline({ me, canEdit, canUpload, canOpenFiles, onNotReady }: {
  me: string; canEdit: boolean; canUpload: boolean; canOpenFiles: boolean; onNotReady: () => void
}) {
  const [source, setSource] = useState<Source>(() => (localStorage.getItem('galeri-kaynak') as Source) || 'all')
  const [items, setItems] = useState<GalleryItem[] | null>(null)
  const [next, setNext] = useState<number | null>(null)
  const [loadingMore, setLoadingMore] = useState(false)
  const [err, setErr] = useState('')
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [addOpen, setAddOpen] = useState<number[] | null>(null)
  const seq = useRef(0)
  const sentinel = useRef<HTMLDivElement>(null)
  const viewer = useViewer(items)

  const loadFirst = useCallback(async (quiet = false) => {
    const my = ++seq.current
    if (!quiet) { setItems(null); setNext(null) }
    try {
      const r = await timeline(source)
      if (my !== seq.current) return
      setItems(r.items ?? [])
      setNext(r.next ?? null)
      setErr('')
    } catch (e) {
      if (my !== seq.current) return
      if (is503(e)) onNotReady()
      setErr((e as Error).message)
      if (!quiet) setItems([])
    }
  }, [source, onNotReady])
  useEffect(() => { loadFirst() }, [loadFirst])
  useEffect(() => { localStorage.setItem('galeri-kaynak', source) }, [source])

  const busyMore = useRef(false)
  const loadMore = useCallback(async () => {
    if (next === null || busyMore.current) return
    busyMore.current = true
    const my = seq.current
    setLoadingMore(true)
    try {
      const r = await timeline(source, next)
      if (my !== seq.current) return
      setItems((l) => {
        const seen = new Set((l ?? []).map((x) => x.id))
        return [...(l ?? []), ...(r.items ?? []).filter((x) => !seen.has(x.id))]
      })
      setNext(r.next ?? null)
    } catch (e) { toast.err((e as Error).message) } finally { busyMore.current = false; setLoadingMore(false) }
  }, [next, source])

  // Sona yaklaşınca sonraki sayfa
  useEffect(() => {
    const el = sentinel.current
    if (!el || next === null) return
    const io = new IntersectionObserver((es) => { if (es[0].isIntersecting) loadMore() }, { rootMargin: '1200px 0px' })
    io.observe(el)
    return () => io.disconnect()
  }, [loadMore, next, items])

  // Yükleme bitince zaman çizelgesi yenilenir; küçük resimler arka planda üretildiği için biraz sonra bir kez daha
  useEffect(() => {
    let t1 = 0, t2 = 0
    const off = onUploaded((f) => {
      if (f.kind !== 'image' && f.kind !== 'video') return
      window.clearTimeout(t1); window.clearTimeout(t2)
      t1 = window.setTimeout(() => loadFirst(true), 1500)
      t2 = window.setTimeout(() => loadFirst(true), 7000)
    })
    return () => { off(); window.clearTimeout(t1); window.clearTimeout(t2) }
  }, [loadFirst])

  const toggle = useCallback((id: number) => {
    setSelecting(true)
    setSelected((s) => { const n = new Set(s); if (n.has(id)) n.delete(id); else n.add(id); return n })
  }, [])
  const endSelect = () => { setSelecting(false); setSelected(new Set()) }

  const byId = useMemo(() => new Map((items ?? []).map((i) => [i.id, i])), [items])
  const selMine = [...selected].filter((id) => byId.get(id)?.owner === me)

  const addSelected = () => {
    if (!selMine.length) { toast.err('Albüme sadece kendi fotoğraf ve videoların eklenebilir.'); return }
    if (selMine.length < selected.size) toast.ok(`${selected.size - selMine.length} paylaşılan öğe atlandı (albüme sadece kendi öğelerin eklenir)`)
    setAddOpen(selMine)
  }

  return (
    <div className={selecting ? 'pb-20' : ''}>
      <div className="mb-3 flex items-center gap-2">
        <div className="flex gap-1" role="radiogroup" aria-label="Kaynak">
          {SOURCES.map((s) => (
            <button key={s.id} type="button" role="radio" aria-checked={source === s.id} onClick={() => { setSource(s.id); endSelect() }}
              className={cn('h-8 rounded-full border px-3 text-[13px] font-medium transition-colors cursor-pointer',
                source === s.id ? 'border-transparent bg-primary text-primary-foreground' : 'text-muted-foreground hover:bg-accent hover:text-foreground')}>
              {s.label}
            </button>
          ))}
        </div>
        {canEdit && items && items.length > 0 && !selecting && (
          <Button variant="ghost" size="sm" className="ml-auto h-8" onClick={() => setSelecting(true)}><CheckSquare size={15} /> Seç</Button>
        )}
      </div>

      {err && <div className="mb-3"><ErrorBox>{err}</ErrorBox></div>}

      {items === null ? (
        <div className="space-y-2">
          <Skeleton className="h-4 w-28" />
          <div className="grid grid-cols-3 gap-0.5 sm:grid-cols-4 sm:gap-1 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-8">
            {Array.from({ length: 24 }, (_, i) => <Skeleton key={i} className="aspect-square rounded-none sm:rounded-sm" />)}
          </div>
        </div>
      ) : items.length === 0 ? (
        !err && <TimelineEmpty source={source} canUpload={canUpload} canOpenFiles={canOpenFiles} />
      ) : (
        <>
          <PhotoGrid items={items} selecting={selecting} selected={selected} onOpen={viewer.openAt} onToggle={toggle} me={me} selectable={canEdit} />
          <div ref={sentinel} className="h-px" />
          {loadingMore && <p className="py-6 text-center text-sm text-muted-foreground">Yükleniyor…</p>}
          {next === null && items.length > 30 && <p className="py-6 text-center text-xs text-muted-foreground">{items.length} öğe · hepsi bu kadar</p>}
        </>
      )}

      {selecting && (
        <SelectionBar count={selected.size} onCancel={endSelect}>
          <Button size="sm" variant="default" className="h-9" disabled={!selected.size} onClick={addSelected}><Plus size={15} /> Albüme ekle</Button>
        </SelectionBar>
      )}

      {viewer.open && (
        <Lightbox items={viewer.list} index={viewer.index} onIndex={viewer.setIndex} onClose={viewer.close} me={me}
          onNearEnd={next !== null ? loadMore : undefined}
          actions={{ canOpenFiles, canAddToAlbum: (it) => canEdit && it.owner === me, onAddToAlbum: (it) => setAddOpen([it.id]) }} />
      )}

      <AddToAlbumDialog open={addOpen !== null} onClose={() => setAddOpen(null)} fileIds={addOpen ?? []} me={me} onDone={() => endSelect()} />
    </div>
  )
}

function TimelineEmpty({ source, canUpload, canOpenFiles }: { source: Source; canUpload: boolean; canOpenFiles: boolean }) {
  if (source === 'shared') {
    return (
      <EmptyState icon={<Images size={24} />} title="Seninle paylaşılan fotoğraf yok">
        Biri Dosyalarım'da bir klasörü ya da Galeri'de bir albümü seninle paylaşınca fotoğrafları burada görünür.
      </EmptyState>
    )
  }
  return (
    <EmptyState icon={<Images size={24} />} title="Henüz fotoğraf yok"
      action={<>
        {canOpenFiles && <Link to="/dosyalarim"><Button><FolderOpen size={15} /> Dosyalarım'ı aç</Button></Link>}
      </>}>
      Galeri, Dosyalarım'daki fotoğraf ve videolarını çekildikleri tarihe göre gösterir.
      {canUpload ? ` Yukarıdaki "Yükle" ile telefonundan fotoğraf seçebilirsin; Dosyalarım → ${PHOTOS_FOLDER} klasörüne kaydedilir.` : ''}
    </EmptyState>
  )
}
