// Açık sohbet: başlık, gün ve yazara göre gruplanmış mesajlar, sonsuz kaydırma, en altta kalma,
// "Yeni mesajlar" düğmesi, mesaj işlemleri (telefonda uzun basma, masaüstünde menü) ve yazma alanı.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import {
  AlertCircle, ArrowDown, Ban, Check, CheckCheck, ChevronLeft, Clock, Copy, Download, FileText, Info, Link2, LoaderCircle,
  MoreHorizontal, Pencil, Reply, RotateCw, Trash2,
} from 'lucide-react'
import { bytes, dateTime } from '../../lib/format'
import {
  applyLocalDelete, chatApi, clockTime, dayKey, dayLabel, discardTemp, dismissUploads, errText, isOnline, loadAround, loadLatest,
  loadNewer, loadOlder, markRead, messageLink, plainPreview, retrySend, retryUpload, setActiveChat, typingText, useChatConnection,
  useChatMsgs, usePresence, useReads, useTyping, useUploads, type Chat, type ChatAttachment, type Message, type UploadItem,
} from '../../lib/chat'
import { Avatar } from '../people'
import { Button, Dialog, Menu, MenuItem, Sheet, cn, toast } from '../ui'
import { ChatAvatar, otherMember } from './common'
import { MessageBody } from './MessageBody'
import { ChatInfo } from './ChatInfo'
import { Composer } from './Composer'
import { ChatLightbox, attUrl } from './Lightbox'

const GROUP_GAP = 5 * 60

