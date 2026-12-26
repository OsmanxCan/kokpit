// Proje görünümü: başlık, filtreler, Pano / Liste geçişi, görev ayrıntısı ve proje ayarları.
import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ArrowLeft, Archive, Columns3, List, Search, Settings2, X } from 'lucide-react'
import { useMe, levelOf } from '../../lib/me'
import {
  canEditRole, errText, isNotReady, safeColor, tasksApi, useDirectory,
  type ProjectDetail, type TaskItem,
} from '../../lib/tasks'
import { Button, ErrorBox, Input, Loading, Select, Skeleton, Tabs, cn, toast } from '../ui'
import { AvatarStack } from './common'
import { ListView } from './ListView'
import { ProjectSettingsDialog } from './ProjectSettings'

// Sürükle-bırak kütüphanesi sadece pano açılınca yüklenir
const Board = lazy(() => import('./Board'))

type View = 'pano' | 'liste'
const VIEW_KEY = 'kokpit-gorev-gorunum'

export function ProjectView({ id, tick, onBack, onOpenTask, onNotReady, register }: {
  id: number; tick: number
  onBack: () => void
  onOpenTask: (id: number) => void
  onNotReady: () => void
  // Görev ayrıntısının projeyi ve iyimser taşımayı kullanabilmesi için üst bileşene verilir
  register: (ctx: ProjectCtx | null) => void
}) {
  const { me } = useMe()
  const dir = useDirectory()
  const [project, setProject] = useState<ProjectDetail | null>(null)
  const [tasks, setTasks] = useState<TaskItem[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [view, setView] = useState<View>(() => (localStorage.getItem(VIEW_KEY) as View) === 'liste' ? 'liste' : 'pano')
  const [q, setQ] = useState('')
  const [qDebounced, setQDebounced] = useState('')
  const [assignee, setAssignee] = useState('')
  const [label, setLabel] = useState('')
  const [settings, setSettings] = useState(false)
  const tasksRef = useRef<TaskItem[] | null>(null)
  tasksRef.current = tasks

  useEffect(() => { const t = window.setTimeout(() => setQDebounced(q.trim()), 300); return () => window.clearTimeout(t) }, [q])

  const fail = useCallback((e: unknown) => {
    if (isNotReady(e)) onNotReady()
    setError(errText(e))
  }, [onNotReady])

  const loadProject = useCallback(() => tasksApi.project(id).then((p) => { setProject(p); setError(null) }).catch(fail), [id, fail])
  const loadTasks = useCallback(() => tasksApi.tasks(id, qDebounced).then(setTasks).catch(fail), [id, qDebounced, fail])

  useEffect(() => { setProject(null); setTasks(null); setError(null) }, [id])
  useEffect(() => { loadProject() }, [loadProject, tick])
  useEffect(() => { loadTasks() }, [loadTasks, tick])

  // Taşımadan sonra sunucu sütunu yeniden numaralandırmış olabilir: kısa bir süre sonra sessizce yenile
  const syncTimer = useRef(0)
  const scheduleSync = useCallback(() => {
    window.clearTimeout(syncTimer.current)
    syncTimer.current = window.setTimeout(() => { loadTasks() }, 800)
  }, [loadTasks])
  useEffect(() => () => window.clearTimeout(syncTimer.current), [])

  const canEdit = canEditRole(project?.myRole)
  const canManage = project?.myRole === 'owner' || levelOf(me, 'tasks') === 'manage'

  // İyimser taşıma: kart hemen yeni yerine geçer, hata olursa eski hâline döner
  const move = useCallback(async (taskId: number, columnId: number, aboveId?: number, belowId?: number) => {
    const prev = tasksRef.current
    if (!prev || !project) return false
    const pos = (x?: number) => prev.find((t) => t.id === x)?.position
    const a = pos(aboveId), b = pos(belowId)
    const position = a !== undefined && b !== undefined ? (a + b) / 2 : a !== undefined ? a + 1 : b !== undefined ? b - 1 : 0
    const done = project.columns.find((c) => c.id === columnId)?.isDone
    const now = Math.floor(Date.now() / 1000)
    setTasks(prev.map((t) => (t.id === taskId ? { ...t, columnId, position, completedAt: done ? t.completedAt ?? now : null } : t)))
    try {
      const r = await tasksApi.move(taskId, { columnId, beforeId: aboveId, afterId: belowId })
      setTasks((cur) => cur?.map((t) => (t.id === taskId && typeof r.position === 'number' ? { ...t, position: r.position } : t)) ?? cur)
      scheduleSync()
      return true
    } catch (e) {
      setTasks(prev)
      toast.err(`Görev taşınamadı: ${errText(e)}`)
      return false
    }
  }, [project, scheduleSync])

  // Ayrıntıdaki "Sütun" seçimi: hedef sütunun sonuna taşır
  const moveToEnd = useCallback((taskId: number, columnId: number) => {
    const list = (tasksRef.current ?? []).filter((t) => t.columnId === columnId && t.id !== taskId).sort((a, b) => a.position - b.position)
    return move(taskId, columnId, list[list.length - 1]?.id)
  }, [move])

  const create = useCallback(async (columnId: number, title: string) => {
    try {
      await tasksApi.createTask(id, { title, columnId })
      await loadTasks()
      return true
    } catch (e) {
      toast.err(errText(e))
      return false
    }
  }, [id, loadTasks])

  const refresh = useCallback(() => { loadTasks(); loadProject() }, [loadTasks, loadProject])
  const refreshTasks = useCallback(() => { loadTasks() }, [loadTasks])

  useEffect(() => {
    register(project ? { project, moveToEnd, refresh: refreshTasks } : null)
  }, [project, moveToEnd, refreshTasks, register])
  useEffect(() => () => register(null), [register])

  const names = useMemo(() => new Map((project?.members ?? []).map((m) => [m.username, m.displayName || m.username])), [project])
  const allLabels = useMemo(() => [...new Set((tasks ?? []).flatMap((t) => t.labels))].sort((a, b) => a.localeCompare(b, 'tr')), [tasks])
  const filtered = useMemo(() => (tasks ?? []).filter((t) =>
    (!assignee || (assignee === '-' ? t.assignees.length === 0 : t.assignees.includes(assignee))) &&
    (!label || t.labels.includes(label))), [tasks, assignee, label])
  const filtering = !!(assignee || label || qDebounced)

  const changeView = (v: View) => { setView(v); localStorage.setItem(VIEW_KEY, v) }

  if (error && !project) {
    return (
      <div className="mx-auto grid w-full max-w-md gap-4 py-10">
        <ErrorBox>{error}</ErrorBox>
        <Button onClick={onBack}><ArrowLeft size={15} /> Projelere dön</Button>
      </div>
    )
  }
  if (!project) {
    return (
      <div className="grid gap-4">
        <Skeleton className="h-9 w-64" />
        <div className="flex gap-3 overflow-hidden">{Array.from({ length: 3 }, (_, i) => <Skeleton key={i} className="h-72 w-72 shrink-0 rounded-xl" />)}</div>
      </div>
    )
  }

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex items-center gap-2">
        <Button size="icon" variant="ghost" onClick={onBack} aria-label="Projelere dön" className="-ml-2"><ArrowLeft size={18} /></Button>
        <span className="size-3 shrink-0 rounded-full" style={{ background: safeColor(project.color) }} aria-hidden />
        <div className="min-w-0 flex-1">
          <h1 className="flex items-center gap-2 truncate text-xl font-semibold tracking-tight">
            <span className="truncate">{project.name}</span>
            {project.archived && <span className="inline-flex shrink-0 items-center gap-1 rounded-md border px-1.5 text-xs font-normal text-muted-foreground"><Archive size={12} /> Arşivde</span>}
          </h1>
          {project.description && <p className="hidden truncate text-sm text-muted-foreground sm:block">{project.description}</p>}
        </div>
        <AvatarStack users={project.members.map((m) => m.username)} dir={dir.byName} names={names} size={28} max={4} />
        {canManage && <Button size="icon" variant="ghost" onClick={() => setSettings(true)} aria-label="Proje ayarları" title="Proje ayarları"><Settings2 size={18} /></Button>}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Tabs value={view} onChange={changeView} items={[
          { id: 'pano', label: <><Columns3 size={15} /> Pano</> },
          { id: 'liste', label: <><List size={15} /> Liste</> },
        ]} />
        <div className="relative min-w-0 flex-1 basis-40 sm:max-w-64">
          <Search size={15} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted-foreground" />
          <Input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder="Görevlerde ara" aria-label="Görevlerde ara" className="pl-8" />
        </div>
        <div className="flex w-full gap-2 sm:w-auto">
          <Select value={assignee} onChange={(e) => setAssignee(e.target.value)} aria-label="Atanana göre filtrele" className={cn('min-w-0 flex-1 sm:flex-none', assignee && 'border-ring')}>
            <option value="">Herkes</option>
            <option value={me.username}>Bana atananlar</option>
            <option value="-">Atanmamış</option>
            {project.members.filter((m) => m.username !== me.username).map((m) => <option key={m.username} value={m.username}>{m.displayName || m.username}</option>)}
          </Select>
          <Select value={label} onChange={(e) => setLabel(e.target.value)} aria-label="Etikete göre filtrele" className={cn('min-w-0 flex-1 sm:flex-none', label && 'border-ring')} disabled={allLabels.length === 0 && !label}>
            <option value="">Tüm etiketler</option>
            {label && !allLabels.includes(label) && <option value={label}>{label}</option>}
            {allLabels.map((l) => <option key={l} value={l}>{l}</option>)}
          </Select>
          {filtering && <Button size="icon" variant="ghost" aria-label="Filtreleri temizle" title="Filtreleri temizle" onClick={() => { setAssignee(''); setLabel(''); setQ('') }}><X size={16} /></Button>}
        </div>
      </div>

      {error && <ErrorBox>{error}</ErrorBox>}
      {project.columns.length === 0 ? (
        <div className="rounded-xl border border-dashed p-8 text-center text-sm text-muted-foreground">
          Bu projede sütun yok.{canManage ? ' Proje ayarlarından sütun ekle.' : ''}
        </div>
      ) : tasks === null ? <Loading /> : (
        <>
          {filtering && <p className="-mt-1 text-xs text-muted-foreground">{filtered.length} görev gösteriliyor</p>}
          {tasks.length === 0 && !filtering && view === 'liste' && (
            <div className="rounded-xl border border-dashed p-6 text-center text-sm text-muted-foreground">
              Henüz görev yok.{canEdit ? ' Panoda bir sütunun altındaki “Görev ekle” ile başla.' : ''}
            </div>
          )}
          {view === 'pano' ? (
            <Suspense fallback={<Loading />}>
              <Board columns={project.columns} tasks={filtered} canEdit={canEdit && !project.archived} dir={dir.byName} names={names}
                onOpen={onOpenTask} onMove={(t, c, a, b) => { move(t, c, a, b) }} onCreate={create} />
            </Suspense>
          ) : (
            <ListView columns={project.columns} tasks={filtered} dir={dir.byName} names={names} onOpen={onOpenTask} />
          )}
        </>
      )}

      {canManage && (
        <ProjectSettingsDialog open={settings} onClose={() => setSettings(false)} project={project} tasks={tasks ?? []}
          onChanged={refresh} onDeleted={() => { setSettings(false); onBack() }} />
      )}
    </div>
  )
}

export interface ProjectCtx {
  project: ProjectDetail
  moveToEnd: (taskId: number, columnId: number) => Promise<boolean>
  refresh: () => void
}
