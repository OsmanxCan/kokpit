// Görevler uygulaması (0.8): tipler, API yardımcıları ve küçük biçimlendiriciler.
// Sunucu boş listeleri null gönderebilir (Go nil dilim); her yanıt burada normalleştirilir.
import { useEffect, useState } from 'react'
import { ApiError, api, upload, type Contact } from './api'

export type ProjectRole = 'owner' | 'editor' | 'viewer'

export interface ProjectSummary {
  id: number; name: string; description: string; color: string; owner: string; archived: boolean
  myRole: ProjectRole; members: number; open: number; done: number; updatedAt: number
}
export interface ProjectMember { username: string; displayName: string; role: ProjectRole }
export interface TaskColumn { id: number; name: string; position: number; isDone: boolean }
export interface ProjectDetail {
  id: number; name: string; description: string; color: string; owner: string; archived: boolean
  myRole: ProjectRole; updatedAt: number; createdAt?: number
  members: ProjectMember[]; columns: TaskColumn[]
}

export interface TaskItem {
  id: number; columnId: number; title: string; priority: number; dueAt: number | null; position: number
  assignees: string[]; labels: string[]; checklist: { done: number; total: number }
  comments: number; attachments: number; completedAt: number | null; updatedAt: number
}
export interface MineTask extends TaskItem { projectId: number; projectName: string; projectColor: string }

export interface Attachment { id: number; filename: string; mime: string; size: number; createdAt: number; url: string }
export interface ChecklistItem { id: number; text: string; done: boolean; position: number }
export interface TaskComment { id: number; author: string; authorName: string; body: string; createdAt: number; editedAt: number | null }
export interface TaskFull {
  id: number; projectId: number; columnId: number; title: string; description: string; priority: number; dueAt: number | null
  position: number; assignees: { username: string; displayName: string }[]; labels: string[]; checklist: ChecklistItem[]
  comments: TaskComment[]; attachments: Attachment[]; createdBy: string; createdAt: number; updatedAt: number
  completedAt: number | null; version: number; canEdit: boolean
  // Sunucunun sözleşmeye ek alanları (varsa kullanılır)
  canComment?: boolean; myRole?: ProjectRole
}

// ---- normalleştirme ----

const arr = <T,>(v: T[] | null | undefined): T[] => (Array.isArray(v) ? v : [])

export function normTask<T extends TaskItem>(t: T): T {
  return {
    ...t,
    assignees: arr(t.assignees), labels: arr(t.labels),
    checklist: t.checklist ?? { done: 0, total: 0 },
    comments: t.comments ?? 0, attachments: t.attachments ?? 0,
    dueAt: t.dueAt || null, completedAt: t.completedAt || null,
  }
}
export function normFull(t: TaskFull): TaskFull {
  return {
    ...t,
    description: t.description ?? '',
    assignees: arr(t.assignees), labels: arr(t.labels),
    checklist: arr(t.checklist).slice().sort((a, b) => a.position - b.position || a.id - b.id),
    comments: arr(t.comments), attachments: arr(t.attachments),
    dueAt: t.dueAt || null, completedAt: t.completedAt || null,
  }
}
export function normProject(p: ProjectDetail): ProjectDetail {
  return {
    ...p,
    description: p.description ?? '',
    members: arr(p.members),
    columns: arr(p.columns).slice().sort((a, b) => a.position - b.position || a.id - b.id),
  }
}

// ---- API ----

