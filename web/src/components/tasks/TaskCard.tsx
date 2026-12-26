// Panodaki görev kartının görünümü (sürükleme mantığı Board.tsx'te).
import { forwardRef, type HTMLAttributes } from 'react'
import { CheckCircle2, ListChecks, MessageSquare, Paperclip } from 'lucide-react'
import type { Contact } from '../../lib/api'
import type { TaskItem } from '../../lib/tasks'
import { cn } from '../ui'
import { AvatarStack, DueBadge, LabelChip, PriorityIcon } from './common'

export const TaskCard = forwardRef<HTMLDivElement, HTMLAttributes<HTMLDivElement> & {
  t: TaskItem; people: Map<string, Contact>; names?: Map<string, string>; overlay?: boolean; placeholder?: boolean
}>(function TaskCard({ t, people, names, overlay, placeholder, className, ...rest }, ref) {
  const cl = t.checklist
  return (
    <div ref={ref} {...rest}
      className={cn('group relative grid gap-2 rounded-lg border bg-card p-3 text-left shadow-xs outline-none transition-[box-shadow,opacity]',
        'focus-visible:ring-[3px] focus-visible:ring-ring/40 hover:border-foreground/20',
        overlay && 'rotate-[1.5deg] cursor-grabbing shadow-lg ring-1 ring-ring/30',
        placeholder && 'opacity-40', className)}>
      <div className="flex items-start gap-2">
        {!!t.completedAt && <CheckCircle2 size={15} className="mt-0.5 shrink-0 text-success" aria-label="Tamamlandı" />}
        <span className={cn('min-w-0 flex-1 text-sm font-medium leading-snug [overflow-wrap:anywhere]', !!t.completedAt && 'text-muted-foreground')}>{t.title}</span>
        <PriorityIcon p={t.priority} className="shrink-0" />
      </div>
      {t.labels.length > 0 && (
        <div className="flex flex-wrap gap-1">{t.labels.slice(0, 4).map((l) => <LabelChip key={l} label={l} />)}{t.labels.length > 4 && <span className="text-[11px] text-muted-foreground">+{t.labels.length - 4}</span>}</div>
      )}
      {(t.dueAt || cl.total > 0 || t.comments > 0 || t.attachments > 0 || t.assignees.length > 0) && (
        <div className="flex items-center gap-2.5 text-xs text-muted-foreground">
          <DueBadge t={t} className="-ml-1" />
          {cl.total > 0 && (
            <span className={cn('inline-flex items-center gap-1', cl.done === cl.total && 'text-success')} title="Yapılacaklar">
              <ListChecks size={13} aria-hidden />{cl.done}/{cl.total}
            </span>
          )}
          {t.comments > 0 && <span className="inline-flex items-center gap-1" title="Yorum"><MessageSquare size={12} aria-hidden />{t.comments}</span>}
          {t.attachments > 0 && <span className="inline-flex items-center gap-1" title="Ek"><Paperclip size={12} aria-hidden />{t.attachments}</span>}
          <span className="ml-auto"><AvatarStack users={t.assignees} dir={people} names={names} size={22} /></span>
        </div>
      )}
    </div>
  )
})
