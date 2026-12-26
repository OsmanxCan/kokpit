// Çalma listeleri (sadece kendi listelerin): liste, liste görünümü (sıralama, çıkarma), listeye ekleme penceresi.
import { useCallback, useEffect, useState } from 'react'
import { ArrowDown, ArrowLeft, ArrowUp, ListMusic, MoreHorizontal, Pencil, Play, Plus, Trash2, X } from 'lucide-react'
import { is503 } from '../../lib/gallery'
import { clock } from '../../lib/gallery'
import { playlistsApi, stripExt, type MediaItem, type Playlist } from '../../lib/media'
import { Button, Dialog, ErrorBox, Input, Menu, MenuItem, Skeleton, toast } from '../ui'
import { NameDialog } from '../gallery/dialogs'
import { EmptyState } from '../gallery/states'
import { Art } from './player'

export function PlaylistsList({ canEdit, onOpen, onNotReady }: { canEdit: boolean; onOpen: (id: number) => void; onNotReady: () => void }) {
  const [lists, setLists] = useState<Playlist[] | null>(null)
  const [err, setErr] = useState('')
  const [creating, setCreating] = useState(false)
  useEffect(() => {
    playlistsApi.list().then((l) => setLists(l ?? [])).catch((e) => { if (is503(e)) onNotReady(); setErr((e as Error).message); setLists([]) })
  }, [onNotReady])

  return (
    <div>
      <div className="mb-3 flex items-center justify-between gap-2">
        <h2 className="text-sm font-semibold">Çalma listelerim</h2>
        {canEdit && <Button size="sm" className="h-9" onClick={() => setCreating(true)}><Plus size={15} /> Yeni liste</Button>}
      </div>
      {err && <ErrorBox>{err}</ErrorBox>}
      {lists === null ? (
        <div className="space-y-2">{Array.from({ length: 3 }, (_, i) => <Skeleton key={i} className="h-14 w-full" />)}</div>
      ) : lists.length === 0 && !err ? (
        <EmptyState icon={<ListMusic size={24} />} title="Henüz çalma listen yok">
          {canEdit ? 'Yeni bir liste oluştur, sonra videoların ve seslerin menüsünden (⋮) "Çalma listesine ekle" ile doldur.' : 'Çalma listesi oluşturma iznin yok.'}
        </EmptyState>
      ) : (
        <ul className="divide-y rounded-xl border">
          {lists.map((p) => (
            <li key={p.id}>
              <button type="button" onClick={() => onOpen(p.id)} className="flex w-full items-center gap-3 px-3 py-2.5 text-left hover:bg-accent/60 cursor-pointer">
                <span className="grid size-11 shrink-0 place-items-center rounded-md bg-muted text-muted-foreground"><ListMusic size={18} /></span>
                <span className="grid min-w-0 flex-1">
                  <span className="truncate text-sm font-medium">{p.name}</span>
                  {p.count !== undefined && <span className="text-xs text-muted-foreground">{p.count} öğe</span>}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
      <NameDialog open={creating} onClose={() => setCreating(false)} title="Yeni çalma listesi" label="Liste adı" confirm="Oluştur"
        onSubmit={async (n) => { const p = await playlistsApi.create(n); toast.ok(`"${n}" listesi oluşturuldu`); onOpen(p.id) }} />
    </div>
  )
}

export function PlaylistView({ id, canEdit, me, currentAudio, onBack, onPlay, onLoaded, onNotReady }: {
  id: number; canEdit: boolean; me: string; currentAudio: number | null
  onBack: () => void
  onPlay: (items: MediaItem[], index: number, playlist: { id: number; name: string }) => void
  onLoaded?: (p: Playlist, items: MediaItem[]) => void
  onNotReady: () => void
}) {
  const [pl, setPl] = useState<Playlist | null>(null)
  const [items, setItems] = useState<MediaItem[] | null>(null)
  const [err, setErr] = useState('')
  const [dlg, setDlg] = useState<'' | 'rename' | 'delete'>('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    playlistsApi.get(id).then((d) => { setPl(d.playlist); setItems(d.items ?? []); setErr(''); onLoaded?.(d.playlist, d.items ?? []) })
      .catch((e) => { if (is503(e)) onNotReady(); setErr((e as Error).message); setItems([]) })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id, onNotReady])
  useEffect(() => { load() }, [load])

  const persist = async (next: MediaItem[]) => {
    const prev = items
    setItems(next)
    try { await playlistsApi.setItems(id, next.map((x) => x.id)); if (pl) onLoaded?.(pl, next) }
    catch (e) { setItems(prev); toast.err((e as Error).message) }
  }
  const move = (i: number, d: -1 | 1) => {
    if (!items) return
    const j = i + d
    if (j < 0 || j >= items.length) return
    const n = items.slice()
    ;[n[i], n[j]] = [n[j], n[i]]
    persist(n)
  }
  const del = async () => {
    setBusy(true)
    try { await playlistsApi.remove(id); toast.ok('Çalma listesi silindi'); onBack() }
    catch (e) { toast.err((e as Error).message) } finally { setBusy(false); setDlg('') }
  }

  const total = (items ?? []).reduce((s, x) => s + (x.duration || 0), 0)

  return (
    <div className="mx-auto w-full max-w-3xl">
      <div className="mb-4 flex items-center gap-2">
        <Button variant="ghost" size="icon" className="size-9" onClick={onBack} aria-label="Çalma listelerine dön"><ArrowLeft size={18} /></Button>
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-lg font-semibold leading-tight">{pl?.name ?? (err ? 'Çalma listesi' : '…')}</h2>
          {items && <p className="text-xs text-muted-foreground">{items.length} öğe{total ? ` · ${clock(total)}` : ''}</p>}
        </div>
        {items && items.length > 0 && pl && (
          <Button variant="default" size="sm" className="h-9" onClick={() => onPlay(items, 0, pl)}><Play size={14} fill="currentColor" /> Hepsini oynat</Button>
        )}
        {canEdit && pl && (
          <Menu trigger={(t) => <Button variant="ghost" size="icon" className="size-9" onClick={t} aria-label="Liste işlemleri"><MoreHorizontal size={18} /></Button>}>
            {(close) => (
              <>
                <MenuItem onClick={() => { close(); setDlg('rename') }}><Pencil size={15} /> Yeniden adlandır</MenuItem>
                <MenuItem danger onClick={() => { close(); setDlg('delete') }}><Trash2 size={15} /> Listeyi sil</MenuItem>
              </>
            )}
          </Menu>
        )}
      </div>
      {err && <ErrorBox>{err}</ErrorBox>}
      {items === null ? (
        <div className="space-y-2">{Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-14 w-full" />)}</div>
      ) : items.length === 0 && !err ? (
        <EmptyState icon={<ListMusic size={24} />} title="Liste boş">
          Videolar veya Müzik ve ses sekmesinde bir öğenin menüsünden (⋮) "Çalma listesine ekle"yi seç.
        </EmptyState>
      ) : (
        <ul className="space-y-0.5">
          {items.map((it, i) => (
            <li key={it.id} className={`flex items-center gap-1 rounded-lg pr-1 hover:bg-accent/60 ${currentAudio === it.id ? 'bg-accent' : ''}`}>
              <button type="button" onClick={() => pl && onPlay(items, i, pl)} className="flex min-w-0 flex-1 items-center gap-3 p-1.5 text-left cursor-pointer">
                <span className="w-5 shrink-0 text-right text-xs tabular-nums text-muted-foreground">{i + 1}</span>
                <Art item={it} className={it.kind === 'video' ? 'aspect-video w-16 rounded' : 'size-10 rounded-md'} />
                <span className="grid min-w-0 flex-1">
                  <span className="truncate text-sm font-medium">{stripExt(it.name)}</span>
                  <span className="truncate text-xs text-muted-foreground">
                    {[it.kind === 'video' ? 'Video' : 'Ses', it.duration ? clock(it.duration) : null, it.owner !== me ? (it.ownerName || it.owner) : null].filter(Boolean).join(' · ')}
                  </span>
                </span>
              </button>
              {canEdit && (
                <>
                  <button type="button" onClick={() => move(i, -1)} disabled={i === 0} aria-label="Yukarı taşı" className="grid size-9 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-30 cursor-pointer"><ArrowUp size={16} /></button>
                  <button type="button" onClick={() => move(i, 1)} disabled={i === items.length - 1} aria-label="Aşağı taşı" className="grid size-9 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-30 cursor-pointer"><ArrowDown size={16} /></button>
                  <button type="button" onClick={() => persist(items.filter((x) => x.id !== it.id))} aria-label="Listeden çıkar" className="grid size-9 place-items-center rounded-md text-muted-foreground hover:bg-destructive/10 hover:text-destructive cursor-pointer"><X size={16} /></button>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      {pl && (
        <>
          <NameDialog open={dlg === 'rename'} onClose={() => setDlg('')} title="Listeyi yeniden adlandır" label="Liste adı" initial={pl.name} confirm="Kaydet"
            onSubmit={async (n) => { await playlistsApi.rename(id, n); setPl((p) => p && { ...p, name: n }); toast.ok('Liste adı değişti') }} />
          <Dialog open={dlg === 'delete'} onClose={() => setDlg('')} title="Çalma listesi silinsin mi?" description="Sadece liste silinir; videolar ve ses dosyaları Dosyalarım'da kalır."
            footer={<><Button onClick={() => setDlg('')}>Vazgeç</Button><Button variant="destructive" loading={busy} onClick={del}>Listeyi sil</Button></>}>
            <p className="text-sm text-muted-foreground">"{pl.name}"</p>
          </Dialog>
        </>
      )}
    </div>
  )
}

export function AddToPlaylistDialog({ item, onClose }: { item: MediaItem | null; onClose: () => void }) {
  const [lists, setLists] = useState<Playlist[] | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState<number | 'new' | null>(null)
  const [name, setName] = useState('')
  useEffect(() => {
    if (!item) return
    setErr(''); setName(''); setLists(null)
    playlistsApi.list().then((l) => setLists(l ?? [])).catch((e) => { setLists([]); setErr((e as Error).message) })
  }, [item])

  const addTo = async (p: Playlist) => {
    if (!item) return
    setBusy(p.id); setErr('')
    try {
      const d = await playlistsApi.get(p.id)
      const ids = (d.items ?? []).map((x) => x.id)
      if (ids.includes(item.id)) { toast.ok(`Zaten "${p.name}" listesinde`); onClose(); return }
      await playlistsApi.setItems(p.id, [...ids, item.id])
      toast.ok(`"${p.name}" listesine eklendi`)
      onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(null) }
  }
  const create = async () => {
    const n = name.trim()
    if (!n || !item) return
    setBusy('new'); setErr('')
    try {
      const p = await playlistsApi.create(n)
      await playlistsApi.setItems(p.id, [item.id])
      toast.ok(`"${n}" listesi oluşturuldu`)
      onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(null) }
  }

  return (
    <Dialog open={!!item} onClose={onClose} title="Çalma listesine ekle" description={item ? stripExt(item.name) : ''}>
      <div className="space-y-4">
        {err && <ErrorBox>{err}</ErrorBox>}
        <form onSubmit={(e) => { e.preventDefault(); create() }} className="flex gap-2">
          <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} placeholder="Yeni liste adı" aria-label="Yeni liste adı" className="h-10 text-base sm:text-sm" />
          <Button type="submit" variant="default" className="h-10" loading={busy === 'new'} disabled={!name.trim()}><Plus size={15} /> Oluştur</Button>
        </form>
        {lists === null ? <p className="text-sm text-muted-foreground">Listeler yükleniyor…</p> : lists.length === 0 ? (
          <p className="text-sm text-muted-foreground">Henüz çalma listen yok. Yukarıdan bir ad yazıp oluştur.</p>
        ) : (
          <ul className="max-h-72 divide-y overflow-y-auto rounded-lg border">
            {lists.map((p) => (
              <li key={p.id}>
                <button type="button" disabled={busy !== null} onClick={() => addTo(p)} className="flex w-full items-center gap-3 px-3 py-2.5 text-left hover:bg-accent disabled:opacity-60 cursor-pointer">
                  <ListMusic size={16} className="text-muted-foreground" />
                  <span className="min-w-0 flex-1 truncate text-sm">{p.name}</span>
                  {busy === p.id ? <span className="text-xs text-muted-foreground">Ekleniyor…</span> : <Plus size={16} className="text-muted-foreground" />}
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </Dialog>
  )
}