export const tasksApi = {
  projects: (archived: boolean) => api.get<ProjectSummary[] | null>(`/api/projects?archived=${archived ? 1 : 0}`).then(arr),
  project: (id: number) => api.get<ProjectDetail>(`/api/projects/${id}`).then(normProject),
  createProject: (b: { name: string; description?: string; color?: string }) => api.post<ProjectSummary>('/api/projects', b),
  updateProject: (id: number, b: Partial<{ name: string; description: string; color: string; archived: boolean }>) => api.put<ProjectDetail>(`/api/projects/${id}`, b),
  deleteProject: (id: number) => api.del<{ ok: boolean }>(`/api/projects/${id}`),
  setMembers: (id: number, members: { username: string; role: ProjectRole }[]) => api.put<{ ok: boolean }>(`/api/projects/${id}/members`, { members }),
  addColumn: (id: number, b: { name: string; isDone?: boolean }) => api.post<TaskColumn>(`/api/projects/${id}/columns`, b),
  updateColumn: (id: number, b: Partial<{ name: string; isDone: boolean; position: number }>) => api.put<TaskColumn>(`/api/columns/${id}`, b),
  deleteColumn: (id: number, moveTo?: number) => api.del<{ ok: boolean }>(`/api/columns/${id}${moveTo ? `?moveTo=${moveTo}` : ''}`),

  tasks: (projectId: number, q = '') => api.get<TaskItem[] | null>(`/api/projects/${projectId}/tasks${q ? `?q=${encodeURIComponent(q)}` : ''}`).then((l) => arr(l).map(normTask)),
  mine: (range: MineRange) => api.get<MineTask[] | null>(`/api/tasks/mine?range=${range}`).then((l) => arr(l).map(normTask)),
  task: (id: number) => api.get<TaskFull>(`/api/tasks/${id}`).then(normFull),
  createTask: (projectId: number, b: { title: string; columnId?: number; description?: string; priority?: number; dueAt?: number | null; assignees?: string[]; labels?: string[] }) =>
    api.post<TaskFull>(`/api/projects/${projectId}/tasks`, b),
  updateTask: (id: number, b: TaskPatch & { version: number }) =>
    api.put<TaskFull>(`/api/tasks/${id}`, b),
  // Sunucu sözleşmesi: beforeId = taşınan görevin hemen ÜSTÜNDE kalacak görev, afterId = hemen ALTINDA kalacak görev; ikisi de yoksa sütunun sonu
  move: (id: number, b: { columnId: number; beforeId?: number; afterId?: number }) => api.post<{ ok: boolean; position: number }>(`/api/tasks/${id}/move`, b),
  deleteTask: (id: number) => api.del<{ ok: boolean }>(`/api/tasks/${id}`),

  addCheck: (taskId: number, text: string) => api.post<ChecklistItem>(`/api/tasks/${taskId}/checklist`, { text }),
  updateCheck: (id: number, b: Partial<{ text: string; done: boolean; position: number }>) => api.put<ChecklistItem>(`/api/checklist/${id}`, b),
  deleteCheck: (id: number) => api.del<{ ok: boolean }>(`/api/checklist/${id}`),

  addComment: (taskId: number, body: string) => api.post<TaskComment>(`/api/tasks/${taskId}/comments`, { body }),
  updateComment: (id: number, body: string) => api.put<TaskComment>(`/api/comments/${id}`, { body }),
  deleteComment: (id: number) => api.del<{ ok: boolean }>(`/api/comments/${id}`),

  uploadAttachment: (taskId: number, file: File) => {
    const f = new FormData()
    f.append('file', file)
    return upload<Attachment>(`/api/attachments?kind=task&ref=${taskId}`, f)
  },
  deleteAttachment: (id: number) => api.del<{ ok: boolean }>(`/api/attachments/${id}`),
}

export type TaskPatch = Partial<{ title: string; description: string; priority: number; dueAt: number | null; assignees: string[]; labels: string[] }>
export type MineRange = 'all' | 'week' | 'overdue'
export const MAX_ATTACHMENT = 20 * 1024 * 1024

export const isNotReady = (e: unknown) => e instanceof ApiError && e.status === 503
export const isConflict = (e: unknown) => e instanceof ApiError && e.status === 409
export const errText = (e: unknown) => (e instanceof Error ? e.message : String(e))

// ---- roller ve izinler ----

