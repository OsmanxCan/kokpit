// Görev ayrıntısı: başlık, açıklama (Markdown), öncelik, bitiş, atananlar, etiketler, yapılacaklar, ekler, yorumlar.
// Her alan ayrı kaydedilir; kayıtlar sıraya alınır ki sürüm (version) numarası hep günceli kullansın.
// Başka biri aynı anda değiştirdiyse (409) üzerine yazılmaz, uyarı gösterilir.
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import {
  ArrowDown, ArrowRightLeft, ArrowUp, CalendarClock, Check, Download, Eye, FileText, Flag, ListChecks, MessageSquare,
  Paperclip, Pencil, Plus, Tag as TagIcon, Trash2, Upload, UsersRound, X,
} from 'lucide-react'
import { levelOf, useMe } from '../../lib/me'
import { bytes, dateTime } from '../../lib/format'
import {
  MAX_ATTACHMENT, errText, fromLocalInput, isConflict, isNotReady, normFull, priorities, safeColor, tasksApi, toLocalInput, useDirectory,
  type ProjectDetail, type TaskComment, type TaskFull, type TaskPatch,
} from '../../lib/tasks'
import { Markdown } from '../Markdown'
import { Avatar } from '../people'
import { Alert, Button, ConfirmButton, ErrorBox, Input, Loading, Menu, Select, Tag, Textarea, cn, toast } from '../ui'
import { ColorDot, DueBadge, LabelChip, SectionTitle } from './common'

