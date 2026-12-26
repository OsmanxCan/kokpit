import { useRef, useState } from 'react'
import { CircleAlert, Lock, ShieldCheck } from 'lucide-react'
import { api, ApiError } from '../lib/api'
import { Button, Field, Input, Card, cn } from '../components/ui'
import { Logo } from '../components/Layout'

export function Login({ onDone }: { onDone: () => void }) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  // blocked: hesap askıda veya çalışma alanı kapalı gibi, tekrar denemenin işe yaramadığı durumlar (403)
  const [err, setErr] = useState<{ text: string; blocked: boolean } | null>(null)
  const [busy, setBusy] = useState(false)
  const codeRef = useRef<HTMLInputElement>(null)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true)
    setErr(null)
    try {
      await api.post('/api/auth/login', { username, password, code })
      onDone()
    } catch (e) {
      setErr(e instanceof ApiError ? { text: e.message, blocked: e.status === 403 } : { text: 'Sunucuya ulaşılamadı. İnternet bağlantını kontrol edip tekrar dene.', blocked: false })
      setCode('')
      codeRef.current?.focus()
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="min-h-dvh grid place-items-center px-4 bg-sidebar">
      <div className="w-full max-w-sm sayfa-gir">
        <div className="flex flex-col items-center text-center mb-6">
          <Logo size={44} />
          <h1 className="text-xl font-semibold tracking-tight mt-4">Kokpit'e giriş yap</h1>
          <p className="text-sm text-muted-foreground mt-1">Şifren ve authenticator kodunla devam et</p>
        </div>
        <Card className="p-6">
          <form onSubmit={submit} className="grid gap-4">
            <Field label="Kullanıcı adı" htmlFor="u">
              <Input id="u" autoComplete="username" autoFocus value={username} onChange={(e) => setUsername(e.target.value)} required />
            </Field>
            <Field label="Şifre" htmlFor="p">
              <Input id="p" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required />
            </Field>
            <Field label="Doğrulama kodu" htmlFor="c">
              <Input
                id="c"
                ref={codeRef}
                className="h-11 font-mono tracking-[0.5em] text-center text-lg"
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                placeholder="000000"
                value={code}
                onChange={(e) => setCode(e.target.value.replace(/\D/g, ''))}
                required
              />
            </Field>
            {err && (
              <div role="alert" className={cn('flex items-start gap-2.5 rounded-lg border px-3.5 py-3 text-sm',
                err.blocked ? 'border-warning/40 bg-warning/10' : 'border-destructive/30 bg-destructive/10 text-destructive')}>
                {err.blocked ? <Lock size={16} className="mt-0.5 shrink-0 text-warning" /> : <CircleAlert size={16} className="mt-0.5 shrink-0" />}
                <div className="min-w-0">
                  {err.blocked && <div className="font-medium">Giriş yapılamıyor</div>}
                  <div className={err.blocked ? 'text-muted-foreground' : ''}>{err.text}</div>
                  {err.blocked && <div className="mt-1 text-xs text-muted-foreground">Bu durum şifreden kaynaklanmıyor; panel yöneticisiyle iletişime geç.</div>}
                </div>
              </div>
            )}
            <Button type="submit" variant="default" loading={busy} className="w-full mt-1">Giriş yap</Button>
          </form>
        </Card>
        <p className="text-xs text-muted-foreground mt-4 flex items-center justify-center gap-1.5">
          <ShieldCheck size={13} /> 5 hatalı denemede IP 15 dakika kilitlenir.
        </p>
      </div>
    </div>
  )
}
