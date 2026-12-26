// Albümler: liste (benim + benimle paylaşılanlar) ve albüm görünümü.
import { useCallback, useEffect, useMemo, useState } from 'react'
import { ArrowLeft, CheckSquare, Images, MoreHorizontal, Pencil, Plus, Share2, Star, Trash2, Users } from 'lucide-react'
import { albumsApi, is503, type Album, type GalleryItem } from '../../lib/gallery'
import { Button, Dialog, ErrorBox, Menu, MenuItem, Skeleton, toast } from '../ui'
import { AlbumShareDialog, Cover, NameDialog } from './dialogs'
import { Lightbox } from './Lightbox'
import { PhotoGrid, SelectionBar } from './PhotoGrid'
import { EmptyState } from './states'
import { useViewer } from './useViewer'

export function AlbumsList({ me, canEdit, onOpen, onNotReady }: { me: string; canEdit: boolean; onOpen: (id: number) => void; onNotReady: () => void }) {
  const [albums, setAlbums] = useState<Album[] | null>(null)
  const [err, setErr] = useState('')
  const [creating, setCreating] = useState(false)

  const load = useCallback(() => {
    albumsApi.list().then((l) => { setAlbums(l ?? []); setErr('') })
      .catch((e) => { if (is503(e)) onNotReady(); setErr((e as Error).message); setAlbums([]) })
  }, [onNotReady])
  useEffect(() => { load() }, [load])

  const mine = useMemo(() => (albums ?? []).filter((a) => a.owner === me), [albums, me])
  const shared = useMemo(() => (albums ?? []).filter((a) => a.owner !== me), [albums, me])

  if (albums === null) {
    return <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">{Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="aspect-square rounded-xl" />)}</div>
  }

  return (
    <div className="space-y-6">
      {err && <ErrorBox>{err}</ErrorBox>}
      <section>
        <div className="mb-3 flex items-center justify-between gap-2">
          <h2 className="text-sm font-semibold">Albümlerim</h2>
          {canEdit && <Button size="sm" onClick={() => setCreating(true)}><Plus size={15} /> Yeni albüm</Button>}
        </div>
        {mine.length === 0 ? (
          <EmptyState icon={<Images size={24} />} title="Henüz albümün yok">
            Fotoğraflar sekmesinde fotoğraflara basılı tut (masaüstünde köşedeki daireye tıkla), sonra "Albüme ekle" ile yeni bir albüm oluştur.
          </EmptyState>
        ) : <AlbumGrid albums={mine} me={me} onOpen={onOpen} />}
      </section>
      {shared.length > 0 && (
        <section>
          <h2 className="mb-3 text-sm font-semibold">Benimle paylaşılanlar</h2>
          <AlbumGrid albums={shared} me={me} onOpen={onOpen} />
        </section>
      )}
      <NameDialog open={creating} onClose={() => setCreating(false)} title="Yeni albüm" label="Albüm adı" confirm="Oluştur"
        onSubmit={async (n) => { const a = await albumsApi.create(n); toast.ok(`"${n}" albümü oluşturuldu`); onOpen(a.id) }} />
    </div>
  )
}

function AlbumGrid({ albums, me, onOpen }: { albums: Album[]; me: string; onOpen: (id: number) => void }) {
  return (
    <div className="grid grid-cols-2 gap-x-3 gap-y-4 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
      {albums.map((a) => (
        <button key={a.id} type="button" onClick={() => onOpen(a.id)} className="group min-w-0 text-left cursor-pointer">
          <span className="relative block">
            <Cover id={a.coverId} className="aspect-square w-full rounded-xl transition-opacity group-hover:opacity-90" />
            {(a.owner !== me || a.sharedWith > 0) && (
              <span className="absolute right-2 top-2 grid size-6 place-items-center rounded-full bg-black/55 text-white" title={a.owner !== me ? 'Seninle paylaşıldı' : `${a.sharedWith} kişiyle paylaşıldı`}>
                <Users size={13} />
              </span>
            )}
          </span>
          <span className="mt-1.5 block truncate text-sm font-medium">{a.name}</span>
          <span className="block truncate text-xs text-muted-foreground">
            {a.count} öğe{a.owner !== me ? ` · ${a.ownerName || a.owner}` : a.sharedWith > 0 ? ` · ${a.sharedWith} kişiyle paylaşıldı` : ''}
          </span>
        </button>
      ))}
    </div>
  )
}