export function TaskDetail({ taskId, project, onClose, onChanged, onMove, onDeleted, onNotReady }: {
  taskId: number
  project?: ProjectDetail | null
  onClose: () => void
  onChanged: () => void
  // Panodaki iyimser taşıma (proje görünümündeyken); yoksa doğrudan API çağrılır
  onMove?: (taskId: number, columnId: number) => Promise<boolean>
  onDeleted?: () => void
  onNotReady?: () => void
}) {
  const { me } = useMe()
  const dir = useDirectory()
  const [task, setTask] = useState<TaskFull | null>(null)
  const [proj, setProj] = useState<ProjectDetail | null>(project ?? null)
  const [error, setError] = useState<string | null>(null)
  const [conflict, setConflict] = useState(false)
  const taskRef = useRef<TaskFull | null>(null)
  taskRef.current = task
  const chain = useRef<Promise<unknown>>(Promise.resolve())

  const load = useCallback(async () => {
    try {
      const t = await tasksApi.task(taskId)
      setTask(t)
      setError(null)
      setConflict(false)
      return t
    } catch (e) {
      if (isNotReady(e)) onNotReady?.()
      setError(errText(e))
      return null
    }
  }, [taskId, onNotReady])

  useEffect(() => { setTask(null); setError(null); load() }, [load])

  // Proje bilgisi (üyeler, sütunlar, rol) dışarıdan gelmediyse görevden öğrenilir
  useEffect(() => {
    if (project && (!task || project.id === task.projectId)) { setProj(project); return }
    if (!task) return
    if (proj?.id === task.projectId) return
    tasksApi.project(task.projectId).then(setProj).catch(() => setProj(null))
  }, [project, task, proj?.id])

  const canEdit = !!task?.canEdit
  const isOwner = task?.myRole === 'owner' || proj?.myRole === 'owner' || levelOf(me, 'tasks') === 'manage'
  const memberNames = useMemo(() => new Map((proj?.members ?? []).map((m) => [m.username, m.displayName || m.username])), [proj])

  // Kayıtları sıraya koy: her istek bir öncekinin döndürdüğü sürümle gider
  const save = useCallback((patch: TaskPatch) => {
    const run = async () => {
      const cur = taskRef.current
      if (!cur) return
      try {
        const r = await tasksApi.updateTask(cur.id, { ...patch, version: cur.version })
        const next = normFull({ ...cur, ...r, comments: r.comments ?? cur.comments, attachments: r.attachments ?? cur.attachments, checklist: r.checklist ?? cur.checklist })
        taskRef.current = next
        setTask(next)
        onChanged()
      } catch (e) {
        if (isConflict(e)) setConflict(true)
        else toast.err(errText(e))
      }
    }
    chain.current = chain.current.then(run, run)
    return chain.current
  }, [onChanged])

  // Yapılacaklar / ek / yorum değişince kart sayaçları için listeyi yenile, sürümü sessizce güncelle
  const refreshQuiet = useCallback(async () => {
    onChanged()
    try {
      const t = await tasksApi.task(taskId)
      setTask((cur) => (cur ? { ...cur, version: t.version, updatedAt: t.updatedAt, completedAt: t.completedAt } : t))
    } catch { /* yoksay */ }
  }, [taskId, onChanged])

  const move = async (columnId: number) => {
    if (!task || columnId === task.columnId) return
    const prev = task.columnId
    setTask({ ...task, columnId })
    const viaBoard = onMove && project?.id === task.projectId ? onMove : undefined
    const ok = viaBoard ? await viaBoard(task.id, columnId) : await tasksApi.move(task.id, { columnId }).then(() => true, (e) => { toast.err(errText(e)); return false })
    if (!ok) setTask((t) => (t ? { ...t, columnId: prev } : t))
    else { if (!viaBoard) onChanged(); refreshQuiet() }
  }

  const remove = async () => {
    if (!task) return
    try {
      await tasksApi.deleteTask(task.id)
      toast.ok('Görev silindi')
      onChanged()
      onDeleted?.()
      onClose()
    } catch (e) {
      toast.err(errText(e))
    }
  }

  if (error && !task) {
    return (
      <Frame onClose={onClose} head={<span className="text-sm text-muted-foreground">Görev</span>}>
        <div className="p-5"><ErrorBox>{error}</ErrorBox></div>
      </Frame>
    )
  }
  if (!task) return <Frame onClose={onClose} head={<span className="text-sm text-muted-foreground">Görev</span>}><Loading /></Frame>

  const columns = proj?.columns ?? []
  const col = columns.find((c) => c.id === task.columnId)

  return (
    <Frame onClose={onClose} head={
      <span className="flex min-w-0 items-center gap-2 text-sm text-muted-foreground">
        {proj && <ColorDot color={safeColor(proj.color)} />}
        <span className="truncate">{proj?.name ?? 'Görev'}</span>
        {col && <><span aria-hidden>/</span><span className="truncate">{col.name}</span></>}
      </span>
    }>
      <div className="grid gap-6 p-4 sm:p-6">
        {conflict && (
          <Alert tone="amber" title="Bu görev başka biri tarafından değiştirildi">
            <span className="block">Son değişikliğin kaydedilmedi; üzerine yazmamak için önce güncel hâli yüklenmeli.</span>
            <Button size="sm" className="mt-2" onClick={() => { load() }}>Yeniden yükle</Button>
          </Alert>
        )}
        {!canEdit && (
          <p className="rounded-lg bg-muted/60 px-3 py-2 text-[13px] text-muted-foreground">
            {task.canComment === false ? 'Bu görevi sadece görüntüleyebilirsin.' : 'Bu görevi değiştiremezsin, yorum yazabilirsin.'}
          </p>
        )}

        <Title key={`title-${task.id}`} value={task.title} canEdit={canEdit} onSave={(title) => save({ title })} />

        <dl className="grid grid-cols-[6.25rem_minmax(0,1fr)] gap-x-3 gap-y-3 text-sm sm:grid-cols-[8.5rem_minmax(0,1fr)] sm:gap-x-4">
          <Row icon={<ArrowRightLeft />} label="Sütun">
            {canEdit && columns.length > 0 ? (
              <Select value={task.columnId} onChange={(e) => move(Number(e.target.value))} aria-label="Görevi taşı" className="h-8 w-full sm:w-auto">
                {columns.map((c) => <option key={c.id} value={c.id}>{c.name}{c.isDone ? ' ✓' : ''}</option>)}
              </Select>
            ) : <span>{col?.name ?? '—'}</span>}
          </Row>
          <Row icon={<Flag />} label="Öncelik">
            {canEdit ? (
              <Select value={task.priority} aria-label="Öncelik" className="h-8 w-full sm:w-auto"
                onChange={(e) => { const p = Number(e.target.value); setTask({ ...task, priority: p }); save({ priority: p }) }}>
                {priorities.map((p) => <option key={p.v} value={p.v}>{p.label}</option>)}
              </Select>
            ) : <span>{priorities.find((p) => p.v === task.priority)?.label}</span>}
          </Row>
          <Row icon={<CalendarClock />} label="Bitiş">
            {canEdit ? <DueInput key={`due-${task.id}`} value={task.dueAt} onSave={(dueAt) => save({ dueAt })} />
              : task.dueAt ? <DueBadge t={task} /> : <span className="text-muted-foreground">Yok</span>}
          </Row>
          <Row icon={<UsersRound />} label="Atananlar">
            <Assignees task={task} proj={proj} canEdit={canEdit} dir={dir.byName}
              onChange={(list) => {
                setTask({ ...task, assignees: list.map((u) => ({ username: u, displayName: memberNames.get(u) || u })) })
                save({ assignees: list })
              }} />
          </Row>
          <Row icon={<TagIcon />} label="Etiketler">
            <Labels labels={task.labels} canEdit={canEdit} onChange={(labels) => { setTask({ ...task, labels }); save({ labels }) }} />
          </Row>
        </dl>

        <Description key={`desc-${task.id}`} value={task.description} canEdit={canEdit} onSave={(description) => save({ description })} />

        <Checklist task={task} canEdit={canEdit} setTask={setTask} onChanged={refreshQuiet} />
        <Attachments task={task} canEdit={canEdit} setTask={setTask} onChanged={refreshQuiet} />
        <Comments task={task} me={me.username} isOwner={isOwner} canComment={task.canComment !== false} setTask={setTask} onChanged={refreshQuiet} dir={dir.byName} />

        <div className="grid gap-1 border-t pt-4 text-xs text-muted-foreground">
          <span>Oluşturan: {memberNames.get(task.createdBy) || dir.byName.get(task.createdBy)?.displayName || task.createdBy} · {dateTime(task.createdAt)}</span>
          <span>Son güncelleme: {dateTime(task.updatedAt)}</span>
          {task.completedAt && <span>Tamamlandı: {dateTime(task.completedAt)}</span>}
        </div>
        {canEdit && (
          <div className="flex justify-end pb-2">
            <ConfirmButton variant="ghost" className="text-destructive" confirmText="Silmek için tekrar dokun" onConfirm={remove}><Trash2 size={15} /> Görevi sil</ConfirmButton>
          </div>
        )}
      </div>
    </Frame>
  )
}

