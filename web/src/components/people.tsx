// Kişilerle ilgili küçük parçalar: profil fotoğrafı (yoksa baş harfler) ve çevrimiçi durumu.
import { useState } from 'react'
import { ago } from '../lib/format'
import { useAvatarVer } from '../lib/me'
import { cn } from './ui'

export function initials(name: string, fallback = '?') {
  const parts = (name || '').trim().split(/\s+/).filter(Boolean)
  if (parts.length === 0) return fallback
  const s = parts.length === 1 ? parts[0].slice(0, 2) : parts[0][0] + parts[parts.length - 1][0]
  return s.toLocaleUpperCase('tr-TR')
}

// Kullanıcı adından sabit bir renk tonu: aynı kişi her yerde aynı renkte görünür
function hue(s: string) {
  let h = 0
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0
  return h % 360
}

export function avatarUrl(username: string, ver: number) {
  return `/api/avatars/${encodeURIComponent(username)}?v=${ver}`
}

export function Avatar({ username, name, has, size = 36, online, className, src }: {
  username: string; name?: string; has?: boolean; size?: number; online?: boolean; className?: string
  src?: string // önizleme için (ör. yüklenmeden önce seçilen dosya)
}) {
  const avatarVer = useAvatarVer()
  // Yüklenemeyen adres hatırlanır; fotoğraf değişince (yeni sürüm adresi) tekrar denenir
  const [broken, setBroken] = useState('')
  const h = hue(username)
  const remote = has ? avatarUrl(username, avatarVer) : ''
  const url = src ?? (remote && remote !== broken ? remote : '')
  const dot = Math.max(8, Math.round(size / 4.5))
  return (
    <span className={cn('relative inline-flex shrink-0', className)} style={{ width: size, height: size }}>
      {url ? (
        <img src={url} alt="" onError={() => { if (!src) setBroken(url) }} className="size-full rounded-full object-cover bg-muted" />
      ) : (
        <span aria-hidden className="grid size-full place-items-center rounded-full font-semibold select-none"
          style={{ fontSize: Math.max(10, size * 0.36), background: `oklch(0.72 0.12 ${h} / 0.2)`, color: `oklch(0.6 0.14 ${h})` }}>
          {initials(name || username)}
        </span>
      )}
      {online !== undefined && (
        <span aria-hidden className={cn('absolute bottom-0 right-0 rounded-full ring-2 ring-background', online ? 'bg-success' : 'bg-muted-foreground/40')}
          style={{ width: dot, height: dot }} />
      )}
    </span>
  )
}

export function presence(online: boolean, lastSeen: number) {
  if (online) return 'Çevrimiçi'
  if (!lastSeen) return 'Henüz giriş yapmadı'
  return `Son görülme ${ago(lastSeen)}`
}