export function AlbumView({ id, me, canEdit, canOpenFiles, onBack, onNotReady }: {
  id: number; me: string; canEdit: boolean; canOpenFiles: boolean; onBack: () => void; onNotReady: () => void
}) {
  const [album, setAlbum] = useState<Album | null>(null)
  const [items, setItems] = useState<GalleryItem[] | null>(null)
  const [err, setErr] = useState('')
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [dlg, setDlg] = useState<'' | 'rename' | 'share' | 'delete'>('')
  const [busy, setBusy] = useState(false)
  const viewer = useViewer(items)

  const load = useCallback(() => {
    albumsApi.get(id).then((d) => { setAlbum(d.album); setItems(d.items ?? []); setErr('') })
      .catch((e) => { if (is503(e)) onNotReady(); setErr((e as Error).message); setItems([]) })
  }, [id, onNotReady])
  useEffect(() => { load() }, [load])

  const owner = !!album && album.owner === me
  const canManage = owner && canEdit
  const toggle = useCallback((fid: number) => {
    setSelecting(true)
    setSelected((s) => { const n = new Set(s); if (n.has(fid)) n.delete(fid); else n.add(fid); return n })
  }, [])
  const endSelect = () => { setSelecting(false); setSelected(new Set()) }

  const setCover = async (it: GalleryItem) => {
    try { const a = await albumsApi.update(id, { coverId: it.id }); setAlbum((p) => (a && typeof a === 'object' && 'id' in a ? { ...p!, ...a } : { ...p!, coverId: it.id })); toast.ok('Albüm kapağı değişti') }
    catch (e) { toast.err((e as Error).message) }
  }
  const removeItems = async (ids: number[]) => {
    setBusy(true)
    let ok = 0
    for (const fid of ids) {
      try { await albumsApi.removeItem(id, fid); ok++ } catch (e) { toast.err((e as Error).message); break }
    }
    setBusy(false)
    if (ok) {
      setItems((l) => l?.filter((x) => !ids.includes(x.id)) ?? l)
      setAlbum((a) => a && { ...a, count: Math.max(0, a.count - ok) })
      toast.ok(`${ok} öğe albümden çıkarıldı`)
    }
    endSelect()
  }
  const del = async () => {
    setBusy(true)
    try { await albumsApi.remove(id); toast.ok('Albüm silindi'); onBack() }
    catch (e) { toast.err((e as Error).message) } finally { setBusy(false); setDlg('') }
  }

  return (
    <div className={selecting ? 'pb-20' : ''}>
      <div className="mb-4 flex items-center gap-2">
        <Button variant="ghost" size="icon" className="size-9" onClick={onBack} aria-label="Albümlere dön"><ArrowLeft size={18} /></Button>
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-lg font-semibold leading-tight">{album?.name ?? (err ? 'Albüm' : '…')}</h2>
          {album && (
            <p className="truncate text-xs text-muted-foreground">
              {album.count} öğe{!owner ? ` · ${album.ownerName || album.owner} paylaştı` : album.sharedWith > 0 ? ` · ${album.sharedWith} kişiyle paylaşıldı` : ''}
            </p>
          )}
        </div>
        {canManage && items && items.length > 0 && !selecting && (
          <Button variant="ghost" size="sm" className="h-9" onClick={() => setSelecting(true)} aria-label="Seç"><CheckSquare size={15} /> <span className="hidden sm:inline">Seç</span></Button>
        )}
        {canManage && (
          <Button size="sm" className="h-9" onClick={() => setDlg('share')} aria-label="Paylaş"><Share2 size={15} /> <span className="hidden sm:inline">Paylaş</span></Button>
        )}
        {canManage && (
          <Menu trigger={(t) => <Button variant="ghost" size="icon" className="size-9" onClick={t} aria-label="Albüm işlemleri"><MoreHorizontal size={18} /></Button>}>
            {(close) => (
              <>
                <MenuItem onClick={() => { close(); setDlg('rename') }}><Pencil size={15} /> Yeniden adlandır</MenuItem>
                <MenuItem onClick={() => { close(); setDlg('share') }}><Share2 size={15} /> Paylaş</MenuItem>
                <MenuItem danger onClick={() => { close(); setDlg('delete') }}><Trash2 size={15} /> Albümü sil</MenuItem>
              </>
            )}
          </Menu>
        )}
      </div>

      {err && <ErrorBox>{err}</ErrorBox>}
      {items === null ? (
        <div className="grid grid-cols-3 gap-0.5 sm:grid-cols-4 md:grid-cols-5 lg:grid-cols-6">{Array.from({ length: 12 }, (_, i) => <Skeleton key={i} className="aspect-square rounded-none" />)}</div>
      ) : items.length === 0 && !err ? (
        <EmptyState icon={<Images size={24} />} title="Albüm boş">
          {canManage ? 'Fotoğraflar sekmesinde fotoğrafları seçip "Albüme ekle" ile bu albüme ekleyebilirsin.' : 'Albüm sahibi henüz fotoğraf eklememiş.'}
        </EmptyState>
      ) : (
        <PhotoGrid items={items} grouped={false} selecting={selecting} selected={selected} onOpen={viewer.openAt} onToggle={toggle} selectable={canManage} me={me} />
      )}

      {selecting && (
        <SelectionBar count={selected.size} onCancel={endSelect}>
          {selected.size === 1 && (
            <Button size="sm" className="h-9" aria-label="Kapak yap" onClick={() => { const it = items?.find((x) => selected.has(x.id)); if (it) setCover(it); endSelect() }}>
              <Star size={15} /> <span className="hidden sm:inline">Kapak yap</span>
            </Button>
          )}
          <Button size="sm" variant="destructive" className="h-9" disabled={!selected.size} loading={busy} onClick={() => removeItems([...selected])}>
            <Trash2 size={15} /> Çıkar
          </Button>
        </SelectionBar>
      )}

      {viewer.open && (
        <Lightbox items={viewer.list} index={viewer.index} onIndex={viewer.setIndex} onClose={viewer.close} me={me}
          actions={{
            canOpenFiles,
            onSetCover: canManage ? setCover : undefined,
            onRemove: canManage ? (it) => { removeItems([it.id]); if (viewer.list.length <= 1) viewer.close() } : undefined,
          }} />
      )}

      {album && (
        <>
          <NameDialog open={dlg === 'rename'} onClose={() => setDlg('')} title="Albümü yeniden adlandır" label="Albüm adı" initial={album.name} confirm="Kaydet"
            onSubmit={async (n) => { await albumsApi.update(id, { name: n }); setAlbum((a) => a && { ...a, name: n }); toast.ok('Albüm adı değişti') }} />
          <AlbumShareDialog open={dlg === 'share'} onClose={() => setDlg('')} album={album}
            onSaved={(list) => setAlbum((a) => a && { ...a, shares: list, sharedWith: list.length })} />
          <Dialog open={dlg === 'delete'} onClose={() => setDlg('')} title="Albüm silinsin mi?"
            description="Sadece albüm silinir; içindeki fotoğraf ve videolar Dosyalarım'da kalır. Paylaştığın kişiler albüme erişemez."
            footer={<><Button onClick={() => setDlg('')}>Vazgeç</Button><Button variant="destructive" loading={busy} onClick={del}>Albümü sil</Button></>}>
            <p className="text-sm text-muted-foreground">"{album.name}" · {album.count} öğe</p>
          </Dialog>
        </>
      )}
    </div>
  )
}
