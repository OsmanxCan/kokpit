// Görevler: projeler, Kanban panosu ve liste görünümü (0.8).
// Adres: /gorevler, /gorevler?proje=<id>, /gorevler?gorev=<id> (bildirimlerden gelen bağlantılar).
import { useCallback, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { isAdmin, levelOf, useMe } from '../lib/me'
import { levelRank } from '../lib/api'
import { Drawer, NoAccess, NotReady } from '../components/tasks/common'
import { Home } from '../components/tasks/Home'
import { ProjectView, type ProjectCtx } from '../components/tasks/ProjectView'
import { TaskDetail } from '../components/tasks/TaskDetail'

const idParam = (v: string | null) => {
  const n = Number(v)
  return Number.isInteger(n) && n > 0 ? n : 0
}

export default function Tasks() {
  const { me } = useMe()
  const level = levelOf(me, 'tasks')
  const [sp, setSp] = useSearchParams()
  const proje = idParam(sp.get('proje'))
  const gorev = idParam(sp.get('gorev'))
  const [tick, setTick] = useState(0)
  const [notReady, setNotReady] = useState(false)
  const [ctx, setCtx] = useState<ProjectCtx | null>(null)

  const bump = useCallback(() => setTick((t) => t + 1), [])
  const markNotReady = useCallback(() => setNotReady(true), [])
  const register = useCallback((c: ProjectCtx | null) => setCtx(c), [])

  const setParams = useCallback((next: { proje?: number; gorev?: number }, replace = false) => {
    const p = new URLSearchParams()
    if (next.proje) p.set('proje', String(next.proje))
    if (next.gorev) p.set('gorev', String(next.gorev))
    setSp(p, { replace })
  }, [setSp])

  const openProject = useCallback((id: number) => setParams({ proje: id }), [setParams])
  const openTask = useCallback((id: number) => setParams({ proje: proje || undefined, gorev: id }), [setParams, proje])
  const closeTask = useCallback(() => setParams({ proje: proje || undefined }), [setParams, proje])

  // Ayrıntıdaki değişiklikler: proje açıksa sadece görev listesi, değilse ana ekran yenilenir
  const onTaskChanged = useCallback(() => {
    if (proje && ctx) ctx.refresh()
    else bump()
  }, [proje, ctx, bump])

  if (levelRank[level] < levelRank.view) return <NoAccess />
  if (notReady || (me.workspace && !me.workspace.ready)) return <NotReady admin={isAdmin(me)} />

  const projectCtx = proje && ctx?.project.id === proje ? ctx : null

  return (
    <div className="flex min-w-0 flex-1 flex-col">
      {proje ? (
        <ProjectView id={proje} tick={tick} onBack={() => setParams({})} onOpenTask={openTask} onNotReady={markNotReady} register={register} />
      ) : (
        <Home canCreate={levelRank[level] >= levelRank.edit} tick={tick} onOpenProject={openProject} onOpenTask={openTask} onNotReady={markNotReady} />
      )}
      <Drawer open={!!gorev} onClose={closeTask} label="Görev ayrıntısı">
        {gorev > 0 && (
          <TaskDetail key={gorev} taskId={gorev} project={projectCtx?.project ?? null}
            onClose={closeTask} onChanged={onTaskChanged} onMove={projectCtx?.moveToEnd} onNotReady={markNotReady} />
        )}
      </Drawer>
    </div>
  )
}
