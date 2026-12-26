// Ayarlar → Sistem → Çalışma alanı (sadece yönetici): aç/kapat, veritabanı seç, kur/güncelle, durum.
import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { CircleCheck, CircleAlert, Database, HardDrive, Plus, RefreshCw, Wrench } from 'lucide-react'
import { api, ApiError, type WorkspaceT } from '../../lib/api'
import { engineLabel, type Conn } from '../../lib/db'
import { usePoll } from '../../lib/hooks'
import { useMe } from '../../lib/me'
import { Alert, Button, Card, CardContent, CardHeader, ErrorBox, Field, Input, Loading, Select, Switch, Tag, toast } from '../../components/ui'

export function WorkspaceTab() {
  const ws = usePoll<WorkspaceT>('/api/workspace')
  const conns = usePoll<Conn[]>('/api/db/connections')
  const { reload: reloadMe } = useMe()
  const [connId, setConnId] = useState('')
  const [busy, setBusy] = useState<'' | 'toggle' | 'setup'>('')
  const [setupErr, setSetupErr] = useState<string | null>(null)

  useEffect(() => { if (ws.data) setConnId((c) => c || ws.data!.connId || '') }, [ws.data])

  if (ws.error && !ws.data) return <ErrorBox>{ws.error}</ErrorBox>
  if (!ws.data) return <Loading />
  const d = ws.data
  const list = (conns.data ?? []).filter((c) => ['mysql', 'mariadb', 'postgres'].includes(c.engine))
  const chosen = list.find((c) => c.id === connId)
  const st = d.status ?? { ready: false, migration: 0, latest: 0 }

  async function toggle(enabled: boolean) {
    setBusy('toggle')
    try {
      ws.setData(await api.put<WorkspaceT>('/api/workspace', { enabled, connId: connId || d.connId }))
      toast.ok(enabled ? 'Çalışma alanı açıldı' : 'Çalışma alanı kapatıldı. Veriler silinmedi.')
      reloadMe()
    } catch (e) { toast.err((e as Error).message) } finally { setBusy('') }
  }

  async function setup() {
    setBusy('setup'); setSetupErr(null)
    try {
      let r = await api.post<WorkspaceT>('/api/workspace/setup', { connId })
      // Kurulum seçilen bağlantıyı kaydetmediyse ayrıca kaydet
      if (r.connId !== connId) r = await api.put<WorkspaceT>('/api/workspace', { enabled: r.enabled, connId })
      ws.setData(r)
      if (r.status?.ready) toast.ok('Çalışma alanı veritabanı hazır')
      else if (r.status?.error) setSetupErr(r.status.error)
      reloadMe()
    } catch (e) {
      // 409: veritabanında daha yeni bir Kokpit şeması var; 503: veritabanı hazır değil. Mesaj sunucudan Türkçe gelir.
      setSetupErr((e as Error).message)
      const data = e instanceof ApiError ? e.data : null
      if (data && typeof data === 'object' && 'status' in data && 'enabled' in data) ws.setData(data as WorkspaceT)
      else ws.reload()
    } finally { setBusy('') }
  }

  const needsUpdate = st.ready && st.latest > 0 && st.migration < st.latest
  const changed = !!connId && connId !== d.connId

  return (
    <div className="space-y-6">
      <Card>
        <CardContent className="flex items-start gap-4 pt-6">
          <div className="min-w-0 flex-1 space-y-1">
            <label htmlFor="ws-on" className="text-sm font-medium">Çalışma alanını kullan</label>
            <p className="text-[13px] text-muted-foreground">
              Kapalıyken Kokpit sadece sunucu paneli olarak çalışır ve sadece yöneticiler giriş yapabilir. Kapatmak hiçbir veriyi silmez.
            </p>
          </div>
          <Switch id="ws-on" checked={d.enabled} onChange={toggle} disabled={!!busy} label="Çalışma alanını kullan" />
        </CardContent>
      </Card>

      <Card>
        <CardHeader title="Veritabanı" description="Ekip uygulamaları bütün verilerini bu tek veritabanında tutar." />
        <CardContent className="grid gap-4">
          <div className="grid gap-2 text-[13px] text-muted-foreground sm:grid-cols-2">
            <div className="flex gap-2.5 rounded-lg border p-3">
              <Database size={16} className="mt-0.5 shrink-0" />
              <span>Notlar, görevler, mesajlar ve dosya kayıtları seçtiğin <b className="font-medium text-foreground">MySQL, MariaDB veya PostgreSQL</b> veritabanında, <code className="font-mono text-xs">kokpit_</code> önekli tablolarda durur.</span>
            </div>
            <div className="flex gap-2.5 rounded-lg border p-3">
              <HardDrive size={16} className="mt-0.5 shrink-0" />
              <span>Fotoğraf, video ve belgelerin kendisi veritabanında değil, <b className="font-medium text-foreground">sunucunun diskinde</b> saklanır.</span>
            </div>
          </div>

          {conns.error && !conns.data ? <ErrorBox>{conns.error}</ErrorBox> : !conns.data ? <Loading /> : list.length === 0 ? (
            <Alert tone="amber" title="Önce bir bağlantı ekle">
              Veritabanları uygulamasından bir MySQL, MariaDB veya PostgreSQL bağlantısı ekle, sonra buraya dön.
              <div className="mt-3"><Link to="/veritabanlari"><Button size="sm"><Plus size={14} /> Bağlantı ekle</Button></Link></div>
            </Alert>
          ) : (
            <>
              <Field label="Bağlantı" hint={<>Listede yoksa <Link to="/veritabanlari" className="underline underline-offset-4 text-foreground">Veritabanları</Link> uygulamasından ekle. Bağlantıdaki kullanıcının tablo oluşturma yetkisi olmalı.</>}>
                <Select value={connId} onChange={(e) => setConnId(e.target.value)} className="w-full">
                  {!connId && <option value="">Bağlantı seç</option>}
                  {list.map((c) => <option key={c.id} value={c.id}>{c.name} · {engineLabel[c.engine]}{c.database ? ` · ${c.database}` : ''}</option>)}
                </Select>
              </Field>
              {chosen?.readOnly && (
                <Alert tone="amber" title="Bu bağlantı sadece okuma modunda">Kokpit bu bağlantıyla tablo oluşturamaz. Bağlantı ayarlarından “Sadece okuma”yı kapat veya başka bir bağlantı seç.</Alert>
              )}
              {chosen && !chosen.database && (
                <Alert tone="amber" title="Veritabanı adı belirtilmemiş">Tabloların hangi veritabanına kurulacağı belli olsun diye bağlantı ayarlarında bir veritabanı adı yaz.</Alert>
              )}
              {changed && d.connId && (
                <p className="text-[13px] text-muted-foreground">Bağlantıyı değiştirmek eski veritabanındaki verileri taşımaz; yeni veritabanında boş tablolar kurulur.</p>
              )}
              <div className="flex flex-wrap gap-2">
                <Button variant="default" onClick={setup} loading={busy === 'setup'} disabled={!connId || !!busy || !!chosen?.readOnly}>
                  <Wrench size={14} /> {st.ready && !changed ? 'Güncelle' : 'Kur'}
                </Button>
                <Button variant="ghost" onClick={ws.reload} disabled={!!busy}><RefreshCw size={14} /> Durumu yenile</Button>
              </div>
              {setupErr && <ErrorBox>{setupErr}</ErrorBox>}
            </>
          )}
        </CardContent>
      </Card>

      <QuotaCard value={d.defaultQuotaGB ?? 0} onSaved={(r) => ws.setData(r)} />

      <Card>
        <CardHeader title="Durum" action={st.ready ? <Tag tone="yesil"><CircleCheck size={12} /> Hazır</Tag> : <Tag tone={d.connId ? 'kirmizi' : 'soluk'}>{d.connId ? 'Hazır değil' : 'Kurulmadı'}</Tag>} />
        <CardContent className="grid gap-3">
          {!d.connId ? (
            <p className="text-sm text-muted-foreground">Henüz bir veritabanı kurulmadı. Bağlantıyı seçip “Kur”a bas.</p>
          ) : (
            <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-1.5 text-sm">
              <dt className="text-muted-foreground">Bağlantı</dt>
              <dd className="truncate">{(conns.data ?? []).find((c) => c.id === d.connId)?.name ?? d.connId}</dd>
              <dt className="text-muted-foreground">Motor</dt>
              <dd>{st.engine ? (engineLabel as Record<string, string>)[st.engine] ?? st.engine : '—'}{st.version ? ` ${st.version}` : ''}</dd>
              <dt className="text-muted-foreground">Tablo sürümü</dt>
              <dd>{st.migration} / {st.latest}{needsUpdate && <span className="ml-2 text-warning">güncelleme var</span>}</dd>
            </dl>
          )}
          {needsUpdate && <Alert tone="amber" title="Tablolar güncel değil">Kokpit'in yeni sürümü tablolarda değişiklik getirdi. “Güncelle”ye basınca eksik adımlar uygulanır; mevcut veriler korunur.</Alert>}
          {st.error && (
            <div className="flex items-start gap-2.5 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive">
              <CircleAlert size={16} className="mt-0.5 shrink-0" />
              <span className="min-w-0 break-words">{st.error}</span>
            </div>
          )}
          {!st.ready && d.connId && !st.error && <p className="text-[13px] text-muted-foreground">Veritabanına ulaşılamazsa ekip uygulamaları “bağlantı yok” ekranı gösterir; sunucu paneli etkilenmez.</p>}
        </CardContent>
      </Card>
    </div>
  )
}

// Varsayılan depolama kotası: kendi kotası 0 olan herkes için (Dosyalarım, Galeri, Medya)
function QuotaCard({ value, onSaved }: { value: number; onSaved: (r: WorkspaceT) => void }) {
  const [v, setV] = useState(String(value))
  const [busy, setBusy] = useState(false)
  useEffect(() => { setV(String(value)) }, [value])
  const n = Number(v.trim())
  const bad = v.trim() === '' || !Number.isInteger(n) || n < 0 || n > 1048576
  async function save() {
    if (bad) return
    setBusy(true)
    try {
      const r = await api.put<WorkspaceT>('/api/workspace', { defaultQuotaGB: n })
      onSaved(r)
      toast.ok(n ? `Varsayılan kota ${n} GB` : 'Varsayılan kota: sınırsız')
    } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Card>
      <CardHeader title="Depolama" description="Kullanıcıların dosyaları (çöp kutusu dahil) bu sınırı aşamaz. Kişiye özel kota Kullanıcılar sekmesinden verilir." />
      <CardContent>
        <div className="flex flex-wrap items-end gap-2">
          <div className="min-w-48 flex-1 sm:max-w-xs">
            <Field label="Varsayılan depolama kotası (GB, 0 = sınırsız)">
              <Input inputMode="numeric" value={v} onChange={(e) => setV(e.target.value)} aria-invalid={bad || undefined}
                onKeyDown={(e) => e.key === 'Enter' && save()} className="text-base sm:text-sm" />
            </Field>
          </div>
          <Button onClick={save} loading={busy} disabled={bad || n === value}>Kaydet</Button>
        </div>
        {bad && <p className="mt-2 text-[13px] text-destructive">0 veya pozitif bir tam sayı yaz.</p>}
      </CardContent>
    </Card>
  )
}