function Frame({ onClose, head, children }: { onClose: () => void; head: ReactNode; children: ReactNode }) {
  return (
    <>
      <div className="flex h-12 shrink-0 items-center gap-2 border-b px-4 sm:px-6">
        <div className="min-w-0 flex-1">{head}</div>
        <Button size="icon" variant="ghost" onClick={onClose} aria-label="Kapat"><X size={17} /></Button>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain pb-[env(safe-area-inset-bottom)]">{children}</div>
    </>
  )
}

function Row({ icon, label, children }: { icon: ReactNode; label: string; children: ReactNode }) {
  return (
    <>
      <dt className="flex h-8 items-center gap-2 text-muted-foreground [&_svg]:size-4">{icon}{label}</dt>
      <dd className="flex min-h-8 min-w-0 items-center">{children}</dd>
    </>
  )
}

function Title({ value, canEdit, onSave }: { value: string; canEdit: boolean; onSave: (v: string) => void }) {
  const [v, setV] = useState(value)
  const ref = useRef<HTMLTextAreaElement>(null)
  // Sunucudan yeni değer gelince (ör. yeniden yükleme) taslak güncellenir; yazarken dokunulmaz
  useEffect(() => { if (document.activeElement !== ref.current) setV(value) }, [value])
  useEffect(() => {
    const el = ref.current
    if (el) { el.style.height = 'auto'; el.style.height = `${el.scrollHeight}px` }
  }, [v])
  if (!canEdit) return <h2 className="text-xl font-semibold leading-snug [overflow-wrap:anywhere]">{value}</h2>
  const commit = () => {
    const t = v.trim()
    if (!t) { setV(value); return }
    if (t !== value) onSave(t)
  }
  return (
    <textarea ref={ref} value={v} rows={1} maxLength={200} aria-label="Görev başlığı" onChange={(e) => setV(e.target.value.replace(/\n/g, ' '))}
      onBlur={commit} onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); (e.target as HTMLTextAreaElement).blur() } if (e.key === 'Escape') { e.stopPropagation(); setV(value) } }}
      className="-mx-2 w-[calc(100%+1rem)] resize-none overflow-hidden rounded-md bg-transparent px-2 py-1 text-xl font-semibold leading-snug outline-none hover:bg-accent/50 focus:bg-accent/50 focus-visible:ring-[3px] focus-visible:ring-ring/40" />
  )
}

