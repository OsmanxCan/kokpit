// Yeni site sihirbazı: alan adı → Nginx + tünel + DNS + uptime, tek seferde.
import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { CheckCircle2, XCircle, CircleMinus, Info, Undo2, TriangleAlert, ExternalLink, Rocket, ChevronDown, Check, X } from 'lucide-react'
import { api, ApiError } from '../lib/api'
import { Alert, Button, Dialog, ErrorBox, Field, Input, Loading, Select, Switch, Tabs, Textarea, cn } from './ui'

export type WizardSite = {
  host: string; kind: string; port?: number; root?: string; phpVersion?: string; tunnel: boolean; dnsMethod?: string; https?: string
  createdAt: number; pending?: boolean; running?: boolean
}
export type WizardInfo = {
  tunnel: { available: boolean; path: string; remoteManaged?: boolean; tunnelId?: string; rules?: { hostname: string; service: string }[]; error?: string }
  cloudflare: boolean; cert: boolean
  env?: { php: string[]; certbot: boolean; ipv4: string[]; ipv6: string[] }
  sites: WizardSite[]
}
type Kind = 'proxy' | 'static' | 'php'
type HTTPS = 'none' | 'certbot' | 'origin'
type Req = {
  host: string; kind: Kind; port: number; root: string; spa: boolean; bodyMb: number; tunnel: boolean; dns: boolean; uptime: boolean
  phpVersion: string; laravel: boolean; https: HTTPS; email: string; certPem: string; keyPem: string; replaceRecord: boolean
}
type Preview = {
  host: string; nginx: string; nginxAt: string; tunnel: string; tunnelId: string; dns: string; dnsMode: string; https: string; scheme: 'http' | 'https'
  conflict: string[]; blocking: string[]; warnings: string[]
}
export type Step = { name: string; status: 'ok' | 'skipped' | 'failed' | 'rolledback' | 'info'; detail: string }

export type Job = { id: string; op: string; host: string; done: boolean; error?: string; steps: Step[] }

// waitJob arka plan işinin bitmesini bekler. Panel Cloudflare Tünel arkasındaysa tünel yeniden
// başlarken istekler birkaç saniye başarısız olur; bu süre boyunca sormaya devam eder.
export async function waitJob(id: string, onWaiting: (offline: boolean) => void): Promise<Job> {
  const until = Date.now() + 3 * 60_000
  while (Date.now() < until) {
    await new Promise((r) => setTimeout(r, 1500))
    try {
      // Tünel yeniden başlarken istek yanıtsız asılı kalabilir; 10 sn sonra vazgeçip yeniden sor.
      let timer = 0
      const j = await Promise.race([
        api.get<Job>(`/api/sitewizard/jobs/${encodeURIComponent(id)}`),
        new Promise<never>((_, rej) => { timer = window.setTimeout(() => rej(new Error('zaman aşımı')), 10_000) }),
      ]).finally(() => window.clearTimeout(timer))
      onWaiting(false)
      if (j.done) return j
    } catch (e) {
      if (e instanceof ApiError && (e.status === 404 || e.status === 401)) throw e
      onWaiting(true) // bağlantı kopuk: tünel yeniden başlıyor olabilir
    }
  }
  throw new Error('İşlem 3 dakikada bitmedi. Siteler listesini ve İşlem kayıtlarını kontrol et.')
}

export function StepList({ steps }: { steps: Step[] }) {
  const icon = { ok: CheckCircle2, failed: XCircle, skipped: CircleMinus, info: Info, rolledback: Undo2 }
  const tone = { ok: 'text-success', failed: 'text-destructive', skipped: 'text-muted-foreground', info: 'text-info', rolledback: 'text-warning' }
  return (
    <ul className="divide-y rounded-lg border">
      {steps.map((s, i) => {
        const I = icon[s.status]
        return (
          <li key={i} className="flex items-start gap-3 px-4 py-2.5 text-sm">
            <I size={16} className={cn('mt-0.5 shrink-0', tone[s.status])} />
            <div className="min-w-0"><div className="font-medium">{s.name}</div><div className="break-words text-muted-foreground">{s.detail}</div></div>
          </li>
        )
      })}
    </ul>
  )
}

