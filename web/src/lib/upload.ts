// Kişisel dosyalara yükleme: parça parça (resumable) API ile.
// Her boyutta aynı yol kullanılır: 8 MiB'a kadar dosyalar tek parça, büyükler sırayla gönderilen parçalar.
// Ağ hatasında bekleyip tekrar dener; sunucu farklı bir konum bildirirse (409) oradan devam eder.
//
// Kullanım (başka sayfalardan da):
//   import { uploadFile } from '../lib/upload'
//   const f = await uploadFile(file, folderId, { onProgress: (sent, total) => …, signal, autoRename: true })
// Kuyruk ve yüzen ilerleme paneli için: enqueueUploads(files, parentId) + <UploadPanel /> (components/UploadPanel.tsx)
import { useSyncExternalStore } from 'react'
import { ApiError, api, notifyUnauthorized } from './api'
import type { FileItem } from './myfiles'

export type { FileItem } from './myfiles'

export interface UploadOptions {
  onProgress?: (sent: number, total: number) => void
  signal?: AbortSignal
  autoRename?: boolean
  // Sayfa yenilenmeden önce başlamış sunucu oturumu: varsa oradan devam edilir
  resumeId?: string
  // Oturum açılınca çağrılır (kalıcı kayıt için)
  onSession?: (id: string) => void
}

// ---------------------------------------------------------------- yarım kalan yüklemeler
// Oturumlar tarayıcıda saklanır; sayfa yenilenince aynı dosya tekrar seçilip kalan
// kısımdan devam edilir (sunucu yarım yüklemeyi 24 saat tutar).
export interface SavedUpload { sid: string; name: string; size: number; lastModified: number; parentId: number | null; folderName?: string; autoRename: boolean; at: number }
const SAVED_KEY = 'kokpit-yarim-yuklemeler'
const SAVED_TTL = 23 * 3600 * 1000

function readSaved(): SavedUpload[] {
  try {
    const v = JSON.parse(localStorage.getItem(SAVED_KEY) || '[]') as SavedUpload[]
    return Array.isArray(v) ? v.filter((x) => x && typeof x.sid === 'string' && Date.now() - x.at < SAVED_TTL) : []
  } catch { return [] }
}
function writeSaved(v: SavedUpload[]) {
  try { if (v.length) localStorage.setItem(SAVED_KEY, JSON.stringify(v)); else localStorage.removeItem(SAVED_KEY) } catch { /* depolama kapalı */ }
}
const saveUpload = (u: SavedUpload) => writeSaved([...readSaved().filter((x) => x.sid !== u.sid), u])
const forgetUpload = (sid: string) => writeSaved(readSaved().filter((x) => x.sid !== sid))

interface Session { id: string; received: number; chunkSize?: number }

const DEFAULT_CHUNK = 8 * 1024 * 1024
const MAX_TRIES = 8

const sleep = (ms: number, signal?: AbortSignal) => new Promise<void>((res, rej) => {
  if (signal?.aborted) return rej(abortErr())
  const t = window.setTimeout(() => { signal?.removeEventListener('abort', on); res() }, ms)
  const on = () => { window.clearTimeout(t); rej(abortErr()) }
  signal?.addEventListener('abort', on, { once: true })
})

const abortErr = () => new DOMException('Yükleme iptal edildi', 'AbortError')
export const isAbort = (e: unknown) => e instanceof DOMException && e.name === 'AbortError'

// Geçici hatalar: bağlantı koptu, tünel yeniden başlıyor, ara sunucu zaman aşımı
const transient = (e: unknown) => e instanceof NetErr || (e instanceof ApiError && [408, 429, 500, 502, 503, 504].includes(e.status))
class NetErr extends Error {}

const backoff = (n: number) => Math.min(30000, 1000 * 2 ** n) + Math.random() * 400

