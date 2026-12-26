// Galeri pencereleri: ad sorma (yeni albüm / yeniden adlandır), albüme ekleme, albüm paylaşma, ayarlar.
import { useEffect, useMemo, useState } from 'react'
import { Check, Images, MapPin, Plus, Search, UserPlus, X } from 'lucide-react'
import { api, type Contact } from '../../lib/api'
import { albumShareList, albumsApi, gallerySettings, thumbUrl, type Album, type AlbumShare } from '../../lib/gallery'
import { Avatar } from '../people'
import { Button, Dialog, ErrorBox, Input, Sheet, Switch, toast } from '../ui'

export function NameDialog({ open, onClose, title, label, initial = '', confirm, onSubmit, maxLength = 100 }: {
  open: boolean; onClose: () => void; title: string; label: string; initial?: string; confirm: string
  onSubmit: (name: string) => Promise<void>; maxLength?: number
}) {
  const [name, setName] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => { if (open) { setName(initial); setErr('') } }, [open, initial])
  const submit = async () => {
    const n = name.trim()
    if (!n) return
    setBusy(true); setErr('')
    try { await onSubmit(n); onClose() } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Dialog open={open} onClose={onClose} title={title}
      footer={<><Button onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={submit} loading={busy} disabled={!name.trim()}>{confirm}</Button></>}>
      <form onSubmit={(e) => { e.preventDefault(); submit() }} className="space-y-3">
        {err && <ErrorBox>{err}</ErrorBox>}
        <Input autoFocus value={name} maxLength={maxLength} onChange={(e) => setName(e.target.value)} aria-label={label} placeholder={label} className="h-10 text-base sm:text-sm" />
      </form>
    </Dialog>
  )
}

