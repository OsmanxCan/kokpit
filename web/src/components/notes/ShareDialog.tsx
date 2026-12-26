// Not paylaşma penceresi (sadece not sahibi): kişi ekle, izin seç (görüntüleme / düzenleme), kaldır.
import { useEffect, useMemo, useState } from 'react'
import { Search, UserPlus, X } from 'lucide-react'
import { api, type Contact } from '../../lib/api'
import { Avatar } from '../people'
import { Button, Dialog, ErrorBox, Input, Select, toast } from '../ui'
import type { NoteShare } from './types'

const norm = (s: string) => (s || '').toLocaleLowerCase('tr-TR')

export function ShareDialog({ open, onClose, noteId, shares, owner, onSaved }: {
  open: boolean; onClose: () => void; noteId: number; shares: NoteShare[]; owner: string
  onSaved: (list: NoteShare[]) => void
}) {
  const [list, setList] = useState<NoteShare[]>(shares)
  const [contacts, setContacts] = useState<Contact[] | null>(null)
  const [contactsErr, setContactsErr] = useState(false)
  const [q, setQ] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  useEffect(() => {
    if (!open) return
    setList(shares)
    setQ('')
    setErr('')
    if (contacts) return
    api.get<Contact[]>('/api/contacts').then(setContacts).catch(() => { setContacts([]); setContactsErr(true) })
    // Pencere her açıldığında güncel paylaşım listesiyle başlar
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  const byName = useMemo(() => new Map((contacts ?? []).map((c) => [c.username, c])), [contacts])
  const candidates = useMemo(() => {
    const n = norm(q.trim())
    return (contacts ?? [])
      .filter((c) => c.username !== owner && !list.some((s) => s.username === c.username))
      .filter((c) => !n || norm(c.displayName).includes(n) || norm(c.username).includes(n) || norm(c.title).includes(n))
      .slice(0, n ? 8 : 5)
  }, [contacts, q, list, owner])

  const add = (username: string, displayName: string) => {
    if (!username || username === owner || list.some((s) => s.username === username)) return
    setList((l) => [...l, { username, displayName, canEdit: false }])
    setQ('')
  }

  const save = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.put(`/api/notes/${noteId}/shares`, { shares: list.map((s) => ({ username: s.username, canEdit: s.canEdit })) })
      onSaved(list)
      toast.ok(list.length ? 'Paylaşım güncellendi' : 'Not artık kimseyle paylaşılmıyor')
      onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  // Kişi listesine erişim yoksa kullanıcı adı elle yazılabilir
  const manual = q.trim().replace(/^@/, '')
  const canManual = contactsErr && /^[a-zA-Z0-9._-]{2,64}$/.test(manual)

  return (
    <Dialog open={open} onClose={onClose} title="Notu paylaş" description="Seçtiğin kişiler bu notu kendi Notlar listesinde görür."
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
                    <button type="button" onClick={() => add(c.username, c.displayName)}
                      className="flex w-full items-center gap-3 px-3 py-2 text-left hover:bg-accent cursor-pointer">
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
          {list.length === 0 ? <p className="text-sm text-muted-foreground">Bu not sadece sende.</p> : (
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
                      onChange={(e) => setList((l) => l.map((x) => x.username === s.username ? { ...x, canEdit: e.target.value === 'edit' } : x))}>
                      <option value="view">Görüntüleyebilir</option>
                      <option value="edit">Düzenleyebilir</option>
                    </Select>
                    <button type="button" onClick={() => setList((l) => l.filter((x) => x.username !== s.username))} aria-label={`${name} kişisini kaldır`}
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
