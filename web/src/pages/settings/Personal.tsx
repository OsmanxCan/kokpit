// Ayarlar → Kişisel: Profil ve Güvenlik (herkes için).
import { useEffect, useRef, useState } from 'react'
import { Camera, KeyRound, LogOut, ShieldCheck, Trash2, Upload } from 'lucide-react'
import { api, upload, type Me, type SessionT } from '../../lib/api'
import { usePoll } from '../../lib/hooks'
import { useMe } from '../../lib/me'
import { Avatar } from '../../components/people'
import { NewPasswordFields, OtpInput, SessionList, TwoFAQR, passwordOk } from '../../components/account'
import { Button, Card, CardContent, CardFooter, CardHeader, ConfirmButton, ErrorBox, Field, Input, Loading, Tag, toast } from '../../components/ui'

const MAX_AVATAR = 2 * 1024 * 1024
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

// ======================================================================= Profil

export function ProfileTab() {
  const { me, reload } = useMe()
  const [f, setF] = useState({ displayName: me.displayName ?? '', title: me.title ?? '', email: me.email ?? '', phone: me.phone ?? '' })
  const [busy, setBusy] = useState(false)
  const set = (k: keyof typeof f, v: string) => setF((x) => ({ ...x, [k]: v }))
  const emailBad = !!f.email.trim() && !EMAIL_RE.test(f.email.trim())
  const dirty = f.displayName !== (me.displayName ?? '') || f.title !== (me.title ?? '') || f.email !== (me.email ?? '') || f.phone !== (me.phone ?? '')

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true)
    try {
      await api.put<Me>('/api/me/profile', { displayName: f.displayName.trim(), title: f.title.trim(), email: f.email.trim(), phone: f.phone.trim() })
      await reload()
      toast.ok('Profilin kaydedildi')
    } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }

  return (
    <div className="space-y-6">
      <AvatarCard />
      <Card>
        <CardHeader title="Bilgilerin" description="Kişiler uygulamasında ekipteki herkes bu bilgileri görür." />
        <form onSubmit={submit}>
          <CardContent className="grid gap-4 sm:grid-cols-2">
            <Field label="Görünen ad" hint="Boş bırakırsan kullanıcı adın görünür.">
              <Input value={f.displayName} maxLength={64} onChange={(e) => set('displayName', e.target.value)} placeholder={me.username} autoComplete="name" />
            </Field>
            <Field label="Unvan" hint="Örneğin: Yazılım geliştirici">
              <Input value={f.title} maxLength={64} onChange={(e) => set('title', e.target.value)} autoComplete="organization-title" />
            </Field>
            <Field label="E-posta" hint={emailBad ? 'Geçerli bir e-posta adresi yaz' : undefined}>
              <Input type="email" inputMode="email" value={f.email} maxLength={128} onChange={(e) => set('email', e.target.value)} aria-invalid={emailBad} autoComplete="email" />
            </Field>
            <Field label="Telefon">
              <Input type="tel" inputMode="tel" value={f.phone} maxLength={32} onChange={(e) => set('phone', e.target.value)} placeholder="+90 5xx xxx xx xx" autoComplete="tel" />
            </Field>
          </CardContent>
          <CardFooter className="justify-between">
            <span className="truncate text-xs text-muted-foreground">Kullanıcı adı: <span className="font-mono">{me.username}</span></span>
            <Button type="submit" variant="default" loading={busy} disabled={!dirty || emailBad}>Kaydet</Button>
          </CardFooter>
        </form>
      </Card>
    </div>
  )
}

