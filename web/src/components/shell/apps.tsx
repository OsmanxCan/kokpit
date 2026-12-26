// Uygulama kaydı: ana ekran, dock ve pencere başlığı aynı listeyi kullanır.
import {
  Activity, ArrowUpCircle, Bell, BrickWall, Boxes, Clapperboard, Code2, Contact, Cpu, Database, Folder, FolderOpen, Globe, Images,
  LayoutDashboard, ListFilter, MessagesSquare, NotebookPen, Radar, Rocket, ScrollText, Server, Settings, ShieldCheck, SquareKanban,
  SquareTerminal, Search, type LucideIcon,
} from 'lucide-react'
import type { AppKey } from '../../lib/desktop'
import { cn } from '../ui'

export interface AppDef { id: AppKey; to: string; name: string; desc: string; icon: LucideIcon; hue: number | null }

export const appDefs: Record<AppKey, AppDef> = {
  server: { id: 'server', to: '/sunucu', name: 'Sunucu', desc: 'Durum, siteler, deploy ve güvenlik', icon: Server, hue: 70 },
  fener: { id: 'fener', to: '/fener', name: 'Dosya Feneri', desc: 'Diskte ne, nerede, ne kadar yer kaplıyor', icon: Search, hue: 45 },
  chat: { id: 'chat', to: '/sohbet', name: 'Sohbet', desc: 'Birebir ve grup mesajlaşma', icon: MessagesSquare, hue: 145 },
  files: { id: 'files', to: '/dosyalarim', name: 'Dosyalarım', desc: 'Kişisel dosyalar ve paylaşım', icon: Folder, hue: 220 },
  code: { id: 'code', to: '/kod', name: 'Kod', desc: 'Metin ve kod düzenleyici', icon: Code2, hue: 190 },
  notes: { id: 'notes', to: '/notlar', name: 'Notlar', desc: 'Markdown notlar ve klasörler', icon: NotebookPen, hue: 85 },
  tasks: { id: 'tasks', to: '/gorevler', name: 'Görevler', desc: 'Projeler ve Kanban', icon: SquareKanban, hue: 300 },
  gallery: { id: 'gallery', to: '/galeri', name: 'Galeri', desc: 'Fotoğraflar ve albümler', icon: Images, hue: 20 },
  media: { id: 'media', to: '/medya', name: 'Medya', desc: 'Video ve müzik', icon: Clapperboard, hue: 340 },
  database: { id: 'database', to: '/veritabanlari', name: 'Veritabanları', desc: 'MySQL, MariaDB ve PostgreSQL', icon: Database, hue: 250 },
  contacts: { id: 'contacts', to: '/kisiler', name: 'Kişiler', desc: 'Ekipteki herkes', icon: Contact, hue: 160 },
  settings: { id: 'settings', to: '/ayarlar', name: 'Ayarlar', desc: 'Profil, güvenlik ve sistem', icon: Settings, hue: null },
}

// Sunucu uygulamasının iç menüsü (sadece Sunucu penceresinde görünür)
export const serverNav: { label: string; items: { to: string; label: string; icon: LucideIcon }[] }[] = [
  { label: 'İzleme', items: [
    { to: '/sunucu', label: 'Genel bakış', icon: LayoutDashboard },
    { to: '/sistem', label: 'Sistem', icon: Cpu },
    { to: '/uptime', label: 'Uptime', icon: Activity },
  ] },
  { label: 'Yönetim', items: [
    { to: '/projeler', label: 'Projeler', icon: Boxes },
    { to: '/siteler', label: 'Siteler', icon: Globe },
    { to: '/deploy', label: 'Deploy', icon: Rocket },
    { to: '/dosyalar', label: 'Sunucu dosyaları', icon: FolderOpen },
    { to: '/terminal', label: 'Terminal', icon: SquareTerminal },
  ] },
  { label: 'Güvenlik', items: [
    { to: '/guvenlik', label: 'Güvenlik', icon: ShieldCheck },
    { to: '/firewall', label: 'Firewall', icon: BrickWall },
    { to: '/saldirilar', label: 'Saldırılar', icon: Radar },
    { to: '/log-kurallari', label: 'Log kuralları', icon: ListFilter },
    { to: '/bildirimler', label: 'Bildirimler', icon: Bell },
    { to: '/kayitlar', label: 'İşlem kayıtları', icon: ScrollText },
  ] },
  { label: 'Sistem', items: [
    { to: '/guncellemeler', label: 'Güncellemeler', icon: ArrowUpCircle },
  ] },
]

const serverPaths = serverNav.flatMap((g) => g.items.map((i) => i.to))

// Adresten açık uygulamayı bulur ('/' ana ekrandır → null)
export function appForPath(path: string): AppKey | null {
  if (path === '/' || path === '') return null
  if (serverPaths.includes(path)) return 'server'
  for (const d of Object.values(appDefs)) if (path === d.to || path.startsWith(d.to + '/')) return d.id
  return null
}

export const serverPageTitle = (path: string) => serverNav.flatMap((g) => g.items).find((i) => i.to === path)?.label

// Uygulama simgesi: web/public/ikon/<id>.svg (elle çizilmiş, derinlikli simgeler)
export function AppIcon({ app, className }: { app: AppDef; className?: string }) {
  return (
    <img src={`/ikon/${app.id}.svg`} alt="" draggable={false}
      className={cn('shrink-0 select-none drop-shadow-[0_4px_10px_rgb(0_0_0/0.22)]', className)} />
  )
}
