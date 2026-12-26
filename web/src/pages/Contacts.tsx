// Kişiler: çalışma alanındaki kullanıcıların rehberi (dışarıdan kişi eklenmez).
import { useMemo, useState } from 'react'
import { Mail, Phone, Search, UsersRound } from 'lucide-react'
import type { Contact } from '../lib/api'
import { usePoll } from '../lib/hooks'
import { useMe } from '../lib/me'
import { Avatar, presence } from '../components/people'
import { Card, Empty, ErrorBox, Input, PageHeader, Sheet, Skeleton, Tag, cn } from '../components/ui'

const norm = (s: string) => (s || '').toLocaleLowerCase('tr-TR')

export function Contacts() {
  const { data, error, loading } = usePoll<Contact[]>('/api/contacts', 60000)
  const { me } = useMe()
  const [q, setQ] = useState('')
  const [open, setOpen] = useState<Contact | null>(null)

  const list = useMemo(() => {
    const all = data ?? []
    const n = norm(q.trim())
    if (!n) return all
    return all.filter((c) => [c.displayName, c.username, c.title, c.email, c.phone].some((v) => norm(v).includes(n)))
  }, [data, q])

  const online = (data ?? []).filter((c) => c.online).length

  return (
    <div className="mx-auto w-full max-w-5xl">
      <PageHeader title="Kişiler" desc={data ? `${data.length} kişi${online ? ` · ${online} çevrimiçi` : ''}` : 'Ekipteki herkes'} />
      <div className="relative mb-4 sm:max-w-sm">
        <Search size={16} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" />
        <Input type="search" placeholder="İsim, unvan veya e-posta ara" value={q} onChange={(e) => setQ(e.target.value)} className="h-10 pl-9" aria-label="Kişilerde ara" />
      </div>

      {error && !data && <ErrorBox>{error}</ErrorBox>}
      {loading && !data ? (
        <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
          {Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="h-[72px] rounded-xl" />)}
        </div>
      ) : data && data.length === 0 ? (
        <Card className="p-8 text-center">
          <UsersRound size={22} className="mx-auto mb-2 text-muted-foreground" />
          <p className="text-sm text-muted-foreground">Henüz başka kimse yok. Yönetici yeni kullanıcı davet ettiğinde burada görünür.</p>
        </Card>
      ) : list.length === 0 && data ? (
        <Empty>“{q}” ile eşleşen kişi yok.</Empty>
      ) : (
        <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
          {list.map((c) => (
            <li key={c.username}>
              <button onClick={() => setOpen(c)}
                className="flex w-full items-center gap-3 rounded-xl border bg-card p-3 text-left shadow-xs transition-colors hover:bg-accent/50 cursor-pointer">
                <Avatar username={c.username} name={c.displayName} has={c.avatar} size={44} online={c.online} />
                <span className="grid min-w-0 flex-1 gap-0.5">
                  <span className="flex items-center gap-2 truncate text-sm font-medium">
                    <span className="truncate">{c.displayName || c.username}</span>
                    {c.username === me.username && <Tag>sen</Tag>}
                  </span>
                  {c.title && <span className="truncate text-[13px] text-muted-foreground">{c.title}</span>}
                  <span className={cn('truncate text-xs', c.online ? 'text-success' : 'text-muted-foreground')}>{presence(c.online, c.lastSeen)}</span>
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}

      <Sheet open={!!open} onClose={() => setOpen(null)} label={open?.displayName || open?.username || 'Kişi'}>
        {open && <ContactDetail c={open} />}
      </Sheet>
    </div>
  )
}

function ContactDetail({ c }: { c: Contact }) {
  const rows = [
    c.email && { icon: Mail, label: 'E-posta', value: c.email, href: `mailto:${c.email}` },
    c.phone && { icon: Phone, label: 'Telefon', value: c.phone, href: `tel:${c.phone.replace(/[^\d+]/g, '')}` },
  ].filter(Boolean) as { icon: typeof Mail; label: string; value: string; href: string }[]
  return (
    <div className="grid gap-5 p-6 pt-6">
      <div className="flex flex-col items-center text-center">
        <Avatar username={c.username} name={c.displayName} has={c.avatar} size={88} online={c.online} />
        <h2 className="mt-3 text-lg font-semibold">{c.displayName || c.username}</h2>
        {c.title && <p className="text-sm text-muted-foreground">{c.title}</p>}
        <p className={cn('mt-1 text-xs', c.online ? 'text-success' : 'text-muted-foreground')}>{presence(c.online, c.lastSeen)}</p>
      </div>
      {rows.length === 0 ? (
        <p className="text-center text-sm text-muted-foreground">İletişim bilgisi eklenmemiş.</p>
      ) : (
        <div className="grid gap-2">
          {rows.map((r) => (
            <a key={r.label} href={r.href} className="flex items-center gap-3 rounded-xl border p-3 hover:bg-accent">
              <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-muted"><r.icon size={16} /></span>
              <span className="grid min-w-0">
                <span className="text-xs text-muted-foreground">{r.label}</span>
                <span className="truncate text-sm font-medium">{r.value}</span>
              </span>
            </a>
          ))}
        </div>
      )}
      <p className="text-center text-xs text-muted-foreground">@{c.username}</p>
    </div>
  )
}
