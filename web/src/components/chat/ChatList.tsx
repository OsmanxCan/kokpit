// Sohbet listesi: arama (ad süzme + mesajlarda arama), son mesaj önizlemesi, okunmamış rozeti.
import { useEffect, useMemo, useState } from 'react'
import { BellOff, LoaderCircle, MessageSquarePlus, MessagesSquare, Plus, Search, Users, X } from 'lucide-react'
import {
  chatApi, errText, listTime, messagePreview, plainPreview, typingText, useAllTyping, useUnread, type Chat, type SearchHit,
} from '../../lib/chat'
import { Button, Input, Menu, MenuItem, Skeleton, cn } from '../ui'
import { ChatAvatar, UnreadBadge } from './common'

export function ChatList({ list, error, sel, me, canSend, onOpen, onJump, onNewDirect, onNewGroup, onRetry }: {
  list: Chat[] | null; error: string | null; sel: number | null; me: string; canSend: boolean
  onOpen: (id: number) => void; onJump: (chatId: number, mid: number) => void
  onNewDirect: () => void; onNewGroup: () => void; onRetry: () => void
}) {
  const [q, setQ] = useState('')
  const [hits, setHits] = useState<SearchHit[] | null>(null)
  const [searching, setSearching] = useState(false)
  const [searchErr, setSearchErr] = useState('')
  const [searched, setSearched] = useState('')
  const { chats: unread } = useUnread()
  const typing = useAllTyping()

  const query = q.trim().toLocaleLowerCase('tr-TR')
  useEffect(() => { if (!q.trim()) { setHits(null); setSearched(''); setSearchErr('') } }, [q])

  const filtered = useMemo(() => {
    if (!list) return null
    if (!query) return list
    return list.filter((c) => c.name.toLocaleLowerCase('tr-TR').includes(query) ||
      c.members.some((m) => m.username !== me && (m.displayName.toLocaleLowerCase('tr-TR').includes(query) || m.username.toLowerCase().includes(query))))
  }, [list, query, me])

  async function searchMessages() {
    const s = q.trim()
    if (s.length < 2) { setSearchErr('En az 2 harf yaz'); return }
    setSearching(true)
    setSearchErr('')
    try {
      setHits(await chatApi.search(s))
      setSearched(s)
    } catch (e) { setSearchErr(errText(e)) } finally { setSearching(false) }
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex h-14 shrink-0 items-center gap-2 border-b px-3">
        <h2 className="flex-1 truncate text-base font-semibold">Sohbetler</h2>
        {canSend && (
          <Menu trigger={(open) => (
            <Button variant="default" size="sm" className="h-9" onClick={open} aria-label="Yeni sohbet veya grup"><Plus size={15} /> Yeni</Button>
          )}>
            {(close) => (
              <>
                <MenuItem onClick={() => { close(); onNewDirect() }}><MessageSquarePlus size={16} /> Yeni sohbet</MenuItem>
                <MenuItem onClick={() => { close(); onNewGroup() }}><Users size={16} /> Yeni grup</MenuItem>
              </>
            )}
          </Menu>
        )}
      </div>

      <div className="shrink-0 p-2">
        <form className="relative" onSubmit={(e) => { e.preventDefault(); searchMessages() }}>
          <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" />
          <Input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder="Sohbet veya kişi ara" aria-label="Sohbetlerde ara"
            className="h-10 pl-9 text-base sm:text-sm" enterKeyHint="search" />
        </form>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-6">
        {hits !== null ? (
          <SearchResults hits={hits} q={searched} onJump={onJump} onClose={() => { setHits(null); setSearched('') }} />
        ) : (
          <>
            {filtered === null ? (
              error ? (
                <div className="px-3 py-8 text-center text-sm text-muted-foreground">
                  <p>{error}</p>
                  <Button size="sm" className="mt-3" onClick={onRetry}>Tekrar dene</Button>
                </div>
              ) : <ListSkeleton />
            ) : filtered.length === 0 && !query ? (
              <EmptyList canSend={canSend} onNewDirect={onNewDirect} />
            ) : (
              <ul className="flex flex-col gap-0.5">
                {filtered.map((c) => (
                  <li key={c.id}>
                    <ChatRow c={c} me={me} active={c.id === sel} unread={unread[c.id] ?? c.unread}
                      typing={typingText(Object.values(typing[c.id] ?? {}))} onOpen={() => onOpen(c.id)} />
                  </li>
                ))}
              </ul>
            )}
            {query && (
              <div className="mt-2 px-1">
                {filtered && filtered.length === 0 && <p className="px-2 pb-2 text-sm text-muted-foreground">Bu adla bir sohbet yok.</p>}
                <Button variant="ghost" className="h-10 w-full justify-start gap-2 px-3 text-left" onClick={searchMessages} disabled={searching}>
                  {searching ? <LoaderCircle size={15} className="animate-spin" /> : <Search size={15} />}
                  <span className="truncate">“{q.trim()}” için mesajlarda ara</span>
                </Button>
                {searchErr && <p className="px-3 py-1 text-[13px] text-destructive">{searchErr}</p>}
              </div>
            )}
          </>
        )}
      </div>
    </div>
  )
}

