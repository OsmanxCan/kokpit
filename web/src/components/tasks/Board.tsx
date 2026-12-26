// Kanban panosu: sütunlar yatay kaydırılır (telefonda her sütuna yaslanır), kartlar @dnd-kit ile sürüklenir.
// Dokunmatikte basılı tutunca sürükleme başlar; kısa dokunuş ve kaydırma normal çalışır. Klavyeyle: Boşluk ile tut, oklarla taşı, Boşluk ile bırak.
import { useMemo, useRef, useState, type KeyboardEvent } from 'react'
import {
  DndContext, DragOverlay, KeyboardSensor, MouseSensor, TouchSensor, closestCorners, useDroppable, useSensor, useSensors,
  type Announcements, type DragEndEvent, type DragOverEvent, type DragStartEvent, type UniqueIdentifier,
} from '@dnd-kit/core'
import { SortableContext, arrayMove, sortableKeyboardCoordinates, useSortable, verticalListSortingStrategy } from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import { CheckCircle2, Plus, X } from 'lucide-react'
import type { Contact } from '../../lib/api'
import type { TaskColumn, TaskItem } from '../../lib/tasks'
import { Button, Input, cn } from '../ui'
import { TaskCard } from './TaskCard'

type Containers = Record<string, number[]>
const colKey = (id: number) => `col-${id}`
const colIdOf = (key: string) => Number(key.slice(4))

export interface BoardProps {
  columns: TaskColumn[]
  tasks: TaskItem[]
  canEdit: boolean
  dir: Map<string, Contact>
  names: Map<string, string>
  onOpen: (id: number) => void
  // aboveId: bırakılan yerin hemen üstündeki görev, belowId: hemen altındaki
  onMove: (taskId: number, columnId: number, aboveId?: number, belowId?: number) => void
  onCreate: (columnId: number, title: string) => Promise<boolean>
}

