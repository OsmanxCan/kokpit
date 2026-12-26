// Ayarlar → Kişisel → Bu cihaz: uygulama olarak yükleme ve telefon bildirimleri (1.2).
import { useEffect, useState } from 'react'
import { BellOff, BellRing, Download, PlusSquare, Share } from 'lucide-react'
import { disablePush, enablePush, isIOS, isStandalone, promptInstall, pushState, testPush, useCanInstall, type PushState } from '../../lib/pwa'
import { Alert, Button, Card, CardContent, CardHeader, Tag, toast } from '../../components/ui'

export function DeviceTab() {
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
    </div>
  )
}