function ChatRow({ c, me, active, unread, typing, onOpen }: { c: Chat; me: string; active: boolean; unread: number; typing: string; onOpen: () => void }) {
  const preview = messagePreview(c.lastMessage, c, me)
  const time = listTime(c.lastMessage?.createdAt ?? c.updatedAt)
  return (
    <button onClick={onOpen} aria-current={active ? 'true' : undefined}
      className={cn('flex w-full items-center gap-3 rounded-lg px-2.5 py-2.5 text-left outline-none transition-colors cursor-pointer',
        'focus-visible:ring-[3px] focus-visible:ring-ring/40', active ? 'bg-accent' : 'hover:bg-accent/60')}>
      <ChatAvatar chat={c} me={me} size={46} />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex items-center gap-2">
          <span className={cn('min-w-0 flex-1 truncate text-[15px] sm:text-sm', unread ? 'font-semibold' : 'font-medium')}>{c.name}</span>
          <span className={cn('shrink-0 text-xs tabular-nums', unread && !c.muted ? 'font-medium text-foreground' : 'text-muted-foreground')}>{time}</span>
        </span>
        <span className="flex items-center gap-2">
          {typing
            ? <span className="min-w-0 flex-1 truncate text-[13px] font-medium text-success">{typing}</span>
            : <span className={cn('min-w-0 flex-1 truncate text-[13px]', unread ? 'text-foreground' : 'text-muted-foreground',
                c.lastMessage?.deleted && 'italic')}>{preview || (c.kind === 'group' ? 'Grup oluşturuldu' : 'Henüz mesaj yok')}</span>}
          {c.muted && <BellOff size={13} className="shrink-0 text-muted-foreground" aria-label="Sessizde" />}
          <UnreadBadge n={unread} muted={c.muted} />
        </span>
      </span>
    </button>
  )
}

function SearchResults({ hits, q, onJump, onClose }: { hits: SearchHit[]; q: string; onJump: (chatId: number, mid: number) => void; onClose: () => void }) {
  return (
    <div>
      <div className="flex items-center gap-2 px-2 py-1.5">
        <span className="flex-1 text-xs font-medium uppercase tracking-wider text-muted-foreground">Mesaj sonuçları · {hits.length}</span>
        <button onClick={onClose} className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs text-muted-foreground hover:bg-accent cursor-pointer"><X size={13} /> Kapat</button>
      </div>
      {hits.length === 0 ? (
        <p className="px-3 py-8 text-center text-sm text-muted-foreground">“{q}” geçen bir mesaj bulunamadı.</p>
      ) : (
        <ul className="flex flex-col gap-0.5">
          {hits.map((h) => (
            <li key={h.message.id}>
              <button onClick={() => onJump(h.chat.id, h.message.id)}
                className="grid w-full gap-0.5 rounded-lg px-3 py-2.5 text-left hover:bg-accent/60 cursor-pointer">
                <span className="flex items-center gap-2 text-xs text-muted-foreground">
                  <span className="min-w-0 flex-1 truncate font-medium text-foreground">{h.chat.name}</span>
                  <span className="shrink-0 tabular-nums">{listTime(h.message.createdAt)}</span>
                </span>
                <span className="line-clamp-2 text-[13px] text-muted-foreground">
                  <span className="text-foreground/80">{(h.message.authorName || h.message.author).split(/\s+/)[0]}: </span>
                  <Highlight text={plainPreview(h.message.body, 200)} q={q} />
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function Highlight({ text, q }: { text: string; q: string }) {
  if (!q) return <>{text}</>
  const i = text.toLocaleLowerCase('tr-TR').indexOf(q.toLocaleLowerCase('tr-TR'))
  if (i < 0) return <>{text}</>
  return <>{text.slice(0, i)}<mark className="rounded-sm bg-brand/30 text-foreground">{text.slice(i, i + q.length)}</mark>{text.slice(i + q.length)}</>
}

function ListSkeleton() {
  return (
    <div className="flex flex-col gap-1">
      {Array.from({ length: 6 }, (_, i) => (
        <div key={i} className="flex items-center gap-3 px-2.5 py-2.5">
          <Skeleton className="size-11 rounded-full" />
          <div className="grid flex-1 gap-2"><Skeleton className="h-3.5 w-2/5" /><Skeleton className="h-3 w-4/5" /></div>
        </div>
      ))}
    </div>
  )
}

function EmptyList({ canSend, onNewDirect }: { canSend: boolean; onNewDirect: () => void }) {
  return (
    <div className="px-4 py-12 text-center">
      <div className="mx-auto mb-3 grid size-12 place-items-center rounded-xl bg-muted"><MessagesSquare size={22} className="text-muted-foreground" /></div>
      <p className="text-sm font-medium">Henüz sohbet yok</p>
      <p className="mt-1 text-[13px] text-muted-foreground">
        {canSend ? 'Ekipten biriyle konuşmaya başla ya da bir grup kur.' : 'Biri seninle bir sohbet başlattığında burada görünür.'}
      </p>
      {canSend && <Button variant="default" size="sm" className="mt-4" onClick={onNewDirect}><MessageSquarePlus size={15} /> Yeni sohbet</Button>}
    </div>
  )
}
