import { useEffect, useState } from 'react'
import { CheckCircle2, ShieldCheck, Trash2 } from 'lucide-react'
import { api, type NginxDefaultPlan, type NginxDefaultSite } from '../lib/api'
import { Alert, Button, ConfirmButton, Dialog, ErrorBox, Loading, Tag, toast } from '../components/ui'

const base = (f: string) => f.split('/').pop() || f
const names = (n: string[]) => (n.length ? n.join(' ') : 'server_name yok')
const addr = (s: NginxDefaultSite) => (s.addr === '*' ? 'IPv4' : s.addr === '[::]' ? 'IPv6' : s.addr)

// Güvenlik sayfasındaki "Tanımsız alan adıyla gelen istekler" kontrolünün düzeltme penceresi:
// önizleme (ne değişecek, çakışmalar, etkilenecek siteler) → onay → sonuç.
export function NginxDefaultFix({ open, onClose, onDone }: { open: boolean; onClose: () => void; onDone: () => void }) {
  const [plan, setPlan] = useState<NginxDefaultPlan | null>(null)
  const [err, setErr] = useState('')
  const [confirm, setConfirm] = useState(false)
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState<{ changed: string[]; removed?: boolean } | null>(null)
  const [showConfig, setShowConfig] = useState(false)

  function load() {
    setPlan(null); setErr('')
    api.get<NginxDefaultPlan>('/api/nginx/default-site').then(setPlan).catch((e) => setErr((e as Error).message))
  }
  useEffect(() => {
    if (!open) return
    setConfirm(false); setDone(null); setShowConfig(false)
    load()
  }, [open])

  async function apply() {
    setBusy(true); setErr('')
    try {
      const r = await api.post<{ changed: string[] }>('/api/nginx/default-site', { confirm })
      setDone({ changed: r.changed })
      toast.ok('Varsayılan site kuruldu')
      onDone()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  async function remove() {
    setBusy(true); setErr('')
    try {
      const r = await api.del<{ changed: string[] }>('/api/nginx/default-site')
      setDone({ changed: r.changed, removed: true })
      toast.ok('Varsayılan site kaldırıldı')
      onDone()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  const needCheck = !!plan && (plan.needsConfirm || plan.relying.length > 0)
  const footer = done ? <Button variant="default" onClick={onClose}>Kapat</Button> : (
    <>
      {plan?.status.installed && (
        <ConfirmButton variant="ghost" className="mr-auto text-destructive" onConfirm={remove} loading={busy} confirmText="Kaldırılsın mı?">
          <Trash2 size={14} /> Kaldır
        </ConfirmButton>
      )}
      <Button onClick={onClose}>Vazgeç</Button>
      <Button variant="default" onClick={apply} loading={busy} disabled={!plan?.canApply || (needCheck && !confirm)}>
        <ShieldCheck size={14} /> {plan?.status.installed ? 'Yeniden kur' : 'Düzelt'}
      </Button>
    </>
  )

  return (
    <Dialog open={open} onClose={onClose} wide title="Tanımsız alan adlarını reddet"
      description="Sunucuda tanımlı olmayan bir alan adıyla veya doğrudan IP adresiyle gelen istekler, varsayılan olan siteye düşer. Kokpit'in varsayılan sitesi bu istekleri reddeder."
      footer={footer}>
      {err && <div className="mb-4"><ErrorBox>{err}</ErrorBox></div>}
      {done ? (
        <div className="space-y-3">
          <Alert tone="yesil" title={done.removed ? 'Varsayılan site kaldırıldı' : 'Varsayılan site kuruldu'}>
            {done.removed
              ? 'Nginx yeniden yüklendi. Tanımsız alan adlarıyla gelen istekler yine ilk siteye gidecek.'
              : 'nginx -t doğrulaması geçti ve Nginx yeniden yüklendi. Diğer siteler kendi alan adlarıyla çalışmaya devam eder.'}
          </Alert>
          {done.changed.length > 0 && (
            <ul className="space-y-1 text-sm">
              {done.changed.map((c) => <li key={c} className="flex items-center gap-2"><CheckCircle2 size={14} className="text-success" /><span className="font-mono text-xs">{c}</span></li>)}
            </ul>
          )}
        </div>
      ) : !plan ? (!err && <Loading />) : (
        <div className="space-y-5 text-sm">
          {plan.status.sites.length > 0 && (
            <div>
              <div className="mb-2 font-medium">Şu anki durum</div>
              <ul className="divide-y rounded-lg border">
                {plan.status.sites.map((s, i) => (
                  <li key={i} className="flex flex-wrap items-center gap-2 px-3 py-2">
                    <span className="w-24 shrink-0 font-mono text-xs">{s.port} · {addr(s)}</span>
                    <span className="min-w-0 flex-1 truncate"><span className="font-mono text-xs">{base(s.file)}</span> <span className="text-muted-foreground">({names(s.serverNames)})</span></span>
                    {s.reject ? <Tag tone="yesil">reddediyor</Tag> : <Tag tone="amber">siteyi gösteriyor</Tag>}
                  </li>
                ))}
              </ul>
            </div>
          )}

          {plan.blocking.length > 0 && (
            <ErrorBox>
              {plan.reason}
              {plan.blocking.map((c) => (
                <div key={c.file} className="mt-2"><span className="font-mono text-xs">{c.file}</span> ({c.ports.join(', ')}): {c.reason}</div>
              ))}
            </ErrorBox>
          )}
          {!plan.canApply && plan.blocking.length === 0 && plan.reason && <ErrorBox>{plan.reason}</ErrorBox>}

          {plan.canApply && (
            <div>
              <div className="mb-2 font-medium">Yapılacak değişiklikler</div>
              <ul className="list-disc space-y-1 pl-5 text-muted-foreground">
                {plan.changes.map((c) => <li key={c}>{c}</li>)}
              </ul>
              <Button size="sm" variant="ghost" className="mt-1 -ml-2" onClick={() => setShowConfig((x) => !x)}>{showConfig ? 'Ayar dosyasını gizle' : 'Ayar dosyasını göster'}</Button>
              {showConfig && <pre className="mt-1 overflow-x-auto rounded-md border bg-background p-3 font-mono text-xs">{plan.config}</pre>}
            </div>
          )}

          {plan.conflicts.map((c) => (
            <Alert key={c.file} tone="amber" title={`Başka bir varsayılan site var: ${base(c.file)} (${c.ports.join(', ')})`}>{c.reason}</Alert>
          ))}

          {plan.relying.length > 0 && (
            <Alert tone="amber" title="Bu siteler etkilenebilir">
              <ul className="mt-1 space-y-1.5">
                {plan.relying.map((r, i) => (
                  <li key={i}><span className="font-mono text-xs text-foreground">{base(r.file)}</span> <span>({names(r.serverNames)} · {r.ports.join(', ')})</span>: {r.why}</li>
                ))}
              </ul>
            </Alert>
          )}

          {plan.notes.map((n) => <p key={n} className="text-xs text-muted-foreground">{n}</p>)}

          {plan.canApply && needCheck && (
            <label className="flex cursor-pointer items-start gap-2 rounded-lg border p-3">
              <input type="checkbox" checked={confirm} onChange={(e) => setConfirm(e.target.checked)} className="mt-0.5 accent-[var(--brand)]" />
              <span>{plan.needsConfirm && plan.relying.length > 0
                ? "Ubuntu'nun default sitesinin bağlantısının kaldırılmasını onaylıyorum; listelenen sitelerin tanımsız alan adlarına artık yanıt vermeyeceğini biliyorum."
                : plan.needsConfirm ? "Ubuntu'nun default sitesinin bağlantısının kaldırılmasını onaylıyorum."
                  : 'Listelenen sitelerin tanımsız alan adlarına artık yanıt vermeyeceğini biliyorum.'}</span>
            </label>
          )}
        </div>
      )}
    </Dialog>
  )
}
