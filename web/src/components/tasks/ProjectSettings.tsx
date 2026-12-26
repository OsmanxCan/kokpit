// Proje oluşturma ve proje ayarları (genel, üyeler, sütunlar, arşiv/silme).
import { useEffect, useMemo, useState } from 'react'
import { ArrowDown, ArrowUp, Check, Plus, Trash2, UserPlus } from 'lucide-react'
import { levelOf, useMe } from '../../lib/me'
import {
  errText, projectColors, roleLabel, safeColor, tasksApi, useDirectory,
  type ProjectDetail, type ProjectMember, type ProjectRole, type ProjectSummary, type TaskItem,
} from '../../lib/tasks'
import { Avatar } from '../people'
import { Alert, Button, ConfirmButton, Dialog, ErrorBox, Field, Input, Select, Switch, Tabs, Tag, Textarea, cn, toast } from '../ui'

function ColorPicker({ value, onChange }: { value: string; onChange: (c: string) => void }) {
  return (
    <div className="flex flex-wrap gap-2" role="radiogroup" aria-label="Proje rengi">
      {projectColors.map((c) => (
        <button key={c} type="button" role="radio" aria-checked={value === c} aria-label={c} onClick={() => onChange(c)}
          className={cn('grid size-8 place-items-center rounded-full ring-offset-2 ring-offset-background transition-shadow cursor-pointer', value === c && 'ring-2 ring-ring')}
          style={{ background: c }}>
          {value === c && <Check size={14} className="text-white drop-shadow" />}
        </button>
      ))}
    </div>
  )
}

export function NewProjectDialog({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: (p: ProjectSummary) => void }) {
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [color, setColor] = useState(projectColors[0])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  useEffect(() => { if (open) { setName(''); setDescription(''); setColor(projectColors[Math.floor(Math.random() * projectColors.length)]); setError(null) } }, [open])

  const submit = async () => {
    if (!name.trim()) return setError('Proje adı gerekli.')
    setBusy(true)
    try {
      const p = await tasksApi.createProject({ name: name.trim(), description: description.trim(), color })
      toast.ok('Proje oluşturuldu')
      onCreated(p)
    } catch (e) {
      setError(errText(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onClose={onClose} title="Yeni proje" description="“Yapılacak”, “Yapılıyor” ve “Tamamlandı” sütunlarıyla başlar; sonra değiştirebilirsin."
      footer={<><Button onClick={onClose}>Vazgeç</Button><Button variant="default" loading={busy} onClick={submit}>Oluştur</Button></>}>
      <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); submit() }}>
        {error && <ErrorBox>{error}</ErrorBox>}
        <Field label="Ad"><Input autoFocus value={name} maxLength={100} onChange={(e) => setName(e.target.value)} placeholder="Ör. Web sitesi yenileme" /></Field>
        <Field label="Açıklama (isteğe bağlı)"><Textarea value={description} onChange={(e) => setDescription(e.target.value)} className="min-h-16" /></Field>
        <div className="grid gap-2"><span className="text-sm font-medium">Renk</span><ColorPicker value={color} onChange={setColor} /></div>
        <button type="submit" hidden />
      </form>
    </Dialog>
  )
}

type Sekme = 'genel' | 'uyeler' | 'sutunlar' | 'diger'

export function ProjectSettingsDialog({ open, onClose, project, tasks, onChanged, onDeleted }: {
  open: boolean; onClose: () => void; project: ProjectDetail; tasks: TaskItem[]
  onChanged: () => void; onDeleted: () => void
}) {
  const [tab, setTab] = useState<Sekme>('genel')
  useEffect(() => { if (open) setTab('genel') }, [open])
  return (
    <Dialog open={open} onClose={onClose} title="Proje ayarları" description={project.name} wide>
      <div className="grid gap-5">
        <Tabs value={tab} onChange={setTab} items={[
          { id: 'genel', label: 'Genel' },
          { id: 'uyeler', label: 'Üyeler' },
          { id: 'sutunlar', label: 'Sütunlar' },
          { id: 'diger', label: 'Arşiv / Sil' },
        ]} />
        {tab === 'genel' && <General project={project} onChanged={onChanged} />}
        {tab === 'uyeler' && <Members project={project} onChanged={onChanged} onLeft={onDeleted} />}
        {tab === 'sutunlar' && <Columns project={project} tasks={tasks} onChanged={onChanged} />}
        {tab === 'diger' && <Danger project={project} onChanged={onChanged} onDeleted={onDeleted} />}
      </div>
    </Dialog>
  )
}

