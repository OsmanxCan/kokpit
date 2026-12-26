// API yardımcıları. Değiştiren isteklerde X-Panel başlığı CSRF koruması için zorunlu.

export class ApiError extends Error {
  status: number
  // Hata yanıtının tamamı (ör. SQL hatasında konum ve kısmi sonuçlar)
  data?: any
  constructor(status: number, msg: string, data?: any) {
    super(msg)
    this.status = status
    this.data = data
  }
}

let onUnauthorized: () => void = () => {}
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

async function req<T>(method: string, url: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const res = await fetch(url, {
    method,
    signal,
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-Panel': '1' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  // Cloudflare veya ara bir sunucu kendi HTML hata sayfasını döndürebilir (ör. tünel yeniden başlarken 502)
  const data = await res.json().catch(() => null)
  if (!res.ok) {
    // Sadece 401 oturumu kapatır. 403 "yetkin yok" demektir; kullanıcı girişte kalır, sayfa hatayı gösterir.
    if (res.status === 401 && !url.endsWith('/login') && !url.startsWith('/api/invite/')) onUnauthorized()
    throw new ApiError(res.status, data?.error || (data ? `HTTP ${res.status}` : `Panele ulaşılamadı (HTTP ${res.status}). Bağlantı birkaç saniyeliğine kopmuş olabilir, sayfayı yenileyip tekrar dene.`), data)
  }
  if (data === null) throw new ApiError(res.status, 'Sunucudan beklenmeyen bir yanıt geldi. Sayfayı yenileyip tekrar dene.')
  return data as T
}

export const api = {
  get: <T>(url: string) => req<T>('GET', url),
  post: <T>(url: string, body?: unknown) => req<T>('POST', url, body ?? {}),
  put: <T>(url: string, body?: unknown) => req<T>('PUT', url, body ?? {}),
  del: <T>(url: string, body?: unknown) => req<T>('DELETE', url, body ?? {}),
  // İptal edilebilir istek (uzun süren sorgular için)
  send: <T>(method: string, url: string, body?: unknown, signal?: AbortSignal) => req<T>(method, url, method === 'GET' ? undefined : body ?? {}, signal),
}

export const notifyUnauthorized = () => onUnauthorized()

// Dosya yükleme (multipart). Content-Type'ı tarayıcı sınır (boundary) ile birlikte kendisi koyar.
export async function upload<T>(url: string, form: FormData): Promise<T> {
  const res = await fetch(url, { method: 'POST', credentials: 'same-origin', headers: { 'X-Panel': '1' }, body: form })
  const data = await res.json().catch(() => null)
  if (!res.ok) {
    if (res.status === 401) onUnauthorized()
    throw new ApiError(res.status, data?.error || `Yükleme başarısız (HTTP ${res.status})`, data)
  }
  return (data ?? {}) as T
}

export const isForbidden = (e: unknown) => e instanceof ApiError && e.status === 403

// ---- tipler ----

export interface Disk { mount: string; device: string; fstype: string; total: number; used: number; percent: number }
export interface Proc { pid: number; name: string; user: string; cpu: number; mem: number; memPct: number; cmd: string }
export interface Snapshot {
  ts: number; cpu: number; cores: number; cpuModel: string
  memTotal: number; memUsed: number; memPct: number
  swapTotal: number; swapUsed: number; swapPct: number
  load1: number; load5: number; load15: number; uptime: number
  hostname: string; os: string; kernel: string
  rx: number; tx: number; rxTotal: number; txTotal: number
  disks: Disk[] | null; rootDisk: number
  temps: { name: string; c: number }[] | null
  procs: Proc[] | null; procCount: number
}
export interface MetricPoint { ts: number; cpu: number; mem: number; swap: number; disk: number; load1: number; rx: number; tx: number }

export type Kind = 'pm2' | 'docker' | 'systemd'
export interface Item {
  kind: Kind; name: string; id: string; status: string; healthy: boolean
  cpu: number; mem: number; uptime: number; restarts: number; user: string; info: string; ports: string
}
export interface ServicesRes { pm2: Item[]; docker: Item[]; systemd: Item[]; errors: Record<string, string> }

export interface Site {
  file: string; names: string[] | null; listen: string[] | null; proxyPass: string[] | null; root: string
  ssl: boolean; certFile: string; certExpiry: number; certIssuer: string; redirect: boolean
}

export interface Check { id: string; title: string; ok: boolean; level: 'critical' | 'warning' | 'info'; detail: string; fix: string; weight: number; action?: string }
export interface Port { proto: string; addr: string; port: number; process: string; public: boolean }
export interface SSHEvent { ts: string; type: string; user: string; ip: string; method: string }
export interface SecReport {
  ts: number; score: number; checks: Check[]; ports: Port[] | null
  sshAccepted: SSHEvent[]; sshFailTop: { ip: string; count: number; users: string }[]; sshFail24h: number
  sessions: { user: string; tty: string; from: string; when: string }[]
  banned: string[] | null; fail2ban: boolean; ufw: string; ufwRules: string
  updates: number; secUpdates: number; reboot: boolean
}

export interface Alert { id: number; ts: number; level: string; kind: string; message: string; sent: boolean }
export interface AuditEntry { id: number; ts: number; username: string; ip: string; action: string; target: string; ok: boolean; detail: string }

export interface Overview {
  system: Snapshot
  counts: Record<Kind, { total: number; healthy: number }>
  problems: Item[] | null
  security: { score: number; failed: Check[] | null; sshFail24h: number; banned: number; ufw: string }
  alerts: Alert[]
  sites: Site[] | null
  uptime?: { total: number; up: number; down: number }
}

export interface UpdateStatus {
  current: string; repo: string; enabled: boolean; available: boolean; checkedAt: number; error?: string
  arch: string; canApply: boolean
  latest: { tag: string; version: string; name: string; notes: string; url: string; publishedAt: string } | null
}

// ---- kullanıcılar, roller, çalışma alanı (0.7) ----

export type Level = 'none' | 'view' | 'edit' | 'manage'
export type AppId = 'database' | 'contacts' | 'notes' | 'tasks' | 'files' | 'gallery' | 'media' | 'chat'
export const levelRank: Record<Level, number> = { none: 0, view: 1, edit: 2, manage: 3 }

export interface RoleRef { id: string; name: string; admin: boolean }

export interface Me {
  username: string; displayName: string; title: string; email: string; phone: string; avatar: boolean
  role: RoleRef
  permissions: Partial<Record<AppId, Level>>
  workspace: { enabled: boolean; ready: boolean }
  desktop?: { wallpaper?: string; dock: string[] | null; widgets: string[] | null; custom?: number } | null
  // Kokpit Mobil'in içinde açıldıysa gelir; admin: yönetici ekranları kilidi açık
  app?: { admin: boolean }
  // Sunucu bilgileri (yöneticiye gelir; yeni yanıtta yoksa gösterilmez)
  hostname?: string; ip?: string; telegram?: boolean
  version?: string; updateAvailable?: boolean; latestVersion?: string; repo?: string
}

export interface AppEntry { id: AppId | 'server' | 'settings-system'; level: Level }

export type UserStatus = 'active' | 'invited' | 'suspended'
export interface PanelUser {
  username: string; displayName: string; title: string; email: string; phone: string; avatar: boolean
  role: string | RoleRef; roleName?: string; status: UserStatus; createdAt: number; lastSeen: number; online: boolean; inviteExpiresAt?: number
  // Dosyalarım kotası (0 = varsayılan) ve kullanım (çalışma alanı hazırsa)
  quotaGB?: number; usedBytes?: number
}
export interface InviteResp { user?: PanelUser; invitePath: string; expiresAt: number }

export interface Role {
  id: string; name: string; description: string; builtin: boolean
  apps: Partial<Record<AppId, Level>>; dbConnections: string[] | null; userCount: number
}

export interface Contact {
  username: string; displayName: string; title: string; email: string; phone: string; avatar: boolean; online: boolean; lastSeen: number
}

export interface SessionT { id: string; ip: string; ua: string; createdAt?: number; created?: number; lastSeen: number; current: boolean; username?: string }

export interface WorkspaceT {
  enabled: boolean; connId: string
  defaultQuotaGB?: number // 0 = sınırsız
  status: { ready: boolean; engine?: string; version?: string; migration: number; latest: number; error?: string }
}

export interface NotificationT { id: number; kind: string; title: string; body: string; link: string; createdAt: number; readAt?: number }
export interface NotificationsResp { unread: number; items: NotificationT[] | null; ready?: boolean }

// ---- ayarlar ----

export interface EventSetting { enabled: boolean; telegram: boolean; cooldown: number; template: string }
export interface Thresholds { cpu: number; cpuMinutes: number; ram: number; ramMinutes: number; disk: number; sshBrute: number }
export interface SettingsT {
  telegram: { token: string; chatId: string; prefix: boolean; commands: boolean }
  portScan: PortScanSettings
  thresholds: Thresholds
  events: Record<string, EventSetting>
  watchServices: string[]
  sessionIpBind: boolean
  updateCheck: boolean
  fileRoots: FileRoot[]
  terminalOff: boolean
  tokenSet: boolean
  cfSet: boolean
  cfMasked: string
  logRules: LogRule[]
  tokenMasked: string
}
export interface VarDef { name: string; desc: string; sample: string }
export interface EventDef {
  id: string; group: string; name: string; desc: string; level: string
  defaultOn: boolean; defaultCooldown: number; defaultTemplate: string; vars: VarDef[]
}
export interface UserT { username: string; createdAt: number; updatedAt: number }

// ---- firewall ----

export interface FwRule { num: number; to: string; action: string; from: string; comment: string; v6: boolean; ssh: boolean }
export interface FwStatus {
  installed: boolean; active: boolean; incoming: string; outgoing: string; routed: string
  rules: FwRule[] | null; sshPort: number; sshAllowed: boolean; rollback: number; raw: string
}

// ---- uptime ----

export interface Monitor {
  id: string; name: string; url: string; interval: number; timeout: number; expect: number; keyword: string
  enabled: boolean; createdAt: number; kind?: 'http' | 'oidc'; issuer?: string
}
export interface UpBar { ts: number; uptime: number; avgMs: number }
export interface UpSummary extends Monitor {
  status: 'up' | 'down' | 'pending' | 'paused'; since: number
  uptime24: number; uptime7: number; uptime30: number; avgMs: number; lastMs: number
  lastError: string; lastCheck: number; certExp: number; certIssuer: string; bars: UpBar[]
}
export interface UpCheck { ts: number; ok: boolean; ms: number; status: number; error?: string }
export interface UpDetail extends UpSummary {
  checks: UpCheck[]; hours: { ts: number; total: number; up: number; sumMs: number }[]
  incidents: { start: number; end: number; reason: string }[]
}

// ---- saldırı haritası ----

export interface GeoStatus { ready: boolean; loading: boolean; updated: number; ranges: number; source: string; error?: string }
export interface AttackReport {
  range: '24h' | '7d'; generated: number; total: number; uniqueIps: number; accepted: number
  countries: { cc: string; count: number; ips: number }[]
  topIps: { ip: string; cc: string; count: number; users: string; last: number; banned: boolean }[]
  hourly: number[]
  geo: GeoStatus
}

// ---- dosyalar ----

export interface FileRoot { name: string; path: string; write: boolean; delete: boolean }
export interface FileEntry { name: string; dir: boolean; size: number; mtime: number; mode: string; link: boolean; outside?: boolean; uid: number }
export interface FileListing { path: string; entries: FileEntry[]; write: boolean; delete: boolean; free: number; total: number }
export interface TextFileT { path: string; content: string; mtime: string; size: number; binary: boolean; tooBig: boolean }

// ---- nginx varsayılan site ----

export interface NginxDefaultSite { port: number; addr: string; file: string; serverNames: string[]; explicit: boolean; reject: boolean; isKokpitReject: boolean }
export interface NginxDefaultStatus { nginx: boolean; source: string; sites: NginxDefaultSite[]; exposed: NginxDefaultSite[]; installed: boolean; error?: string }
export interface NginxConflict { file: string; ports: number[]; serverNames: string[]; removable: boolean; reason: string }
export interface NginxRelying { file: string; serverNames: string[]; ports: number[]; why: string }
export interface NginxDefaultPlan {
  status: NginxDefaultStatus; config: string; file: string; link: string; ipv6: boolean; https: boolean
  changes: string[]; conflicts: NginxConflict[]; blocking: NginxConflict[]; relying: NginxRelying[]
  needsConfirm: boolean; canApply: boolean; reason?: string; notes: string[]
}

// ---- deploy ----

export interface DeployStep { name: string; cmd: string }
export interface DeployProject {
  id: string; name: string; dir: string; branch: string; steps: DeployStep[]; pm2: string; healthUrl: string
  autoRollback: boolean; telegram: boolean; runAs: string; createdAt: number
  repoUrl: string; tokenSet: boolean // token yazılabilir ama asla geri okunamaz
  tokenUser?: string // token ile girişte kullanıcı adı (boş = x-access-token)
}
// Kaydetme isteği: token sadece gönderilir; boş bırakılırsa mevcut token korunur.
export interface DeploySaveReq extends DeployProject { token?: string; clearToken?: boolean }
export interface DeploySaveResp extends DeployProject { cloneRun?: DeployRun; cloneError?: string }
export interface DeployRun {
  id: string; project: string; status: 'running' | 'ok' | 'failed' | 'rolled_back' | 'canceled'; trigger: string; user: string
  start: number; end: number; from: string; to: string; message: string; target: string; error?: string; step: string
  kind?: 'clone'
}
export interface DeployItem extends DeployProject { busy: string; last: DeployRun | null; git: { hash?: string; subject?: string; time?: string; remote?: string } }
export interface TelegramStatus { running: boolean; bot: string; error?: string; lastSeen: number; ignored: number }

// ---- port taramaları ----

export interface PortScanSettings { off: boolean; threshold: number; window: number; autoBan: boolean; banInternet: boolean; banHours: number; whitelist: string[] }
export interface Scan {
  id: string; ip: string; cc: string; start: number; end: number; ports: number; sample: string[]; packets: number
  types: string[]; kind: 'internet' | 'targeted' | 'pending'; reason: string; rdns: string; ssh: boolean; banned: boolean; open: boolean
}
export interface IPBan {
  ip: string; until: number; created: number; reason: string; auto: boolean; by: string
  removing?: boolean; unbanError?: string; unbanTries?: number; nextTry?: number
}
export interface ScanResp {
  report: { scans: Scan[]; internet: number; targeted: number; ips: number; banned: number; hourly: number[]; hourlyInternet: number[]; logRule: string }
  bans: IPBan[]; settings: PortScanSettings; ufwActive: boolean
}
export interface ListenPort {
  proto: string; port: number; addrs: string[]; program: string; pid: number; exposure: 'open' | 'limited' | 'protected' | 'local'
  reason: string; docker: boolean; risk?: string; since: number
}

// ---- web saldırıları ----

export interface WebIP {
  ip: string; cc: string; requests: number; attacks: number; notFound: number; cats: Record<string, number>; sites: string[] | null
  paths: string[] | null; ua: string; first: number; last: number; blocked: '' | 'cloudflare' | 'firewall'
}
export interface WebHit { ts: number; ip: string; cc: string; method: string; path: string; status: number; cats: string[]; site: string }
export interface WebFinding { site: string; path: string; status: number; bytes: number; count: number; last: number; confirmed: boolean; url: string; note: string }
export interface RealIPLocalSite { site: string; path: string; share: number; lines: number }
export interface RealIPStatus {
  nginx: boolean; configured: boolean; header: string; from: number; kokpit: boolean; tunnel: boolean; localShare: number; confd: boolean
  localSites?: RealIPLocalSite[]; problems?: string[]
}
export interface WebResp {
  report: {
    range: string; generated: number; requests: number; attacks: number; attackIps: number; cats: Record<string, number>
    catNames: Record<string, string>; sites: Record<string, number>; topIps: WebIP[]; recent: WebHit[]; hourly: number[]
    findings: WebFinding[]; files: string[] | null; localShare: number
  }
  realip: RealIPStatus; cloudflare: boolean
}

// ---- cloudflare ----

export interface CFZone { id: string; name: string; status: string; plan: string; securityLevel: string }
export interface CFBan { ip: string; until: number; created: number; reason: string; by: string; rules: Record<string, string> }
export interface CFResp { enabled: boolean; masked: string; zones?: CFZone[] | null; error?: string; bans: CFBan[] }
export interface CFEvent { time: string; action: string; ip: string; country: string; host: string; path: string; source: string; ua: string }

// ---- log kuralları ----

export interface LogRule {
  id: string; name: string; source: 'file' | 'journal' | 'pm2'; path: string; pattern: string; regex: boolean
  threshold: number; window: number; banHours: number; action: 'auto' | 'cloudflare' | 'firewall' | 'notify'; enabled: boolean
}
export interface LogRuleHit { rule: string; ip: string; ts: number; count: number; result: string; blocked: boolean }
export interface LogRuleTest { lines: number; matches: number; ips: Record<string, number>; samples: string[] | null; unmatched: string[] | null; wouldBan: number }
