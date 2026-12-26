// Uygulama genelinde sohbet: bağlantıyı başlatır, sekme başlığına okunmamış sayısını yazar
// ve başka bir sayfadayken gelen mesajlar için küçük bir bildirim (toast) gösterir.
import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { X } from 'lucide-react'
import { can, useMe } from '../../lib/me'
import {
  getChat, isListVisible, isViewing, messagePreview, myName, plainPreview, onChatEvent, startChat, stopChat, useUnread, type Chat, type Message,
} from '../../lib/chat'
import { Avatar } from '../people'

export function useChatEnabled() {
  const { me } = useMe()
  return can(me, 'chat', 'view') && !!me.workspace?.enabled && !!me.workspace?.ready
}

export function ChatRuntime() {
  const { me } = useMe()
  const enabled = useChatEnabled()
  const { total } = useUnread()

  useEffect(() => {
    if (!enabled) return
    startChat({ username: me.username, displayName: me.displayName })
    return () => stopChat()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, me.username])

  // Görünen ad değişirse iyimser mesajlarda doğru ad görünsün
  useEffect(() => { if (enabled) startChat({ username: me.username, displayName: me.displayName }) }, [enabled, me.username, me.displayName])

  useEffect(() => {
    const base = document.title.replace(/^\(\d+\+?\) /, '')
    const n = enabled ? total : 0
    document.title = n > 0 ? `(${n > 99 ? '99+' : n}) ${base}` : base
  }, [total, enabled])

  if (!enabled) return null
  return <ChatToasts />
}

interface ToastT { key: number; chat: Chat | undefined; m: Message }

function ChatToasts() {
  const [list, setList] = useState<ToastT[]>([])
  const nav = useNavigate()
  const timers = useRef<number[]>([])

  useEffect(() => onChatEvent((e) => {
    if (e.type !== 'message.new') return
    const m = e.message
    if (m.author === myName() || m.kind === 'system' || document.hidden) return
    const chat = getChat(m.chatId)
    if (chat?.muted || isViewing(m.chatId) || isListVisible()) return
    const key = Date.now() + Math.random()
    setList((l) => [...l.filter((t) => t.m.chatId !== m.chatId), { key, chat, m }].slice(-3))
    timers.current.push(window.setTimeout(() => setList((l) => l.filter((t) => t.key !== key)), 5000))
  }), [])
  useEffect(() => () => timers.current.forEach((t) => window.clearTimeout(t)), [])

  if (list.length === 0) return null
  return (
    <div className="pointer-events-none fixed inset-x-2 top-2 z-[60] flex flex-col items-center gap-2 sm:inset-x-auto sm:right-4 sm:top-14 sm:w-[22rem]" aria-live="polite">
      {list.map((t) => {
        const group = t.chat?.kind === 'group'
        const title = group ? `${t.m.authorName || t.m.author} · ${t.chat!.name}` : (t.m.authorName || t.m.author)
        const preview = t.chat ? messagePreview(t.m, t.chat, myName()) : plainPreview(t.m.body) || '📎 dosya'
        // Grupta önizleme "Ayşe: …" diye başlar; ad zaten başlıkta
        const text = group ? preview.replace(/^[^:]+: /, '') : preview
        return (
          <div key={t.key} className="sayfa-gir pointer-events-auto flex w-full max-w-md items-start gap-3 rounded-xl border bg-popover p-3 shadow-lg">
            <button className="flex min-w-0 flex-1 items-start gap-3 text-left cursor-pointer"
              onClick={() => { setList((l) => l.filter((x) => x.key !== t.key)); nav(`/sohbet?sohbet=${t.m.chatId}`) }}>
              <Avatar username={t.m.author} name={t.m.authorName} has={t.chat?.members.find((x) => x.username === t.m.author)?.avatar} size={36} />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="truncate text-sm font-medium">{title}</span>
                <span className="line-clamp-2 text-[13px] text-muted-foreground">{text}</span>
              </span>
            </button>
            <button onClick={() => setList((l) => l.filter((x) => x.key !== t.key))} aria-label="Kapat"
              className="-mr-1 -mt-1 rounded-md p-1 text-muted-foreground hover:bg-accent cursor-pointer"><X size={14} /></button>
          </div>
        )
      })}
    </div>
  )
}