// Tek parça: XHR ile (fetch yükleme ilerlemesi vermez)
function putChunk(id: string, offset: number, blob: Blob, onProgress: (n: number) => void, signal?: AbortSignal): Promise<number> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(abortErr())
    const xhr = new XMLHttpRequest()
    const onAbort = () => xhr.abort()
    signal?.addEventListener('abort', onAbort, { once: true })
    const done = () => signal?.removeEventListener('abort', onAbort)
    xhr.open('PUT', `/api/myfiles/uploads/${encodeURIComponent(id)}?offset=${offset}`)
    xhr.setRequestHeader('X-Panel', '1')
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.upload.onprogress = (e) => onProgress(e.loaded)
    xhr.onload = () => {
      done()
      let data: any = null
      try { data = JSON.parse(xhr.responseText) } catch { /* HTML hata sayfası olabilir */ }
      if (xhr.status >= 200 && xhr.status < 300 && data && typeof data.received === 'number') return resolve(data.received)
      if (xhr.status === 401) notifyUnauthorized()
      reject(new ApiError(xhr.status, data?.error || `Yükleme başarısız (HTTP ${xhr.status})`, data))
    }
    xhr.onerror = () => { done(); reject(new NetErr('Bağlantı koptu')) }
    xhr.ontimeout = () => { done(); reject(new NetErr('Zaman aşımı')) }
    xhr.onabort = () => { done(); reject(abortErr()) }
    xhr.send(blob)
  })
}

async function fetchReceived(id: string): Promise<number> {
  const s = await api.get<Session & { size: number }>(`/api/myfiles/uploads/${encodeURIComponent(id)}`)
  return s.received
}

/**
 * Bir dosyayı kişisel dosyalara yükler ve oluşan kaydı döndürür.
 * parentId null ise kullanıcının kök klasörüne. İptal için signal; iptal edilince sunucudaki yarım yükleme silinir.
 * Ad çakışmasında autoRename yoksa 409 ApiError ("Bu adda bir öğe zaten var") fırlatır.
 */
export async function uploadFile(file: File, parentId: number | null, opts: UploadOptions = {}): Promise<FileItem> {
  const { onProgress, signal, autoRename, resumeId } = opts
  const total = file.size
  if (signal?.aborted) throw abortErr()
  let s: Session | null = null
  if (resumeId) {
    try {
      const cur = await api.get<Session & { size: number }>(`/api/myfiles/uploads/${encodeURIComponent(resumeId)}`)
      if (cur.size === total) s = { ...cur, id: resumeId }
    } catch (e) { if (!(e instanceof ApiError && e.status === 404)) throw e } // süresi dolduysa baştan
  }
  if (!s) s = await api.send<Session>('POST', '/api/myfiles/uploads', { parentId, name: file.name, size: total, autoRename: !!autoRename }, signal)
  const id = s.id
  opts.onSession?.(id)
  const chunk = Math.min(s.chunkSize || DEFAULT_CHUNK, DEFAULT_CHUNK)
  let received = s.received || 0
  onProgress?.(received, total)

  try {
    let tries = 0
    while (received < total) {
      if (signal?.aborted) throw abortErr()
      const end = Math.min(received + chunk, total)
      try {
        const base = received
        const r = await putChunk(id, base, file.slice(base, end), (n) => onProgress?.(Math.min(total, base + n), total), signal)
        received = r
        tries = 0
        onProgress?.(received, total)
      } catch (e) {
        if (isAbort(e)) throw e
        if (e instanceof ApiError && e.status === 409) {
          // Sunucu başka bir konumda: oradan devam et
          const cur = typeof e.data?.received === 'number' ? e.data.received : await fetchReceived(id)
          if (++tries > MAX_TRIES) throw e
          received = cur
          onProgress?.(received, total)
          continue
        }
        if (!transient(e) || ++tries > MAX_TRIES) throw e
        await sleep(backoff(tries - 1), signal)
        // Kopan parçanın ne kadarı yazıldı? Sorgulanamazsa bir sonraki denemede tekrar bakılır.
        try { received = await fetchReceived(id); onProgress?.(received, total) } catch (e2) { if (!transient(e2)) throw e2 }
      }
    }

    // Tamamla: geçici hatada birkaç kez dene
    for (let n = 0; ; n++) {
      try {
        return await api.send<FileItem>('POST', `/api/myfiles/uploads/${encodeURIComponent(id)}/complete`, {}, signal)
      } catch (e) {
        if (isAbort(e) || !(transient(e) || (e instanceof TypeError)) || n >= 4) throw e
        await sleep(backoff(n), signal)
      }
    }
  } catch (e) {
    // İptal veya kalıcı hata: sunucudaki yarım yüklemeyi bırakma (sessizce sil)
    api.del(`/api/myfiles/uploads/${encodeURIComponent(id)}`).catch(() => {})
    if (e instanceof NetErr || e instanceof TypeError) throw new ApiError(0, 'Sunucuya ulaşılamadı. Bağlantını kontrol edip tekrar dene.')
    throw e
  }
}

