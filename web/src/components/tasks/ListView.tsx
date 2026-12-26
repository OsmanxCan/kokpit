// Liste görünümü: sütunlara göre gruplanmış, bitiş tarihine veya önceliğe göre sıralanabilir.
import { useMemo, useState } from 'react'
import { CheckCircle2, ListChecks, MessageSquare, Paperclip } from 'lucide-react'
import type { Contact } from '../../lib/api'
import type { TaskColumn, TaskItem } from '../../lib/tasks'
import { Card, Select, cn } from '../ui'
import { AvatarStack, DueBadge, LabelChip, PriorityIcon } from './common'

type Sort = 'manual' | 'due' | 'priority'
const SORT_KEY = 'kokpit-gorev-siralama'

export function ListView({ columns, tasks, dir, names, onOpen }: {
  columns: TaskColumn[]; tasks: TaskItem[]; dir: Map<string, Contact>; names: Map<string, string>; onOpen: (id: number) => void
}) {
  const [sort, setSort] = useState<Sort>(() => (localStorage.getItem(SORT_KEY) as Sort) || 'manual')
  const change = (s: Sort) => { setSort(s); localStorage.setItem(SORT_KEY, s) }

  const groups = useMemo(() => {
    const cmp = (a: TaskItem, b: TaskItem) => {
      if (sort === 'due') {
        if (!a.dueAt !== !b.dueAt) return a.dueAt ? -1 : 1
        if (a.dueAt && b.dueAt && a.dueAt !== b.dueAt) return a.dueAt - b.dueAt
      } else if (sort === 'priority' && a.priority !== b.priority) {
        return b.priority - a.priority
      }
      return a.position - b.position || a.id - b.id
    }
    return columns.map((c) => ({ col: c, items: tasks.filter((t) => t.columnId === c.id).sort(cmp) }))
  }, [columns, tasks, sort])

  return (
    <div className="grid gap-4">
      <div className="flex items-center justify-end gap-2 text-sm">
        <label htmlFor="gorev-sirala" className="text-muted-foreground">Sırala</label>
        <Select id="gorev-sirala" value={sort} onChange={(e) => change(e.target.value as Sort)} className="h-8">
          <option value="manual">Panodaki sıra</option>
          <option value="due">Bitiş tarihi</option>
          <option value="priority">Öncelik</option>
        </Select>
      </div>
      {groups.map(({ col, items }) => (
        <section key={col.id} aria-label={col.name}>
          <h3 className="mb-2 flex items-center gap-2 px-1 text-sm font-semibold">
            {col.isDone && <CheckCircle2 size={14} className="text-success" aria-hidden />}
            {col.name}
            <span className="text-xs font-normal text-muted-foreground">{items.length}</span>
          </h3>
          {items.length === 0 ? (
            <p className="rounded-xl border border-dashed px-4 py-3 text-xs text-muted-foreground">Görev yok</p>
          ) : (
            <Card className="overflow-hidden">
              <ul className="divide-y">
                {items.map((t) => (
                  <li key={t.id}>
                    <button onClick={() => onOpen(t.id)} className="flex w-full items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-accent/50 cursor-pointer">
                      <span className="grid w-4 shrink-0 place-items-center">
                        {t.completedAt ? <CheckCircle2 size={15} className="text-success" aria-label="Tamamlandı" /> : <PriorityIcon p={t.priority} />}
                      </span>
                      <span className="grid min-w-0 flex-1 gap-1">
                        <span className={cn('truncate text-sm', !!t.completedAt && 'text-muted-foreground line-through')}>{t.title}</span>
                        {(t.labels.length > 0 || t.dueAt || t.checklist.total > 0 || t.comments > 0 || t.attachments > 0) && (
                          <span className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 text-xs text-muted-foreground">
                            <DueBadge t={t} className="-ml-1" />
                            {t.checklist.total > 0 && <span className="inline-flex items-center gap-1"><ListChecks size={13} aria-hidden />{t.checklist.done}/{t.checklist.total}</span>}
                            {t.comments > 0 && <span className="inline-flex items-center gap-1"><MessageSquare size={12} aria-hidden />{t.comments}</span>}
                            {t.attachments > 0 && <span className="inline-flex items-center gap-1"><Paperclip size={12} aria-hidden />{t.attachments}</span>}
                            {t.labels.slice(0, 3).map((l) => <LabelChip key={l} label={l} />)}
                          </span>
                        )}
                      </span>
                      <AvatarStack users={t.assignees} dir={dir} names={names} size={22} />
                    </button>
                  </li>
                ))}
              </ul>
            </Card>
          )}
        </section>
      ))}
    </div>
  )
}