function DueInput({ value, onSave }: { value: number | null; onSave: (v: number | null) => void }) {
  const [v, setV] = useState(toLocalInput(value))
  const timer = useRef(0)
  const ref = useRef<HTMLInputElement>(null)
  useEffect(() => { if (document.activeElement !== ref.current) setV(toLocalInput(value)) }, [value])
  const commit = (s: string) => {
    window.clearTimeout(timer.current)
    const next = fromLocalInput(s)
    if (next !== value) onSave(next)
  }
  useEffect(() => () => window.clearTimeout(timer.current), [])
  return (
    <span className="flex w-full items-center gap-1 sm:w-auto">
      <Input ref={ref} type="datetime-local" value={v} aria-label="Bitiş tarihi ve saati" className="h-8 min-w-0 flex-1 sm:w-56 sm:flex-none"
        onChange={(e) => { setV(e.target.value); window.clearTimeout(timer.current); const s = e.target.value; timer.current = window.setTimeout(() => commit(s), 1200) }}
        onBlur={(e) => commit(e.target.value)} />
      {v && <Button size="icon" variant="ghost" aria-label="Bitiş tarihini kaldır" onClick={() => { setV(''); commit('') }}><X size={15} /></Button>}
    </span>
  )
}

function Assignees({ task, proj, canEdit, dir, onChange }: {
  task: TaskFull; proj: ProjectDetail | null; canEdit: boolean; dir: Map<string, { avatar: boolean; displayName: string }>; onChange: (list: string[]) => void
}) {
  const current = task.assignees.map((a) => a.username)
  const toggle = (u: string) => onChange(current.includes(u) ? current.filter((x) => x !== u) : [...current, u])
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {task.assignees.length === 0 && !canEdit && <span className="text-muted-foreground">Kimse atanmamış</span>}
      {task.assignees.map((a) => (
        <span key={a.username} className="inline-flex h-7 items-center gap-1.5 rounded-full border bg-background pl-0.5 pr-2 text-[13px]">
          <Avatar username={a.username} name={a.displayName} has={!!dir.get(a.username)?.avatar} size={22} />
          <span className="max-w-[10rem] truncate">{a.displayName || a.username}</span>
          {canEdit && <button onClick={() => toggle(a.username)} aria-label={`${a.displayName || a.username} atamasını kaldır`} className="opacity-60 hover:opacity-100 cursor-pointer"><X size={12} /></button>}
        </span>
      ))}
      {canEdit && proj && (
        <Menu align="start" trigger={(open) => <Button size="sm" variant="ghost" className="h-7 px-2" onClick={open}><Plus size={14} /> {task.assignees.length ? 'Değiştir' : 'Kişi ata'}</Button>}>
          {() => (
            <div className="max-h-64 overflow-y-auto">
              {proj.members.map((m) => {
                const on = current.includes(m.username)
                return (
                  <button key={m.username} role="menuitemcheckbox" aria-checked={on} onClick={() => toggle(m.username)}
                    className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-accent cursor-pointer">
                    <Avatar username={m.username} name={m.displayName} has={!!dir.get(m.username)?.avatar} size={24} />
                    <span className="min-w-0 flex-1 truncate">{m.displayName || m.username}</span>
                    {on && <Check size={15} className="text-foreground" />}
                  </button>
                )
              })}
            </div>
          )}
        </Menu>
      )}
    </div>
  )
}

function Labels({ labels, canEdit, onChange }: { labels: string[]; canEdit: boolean; onChange: (l: string[]) => void }) {
  const [v, setV] = useState('')
  const add = () => {
    const parts = v.split(',').map((s) => s.trim().slice(0, 40)).filter(Boolean)
    const next = [...labels]
    for (const p of parts) if (!next.some((x) => x.toLocaleLowerCase('tr-TR') === p.toLocaleLowerCase('tr-TR'))) next.push(p)
    setV('')
    if (next.length !== labels.length) onChange(next)
  }
  return (
    <div className="flex w-full flex-wrap items-center gap-1.5">
      {labels.length === 0 && !canEdit && <span className="text-muted-foreground">Etiket yok</span>}
      {labels.map((l) => <LabelChip key={l} label={l} onRemove={canEdit ? () => onChange(labels.filter((x) => x !== l)) : undefined} />)}
      {canEdit && (
        <input value={v} onChange={(e) => setV(e.target.value)} placeholder={labels.length ? 'Ekle…' : 'Etiket yaz, Enter'} aria-label="Etiket ekle" maxLength={80}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ',') { e.preventDefault(); add() }
            if (e.key === 'Backspace' && !v && labels.length) onChange(labels.slice(0, -1))
          }}
          onBlur={() => v.trim() && add()}
          className="h-7 min-w-24 flex-1 rounded-md bg-transparent px-1.5 text-[13px] outline-none placeholder:text-muted-foreground focus:bg-accent/50" />
      )}
    </div>
  )
}

