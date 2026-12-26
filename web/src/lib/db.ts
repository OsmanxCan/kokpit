// Veritabanı uygulamasının API tipleri ve yardımcıları (sözleşme: 0.6 Database API).
import { ApiError, api, notifyUnauthorized } from './api'
import { inApp, saveInApp } from './app'

export type Engine = 'mysql' | 'mariadb' | 'postgres'
export type TlsMode = 'off' | 'prefer' | 'require' | 'verify'

export interface Conn {
  id: string; name: string; engine: Engine; host: string; port: number; user: string; database: string
  tls: TlsMode; readOnly: boolean; passwordSet: boolean; createdAt: number | string; updatedAt: number | string
  // Sadece arayüzde: kullanıcının rolü bu uygulamada "görüntüle" seviyesinde (veri değiştiremez).
  // Bu durumda readOnly de true yapılır ki yazma düğmeleri tek bir yerden kapansın; API ayrıca kontrol eder.
  roleLimited?: boolean
}
export interface ConnBody {
  name: string; engine: Engine; host: string; port: number; user: string; password: string; database: string; tls: TlsMode; readOnly: boolean
}
export interface ConnTest {
  ok: boolean; version: string; latencyMs: number; currentUser: string; privileges: string[] | null; canWrite: boolean
  error?: string; hint?: string
}

export interface DbInfo { name: string; sizeBytes?: number; system?: boolean }
export interface TableInfo { name: string; schema?: string; type: 'table' | 'view'; rows?: number; sizeBytes?: number }

export interface ColumnInfo {
  name: string; type: string; nullable: boolean; default?: string | null; primary: boolean; autoIncrement: boolean; comment?: string
}
export interface IndexInfo { name: string; columns: string[]; unique: boolean; primary: boolean }
export interface ForeignKey {
  name: string; columns: string[]; refSchema?: string; refTable: string; refColumns: string[]; onDelete?: string; onUpdate?: string
}
export interface Structure { columns: ColumnInfo[]; indexes: IndexInfo[] | null; foreignKeys: ForeignKey[] | null; primaryKey: string[] | null; ddl?: string }

export interface BinValue { $bin: string; size: number }
export type Cell = string | null | BinValue
export interface ColMeta { name: string; type: string }

export type FilterOp = '=' | '!=' | '<' | '>' | '<=' | '>=' | 'like' | 'null' | 'notnull'
export interface Filter { column: string; op: FilterOp; value?: string }
export interface Sort { column: string; desc: boolean }
export interface RowsReq { db: string; schema?: string; table: string; page: number; pageSize: number; sort?: Sort; filters?: Filter[] }
export interface RowsRes { columns: ColMeta[]; rows: Cell[][]; total: number; totalEstimated: boolean; primaryKey: string[] | null }
export interface RowWrite {
  db: string; schema?: string; table: string; action: 'insert' | 'update' | 'delete'
  key?: Record<string, Cell>; values?: Record<string, string | null>
}

export interface QueryResult { statement: string; columns?: ColMeta[]; rows?: Cell[][]; affected?: number; durationMs: number; truncated: boolean }
export interface QueryRes { results?: QueryResult[]; needsConfirm?: { reasons: string[] } }
export interface QueryError { error: string; position?: number; statement?: string; results?: QueryResult[] }
export interface HistoryItem { sql: string; db: string; at: number | string; durationMs: number; ok: boolean; error?: string }
export interface SavedQuery { id: string; name: string; sql: string; db?: string; createdAt: number | string }
export interface DbTools { mysqldump: boolean; mysql: boolean; pg_dump: boolean; psql: boolean }
export interface ImportRes { ok: boolean; output: string }

export const engineLabel: Record<Engine, string> = { mysql: 'MySQL', mariadb: 'MariaDB', postgres: 'PostgreSQL' }
export const defaultPort = (e: Engine) => (e === 'postgres' ? 5432 : 3306)
export const isPg = (e: Engine) => e === 'postgres'

export const q = (o: Record<string, string | undefined | null>) => {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(o)) if (v != null && v !== '') p.set(k, v)
  return p.toString()
}

export const isBin = (v: Cell): v is BinValue => typeof v === 'object' && v !== null && '$bin' in v

