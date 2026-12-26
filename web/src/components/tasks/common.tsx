// Görevler uygulamasının ortak küçük parçaları.
import { useEffect, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Link } from 'react-router-dom'
import { CalendarClock, ChevronDown, ChevronUp, ChevronsUp, Database, ShieldAlert, X } from 'lucide-react'
import type { Contact } from '../../lib/api'
import { dueLabel, hashHue, isDueSoon, isOverdue, priorityLabel, safeColor } from '../../lib/tasks'
import { Avatar } from '../people'
import { Button, Card, cn } from '../ui'

export function ColorDot({ color, className }: { color?: string; className?: string }) {
  return <span aria-hidden className={cn('inline-block size-2.5 shrink-0 rounded-full', className)} style={{ background: safeColor(color) }} />
}

export function PriorityIcon({ p, className, withLabel }: { p: number; className?: string; withLabel?: boolean }) {
  if (!p) return null
  const Icon = p >= 3 ? ChevronsUp : p === 2 ? ChevronUp : ChevronDown
  const tone = p >= 3 ? 'text-destructive' : p === 2 ? 'text-warning' : 'text-info'
  return (
    <span className={cn('inline-flex items-center gap-0.5 text-xs font-medium', tone, className)} title={`Öncelik: ${priorityLabel(p)}`}>
      <Icon size={15} strokeWidth={2.25} aria-hidden />
      {withLabel ? priorityLabel(p) : <span className="sr-only">Öncelik: {priorityLabel(p)}</span>}
    </span>
  )
}

export function DueBadge({ t, className }: { t: { dueAt: number | null; completedAt: number | null }; className?: string }) {
  if (!t.dueAt) return null
  const over = isOverdue(t)
  const soon = isDueSoon(t)
  return (
    <span className={cn('inline-flex items-center gap-1 whitespace-nowrap rounded px-1 text-xs',
      over ? 'bg-destructive/10 font-medium text-destructive' : soon ? 'text-warning' : t.completedAt ? 'text-muted-foreground line-through' : 'text-muted-foreground', className)}
      title={new Date(t.dueAt * 1000).toLocaleString('tr-TR')}>
      <CalendarClock size={12} aria-hidden />
      {over && <span className="sr-only">Gecikmiş:</span>}
      {dueLabel(t.dueAt)}
    </span>
  )
}

export function LabelChip({ label, onRemove }: { label: string; onRemove?: () => void }) {
  const h = hashHue(label)
  return (
    <span className="inline-flex h-5 max-w-full items-center gap-1 rounded-md px-1.5 text-[11px] font-medium"
      style={{ background: `oklch(0.72 0.12 ${h} / 0.16)`, color: `oklch(0.58 0.13 ${h})` }}>
      <span className="truncate">{label}</span>
      {onRemove && (
        <button type="button" onClick={onRemove} aria-label={`${label} etiketini kaldır`} className="-mr-0.5 rounded-sm opacity-70 hover:opacity-100 cursor-pointer">
          <X size={11} />
        </button>
      )}
    </span>
  )
}

export function AvatarStack({ users, dir, size = 22, max = 3, names }: {
  users: string[]; dir: Map<string, Contact>; size?: number; max?: number; names?: Map<string, string>
}) {
  if (users.length === 0) return null
  const shown = users.slice(0, max)
  const extra = users.length - shown.length
  const label = users.map((u) => names?.get(u) || dir.get(u)?.displayName || u).join(', ')
  return (
    <span className="flex items-center -space-x-1.5" title={label} aria-label={`Atananlar: ${label}`}>
      {shown.map((u) => {
        const c = dir.get(u)
        return (
          <span key={u} className="relative inline-flex rounded-full bg-card ring-2 ring-card">
            <Avatar username={u} name={names?.get(u) || c?.displayName || u} has={!!c?.avatar} size={size} />
          </span>
        )
      })}
      {extra > 0 && (
        <span className="relative grid place-items-center rounded-full bg-muted text-[10px] font-medium text-muted-foreground ring-2 ring-card" style={{ width: size, height: size }}>
          +{extra}
        </span>
      )}
    </span>
  )
}

