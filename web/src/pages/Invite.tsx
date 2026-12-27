// Davet sayfası (/davet/:token): oturum gerektirmez, panel düzeninin dışındadır.
// Adımlar: şifre belirle → 2FA kur → giriş yapılır ve uygulama ekranına gidilir.
import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Check, LinkIcon, ShieldCheck } from 'lucide-react'
import { api, ApiError } from '../lib/api'
import { dateTime, timeLeft } from '../lib/format'
import { Logo } from '../components/Layout'
import { NewPasswordFields, OtpInput, TwoFAQR, passwordOk } from '../components/account'
import { Button, Card, ErrorBox, Field, Loading, cn } from '../components/ui'

// Telefonda doğrulama uygulamasına geçip dönünce sayfa baştan yüklenebilir. Anahtar saklanmazsa
// yenisi üretilir ve uygulamaya az önce eklenen kayıt hep yanlış kod verir.
const KEY = 'kokpit.davet'
function saved(token: string): string | undefined {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? 'null') as { token: string; secret: string } | null
    return v?.token === token ? v.secret : undefined
  } catch { return undefined }
}
function save(token: string, secret: string | null) {
  try {
    if (secret) localStorage.setItem(KEY, JSON.stringify({ token, secret }))
    else localStorage.removeItem(KEY)
  } catch { /* depolama kapalı: anahtar sadece bu sayfada kalır */ }
}

interface Secret { secret: string; url: string; reused?: boolean }
interface InviteInfo { username: string; displayName: string; expiresAt: number }