function MarkdownEditor({ value, onChange, placeholder, autoFocus, minH = 'min-h-32', label }: {
  value: string; onChange: (v: string) => void; placeholder?: string; autoFocus?: boolean; minH?: string; label: string
}) {
  const [preview, setPreview] = useState(false)
  return (
    <div className="grid gap-1.5">
      <div className="flex items-center gap-1">
        <button type="button" onClick={() => setPreview(false)} aria-pressed={!preview}
          className={cn('h-7 rounded-md px-2 text-xs font-medium cursor-pointer', !preview ? 'bg-muted text-foreground' : 'text-muted-foreground hover:text-foreground')}>
          <Pencil size={12} className="mr-1 inline" />Yaz
        </button>
        <button type="button" onClick={() => setPreview(true)} aria-pressed={preview}
          className={cn('h-7 rounded-md px-2 text-xs font-medium cursor-pointer', preview ? 'bg-muted text-foreground' : 'text-muted-foreground hover:text-foreground')}>
          <Eye size={12} className="mr-1 inline" />Önizleme
        </button>
        <span className="ml-auto text-[11px] text-muted-foreground">Markdown desteklenir</span>
      </div>
      {preview ? (
        <div className={cn('rounded-md border px-3 py-2 text-sm', minH)}>
          {value.trim() ? <Markdown text={value} /> : <span className="text-muted-foreground">Önizlenecek bir şey yok.</span>}
        </div>
      ) : (
        <Textarea value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} autoFocus={autoFocus} aria-label={label} className={minH} />
      )}
    </div>
  )
}

function Description({ value, canEdit, onSave }: { value: string; canEdit: boolean; onSave: (v: string) => Promise<unknown> }) {
  const [editing, setEditing] = useState(false)
  const [v, setV] = useState(value)
  const [busy, setBusy] = useState(false)
  return (
    <section>
      <SectionTitle icon={<FileText />} action={canEdit && !editing && value ? <Button size="sm" variant="ghost" onClick={() => { setV(value); setEditing(true) }}><Pencil size={14} /> Düzenle</Button> : undefined}>
        Açıklama
      </SectionTitle>
      {editing ? (
        <div className="grid gap-2">
          <MarkdownEditor value={v} onChange={setV} autoFocus label="Açıklama" placeholder="Ayrıntılar, bağlantılar, kabul ölçütleri…" minH="min-h-40" />
          <div className="flex justify-end gap-2">
            <Button size="sm" onClick={() => { setEditing(false); setV(value) }}>Vazgeç</Button>
            <Button size="sm" variant="default" loading={busy} onClick={async () => { setBusy(true); await onSave(v); setBusy(false); setEditing(false) }}>Kaydet</Button>
          </div>
        </div>
      ) : value ? (
        <Markdown text={value} className="text-sm" />
      ) : canEdit ? (
        <button onClick={() => { setV(''); setEditing(true) }} className="w-full rounded-lg border border-dashed px-3 py-3 text-left text-sm text-muted-foreground hover:bg-accent/50 cursor-pointer">
          Açıklama ekle…
        </button>
      ) : <p className="text-sm text-muted-foreground">Açıklama yok.</p>}
    </section>
  )
}

type SetTask = React.Dispatch<React.SetStateAction<TaskFull | null>>

