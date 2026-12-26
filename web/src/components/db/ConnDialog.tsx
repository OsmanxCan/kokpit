// Bağlantı ekleme / düzenleme penceresi ve bağlantı testi.
import { useEffect, useRef, useState } from 'react'
import { CheckCircle2, PlugZap } from 'lucide-react'
import { api } from '../../lib/api'
import { defaultPort, engineLabel, type Conn, type ConnBody, type ConnTest, type Engine, type TlsMode } from '../../lib/db'
import { Alert, Button, Dialog, ErrorBox, Field, Input, Select, Switch, Tag, toast } from '../ui'

const tlsHelp: Record<TlsMode, string> = {
  off: 'Şifreleme yok. Sadece bu sunucudaki (127.0.0.1) veritabanı için uygundur.',
  prefer: 'Sunucu destekliyorsa şifreli bağlanır, desteklemiyorsa şifresiz devam eder.',
  require: 'Şifreli bağlantı zorunlu. Sertifika doğrulanmaz, araya girmeye karşı tam koruma sağlamaz.',
  verify: 'Şifreli bağlantı zorunlu ve sunucu sertifikası ile adı doğrulanır. Uzak sunucular için en güvenlisi.',
}

const empty = (): ConnBody => ({ name: '', engine: 'mysql', host: '127.0.0.1', port: 3306, user: '', password: '', database: '', tls: 'prefer', readOnly: false })

const isLocal = (h: string) => ['127.0.0.1', 'localhost', '::1', ''].includes(h.trim())