// Uygulama ekranındaki “yetkin yok” kartıyla aynı görünüm
export function NoAccess() {
  return (
    <div className="grid flex-1 place-items-center py-10">
      <Card className="w-full max-w-sm p-6 text-center">
        <div className="mx-auto mb-4 grid size-12 place-items-center rounded-xl bg-muted"><ShieldAlert size={22} className="text-muted-foreground" /></div>
        <h2 className="text-lg font-semibold">Bu uygulamaya erişimin yok</h2>
        <p className="mt-1.5 text-sm text-muted-foreground">Rolün Görevler uygulamasını kapsamıyor. Gerekiyorsa yöneticinden izin iste.</p>
        <Link to="/" className="mt-5 inline-block"><Button variant="default">Uygulamalara dön</Button></Link>
      </Card>
    </div>
  )
}

export function NotReady({ admin }: { admin?: boolean }) {
  return (
    <div className="grid flex-1 place-items-center py-10">
      <Card className="w-full max-w-sm p-6 text-center">
        <div className="mx-auto mb-4 grid size-12 place-items-center rounded-xl bg-muted"><Database size={22} className="text-muted-foreground" /></div>
        <h2 className="text-lg font-semibold">Çalışma alanı hazır değil</h2>
        <p className="mt-1.5 text-sm text-muted-foreground">
          {admin
            ? 'Görevler, çalışma alanı veritabanında tutulur. Ayarlardan veritabanını seçip kurulumu tamamla.'
            : 'Görevler şu an açılamıyor çünkü çalışma alanı veritabanına ulaşılamıyor. Biraz sonra tekrar dene veya yöneticine haber ver.'}
        </p>
        {admin
          ? <Link to="/ayarlar?sekme=calisma-alani" className="mt-5 inline-block"><Button variant="default">Çalışma alanı ayarları</Button></Link>
          : <Button className="mt-5" onClick={() => window.location.reload()}>Tekrar dene</Button>}
      </Card>
    </div>
  )
}

// Görev ayrıntısı paneli: telefonda alttan açılan tam yükseklikte sayfa, geniş ekranda sağdan panel.
export function Drawer({ open, onClose, label, children }: { open: boolean; onClose: () => void; label: string; children: ReactNode }) {
  useEffect(() => {
    if (!open) return
    const k = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      // Açık bir iç diyalog/menü varsa önce o kapansın
      if (document.querySelectorAll('[role="dialog"]').length > 1) return
      onClose()
    }
    window.addEventListener('keydown', k)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => { window.removeEventListener('keydown', k); document.body.style.overflow = prev }
  }, [open, onClose])
  if (!open) return null
  return createPortal(
    <div className="fixed inset-0 z-40 bg-black/50" onMouseDown={onClose}>
      <div role="dialog" aria-modal aria-label={label} onMouseDown={(e) => e.stopPropagation()}
        className={cn('alt-gir absolute inset-x-0 bottom-0 flex h-[94dvh] flex-col overflow-hidden rounded-t-2xl border bg-popover text-foreground shadow-xl',
          'sm:inset-y-0 sm:left-auto sm:right-0 sm:h-full sm:w-[min(40rem,100vw)] sm:rounded-none sm:border-y-0 sm:border-r-0')}>
        {children}
      </div>
    </div>,
    document.body,
  )
}

export function SectionTitle({ icon, children, action }: { icon?: ReactNode; children: ReactNode; action?: ReactNode }) {
  return (
    <div className="mb-2 flex min-h-8 items-center gap-2">
      {icon && <span className="text-muted-foreground [&_svg]:size-4">{icon}</span>}
      <h3 className="text-sm font-semibold">{children}</h3>
      {action && <div className="ml-auto">{action}</div>}
    </div>
  )
}