// Seçili fotoğrafları bir albüme ekler (sadece kendi albümlerin; istenirse yeni albüm açar)
export function AddToAlbumDialog({ open, onClose, fileIds, me, onDone }: {
  open: boolean; onClose: () => void; fileIds: number[]; me: string; onDone?: (album: Album) => void
}) {
  const [albums, setAlbums] = useState<Album[] | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState<number | 'new' | null>(null)
  const [newName, setNewName] = useState('')
  useEffect(() => {
    if (!open) return
    setErr(''); setNewName(''); setAlbums(null)
    albumsApi.list().then((l) => setAlbums((l ?? []).filter((a) => a.owner === me))).catch((e) => { setAlbums([]); setErr((e as Error).message) })
  }, [open, me])

  const add = async (a: Album) => {
    setBusy(a.id); setErr('')
    try {
      await albumsApi.addItems(a.id, fileIds)
      toast.ok(`${fileIds.length} öğe "${a.name}" albümüne eklendi`)
      onDone?.(a); onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(null) }
  }
  const create = async () => {
    const n = newName.trim()
    if (!n) return
    setBusy('new'); setErr('')
    try {
      const a = await albumsApi.create(n)
      if (fileIds.length) await albumsApi.addItems(a.id, fileIds)
      toast.ok(`"${n}" albümü oluşturuldu`)
      onDone?.(a); onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(null) }
  }

  return (
    <Dialog open={open} onClose={onClose} title="Albüme ekle" description={`${fileIds.length} öğe seçildi. Albüme sadece kendi fotoğraf ve videoların eklenebilir.`}>
      <div className="space-y-4">
        {err && <ErrorBox>{err}</ErrorBox>}
        <form onSubmit={(e) => { e.preventDefault(); create() }} className="flex gap-2">
          <Input value={newName} onChange={(e) => setNewName(e.target.value)} maxLength={100} placeholder="Yeni albüm adı" aria-label="Yeni albüm adı" className="h-10 text-base sm:text-sm" />
          <Button type="submit" variant="default" className="h-10" loading={busy === 'new'} disabled={!newName.trim()}><Plus size={15} /> Oluştur</Button>
        </form>
        {albums === null ? <p className="text-sm text-muted-foreground">Albümler yükleniyor…</p> : albums.length === 0 ? (
          <p className="text-sm text-muted-foreground">Henüz albümün yok. Yukarıdan bir ad yazıp oluştur.</p>
        ) : (
          <ul className="max-h-72 divide-y overflow-y-auto rounded-lg border">
            {albums.map((a) => (
              <li key={a.id}>
                <button type="button" disabled={busy !== null} onClick={() => add(a)}
                  className="flex w-full items-center gap-3 px-3 py-2 text-left hover:bg-accent disabled:opacity-60 cursor-pointer">
                  <Cover id={a.coverId} className="size-10 rounded-md" />
                  <span className="grid min-w-0 flex-1">
                    <span className="truncate text-sm font-medium">{a.name}</span>
                    <span className="text-xs text-muted-foreground">{a.count} öğe</span>
                  </span>
                  {busy === a.id ? <span className="text-xs text-muted-foreground">Ekleniyor…</span> : <Plus size={16} className="text-muted-foreground" />}
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </Dialog>
  )
}

export function Cover({ id, className }: { id?: number | null; className?: string }) {
  const [broken, setBroken] = useState(false)
  useEffect(() => setBroken(false), [id])
  return (
    <span className={`grid shrink-0 place-items-center overflow-hidden bg-muted text-muted-foreground ${className ?? ''}`}>
      {id && !broken ? <img src={thumbUrl(id)} alt="" loading="lazy" onError={() => setBroken(true)} className="size-full object-cover" /> : <Images size={18} />}
    </span>
  )
}

const norm = (s: string) => (s || '').toLocaleLowerCase('tr-TR')

export function AlbumShareDialog({ open, onClose, album, onSaved }: {
  open: boolean; onClose: () => void; album: Album; onSaved: (list: AlbumShare[]) => void
}) {
  const [list, setList] = useState<AlbumShare[]>([])
  const [contacts, setContacts] = useState<Contact[] | null>(null)
  const [contactsErr, setContactsErr] = useState(false)
  const [q, setQ] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  useEffect(() => {
    if (!open) return
    setList(albumShareList(album)); setQ(''); setErr('')
    if (contacts) return
    api.get<Contact[]>('/api/contacts').then(setContacts).catch(() => { setContacts([]); setContactsErr(true) })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  const byName = useMemo(() => new Map((contacts ?? []).map((c) => [c.username, c])), [contacts])
  const candidates = useMemo(() => {
    const n = norm(q.trim())
    return (contacts ?? [])
      .filter((c) => c.username !== album.owner && !list.some((s) => s.username === c.username))
      .filter((c) => !n || norm(c.displayName).includes(n) || norm(c.username).includes(n) || norm(c.title).includes(n))
      .slice(0, n ? 8 : 5)
  }, [contacts, q, list, album.owner])

  const add = (username: string, displayName: string) => {
    if (!username || username === album.owner || list.some((s) => s.username === username)) return
    setList((l) => [...l, { username, displayName }])
    setQ('')
  }
  const save = async () => {
    setBusy(true); setErr('')
    try {
      await albumsApi.share(album.id, list.map((s) => s.username))
      onSaved(list)
      toast.ok(list.length ? 'Albüm paylaşımı güncellendi' : 'Albüm artık kimseyle paylaşılmıyor')
      onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  const manual = q.trim().replace(/^@/, '')
  const canManual = contactsErr && /^[a-zA-Z0-9._-]{2,64}$/.test(manual)

  return (
    <Dialog open={open} onClose={onClose} title="Albümü paylaş" description="Seçtiğin kişiler bu albümü ve içindeki fotoğrafları görüntüleyebilir (değiştiremez)."
      footer={<><Button onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={save} loading={busy}>Kaydet</Button></>}>
      <div className="space-y-4">
        {err && <ErrorBox>{err}</ErrorBox>}
        <div>
          <div className="relative">
            <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" />
            <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={contactsErr ? 'Kullanıcı adı yaz' : 'Kişi ara'} aria-label="Kişi ara"
              className="h-10 pl-9 text-base sm:text-sm"
              onKeyDown={(e) => { if (e.key === 'Enter' && canManual) { e.preventDefault(); add(manual, manual) } }} />
          </div>
          {contacts === null && <p className="mt-2 text-xs text-muted-foreground">Kişiler yükleniyor…</p>}
          {contactsErr && (
            <p className="mt-2 text-xs text-muted-foreground">
              Kişi listesini görme iznin yok; paylaşmak istediğin kişinin kullanıcı adını yazıp ekle.
              {canManual && <button type="button" onClick={() => add(manual, manual)} className="ml-1 font-medium text-foreground underline cursor-pointer">@{manual} ekle</button>}
            </p>
          )}
          {!contactsErr && contacts && (
            <ul className="mt-2 max-h-52 overflow-y-auto rounded-lg border">
              {candidates.length === 0
                ? <li className="px-3 py-3 text-center text-sm text-muted-foreground">{q.trim() ? 'Eşleşen kişi yok.' : 'Paylaşılabilecek başka kişi yok.'}</li>
                : candidates.map((c) => (
                  <li key={c.username}>
                    <button type="button" onClick={() => add(c.username, c.displayName)} className="flex w-full items-center gap-3 px-3 py-2 text-left hover:bg-accent cursor-pointer">
                      <Avatar username={c.username} name={c.displayName} has={c.avatar} size={30} />
                      <span className="grid min-w-0 flex-1">
                        <span className="truncate text-sm">{c.displayName || c.username}</span>
                        <span className="truncate text-xs text-muted-foreground">@{c.username}{c.title ? ` · ${c.title}` : ''}</span>
                      </span>
                      <UserPlus size={15} className="text-muted-foreground" />
                    </button>
                  </li>
                ))}
            </ul>
          )}
        </div>
        <div>
          <div className="mb-2 text-xs font-medium text-muted-foreground">Erişimi olanlar</div>
          {list.length === 0 ? <p className="text-sm text-muted-foreground">Bu albüm sadece sende.</p> : (
            <ul className="divide-y rounded-lg border">
              {list.map((s) => {
                const c = byName.get(s.username)
                const name = s.displayName || c?.displayName || s.username
                return (
                  <li key={s.username} className="flex items-center gap-2 px-3 py-2">
                    <Avatar username={s.username} name={name} has={c?.avatar} size={30} />
                    <span className="grid min-w-0 flex-1">
                      <span className="truncate text-sm">{name}</span>
                      <span className="truncate text-xs text-muted-foreground">@{s.username} · Görüntüleyebilir</span>
                    </span>
                    <button type="button" onClick={() => setList((l) => l.filter((x) => x.username !== s.username))} aria-label={`${name} kişisini kaldır`}
                      className="grid size-9 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
                      <X size={15} />
                    </button>
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      </div>
    </Dialog>
  )
}

export function SettingsSheet({ open, onClose, onChanged }: { open: boolean; onClose: () => void; onChanged?: (showLocation: boolean) => void }) {
  const [val, setVal] = useState<boolean | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => {
    if (!open) return
    setErr('')
    gallerySettings.get().then((s) => setVal(!!s.showLocation)).catch((e) => { setVal(false); setErr((e as Error).message) })
  }, [open])
  const change = async (v: boolean) => {
    setBusy(true); setErr('')
    const prev = val
    setVal(v)
    try { await gallerySettings.put(v); onChanged?.(v); toast.ok(v ? 'Konum bilgisi gösterilecek' : 'Konum bilgisi gizlendi') }
    catch (e) { setVal(prev); setErr((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Sheet open={open} onClose={onClose} label="Galeri ayarları">
      <div className="space-y-4 p-5 pt-4">
        <h2 className="pr-8 text-base font-semibold">Galeri ayarları</h2>
        {err && <ErrorBox>{err}</ErrorBox>}
        <label className="flex items-start gap-3 rounded-lg border p-3">
          <span className="mt-0.5 grid size-8 shrink-0 place-items-center rounded-md bg-muted text-muted-foreground"><MapPin size={16} /></span>
          <span className="grid min-w-0 flex-1 gap-1">
            <span className="text-sm font-medium">Konum bilgisini göster</span>
            <span className="text-[13px] text-muted-foreground">
              Telefonlar fotoğrafın çekildiği yeri dosyanın içine yazar. Açarsan bu konum, fotoğrafın bilgi panelinde sadece sana gösterilir.
              Paylaştığın kişiler konumu hiçbir zaman görmez. Varsayılan olarak kapalıdır.
            </span>
          </span>
          <Switch checked={!!val} disabled={val === null || busy} onChange={change} label="Konum bilgisini göster" />
        </label>
        <p className="flex items-start gap-2 text-[13px] text-muted-foreground">
          <Check size={14} className="mt-0.5 shrink-0" /> Fotoğraf ve videolar Dosyalarım'daki dosyalarından gelir; galeri ayrı bir kopya tutmaz.
        </p>
        <div className="flex justify-end"><Button onClick={onClose}>Kapat</Button></div>
      </div>
    </Sheet>
  )
}
