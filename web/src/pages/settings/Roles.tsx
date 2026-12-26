// Ayarlar → Sistem → Roller (sadece yönetici): hazır roller salt okunur, özel roller düzenlenebilir.
import { useState } from 'react'
import { Lock, Pencil, Plus, ShieldCheck, Trash2, Eye } from 'lucide-react'
import { api, type AppId, type Level, type Role } from '../../lib/api'
import type { Conn } from '../../lib/db'
import { usePoll } from '../../lib/hooks'
import { Button, Card, CardHeader, ConfirmButton, Dialog, ErrorBox, Field, Input, Loading, Tag, cn, toast } from '../../components/ui'
import { EngineTag } from '../../components/db/common'

const appNames: { id: AppId; name: string; soon?: boolean }[] = [
  { id: 'database', name: 'Veritabanları' },
  { id: 'contacts', name: 'Kişiler' },
  { id: 'notes', name: 'Notlar' },
  { id: 'tasks', name: 'Görevler' },
  { id: 'files', name: 'Dosyalar' },
  { id: 'gallery', name: 'Galeri' },
  { id: 'media', name: 'Medya' },
  { id: 'chat', name: 'Sohbet' },
]

const levels: { id: Level; name: string }[] = [
  { id: 'none', name: 'Yok' },
  { id: 'view', name: 'Görüntüle' },
  { id: 'edit', name: 'Düzenle' },
  { id: 'manage', name: 'Yönet' },
]
const levelName = Object.fromEntries(levels.map((l) => [l.id, l.name])) as Record<Level, string>

const generic: Record<Level, string> = {
  none: 'Uygulamayı göremez.',
  view: 'Uygulamayı açar ve içeriği görür; bir şey değiştiremez.',
  edit: 'İçerik ekler, düzenler ve siler.',
  manage: 'Düzenlemeye ek olarak uygulamanın ayarlarını ve başkalarının içeriğini yönetir.',
}
const explain: Partial<Record<AppId, Partial<Record<Level, string>>>> = {
  database: {
    view: 'İzin verilen bağlantıları gezer, okuma sorguları çalıştırır, dışa aktarır ve döküm alır.',
    edit: 'Ek olarak satır düzenler, veri değiştiren sorgu ve içe aktarma yapar, sorgu kaydeder.',
    manage: 'Ek olarak bağlantı ekler, düzenler ve siler.',
  },
  contacts: {
    view: 'Ekip rehberini ve iletişim bilgilerini görür.',
    edit: 'Şimdilik görüntülemeyle aynı: rehbere kişileri yönetici ekler.',
    manage: 'Şimdilik görüntülemeyle aynı: rehbere kişileri yönetici ekler.',
  },
}
const explainOf = (app: AppId, l: Level) => explain[app]?.[l] ?? generic[l]

export function RolesTab() {
  const { data, error, reload } = usePoll<Role[]>('/api/roles')
  const [edit, setEdit] = useState<Role | 'new' | null>(null)

  if (error && !data) return <ErrorBox>{error}</ErrorBox>
  if (!data) return <Loading />

  async function remove(r: Role) {
    try { await api.del(`/api/roles/${encodeURIComponent(r.id)}`); toast.ok(`${r.name} rolü silindi`); reload() } catch (e) { toast.err((e as Error).message) }
  }

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader title={`${data.length} rol`} description="Sunucu sayfaları her zaman sadece Yönetici'ye açıktır. Diğer uygulamalar için özel roller tanımlayabilirsin."
          action={<Button size="sm" variant="default" onClick={() => setEdit('new')}><Plus size={14} /> Rol ekle</Button>} />
        <ul className="divide-y border-t">
          {data.map((r) => (
            <li key={r.id} className="flex items-start gap-3 px-4 py-3 sm:px-6">
              <div className={cn('mt-0.5 grid size-9 shrink-0 place-items-center rounded-lg', r.id === 'admin' ? 'bg-brand/15 text-brand' : 'bg-muted text-muted-foreground')}>
                <ShieldCheck size={16} />
              </div>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-sm font-medium">{r.name}</span>
                  {r.builtin && <Tag><Lock size={10} /> Hazır</Tag>}
                  <span className="text-xs text-muted-foreground">{r.userCount} kullanıcı</span>
                </div>
                {r.description && <p className="mt-0.5 text-[13px] text-muted-foreground">{r.description}</p>}
                <div className="mt-2 flex flex-wrap gap-1">
                  {r.id === 'admin' ? <Tag tone="amber">Sunucu paneli dahil her şey</Tag> : appNames.filter((a) => (r.apps[a.id] ?? 'none') !== 'none').map((a) => (
                    <Tag key={a.id}>{a.name}: {levelName[r.apps[a.id]!]}</Tag>
                  ))}
                  {r.id !== 'admin' && appNames.every((a) => (r.apps[a.id] ?? 'none') === 'none') && <span className="text-xs text-muted-foreground">Hiçbir uygulamaya erişimi yok</span>}
                </div>
              </div>
              <div className="flex shrink-0 items-center">
                {r.builtin ? (
                  <Button variant="ghost" size="icon" onClick={() => setEdit(r)} aria-label={`${r.name} rolünü görüntüle`}><Eye size={15} /></Button>
                ) : (
                  <>
                    <Button variant="ghost" size="icon" onClick={() => setEdit(r)} aria-label={`${r.name} rolünü düzenle`}><Pencil size={15} /></Button>
                    {r.userCount > 0 ? (
                      <Button variant="ghost" size="icon" disabled title="Bu role atanmış kullanıcılar var; önce onların rolünü değiştir" aria-label="Silinemez"><Trash2 size={15} /></Button>
                    ) : (
                      <ConfirmButton variant="ghost" size="icon" onConfirm={() => remove(r)} confirmText="Sil" aria-label={`${r.name} rolünü sil`}><Trash2 size={15} /></ConfirmButton>
                    )}
                  </>
                )}
              </div>
            </li>
          ))}
        </ul>
      </Card>
      <DbHostsCard />
      {edit && <RoleEditor role={edit === 'new' ? null : edit} onClose={() => setEdit(null)} onSaved={() => { setEdit(null); reload() }} />}
    </div>
  )
}