export function Conversation({ chat, me, canSend, target, onTargetDone, onBack, onGone }: {
  chat: Chat; me: string; canSend: boolean; target: number | null; onTargetDone: () => void
  onBack?: () => void; onGone: () => void
}) {
  const cache = useChatMsgs(chat.id)
  const connState = useChatConnection()
  const presence = usePresence()
  const typing = useTyping(chat.id)
  const reads = useReads(chat.id)
  const uploads = useUploads()

  const scroller = useRef<HTMLDivElement>(null)
  const content = useRef<HTMLDivElement>(null)
  const stick = useRef(true)
  const anchor = useRef<{ h: number; top: number } | null>(null)
  const lastSeenId = useRef(0)
  const [atBottom, setAtBottom] = useState(true)
  const [newBelow, setNewBelow] = useState(0)
  const [highlight, setHighlight] = useState(0)
  const [loadErr, setLoadErr] = useState('')
  const [reply, setReply] = useState<Message | null>(null)
  const [editing, setEditing] = useState<Message | null>(null)
  const [sheetFor, setSheetFor] = useState<Message | null>(null)
  const [deleting, setDeleting] = useState<Message | null>(null)
  const [info, setInfo] = useState(false)
  const [lightbox, setLightbox] = useState<{ items: ChatAttachment[]; index: number } | null>(null)
  const pendingJump = useRef(0)

  const messages = useMemo(() => cache?.messages ?? [], [cache?.messages])
  const lastReal = useMemo(() => { for (let i = messages.length - 1; i >= 0; i--) if (!messages[i].local) return messages[i]; return null }, [messages])

  // ---- yükleme ----
  // Bileşen sohbet kimliğiyle anahtarlanır (key): sohbet değişince durum sıfırdan başlar
  useEffect(() => {
    setActiveChat(chat.id, stick.current)
    return () => setActiveChat(0)
  }, [chat.id])

  useEffect(() => {
    const c = cache
    if (target) return // aşağıdaki atlama etkisi yükler
    if (!c || (c.hasMoreAfter && !c.loading)) loadLatest(chat.id).catch((e) => setLoadErr(errText(e)))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [chat.id])

  const scrollToBottom = useCallback((smooth = false) => {
    const el = scroller.current
    if (!el) return
    el.scrollTo({ top: el.scrollHeight, behavior: smooth ? 'smooth' : 'auto' })
  }, [])

  const flash = useCallback((mid: number) => {
    const el = scroller.current?.querySelector<HTMLElement>(`[data-mid="${mid}"]`)
    if (!el) return false
    stick.current = false
    el.scrollIntoView({ block: 'center' })
    setHighlight(mid)
    window.setTimeout(() => setHighlight((h) => (h === mid ? 0 : h)), 2200)
    return true
  }, [])

  const jumpTo = useCallback(async (mid: number) => {
    if (flash(mid)) return
    pendingJump.current = mid
    try { await loadAround(chat.id, mid) } catch (e) { toast.err(errText(e)); pendingJump.current = 0 }
  }, [chat.id, flash])

  // Adres çubuğundaki ?mesaj=<id> (bildirim, arama sonucu veya paylaşılan bağlantı)
  useEffect(() => {
    if (!target) return
    let alive = true
    ;(async () => {
      if (!flash(target)) {
        pendingJump.current = target
        try { await loadAround(chat.id, target) } catch (e) { if (alive) setLoadErr(errText(e)); pendingJump.current = 0 }
      }
      onTargetDone()
    })()
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [target, chat.id])

  // ---- kaydırma ----
  useLayoutEffect(() => {
    const el = scroller.current
    if (!el) return
    if (pendingJump.current && messages.some((m) => m.id === pendingJump.current)) {
      const mid = pendingJump.current
      pendingJump.current = 0
      flash(mid)
      lastSeenId.current = lastReal?.id ?? 0
      return
    }
    if (anchor.current) {
      el.scrollTop = anchor.current.top + (el.scrollHeight - anchor.current.h)
      anchor.current = null
      return
    }
    const last = messages[messages.length - 1]
    const lastId = lastReal?.id ?? 0
    const fresh = lastId > lastSeenId.current
    if (stick.current || (last && last.author === me && (last.local || fresh) && !cache?.hasMoreAfter)) {
      stick.current = true
      scrollToBottom()
      setNewBelow(0)
    } else if (fresh && lastSeenId.current && lastReal && lastReal.author !== me) {
      const seen = lastSeenId.current
      const add = messages.filter((m) => !m.local && m.id > seen && m.author !== me).length
      setNewBelow((n) => n + add)
    }
    if (fresh) lastSeenId.current = lastId
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [messages])

  // Resimler yüklenip yükseklik değişse de en altta kal
  useEffect(() => {
    const c = content.current
    if (!c || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(() => { if (stick.current) scrollToBottom() })
    ro.observe(c)
    return () => ro.disconnect()
  }, [scrollToBottom, chat.id])

  const onScroll = () => {
    const el = scroller.current
    if (!el || !cache) return
    const dist = el.scrollHeight - el.scrollTop - el.clientHeight
    const bottom = dist < 80
    stick.current = bottom && !cache.hasMoreAfter
    if (bottom !== atBottom) setAtBottom(bottom)
    setActiveChat(chat.id, stick.current)
    if (stick.current) setNewBelow(0)
    if (el.scrollTop < 400 && cache.hasMore && !anchor.current) {
      anchor.current = { h: el.scrollHeight, top: el.scrollTop }
      loadOlder(chat.id).then(() => {
        // Yeni bir şey gelmediyse çapa temizlenir
        window.setTimeout(() => { anchor.current = null }, 50)
      }).catch(() => { anchor.current = null })
    }
    if (dist < 400 && cache.hasMoreAfter) loadNewer(chat.id).catch(() => {})
  }

  async function goBottom() {
    if (cache?.hasMoreAfter) {
      stick.current = true
      try { await loadLatest(chat.id) } catch (e) { toast.err(errText(e)) }
    } else {
      stick.current = true
      scrollToBottom(true)
    }
    setNewBelow(0)
  }

  // ---- okundu ----
  useEffect(() => {
    const mark = () => {
      if (document.hidden || !atBottom || cache?.hasMoreAfter || !lastReal) return
      markRead(chat.id, lastReal.id)
    }
    mark()
    document.addEventListener('visibilitychange', mark)
    return () => document.removeEventListener('visibilitychange', mark)
  }, [chat.id, lastReal, atBottom, cache?.hasMoreAfter])

  // ---- işlemler ----
  const admin = chat.kind === 'group' && chat.myRole === 'admin'
  const canEdit = (m: Message) => canSend && m.author === me && m.kind === 'text' && !m.deleted && !m.local
  const canDelete = (m: Message) => canSend && m.kind === 'text' && !m.deleted && !m.local && (m.author === me || admin)

  async function doDelete(m: Message) {
    try {
      await chatApi.del(chat.id, m.id)
      applyLocalDelete(chat.id, m.id)
      setDeleting(null)
      if (editing?.id === m.id) setEditing(null)
    } catch (e) { toast.err(errText(e)) }
  }

  const actions = (m: Message, close: () => void) => {
    const items: { key: string; icon: ReactNode; label: string; run: () => void; danger?: boolean }[] = []
    if (m.deleted || m.kind === 'system' || m.local) return items
    if (canSend) items.push({ key: 'yanit', icon: <Reply size={16} />, label: 'Yanıtla', run: () => { setEditing(null); setReply(m) } })
    if (m.body) items.push({ key: 'kopyala', icon: <Copy size={16} />, label: 'Kopyala', run: () => copyText(m.body, 'Mesaj kopyalandı') })
    if (canEdit(m)) items.push({ key: 'duzenle', icon: <Pencil size={16} />, label: 'Düzenle', run: () => { setReply(null); setEditing(m) } })
    items.push({ key: 'baglanti', icon: <Link2 size={16} />, label: 'Mesaja bağlantı', run: () => copyText(messageLink(chat.id, m.id), 'Bağlantı kopyalandı') })
    if (canDelete(m)) items.push({ key: 'sil', icon: <Trash2 size={16} />, label: 'Sil', danger: true, run: () => setDeleting(m) })
    return items.map((it) => ({ ...it, run: () => { close(); it.run() } }))
  }

  // ---- okundu bilgisi: son kendi mesajın ----
  const myLast = useMemo(() => {
    for (let i = messages.length - 1; i >= 0; i--) {
      const m = messages[i]
      if (m.kind === 'system' || m.local) continue
      return m.author === me ? m : null
    }
    return null
  }, [messages, me])
  const receipt = useMemo(() => {
    if (!myLast || myLast.deleted) return ''
    const ptr = (u: string, fallback?: number) => Math.max(reads?.[u] ?? 0, fallback ?? 0)
    const others = chat.members.filter((m) => m.username !== me)
    if (chat.kind === 'direct') {
      const o = others[0]
      return o && ptr(o.username, o.lastReadId) >= myLast.id ? 'Görüldü' : 'Gönderildi'
    }
    const n = others.filter((o) => ptr(o.username, o.lastReadId) >= myLast.id).length
    if (n === 0) return 'Gönderildi'
    if (n === others.length) return 'Herkes gördü'
    return `${n} kişi gördü`
  }, [myLast, reads, chat.members, chat.kind, me])

  // ---- başlık ----
  const onlineCount = chat.members.filter((m) => isOnline(m, presence)).length
  const other = chat.kind === 'direct' ? otherMember(chat, me) : null
  const typingLine = typingText(typing)
  const subtitle = typingLine || (chat.kind === 'direct'
    ? (other && isOnline(other, presence) ? 'Çevrimiçi' : 'Çevrimdışı')
    : `${chat.members.length} üye${onlineCount ? ` · ${onlineCount} çevrimiçi` : ''}`)

  const offline = connState === 'offline'

  // ---- satırlar ----
  const days = useMemo(() => buildDays(messages), [messages])
  const allImages = useMemo(() => messages.flatMap((m) => (m.deleted ? [] : (m.attachments ?? []).filter(isImage))), [messages])

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="flex h-14 shrink-0 items-center gap-1 border-b px-1.5 sm:px-3">
        {onBack && (
          <button onClick={onBack} aria-label="Sohbetlere dön" className="grid size-10 shrink-0 place-items-center rounded-full hover:bg-accent cursor-pointer md:hidden">
            <ChevronLeft size={22} />
          </button>
        )}
        <button onClick={() => setInfo(true)} className="flex min-w-0 flex-1 items-center gap-2.5 rounded-lg px-1.5 py-1 text-left hover:bg-accent/60 cursor-pointer">
          <ChatAvatar chat={chat} me={me} size={38} />
          <span className="flex min-w-0 flex-col leading-tight">
            <span className="truncate text-[15px] font-semibold sm:text-sm">{chat.name}</span>
            <span className={cn('truncate text-xs', typingLine ? 'font-medium text-success' : 'text-muted-foreground')}>{subtitle}</span>
          </span>
        </button>
        <button onClick={() => setInfo(true)} aria-label={chat.kind === 'group' ? 'Grup bilgisi' : 'Kişi bilgisi'}
          className="grid size-10 shrink-0 place-items-center rounded-full text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
          <Info size={19} />
        </button>
      </header>

      <div className="relative min-h-0 flex-1">
        <div ref={scroller} onScroll={onScroll} className="absolute inset-0 overflow-y-auto overscroll-contain" role="log" aria-label={`${chat.name} mesajları`}>
          <div ref={content} className="mx-auto flex min-h-full max-w-3xl flex-col justify-end px-2 py-3 sm:px-4">
            {!cache || (cache.loading && messages.length === 0) ? (
              loadErr ? <CenterNote>{loadErr}<Button size="sm" className="mt-3" onClick={() => { setLoadErr(''); loadLatest(chat.id).catch((e) => setLoadErr(errText(e))) }}>Tekrar dene</Button></CenterNote>
                : <CenterNote><LoaderCircle size={18} className="animate-spin" /></CenterNote>
            ) : (
              <>
                {cache.hasMore
                  ? <div className="flex justify-center py-3 text-muted-foreground"><LoaderCircle size={16} className="animate-spin" /></div>
                  : messages.length > 0 && <p className="py-4 text-center text-xs text-muted-foreground">Sohbetin başlangıcı</p>}
                {messages.length === 0 && (
                  <CenterNote>
                    <span className="font-medium text-foreground">Henüz mesaj yok</span>
                    <span>{canSend ? 'İlk mesajı sen gönder.' : 'Mesajlar geldiğinde burada görünür.'}</span>
                  </CenterNote>
                )}
                {days.map((d) => (
                  <section key={d.key} aria-label={d.label}>
                    <div className="sticky top-1 z-[1] my-3 flex justify-center">
                      <span className="rounded-full border bg-background/90 px-3 py-0.5 text-xs font-medium text-muted-foreground shadow-xs backdrop-blur">{d.label}</span>
                    </div>
                    {d.rows.map((r) => (
                      <MessageRow key={r.m.local?.tempId ?? r.m.id} m={r.m} first={r.first} last={r.last} me={me} group={chat.kind === 'group'}
                        avatar={chat.members.find((x) => x.username === r.m.author)?.avatar}
                        highlight={highlight === r.m.id} receipt={myLast?.id === r.m.id ? receipt : ''}
                        uploads={uploads[r.m.id]} actions={actions}
                        onLongPress={() => setSheetFor(r.m)}
                        onReplyClick={(id) => jumpTo(id)}
                        onImage={(a) => setLightbox({ items: allImages, index: Math.max(0, allImages.findIndex((x) => x.id === a.id)) })}
                      />
                    ))}
                  </section>
                ))}
                {cache.hasMoreAfter && <div className="flex justify-center py-3 text-muted-foreground"><LoaderCircle size={16} className="animate-spin" /></div>}
              </>
            )}
          </div>
        </div>

        {(!atBottom || cache?.hasMoreAfter) && messages.length > 0 && (
          <button onClick={goBottom}
            className={cn('absolute bottom-3 right-3 z-10 inline-flex h-10 items-center gap-1.5 rounded-full border bg-popover shadow-lg hover:bg-accent cursor-pointer sayfa-gir',
              newBelow ? 'px-4 text-sm font-medium' : 'w-10 justify-center')}
            aria-label={newBelow ? `${newBelow} yeni mesaj, en alta git` : 'En alta git'}>
            {newBelow ? <>Yeni mesajlar <ArrowDown size={15} /></> : <ArrowDown size={17} />}
          </button>
        )}
      </div>

      <Composer chat={chat} me={me} canSend={canSend} offline={offline} reply={reply} editing={editing}
        onCancel={() => { setReply(null); setEditing(null) }}
        onEditLast={() => { const m = [...messages].reverse().find(canEdit); if (m) { setReply(null); setEditing(m) } }}
        onSent={() => { setReply(null); stick.current = true }} />

      <Sheet open={!!sheetFor} onClose={() => setSheetFor(null)} label="Mesaj işlemleri">
        {sheetFor && (
          <div className="p-2 pt-4">
            <p className="mx-3 mb-2 line-clamp-2 pr-6 text-[13px] text-muted-foreground">{plainPreview(sheetFor.body, 160) || '📎 dosya'}</p>
            {actions(sheetFor, () => setSheetFor(null)).map((a) => (
              <button key={a.key} onClick={a.run}
                className={cn('flex w-full items-center gap-3 rounded-lg px-3 py-3 text-left text-[15px] cursor-pointer [&_svg]:text-muted-foreground',
                  a.danger ? 'text-destructive hover:bg-destructive/10 [&_svg]:text-destructive' : 'hover:bg-accent')}>
                {a.icon}{a.label}
              </button>
            ))}
          </div>
        )}
      </Sheet>

      <Dialog open={!!deleting} onClose={() => setDeleting(null)} title="Mesajı sil"
        footer={<><Button onClick={() => setDeleting(null)}>Vazgeç</Button><Button variant="destructive" onClick={() => deleting && doDelete(deleting)}>Sil</Button></>}>
        <p className="text-sm text-muted-foreground">
          {deleting && deleting.author !== me
            ? `${deleting.authorName || deleting.author} kullanıcısının mesajı herkes için silinecek. Eklenen dosyalar da silinir.`
            : 'Mesaj herkes için silinecek ve yerinde “Bu mesaj silindi” yazacak. Eklenen dosyalar da silinir.'}
        </p>
      </Dialog>

      {info && <ChatInfo chat={chat} me={me} canSend={canSend} onClose={() => setInfo(false)} onGone={() => { setInfo(false); onGone() }} />}
      {lightbox && <ChatLightbox items={lightbox.items} index={lightbox.index} onIndex={(i) => setLightbox((l) => l && { ...l, index: i })} onClose={() => setLightbox(null)} />}
    </div>
  )
}

function CenterNote({ children }: { children: ReactNode }) {
  return <div className="flex flex-1 flex-col items-center justify-center gap-1 py-16 text-center text-sm text-muted-foreground">{children}</div>
}

type Row = { m: Message; first: boolean; last: boolean }
type Day = { key: string; label: string; rows: Row[] }

// Günlere böl; aynı kişinin 5 dakika içindeki ardışık mesajları tek blok gibi görünür
function buildDays(list: Message[]): Day[] {
  const out: Day[] = []
  const joins = (a: Message | undefined, b: Message | undefined) => !!a && !!b && a.author === b.author && a.kind !== 'system' && b.kind !== 'system' &&
    dayKey(a.createdAt) === dayKey(b.createdAt) && Math.abs(b.createdAt - a.createdAt) <= GROUP_GAP
  list.forEach((m, i) => {
    const k = dayKey(m.createdAt)
    if (out.at(-1)?.key !== `gun-${k}`) out.push({ key: `gun-${k}`, label: dayLabel(m.createdAt), rows: [] })
    out.at(-1)!.rows.push({ m, first: !joins(list[i - 1], m), last: !joins(m, list[i + 1]) })
  })
  return out
}

const isImage = (a: ChatAttachment) => a.mime.startsWith('image/') && !a.mime.includes('svg')

function copyText(text: string, ok: string) {
  const done = () => toast.ok(ok)
  if (navigator.clipboard?.writeText) {
    navigator.clipboard.writeText(text).then(done, () => fallbackCopy(text) && done())
  } else if (fallbackCopy(text)) done()
  else toast.err('Kopyalanamadı')
}
// Güvenli olmayan (http) bağlantıda Clipboard API yoktur
function fallbackCopy(text: string) {
  const t = document.createElement('textarea')
  t.value = text
  t.setAttribute('readonly', '')
  t.style.position = 'fixed'
  t.style.opacity = '0'
  document.body.appendChild(t)
  t.select()
  let ok = false
  try { ok = document.execCommand('copy') } catch { ok = false }
  t.remove()
  return ok
}

function MessageRow({ m, first, last, me, group, avatar, highlight, receipt, uploads, actions, onLongPress, onReplyClick, onImage }: {
  m: Message; first: boolean; last: boolean; me: string; group: boolean; avatar?: boolean; highlight: boolean; receipt: string
  uploads?: UploadItem[]
  actions: (m: Message, close: () => void) => { key: string; icon: ReactNode; label: string; run: () => void; danger?: boolean }[]
  onLongPress: () => void; onReplyClick: (id: number) => void; onImage: (a: ChatAttachment) => void
}) {
  const press = useRef<{ t: number; x: number; y: number } | null>(null)
  const own = m.author === me

  if (m.kind === 'system') {
    return (
      <div data-mid={m.id} className="my-2 flex justify-center px-6">
        <span className="rounded-lg bg-muted/70 px-3 py-1 text-center text-xs text-muted-foreground">{plainPreview(m.body, 300)}</span>
      </div>
    )
  }

  const hasActions = !m.deleted && !m.local
  const startPress = (x: number, y: number) => {
    if (!hasActions) return
    const t = window.setTimeout(() => { press.current = null; navigator.vibrate?.(10); onLongPress() }, 450)
    press.current = { t, x, y }
  }
  const cancelPress = () => { if (press.current) { window.clearTimeout(press.current.t); press.current = null } }

  const atts = m.deleted ? [] : m.attachments ?? []
  const imgs = atts.filter(isImage)
  const others = atts.filter((a) => !isImage(a))
  const showName = group && !own && first
  const failed = m.local?.status === 'failed'
  const sending = m.local?.status === 'sending'

  return (
    <div data-mid={m.id} className={cn('group/msg flex items-end gap-2', own ? 'justify-end pl-10 sm:pl-16' : 'pr-10 sm:pr-16', first ? 'mt-2.5' : 'mt-0.5')}>
      {group && !own && (
        <span className="w-7 shrink-0 self-end">
          {last && <Avatar username={m.author} name={m.authorName} has={avatar} size={28} />}
        </span>
      )}
      <div className={cn('flex min-w-0 max-w-[min(100%,36rem)] flex-col', own ? 'items-end' : 'items-start')}>
        {showName && <span className="mb-0.5 ml-3 text-xs font-medium text-muted-foreground">{m.authorName || m.author}</span>}
        <div className={cn('flex max-w-full items-center gap-1', own && 'flex-row-reverse')}>
          <div
            onTouchStart={(e) => startPress(e.touches[0].clientX, e.touches[0].clientY)}
            onTouchMove={(e) => { const p = press.current; if (p && Math.hypot(e.touches[0].clientX - p.x, e.touches[0].clientY - p.y) > 10) cancelPress() }}
            onTouchEnd={cancelPress}
            onTouchCancel={cancelPress}
            onContextMenu={(e) => { if (hasActions && window.matchMedia('(hover: none)').matches) { e.preventDefault(); cancelPress(); onLongPress() } }}
            className={cn('relative min-w-0 max-w-full rounded-2xl px-3 py-1.5 text-[15px] transition-shadow sm:text-sm [-webkit-touch-callout:none] [@media(hover:none)]:select-none',
              own ? 'chat-own bg-primary text-primary-foreground' : 'bg-muted text-foreground',
              own ? (first ? 'rounded-tr-2xl' : 'rounded-tr-md') : (first ? 'rounded-tl-2xl' : 'rounded-tl-md'),
              own ? (last ? '' : 'rounded-br-md') : (last ? '' : 'rounded-bl-md'),
              failed && 'opacity-70 ring-1 ring-destructive', sending && 'opacity-80',
              highlight && 'ring-2 ring-brand ring-offset-2 ring-offset-background',
              m.mentions?.includes(me) && !own && 'ring-1 ring-brand/60')}>
            {m.deleted ? (
              <span className="flex items-center gap-1.5 py-0.5 italic opacity-70"><Ban size={13} /> Bu mesaj silindi</span>
            ) : (
              <>
                {m.replyTo && (
                  <button type="button" onClick={() => m.replyTo && !m.replyTo.deleted && onReplyClick(m.replyTo.id)}
                    className={cn('-mx-1 mb-1 mt-0.5 block w-[calc(100%+0.5rem)] min-w-40 rounded-lg border-l-2 px-2 py-1 text-left cursor-pointer',
                      own ? 'border-primary-foreground/60 bg-primary-foreground/10' : 'border-brand bg-background/60')}>
                    <span className="block truncate text-xs font-medium">{m.replyTo.author === me ? 'Sen' : m.replyTo.authorName || m.replyTo.author}</span>
                    <span className={cn('block truncate text-xs', own ? 'text-primary-foreground/75' : 'text-muted-foreground')}>
                      {m.replyTo.deleted ? 'Bu mesaj silindi' : plainPreview(m.replyTo.body, 120) || '📎 dosya'}
                    </span>
                  </button>
                )}
                {imgs.length > 0 && (
                  <div className={cn('-mx-1.5 mb-1 mt-0.5 grid gap-1', imgs.length > 1 ? 'grid-cols-2' : 'grid-cols-1')}>
                    {imgs.map((a) => (
                      <button key={a.id} type="button" onClick={() => onImage(a)} className="overflow-hidden rounded-xl bg-black/5 cursor-zoom-in" aria-label={`${a.filename} resmini aç`}>
                        <img src={attUrl(a)} alt={a.filename} loading="lazy"
                          className={cn('block object-cover', imgs.length > 1 ? 'aspect-square w-full sm:w-40' : 'max-h-72 w-auto max-w-full sm:max-w-80')} />
                      </button>
                    ))}
                  </div>
                )}
                {others.length > 0 && (
                  <div className="my-1 grid gap-1">
                    {others.map((a) => (
                      <a key={a.id} href={attUrl(a)} download={a.filename}
                        className={cn('flex min-w-0 items-center gap-2 rounded-lg px-2 py-1.5', own ? 'bg-primary-foreground/10 hover:bg-primary-foreground/20' : 'bg-background/70 hover:bg-background')}>
                        <FileText size={18} className="shrink-0 opacity-70" />
                        <span className="flex min-w-0 flex-1 flex-col leading-tight">
                          <span className="truncate text-[13px] font-medium">{a.filename}</span>
                          <span className="text-[11px] opacity-70">{bytes(a.size)}</span>
                        </span>
                        <Download size={15} className="shrink-0 opacity-70" />
                      </a>
                    ))}
                  </div>
                )}
                {m.local && m.local.files.length > 0 && (
                  <div className="my-1 grid gap-1">
                    {m.local.files.map((f, i) => (
                      <span key={i} className="flex items-center gap-2 rounded-lg bg-primary-foreground/10 px-2 py-1.5 text-[13px]">
                        <FileText size={16} className="shrink-0 opacity-70" /><span className="truncate">{f.name}</span>
                        <span className="ml-auto shrink-0 text-[11px] opacity-70">{bytes(f.size)}</span>
                      </span>
                    ))}
                  </div>
                )}
                {uploads && uploads.length > 0 && <UploadProgress items={uploads} chatId={m.chatId} messageId={m.id} />}
                {m.body && <MessageBody text={m.body} mentions={m.mentions ?? []} me={me} />}
              </>
            )}
            <span className={cn('mt-0.5 flex items-center justify-end gap-1 text-[11px] leading-none tabular-nums', own ? 'text-primary-foreground/65' : 'text-muted-foreground')}>
              {m.editedAt && !m.deleted && <span>düzenlendi</span>}
              {m.sentAt && !m.deleted && <span title="Telefonda internetsiz yazıldı, sonra ulaştı">yazıldı: {dayKey(m.sentAt) === dayKey(m.createdAt) ? clockTime(m.sentAt) : dateTime(m.sentAt)} · geldi:</span>}
              {sending ? <Clock size={11} aria-label="Gönderiliyor" /> : failed ? <AlertCircle size={11} aria-label="Gönderilemedi" /> : clockTime(m.createdAt)}
            </span>
          </div>
          {hasActions && <HoverActions m={m} actions={actions} own={own} />}
        </div>
        {failed && m.local && (
          <div className="mt-1 flex flex-wrap items-center justify-end gap-x-2 text-xs text-destructive">
            <span>Gönderilemedi{m.local.error ? `: ${m.local.error}` : ''}</span>
            <button onClick={() => retrySend(m.chatId, m.local!.tempId)} className="inline-flex items-center gap-1 font-medium underline-offset-2 hover:underline cursor-pointer"><RotateCw size={11} /> Tekrar dene</button>
            <button onClick={() => discardTemp(m.chatId, m.local!.tempId)} className="text-muted-foreground underline-offset-2 hover:underline cursor-pointer">Vazgeç</button>
          </div>
        )}
        {receipt && (
          <span className="mt-0.5 flex items-center gap-1 pr-1 text-[11px] text-muted-foreground">
            {receipt === 'Gönderildi' ? <Check size={12} /> : <CheckCheck size={12} className="text-info" />} {receipt}
          </span>
        )}
      </div>
    </div>
  )
}

function HoverActions({ m, actions, own }: { m: Message; actions: (m: Message, close: () => void) => { key: string; icon: ReactNode; label: string; run: () => void; danger?: boolean }[]; own: boolean }) {
  return (
    <div className="hidden shrink-0 opacity-0 transition-opacity group-hover/msg:opacity-100 focus-within:opacity-100 [@media(hover:hover)]:block">
      <Menu align={own ? 'end' : 'start'} trigger={(open) => (
        <button onClick={open} aria-label="Mesaj işlemleri" className="grid size-7 place-items-center rounded-full text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
          <MoreHorizontal size={16} />
        </button>
      )}>
        {(close) => actions(m, close).map((a) => <MenuItem key={a.key} onClick={a.run} danger={a.danger}>{a.icon}{a.label}</MenuItem>)}
      </Menu>
    </div>
  )
}

function UploadProgress({ items, chatId, messageId }: { items: UploadItem[]; chatId: number; messageId: number }) {
  const failed = items.some((x) => x.error)
  return (
    <div className="my-1 grid gap-1.5">
      {items.filter((x) => !x.done).map((it) => (
        <div key={it.key} className="rounded-lg bg-black/10 px-2 py-1.5 text-[12px] dark:bg-white/10">
          <div className="flex items-center gap-2">
            <span className="min-w-0 flex-1 truncate">{it.file.name}</span>
            {it.error
              ? <button onClick={() => retryUpload(chatId, messageId, it.key)} className="inline-flex shrink-0 items-center gap-1 font-medium underline cursor-pointer"><RotateCw size={11} /> Tekrar</button>
              : <span className="shrink-0 tabular-nums opacity-75">%{Math.round((it.sent / Math.max(1, it.total)) * 100)}</span>}
          </div>
          {it.error ? <p className="mt-0.5 text-[11px] opacity-90">{it.error}</p> : (
            <div className="mt-1 h-1 overflow-hidden rounded-full bg-black/15 dark:bg-white/15">
              <div className="h-full rounded-full bg-current transition-[width]" style={{ width: `${Math.round((it.sent / Math.max(1, it.total)) * 100)}%` }} />
            </div>
          )}
        </div>
      ))}
      {failed && <button onClick={() => dismissUploads(messageId)} className="justify-self-end text-[11px] underline opacity-75 cursor-pointer">Yüklenemeyenleri bırak</button>}
    </div>
  )
}