// Sunucu zamanı saniye, milisaniye ya da ISO metin olarak gelebilir.
export function toDate(v: number | string | undefined | null): Date | null {
  if (v == null || v === '' || v === 0) return null
  if (typeof v === 'number') return new Date(v < 1e12 ? v * 1000 : v)
  const n = Number(v)
  if (!Number.isNaN(n)) return toDate(n)
  const d = new Date(v)
  return Number.isNaN(d.getTime()) ? null : d
}
export function when(v: number | string | undefined | null) {
  const d = toDate(v)
  return d ? d.toLocaleString('tr-TR', { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' }) : '—'
}

export const num = (n: number) => n.toLocaleString('tr-TR')
export function shortNum(n: number) {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1).replace('.', ',')} mr`
  if (n >= 1e6) return `${(n / 1e6).toFixed(1).replace('.', ',')} mn`
  if (n >= 1e4) return `${(n / 1e3).toFixed(1).replace('.', ',')} bin`
  return num(n)
}

export const isAbort = (e: unknown) => (e as Error)?.name === 'AbortError'

// Dosya indirme: POST isteğinin yanıtını blob olarak alıp kaydettirir.
export async function downloadPost(url: string, body: unknown, fallbackName: string, signal?: AbortSignal) {
  const res = await fetch(url, {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-Panel': '1' },
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    if (res.status === 401) notifyUnauthorized()
    const data = await res.json().catch(() => null)
    throw new ApiError(res.status, data?.error || `İndirme başarısız (HTTP ${res.status})`, data)
  }
  const blob = await res.blob()
  saveBlob(blob, fileName(res.headers.get('Content-Disposition')) || fallbackName)
}

function fileName(cd: string | null) {
  if (!cd) return ''
  const star = /filename\*=(?:UTF-8'')?([^;]+)/i.exec(cd)
  if (star) { try { return decodeURIComponent(star[1].trim().replace(/^"|"$/g, '')) } catch { /* yoksay */ } }
  const m = /filename="?([^";]+)"?/i.exec(cd)
  return m ? m[1] : ''
}

export function saveBlob(blob: Blob, name: string) {
  if (inApp) { saveInApp(blob, name); return }
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = name
  document.body.appendChild(a)
  a.click()
  a.remove()
  window.setTimeout(() => URL.revokeObjectURL(a.href), 30000)
}

// Dosya yükleme (ilerleme bilgisiyle). İptal için dönen nesnenin abort()'u çağrılır.
export function uploadFile<T>(url: string, file: File, onProgress: (sent: number, total: number) => void) {
  const xhr = new XMLHttpRequest()
  const done = new Promise<T>((resolve, reject) => {
    xhr.open('POST', url)
    xhr.withCredentials = true
    xhr.setRequestHeader('X-Panel', '1')
    xhr.upload.onprogress = (e) => onProgress(e.loaded, e.lengthComputable ? e.total : file.size)
    xhr.onload = () => {
      let data: unknown = null
      try { data = JSON.parse(xhr.responseText) } catch { /* yoksay */ }
      if (xhr.status >= 200 && xhr.status < 300 && data) return resolve(data as T)
      if (xhr.status === 401) notifyUnauthorized()
      const d = data as { error?: string } | null
      reject(new ApiError(xhr.status, d?.error || `Yükleme başarısız (HTTP ${xhr.status})`, data))
    }
    xhr.onerror = () => reject(new ApiError(0, 'Bağlantı koptu, yükleme tamamlanamadı.'))
    xhr.onabort = () => reject(Object.assign(new Error('İptal edildi'), { name: 'AbortError' }))
    const fd = new FormData()
    fd.append('file', file)
    xhr.send(fd)
  })
  return { done, abort: () => xhr.abort() }
}

export const dbApi = {
  base: (id: string) => `/api/db/${encodeURIComponent(id)}`,
  databases: (id: string, s?: AbortSignal) => api.send<DbInfo[]>('GET', `${dbApi.base(id)}/databases`, undefined, s),
  schemas: (id: string, db: string, s?: AbortSignal) => api.send<string[]>('GET', `${dbApi.base(id)}/schemas?${q({ db })}`, undefined, s),
  tables: (id: string, db: string, schema?: string, s?: AbortSignal) =>
    api.send<TableInfo[]>('GET', `${dbApi.base(id)}/tables?${q({ db, schema })}`, undefined, s),
  structure: (id: string, db: string, schema: string | undefined, table: string, s?: AbortSignal) =>
    api.send<Structure>('GET', `${dbApi.base(id)}/structure?${q({ db, schema, table })}`, undefined, s),
  rows: (id: string, body: RowsReq, s?: AbortSignal) => api.send<RowsRes>('POST', `${dbApi.base(id)}/rows`, body, s),
  row: (id: string, body: RowWrite) => api.post<{ ok: boolean; affected: number }>(`${dbApi.base(id)}/row`, body),
  query: (id: string, body: { db: string; schema?: string; sql: string; confirm?: boolean; maxRows?: number }, s?: AbortSignal) =>
    api.send<QueryRes>('POST', `${dbApi.base(id)}/query`, body, s),
  history: (id: string) => api.get<HistoryItem[]>(`${dbApi.base(id)}/history`),
  saved: (id: string) => api.get<SavedQuery[]>(`${dbApi.base(id)}/saved`),
  save: (id: string, body: { name: string; sql: string; db?: string }) => api.post<SavedQuery>(`${dbApi.base(id)}/saved`, body),
  unsave: (id: string, sid: string) => api.del<{ ok: boolean }>(`${dbApi.base(id)}/saved/${encodeURIComponent(sid)}`),
  dumpUrl: (id: string, db: string, table?: string) => `${dbApi.base(id)}/dump?${q({ db, table })}`,
}

// SQL dökümü için gereken komut satırı aracı
export function dumpTool(e: Engine, t: DbTools | null | undefined) {
  const pg = isPg(e)
  return {
    dump: pg ? 'pg_dump' : 'mysqldump',
    client: pg ? 'psql' : 'mysql',
    canDump: t ? (pg ? t.pg_dump : t.mysqldump) : true,
    canImport: t ? (pg ? t.psql : t.mysql) : true,
    install: pg ? 'sudo apt install postgresql-client' : 'sudo apt install mariadb-client',
  }
}