function AvatarCard() {
  const { me, reload, bumpAvatar } = useMe()
  const input = useRef<HTMLInputElement>(null)
  const [file, setFile] = useState<File | null>(null)
  const [preview, setPreview] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => () => { if (preview) URL.revokeObjectURL(preview) }, [preview])

  function pick(f: File | undefined) {
    if (!f) return
    if (!['image/png', 'image/jpeg'].includes(f.type)) return toast.err('Sadece PNG veya JPEG yükleyebilirsin')
    if (f.size > MAX_AVATAR) return toast.err('Fotoğraf en fazla 2 MB olabilir')
    setFile(f)
    setPreview(URL.createObjectURL(f))
  }
  function cancel() {
    setFile(null)
    setPreview('')
    if (input.current) input.current.value = ''
  }

  async function send() {
    if (!file) return
    setBusy(true)
    try {
      const fd = new FormData()
      fd.append('file', file)
      await upload('/api/me/avatar', fd)
      bumpAvatar()
      await reload()
      cancel()
      toast.ok('Profil fotoğrafın güncellendi')
    } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }

  async function remove() {
    try {
      await api.del('/api/me/avatar')
      bumpAvatar()
      await reload()
      toast.ok('Profil fotoğrafın kaldırıldı')
    } catch (e) { toast.err((e as Error).message) }
  }

  return (
    <Card>
      <CardContent className="flex flex-col items-center gap-4 pt-6 sm:flex-row sm:items-center">
        <button type="button" onClick={() => input.current?.click()} className="group relative rounded-full cursor-pointer" aria-label="Fotoğraf seç">
          <Avatar username={me.username} name={me.displayName} has={me.avatar} src={preview || undefined} size={88} />
          <span className="absolute inset-0 grid place-items-center rounded-full bg-black/40 text-white opacity-0 transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100">
            <Camera size={20} />
          </span>
        </button>
        <div className="grid min-w-0 flex-1 gap-1 text-center sm:text-left">
          <div className="font-medium">Profil fotoğrafı</div>
          <p className="text-[13px] text-muted-foreground">
            {file ? 'Önizleme. Beğendiysen yükle.' : 'PNG veya JPEG, en fazla 2 MB. Sunucu fotoğrafı küçültür ve içindeki konum gibi bilgileri siler.'}
          </p>
          <div className="mt-2 flex flex-wrap justify-center gap-2 sm:justify-start">
            {file ? (
              <>
                <Button size="sm" variant="default" onClick={send} loading={busy}><Upload size={14} /> Yükle</Button>
                <Button size="sm" variant="ghost" onClick={cancel} disabled={busy}>Vazgeç</Button>
              </>
            ) : (
              <>
                <Button size="sm" onClick={() => input.current?.click()}><Camera size={14} /> {me.avatar ? 'Değiştir' : 'Fotoğraf seç'}</Button>
                {me.avatar && <ConfirmButton size="sm" variant="ghost" onConfirm={remove} confirmText="Kaldırılsın mı?"><Trash2 size={14} /> Kaldır</ConfirmButton>}
              </>
            )}
          </div>
        </div>
        <input ref={input} type="file" accept="image/png,image/jpeg" hidden onChange={(e) => pick(e.target.files?.[0])} />
      </CardContent>
    </Card>
  )
}

// ======================================================================= Güvenlik

export function SecurityTab() {
  return (
    <div className="space-y-6">
      <PasswordCard />
      <TwoFACard />
      <SessionsCard />
    </div>
  )
}

function PasswordCard() {
  const [cur, setCur] = useState('')
  const [nw, setNw] = useState('')
  const [nw2, setNw2] = useState('')
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true); setErr(null)
    try {
      await api.post('/api/me/password', { currentPassword: cur, newPassword: nw, code })
      toast.ok('Şifren değiştirildi. Diğer cihazlardaki oturumların kapatıldı.')
      setCur(''); setNw(''); setNw2(''); setCode('')
    } catch (e) {
      setErr((e as Error).message)
      setCode('')
    } finally { setBusy(false) }
  }

  return (
    <Card>
      <CardHeader title="Şifre" description="Değiştirdiğinde diğer cihazlardaki oturumların kapanır." />
      <form onSubmit={submit}>
        <CardContent className="grid max-w-md gap-4">
          <Field label="Mevcut şifre"><Input type="password" autoComplete="current-password" value={cur} onChange={(e) => setCur(e.target.value)} required /></Field>
          <NewPasswordFields pw={nw} pw2={nw2} onPw={setNw} onPw2={setNw2} />
          <Field label="Doğrulama kodu" hint="Authenticator uygulamandaki 6 haneli kod">
            <OtpInput value={code} onChange={setCode} />
          </Field>
          {err && <ErrorBox>{err}</ErrorBox>}
        </CardContent>
        <CardFooter className="justify-end">
          <Button type="submit" variant="default" loading={busy} disabled={!cur || !passwordOk(nw, nw2) || code.length !== 6}><KeyRound size={14} /> Şifreyi değiştir</Button>
        </CardFooter>
      </form>
    </Card>
  )
}

