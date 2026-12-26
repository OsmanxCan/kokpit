// Sohbet için küçük ortak parçalar: sohbet avatarı ve okunmamış rozeti (menü ve uygulama ekranı da kullanır).
import { Users } from 'lucide-react'
import { isOnline, usePresence, type Chat } from '../../lib/chat'
import { Avatar } from '../people'
import { cn } from '../ui'

export function UnreadBadge({ n, muted, className }: { n: number; muted?: boolean; className?: string }) {
  if (!n) return null
  return (
    <span className={cn('grid h-5 min-w-5 place-items-center rounded-full px-1.5 text-[11px] font-semibold leading-none tabular-nums',
      muted ? 'bg-muted-foreground/25 text-foreground' : 'bg-brand text-black', className)}
      aria-label={`${n} okunmamış mesaj`}>
      {n > 99 ? '99+' : n}
    </span>
  )
}

export function otherMember(c: Chat, me: string) {
  return c.members.find((m) => m.username !== me) ?? c.members[0]
}

export function ChatAvatar({ chat, me, size = 44, showOnline = true }: { chat: Chat; me: string; size?: number; showOnline?: boolean }) {
  const p = usePresence()
  if (chat.kind === 'direct') {
    const o = otherMember(chat, me)
    if (!o) return <Avatar username="?" name={chat.name} size={size} />
    return <Avatar username={o.username} name={o.displayName || chat.name} has={o.avatar} size={size} online={showOnline ? isOnline(o, p) : undefined} />
  }
  // Grup: ilk iki üyenin üst üste avatarı; üye yoksa simge
  const others = chat.members.filter((m) => m.username !== me).slice(0, 2)
  if (others.length < 2) {
    return (
      <span className="grid shrink-0 place-items-center rounded-full bg-muted text-muted-foreground" style={{ width: size, height: size }} aria-hidden>
        <Users size={Math.round(size * 0.45)} />
      </span>
    )
  }
  const s = Math.round(size * 0.64)
  return (
    <span className="relative inline-block shrink-0" style={{ width: size, height: size }} aria-hidden>
      <span className="absolute right-0 top-0 flex">
        <Avatar username={others[1].username} name={others[1].displayName} has={others[1].avatar} size={s} />
      </span>
      <span className="absolute bottom-0 left-0 flex rounded-full bg-background ring-2 ring-background">
        <Avatar username={others[0].username} name={others[0].displayName} has={others[0].avatar} size={s} />
      </span>
    </span>
  )
}
