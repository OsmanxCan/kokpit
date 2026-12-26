// Galeri ve Medya'nın ortak durum ekranları: erişim yok, çalışma alanı hazır değil, boş liste.
import { useRef, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { Database, ShieldAlert } from 'lucide-react'
import { Button, Card } from '../ui'

export function NoAccess({ app }: { app: string }) {
  return (
    <div className="grid flex-1 place-items-center py-10">
      <Card className="w-full max-w-sm p-6 text-center">
        <div className="mx-auto mb-4 grid size-12 place-items-center rounded-xl bg-muted"><ShieldAlert size={22} className="text-muted-foreground" /></div>
        <h2 className="text-lg font-semibold">Bu uygulamaya erişimin yok</h2>
        <p className="mt-1.5 text-sm text-muted-foreground">Rolün {app} uygulamasını kapsamıyor. Gerekiyorsa yöneticinden izin iste.</p>
        <Link to="/" className="mt-5 inline-block"><Button variant="default">Uygulamalara dön</Button></Link>
      </Card>
    </div>
  )
}

export function NotReady({ app, admin }: { app: string; admin: boolean }) {
  return (
    <div className="grid flex-1 place-items-center py-10">
      <Card className="w-full max-w-sm p-6 text-center">
        <div className="mx-auto mb-4 grid size-12 place-items-center rounded-xl bg-muted"><Database size={22} className="text-muted-foreground" /></div>
        <h2 className="text-lg font-semibold">{app} şu an kullanılamıyor</h2>
        <p className="mt-1.5 text-sm text-muted-foreground">
          {admin
            ? 'Çalışma alanı veritabanı hazır değil ya da ulaşılamıyor. Ayarlar → Çalışma alanı bölümünden durumu kontrol et.'
            : 'Çalışma alanı veritabanına şu an ulaşılamıyor. Biraz sonra tekrar dene; sorun sürerse yöneticine haber ver.'}
        </p>
        <div className="mt-5 flex justify-center gap-2">
          <Button onClick={() => window.location.reload()}>Tekrar dene</Button>
          {admin && <Link to="/ayarlar?sekme=calisma-alani"><Button variant="default">Çalışma alanı</Button></Link>}
        </div>
      </Card>
    </div>
  )
}

export function EmptyState({ icon, title, children, action }: { icon: ReactNode; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="mx-auto flex max-w-sm flex-col items-center px-4 py-14 text-center">
      <div className="mb-4 grid size-14 place-items-center rounded-2xl bg-muted text-muted-foreground">{icon}</div>
      <h2 className="text-base font-semibold">{title}</h2>
      {children && <div className="mt-1.5 text-sm text-muted-foreground">{children}</div>}
      {action && <div className="mt-5 flex flex-wrap justify-center gap-2">{action}</div>}
    </div>
  )
}

// Telefonda basılı tutma: parmak kaydırılırsa (sayfa kaydırma) iptal olur.
// Basılı tutma tetiklendiyse ardından gelen tıklama yutulur (wasLong()).
export function useLongPress(onLong: () => void, ms = 450) {
  const r = useRef({ timer: 0, sx: 0, sy: 0, fired: false })
  const cb = useRef(onLong)
  cb.current = onLong
  return {
    wasLong: () => { const f = r.current.fired; r.current.fired = false; return f },
    handlers: {
      onTouchStart: (e: React.TouchEvent) => {
        const s = r.current
        s.fired = false
        s.sx = e.touches[0].clientX; s.sy = e.touches[0].clientY
        window.clearTimeout(s.timer)
        s.timer = window.setTimeout(() => { s.fired = true; navigator.vibrate?.(15); cb.current() }, ms)
      },
      onTouchMove: (e: React.TouchEvent) => {
        const s = r.current
        if (Math.abs(e.touches[0].clientX - s.sx) > 8 || Math.abs(e.touches[0].clientY - s.sy) > 8) window.clearTimeout(s.timer)
      },
      onTouchEnd: () => { window.clearTimeout(r.current.timer) },
      onTouchCancel: () => { window.clearTimeout(r.current.timer) },
      onContextMenu: (e: React.MouseEvent) => { if (r.current.fired || 'ontouchstart' in window) e.preventDefault() },
    },
  }
}