function Checklist({ task, canEdit, setTask, onChanged }: { task: TaskFull; canEdit: boolean; setTask: SetTask; onChanged: () => void }) {
  const items = task.checklist
  const done = items.filter((i) => i.done).length
  const [text, setText] = useState('')
  const [editing, setEditing] = useState<number | null>(null)
  const [editText, setEditText] = useState('')
  const [busy, setBusy] = useState(false)
  const patchItems = (fn: (l: TaskFull['checklist']) => TaskFull['checklist']) => setTask((t) => (t ? { ...t, checklist: fn(t.checklist) } : t))

  const add = async () => {
    const v = text.trim()
    if (!v) return
    setBusy(true)
    try {
      const it = await tasksApi.addCheck(task.id, v)
      patchItems((l) => [...l, it])
      setText('')
      onChanged()
    } catch (e) { toast.err(errText(e)) } finally { setBusy(false) }
  }
  const toggle = async (id: number, d: boolean) => {
    patchItems((l) => l.map((i) => (i.id === id ? { ...i, done: d } : i)))
    try { await tasksApi.updateCheck(id, { done: d }); onChanged() } catch (e) {
      patchItems((l) => l.map((i) => (i.id === id ? { ...i, done: !d } : i)))
      toast.err(errText(e))
    }
  }
  const saveText = async (id: number) => {
    const v = editText.trim()
    setEditing(null)
    const cur = items.find((i) => i.id === id)
    if (!cur || !v || v === cur.text) return
    patchItems((l) => l.map((i) => (i.id === id ? { ...i, text: v } : i)))
    try { await tasksApi.updateCheck(id, { text: v }) } catch (e) {
      patchItems((l) => l.map((i) => (i.id === id ? { ...i, text: cur.text } : i)))
      toast.err(errText(e))
    }
  }
  const del = async (id: number) => {
    const prev = items
    patchItems((l) => l.filter((i) => i.id !== id))
    try { await tasksApi.deleteCheck(id); onChanged() } catch (e) { patchItems(() => prev); toast.err(errText(e)) }
  }
  // position = maddenin yeni sıra numarası (0'dan başlar); sunucu diğerlerini kaydırır
  const swap = async (i: number, j: number) => {
    const a = items[i]
    if (!a || !items[j]) return
    const prev = items
    patchItems((l) => {
      const n = [...l]
      n.splice(i, 1)
      n.splice(j, 0, a)
      return n.map((x, k) => ({ ...x, position: k }))
    })
    try { await tasksApi.updateCheck(a.id, { position: j }) } catch (e) { patchItems(() => prev); toast.err(errText(e)) }
  }

  return (
    <section>
      <SectionTitle icon={<ListChecks />} action={items.length > 0 ? <span className="text-xs tabular-nums text-muted-foreground">{done}/{items.length}</span> : undefined}>Yapılacaklar</SectionTitle>
      {items.length > 0 && (
        <div className="mb-2 h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden>
          <div className="h-full rounded-full bg-success transition-[width]" style={{ width: `${(done / items.length) * 100}%` }} />
        </div>
      )}
      <ul className="grid gap-0.5">
        {items.map((it, i) => (
          <li key={it.id} className="group flex items-center gap-2 rounded-md px-1 py-1 hover:bg-accent/40">
            <input type="checkbox" checked={it.done} disabled={!canEdit} onChange={(e) => toggle(it.id, e.target.checked)}
              aria-label={it.text} className="size-4 shrink-0 cursor-pointer accent-[var(--success)]" />
            {editing === it.id ? (
              <Input autoFocus value={editText} maxLength={300} onChange={(e) => setEditText(e.target.value)} onBlur={() => saveText(it.id)} className="h-8"
                onKeyDown={(e) => { if (e.key === 'Enter') (e.target as HTMLInputElement).blur(); if (e.key === 'Escape') { e.stopPropagation(); setEditing(null) } }} aria-label="Maddeyi düzenle" />
            ) : (
              <span onClick={() => { if (canEdit) { setEditing(it.id); setEditText(it.text) } }}
                className={cn('min-w-0 flex-1 text-sm [overflow-wrap:anywhere]', it.done && 'text-muted-foreground line-through', canEdit && 'cursor-text')}>{it.text}</span>
            )}
            {canEdit && editing !== it.id && (
              <span className="flex shrink-0 items-center opacity-100 sm:opacity-0 sm:group-hover:opacity-100 sm:group-focus-within:opacity-100">
                <Button size="icon" variant="ghost" className="size-7" aria-label="Yukarı" disabled={i === 0} onClick={() => swap(i, i - 1)}><ArrowUp size={14} /></Button>
                <Button size="icon" variant="ghost" className="size-7" aria-label="Aşağı" disabled={i === items.length - 1} onClick={() => swap(i, i + 1)}><ArrowDown size={14} /></Button>
                <Button size="icon" variant="ghost" className="size-7" aria-label="Maddeyi sil" onClick={() => del(it.id)}><Trash2 size={14} /></Button>
              </span>
            )}
          </li>
        ))}
      </ul>
      {items.length === 0 && !canEdit && <p className="text-sm text-muted-foreground">Madde yok.</p>}
      {canEdit && (
        <form className="mt-2 flex gap-2" onSubmit={(e) => { e.preventDefault(); add() }}>
          <Input value={text} maxLength={300} onChange={(e) => setText(e.target.value)} placeholder="Madde ekle" aria-label="Yeni madde" className="h-8" />
          <Button type="submit" size="sm" loading={busy} disabled={!text.trim()}><Plus size={14} /> Ekle</Button>
        </form>
      )}
    </section>
  )
}

