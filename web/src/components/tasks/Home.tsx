// Görevler ana ekranı: bana atananlar + proje listesi.
import { useCallback, useEffect, useState } from 'react'
import { Archive, CheckCircle2, CircleDashed, FolderKanban, Plus, UsersRound } from 'lucide-react'
import { errText, isNotReady, roleLabel, tasksApi, useDirectory, type MineRange, type MineTask, type ProjectSummary } from '../../lib/tasks'
import { Button, Card, ErrorBox, Skeleton, Switch, Tabs, Tag, cn } from '../ui'
import { AvatarStack, ColorDot, DueBadge, LabelChip, PriorityIcon } from './common'
import { NewProjectDialog } from './ProjectSettings'

export function Home({ canCreate, tick, onOpenProject, onOpenTask, onNotReady }: {
  canCreate: boolean; tick: number
  onOpenProject: (id: number) => void; onOpenTask: (id: number) => void; onNotReady: () => void
}) {
  return (
    <div className="mx-auto grid w-full max-w-5xl gap-8">
      <Mine tick={tick} onOpenTask={onOpenTask} onNotReady={onNotReady} />
      <Projects canCreate={canCreate} tick={tick} onOpen={onOpenProject} onNotReady={onNotReady} />
    </div>
  )
}

function Mine({ tick, onOpenTask, onNotReady }: { tick: number; onOpenTask: (id: number) => void; onNotReady: () => void }) {
  const [range, setRange] = useState<MineRange>('all')
  const [data, setData] = useState<MineTask[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const dir = useDirectory()

  useEffect(() => {
    let alive = true
    setError(null)
    tasksApi.mine(range).then((l) => alive && setData(l)).catch((e) => {
      if (!alive) return
      if (isNotReady(e)) onNotReady()
      setError(errText(e))
    })
    return () => { alive = false }
  }, [range, tick, onNotReady])

  // Sekme değişince eski liste yanlış sekmede görünmesin
  const switchRange = (r: MineRange) => { setData(null); setRange(r) }

  return (
    <section aria-labelledby="bana-atananlar">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h2 id="bana-atananlar" className="text-lg font-semibold tracking-tight">Bana atananlar</h2>
        <Tabs value={range} onChange={switchRange} items={[
          { id: 'all', label: 'Tümü' },
          { id: 'week', label: 'Bu hafta' },
          { id: 'overdue', label: 'Gecikmiş' },
        ]} />
      </div>
      {error && !data ? <ErrorBox>{error}</ErrorBox> : data === null ? (
        <Card className="divide-y">{Array.from({ length: 3 }, (_, i) => <div key={i} className="p-3"><Skeleton className="h-10" /></div>)}</Card>
      ) : data.length === 0 ? (
        <Card className="flex items-center gap-3 p-4 text-sm text-muted-foreground">
          <CheckCircle2 size={18} className="shrink-0 text-success" />
          {range === 'overdue' ? 'Gecikmiş görevin yok.' : range === 'week' ? 'Bu hafta bitmesi gereken görevin yok.' : 'Sana atanmış açık görev yok.'}
        </Card>
      ) : (
        <Card className="overflow-hidden">
          <ul className="divide-y">
            {data.map((t) => (
              <li key={t.id}>
                <button onClick={() => onOpenTask(t.id)} className="flex w-full items-start gap-3 px-4 py-3 text-left transition-colors hover:bg-accent/50 cursor-pointer">
                  <span className="mt-0.5">{t.completedAt ? <CheckCircle2 size={16} className="text-success" /> : <CircleDashed size={16} className="text-muted-foreground" />}</span>
                  <span className="grid min-w-0 flex-1 gap-1">
                    <span className={cn('truncate text-sm font-medium', !!t.completedAt && 'text-muted-foreground line-through')}>{t.title}</span>
                    <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                      <span className="inline-flex min-w-0 items-center gap-1.5"><ColorDot color={t.projectColor} className="size-2" /><span className="truncate">{t.projectName}</span></span>
                      <DueBadge t={t} />
                      {t.labels.slice(0, 2).map((l) => <LabelChip key={l} label={l} />)}
                    </span>
                  </span>
                  <span className="flex shrink-0 items-center gap-2">
                    <PriorityIcon p={t.priority} />
                    <AvatarStack users={t.assignees} dir={dir.byName} size={20} max={2} />
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </section>
  )
}

function Projects({ canCreate, tick, onOpen, onNotReady }: { canCreate: boolean; tick: number; onOpen: (id: number) => void; onNotReady: () => void }) {
  const [archived, setArchived] = useState(false)
  const [data, setData] = useState<ProjectSummary[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)

  const load = useCallback(() => {
    setError(null)
    return tasksApi.projects(archived).then(setData).catch((e) => {
      if (isNotReady(e)) onNotReady()
      setError(errText(e))
    })
  }, [archived, onNotReady])
  useEffect(() => { load() }, [load, tick])

  return (
    <section aria-labelledby="projeler">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h2 id="projeler" className="text-lg font-semibold tracking-tight">{archived ? 'Arşivlenen projeler' : 'Projeler'}</h2>
        <div className="flex items-center gap-3">
          <label className="flex items-center gap-2 text-sm text-muted-foreground">
            <Switch checked={archived} onChange={(v) => { setData(null); setArchived(v) }} label="Arşivlenenleri göster" />
            <span className="select-none">Arşiv</span>
          </label>
          {canCreate && <Button size="sm" variant="default" onClick={() => setCreating(true)}><Plus size={15} /> Yeni proje</Button>}
        </div>
      </div>
      {error && !data ? <ErrorBox>{error}</ErrorBox> : data === null ? (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">{Array.from({ length: 3 }, (_, i) => <Skeleton key={i} className="h-28 rounded-xl" />)}</div>
      ) : data.length === 0 ? (
        <Card className="p-8 text-center">
          {archived ? <Archive size={22} className="mx-auto mb-2 text-muted-foreground" /> : <FolderKanban size={22} className="mx-auto mb-2 text-muted-foreground" />}
          <p className="text-sm text-muted-foreground">
            {archived ? 'Arşivlenmiş proje yok.' : canCreate ? 'Henüz bir projen yok. İlk projeni oluştur, görevleri panoda takip et.' : 'Henüz bir projeye eklenmedin. Bir proje sahibi seni eklediğinde burada görünür.'}
          </p>
          {!archived && canCreate && <Button className="mt-4" variant="default" onClick={() => setCreating(true)}><Plus size={15} /> Yeni proje</Button>}
        </Card>
      ) : (
        <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {data.map((p) => <ProjectCard key={p.id} p={p} onOpen={() => onOpen(p.id)} />)}
        </ul>
      )}
      <NewProjectDialog open={creating} onClose={() => setCreating(false)} onCreated={(p) => { setCreating(false); onOpen(p.id) }} />
    </section>
  )
}

function ProjectCard({ p, onOpen }: { p: ProjectSummary; onOpen: () => void }) {
  const total = p.open + p.done
  const pct = total ? Math.round((p.done / total) * 100) : 0
  return (
    <li>
      <button onClick={onOpen}
        className="group flex h-full w-full flex-col gap-3 rounded-xl border bg-card p-4 text-left shadow-xs transition-[background-color,box-shadow] hover:bg-accent/40 hover:shadow-sm cursor-pointer">
        <span className="flex w-full items-start gap-2.5">
          <ColorDot color={p.color} className="mt-1.5" />
          <span className="grid min-w-0 flex-1 gap-0.5">
            <span className="truncate font-medium">{p.name}</span>
            {p.description && <span className="line-clamp-2 text-[13px] text-muted-foreground">{p.description}</span>}
          </span>
          <Tag>{roleLabel[p.myRole] ?? p.myRole}</Tag>
        </span>
        <span className="mt-auto grid w-full gap-2">
          <span className="h-1.5 w-full overflow-hidden rounded-full bg-muted" aria-hidden>
            <span className="block h-full rounded-full bg-success transition-[width]" style={{ width: `${pct}%` }} />
          </span>
          <span className="flex items-center gap-3 text-xs text-muted-foreground">
            <span><b className="font-medium text-foreground">{p.open}</b> açık</span>
            <span><b className="font-medium text-foreground">{p.done}</b> tamamlandı</span>
            <span className="ml-auto inline-flex items-center gap-1"><UsersRound size={13} aria-hidden />{p.members}<span className="sr-only">üye</span></span>
          </span>
        </span>
      </button>
    </li>
  )
}