// ---------------------------------------------------------------- kuyruk

export type UploadStatus = 'queued' | 'uploading' | 'done' | 'error' | 'conflict' | 'canceled' | 'paused'

export interface UploadEntry {
  id: string
  file: File | null // 'paused': sayfa yenilendi, dosyanın tekrar seçilmesi bekleniyor
  sid?: string      // sunucudaki yükleme oturumu
  lastModified?: number
  name: string
  size: number
  sent: number
  parentId: number | null
  folderName?: string
  status: UploadStatus
  error?: string
  result?: FileItem
  autoRename: boolean
  startedAt?: number
  quota?: boolean // kota doldu (413)
}

type Listener = () => void
const CONCURRENCY = 2

let entries: UploadEntry[] = []
const listeners = new Set<Listener>()
const doneListeners = new Set<(f: FileItem, e: UploadEntry) => void>()
const controllers = new Map<string, AbortController>()
let seq = 0

function emit() {
  entries = [...entries]
  listeners.forEach((l) => l())
}

function patch(id: string, p: Partial<UploadEntry>) {
  const i = entries.findIndex((e) => e.id === id)
  if (i < 0) return
  entries[i] = { ...entries[i], ...p }
  emit()
}

// İlerleme olayları çok sık gelir: en fazla ~8 kez/sn yayınla
let progTimer = 0
function patchProgress(id: string, sent: number) {
  const i = entries.findIndex((e) => e.id === id)
  if (i < 0) return
  entries[i] = { ...entries[i], sent }
  if (!progTimer) progTimer = window.setTimeout(() => { progTimer = 0; emit() }, 120)
}

function pump() {
  const running = entries.filter((e) => e.status === 'uploading').length
  let free = CONCURRENCY - running
  for (const e of entries) {
    if (free <= 0) break
    if (e.status !== 'queued') continue
    free--
    run(e)
  }
}

async function run(e: UploadEntry) {
  if (!e.file) return
  const file = e.file
  const ctl = new AbortController()
  controllers.set(e.id, ctl)
  patch(e.id, { status: 'uploading', sent: 0, error: undefined, startedAt: Date.now() })
  let sid = e.sid
  try {
    const f = await uploadFile(file, e.parentId, {
      autoRename: e.autoRename, signal: ctl.signal, resumeId: e.sid, onProgress: (s) => patchProgress(e.id, s),
      onSession: (id) => {
        sid = id
        patch(e.id, { sid: id })
        saveUpload({ sid: id, name: file.name, size: file.size, lastModified: file.lastModified, parentId: e.parentId, folderName: e.folderName, autoRename: e.autoRename, at: Date.now() })
      },
    })
    if (sid) forgetUpload(sid)
    patch(e.id, { status: 'done', sent: e.size, result: f })
    const cur = entries.find((x) => x.id === e.id)
    doneListeners.forEach((l) => l(f, cur ?? e))
  } catch (err) {
    if (sid) forgetUpload(sid) // iptal ve kalıcı hatada sunucudaki yarım yükleme zaten silinir
    if (isAbort(err)) patch(e.id, { status: 'canceled', sid: undefined })
    else if (err instanceof ApiError && err.status === 409) patch(e.id, { status: 'conflict', error: err.message })
    else if (err instanceof ApiError && err.status === 413) patch(e.id, { status: 'error', error: `${err.message || 'Depolama kotası doldu'}. Yer açmak için dosya silip çöp kutusunu boşaltabilirsin.`, quota: true })
    else patch(e.id, { status: 'error', error: (err as Error).message })
  } finally {
    controllers.delete(e.id)
    pump()
  }
}

/** Dosyaları kuyruğa ekler; aynı anda en fazla iki dosya yüklenir. */
export function enqueueUploads(files: Iterable<File>, parentId: number | null, o: { autoRename?: boolean; folderName?: string } = {}) {
  const add: UploadEntry[] = []
  for (const file of files) {
    add.push({ id: `u${++seq}`, file, name: file.name, size: file.size, sent: 0, parentId, folderName: o.folderName, status: 'queued', autoRename: !!o.autoRename })
  }
  if (!add.length) return []
  entries = [...entries, ...add]
  emit()
  pump()
  return add.map((a) => a.id)
}

