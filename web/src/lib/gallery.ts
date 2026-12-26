// Galeri: tipler ve API yardımcıları (zaman çizelgesi, albümler, ayarlar).
// İçerik ve küçük resimler Dosyalarım API'sinden gelir (/api/myfiles/{id}/content, /thumb).
import { api, ApiError } from './api'
import { filesUrl, type FileItem } from './myfiles'

export type Source = 'mine' | 'shared' | 'all'

export interface GalleryItem {
  id: number
  takenAt: number
  width?: number | null
  height?: number | null
  kind: 'image' | 'video'
  hasThumb: boolean
  owner: string
  ownerName?: string
  // Sadece sahibine ve "konumu göster" açıksa gelir
  location?: { lat: number; lon: number } | null
  // Sözleşmede zorunlu değil; gelirse video süresi ve ad gösterilir
  duration?: number | null
  name?: string
  size?: number
}

export interface AlbumShare { username: string; displayName?: string }

export interface Album {
  id: number
  name: string
  owner: string
  ownerName?: string
  count: number
  coverId?: number | null
  shared: boolean
  sharedWith: number
  // Sözleşmede biçimi belirtilmedi: dizi (kullanıcı adı ya da {username}) gelirse paylaşım penceresi onu kullanır
  shares?: (string | AlbumShare)[] | null
  usernames?: string[] | null
}

export interface AlbumDetail { album: Album; items: GalleryItem[] | null }

// Dosyalarım API'sindeki dosya kaydı
export type MyFile = FileItem

export const contentUrl = (id: number) => filesUrl.content(id)
export const downloadUrl = (id: number) => filesUrl.content(id, true)
export const thumbUrl = (id: number) => filesUrl.thumb(id)
export const filesLink = (id: number) => `/dosyalarim?dosya=${id}`

export const is503 = (e: unknown) => e instanceof ApiError && e.status === 503

export function timeline(source: Source, before?: number, limit = 120) {
  const p = new URLSearchParams({ source, limit: String(limit) })
  if (before !== undefined) p.set('before', String(before))
  return api.get<{ items: GalleryItem[] | null; next?: number | null }>(`/api/gallery/timeline?${p}`)
}

export const albumsApi = {
  list: () => api.get<Album[] | null>('/api/gallery/albums'),
  get: (id: number) => api.get<AlbumDetail>(`/api/gallery/albums/${id}`),
  create: (name: string) => api.post<Album>('/api/gallery/albums', { name }),
  update: (id: number, body: { name?: string; coverId?: number }) => api.put<Album>(`/api/gallery/albums/${id}`, body),
  remove: (id: number) => api.del<{ ok: boolean }>(`/api/gallery/albums/${id}`),
  addItems: (id: number, fileIds: number[]) => api.post<unknown>(`/api/gallery/albums/${id}/items`, { fileIds }),
  removeItem: (id: number, fileId: number) => api.del<unknown>(`/api/gallery/albums/${id}/items/${fileId}`),
  share: (id: number, usernames: string[]) => api.put<unknown>(`/api/gallery/albums/${id}/shares`, { usernames }),
}

export const gallerySettings = {
  get: () => api.get<{ showLocation: boolean }>('/api/gallery/settings'),
  put: (showLocation: boolean) => api.put<{ showLocation: boolean }>('/api/gallery/settings', { showLocation }),
}

export function albumShareList(a: Album): AlbumShare[] {
  const raw = a.shares ?? a.usernames ?? []
  return raw.map((s) => typeof s === 'string' ? { username: s } : s).filter((s) => !!s?.username)
}

// "Aralık 2026"
export function monthLabel(unix: number) {
  const s = new Date(unix * 1000).toLocaleDateString('tr-TR', { month: 'long', year: 'numeric' })
  return s.charAt(0).toLocaleUpperCase('tr-TR') + s.slice(1)
}
export const monthKey = (unix: number) => { const d = new Date(unix * 1000); return d.getFullYear() * 100 + d.getMonth() }

export function groupByMonth<T extends { takenAt: number }>(items: T[]) {
  const out: { key: number; label: string; items: T[] }[] = []
  for (const it of items) {
    const k = monthKey(it.takenAt)
    const last = out[out.length - 1]
    if (last && last.key === k) last.items.push(it)
    else out.push({ key: k, label: monthLabel(it.takenAt), items: [it] })
  }
  return out
}

export function longDate(unix: number) {
  if (!unix) return '—'
  return new Date(unix * 1000).toLocaleString('tr-TR', { day: 'numeric', month: 'long', year: 'numeric', weekday: 'long', hour: '2-digit', minute: '2-digit' })
}

// 75 → "1:15", 3725 → "1:02:05"
export function clock(sec: number | null | undefined) {
  if (!sec || !isFinite(sec) || sec < 0) sec = 0
  const s = Math.floor(sec)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const ss = String(s % 60).padStart(2, '0')
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`
}

export const PHOTOS_FOLDER = 'Fotoğraflar'

// Dosyalarım kökünde "Fotoğraflar" klasörünü bulur, yoksa oluşturur.
export async function ensurePhotosFolder(username: string): Promise<number> {
  const find = async () => {
    const r = await api.get<{ items: MyFile[] | null }>('/api/myfiles?parent=root')
    return (r.items ?? []).find((f) => f.isDir && f.name === PHOTOS_FOLDER && !f.shared && (!f.owner || f.owner === username))
  }
  const found = await find()
  if (found) return found.id
  try {
    const f = await api.post<MyFile>('/api/myfiles/folders', { parentId: null, name: PHOTOS_FOLDER })
    return f.id
  } catch (e) {
    // Aynı anda başka bir sekme oluşturmuş olabilir
    if (e instanceof ApiError && e.status === 409) {
      const again = await find()
      if (again) return again.id
    }
    throw e
  }
}
