// Medya: video/ses kütüphanesi, kaldığın yerden devam ve çalma listeleri.
import { api } from './api'
import type { Source } from './gallery'

export type MediaKind = 'video' | 'audio'

export interface Progress { position: number; duration: number; updatedAt: number }

export interface MediaItem {
  id: number
  name: string
  kind: MediaKind
  size: number
  duration?: number | null
  width?: number | null
  height?: number | null
  hasThumb: boolean
  owner: string
  ownerName?: string
  progress?: Progress | null
}

export interface Playlist { id: number; name: string; createdAt?: number; updatedAt?: number; count?: number }
export interface PlaylistDetail { playlist: Playlist; items: MediaItem[] | null }

export function library(kind: MediaKind, q: string, source: Source) {
  const p = new URLSearchParams({ kind, source })
  if (q) p.set('q', q)
  return api.get<MediaItem[] | null>(`/api/media/library?${p}`)
}

export const continueList = () => api.get<MediaItem[] | null>('/api/media/continue')

export const saveProgress = (id: number, position: number, duration: number) =>
  api.put<{ ok: boolean }>(`/api/media/progress/${id}`, { position, duration })

// Sayfa kapanırken de gitmesi için keepalive (api yardımcısı bunu desteklemiyor)
export function saveProgressBeacon(id: number, position: number, duration: number) {
  try {
    fetch(`/api/media/progress/${id}`, {
      method: 'PUT', keepalive: true, credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-Panel': '1' },
      body: JSON.stringify({ position, duration }),
    }).catch(() => {})
  } catch { /* yoksay */ }
}

export const playlistsApi = {
  list: () => api.get<Playlist[] | null>('/api/media/playlists'),
  get: (id: number) => api.get<PlaylistDetail>(`/api/media/playlists/${id}`),
  create: (name: string) => api.post<Playlist>('/api/media/playlists', { name }),
  rename: (id: number, name: string) => api.put<Playlist>(`/api/media/playlists/${id}`, { name }),
  remove: (id: number) => api.del<{ ok: boolean }>(`/api/media/playlists/${id}`),
  setItems: (id: number, fileIds: number[]) => api.put<unknown>(`/api/media/playlists/${id}/items`, { fileIds }),
}

// Kaldığın yerden devam: başta 5 sn'den sonra ve sona 10 sn kala arası
export const resumable = (p?: Progress | null, duration?: number | null) => {
  if (!p) return false
  const d = p.duration || duration || 0
  return p.position > 5 && (!d || p.position < d - 10)
}

export function stripExt(name: string) {
  const i = name.lastIndexOf('.')
  return i > 0 ? name.slice(0, i) : name
}
