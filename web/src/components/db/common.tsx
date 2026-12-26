// Veritabanı ekranlarında ortak küçük parçalar.
import { Check, ChevronLeft, Copy, Lock } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { engineLabel, type Conn, type Engine } from '../../lib/db'
import { Alert, Button, cn, Dialog, Tag, toast } from '../ui'

export async function copyText(text: string) {
  try {
    if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(text)
    else {
      // http üzerinden açılan panellerde Clipboard API yok
      const ta = document.createElement('textarea')
      ta.value = text
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      ta.remove()
    }
    toast.ok('Kopyalandı')
  } catch {
    toast.err('Kopyalanamadı, metni elle seç')
  }
}

export function CopyButton({ text, label = 'Kopyala' }: { text: string; label?: string }) {
  const [done, setDone] = useState(false)
  return (
    <Button size="sm" variant="ghost" aria-label={label} title={label} onClick={async () => { await copyText(text); setDone(true); window.setTimeout(() => setDone(false), 1500) }}>
      {done ? <Check size={14} /> : <Copy size={14} />} <span className="hidden sm:inline">{label}</span>
    </Button>
  )
}

export function Code({ children, className, copy, wrap }: { children: string; className?: string; copy?: boolean; wrap?: boolean }) {
  const pre = <pre className={cn('min-w-0 flex-1 overflow-auto p-3 font-mono text-xs leading-5', wrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre', className)}>{children}</pre>
  if (!copy) return <div className="flex rounded-lg border bg-muted/50">{pre}</div>
  return (
    <div className="flex items-start rounded-lg border bg-muted/50">
      {pre}
      <div className="shrink-0 p-1.5"><CopyButton text={children} /></div>
    </div>
  )
}

export function EngineTag({ engine }: { engine: Engine }) {
  return <Tag tone={engine === 'postgres' ? 'mavi' : 'soluk'}>{engineLabel[engine]}</Tag>
}

export function ReadOnlyTag({ conn }: { conn?: Conn }) {
  return <Tag tone="amber"><Lock size={11} /> {conn?.roleLimited ? 'Sadece görüntüleme' : 'Sadece okuma'}</Tag>
}

export function ReadOnlyNote({ conn, children }: { conn: Conn; children?: ReactNode }) {
  if (!conn.readOnly) return null
  if (conn.roleLimited) return (
    <Alert tone="amber" title="Görüntüleme yetkin var">
      Rolün bu uygulamada veri değiştirmeye izin vermiyor: tabloları gezebilir, okuma sorguları çalıştırabilir ve dışa aktarabilirsin. Düzenleme yetkisi için yöneticine başvur.
    </Alert>
  )
  return (
    <Alert tone="amber" title="Bu bağlantı sadece okuma modunda">
      {children ?? 'Veri değiştiren işlemler kapalı. Değiştirmek için bağlantı ayarlarından “Sadece okuma”yı kapat.'}
    </Alert>
  )
}

// mysqldump / pg_dump / mysql / psql kurulu değilse gösterilir
export function MissingTool({ open, onClose, tool, hint, error }: { open: boolean; onClose: () => void; tool: string; hint: string; error?: string }) {
  return (
    <Dialog open={open} onClose={onClose} title={`${tool} kurulu değil`}
      description={error || `Bu işlem için sunucuda ${tool} aracı gerekiyor. Aşağıdaki komutla kurabilirsin, ardından sayfayı yenile.`}
      footer={<Button onClick={onClose}>Tamam</Button>}>
      <Code copy wrap>{hint}</Code>
      <p className="mt-3 text-[13px] text-muted-foreground">Komutu Kokpit'in Terminal sayfasında çalıştırabilirsin.</p>
    </Dialog>
  )
}

export function BackButton({ onClick, children, className }: { onClick: () => void; children: ReactNode; className?: string }) {
  return (
    <button type="button" onClick={onClick}
      className={cn('-ml-1 inline-flex h-8 min-w-0 items-center gap-1 rounded-md px-1.5 text-sm text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer', className)}>
      <ChevronLeft size={16} className="shrink-0" />
      <span className="truncate">{children}</span>
    </button>
  )
}
