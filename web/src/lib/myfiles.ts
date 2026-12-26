// Kişisel dosyalar (Dosyalarım, Kod): API tipleri ve küçük yardımcılar.
import { api, ApiError } from './api'

export type FileKind = 'image' | 'video' | 'audio' | 'text' | 'other'

export interface FileItem {
  id: number
  parentId: number | null
  name: string
  isDir: boolean
  size: number
  mime: string
  kind: FileKind
  version: number
  owner: string
  ownerName: string
  createdAt: number
  updatedAt: number
  shared: boolean // benimle paylaşılmış (doğrudan veya üst klasör üzerinden)
  canEdit: boolean
  sharedWith?: number // sadece sahibine gelir
  takenAt?: number
  width?: number
  height?: number
  duration?: number
  hasThumb: boolean
  deletedAt?: number
}

export interface FileShare { username: string; displayName: string; canEdit: boolean }
export interface FileDetail extends FileItem { shares?: FileShare[] }

export type FilesView = 'files' | 'shared' | 'trash' | 'recent'

export interface FileListResp {
  folder: FileItem | null
  path: { id: number; name: string }[]
  items: FileItem[] | null
  usage: { used: number; quota: number }
}

export const filesUrl = {
  content: (id: number, download?: boolean) => `/api/myfiles/${id}/content${download ? '?download=1' : ''}`,
  thumb: (id: number, v?: number) => `/api/myfiles/${id}/thumb${v ? `?v=${v}` : ''}`,
  zip: (id: number) => `/api/myfiles/${id}/zip`,
}

export function listFiles(o: { parent?: number | null; view?: FilesView; q?: string; kind?: string }) {
  const p = new URLSearchParams()
  p.set('parent', o.parent == null ? 'root' : String(o.parent))
  if (o.view && o.view !== 'files') p.set('view', o.view)
  if (o.q) p.set('q', o.q)
  if (o.kind) p.set('kind', o.kind)
  return api.get<FileListResp>(`/api/myfiles?${p}`)
}

export const isConflict = (e: unknown) => e instanceof ApiError && e.status === 409
export const isQuota = (e: unknown) => e instanceof ApiError && e.status === 413
export const isForbiddenErr = (e: unknown) => e instanceof ApiError && e.status === 403
export const QUOTA_HINT = 'Yer açmak için gereksiz dosyaları silip çöp kutusunu boşaltabilirsin.'
export const isNotReady = (e: unknown) => e instanceof ApiError && e.status === 503

export const ext = (n: string) => {
  const i = n.lastIndexOf('.')
  return i > 0 ? n.slice(i + 1).toLowerCase() : ''
}

const TEXT_EXT = new Set([
  'txt', 'md', 'markdown', 'log', 'csv', 'tsv', 'json', 'jsonc', 'yml', 'yaml', 'toml', 'ini', 'conf', 'cfg', 'env', 'xml', 'svg',
  'html', 'htm', 'css', 'scss', 'sass', 'less', 'js', 'mjs', 'cjs', 'jsx', 'ts', 'tsx', 'vue', 'svelte', 'go', 'rs', 'py', 'rb', 'php',
  'java', 'kt', 'kts', 'swift', 'c', 'h', 'cc', 'cpp', 'hpp', 'cs', 'sh', 'bash', 'zsh', 'fish', 'ps1', 'sql', 'lua', 'pl', 'r', 'dart',
  'scala', 'clj', 'ex', 'exs', 'erl', 'hs', 'elm', 'gradle', 'properties', 'service', 'dockerfile', 'makefile', 'gitignore', 'editorconfig', 'lock',
])
const TEXT_NAMES = new Set(['dockerfile', 'makefile', 'readme', 'license', '.gitignore', '.env', '.editorconfig', '.htaccess', 'caddyfile'])

// Kod'da açılabilir mi? Sunucu "text" türü verdiyse veya uzantısı bilinen bir metin dosyasıysa.
export function isTextFile(f: Pick<FileItem, 'name' | 'kind' | 'mime' | 'isDir'>) {
  if (f.isDir) return false
  if (f.kind === 'text') return true
  if (f.mime.startsWith('text/') || f.mime === 'application/json') return true
  return TEXT_EXT.has(ext(f.name)) || TEXT_NAMES.has(f.name.toLowerCase())
}

export const isPdf = (f: Pick<FileItem, 'name' | 'mime'>) => f.mime === 'application/pdf' || ext(f.name) === 'pdf'

// Tarayıcıda indirme başlatır (oturum çerezi aynı kökene gider)
export function downloadUrl(url: string, name?: string) {
  const a = document.createElement('a')
  a.href = url
  if (name) a.download = name
  a.rel = 'noopener'
  document.body.appendChild(a)
  a.click()
  a.remove()
}

export function downloadItem(f: FileItem) {
  downloadUrl(f.isDir ? filesUrl.zip(f.id) : filesUrl.content(f.id, true), f.isDir ? `${f.name}.zip` : f.name)
}

export function mediaDuration(sec?: number) {
  if (!sec || sec < 0) return ''
  const s = Math.round(sec)
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60
  return h ? `${h}:${String(m).padStart(2, '0')}:${String(r).padStart(2, '0')}` : `${m}:${String(r).padStart(2, '0')}`
}
