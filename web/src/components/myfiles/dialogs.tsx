// Dosyalarım pencereleri: ad girme, klasör seçici (taşı/kopyala), paylaşma, ayrıntılar.
import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { ChevronLeft, ChevronRight, Folder, FolderPlus, Home, Search, UserPlus, Users, X } from 'lucide-react'
import { api, type Contact } from '../../lib/api'
import { bytes } from '../../lib/format'
import { listFiles, mediaDuration, type FileDetail, type FileItem, type FileShare } from '../../lib/myfiles'
import { Avatar } from '../people'
import { Button, Dialog, ErrorBox, Field, Input, Loading, Select, cn, toast } from '../ui'
import { kindLabel } from './common'

const full = (unix?: number) => unix ? new Date(unix * 1000).toLocaleString('tr-TR', { day: 'numeric', month: 'long', year: 'numeric', hour: '2-digit', minute: '2-digit' }) : '—'

// ---------------------------------------------------------------- ad

export function NameDialog({ open, title, label, initial, submit, onClose, onDone, selectBase }: {
  open: boolean; title: string; label: string; initial: string; submit: string; onClose: () => void
  onDone: (v: string) => Promise<void>; selectBase?: boolean
}) {
  const [v, setV] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => { if (open) { setV(initial); setErr('') } }, [open, initial])
  const bad = /[/\\]/.test(v) || v.trim() === '.' || v.trim() === '..'
  async function go() {
    if (!v.trim() || bad) return
    setBusy(true); setErr('')
    try { await onDone(v.trim()); onClose() } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Dialog open={open} onClose={onClose} title={title}
      footer={<><Button onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={go} loading={busy} disabled={!v.trim() || bad}>{submit}</Button></>}>
      <div className="space-y-3">
        <Field label={label} hint={bad ? 'Ad "/" veya "\\" içeremez.' : undefined}>
          <Input value={v} onChange={(e) => setV(e.target.value)} autoFocus maxLength={255} className="h-10 text-base sm:text-sm"
            onKeyDown={(e) => e.key === 'Enter' && go()}
            onFocus={(e) => { const i = selectBase ? e.target.value.lastIndexOf('.') : -1; e.target.setSelectionRange(0, i > 0 ? i : e.target.value.length) }} />
        </Field>
        {err && <ErrorBox>{err}</ErrorBox>}
      </div>
    </Dialog>
  )
}

// ---------------------------------------------------------------- ad çakışması

// Çakışan isteği autoRename ile tekrar denemeyi önerir. run(autoRename) hata fırlatırsa pencerede gösterilir.
export function ConflictDialog({ open, message, onClose, onAutoRename }: { open: boolean; message: string; onClose: () => void; onAutoRename: () => Promise<void> }) {
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => { if (open) setErr('') }, [open])
  return (
    <Dialog open={open} onClose={onClose} title="Bu adda bir öğe zaten var" description={message}
      footer={<>
        <Button onClick={onClose}>Vazgeç</Button>
        <Button variant="default" loading={busy} onClick={async () => {
          setBusy(true); setErr('')
          try { await onAutoRename(); onClose() } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
        }}>Otomatik yeniden adlandır</Button>
      </>}>
      <p className="text-sm text-muted-foreground">Otomatik yeniden adlandırırsan adın sonuna “(2)” gibi bir numara eklenir; mevcut öğeye dokunulmaz.</p>
      {err && <div className="mt-3"><ErrorBox>{err}</ErrorBox></div>}
    </Dialog>
  )
}

// ---------------------------------------------------------------- klasör seçici