export const roleLabel: Record<ProjectRole, string> = { owner: 'Sahip', editor: 'Düzenleyen', viewer: 'Görüntüleyen' }
export const canEditRole = (r?: ProjectRole) => r === 'owner' || r === 'editor'

// ---- öncelik ----

export const priorities = [
  { v: 0, label: 'Yok' },
  { v: 1, label: 'Düşük' },
  { v: 2, label: 'Orta' },
  { v: 3, label: 'Yüksek' },
] as const
export const priorityLabel = (p: number) => priorities.find((x) => x.v === p)?.label ?? 'Yok'

// ---- renkler ----

export const projectColors = ['#3b82f6', '#8b5cf6', '#ec4899', '#ef4444', '#f97316', '#eab308', '#22c55e', '#14b8a6', '#06b6d4', '#64748b']
// Sadece #rrggbb kabul edilir: sunucudan gelen değer doğrudan stile yazılmadan önce doğrulanır
export const safeColor = (c?: string | null) => (c && /^#[0-9a-f]{6}$/i.test(c) ? c : '#64748b')

export function hashHue(s: string) {
  let h = 0
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0
  return h % 360
}

// ---- tarih ----

const DAY = 86400

function startOfDay(d: Date) {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime() / 1000
}

export function isOverdue(t: { dueAt: number | null; completedAt: number | null }) {
  return !!t.dueAt && !t.completedAt && t.dueAt * 1000 < Date.now()
}
export function isDueSoon(t: { dueAt: number | null; completedAt: number | null }) {
  return !!t.dueAt && !t.completedAt && !isOverdue(t) && t.dueAt * 1000 - Date.now() < DAY * 1000
}

// "Bugün 14:00", "Yarın", "3 Oca", "3 Oca 2027"
export function dueLabel(unix: number): string {
  const d = new Date(unix * 1000)
  const now = new Date()
  const day = startOfDay(d)
  const today = startOfDay(now)
  const hasTime = d.getHours() !== 0 || d.getMinutes() !== 0
  const time = hasTime ? ' ' + d.toLocaleTimeString('tr-TR', { hour: '2-digit', minute: '2-digit' }) : ''
  const diff = Math.round((day - today) / DAY)
  if (diff === 0) return 'Bugün' + time
  if (diff === 1) return 'Yarın' + time
  if (diff === -1) return 'Dün' + time
  const opts: Intl.DateTimeFormatOptions = { day: 'numeric', month: 'short' }
  if (d.getFullYear() !== now.getFullYear()) opts.year = 'numeric'
  return d.toLocaleDateString('tr-TR', opts) + time
}

// <input type="datetime-local"> ile Unix saniyesi arasında dönüşüm (yerel saat)
export function toLocalInput(unix: number | null): string {
  if (!unix) return ''
  const d = new Date(unix * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`
}
export function fromLocalInput(v: string): number | null {
  if (!v) return null
  const t = new Date(v).getTime()
  return Number.isFinite(t) ? Math.floor(t / 1000) : null
}

// ---- kişi rehberi (profil fotoğrafı bilgisi için) ----
// Kişiler uygulamasına izni olmayanlarda 403 döner; o zaman baş harfler gösterilir.

let dirPromise: Promise<Contact[]> | null = null
let dirCache: Contact[] | null = null

export function loadDirectory(force = false): Promise<Contact[]> {
  if (!dirPromise || force) {
    dirPromise = api.get<Contact[] | null>('/api/contacts').then((l) => (dirCache = arr(l)))
    dirPromise.catch(() => { dirPromise = null })
  }
  return dirPromise
}

export function useDirectory() {
  const [list, setList] = useState<Contact[] | null>(dirCache)
  const [error, setError] = useState<string | null>(null)
  useEffect(() => {
    let alive = true
    loadDirectory().then((l) => alive && setList(l)).catch((e) => alive && setError(errText(e)))
    return () => { alive = false }
  }, [])
  return { list, error, byName: new Map((list ?? []).map((c) => [c.username, c])) }
}