export function Invite({ onDone }: { onDone: () => void | Promise<void> }) {
  const { token = '' } = useParams()
  const nav = useNavigate()
  const [info, setInfo] = useState<InviteInfo | null>(null)
  const [loadErr, setLoadErr] = useState<string | null>(null)
  const [step, setStep] = useState<1 | 2>(1)
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  const [secret, setSecret] = useState<Secret | null>(null)
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  // Hesap kuruldu ama oturum açılamadı (ör. çalışma alanı kapalıyken yönetici olmayan kullanıcı)
  const [noSession, setNoSession] = useState<string | null>(null)

  useEffect(() => {
    api.get<InviteInfo>(`/api/invite/${encodeURIComponent(token)}`)
      .then(setInfo)
      .catch((e) => setLoadErr(e instanceof ApiError && e.status === 404
        ? (e.message || 'Davet bağlantısı geçersiz veya süresi dolmuş')
        : (e as Error).message))
  }, [token])

  async function start(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true); setErr(null)
    try {
      const r = await api.post<Secret>(`/api/invite/${encodeURIComponent(token)}/start`, { password: pw, secret: secret?.secret ?? saved(token) })
      save(token, r.secret)
      setSecret(r)
      setStep(2)
    } catch (e) {
      handle(e)
    } finally { setBusy(false) }
  }

  async function complete(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true); setErr(null)
    try {
      const r = await api.post<{ ok: boolean; username: string; session?: boolean; error?: string }>(`/api/invite/${encodeURIComponent(token)}/complete`, { password: pw, code })
      save(token, null)
      if (r.session === false) {
        setNoSession(r.error || 'Hesabın hazır ama şu an giriş yapılamıyor.')
        return
      }
      await onDone()
      nav('/', { replace: true })
    } catch (e) {
      setCode('')
      handle(e)
    } finally { setBusy(false) }
  }

  // Bağlantı bu sırada geçersiz olduysa (süre doldu, başka cihazda kullanıldı) formu bırakıp hata ekranını göster
  function handle(e: unknown) {
    if (e instanceof ApiError && e.status === 404) { save(token, null); setLoadErr(e.message || 'Davet bağlantısı geçersiz veya süresi dolmuş') }
    else setErr((e as Error).message)
  }

  return (
    <div className="grid min-h-dvh place-items-center bg-sidebar px-4 py-10">
      <div className="sayfa-gir w-full max-w-md">
        <div className="mb-6 flex flex-col items-center text-center">
          <Logo size={44} />
          {loadErr || noSession ? null : info ? (
            <>
              <h1 className="mt-4 text-xl font-semibold tracking-tight">Kokpit'e hoş geldin{info.displayName ? `, ${info.displayName.split(/\s+/)[0]}` : ''}</h1>
              <p className="mt-1 text-sm text-muted-foreground">Hesabını iki adımda kur. Giriş yaparken kullanacağın kullanıcı adı:</p>
              <code className="mt-2 rounded-md border bg-background px-2.5 py-1 font-mono text-sm">{info.username}</code>
            </>
          ) : null}
        </div>

        {noSession ? (
          <Card className="p-6 text-center">
            <div className="mx-auto mb-3 grid size-11 place-items-center rounded-xl bg-success/10 text-success"><Check size={20} /></div>
            <h1 className="text-lg font-semibold">Hesabın oluşturuldu</h1>
            <p className="mt-1.5 text-sm text-muted-foreground">Şifren ve 2FA'n kaydedildi, ancak şu an giriş yapılamıyor:</p>
            <p className="mt-3 rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{noSession}</p>
            <p className="mt-3 text-sm text-muted-foreground">Yönetici erişimi açtığında giriş sayfasından <b className="font-medium text-foreground">{info?.username}</b> kullanıcı adınla girebilirsin.</p>
            <a href="/" className="mt-5 inline-block"><Button>Giriş sayfasına git</Button></a>
          </Card>
        ) : loadErr ? (
          <Card className="p-6 text-center">
            <div className="mx-auto mb-3 grid size-11 place-items-center rounded-xl bg-destructive/10 text-destructive"><LinkIcon size={20} /></div>
            <h1 className="text-lg font-semibold">Bu davet bağlantısı kullanılamıyor</h1>
            <p className="mt-1.5 text-sm text-muted-foreground">{loadErr.replace(/\.$/, '')}.</p>
            <p className="mt-3 text-sm text-muted-foreground">Davet bağlantıları sınırlı süre geçerlidir ve sadece bir kez kullanılabilir. Seni davet eden yöneticiden yeni bir bağlantı iste.</p>
            <a href="/" className="mt-5 inline-block"><Button>Giriş sayfasına git</Button></a>
          </Card>
        ) : !info ? <Loading /> : (
          <Card className="p-6">
            <Steps step={step} />
            {step === 1 ? (
              <form onSubmit={start} className="grid gap-4">
                <div>
                  <h2 className="font-semibold">Şifreni belirle</h2>
                  <p className="text-sm text-muted-foreground">Bu şifreyi sadece sen bileceksin; yönetici de göremez.</p>
                </div>
                <input type="text" autoComplete="username" value={info.username} readOnly hidden />
                <NewPasswordFields pw={pw} pw2={pw2} onPw={setPw} onPw2={setPw2} label="Şifre" />
                {err && <ErrorBox>{err}</ErrorBox>}
                <Button type="submit" variant="default" loading={busy} disabled={!passwordOk(pw, pw2)} className="w-full">Devam</Button>
                <p className="text-center text-xs text-muted-foreground">Bağlantı {timeLeft(info.expiresAt)} daha geçerli ({dateTime(info.expiresAt)})</p>
              </form>
            ) : secret && (
              <form onSubmit={complete} className="grid gap-5">
                <div>
                  <h2 className="font-semibold">İki adımlı doğrulamayı kur</h2>
                  <p className="text-sm text-muted-foreground">Kokpit'e her girişte şifrenle birlikte telefonundaki 6 haneli kodu da gireceksin.</p>
                </div>
                {secret.reused && <p className="rounded-lg border bg-muted/50 px-3 py-2 text-sm">Kaldığın yerden devam ediyorsun. Kokpit'i doğrulama uygulamana eklediysen yeniden ekleme, oradaki kodu gir.</p>}
                <TwoFAQR secret={secret.secret} url={secret.url} />
                <Field label="Uygulamadaki 6 haneli kod" htmlFor="inv-code">
                  <OtpInput id="inv-code" value={code} onChange={setCode} large />
                </Field>
                {err && <ErrorBox>{err}</ErrorBox>}
                <div className="flex gap-2">
                  <Button type="button" variant="ghost" onClick={() => { setStep(1); setErr(null); setCode('') }}>Geri</Button>
                  <Button type="submit" variant="default" loading={busy} disabled={code.length !== 6} className="flex-1">Hesabı oluştur ve giriş yap</Button>
                </div>
              </form>
            )}
          </Card>
        )}
        {!loadErr && !noSession && (
          <p className="mt-4 flex items-center justify-center gap-1.5 text-xs text-muted-foreground">
            <ShieldCheck size={13} /> Kokpit'te herkes için 2FA zorunludur.
          </p>
        )}
      </div>
    </div>
  )
}

function Steps({ step }: { step: 1 | 2 }) {
  const items = ['Şifre', '2FA']
  return (
    <ol className="mb-5 flex items-center gap-2 text-xs" aria-label={`Adım ${step} / 2`}>
      {items.map((l, i) => {
        const n = i + 1
        const done = step > n
        return (
          <li key={l} className="flex flex-1 items-center gap-2">
            <span className={cn('grid size-6 shrink-0 place-items-center rounded-full border font-medium',
              done ? 'border-success bg-success text-white' : step === n ? 'border-foreground bg-foreground text-background' : 'text-muted-foreground')}>
              {done ? <Check size={12} /> : n}
            </span>
            <span className={cn(step === n ? 'font-medium text-foreground' : 'text-muted-foreground')}>{l}</span>
            {n < items.length && <span className="h-px flex-1 bg-border" />}
          </li>
        )
      })}
    </ol>
  )
}