export default function Board({ columns, tasks, canEdit, dir, names, onOpen, onMove, onCreate }: BoardProps) {
  const byId = useMemo(() => new Map(tasks.map((t) => [t.id, t])), [tasks])
  const grouped = useMemo<Containers>(() => {
    const g: Containers = {}
    for (const c of columns) g[colKey(c.id)] = []
    for (const t of [...tasks].sort((a, b) => a.position - b.position || a.id - b.id)) g[colKey(t.columnId)]?.push(t.id)
    return g
  }, [columns, tasks])

  // Sürükleme sırasında yerel sıra; bırakınca üst bileşenin iyimser güncellemesine devredilir
  const [drag, setDrag] = useState<Containers | null>(null)
  const [activeId, setActiveId] = useState<number | null>(null)
  const startRef = useRef<{ col: string; above?: number; below?: number } | null>(null)
  const items = drag ?? grouped

  const sensors = useSensors(
    useSensor(MouseSensor, { activationConstraint: { distance: 6 } }),
    useSensor(TouchSensor, { activationConstraint: { delay: 220, tolerance: 8 } }),
    useSensor(KeyboardSensor, {
      coordinateGetter: sortableKeyboardCoordinates,
      // Enter kartı açar; sürükleme sadece Boşluk ile başlar
      keyboardCodes: { start: ['Space'], cancel: ['Escape'], end: ['Space', 'Enter'] },
    }),
  )

  const find = (id: UniqueIdentifier, c: Containers = items): string | undefined => {
    if (typeof id === 'string' && id in c) return id
    return Object.keys(c).find((k) => c[k].includes(id as number))
  }

  const colName = (key?: string) => columns.find((c) => colKey(c.id) === key)?.name ?? ''
  const announcements: Announcements = {
    onDragStart: ({ active }) => `${byId.get(active.id as number)?.title ?? 'Görev'} tutuldu.`,
    onDragOver: ({ active, over }) => over ? `${byId.get(active.id as number)?.title ?? 'Görev'}, ${colName(find(over.id))} sütununda.` : undefined,
    onDragEnd: ({ active, over }) => over ? `${byId.get(active.id as number)?.title ?? 'Görev'} ${colName(find(over.id))} sütununa bırakıldı.` : 'Görev bırakıldı.',
    onDragCancel: () => 'Taşıma iptal edildi.',
  }

  const onDragStart = ({ active }: DragStartEvent) => {
    const id = active.id as number
    const col = find(id, grouped)
    if (!col) return
    const list = grouped[col]
    const i = list.indexOf(id)
    startRef.current = { col, above: list[i - 1], below: list[i + 1] }
    setActiveId(id)
    setDrag(Object.fromEntries(Object.entries(grouped).map(([k, v]) => [k, [...v]])))
    navigator.vibrate?.(10)
  }

  const onDragOver = ({ active, over }: DragOverEvent) => {
    if (!over) return
    setDrag((cur) => {
      if (!cur) return cur
      const from = find(active.id, cur)
      const to = find(over.id, cur)
      if (!from || !to || from === to) return cur
      const fromList = cur[from].filter((x) => x !== active.id)
      const toList = [...cur[to]]
      let idx = typeof over.id === 'string' ? toList.length : toList.indexOf(over.id as number)
      if (idx < 0) idx = toList.length
      // İmleç hedef kartın alt yarısındaysa kartın altına yerleştir
      const r = active.rect.current.translated
      if (typeof over.id !== 'string' && r && r.top > over.rect.top + over.rect.height / 2) idx += 1
      toList.splice(idx, 0, active.id as number)
      return { ...cur, [from]: fromList, [to]: toList }
    })
  }

  const finish = () => {
    setDrag(null)
    setActiveId(null)
    startRef.current = null
  }

  const onDragEnd = ({ active, over }: DragEndEvent) => {
    const cur = drag
    const start = startRef.current
    if (!cur || !over || !start) return finish()
    const id = active.id as number
    const col = find(id, cur)
    if (!col) return finish()
    let list = cur[col]
    const overCol = find(over.id, cur)
    if (overCol === col && typeof over.id !== 'string') {
      const from = list.indexOf(id)
      const to = list.indexOf(over.id as number)
      if (from !== to && to >= 0) list = arrayMove(list, from, to)
    }
    const i = list.indexOf(id)
    const above = list[i - 1]
    const below = list[i + 1]
    if (col !== start.col || above !== start.above || below !== start.below) {
      onMove(id, colIdOf(col), above, below)
    }
    finish()
  }

  const active = activeId != null ? byId.get(activeId) : undefined

  return (
    <DndContext sensors={sensors} collisionDetection={closestCorners} autoScroll={{ acceleration: 5, threshold: { x: 0.15, y: 0.2 } }} onDragStart={onDragStart} onDragOver={onDragOver} onDragEnd={onDragEnd} onDragCancel={finish}
      accessibility={{
        announcements,
        screenReaderInstructions: { draggable: 'Görevi taşımak için Boşluk tuşuna bas, ok tuşlarıyla taşı, bırakmak için tekrar Boşluk, iptal için Escape. Açmak için Enter.' },
      }}>
      <div className={cn('-mx-4 flex gap-3 overflow-x-auto px-4 pb-4 lg:-mx-6 lg:px-6 [scrollbar-width:thin]',
        drag ? 'snap-none' : 'snap-x snap-mandatory scroll-px-4 lg:scroll-px-6')}>
        {columns.map((c) => (
          <Column key={c.id} col={c} ids={items[colKey(c.id)] ?? []} byId={byId} canEdit={canEdit} dir={dir} names={names}
            onOpen={onOpen} onCreate={onCreate} dragging={!!drag} />
        ))}
        <div className="w-1 shrink-0" aria-hidden />
      </div>
      <DragOverlay dropAnimation={{ duration: 180, easing: 'ease-out' }}>
        {active ? <TaskCard t={active} people={dir} names={names} overlay className="h-full" /> : null}
      </DragOverlay>
    </DndContext>
  )
}

