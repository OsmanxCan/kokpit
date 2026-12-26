// Yeni sohbet, yeni grup ve üye ekleme pencereleri. Kişiler GET /api/contacts'tan gelir;
// Kişiler uygulamasına izni olmayan kullanıcı adı yazarak da seçebilir.
import { useEffect, useMemo, useState } from 'react'
import { Check, Search } from 'lucide-react'
import type { Contact } from '../../lib/api'
import { loadDirectory } from '../../lib/tasks'
import { chatApi, errText, type Chat } from '../../lib/chat'
import { Avatar } from '../people'
import { Button, Dialog, ErrorBox, Field, Input, cn } from '../ui'

function useContacts(open: boolean) {
  const [list, setList] = useState<Contact[] | null>(null)
  const [denied, setDenied] = useState(false)
  useEffect(() => {
    if (!open) return
    let alive = true
    loadDirectory(true).then((l) => { if (alive) { setList(l); setDenied(false) } }).catch(() => { if (alive) { setList([]); setDenied(true) } })
    return () => { alive = false }
  }, [open])
  return { list, denied }
}

function PersonList({ people, selected, onToggle, multi }: {
  people: Contact[] | null; selected: Set<string>; onToggle: (c: Contact) => void; multi?: boolean
}) {
  const [q, setQ] = useState('')
  const shown = useMemo(() => {
    const s = q.trim().toLocaleLowerCase('tr-TR')
    return (people ?? []).filter((c) => !s || c.displayName.toLocaleLowerCase('tr-TR').includes(s) || c.username.toLowerCase().includes(s))
  }, [people, q])
  return (
    <div className="grid gap-2">
      <div className="relative">
        <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" />
        <Input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder="Kişi ara" aria-label="Kişi ara" className="h-10 pl-9 text-base sm:text-sm" />
      </div>
      <ul className="-mx-2 max-h-[45dvh] overflow-y-auto">
        {people === null ? <li className="px-2 py-6 text-center text-sm text-muted-foreground">Yükleniyor</li>
          : shown.length === 0 ? <li className="px-2 py-6 text-center text-sm text-muted-foreground">Kimse bulunamadı.</li>
          : shown.map((c) => {
            const on = selected.has(c.username)
            return (
              <li key={c.username}>
                <button type="button" onClick={() => onToggle(c)} aria-pressed={multi ? on : undefined}
                  className={cn('flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left hover:bg-accent cursor-pointer', on && 'bg-accent/60')}>
                  <Avatar username={c.username} name={c.displayName} has={c.avatar} size={36} online={c.online} />
                  <span className="flex min-w-0 flex-1 flex-col leading-tight">
                    <span className="truncate text-sm font-medium">{c.displayName || c.username}</span>
                    <span className="truncate text-xs text-muted-foreground">@{c.username}{c.title ? ` · ${c.title}` : ''}</span>
                  </span>
                  {multi && (
                    <span className={cn('grid size-5 place-items-center rounded-full border', on ? 'border-primary bg-primary text-primary-foreground' : 'border-input')}>
                      {on && <Check size={13} />}
                    </span>
                  )}
                </button>
              </li>
            )
          })}
      </ul>
    </div>
  )
}

function ManualUser({ onAdd }: { onAdd: (u: string) => void }) {
  const [v, setV] = useState('')
  return (
    <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); const u = v.trim().replace(/^@/, ''); if (u) { onAdd(u); setV('') } }}>
      <Input value={v} onChange={(e) => setV(e.target.value)} placeholder="kullanıcı adı" aria-label="Kullanıcı adı" autoCapitalize="none" autoCorrect="off" className="h-10 text-base sm:text-sm" />
      <Button type="submit" disabled={!v.trim()}>Ekle</Button>
    </form>
  )
}

const deniedNote = 'Kişi listesini görme iznin yok. Konuşmak istediğin kişinin kullanıcı adını yaz.'

export function NewDirectDialog({ open, onClose, me, onCreated }: { open: boolean; onClose: () => void; me: string; onCreated: (c: Chat) => void }) {
  const { list, denied } = useContacts(open)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => { if (open) setErr('') }, [open])
  async function start(username: string) {
    setBusy(true)
    setErr('')
    try { onCreated(await chatApi.direct(username)) } catch (e) { setErr(errText(e)) } finally { setBusy(false) }
  }
  return (
    <Dialog open={open} onClose={onClose} title="Yeni sohbet" description="Birebir konuşmak istediğin kişiyi seç.">
      <div className={cn('grid gap-3', busy && 'pointer-events-none opacity-60')}>
        {err && <ErrorBox>{err}</ErrorBox>}
        {denied ? (
          <><p className="text-sm text-muted-foreground">{deniedNote}</p><ManualUser onAdd={start} /></>
        ) : (
          <PersonList people={list?.filter((c) => c.username !== me) ?? null} selected={new Set()} onToggle={(c) => start(c.username)} />
        )}
      </div>
    </Dialog>
  )
}