function General({ project, onChanged }: { project: ProjectDetail; onChanged: () => void }) {
  const [name, setName] = useState(project.name)
  const [description, setDescription] = useState(project.description)
  const [color, setColor] = useState(safeColor(project.color))
  const [busy, setBusy] = useState(false)
  const dirty = name !== project.name || description !== project.description || color !== safeColor(project.color)
  const save = async () => {
    if (!name.trim()) return toast.err('Proje adı boş olamaz.')
    setBusy(true)
    try {
      await tasksApi.updateProject(project.id, { name: name.trim(), description, color })
      toast.ok('Kaydedildi')
      onChanged()
    } catch (e) {
      toast.err(errText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="grid gap-4">
      <Field label="Ad"><Input value={name} maxLength={100} onChange={(e) => setName(e.target.value)} /></Field>
      <Field label="Açıklama"><Textarea value={description} onChange={(e) => setDescription(e.target.value)} className="min-h-20" /></Field>
      <div className="grid gap-2"><span className="text-sm font-medium">Renk</span><ColorPicker value={color} onChange={setColor} /></div>
      <div className="flex justify-end"><Button variant="default" disabled={!dirty} loading={busy} onClick={save}>Kaydet</Button></div>
    </div>
  )
}

function Members({ project, onChanged, onLeft }: { project: ProjectDetail; onChanged: () => void; onLeft: () => void }) {
  const { me } = useMe()
  const dir = useDirectory()
  const [list, setList] = useState<ProjectMember[]>(project.members)
  const [pick, setPick] = useState('')
  const [manual, setManual] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => setList(project.members), [project.members])

  const owners = list.filter((m) => m.role === 'owner').length
  const candidates = useMemo(() => (dir.list ?? []).filter((c) => !list.some((m) => m.username === c.username)), [dir.list, list])
  const dirty = JSON.stringify(list.map((m) => [m.username, m.role])) !== JSON.stringify(project.members.map((m) => [m.username, m.role]))

  const add = (username: string) => {
    const u = username.trim()
    if (!u || list.some((m) => m.username === u)) return
    const c = dir.byName.get(u)
    setList((l) => [...l, { username: u, displayName: c?.displayName || u, role: 'editor' }])
    setPick('')
    setManual('')
  }
  const setRole = (u: string, role: ProjectRole) => setList((l) => l.map((m) => (m.username === u ? { ...m, role } : m)))
  const remove = (u: string) => setList((l) => l.filter((m) => m.username !== u))

  const save = async () => {
    if (owners < 1) return toast.err('Projede en az bir sahip kalmalı.')
    setBusy(true)
    try {
      await tasksApi.setMembers(project.id, list.map((m) => ({ username: m.username, role: m.role })))
      toast.ok('Üyeler kaydedildi')
      // Kendini çıkaran (yönetici değilse) projeyi artık göremez: listeye dön
      if (!list.some((m) => m.username === me.username) && levelOf(me, 'tasks') !== 'manage') onLeft()
      else onChanged()
    } catch (e) {
      toast.err(errText(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="grid gap-4">
      <ul className="divide-y rounded-lg border">
        {list.map((m) => {
          const c = dir.byName.get(m.username)
          const lastOwner = m.role === 'owner' && owners === 1
          return (
            <li key={m.username} className="flex flex-wrap items-center gap-3 px-3 py-2.5">
              <Avatar username={m.username} name={m.displayName || c?.displayName} has={!!c?.avatar} size={32} />
              <span className="grid min-w-[9rem] flex-1 leading-tight">
                <span className="flex items-center gap-1.5 truncate text-sm font-medium">
                  <span className="truncate">{m.displayName || c?.displayName || m.username}</span>
                  {m.username === me.username && <Tag>sen</Tag>}
                </span>
                <span className="truncate text-xs text-muted-foreground">@{m.username}</span>
              </span>
              <span className="ml-auto flex items-center gap-1">
                <Select value={m.role} onChange={(e) => setRole(m.username, e.target.value as ProjectRole)} aria-label={`${m.username} rolü`} className="h-8"
                  disabled={lastOwner}>
                  {(Object.keys(roleLabel) as ProjectRole[]).map((r) => <option key={r} value={r}>{roleLabel[r]}</option>)}
                </Select>
                <Button size="icon" variant="ghost" aria-label={`${m.username} üyesini çıkar`} disabled={lastOwner} onClick={() => remove(m.username)}
                  title={lastOwner ? 'Projede en az bir sahip kalmalı' : 'Çıkar'}>
                  <Trash2 size={15} />
                </Button>
              </span>
            </li>
          )
        })}
      </ul>

      <div className="grid gap-2">
        <span className="text-sm font-medium">Üye ekle</span>
        {dir.list ? (
          candidates.length === 0 ? <p className="text-[13px] text-muted-foreground">Eklenebilecek başka kullanıcı yok.</p> : (
            <div className="flex gap-2">
              <Select value={pick} onChange={(e) => setPick(e.target.value)} className="min-w-0 flex-1" aria-label="Eklenecek kişi">
                <option value="">Kişi seç…</option>
                {candidates.map((c) => <option key={c.username} value={c.username}>{c.displayName || c.username} (@{c.username})</option>)}
              </Select>
              <Button disabled={!pick} onClick={() => add(pick)}><UserPlus size={15} /> Ekle</Button>
            </div>
          )
        ) : dir.error ? (
          <>
            <p className="text-[13px] text-muted-foreground">Kişi listesi açılamadı ({dir.error}). Kullanıcı adını yazarak ekleyebilirsin.</p>
            <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); add(manual) }}>
              <Input value={manual} onChange={(e) => setManual(e.target.value)} placeholder="kullanici_adi" aria-label="Kullanıcı adı" autoCapitalize="off" />
              <Button type="submit" disabled={!manual.trim()}><UserPlus size={15} /> Ekle</Button>
            </form>
          </>
        ) : <p className="text-[13px] text-muted-foreground">Kişiler yükleniyor…</p>}
        <p className="text-[13px] text-muted-foreground">Sahip: ayarları ve üyeleri yönetir. Düzenleyen: görev ekler ve düzenler. Görüntüleyen: sadece görür ve yorum yapar.</p>
      </div>

      {owners < 1 && <Alert tone="amber">Projede en az bir sahip kalmalı.</Alert>}
      <div className="flex justify-end gap-2">
        {dirty && <Button onClick={() => setList(project.members)}>Geri al</Button>}
        <Button variant="default" disabled={!dirty || owners < 1} loading={busy} onClick={save}>Kaydet</Button>
      </div>
    </div>
  )
}

function Columns({ project, tasks, onChanged }: { project: ProjectDetail; tasks: TaskItem[]; onChanged: () => void }) {
  const cols = project.columns
  const [names, setNames] = useState<Record<number, string>>({})
  const [newName, setNewName] = useState('')
  const [busy, setBusy] = useState(false)
  const [deleting, setDeleting] = useState<number | null>(null)
  const [moveTo, setMoveTo] = useState<number>(0)
  useEffect(() => setNames(Object.fromEntries(cols.map((c) => [c.id, c.name]))), [cols])

  const count = (id: number) => tasks.filter((t) => t.columnId === id).length
  const run = async (fn: () => Promise<unknown>, ok?: string) => {
    setBusy(true)
    try {
      await fn()
      if (ok) toast.ok(ok)
      onChanged()
      return true
    } catch (e) {
      toast.err(errText(e))
      return false
    } finally {
      setBusy(false)
    }
  }
  const rename = (id: number) => {
    const n = (names[id] ?? '').trim()
    const c = cols.find((x) => x.id === id)
    if (!c || n === c.name) return
    if (!n) { setNames((s) => ({ ...s, [id]: c.name })); return }
    run(() => tasksApi.updateColumn(id, { name: n }))
  }
  // Sıralama: position = sütunun yeni sıra numarası (0'dan başlar); sunucu diğerlerini kaydırır
  const swap = (i: number, j: number) => {
    const a = cols[i]
    if (!a || !cols[j]) return
    run(() => tasksApi.updateColumn(a.id, { position: j }))
  }
  const add = () => {
    const n = newName.trim()
    if (!n) return
    run(() => tasksApi.addColumn(project.id, { name: n }), 'Sütun eklendi').then((ok) => ok && setNewName(''))
  }
  const startDelete = (id: number) => {
    setDeleting(id)
    setMoveTo(cols.find((c) => c.id !== id)?.id ?? 0)
  }
  const del = cols.find((c) => c.id === deleting)

  return (
    <div className="grid gap-4">
      <ul className="divide-y rounded-lg border">
        {cols.map((c, i) => (
          <li key={c.id} className="grid gap-2 px-3 py-2.5">
            <div className="flex items-center gap-2">
              <Input value={names[c.id] ?? c.name} maxLength={60} aria-label="Sütun adı" className="h-8 min-w-0 flex-1"
                onChange={(e) => setNames((s) => ({ ...s, [c.id]: e.target.value }))}
                onBlur={() => rename(c.id)} onKeyDown={(e) => { if (e.key === 'Enter') (e.target as HTMLInputElement).blur() }} />
              <Button size="icon" variant="ghost" aria-label="Yukarı taşı" disabled={busy || i === 0} onClick={() => swap(i, i - 1)}><ArrowUp size={15} /></Button>
              <Button size="icon" variant="ghost" aria-label="Aşağı taşı" disabled={busy || i === cols.length - 1} onClick={() => swap(i, i + 1)}><ArrowDown size={15} /></Button>
              <Button size="icon" variant="ghost" aria-label="Sütunu sil" disabled={busy || cols.length <= 1} onClick={() => startDelete(c.id)}><Trash2 size={15} /></Button>
            </div>
            <div className="flex items-center gap-2 text-[13px] text-muted-foreground">
              <Switch checked={c.isDone} disabled={busy} label="Tamamlanan sütun" onChange={(v) => run(() => tasksApi.updateColumn(c.id, { isDone: v }))} />
              <span>Bu sütundaki görevler tamamlanmış sayılır</span>
              <span className="ml-auto whitespace-nowrap">{count(c.id)} görev</span>
            </div>
          </li>
        ))}
      </ul>
      <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); add() }}>
        <Input value={newName} maxLength={60} onChange={(e) => setNewName(e.target.value)} placeholder="Yeni sütun adı" aria-label="Yeni sütun adı" />
        <Button type="submit" disabled={busy || !newName.trim()}><Plus size={15} /> Ekle</Button>
      </form>

      {del && (
        <div className="grid gap-3 rounded-lg border border-destructive/30 p-4" role="group" aria-label="Sütunu sil">
          <p className="text-sm font-medium">“{del.name}” sütunu silinecek.</p>
          {count(del.id) > 0 ? (
            <Field label={`Bu sütundaki ${count(del.id)} görev nereye taşınsın?`}>
              <Select value={moveTo} onChange={(e) => setMoveTo(Number(e.target.value))}>
                {cols.filter((c) => c.id !== del.id).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </Select>
            </Field>
          ) : <p className="text-[13px] text-muted-foreground">Bu sütunda görev yok.</p>}
          <div className="flex justify-end gap-2">
            <Button onClick={() => setDeleting(null)}>Vazgeç</Button>
            <Button variant="destructive" loading={busy} disabled={count(del.id) > 0 && !moveTo}
              onClick={() => run(() => tasksApi.deleteColumn(del.id, count(del.id) > 0 ? moveTo : undefined), 'Sütun silindi').then((ok) => ok && setDeleting(null))}>
              Sütunu sil
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}

function Danger({ project, onChanged, onDeleted }: { project: ProjectDetail; onChanged: () => void; onDeleted: () => void }) {
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState(false)
  const archive = async () => {
    setBusy(true)
    try {
      await tasksApi.updateProject(project.id, { archived: !project.archived })
      toast.ok(project.archived ? 'Proje arşivden çıkarıldı' : 'Proje arşivlendi')
      onChanged()
    } catch (e) {
      toast.err(errText(e))
    } finally {
      setBusy(false)
    }
  }
  const remove = async () => {
    setBusy(true)
    try {
      await tasksApi.deleteProject(project.id)
      toast.ok('Proje silindi')
      onDeleted()
    } catch (e) {
      toast.err(errText(e))
      setBusy(false)
    }
  }
  return (
    <div className="grid gap-6">
      <div className="grid gap-2">
        <h3 className="text-sm font-semibold">{project.archived ? 'Arşivden çıkar' : 'Arşivle'}</h3>
        <p className="text-[13px] text-muted-foreground">
          {project.archived ? 'Proje tekrar proje listesinde görünür.' : 'Arşivlenen proje listede gizlenir; görevler ve yorumlar silinmez, istediğin zaman geri alabilirsin.'}
        </p>
        <div><ConfirmButton loading={busy} onConfirm={archive}>{project.archived ? 'Arşivden çıkar' : 'Projeyi arşivle'}</ConfirmButton></div>
      </div>
      <div className="grid gap-2 rounded-lg border border-destructive/30 p-4">
        <h3 className="text-sm font-semibold text-destructive">Projeyi sil</h3>
        <p className="text-[13px] text-muted-foreground">Bütün görevler, yorumlar ve ekler kalıcı olarak silinir. Bu işlem geri alınamaz. Onaylamak için proje adını yaz: <b className="font-medium text-foreground">{project.name}</b></p>
        <Input value={confirm} onChange={(e) => setConfirm(e.target.value)} aria-label="Onay için proje adı" autoComplete="off" />
        <div><Button variant="destructive" disabled={confirm !== project.name} loading={busy} onClick={remove}><Trash2 size={15} /> Kalıcı olarak sil</Button></div>
      </div>
    </div>
  )
}