function TwoFACard() {
  const [step, setStep] = useState<0 | 1 | 2>(0)
  const [cur, setCur] = useState('')
  const [secret, setSecret] = useState<{ secret: string; url: string } | null>(null)
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  function reset() { setStep(0); setCur(''); setSecret(null); setCode(''); setErr(null) }

  async function start(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true); setErr(null)
    try {
      setSecret(await api.post<{ secret: string; url: string }>('/api/me/2fa/start', { currentPassword: cur }))
      setCur('')
      setStep(2)
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  async function confirm(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true); setErr(null)
    try {
      await api.post('/api/me/2fa/confirm', { code })
      toast.ok('2FA yenilendi. Artık yeni koddan giriş yapacaksın; diğer oturumların kapatıldı.')
      reset()
    } catch (e) { setErr((e as Error).message); setCode('') } finally { setBusy(false) }
  }

  return (
    <Card>
      <CardHeader title="İki adımlı doğrulama (2FA)" description="Telefonunu değiştirdiysen veya authenticator uygulamasını yeniden kurduysan buradan yeni bir QR oluştur."
        action={<Tag tone="yesil"><ShieldCheck size={12} /> Açık</Tag>} />
      <CardContent>
        {step === 0 && (
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <p className="text-sm text-muted-foreground">Yeni kodu onaylayana kadar eskisi çalışmaya devam eder.</p>
            <Button onClick={() => setStep(1)} className="shrink-0">2FA'yı yeniden kur</Button>
          </div>
        )}
        {step === 1 && (
          <form onSubmit={start} className="grid max-w-md gap-4">
            <Field label="Mevcut şifren" hint="Devam etmek için şifreni doğrula">
              <Input type="password" autoComplete="current-password" value={cur} onChange={(e) => setCur(e.target.value)} autoFocus required />
            </Field>
            {err && <ErrorBox>{err}</ErrorBox>}
            <div className="flex gap-2">
              <Button type="button" variant="ghost" onClick={reset}>Vazgeç</Button>
              <Button type="submit" variant="default" loading={busy} disabled={!cur}>QR oluştur</Button>
            </div>
          </form>
        )}
        {step === 2 && secret && (
          <form onSubmit={confirm} className="grid gap-5">
            <TwoFAQR secret={secret.secret} url={secret.url} />
            <Field label="Yeni uygulamadaki 6 haneli kod">
              <OtpInput value={code} onChange={setCode} />
            </Field>
            {err && <ErrorBox>{err}</ErrorBox>}
            <div className="flex flex-wrap justify-end gap-2">
              <Button type="button" variant="ghost" onClick={reset}>Vazgeç</Button>
              <Button type="submit" variant="default" loading={busy} disabled={code.length !== 6}>Yeni 2FA'yı etkinleştir</Button>
            </div>
          </form>
        )}
      </CardContent>
    </Card>
  )
}

function SessionsCard() {
  const { me } = useMe()
  const { data, error, reload } = usePoll<SessionT[]>('/api/auth/sessions', 30000)
  // Eski sunucular herkesin oturumunu döndürebilir; sadece kendi oturumlarımızı gösteririz
  const list = (data ?? []).filter((s) => !s.username || s.username === me.username)
  const others = list.filter((s) => !s.current).length

  async function end(id: string) {
    try { await api.del(`/api/auth/sessions/${encodeURIComponent(id)}`); toast.ok('Oturum sonlandırıldı'); reload() } catch (e) { toast.err((e as Error).message) }
  }
  async function endOthers() {
    try {
      const r = await api.post<{ closed?: number }>('/api/auth/sessions/kill-others')
      toast.ok(r.closed !== undefined ? `${r.closed} oturum kapatıldı` : 'Diğer oturumlar kapatıldı')
      reload()
    } catch (e) { toast.err((e as Error).message) }
  }

  return (
    <Card>
      <CardHeader title="Açık oturumlar" description="Tanımadığın bir cihaz görürsen sonlandır ve şifreni değiştir."
        action={others > 0 ? <ConfirmButton size="sm" onConfirm={endOthers} confirmText="Hepsi kapansın mı?"><LogOut size={14} /> Diğerlerini kapat</ConfirmButton> : undefined} />
      <CardContent className="pb-3">
        {error && !data ? <ErrorBox>{error}</ErrorBox> : !data ? <Loading /> : <SessionList list={list} onEnd={end} />}
      </CardContent>
    </Card>
  )
}