export function NewGroupDialog({ open, onClose, me, onCreated }: { open: boolean; onClose: () => void; me: string; onCreated: (c: Chat) => void }) {
  const { list, denied } = useContacts(open)
  const [name, setName] = useState('')
  const [sel, setSel] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => { if (open) { setName(''); setSel([]); setErr('') } }, [open])
  const toggle = (u: string) => setSel((s) => (s.includes(u) ? s.filter((x) => x !== u) : [...s, u]))
  async function create() {
    if (!name.trim()) { setErr('Grup adı yaz'); return }
    if (sel.length === 0) { setErr('En az bir üye seç'); return }
    setBusy(true)
    setErr('')
    try { onCreated(await chatApi.group(name.trim(), sel)) } catch (e) { setErr(errText(e)) } finally { setBusy(false) }
  }
  return (
    <Dialog open={open} onClose={onClose} title="Yeni grup" footer={<>
      <Button onClick={onClose}>Vazgeç</Button>
      <Button variant="default" onClick={create} loading={busy}>Grubu oluştur{sel.length ? ` (${sel.length + 1})` : ''}</Button>
    </>}>
      <div className="grid gap-4">
        {err && <ErrorBox>{err}</ErrorBox>}
        <Field label="Grup adı"><Input value={name} maxLength={100} onChange={(e) => setName(e.target.value)} placeholder="ör. Tasarım ekibi" className="h-10 text-base sm:text-sm" /></Field>
        <div className="grid gap-2">
          <span className="text-sm font-medium">Üyeler</span>
          {sel.length > 0 && <SelectedChips sel={sel} people={list} onRemove={toggle} />}
          {denied
            ? <><p className="text-[13px] text-muted-foreground">{deniedNote}</p><ManualUser onAdd={(u) => setSel((s) => (s.includes(u) ? s : [...s, u]))} /></>
            : <PersonList multi people={list?.filter((c) => c.username !== me) ?? null} selected={new Set(sel)} onToggle={(c) => toggle(c.username)} />}
        </div>
      </div>
    </Dialog>
  )
}

export function AddMembersDialog({ open, onClose, chat, onDone }: { open: boolean; onClose: () => void; chat: Chat; onDone: () => void }) {
  const { list, denied } = useContacts(open)
  const [sel, setSel] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => { if (open) { setSel([]); setErr('') } }, [open])
  const current = new Set(chat.members.map((m) => m.username))
  const toggle = (u: string) => setSel((s) => (s.includes(u) ? s.filter((x) => x !== u) : [...s, u]))
  async function add() {
    if (!sel.length) return
    setBusy(true)
    setErr('')
    try { await chatApi.members(chat.id, { add: sel }); onDone() } catch (e) { setErr(errText(e)) } finally { setBusy(false) }
  }
  return (
    <Dialog open={open} onClose={onClose} title="Üye ekle" description={chat.name} footer={<>
      <Button onClick={onClose}>Vazgeç</Button>
      <Button variant="default" onClick={add} loading={busy} disabled={!sel.length}>Ekle{sel.length ? ` (${sel.length})` : ''}</Button>
    </>}>
      <div className="grid gap-3">
        {err && <ErrorBox>{err}</ErrorBox>}
        {sel.length > 0 && <SelectedChips sel={sel} people={list} onRemove={toggle} />}
        {denied
          ? <><p className="text-[13px] text-muted-foreground">{deniedNote}</p><ManualUser onAdd={(u) => !current.has(u) && setSel((s) => (s.includes(u) ? s : [...s, u]))} /></>
          : <PersonList multi people={list?.filter((c) => !current.has(c.username)) ?? null} selected={new Set(sel)} onToggle={(c) => toggle(c.username)} />}
      </div>
    </Dialog>
  )
}

function SelectedChips({ sel, people, onRemove }: { sel: string[]; people: Contact[] | null; onRemove: (u: string) => void }) {
  const by = new Map((people ?? []).map((c) => [c.username, c]))
  return (
    <div className="flex flex-wrap gap-1.5">
      {sel.map((u) => (
        <button key={u} type="button" onClick={() => onRemove(u)} aria-label={`${by.get(u)?.displayName || u} çıkar`}
          className="inline-flex h-7 items-center gap-1.5 rounded-full border bg-muted/50 pl-1 pr-2.5 text-xs hover:bg-accent cursor-pointer">
          <Avatar username={u} name={by.get(u)?.displayName} has={by.get(u)?.avatar} size={20} />
          {by.get(u)?.displayName || u} <span aria-hidden className="text-muted-foreground">×</span>
        </button>
      ))}
    </div>
  )
}