function RoleEditor({ role, onClose, onSaved }: { role: Role | null; onClose: () => void; onSaved: () => void }) {
  const ro = !!role?.builtin
  const [name, setName] = useState(role?.name ?? '')
  const [desc, setDesc] = useState(role?.description ?? '')
  const [apps, setApps] = useState<Partial<Record<AppId, Level>>>(role?.apps ?? { contacts: 'view' })
  const [conns, setConns] = useState<string[]>(role?.dbConnections ?? [])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const dbOn = (apps.database ?? 'none') !== 'none'
  const connList = usePoll<Conn[]>('/api/db/connections')
  const sys = usePoll<{ workspace?: { connId?: string } }>('/api/settings')
  const wsConn = sys.data?.workspace?.connId ?? ''

  async function submit() {
    setBusy(true); setErr(null)
    const body = { name: name.trim(), description: desc.trim(), apps, dbConnections: dbOn ? conns : [] }
    try {
      if (role) await api.put(`/api/roles/${encodeURIComponent(role.id)}`, body)
      else await api.post('/api/roles', body)
      toast.ok(role ? 'Rol kaydedildi' : 'Rol oluşturuldu')
      onSaved()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  return (
    <Dialog open onClose={onClose} wide title={ro ? role!.name : role ? 'Rolü düzenle' : 'Yeni rol'}
      description={ro ? 'Hazır roller değiştirilemez. Farklı izinler için yeni bir rol oluştur.' : 'Her uygulama için bu roldeki kişilerin ne yapabileceğini seç.'}
      footer={ro ? <Button onClick={onClose}>Kapat</Button> : (
        <><Button variant="ghost" onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={submit} loading={busy} disabled={!name.trim()}>{role ? 'Kaydet' : 'Oluştur'}</Button></>
      )}>
      <div className="grid gap-5">
        {!ro && (
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Rol adı"><Input value={name} maxLength={48} onChange={(e) => setName(e.target.value)} placeholder="Örneğin: Muhasebe" autoFocus /></Field>
            <Field label="Açıklama" hint="İsteğe bağlı"><Input value={desc} maxLength={200} onChange={(e) => setDesc(e.target.value)} /></Field>
          </div>
        )}
        {ro && role!.id === 'admin' && (
          <p className="rounded-lg border border-warning/30 bg-warning/10 px-3 py-2 text-[13px]">Yönetici sunucu paneli, sistem ayarları ve bütün uygulamalar dahil her şeye erişir. Bütün veritabanı bağlantılarını görür.</p>
        )}

        <div className="grid gap-1">
          <div className="text-sm font-medium">Uygulama izinleri</div>
          <ul className="divide-y rounded-lg border">
            {appNames.map((a) => {
              const v = apps[a.id] ?? 'none'
              return (
                <li key={a.id} className="grid gap-2 p-3 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-start sm:gap-4">
                  <div className="flex items-center gap-2 sm:pt-1.5">
                    <span className="text-sm font-medium">{a.name}</span>
                    {a.soon && <Tag>yakında</Tag>}
                  </div>
                  <div className="grid gap-1.5">
                    <div role="radiogroup" aria-label={`${a.name} izni`} className="grid grid-cols-4 rounded-lg bg-muted p-[3px]">
                      {levels.map((l) => (
                        <button key={l.id} type="button" role="radio" aria-checked={v === l.id} disabled={ro}
                          onClick={() => setApps((x) => ({ ...x, [a.id]: l.id }))}
                          className={cn('h-8 rounded-md px-1 text-[13px] font-medium transition-all disabled:cursor-default',
                            v === l.id ? 'bg-background text-foreground shadow-sm dark:bg-input/40' : 'text-muted-foreground enabled:hover:text-foreground enabled:cursor-pointer')}>
                          {l.name}
                        </button>
                      ))}
                    </div>
                    <p className="text-xs text-muted-foreground">{explainOf(a.id, v)}</p>
                  </div>
                </li>
              )
            })}
          </ul>
        </div>

        {dbOn && role?.id !== 'admin' && (
          <div className="grid gap-2">
            <div>
              <div className="text-sm font-medium">Görebileceği veritabanı bağlantıları</div>
              <p className="text-xs text-muted-foreground">Seçilmeyen bağlantılar bu roldeki kişilere hiç görünmez. Hiçbirini seçmezsen Veritabanları uygulaması boş açılır.</p>
            </div>
            {connList.error && !connList.data ? <ErrorBox>{connList.error}</ErrorBox> : !connList.data ? <Loading /> : connList.data.length === 0 ? (
              <p className="rounded-lg border border-dashed p-3 text-[13px] text-muted-foreground">Henüz bağlantı yok. Veritabanları uygulamasından ekleyebilirsin.</p>
            ) : (
              <ul className="grid gap-1.5 sm:grid-cols-2">
                {connList.data.filter((c) => c.id !== wsConn).map((c) => {
                  const on = conns.includes(c.id)
                  return (
                    <li key={c.id}>
                      <label className={cn('flex items-center gap-2.5 rounded-lg border p-2.5 text-sm', !ro && 'cursor-pointer hover:bg-accent/50', on && 'border-foreground/30 bg-muted/40')}>
                        <input type="checkbox" checked={on} disabled={ro} className="size-4 accent-current"
                          onChange={(e) => setConns((x) => e.target.checked ? [...x, c.id] : x.filter((i) => i !== c.id))} />
                        <span className="min-w-0 flex-1 truncate">{c.name}</span>
                        <EngineTag engine={c.engine} />
                      </label>
                    </li>
                  )
                })}
              </ul>
            )}
          </div>
        )}
        {err && <ErrorBox>{err}</ErrorBox>}
      </div>
    </Dialog>
  )
}

// Yönetici olmayanların veritabanı bağlantısı açabileceği adresler (iç ağ yoklamasına karşı)
function DbHostsCard() {
  const { data, error, setData } = usePoll<{ dbAllowedHosts?: string[] }>('/api/settings')
  const [text, setText] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  if (error && !data) return <ErrorBox>{error}</ErrorBox>
  if (!data) return null
  const value = text ?? (data.dbAllowedHosts ?? []).join('\n')
  async function save() {
    setBusy(true)
    try {
      const hosts = value.split(/[\n,]+/).map((x) => x.trim()).filter(Boolean)
      const res = await api.put<{ dbAllowedHosts?: string[] }>('/api/settings', { dbAllowedHosts: hosts })
      setData((d) => (d ? { ...d, dbAllowedHosts: res.dbAllowedHosts ?? hosts } : d))
      setText(null)
      toast.ok('Kaydedildi')
    } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Card>
      <CardHeader title="Veritabanı bağlantı adresleri"
        description="Veritabanları'nda &quot;yönet&quot; yetkisi olan, yönetici olmayan kişiler sadece buradaki adreslere yeni bağlantı açabilir. Böylece panel iç ağdaki servisleri yoklamak için kullanılamaz. Her satıra bir alan adı, IP veya aralık (10.0.0.0/24) yaz. Boş bırakırsan sadece yöneticiler yeni adres ekleyebilir." />
      <div className="space-y-3 border-t px-4 py-4 sm:px-6">
        <textarea value={value} onChange={(e) => setText(e.target.value)} rows={4} spellCheck={false}
          placeholder={'db.ornek.com\n10.0.0.0/24'}
          className="w-full rounded-md border bg-transparent px-3 py-2 font-mono text-sm outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50" />
        <div className="flex justify-end">
          <Button size="sm" variant="default" onClick={save} disabled={busy || text === null}>Kaydet</Button>
        </div>
      </div>
    </Card>
  )
}