const isImage = (mime: string) => /^image\/(png|jpe?g|gif|webp)$/i.test(mime)

function Attachments({ task, canEdit, setTask, onChanged }: { task: TaskFull; canEdit: boolean; setTask: SetTask; onChanged: () => void }) {
  const input = useRef<HTMLInputElement>(null)
  const [uploading, setUploading] = useState(0)
  const pick = async (files: FileList | null) => {
    if (!files) return
    for (const f of Array.from(files)) {
      if (f.size > MAX_ATTACHMENT) { toast.err(`${f.name}: dosya 20 MB'tan büyük.`); continue }
      setUploading((n) => n + 1)
      try {
        const a = await tasksApi.uploadAttachment(task.id, f)
        setTask((t) => (t ? { ...t, attachments: [...t.attachments, a] } : t))
        onChanged()
      } catch (e) { toast.err(`${f.name}: ${errText(e)}`) } finally { setUploading((n) => n - 1) }
    }
    if (input.current) input.current.value = ''
  }
  const del = async (id: number) => {
    try {
      await tasksApi.deleteAttachment(id)
      setTask((t) => (t ? { ...t, attachments: t.attachments.filter((a) => a.id !== id) } : t))
      onChanged()
    } catch (e) { toast.err(errText(e)) }
  }
  return (
    <section>
      <SectionTitle icon={<Paperclip />} action={canEdit ? (
        <>
          <input ref={input} type="file" multiple hidden onChange={(e) => pick(e.target.files)} />
          <Button size="sm" variant="ghost" loading={uploading > 0} onClick={() => input.current?.click()}><Upload size={14} /> Dosya ekle</Button>
        </>
      ) : undefined}>Ekler</SectionTitle>
      {task.attachments.length === 0 ? <p className="text-sm text-muted-foreground">{canEdit ? 'Dosya yok. En fazla 20 MB.' : 'Dosya yok.'}</p> : (
        <ul className="grid gap-2 sm:grid-cols-2">
          {task.attachments.map((a) => {
            const url = `/api/attachments/${a.id}`
            return (
              <li key={a.id} className="flex items-center gap-3 rounded-lg border p-2">
                <a href={url} target="_blank" rel="noopener noreferrer" className="grid size-10 shrink-0 place-items-center overflow-hidden rounded-md bg-muted">
                  {isImage(a.mime) ? <img src={url} alt="" loading="lazy" className="size-full object-cover" /> : <FileText size={18} className="text-muted-foreground" />}
                </a>
                <span className="grid min-w-0 flex-1 leading-tight">
                  <a href={url} target="_blank" rel="noopener noreferrer" className="truncate text-sm font-medium hover:underline" title={a.filename}>{a.filename}</a>
                  <span className="text-xs text-muted-foreground">{bytes(a.size)} · {dateTime(a.createdAt)}</span>
                </span>
                <a href={url} download={a.filename} aria-label={`${a.filename} indir`} className="inline-flex size-8 items-center justify-center rounded-md hover:bg-accent"><Download size={15} /></a>
                {canEdit && <ConfirmButton size="sm" variant="ghost" confirmText="Sil?" aria-label={`${a.filename} sil`} onConfirm={() => del(a.id)} className="px-2"><Trash2 size={15} /></ConfirmButton>}
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}

function Comments({ task, me, isOwner, canComment, setTask, onChanged, dir }: {
  task: TaskFull; me: string; isOwner: boolean; canComment: boolean; setTask: SetTask; onChanged: () => void; dir: Map<string, { avatar: boolean; displayName: string }>
}) {
  const [body, setBody] = useState('')
  const [busy, setBusy] = useState(false)
  const send = async () => {
    const v = body.trim()
    if (!v) return
    setBusy(true)
    try {
      const c = await tasksApi.addComment(task.id, v)
      setTask((t) => (t ? { ...t, comments: [...t.comments, c] } : t))
      setBody('')
      onChanged()
    } catch (e) { toast.err(errText(e)) } finally { setBusy(false) }
  }
  return (
    <section>
      <SectionTitle icon={<MessageSquare />} action={task.comments.length ? <span className="text-xs text-muted-foreground">{task.comments.length}</span> : undefined}>Yorumlar</SectionTitle>
      {task.comments.length === 0 && <p className="mb-3 text-sm text-muted-foreground">Henüz yorum yok.</p>}
      <ul className="mb-4 grid gap-4">
        {task.comments.map((c) => (
          <CommentItem key={c.id} c={c} mine={c.author === me} canDelete={c.author === me || isOwner} dir={dir}
            onSaved={(n) => setTask((t) => (t ? { ...t, comments: t.comments.map((x) => (x.id === n.id ? n : x)) } : t))}
            onDeleted={() => { setTask((t) => (t ? { ...t, comments: t.comments.filter((x) => x.id !== c.id) } : t)); onChanged() }} />
        ))}
      </ul>
      {canComment && (
        <div className="grid gap-2">
          <MarkdownEditor value={body} onChange={setBody} placeholder="Yorum yaz…" minH="min-h-20" label="Yeni yorum" />
          <div className="flex justify-end"><Button size="sm" variant="default" loading={busy} disabled={!body.trim()} onClick={send}>Gönder</Button></div>
        </div>
      )}
    </section>
  )
}

function CommentItem({ c, mine, canDelete, dir, onSaved, onDeleted }: {
  c: TaskComment; mine: boolean; canDelete: boolean; dir: Map<string, { avatar: boolean; displayName: string }>
  onSaved: (c: TaskComment) => void; onDeleted: () => void
}) {
  const [editing, setEditing] = useState(false)
  const [v, setV] = useState(c.body)
  const [busy, setBusy] = useState(false)
  const name = c.authorName || dir.get(c.author)?.displayName || c.author
  const save = async () => {
    if (!v.trim()) return
    setBusy(true)
    try {
      const n = await tasksApi.updateComment(c.id, v.trim())
      onSaved({ ...c, ...n, body: n.body ?? v.trim(), editedAt: n.editedAt ?? Math.floor(Date.now() / 1000) })
      setEditing(false)
    } catch (e) { toast.err(errText(e)) } finally { setBusy(false) }
  }
  const del = async () => {
    try { await tasksApi.deleteComment(c.id); onDeleted() } catch (e) { toast.err(errText(e)) }
  }
  return (
    <li className="flex gap-3">
      <Avatar username={c.author} name={name} has={!!dir.get(c.author)?.avatar} size={30} />
      <div className="grid min-w-0 flex-1 gap-1">
        <div className="flex flex-wrap items-baseline gap-x-2 text-sm">
          <span className="font-medium">{name}</span>
          {mine && <Tag>sen</Tag>}
          <span className="text-xs text-muted-foreground">{dateTime(c.createdAt)}{c.editedAt ? ' · düzenlendi' : ''}</span>
          {!editing && (mine || canDelete) && (
            <span className="ml-auto flex gap-0.5">
              {mine && <Button size="icon" variant="ghost" className="size-7" aria-label="Yorumu düzenle" onClick={() => { setV(c.body); setEditing(true) }}><Pencil size={13} /></Button>}
              {canDelete && <ConfirmButton size="sm" variant="ghost" className="h-7 px-2" confirmText="Sil?" aria-label="Yorumu sil" onConfirm={del}><Trash2 size={13} /></ConfirmButton>}
            </span>
          )}
        </div>
        {editing ? (
          <div className="grid gap-2">
            <MarkdownEditor value={v} onChange={setV} autoFocus minH="min-h-20" label="Yorumu düzenle" />
            <div className="flex justify-end gap-2">
              <Button size="sm" onClick={() => setEditing(false)}>Vazgeç</Button>
              <Button size="sm" variant="default" loading={busy} onClick={save}>Kaydet</Button>
            </div>
          </div>
        ) : <div className="rounded-lg bg-muted/50 px-3 py-2"><Markdown text={c.body} className="text-sm" /></div>}
      </div>
    </li>
  )
}
