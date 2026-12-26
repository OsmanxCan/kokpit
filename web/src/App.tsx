import { lazy, Suspense, useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import { BrowserRouter, Link, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { ShieldAlert } from 'lucide-react'
import { api, setUnauthorizedHandler, type ApiError, type Me } from './lib/api'
import { closeApp, inApp, openInApp, sessionExpired } from './lib/app'
import { Layout } from './components/Layout'
import { Button, Card, Loading, Toaster } from './components/ui'
import { MeProvider, can, isAdmin, useMe } from './lib/me'
import { DesktopProvider } from './lib/desktop'
import { onNotificationOpen } from './lib/pwa'
import { Share } from './pages/Share'
import { Fener } from './pages/Fener'
import type { AppId } from './lib/api'
import { Login } from './pages/Login'
import { Overview } from './pages/Overview'
import { System } from './pages/System'
import { Projects } from './pages/Projects'
import { Sites } from './pages/Sites'
import { Security } from './pages/Security'
import { Alerts } from './pages/Alerts'
import { Audit } from './pages/Audit'
import { Updates } from './pages/Updates'
import { Settings } from './pages/Settings'
import { Uptime } from './pages/Uptime'
import { Firewall } from './pages/Firewall'
import { Attacks } from './pages/Attacks'
import { Files } from './pages/Files'
import { Deploy } from './pages/Deploy'
import { LogRules } from './pages/LogRules'
import { Databases } from './pages/Databases'
import { Apps } from './pages/Apps'
import { Contacts } from './pages/Contacts'
import { Invite } from './pages/Invite'
import { UploadPanel } from './components/UploadPanel'
import { ChatRuntime } from './components/chat/ChatRuntime'

// xterm büyük olduğu için terminal sayfası ayrı yüklenir
const Terminal = lazy(() => import('./pages/Terminal').then((m) => ({ default: m.Terminal })))
// Notlar ve Görevler ayrı parçalar olarak yüklenir (Markdown editörü, Kanban)
const Notes = lazy(() => import('./pages/Notes'))
const Tasks = lazy(() => import('./pages/Tasks'))
// Kişisel dosyalar, kod editörü, galeri ve medya (0.9)
const MyFiles = lazy(() => import('./pages/MyFiles'))
const Code = lazy(() => import('./pages/Code'))
const Gallery = lazy(() => import('./pages/Gallery'))
const Media = lazy(() => import('./pages/Media'))
// Sohbet (1.0)
const Chat = lazy(() => import('./pages/Chat'))


// Yetkisiz sayfa: API de 403 döndürür; bu ekran sadece kullanıcıya nedenini nazikçe söyler.
function NoAccess({ admin }: { admin?: boolean }) {
  return (
    <div className="grid flex-1 place-items-center py-10">
      <Card className="w-full max-w-sm p-6 text-center">
        <div className="mx-auto mb-4 grid size-12 place-items-center rounded-xl bg-muted"><ShieldAlert size={22} className="text-muted-foreground" /></div>
        <h2 className="text-lg font-semibold">{admin ? 'Bu sayfa için yönetici yetkisi gerekir' : 'Bu uygulamaya erişimin yok'}</h2>
        <p className="mt-1.5 text-sm text-muted-foreground">
          {admin ? 'Sunucu sayfalarını sadece Yönetici rolündeki kullanıcılar açabilir.' : 'Rolün bu uygulamayı kapsamıyor. Gerekiyorsa yöneticinden izin iste.'}
        </p>
        <Link to="/" className="mt-5 inline-block"><Button variant="default">Uygulamalara dön</Button></Link>
      </Card>
    </div>
  )
}

// Uygulamanın içinde panelin ana ekranı yoktur: geri dönülünce ekran kapanır.
function LeaveApp() {
  useEffect(() => { closeApp() }, [])
  return <Loading />
}

function AdminOnly({ children }: { children: ReactNode }) {
  const { me } = useMe()
  return isAdmin(me) ? <>{children}</> : <NoAccess admin />
}

function AppOnly({ app, children }: { app: AppId; children: ReactNode }) {
  const { me } = useMe()
  return can(me, app, 'view') ? <>{children}</> : <NoAccess />
}

const A = ({ children }: { children: ReactNode }) => <AdminOnly>{children}</AdminOnly>

function Shell() {
  const [me, setMe] = useState<Me | null | undefined>(undefined)
  const [avatarVer, setAvatarVer] = useState(() => Date.now())
  const loc = useLocation()
  const nav = useNavigate()
  // Bildirime dokununca açık pencerede ilgili sayfaya git (service worker'dan)
  useEffect(() => onNotificationOpen((p) => nav(p)), [nav])

  const check = useCallback(async () => {
    try {
      setMe(await api.get<Me>('/api/auth/me'))
    } catch (e) {
      // Uygulamanın içinde giriş ekranı yok; oturumu uygulama yeniler
      if (inApp && (e as ApiError).status === 401) sessionExpired()
      setMe(null)
    }
  }, [])

  // Sessiz yenileme: rol veya izinler değiştiyse menü kendini günceller; hata oturumu kapatmaz (401 hariç)
  const refresh = useCallback(async () => {
    try { setMe(await api.get<Me>('/api/auth/me')) } catch { /* 401 ise işleyici zaten çıkış yaptırır */ }
  }, [])

  useEffect(() => {
    setUnauthorizedHandler(() => { if (inApp) sessionExpired(); else setMe(null) })
    check()
  }, [check])

  useEffect(() => {
    if (!me) return
    const t = window.setInterval(() => { if (!document.hidden) refresh() }, 300000)
    const v = () => { if (!document.hidden) refresh() }
    document.addEventListener('visibilitychange', v)
    return () => { window.clearInterval(t); document.removeEventListener('visibilitychange', v) }
  }, [me, refresh])

  const ctx = useMemo(() => me ? { me, reload: refresh, avatarVer, bumpAvatar: () => setAvatarVer(Date.now()) } : null, [me, refresh, avatarVer])

  // Davet sayfası herkese açık ve panel düzeninin dışında
  if (inApp && me && !openInApp(loc.pathname)) return <LeaveApp />
  if (loc.pathname.startsWith('/davet/')) {
    return <Routes><Route path="/davet/:token" element={<Invite onDone={check} />} /></Routes>
  }
  if (me === undefined) return <Loading />
  if (inApp && me === null) return (
    <div className="grid min-h-svh place-items-center p-6 text-center">
      <div>
        <p className="text-sm text-muted-foreground">Sunucuya bağlanılamadı.</p>
        <Button className="mt-4" variant="default" onClick={() => { setMe(undefined); check() }}>Yeniden dene</Button>
      </div>
    </div>
  )
  if (me === null || !ctx) return <Login onDone={check} />

  return (
    <MeProvider value={ctx}>
      <DesktopProvider me={me}>
      <Layout onLogout={() => setMe(null)}>
        <Routes>
          <Route path="/" element={<Apps />} />
          <Route path="/paylas" element={<Share />} />
          <Route path="/sunucu" element={<A><Overview /></A>} />
          <Route path="/sistem" element={<A><System /></A>} />
          <Route path="/fener" element={<A><Fener /></A>} />
          <Route path="/uptime" element={<A><Uptime /></A>} />
          <Route path="/firewall" element={<A><Firewall /></A>} />
          <Route path="/saldirilar" element={<A><Attacks /></A>} />
          <Route path="/log-kurallari" element={<A><LogRules /></A>} />
          <Route path="/deploy" element={<A><Deploy /></A>} />
          <Route path="/dosyalar" element={<A><Files /></A>} />
          <Route path="/terminal" element={<A><Suspense fallback={<Loading />}><Terminal /></Suspense></A>} />
          <Route path="/projeler" element={<A><Projects /></A>} />
          <Route path="/siteler" element={<A><Sites /></A>} />
          <Route path="/guvenlik" element={<A><Security /></A>} />
          <Route path="/bildirimler" element={<A><Alerts /></A>} />
          <Route path="/kayitlar" element={<A><Audit /></A>} />
          <Route path="/guncellemeler" element={<A><Updates /></A>} />
          <Route path="/veritabanlari" element={<AppOnly app="database"><Databases /></AppOnly>} />
          <Route path="/kisiler" element={<AppOnly app="contacts"><Contacts /></AppOnly>} />
          <Route path="/notlar" element={<AppOnly app="notes"><Suspense fallback={<Loading />}><Notes /></Suspense></AppOnly>} />
          <Route path="/gorevler" element={<AppOnly app="tasks"><Suspense fallback={<Loading />}><Tasks /></Suspense></AppOnly>} />
          <Route path="/dosyalarim" element={<AppOnly app="files"><Suspense fallback={<Loading />}><MyFiles /></Suspense></AppOnly>} />
          <Route path="/kod" element={<AppOnly app="files"><Suspense fallback={<Loading />}><Code /></Suspense></AppOnly>} />
          <Route path="/galeri" element={<AppOnly app="gallery"><Suspense fallback={<Loading />}><Gallery /></Suspense></AppOnly>} />
          <Route path="/medya" element={<AppOnly app="media"><Suspense fallback={<Loading />}><Media /></Suspense></AppOnly>} />
          <Route path="/sohbet" element={<AppOnly app="chat"><Suspense fallback={<Loading />}><Chat /></Suspense></AppOnly>} />
          <Route path="/ayarlar" element={<Settings />} />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </Layout>
      <UploadPanel />
      <ChatRuntime />
      </DesktopProvider>
    </MeProvider>
  )
}

export default function App() {
  return (
    <BrowserRouter>
      <Shell />
      <Toaster />
    </BrowserRouter>
  )
}