export function FolderPicker({ open, title, action, start, shared, exclude, onClose, onPick }: {
  open: boolean; title: string; action: string
  start: number | null // açılışta gösterilecek klasör
  shared?: boolean // paylaşılan ağaç: en üst, paylaşılan kök klasör
  exclude: Set<number> // taşınan klasörler (kendisine/içine taşınamaz)
  onClose: () => void
  onPick: (parentId: number | null) => Promise<void>
}) {
  const [at, setAt] = useState<number | null>(start)
  const [items, setItems] = useState<FileItem[] | null>(null)
  const [path, setPath] = useState<{ id: number; name: string }[]>([])
  const [folder, setFolder] = useState<FileItem | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [newName, setNewName] = useState<string | null>(null)

  useEffect(() => { if (open) { setAt(start); setErr(''); setNewName(null) } }, [open, start])
  const load = (id: number | null) => {
    setItems(null)
    listFiles({ parent: id }).then((r) => {
      setItems((r.items ?? []).filter((f) => f.isDir).sort((a, b) => coll.compare(a.name, b.name)))
      setPath(r.path ?? [])
      setFolder(r.folder)
    }).catch((e) => { setItems([]); setErr((e as Error).message) })
  }
  useEffect(() => { if (open) load(at) }, [open, at])

  const canWriteHere = at === null ? !shared : !!folder?.canEdit
  const blocked = at !== null && (exclude.has(at) || path.some((p) => exclude.has(p.id)))
  const top = shared ? path[0]?.id ?? at : null
  const parentOf = path.length >= 2 ? path[path.length - 2].id : null
  const canUp = at !== null && at !== top

  const pick = async () => {
    setBusy(true); setErr('')
    try { await onPick(at); onClose() } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  const create = async () => {
    if (!newName?.trim()) return
    try {
      const f = await api.post<FileItem>('/api/myfiles/folders', { parentId: at, name: newName.trim() })
      setNewName(null)
      setAt(f.id)
    } catch (e) { setErr((e as Error).message) }
  }

  return (
    <Dialog open={open} onClose={onClose} title={title}
      footer={<>
        <Button onClick={onClose}>Vazgeç</Button>
        <Button variant="default" onClick={pick} loading={busy} disabled={!canWriteHere || blocked || items === null}>{action}</Button>
      </>}>
      <div className="space-y-3">
        <div className="flex min-w-0 items-center gap-1">
          <Button size="icon" variant="ghost" disabled={!canUp} onClick={() => setAt(parentOf ?? (shared ? top : null))} aria-label="Üst klasör"><ChevronLeft size={16} /></Button>
          <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto text-sm [scrollbar-width:none]">
            {!shared && <button onClick={() => setAt(null)} className="inline-flex shrink-0 items-center gap-1 rounded px-1.5 py-1 hover:bg-accent cursor-pointer"><Home size={14} /> Dosyalarım</button>}
            {path.map((p, i) => (
              <span key={p.id} className="inline-flex shrink-0 items-center gap-1">
                {(i > 0 || !shared) && <ChevronRight size={13} className="text-muted-foreground" />}
                <button onClick={() => setAt(p.id)} className={cn('max-w-40 truncate rounded px-1.5 py-1 hover:bg-accent cursor-pointer', i === path.length - 1 && 'font-medium')}>{p.name}</button>
              </span>
            ))}
          </div>
        </div>
        <ul className="h-64 overflow-y-auto rounded-lg border">
          {items === null ? <li><Loading /></li> : items.length === 0
            ? <li className="px-3 py-8 text-center text-sm text-muted-foreground">Burada klasör yok.</li>
            : items.map((f) => {
              const ex = exclude.has(f.id)
              return (
                <li key={f.id}>
                  <button disabled={ex} onClick={() => setAt(f.id)}
                    className="flex min-h-11 w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-accent disabled:opacity-40 cursor-pointer disabled:cursor-not-allowed">
                    <Folder size={17} className="shrink-0 text-brand fill-brand/15" />
                    <span className="min-w-0 flex-1 truncate">{f.name}</span>
                    {!ex && <ChevronRight size={15} className="text-muted-foreground" />}
                  </button>
                </li>
              )
            })}
        </ul>
        {newName === null
          ? canWriteHere && <Button size="sm" variant="ghost" onClick={() => setNewName('')}><FolderPlus size={14} /> Yeni klasör</Button>
          : (
            <div className="flex gap-2">
              <Input autoFocus value={newName} onChange={(e) => setNewName(e.target.value)} placeholder="Klasör adı" className="h-9 text-base sm:text-sm"
                onKeyDown={(e) => { if (e.key === 'Enter') create(); if (e.key === 'Escape') { e.stopPropagation(); setNewName(null) } }} />
              <Button size="sm" className="h-9" onClick={create} disabled={!newName.trim()}>Oluştur</Button>
            </div>
          )}
        {blocked && <p className="text-xs text-muted-foreground">Bir klasör kendi içine taşınamaz.</p>}
        {!blocked && !canWriteHere && items !== null && <p className="text-xs text-muted-foreground">Bu klasöre ekleme iznin yok.</p>}
        {err && <ErrorBox>{err}</ErrorBox>}
      </div>
    </Dialog>
  )
}

// ---------------------------------------------------------------- paylaşma

const coll = new Intl.Collator('tr', { numeric: true, sensitivity: 'base' })
const norm = (s: string) => (s || '').toLocaleLowerCase('tr-TR')

export function ShareDialog({ open, onClose, file, me, onSaved }: {
  open: boolean; onClose: () => void; file: FileItem | null; me: string; onSaved: (count: number) => void
}) {
  const [list, setList] = useState<FileShare[] | null>(null)
  const [contacts, setContacts] = useState<Contact[] | null>(null)
  const [contactsErr, setContactsErr] = useState(false)
  const [q, setQ] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  useEffect(() => {
    if (!open || !file) return
    setList(null); setQ(''); setErr('')
    api.get<FileDetail>(`/api/myfiles/${file.id}`).then((d) => setList(d.shares ?? [])).catch((e) => { setList([]); setErr((e as Error).message) })
    if (!contacts) api.get<Contact[]>('/api/contacts').then(setContacts).catch(() => { setContacts([]); setContactsErr(true) })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, file?.id])

  const byName = useMemo(() => new Map((contacts ?? []).map((c) => [c.username, c])), [contacts])
  const candidates = useMemo(() => {
    const n = norm(q.trim())
    return (contacts ?? [])
      .filter((c) => c.username !== me && !(list ?? []).some((s) => s.username === c.username))
      .filter((c) => !n || norm(c.displayName).includes(n) || norm(c.username).includes(n) || norm(c.title).includes(n))
      .slice(0, n ? 8 : 5)
  }, [contacts, q, list, me])

  const add = (username: string, displayName: string) => {
    if (!list || !username || username === me || list.some((s) => s.username === username)) return
    setList([...list, { username, displayName, canEdit: false }])
    setQ('')
  }

  const save = async () => {
    if (!file || !list) return
    setBusy(true); setErr('')
    try {
      await api.put(`/api/myfiles/${file.id}/shares`, { shares: list.map((s) => ({ username: s.username, canEdit: s.canEdit })) })
      onSaved(list.length)
      toast.ok(list.length ? 'Paylaşım güncellendi' : `${file.isDir ? 'Klasör' : 'Dosya'} artık kimseyle paylaşılmıyor`)
      onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  const manual = q.trim().replace(/^@/, '')
  const canManual = contactsErr && /^[a-zA-Z0-9._-]{2,64}$/.test(manual)
  const what = file?.isDir ? 'klasörü' : 'dosyayı'

  return (
    <Dialog open={open} onClose={onClose} title={`“${file?.name ?? ''}” paylaş`}
      description={file?.isDir ? 'Klasörün içindeki her şey de paylaşılır. Kişiler bunu “Benimle paylaşılanlar” bölümünde görür.' : `Seçtiğin kişiler bu ${what} “Benimle paylaşılanlar” bölümünde görür.`}
      footer={<><Button onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={save} loading={busy} disabled={list === null}>Kaydet</Button></>}>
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
          {list === null ? <Loading /> : list.length === 0 ? <p className="text-sm text-muted-foreground">Bu {what} sadece sen görebilirsin.</p> : (
            <ul className="divide-y rounded-lg border">
              {list.map((s) => {
                const c = byName.get(s.username)
                const name = s.displayName || c?.displayName || s.username
                return (
                  <li key={s.username} className="flex flex-wrap items-center gap-x-2 gap-y-1.5 px-3 py-2">
                    <Avatar username={s.username} name={name} has={c?.avatar} size={30} />
                    <span className="grid min-w-0 flex-1 basis-32">
                      <span className="truncate text-sm">{name}</span>
                      <span className="truncate text-xs text-muted-foreground">@{s.username}</span>
                    </span>
                    <Select value={s.canEdit ? 'edit' : 'view'} aria-label={`${name} izni`} className="order-last h-9 w-full text-[13px] sm:order-none sm:w-auto"
                      onChange={(e) => setList((l) => (l ?? []).map((x) => x.username === s.username ? { ...x, canEdit: e.target.value === 'edit' } : x))}>
                      <option value="view">Görüntüleyebilir</option>
                      <option value="edit">Düzenleyebilir</option>
                    </Select>
                    <button type="button" onClick={() => setList((l) => (l ?? []).filter((x) => x.username !== s.username))} aria-label={`${name} kişisini kaldır`}
                      className="grid size-9 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-destructive/10 hover:text-destructive cursor-pointer">
                      <X size={16} />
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

// ---------------------------------------------------------------- ayrıntılar

export function DetailsDialog({ file, me, onClose }: { file: FileItem | null; me: string; onClose: () => void }) {
  const [d, setD] = useState<FileDetail | null>(null)
  useEffect(() => {
    setD(null)
    if (!file) return
    api.get<FileDetail>(`/api/myfiles/${file.id}`).then(setD).catch(() => setD(file))
  }, [file])
  const f = d ?? file
  if (!f) return null
  const rows: [string, ReactNode][] = [
    ['Tür', `${kindLabel(f)}${f.mime && !f.isDir ? ` (${f.mime})` : ''}`],
    ...(!f.isDir ? [['Boyut', `${bytes(f.size)}${f.size >= 1024 ? ` (${f.size.toLocaleString('tr-TR')} bayt)` : ''}`] as [string, ReactNode]] : []),
    ...(f.width && f.height ? [['Boyutlar', `${f.width} × ${f.height} piksel`] as [string, ReactNode]] : []),
    ...(f.duration ? [['Süre', mediaDuration(f.duration)] as [string, ReactNode]] : []),
    ...(f.takenAt ? [['Çekildiği tarih', full(f.takenAt)] as [string, ReactNode]] : []),
    ['Oluşturulma', full(f.createdAt)],
    ['Son değişiklik', full(f.updatedAt)],
    ['Sahibi', f.owner === me ? 'Sen' : `${f.ownerName || f.owner} (@${f.owner})`],
    ...(!f.isDir && f.version > 1 ? [['Sürüm', String(f.version)] as [string, ReactNode]] : []),
    ...(f.deletedAt ? [['Silinme', full(f.deletedAt)] as [string, ReactNode]] : []),
  ]
  const shares = d?.shares ?? []
  return (
    <Dialog open onClose={onClose} title={f.name} description="Ayrıntılar" footer={<Button onClick={onClose}>Kapat</Button>}>
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2.5 text-sm">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-muted-foreground">{k}</dt>
            <dd className="min-w-0 break-words">{v}</dd>
          </div>
        ))}
      </dl>
      {f.owner === me && (
        <div className="mt-4 border-t pt-4">
          <div className="mb-2 flex items-center gap-1.5 text-xs font-medium text-muted-foreground"><Users size={13} /> Paylaşım</div>
          {d === null ? <p className="text-sm text-muted-foreground">Yükleniyor…</p> : shares.length === 0
            ? <p className="text-sm text-muted-foreground">Kimseyle paylaşılmıyor.</p>
            : (
              <ul className="space-y-1.5">
                {shares.map((s) => (
                  <li key={s.username} className="flex items-center gap-2 text-sm">
                    <Avatar username={s.username} name={s.displayName} size={24} />
                    <span className="min-w-0 flex-1 truncate">{s.displayName || s.username}</span>
                    <span className="text-xs text-muted-foreground">{s.canEdit ? 'Düzenleyebilir' : 'Görüntüleyebilir'}</span>
                  </li>
                ))}
              </ul>
            )}
        </div>
      )}
      {f.shared && f.owner !== me && (
        <p className="mt-4 border-t pt-4 text-sm text-muted-foreground">Seninle paylaşıldı · {f.canEdit ? 'düzenleyebilirsin' : 'sadece görüntüleyebilirsin'}.</p>
      )}
    </Dialog>
  )
}