export function cancelUpload(id: string) {
  const c = controllers.get(id)
  if (c) return c.abort()
  const e = entries.find((x) => x.id === id)
  if (e?.status === 'paused' && e.sid) {
    forgetUpload(e.sid)
    api.del(`/api/myfiles/uploads/${encodeURIComponent(e.sid)}`).catch(() => {})
  }
  patch(id, { status: 'canceled' })
}

/**
 * Yarım kalan yüklemeyi seçilen dosyayla sürdürür. Dosya adı ve boyutu aynı olmalı;
 * değilse hata mesajı döner.
 */
export function resumeUpload(id: string, file: File): string | null {
  const e = entries.find((x) => x.id === id)
  if (!e || e.status !== 'paused') return null
  if (file.name !== e.name || file.size !== e.size) return `Bu dosya yarım kalanla aynı değil (${e.name}, ${e.size} bayt bekleniyordu)`
  if (e.lastModified && file.lastModified !== e.lastModified) {
    // değişmiş olabilir: baştan yükle
    if (e.sid) { forgetUpload(e.sid); api.del(`/api/myfiles/uploads/${encodeURIComponent(e.sid)}`).catch(() => {}) }
    patch(id, { file, sid: undefined, status: 'queued', sent: 0 })
  } else {
    patch(id, { file, status: 'queued' })
  }
  pump()
  return null
}

export function retryUpload(id: string, o: { autoRename?: boolean } = {}) {
  const e = entries.find((x) => x.id === id)
  if (!e || !e.file || e.status === 'uploading' || e.status === 'queued' || e.status === 'paused') return
  patch(id, { status: 'queued', sent: 0, error: undefined, quota: undefined, autoRename: o.autoRename ?? e.autoRename })
  pump()
}

export function cancelAllUploads() {
  for (const e of entries) if (e.status === 'queued' || e.status === 'uploading') cancelUpload(e.id)
}

/** Biten / iptal edilen kayıtları listeden kaldırır (hatalı ve çakışanlar kalır, tekrar denenebilir). */
export function clearFinishedUploads(all = false) {
  entries = entries.filter((e) => e.status === 'queued' || e.status === 'uploading' || e.status === 'paused' || (!all && (e.status === 'error' || e.status === 'conflict')))
  emit()
}

/** Her başarılı yüklemeden sonra çağrılır (ör. açık klasörü yenilemek için). Aboneliği kaldıran fonksiyon döner. */
export function onUploaded(fn: (f: FileItem, e: UploadEntry) => void) {
  doneListeners.add(fn)
  return () => { doneListeners.delete(fn) }
}

const subscribe = (l: Listener) => { listeners.add(l); return () => { listeners.delete(l) } }
const snapshot = () => entries

export const uploadsActive = () => entries.some((e) => e.status === 'queued' || e.status === 'uploading')

/** Yükleme kuyruğu (salt okunur liste + işlemler). */
export function useUploads() {
  const list = useSyncExternalStore(subscribe, snapshot, snapshot)
  return { list, enqueue: enqueueUploads, cancel: cancelUpload, retry: retryUpload, resume: resumeUpload, cancelAll: cancelAllUploads, clear: clearFinishedUploads }
}

// Sayfa açılırken: önceki oturumdan yarım kalan yüklemeler panelde "devam et" ile görünür
if (typeof window !== 'undefined') {
  const saved = readSaved()
  writeSaved(saved) // süresi dolanları at
  if (saved.length) {
    entries = saved.map((u) => ({
      id: `u${++seq}`, file: null, sid: u.sid, lastModified: u.lastModified, name: u.name, size: u.size, sent: 0,
      parentId: u.parentId, folderName: u.folderName, status: 'paused' as const, autoRename: u.autoRename,
    }))
  }
}

// Yükleme sürerken sekme kapanırsa uyar
if (typeof window !== 'undefined') {
  window.addEventListener('beforeunload', (ev) => {
    if (uploadsActive()) { ev.preventDefault(); ev.returnValue = '' }
  })
}