function Column({ col, ids, byId, canEdit, dir, names, onOpen, onCreate, dragging }: {
  col: TaskColumn; ids: number[]; byId: Map<number, TaskItem>; canEdit: boolean; dir: Map<string, Contact>; names: Map<string, string>
  onOpen: (id: number) => void; onCreate: (columnId: number, title: string) => Promise<boolean>; dragging: boolean
}) {
  const { setNodeRef, isOver } = useDroppable({ id: colKey(col.id), disabled: !canEdit })
  return (
    <section aria-label={`${col.name} sütunu`}
      className="flex w-[calc(100vw-3.5rem)] max-w-[20rem] shrink-0 snap-start flex-col rounded-xl bg-muted/50 sm:w-72">
      <header className="flex items-center gap-2 px-3 pb-1 pt-3">
        {col.isDone && <CheckCircle2 size={14} className="text-success" aria-label="Tamamlanan sütun" />}
        <h3 className="truncate text-sm font-semibold">{col.name}</h3>
        <span className="rounded-full bg-background px-1.5 text-xs tabular-nums text-muted-foreground">{ids.length}</span>
      </header>
      <SortableContext id={colKey(col.id)} items={ids} strategy={verticalListSortingStrategy}>
        <div ref={setNodeRef} className={cn('flex min-h-16 flex-1 flex-col gap-2 rounded-lg p-2 transition-colors', isOver && dragging && 'bg-accent/60')}>
          {ids.map((id) => {
            const t = byId.get(id)
            return t ? <SortableCard key={id} t={t} disabled={!canEdit} dir={dir} names={names} onOpen={onOpen} /> : null
          })}
          {ids.length === 0 && !dragging && <p className="py-4 text-center text-xs text-muted-foreground">Görev yok</p>}
        </div>
      </SortableContext>
      {canEdit && <QuickAdd onCreate={(title) => onCreate(col.id, title)} />}
    </section>
  )
}

function SortableCard({ t, disabled, dir, names, onOpen }: { t: TaskItem; disabled: boolean; dir: Map<string, Contact>; names: Map<string, string>; onOpen: (id: number) => void }) {
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({ id: t.id, disabled })
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Enter' && !isDragging) { e.preventDefault(); onOpen(t.id); return }
    listeners?.onKeyDown?.(e)
  }
  return (
    <TaskCard ref={setNodeRef} t={t} people={dir} names={names} placeholder={isDragging}
      {...attributes} {...listeners} onKeyDown={onKeyDown}
      role="button" tabIndex={0} aria-roledescription="sürüklenebilir görev" aria-label={t.title}
      onClick={() => onOpen(t.id)}
      className={cn('select-none', disabled ? 'cursor-pointer' : 'cursor-grab active:cursor-grabbing')}
      style={{ transform: CSS.Translate.toString(transform), transition, touchAction: 'manipulation', WebkitTouchCallout: 'none' }} />
  )
}

function QuickAdd({ onCreate }: { onCreate: (title: string) => Promise<boolean> }) {
  const [open, setOpen] = useState(false)
  const [title, setTitle] = useState('')
  const [busy, setBusy] = useState(false)
  const submit = async () => {
    const v = title.trim()
    if (!v) return
    setBusy(true)
    const ok = await onCreate(v)
    setBusy(false)
    if (ok) setTitle('')
  }
  if (!open) {
    return (
      <button onClick={() => setOpen(true)} className="m-2 mt-0 flex h-9 items-center gap-1.5 rounded-md px-2 text-sm text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
        <Plus size={15} /> Görev ekle
      </button>
    )
  }
  return (
    <form className="grid gap-2 p-2 pt-0" onSubmit={(e) => { e.preventDefault(); submit() }}>
      <Input autoFocus value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} placeholder="Görev başlığı" aria-label="Yeni görev başlığı"
        onKeyDown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); setOpen(false); setTitle('') } }} className="bg-background" />
      <div className="flex gap-2">
        <Button type="submit" size="sm" variant="default" loading={busy} disabled={!title.trim()}>Ekle</Button>
        <Button type="button" size="icon" variant="ghost" aria-label="Kapat" onClick={() => { setOpen(false); setTitle('') }}><X size={15} /></Button>
      </div>
    </form>
  )
}