// Hangi projeler hangi türle yayınlanır: [ad, nasıl]
const SUPPORT: Record<Kind, { title: string; items: [string, string][] }> = {
  proxy: {
    title: 'Sunucuda bir portu dinleyen her uygulama',
    items: [
      ['Next.js, Nuxt, SvelteKit, Remix, Astro (SSR)', 'next start, node .output/server/index.mjs gibi; PM2 ile çalıştır'],
      ['NestJS, Express, Fastify, Hono', 'node dist/main.js; PM2 ile çalıştır'],
      ['Laravel (Octane)', 'php artisan octane:start ile; klasik kurulum için PHP türünü seç'],
      ['Django, FastAPI, Flask', 'gunicorn veya uvicorn ile 127.0.0.1:<port>'],
      ['Go, Rust, .NET, Spring Boot, Bun, Deno', 'derlenmiş programı systemd veya PM2 ile çalıştır'],
      ['Docker konteynerleri', 'portu 127.0.0.1:<port>:<port> olarak yayınla (yoksa firewall atlanır)'],
      ['Hazır uygulamalar', 'Strapi, Ghost, n8n, Grafana, Uptime Kuma, Gitea…'],
    ],
  },
  static: {
    title: 'Derleme çıktısı HTML/CSS/JS olan siteler',
    items: [
      ['React, Vue, Svelte, Solid (Vite)', 'klasör: dist; router kullanıyorsan tek sayfa uygulaması seçeneğini aç'],
      ['Angular', 'klasör: dist/<proje>/browser; router kullanıyorsan tek sayfa uygulaması seçeneğini aç'],
      ['Next.js (output: export)', 'klasör: out'],
      ['Astro, Nuxt generate, SvelteKit adapter-static', 'klasör: dist, .output/public veya build'],
      ['Hugo, Jekyll, Gatsby, Eleventy, VitePress', 'klasör: public, _site, _site, .vitepress/dist'],
      ['Düz HTML siteleri', 'index.html\'in bulunduğu klasör'],
    ],
  },
  php: {
    title: 'PHP-FPM ile çalışan siteler',
    items: [
      ['WordPress', 'klasör: WordPress dosyalarının olduğu klasör (wp-config.php\'nin yanı)'],
      ['Laravel', 'klasör: projenin public klasörü; Laravel seçeneğini işaretle'],
      ['Klasik PHP siteleri', 'index.php\'nin bulunduğu klasör'],
      ['Tünelsiz HTTPS', 'tünel kullanmıyorsan Let\'s Encrypt veya Cloudflare Origin sertifikası sihirbazdan kurulabilir'],
    ],
  },
}
const UNSUPPORTED: [string, string][] = [
  ['Veritabanı kurulumu', 'WordPress veya Laravel için MySQL/MariaDB veritabanını ve kullanıcısını kendin oluşturmalısın'],
  ['PHP-FPM ve certbot kurulumu', 'Kokpit paket kurmaz; gereken komut önizlemede gösterilir'],
  ['www ve birden çok alan adı', 'her site tek bir alan adıyla oluşturulur; www için ayrı bir site ekle'],
  ['Cloudflare dışındaki DNS sağlayıcıları', 'kayıt otomatik eklenmez; eklemen gereken kayıt gösterilir'],
  ['NAT arkasındaki sunucularda Let\'s Encrypt', 'dışarıdan 80 portuna ulaşılamıyorsa sertifika alınamaz; tünel veya Origin sertifikası kullan'],
]

function SupportInfo({ kind }: { kind: Kind }) {
  const d = SUPPORT[kind]
  return (
    <details className="group rounded-lg border">
      <summary className="flex cursor-pointer list-none items-center justify-between gap-3 px-4 py-2.5 text-sm font-medium [&::-webkit-details-marker]:hidden">
        <span className="flex items-center gap-2"><Info size={15} className="text-muted-foreground" /> Hangi projeler destekleniyor?</span>
        <ChevronDown size={16} className="text-muted-foreground transition-transform group-open:rotate-180" />
      </summary>
      <div className="space-y-3 border-t px-4 py-3 text-sm">
        <div className="text-muted-foreground">{d.title}:</div>
        <ul className="space-y-1.5">
          {d.items.map(([a, b]) => (
            <li key={a} className="flex gap-2"><Check size={15} className="mt-0.5 shrink-0 text-success" /><span><span className="font-medium">{a}</span> <span className="text-muted-foreground">· {b}</span></span></li>
          ))}
        </ul>
        <div className="text-muted-foreground">Desteklenmeyenler:</div>
        <ul className="space-y-1.5">
          {UNSUPPORTED.map(([a, b]) => (
            <li key={a} className="flex gap-2"><X size={15} className="mt-0.5 shrink-0 text-destructive" /><span><span className="font-medium">{a}</span> <span className="text-muted-foreground">· {b}</span></span></li>
          ))}
        </ul>
      </div>
    </details>
  )
}