export function ConnDialog({ open, conn, onClose, onSaved }: { open: boolean; conn: Conn | null; onClose: () => void; onSaved: (c: Conn) => void }) {
  const [f, setF] = useState<ConnBody>(empty)
  const [portText, setPortText] = useState('3306')
  const [busy, setBusy] = useState(false)
  const [testing, setTesting] = useState(false)
  const [test, setTest] = useState<ConnTest | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const resultRef = useRef<HTMLDivElement>(null)

  // Test sonucu formun altında; telefonda görünür olsun diye oraya kaydır
  useEffect(() => {
    if (test || err) resultRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  }, [test, err])

  useEffect(() => {
    if (!open) return
    const v = conn ? { name: conn.name, engine: conn.engine, host: conn.host, port: conn.port, user: conn.user, password: '', database: conn.database, tls: conn.tls, readOnly: conn.readOnly } : empty()
    setF(v)
    setPortText(String(v.port))
    setTest(null)
    setErr(null)
  }, [open, conn])

  const set = <K extends keyof ConnBody>(k: K, v: ConnBody[K]) => { setF((o) => ({ ...o, [k]: v })); setTest(null) }

  const setEngine = (e: Engine) => {
    // Port hâlâ eski motorun varsayılanıysa yeni motorun varsayılanına geç
    const p = Number(portText)
    if (!portText || p === defaultPort(f.engine) || p === 3306 || p === 5432) setPortText(String(defaultPort(e)))
    set('engine', e)
  }

  const body = (): ConnBody => ({ ...f, name: f.name.trim(), host: f.host.trim(), user: f.user.trim(), database: f.database.trim(), port: Number(portText) || defaultPort(f.engine) })

  const valid = f.name.trim() && f.host.trim() && f.user.trim() && Number(portText) > 0 && Number(portText) < 65536

  async function runTest() {
    setTesting(true)
    setTest(null)
    setErr(null)
    try {
      const b = body()
      const req: Record<string, unknown> = conn ? { id: conn.id, ...b } : { ...b }
      if (conn && !b.password) delete req.password
      setTest(await api.post<ConnTest>('/api/db/test', req))
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setTesting(false)
    }
  }

  async function save() {
    setBusy(true)
    setErr(null)
    try {
      const c = conn ? await api.put<Conn>(`/api/db/connections/${encodeURIComponent(conn.id)}`, body()) : await api.post<Conn>('/api/db/connections', body())
      toast.ok(conn ? 'Bağlantı güncellendi' : 'Bağlantı eklendi')
      onSaved(c)
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      wide
      title={conn ? 'Bağlantıyı düzenle' : 'Bağlantı ekle'}
      description="Şifre Kokpit'in veri klasöründe şifreli saklanır, tarayıcıya geri gönderilmez."
      footer={<>
        <Button onClick={runTest} loading={testing} disabled={!valid}><PlugZap size={14} /> Bağlantıyı test et</Button>
        <Button variant="default" onClick={save} loading={busy} disabled={!valid}>Kaydet</Button>
      </>}
    >
      <div className="grid gap-4">
        <Field label="Ad" hint="Listede görünecek ad, ör. “Blog veritabanı”."><Input value={f.name} onChange={(e) => set('name', e.target.value)} placeholder="Blog veritabanı" autoFocus /></Field>
        <div className="grid gap-4 sm:grid-cols-[1fr_2fr_7rem]">
          <Field label="Motor">
            <Select value={f.engine} onChange={(e) => setEngine(e.target.value as Engine)} className="w-full">
              {(Object.keys(engineLabel) as Engine[]).map((e) => <option key={e} value={e}>{engineLabel[e]}</option>)}
            </Select>
          </Field>
          <Field label="Sunucu"><Input value={f.host} onChange={(e) => set('host', e.target.value)} placeholder="127.0.0.1 veya db.ornek.com" autoCapitalize="off" spellCheck={false} /></Field>
          <Field label="Port"><Input value={portText} onChange={(e) => { setPortText(e.target.value.replace(/\D/g, '')); setTest(null) }} inputMode="numeric" /></Field>
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Kullanıcı"><Input value={f.user} onChange={(e) => set('user', e.target.value)} autoCapitalize="off" autoComplete="off" spellCheck={false} /></Field>
          <Field label="Şifre" hint={conn?.passwordSet ? 'Kayıtlı. Değiştirmek istemiyorsan boş bırak.' : undefined}>
            <Input type="password" value={f.password} onChange={(e) => set('password', e.target.value)} autoComplete="new-password"
              placeholder={conn?.passwordSet ? 'Kayıtlı' : ''} />
          </Field>
        </div>
        <Field label="Veritabanı" hint={f.engine === 'postgres' ? 'Boş bırakırsan “postgres” veritabanına bağlanılır; diğerleri listeden seçilebilir.' : 'İsteğe bağlı. Boş bırakırsan kullanıcının erişebildiği tüm veritabanları listelenir.'}>
          <Input value={f.database} onChange={(e) => set('database', e.target.value)} autoCapitalize="off" spellCheck={false} />
        </Field>
        <Field label="TLS" hint={tlsHelp[f.tls]}>
          <Select value={f.tls} onChange={(e) => set('tls', e.target.value as TlsMode)} className="w-full">
            <option value="off">Kapalı</option>
            <option value="prefer">Tercih edilir</option>
            <option value="require">Zorunlu</option>
            <option value="verify">Zorunlu, sertifika doğrulamalı</option>
          </Select>
        </Field>
        <div className="flex items-start justify-between gap-4 rounded-lg border p-3">
          <div className="space-y-0.5">
            <label htmlFor="db-ro" className="text-sm font-medium">Sadece okuma</label>
            <p className="text-[13px] text-muted-foreground">Açıkken bu bağlantıdan veri değiştirilemez. Sorgular veritabanının salt okunur işlemi içinde çalışır.</p>
          </div>
          <Switch id="db-ro" checked={f.readOnly} onChange={(v) => set('readOnly', v)} label="Sadece okuma" />
        </div>

        {!isLocal(f.host) && !test && (
          <Alert tone="mavi" title="Hosting veritabanı mı?">
            Çoğu hosting uzaktan bağlantıyı varsayılan olarak kapatır. Hosting panelindeki “Remote MySQL” (uzak MySQL) bölümüne
            Kokpit sunucusunun IP adresini eklemen gerekir. Sunucu adı olarak çoğunlukla alan adın ya da panelde yazan adres kullanılır.
          </Alert>
        )}

        <div ref={resultRef} className="grid gap-4 empty:hidden">
          {test && <TestResult t={test} />}
          {err && <ErrorBox>{err}</ErrorBox>}
        </div>
      </div>
    </Dialog>
  )
}

export function TestResult({ t }: { t: ConnTest }) {
  const [all, setAll] = useState(false)
  if (!t.ok) {
    return (
      <div className="grid gap-2">
        {t.hint && <Alert tone="amber" title="Ne yapmalı?"><span className="whitespace-pre-wrap">{t.hint}</span></Alert>}
        <ErrorBox>Bağlanılamadı{t.error ? `: ${t.error}` : ''}</ErrorBox>
      </div>
    )
  }
  const privs = t.privileges ?? []
  const shown = all ? privs : privs.slice(0, 8)
  return (
    <div className="grid gap-3 rounded-lg border border-success/30 bg-success/5 p-4 text-sm">
      <div className="flex items-center gap-2 font-medium text-success"><CheckCircle2 size={16} /> Bağlantı başarılı</div>
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
        <dt className="text-muted-foreground">Sürüm</dt><dd className="min-w-0 break-words font-mono text-xs leading-5">{t.version}</dd>
        <dt className="text-muted-foreground">Gecikme</dt><dd>{Math.round(t.latencyMs)} ms</dd>
        <dt className="text-muted-foreground">Kullanıcı</dt><dd className="min-w-0 break-all font-mono text-xs leading-5">{t.currentUser}</dd>
        <dt className="text-muted-foreground">Yazma</dt>
        <dd>{t.canWrite ? <Tag tone="yesil">Yazabilir</Tag> : <Tag tone="amber">Sadece okuyabilir</Tag>}</dd>
      </dl>
      {privs.length > 0 && (
        <div className="grid gap-1.5">
          <div className="text-muted-foreground">Yetkiler</div>
          <div className="flex flex-wrap gap-1">
            {shown.map((p) => <span key={p} className="rounded-md border px-2 py-0.5 font-mono text-[11px] break-all text-muted-foreground">{p}</span>)}
            {privs.length > 8 && <button className="text-xs text-muted-foreground underline cursor-pointer" onClick={() => setAll(!all)}>{all ? 'Daha az' : `+${privs.length - 8} tane daha`}</button>}
          </div>
        </div>
      )}
      {t.hint && <p className="text-muted-foreground whitespace-pre-wrap">{t.hint}</p>}
    </div>
  )
}
