// Ayarlar → Kişisel → Bu cihaz: uygulama olarak yükleme ve telefon bildirimleri (1.2).
import { useEffect, useState } from 'react'
import { BellOff, BellRing, Download, PlusSquare, Share, Smartphone, Trash2 } from 'lucide-react'
import { disablePush, enablePush, isIOS, isStandalone, promptInstall, pushState, testPush, useCanInstall, type PushState } from '../../lib/pwa'
import { api } from '../../lib/api'
import { inApp } from '../../lib/app'
import { ago } from '../../lib/format'
import { usePoll } from '../../lib/hooks'
import { Alert, Button, Card, CardContent, CardHeader, ConfirmButton, Tag, toast } from '../../components/ui'

export function DeviceTab() {
  // Uygulamanın içinde yükleme ve tarayıcı bildirimi anlamsız; bildirimleri uygulama kendisi gösterir
  return inApp ? <Phones /> : <BrowserDevice />
}

function BrowserDevice() {
  const canInstall = useCanInstall()
  const [st, setSt] = useState<PushState | null>(null)
  const [busy, setBusy] = useState('')
  const installed = isStandalone()
  const ios = isIOS()

  const load = () => pushState().then(setSt).catch(() => setSt({ supported: false, enabled: false, permission: 'unsupported', subscribed: false, devices: 0 }))
  useEffect(() => { load() }, [])

  async function run(what: string, fn: () => Promise<unknown>, ok?: string) {
    setBusy(what)
    try { await fn(); if (ok) toast.ok(ok) } catch (e) { toast.err((e as Error).message) } finally { setBusy(''); load() }
  }

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader title="Uygulama olarak yükle"
          description="Kokpit'i telefonunun veya bilgisayarının ana ekranına ekleyebilirsin. Adres çubuğu olmadan tam ekran açılır, güncellemeler sunucuyla birlikte gelir." />
        <CardContent className="space-y-3">
          {installed ? (
            <p className="text-sm"><Tag tone="yesil">Yüklü</Tag> <span className="ml-1 text-muted-foreground">Kokpit şu an uygulama olarak açık.</span></p>
          ) : canInstall ? (
            <Button variant="default" loading={busy === 'install'} onClick={() => run('install', promptInstall)}><Download size={15} /> Uygulamayı yükle</Button>
          ) : ios ? (
            <ol className="space-y-2 text-sm">
              <li className="flex items-center gap-2"><span className="grid size-6 shrink-0 place-items-center rounded-full bg-muted text-xs font-medium">1</span> Bu sayfayı <b className="font-medium">Safari</b>'de aç.</li>
              <li className="flex items-center gap-2"><span className="grid size-6 shrink-0 place-items-center rounded-full bg-muted text-xs font-medium">2</span> Alttaki <Share size={15} className="inline" /> <b className="font-medium">Paylaş</b> düğmesine dokun.</li>
              <li className="flex items-center gap-2"><span className="grid size-6 shrink-0 place-items-center rounded-full bg-muted text-xs font-medium">3</span> <PlusSquare size={15} className="inline" /> <b className="font-medium">Ana Ekrana Ekle</b>'yi seç.</li>
            </ol>
          ) : (
            <p className="text-sm text-muted-foreground">Tarayıcının menüsünde <b className="font-medium text-foreground">Uygulamayı yükle</b> veya <b className="font-medium text-foreground">Ana ekrana ekle</b> seçeneğini kullan. Bu seçenek sadece https ile açılan panelde görünür.</p>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader title="Telefon bildirimleri"
          description="Uygulama kapalıyken de sohbet mesajları, bahsetmeler, görev atamaları ve paylaşımlar bildirim olarak gelir. Yöneticiler sunucu uyarılarını da alır. Bildirimler bu sunucudan şifreli gönderilir; ayar her cihaz için ayrıdır." />
        <CardContent className="space-y-3">
          {!st ? <p className="text-sm text-muted-foreground">Kontrol ediliyor…</p> : !st.supported ? (
            <Alert tone="amber" title="Bu tarayıcı bildirimleri desteklemiyor">
              {ios && !installed
                ? 'iPhone ve iPad\'de bildirimler için önce Kokpit\'i Safari\'den ana ekrana ekleyip oradan açman gerekiyor (iOS 16.4 ve sonrası).'
                : 'Bildirimler için panelin https ile açılması ve güncel bir tarayıcı gerekiyor.'}
            </Alert>
          ) : !st.enabled ? (
            <Alert tone="amber" title="Sunucuda bildirimler kapalı">Sunucu bildirim anahtarını oluşturamadı; kayıtlara bak.</Alert>
          ) : (
            <>
              <div className="flex flex-wrap items-center gap-2">
                {st.subscribed
                  ? <><Tag tone="yesil">Bu cihazda açık</Tag><Button variant="outline" size="sm" loading={busy === 'off'} onClick={() => run('off', disablePush, 'Bu cihazda bildirimler kapatıldı')}><BellOff size={14} /> Kapat</Button>
                    <Button variant="outline" size="sm" loading={busy === 'test'} onClick={() => run('test', testPush, 'Test bildirimi gönderildi')}><BellRing size={14} /> Test bildirimi gönder</Button></>
                  : <Button variant="default" loading={busy === 'on'} onClick={() => run('on', enablePush, 'Bildirimler açıldı')}><BellRing size={15} /> Bu cihazda bildirimleri aç</Button>}
              </div>
              {st.permission === 'denied' && (
                <p className="text-[13px] text-destructive">Bildirim izni bu site için engellenmiş. Tarayıcının site ayarlarından izin verip sayfayı yenile.</p>
              )}
              <p className="text-xs text-muted-foreground">Hesabında bildirim açık {st.devices} cihaz var. Sessize aldığın sohbetlerden bildirim gelmez.</p>
            </>
          )}
        </CardContent>
      </Card>

      <Phones />
    </div>
  )
}

interface Phone { id: string; name: string; ip: string; createdAt: number; lastSeen: number; current: boolean }

// Kokpit Mobil ile hesaba bağlanmış telefonlar (2.0)
function Phones() {
  const { data, reload } = usePoll<Phone[]>('/api/mobile/devices', 0)
  async function remove(id: string) {
    try { await api.del('/api/mobile/devices/' + id); toast.ok('Telefonun bağlantısı kaldırıldı'); reload() } catch (e) { toast.err((e as Error).message) }
  }
  if (!data?.length) return null
  return (
    <Card>
      <CardHeader title="Bağlı telefonlar"
        description="Kokpit Mobil ile hesabına bağlanmış telefonlar. Kaybolan telefonu kaldırırsan sunucuya bir daha bağlanamaz. Şifreni veya 2FA'nı değiştirince hepsinin bağlantısı düşer." />
      <CardContent>
        <ul className="divide-y">
          {data.map((d) => (
            <li key={d.id} className="flex items-center gap-3 py-2">
              <Smartphone size={16} className="shrink-0 text-muted-foreground" />
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-medium">{d.name}{inApp && d.current && ' (bu telefon)'}</div>
                <div className="text-xs text-muted-foreground">{ago(d.lastSeen)} görüldü{d.ip && ` · ${d.ip}`}</div>
              </div>
              {!inApp && <ConfirmButton variant="ghost" size="icon" confirmText="Kaldır" onConfirm={() => remove(d.id)} aria-label={`${d.name}: bağlantıyı kaldır`}><Trash2 size={15} /></ConfirmButton>}
            </li>
          ))}
        </ul>
      </CardContent>
    </Card>
  )
}