export function WorkingBox({ offline, tunnel, certbot }: { offline: boolean; tunnel: boolean; certbot?: boolean }) {
  return (
    <div className="flex flex-col items-center gap-3 py-8 text-center">
      <Loading />
      <div className="max-w-md text-sm text-muted-foreground">
        {offline
          ? 'Panel bağlantısı geçici olarak koptu. Tünel yeniden başlıyor olabilir; bağlantı gelince sonuç burada görünecek.'
          : tunnel ? 'Nginx ayarlanıyor, tünel yeniden başlatılıyor. Panel tünelin arkasındaysa bağlantı birkaç saniye kopabilir; bu normal.'
            : certbot ? 'Nginx ayarlanıyor, Let\'s Encrypt sertifikası alınıyor. Bu bir dakika kadar sürebilir.' : 'Nginx ayarlanıyor…'}
      </div>
    </div>
  )
}

export function SiteWizard({ open, info, error, onClose, onDone }: { open: boolean; info: WizardInfo | null; error?: string | null; onClose: () => void; onDone: () => void }) {
  const nav = useNavigate()
  const blank: Req = {
    host: '', kind: 'proxy', port: 3000, root: '/var/www/', spa: false, bodyMb: 50, tunnel: true, dns: true, uptime: true,
    phpVersion: '', laravel: false, https: 'none', email: '', certPem: '', keyPem: '', replaceRecord: false,
  }
  const [f, setF] = useState<Req>(blank)
  const [stage, setStageRaw] = useState<'form' | 'preview' | 'working' | 'result'>('form')
  const stageRef = useRef(stage)
  const setStage = (v: typeof stage) => { stageRef.current = v; setStageRaw(v) }
  const [preview, setPreview] = useState<Preview | null>(null)
  const [steps, setSteps] = useState<Step[]>([])
  const [failed, setFailed] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [offline, setOffline] = useState(false)
  const [unknown, setUnknown] = useState(false) // iş başladı ama sonucu öğrenilemedi

  // Pencere açılınca (veya bilgi ilk kez yüklenince) formu sıfırla; tünel varsa varsayılan olarak açık gelsin.
  const ready = info !== null
  useEffect(() => {
    if (open) {
      setF({ ...blank, tunnel: !!info?.tunnel.available })
      setStage('form'); setPreview(null); setSteps([]); setErr(''); setFailed(''); setOffline(false); setUnknown(false)
    }
  }, [open, ready]) // eslint-disable-line react-hooks/exhaustive-deps

  const set = <K extends keyof Req>(k: K, v: Req[K]) => setF((x) => ({ ...x, [k]: v }))
  const env = info?.env
  const php = env?.php ?? []

  // body sunucuya gidecek istek: tünelde HTTPS seçeneği yok, sertifika sadece Origin seçiliyken gönderilir.
  const body = (x: Req): Req => {
    const https: HTTPS = x.tunnel ? 'none' : x.https
    return {
      ...x, https,
      email: https === 'certbot' ? x.email.trim() : '',
      certPem: https === 'origin' ? x.certPem : '', keyPem: https === 'origin' ? x.keyPem : '',
      phpVersion: x.kind === 'php' ? (x.phpVersion || php[php.length - 1] || '') : '', laravel: x.kind === 'php' && x.laravel,
    }
  }

  async function next(x: Req = f) {
    setBusy(true); setErr('')
    try { setPreview(await api.post<Preview>('/api/sitewizard/preview', body(x))); setStage('preview') } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  // "mevcut kaydı değiştir" önizlemeyi değiştirir (engel uyarıya döner); sunucudan tekrar sor.
  function toggleReplace(v: boolean) {
    const x = { ...f, replaceRecord: v }
    setF(x); next(x)
  }
  async function create() {
    setBusy(true); setErr('')
    try {
      const { job } = await api.post<{ job: string }>('/api/sitewizard', body(f))
      setF((x) => ({ ...x, certPem: '', keyPem: '' })) // anahtar tarayıcıda gereğinden uzun kalmasın
      setStage('working')
      const j = await waitJob(job, setOffline)
      setSteps(j.steps)
      setFailed(j.error ?? '')
      setStage('result')
      onDone()
    } catch (e) {
      if (stageRef.current === 'working') {
        // İş başladı ama sonucu alınamadı: site oluşmuş olabilir, aynı isteği tekrar göndermek yerine listeyi kontrol ettir.
        setSteps([]); setUnknown(true)
        const m = (e as Error).message.replace(/\.?$/, '.')
        setFailed(m.includes('Siteler listesini') ? m : `${m} Site oluşturulmuş olabilir; Siteler listesini ve İşlem kayıtlarını kontrol et.`)
        setStage('result'); onDone()
      } else setErr((e as Error).message)
    } finally { setBusy(false); setOffline(false) }
  }

  const host = preview?.host ?? f.host
  // Sonuçtaki adres: tünelde https; tünelsiz sitede HTTPS adımı başarılı olduysa https.
  const httpsStep = steps.find((s) => s.name === 'HTTPS')
  const finalHttps = f.tunnel || (!!httpsStep && (httpsStep.status === 'ok' || (httpsStep.status === 'info' && f.https === 'origin')))
  const siteUrl = `${finalHttps ? 'https' : 'http'}://${host}`
  const blocked = (preview?.blocking ?? []).length > 0
  const ips = [...(env?.ipv4 ?? []), ...(env?.ipv6 ?? [])]
  // Deploy'a git deposunun klasörü gerekir; statik sitede seçilen klasör genelde derleme çıktısıdır (dist, build…).
  const repoDir = f.root.replace(/\/+$/, '').replace(f.kind === 'php' ? /\/public$/ : /\/(dist\/[^/]+\/browser|\.output\/public|\.vitepress\/dist|dist|build|out)$/, '') || f.root
  const footer = stage === 'form' ? <>
    <Button onClick={onClose}>Vazgeç</Button>
    <Button variant="default" onClick={() => next()} loading={busy} disabled={!f.host.trim()}>Devam</Button>
  </> : stage === 'preview' ? <>
    <Button onClick={() => setStage('form')}>Geri</Button>
    <Button variant="default" onClick={create} loading={busy} disabled={blocked}>Siteyi oluştur</Button>
  </> : stage === 'working' ? <>
    <Button disabled>Kapat</Button>
  </> : <>
    {!failed && <Button className="mr-auto" onClick={() => { onClose(); nav(`/deploy?yeni=1&ad=${encodeURIComponent(host)}${f.kind !== 'proxy' ? `&klasor=${encodeURIComponent(repoDir)}` : ''}`) }}><Rocket size={14} /> Deploy projesi ekle</Button>}
    {!failed && <Button onClick={() => window.open(siteUrl, '_blank', 'noopener,noreferrer')}><ExternalLink size={14} /> Siteyi aç</Button>}
    <Button variant="default" onClick={onClose}>Kapat</Button>
  </>

  return (
    <Dialog open={open} onClose={stage === 'working' ? () => {} : onClose} wide footer={footer}
      title={stage === 'form' ? 'Yeni site' : stage === 'preview' ? 'Yapılacaklar' : stage === 'working' ? 'Site oluşturuluyor' : unknown ? 'Sonuç alınamadı' : failed ? 'Site oluşturulamadı' : 'Site hazır'}
      description={stage === 'form' ? 'Alan adını ve sitenin nereden sunulacağını seç. Sonraki adımda yapılacak her değişikliği görüp onaylayacaksın.'
        : stage === 'preview' ? 'Bir adım başarısız olursa o ana kadar yapılanlar geri alınır.' : stage === 'working' ? 'Bu pencereyi kapatma.' : failed ? failed : 'DNS kaydının yayılması birkaç dakika sürebilir.'}>
      {!info ? (error ? <ErrorBox>{error}</ErrorBox> : <Loading />) : stage === 'form' ? (
        <div className="space-y-4">
          <Field label="Alan adı"><Input value={f.host} onChange={(e) => set('host', e.target.value)} placeholder="uygulama.example.com" autoFocus autoCapitalize="none" autoCorrect="off" spellCheck={false} inputMode="url" /></Field>
          <Tabs value={f.kind} onChange={(v) => set('kind', v)} items={[{ id: 'proxy', label: 'Çalışan uygulama' }, { id: 'static', label: 'Statik dosyalar' }, { id: 'php', label: 'PHP' }]} />
          <SupportInfo kind={f.kind} />
          {f.kind === 'php' ? (
            <div className="space-y-3">
              <Field label="Site klasörü" hint={f.laravel ? 'Laravel projesinin public klasörü (örn. /var/www/proje/public)' : 'index.php\'nin bulunduğu klasör (örn. /var/www/wordpress)'}>
                <Input value={f.root} onChange={(e) => set('root', e.target.value)} className="font-mono" autoCapitalize="none" autoCorrect="off" spellCheck={false} />
              </Field>
              {php.length === 0 ? (
                <Alert tone="amber" title="PHP-FPM bulunamadı">
                  Sunucuda çalışan bir PHP-FPM yok. Önce SSH ile kur: <code className="font-mono text-xs text-foreground">sudo apt install php-fpm</code>. Kokpit paket kurmaz.
                </Alert>
              ) : (
                <Field label="PHP sürümü" hint="Sunucuda çalışan PHP-FPM sürümleri">
                  <Select value={f.phpVersion || php[php.length - 1]} onChange={(e) => set('phpVersion', e.target.value)} className="w-40">
                    {php.map((v) => <option key={v} value={v}>PHP {v}</option>)}
                  </Select>
                </Field>
              )}
              <label className="flex items-start gap-2 text-sm cursor-pointer">
                <input type="checkbox" checked={f.laravel} onChange={(e) => set('laravel', e.target.checked)} className="mt-0.5 accent-[var(--brand)]" aria-describedby="laravel-hint" />
                <span>
                  Laravel projesi
                  <span id="laravel-hint" className="block text-xs text-muted-foreground">Site klasörü projenin public klasörü olmalı; yoksa .env dosyası dışarıdan okunabilir.</span>
                </span>
              </label>
            </div>
          ) : f.kind === 'proxy' ? (
            <Field label="Uygulamanın portu" hint="Sunucunda çalışan uygulamanın dinlediği port (örn. Next.js için 3000)">
              <Input type="number" min={1} max={65535} value={f.port || ''} onChange={(e) => set('port', Number(e.target.value))} className="w-40" />
            </Field>
          ) : (
            <div className="space-y-3">
              <Field label="Site klasörü" hint="index.html'in bulunduğu klasör (örn. derleme çıktısı)"><Input value={f.root} onChange={(e) => set('root', e.target.value)} className="font-mono" autoCapitalize="none" autoCorrect="off" spellCheck={false} /></Field>
              <label className="flex items-start gap-2 text-sm cursor-pointer">
                <input type="checkbox" checked={f.spa} onChange={(e) => set('spa', e.target.checked)} className="mt-0.5 accent-[var(--brand)]" aria-describedby="spa-hint" />
                <span>
                  Tek sayfa uygulaması
                  <span id="spa-hint" className="block text-xs text-muted-foreground">React, Vue veya Angular router kullanan uygulamalarda aç: bulunamayan yollar index.html'e gider. Düz HTML/CSS/JS sitelerde kapalı bırak; yoksa olmayan her adres 404 yerine ana sayfayı döndürür.</span>
                </span>
              </label>
            </div>
          )}
          <div className="divide-y rounded-lg border">
            <label className={cn('flex items-start justify-between gap-6 px-4 py-3 cursor-pointer', !info.tunnel.available && 'opacity-50')}>
              <div>
                <div className="text-sm font-medium">Cloudflare Tünel'e ekle</div>
                <p className="text-xs text-muted-foreground">{info.tunnel.remoteManaged ? 'Tünel Cloudflare panelinden (token ile) yönetiliyor; yeni yönlendirmeyi Cloudflare Zero Trust panelinden eklemen gerekir.' : !info.tunnel.available ? 'Sunucuda yerel olarak yönetilen bir tünel bulunamadı.' : info.tunnel.error ? `${info.tunnel.path} okunamadı: ${info.tunnel.error}` : `${info.tunnel.path} dosyasına yönlendirme kuralı eklenir.`}</p>
              </div>
              <Switch checked={f.tunnel} onChange={(v) => set('tunnel', v)} disabled={!info.tunnel.available} label="Tünel" />
            </label>
            <label className="flex items-start justify-between gap-6 px-4 py-3 cursor-pointer">
              <div>
                <div className="text-sm font-medium">DNS kaydı oluştur</div>
                <p className="text-xs text-muted-foreground">{!f.tunnel
                  ? !info.cloudflare ? 'Cloudflare token yok; eklemen gereken A kaydı sana gösterilir.'
                    : ips.length ? `Cloudflare API ile A kaydı (proxy açık): ${ips.join(', ')}`
                      : 'Sunucunun genel IP adresi bulunamadı (NAT arkasında olabilir); eklemen gereken kayıt sana gösterilir.'
                  : info.cloudflare ? 'Cloudflare API ile.' : info.cert ? 'cloudflared ile.' : 'Cloudflare token yok; eklenecek kayıt sana gösterilir.'}</p>
              </div>
              <Switch checked={f.dns} onChange={(v) => set('dns', v)} label="DNS" />
            </label>
            <label className="flex items-start justify-between gap-6 px-4 py-3 cursor-pointer">
              <div>
                <div className="text-sm font-medium">Uptime izleyicisi ekle</div>
                <p className="text-xs text-muted-foreground">Site çökerse haber verir.</p>
              </div>
              <Switch checked={f.uptime} onChange={(v) => set('uptime', v)} label="Uptime" />
            </label>
          </div>
          {!f.tunnel && <HTTPSChoice f={f} set={set} certbot={!!env?.certbot} />}
          {err && <ErrorBox>{err}</ErrorBox>}
        </div>
      ) : stage === 'preview' && preview ? (
        <div className="space-y-4">
          {(preview.blocking ?? []).map((b) => (
            <div key={b} className="flex gap-2 rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm"><XCircle size={16} className="mt-0.5 shrink-0 text-destructive" />{b}</div>
          ))}
          {(preview.conflict ?? []).length > 0 && (
            <label className="flex items-start gap-2 rounded-md border px-3 py-2 text-sm cursor-pointer">
              <input type="checkbox" checked={f.replaceRecord} disabled={busy} onChange={(e) => toggleReplace(e.target.checked)} className="mt-0.5 accent-[var(--brand)]" />
              <span>
                Mevcut kaydı değiştir
                <span className="block text-xs text-muted-foreground">{preview.conflict.join('; ')} silinir ve yerine bu sunucuya giden kayıt açılır. Silinen kayıt geri getirilmez.</span>
              </span>
            </label>
          )}
          {(preview.warnings ?? []).map((w) => (
            <div key={w} className="flex gap-2 rounded-md border border-warning/30 bg-warning/5 px-3 py-2 text-sm text-muted-foreground"><TriangleAlert size={16} className="mt-0.5 shrink-0 text-warning" />{w}</div>
          ))}
          <div>
            <div className="mb-1.5 text-sm font-medium">1. Nginx: <span className="font-mono text-xs font-normal text-muted-foreground">{preview.nginxAt}</span></div>
            <pre className="max-h-64 overflow-auto rounded-md bg-muted px-3 py-2 font-mono text-xs" tabIndex={0}>{preview.nginx}</pre>
          </div>
          <div>
            <div className="mb-1.5 text-sm font-medium">2. Tünel</div>
            {preview.tunnel ? <pre className="overflow-auto rounded-md bg-muted px-3 py-2 font-mono text-xs">{preview.tunnel}</pre> : <div className="text-sm text-muted-foreground">Kullanılmayacak.</div>}
          </div>
          <div>
            <div className="mb-1.5 text-sm font-medium">3. DNS</div>
            <div className="text-sm text-muted-foreground">{preview.dns || 'Yapılmayacak.'}</div>
          </div>
          {!f.tunnel && (
            <div>
              <div className="mb-1.5 text-sm font-medium">4. HTTPS</div>
              <div className="text-sm text-muted-foreground">{preview.https || 'Kurulmayacak; site http ile açılır.'}</div>
            </div>
          )}
          {f.uptime && <div><div className="mb-1.5 text-sm font-medium">{f.tunnel ? 4 : 5}. Uptime</div><div className="text-sm text-muted-foreground">{preview.scheme ?? 'http'}://{preview.host} izlenecek{!f.tunnel && f.https === 'certbot' ? ' (sertifika alınamazsa http)' : ''}.</div></div>}
          {err && <ErrorBox>{err}</ErrorBox>}
        </div>
      ) : stage === 'working' ? (
        <WorkingBox offline={offline} tunnel={f.tunnel} certbot={!f.tunnel && f.https === 'certbot'} />
      ) : steps.length > 0 ? (
        <StepList steps={steps} />
      ) : null}
    </Dialog>
  )
}

// HTTPSChoice tünelsiz sitede sertifika seçeneği.
function HTTPSChoice({ f, set, certbot }: { f: Req; set: <K extends keyof Req>(k: K, v: Req[K]) => void; certbot: boolean }) {
  const opts: { id: HTTPS; title: string; desc: string }[] = [
    { id: 'none', title: 'Yok', desc: 'Site sadece http (80) ile açılır. Sertifikayı sonra kendin kurarsın.' },
    { id: 'certbot', title: 'Let\'s Encrypt', desc: 'certbot ile ücretsiz sertifika alınır ve kendiliğinden yenilenir. 80 portu internetten erişilebilir olmalı.' },
    { id: 'origin', title: 'Cloudflare Origin', desc: 'Cloudflare panelinden aldığın Origin sertifikasını yapıştırırsın. Sadece Cloudflare proxy\'si açıkken geçerlidir.' },
  ]
  return (
    <div className="space-y-3">
      <div className="text-sm font-medium">HTTPS</div>
      <div className="grid gap-2 sm:grid-cols-3" role="radiogroup" aria-label="HTTPS">
        {opts.map((o) => (
          <button key={o.id} type="button" role="radio" aria-checked={f.https === o.id} onClick={() => set('https', o.id)}
            className={cn('rounded-lg border px-3 py-2.5 text-left transition-colors cursor-pointer', f.https === o.id ? 'border-[var(--brand)] bg-[var(--brand)]/5' : 'hover:bg-muted/50')}>
            <div className="text-sm font-medium">{o.title}</div>
            <div className="mt-0.5 text-xs text-muted-foreground">{o.desc}</div>
          </button>
        ))}
      </div>
      {f.https === 'certbot' && (
        <div className="space-y-3">
          {!certbot && (
            <Alert tone="amber" title="certbot kurulu değil">
              Önce SSH ile kur: <code className="font-mono text-xs text-foreground">sudo apt install certbot python3-certbot-nginx</code>. Kokpit paket kurmaz.
            </Alert>
          )}
          <Field label="E-posta (isteğe bağlı)" hint="Let's Encrypt sertifikanın süresi dolmak üzereyse ve yenilenemiyorsa bu adrese yazar.">
            <Input type="email" value={f.email} onChange={(e) => set('email', e.target.value)} placeholder="sen@example.com" autoCapitalize="none" autoCorrect="off" spellCheck={false} inputMode="email" />
          </Field>
        </div>
      )}
      {f.https === 'origin' && (
        <div className="space-y-3">
          <p className="text-xs text-muted-foreground">Cloudflare panelinde SSL/TLS → Origin Server → Create Certificate ile oluştur. Cloudflare'de SSL/TLS modunu Full (strict) yapman gerekir. Anahtar sunucuda sadece root'un okuyabileceği bir dosyaya yazılır ve tarayıcıya geri gönderilmez.</p>
          <Field label="Origin sertifikası">
            <Textarea value={f.certPem} onChange={(e) => set('certPem', e.target.value)} rows={5} className="font-mono text-xs" placeholder="-----BEGIN CERTIFICATE-----" spellCheck={false} autoCapitalize="none" autoCorrect="off" />
          </Field>
          <Field label="Özel anahtar">
            <Textarea value={f.keyPem} onChange={(e) => set('keyPem', e.target.value)} rows={5} className="font-mono text-xs" placeholder="-----BEGIN PRIVATE KEY-----" spellCheck={false} autoCapitalize="none" autoCorrect="off" autoComplete="off" />
          </Field>
        </div>
      )}
    </div>
  )
}
