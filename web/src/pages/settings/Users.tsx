// Ayarlar → Sistem → Kullanıcılar (sadece yönetici): davet, rol, askıya alma, oturumlar, silme.
import { useState } from 'react'
import { Ban, CircleCheck, Copy, EllipsisVertical, Link2, LogOut, MonitorSmartphone, Plus, Share2, Trash2, UserCog, HardDrive } from 'lucide-react'
import { api, type InviteResp, type PanelUser, type Role, type SessionT, type WorkspaceT } from '../../lib/api'
import { usePoll } from '../../lib/hooks'
import { bytes, dateTime, timeLeft } from '../../lib/format'
import { Avatar, presence } from '../../components/people'
import { SessionList } from '../../components/account'
import { copyText } from '../../components/db/common'
import { Button, Card, CardHeader, Dialog, Empty, ErrorBox, Field, Input, Loading, Menu, MenuItem, Select, Tag, toast } from '../../components/ui'

const USERNAME_RE = /^[A-Za-z0-9._-]{3,32}$/

export const roleIdOf = (u: PanelUser) => typeof u.role === 'string' ? u.role : u.role?.id ?? ''

function statusTag(u: PanelUser) {
  if (u.status === 'invited') {
    const expired = !!u.inviteExpiresAt && u.inviteExpiresAt * 1000 < Date.now()
    return <Tag tone={expired ? 'kirmizi' : 'mavi'}>{expired ? 'Davetin süresi doldu' : 'Davet edildi'}</Tag>
  }
  if (u.status === 'suspended') return <Tag tone="amber">Askıda</Tag>
  return null
}

type Act = { kind: 'role' | 'sessions' | 'delete' | 'quota' | 'reinvite'; user: PanelUser } | { kind: 'link'; user: string; link: InviteResp } | null

export function UsersTab() {
  const { data, error, reload } = usePoll<{ users: PanelUser[]; me: string }>('/api/users', 30000)
  const roles = usePoll<Role[]>('/api/roles')
  const ws = usePoll<WorkspaceT>('/api/workspace')
  const [inviting, setInviting] = useState(false)
  const [act, setAct] = useState<Act>(null)
  const close = () => setAct(null)

  if (error && !data) return <ErrorBox>{error}</ErrorBox>
  if (!data) return <Loading />

  const roleList = roles.data ?? []
  const roleName = (id: string) => roleList.find((r) => r.id === id)?.name ?? (id === 'admin' ? 'Yönetici' : id === 'member' ? 'Üye' : id)
  const isAdminRole = (id: string) => id === 'admin'
  const activeAdmins = data.users.filter((u) => u.status === 'active' && isAdminRole(roleIdOf(u))).length
  const lastAdmin = (u: PanelUser) => u.status === 'active' && isAdminRole(roleIdOf(u)) && activeAdmins <= 1

  async function setStatus(u: PanelUser, status: 'active' | 'suspended') {
    try {
      await api.put(`/api/users/${encodeURIComponent(u.username)}`, { status })
      toast.ok(status === 'suspended' ? `${u.username} askıya alındı; oturumları kapatıldı` : `${u.username} yeniden etkin`)
      reload()
    } catch (e) { toast.err((e as Error).message) }
  }

  const sorted = [...data.users].sort((a, b) => Number(b.username === data.me) - Number(a.username === data.me))

  return (
    <Card>
      <CardHeader title={`${data.users.length} kullanıcı`} description="Yeni kişileri davet bağlantısıyla eklersin; şifresini ve 2FA'sını kişi kendisi kurar."
        action={<Button size="sm" variant="default" onClick={() => setInviting(true)}><Plus size={14} /> Davet et</Button>} />
      {data.users.length === 0 ? <Empty>Henüz kullanıcı yok.</Empty> : (
        <ul className="divide-y border-t">
          {sorted.map((u) => {
            const self = u.username === data.me
            const rid = roleIdOf(u)
            return (
              <li key={u.username} className="flex items-center gap-3 px-4 py-3 sm:px-6">
                <Avatar username={u.username} name={u.displayName} has={u.avatar} size={40} online={u.status === 'active' ? u.online : undefined} />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span className="truncate text-sm font-medium">{u.displayName || u.username}</span>
                    {self && <Tag>sen</Tag>}
                    <Tag tone={isAdminRole(rid) ? 'default' : 'soluk'}>{u.roleName || (typeof u.role === 'object' ? u.role.name : '') || roleName(rid)}</Tag>
                    {statusTag(u)}
                  </div>
                  <div className="truncate text-xs text-muted-foreground">
                    @{u.username} · {u.status === 'invited'
                      ? (u.inviteExpiresAt ? `davet son tarihi ${dateTime(u.inviteExpiresAt)}` : 'davet bekliyor')
                      : presence(u.online, u.lastSeen)}
                  </div>
                  {u.usedBytes !== undefined && <div className="truncate text-xs text-muted-foreground">Depolama: {quotaText(u, ws.data?.defaultQuotaGB ?? 0)}</div>}
                </div>
                <Menu trigger={(open) => (
                  <Button variant="ghost" size="icon" onClick={open} aria-label={`${u.username} işlemleri`}><EllipsisVertical size={16} /></Button>
                )}>
                  {(c) => (
                    <>
                      {u.status === 'invited' && <MenuItem onClick={() => { c(); setAct({ kind: 'reinvite', user: u }) }}><Link2 size={16} /> Yeni davet bağlantısı</MenuItem>}
                      {!lastAdmin(u) && <MenuItem onClick={() => { c(); setAct({ kind: 'role', user: u }) }}><UserCog size={16} /> Rolü değiştir</MenuItem>}
                      <MenuItem onClick={() => { c(); setAct({ kind: 'quota', user: u }) }}><HardDrive size={16} /> Depolama kotası</MenuItem>
                      {u.status !== 'invited' && <MenuItem onClick={() => { c(); setAct({ kind: 'sessions', user: u }) }}><MonitorSmartphone size={16} /> Oturumlar</MenuItem>}
                      {u.status === 'active' && !self && !lastAdmin(u) && <MenuItem onClick={() => { c(); setStatus(u, 'suspended') }}><Ban size={16} /> Askıya al</MenuItem>}
                      {u.status === 'suspended' && <MenuItem onClick={() => { c(); setStatus(u, 'active') }}><CircleCheck size={16} /> Etkinleştir</MenuItem>}
                      {!self && !lastAdmin(u) && (
                        <>
                          <div className="-mx-1 my-1 h-px bg-border" />
                          <MenuItem danger onClick={() => { c(); setAct({ kind: 'delete', user: u }) }}><Trash2 size={16} /> Sil</MenuItem>
                        </>
                      )}
                      {(self || lastAdmin(u)) && (
                        <p className="w-52 px-2 py-1.5 text-xs text-muted-foreground">
                          {lastAdmin(u) ? 'Son etkin yöneticinin rolü değiştirilemez, askıya alınamaz ve silinemez.' : 'Kendi hesabını askıya alamaz veya silemezsin.'}
                        </p>
                      )}
                    </>
                  )}
                </Menu>
              </li>
            )
          })}
        </ul>
      )}

      <InviteDialog open={inviting} roles={roleList} onClose={() => setInviting(false)}
        onDone={(r, name) => { setInviting(false); setAct({ kind: 'link', user: name, link: r }); reload() }} />
      {act?.kind === 'link' && <InviteLinkDialog user={act.user} link={act.link} onClose={close} />}
      {act?.kind === 'reinvite' && <ReinviteDialog user={act.user} onClose={close} onDone={(r) => { setAct({ kind: 'link', user: act.user.username, link: r }); reload() }} />}
      {act?.kind === 'role' && <RoleDialog user={act.user} roles={roleList} self={act.user.username === data.me} onClose={close} onDone={() => { close(); reload() }} />}
      {act?.kind === 'quota' && <QuotaDialog user={act.user} defaultGB={ws.data?.defaultQuotaGB ?? 0} onClose={close} onDone={() => { close(); reload() }} />}
      {act?.kind === 'sessions' && <UserSessionsDialog user={act.user} onClose={close} />}
      {act?.kind === 'delete' && <DeleteDialog user={act.user} onClose={close} onDone={() => { close(); reload() }} />}
    </Card>
  )
}

function RoleSelect({ value, onChange, roles }: { value: string; onChange: (v: string) => void; roles: Role[] }) {
  const list = roles.length ? roles : [{ id: 'member', name: 'Üye' }, { id: 'admin', name: 'Yönetici' }] as Role[]
  return (
    <Select value={value} onChange={(e) => onChange(e.target.value)} className="w-full">
      {list.map((r) => <option key={r.id} value={r.id}>{r.name}{r.builtin === false ? ' (özel)' : ''}</option>)}
    </Select>
  )
}

function ValidFor({ value, onChange }: { value: number; onChange: (v: number) => void }) {
  return (
    <Field label="Bağlantı ne kadar geçerli olsun?" hint="Kişi bağlantıyı hemen açamayacaksa daha uzun seç.">
      <Select value={String(value)} onChange={(e) => onChange(Number(e.target.value))} className="w-full">
        <option value="10">10 dakika</option>
        <option value="60">1 saat</option>
        <option value="1440">1 gün</option>
        <option value="10080">7 gün</option>
      </Select>
    </Field>
  )
}

function ReinviteDialog({ user, onClose, onDone }: { user: PanelUser; onClose: () => void; onDone: (r: InviteResp) => void }) {
  const [minutes, setMinutes] = useState(10)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  async function submit() {
    setBusy(true); setErr(null)
    try {
      onDone(await api.post<InviteResp>(`/api/users/${encodeURIComponent(user.username)}/invite`, { minutes }))
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Dialog open onClose={onClose} title="Yeni davet bağlantısı"
      description={<><b className="font-medium text-foreground">{user.username}</b> için önceki bağlantı geçersiz olur.</>}
      footer={<><Button variant="ghost" onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={submit} loading={busy}>Bağlantı oluştur</Button></>}>
      <div className="grid gap-4">
        <ValidFor value={minutes} onChange={setMinutes} />
        {err && <ErrorBox>{err}</ErrorBox>}
      </div>
    </Dialog>
  )
}

function roleHint(id: string, roles: Role[]) {
  if (id === 'admin') return 'Sunucu paneli dahil her şeye erişir. Sadece güvendiğin kişilere ver.'
  if (id === 'member') return 'Sadece çalışma alanı uygulamaları; sunucu sayfalarını göremez.'
  return roles.find((r) => r.id === id)?.description || 'Özel rol: izinleri Roller bölümünde tanımlı.'
}

function InviteDialog({ open, roles, onClose, onDone }: { open: boolean; roles: Role[]; onClose: () => void; onDone: (r: InviteResp, username: string) => void }) {
  const [username, setUsername] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [role, setRole] = useState('member')
  const [minutes, setMinutes] = useState(10)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const valid = USERNAME_RE.test(username)

  function reset() { setUsername(''); setDisplayName(''); setRole('member'); setMinutes(10); setErr(null) }
  async function submit(e?: React.FormEvent) {
    e?.preventDefault()
    setBusy(true); setErr(null)
    try {
      const r = await api.post<InviteResp>('/api/users/invite', { username, displayName: displayName.trim() || undefined, role, minutes })
      onDone(r, username)
      reset()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  return (
    <Dialog open={open} onClose={() => { onClose(); reset() }} title="Kullanıcı davet et"
      description="Tek kullanımlık bir bağlantı oluşur. Bağlantıyı kişiye ilet; şifresini ve 2FA'sını kendisi kurar."
      footer={<><Button variant="ghost" onClick={() => { onClose(); reset() }}>Vazgeç</Button><Button variant="default" onClick={() => submit()} loading={busy} disabled={!valid}>Bağlantı oluştur</Button></>}>
      <form onSubmit={submit} className="grid gap-4">
        <Field label="Kullanıcı adı" hint={username && !valid ? '3–32 karakter: harf, rakam, nokta, tire veya alt çizgi' : 'Girişte kullanılır, sonradan değiştirilemez.'}>
          <Input value={username} onChange={(e) => setUsername(e.target.value.trim())} autoFocus autoCapitalize="none" autoCorrect="off" spellCheck={false} aria-invalid={!!username && !valid} />
        </Field>
        <Field label="Görünen ad" hint="İsteğe bağlı. Kişi sonradan değiştirebilir.">
          <Input value={displayName} maxLength={64} onChange={(e) => setDisplayName(e.target.value)} placeholder="Ad Soyad" />
        </Field>
        <Field label="Rol" hint={roleHint(role, roles)}>
          <RoleSelect value={role} onChange={setRole} roles={roles} />
        </Field>
        <ValidFor value={minutes} onChange={setMinutes} />
        {err && <ErrorBox>{err}</ErrorBox>}
        <button type="submit" hidden />
      </form>
    </Dialog>
  )
}

function InviteLinkDialog({ user, link, onClose }: { user: string; link: InviteResp; onClose: () => void }) {
  const url = window.location.origin + link.invitePath
  const canShare = typeof navigator.share === 'function'
  return (
    <Dialog open onClose={onClose} title="Davet bağlantısı hazır"
      description={<><b className="font-medium text-foreground">{user}</b> bu bağlantıyı açıp şifresini ve 2FA'sını kurunca giriş yapabilir.</>}
      footer={<Button variant="default" onClick={onClose}>Tamam</Button>}>
      <div className="grid gap-3">
        <div className="rounded-lg border bg-muted/50 p-3 font-mono text-xs break-all select-all">{url}</div>
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => copyText(url)} className="flex-1"><Copy size={14} /> Kopyala</Button>
          {canShare && <Button onClick={() => navigator.share({ title: 'Kokpit daveti', url }).catch(() => {})} className="flex-1"><Share2 size={14} /> Paylaş</Button>}
        </div>
        <p className="text-[13px] text-muted-foreground">
          Bağlantı <b className="font-medium text-foreground">{timeLeft(link.expiresAt)}</b> geçerli (son: {dateTime(link.expiresAt)}) ve sadece bir kez kullanılabilir.
          Bu pencereyi kapattıktan sonra bağlantı tekrar gösterilemez; gerekirse yenisini oluşturursun.
        </p>
      </div>
    </Dialog>
  )
}

const gb = (n: number) => `${n.toLocaleString('tr-TR', { maximumFractionDigits: 2 })} GB`

// "2,1 GB / 10 GB" — kota 0 ise varsayılan kota (o da 0 ise sınırsız)
function quotaText(u: PanelUser, defaultGB: number) {
  const q = u.quotaGB || defaultGB
  return `${bytes(u.usedBytes ?? 0)} / ${q ? gb(q) : 'sınırsız'}`
}

function QuotaDialog({ user, defaultGB, onClose, onDone }: { user: PanelUser; defaultGB: number; onClose: () => void; onDone: () => void }) {
  const [v, setV] = useState(String(user.quotaGB ?? 0).replace('.', ','))
  const [busy, setBusy] = useState(false)
  const n = Number(v.trim().replace(',', '.'))
  const bad = v.trim() === '' || !Number.isFinite(n) || n < 0 || n > 1048576
  async function submit() {
    if (bad) return
    setBusy(true)
    try {
      await api.put(`/api/users/${encodeURIComponent(user.username)}`, { quotaGB: n })
      toast.ok(n ? `Kota ${gb(n)} olarak ayarlandı` : 'Varsayılan kota kullanılacak')
      onDone()
    } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Dialog open onClose={onClose} title={`${user.displayName || user.username} için depolama kotası`}
      description="Dosyalarım, Galeri ve Medya'daki dosyaların (çöp kutusu dahil) toplam boyutu bu sınırı aşamaz."
      footer={<><Button variant="ghost" onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={submit} loading={busy} disabled={bad}>Kaydet</Button></>}>
      <div className="grid gap-3">
        <Field label="Depolama kotası (GB, 0 = varsayılan)" hint={`Varsayılan kota: ${defaultGB ? gb(defaultGB) : 'sınırsız'}. Küsuratlı değer yazılabilir (ör. 2,5).`}>
          <Input inputMode="decimal" value={v} onChange={(e) => setV(e.target.value)} autoFocus aria-invalid={bad || undefined}
            onKeyDown={(e) => e.key === 'Enter' && submit()} className="text-base sm:text-sm" />
        </Field>
        {user.usedBytes !== undefined && <p className="text-[13px] text-muted-foreground">Şu an kullanılan: {bytes(user.usedBytes)}</p>}
      </div>
    </Dialog>
  )
}

function RoleDialog({ user, roles, self, onClose, onDone }: { user: PanelUser; roles: Role[]; self: boolean; onClose: () => void; onDone: () => void }) {
  const [role, setRole] = useState(roleIdOf(user))
  const [busy, setBusy] = useState(false)
  async function submit() {
    setBusy(true)
    try {
      await api.put(`/api/users/${encodeURIComponent(user.username)}`, { role })
      toast.ok('Rol değiştirildi')
      onDone()
    } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Dialog open onClose={onClose} title={`${user.displayName || user.username} için rol`}
      footer={<><Button variant="ghost" onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={submit} loading={busy} disabled={role === roleIdOf(user)}>Kaydet</Button></>}>
      <div className="grid gap-3">
        <Field label="Rol" hint={roleHint(role, roles)}><RoleSelect value={role} onChange={setRole} roles={roles} /></Field>
        {self && roleIdOf(user) === 'admin' && role !== 'admin' && (
          <p className="rounded-lg border border-warning/30 bg-warning/10 px-3 py-2 text-[13px]">Kendi yönetici yetkini kaldırıyorsun. Kaydedince sunucu sayfalarına ve sistem ayarlarına erişemezsin.</p>
        )}
      </div>
    </Dialog>
  )
}

function UserSessionsDialog({ user, onClose }: { user: PanelUser; onClose: () => void }) {
  const { data, error, reload } = usePoll<SessionT[]>(`/api/users/${encodeURIComponent(user.username)}/sessions`)
  const [busy, setBusy] = useState(false)
  async function endAll() {
    setBusy(true)
    try {
      const r = await api.del<{ count?: number }>(`/api/users/${encodeURIComponent(user.username)}/sessions`)
      toast.ok(`${r.count ?? 0} oturum sonlandırıldı`)
      reload()
    } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }
  const list = data ?? []
  return (
    <Dialog open onClose={onClose} wide title={`${user.displayName || user.username} oturumları`}
      description="Sonlandırılan cihazlardan tekrar giriş yapmak gerekir."
      footer={<><Button variant="ghost" onClick={onClose}>Kapat</Button>{list.length > 0 && <Button variant="destructive" onClick={endAll} loading={busy}><LogOut size={14} /> Hepsini sonlandır</Button>}</>}>
      {error && !data ? <ErrorBox>{error}</ErrorBox> : !data ? <Loading /> : list.length === 0 ? <Empty>Açık oturum yok.</Empty> : <SessionList list={list} />}
    </Dialog>
  )
}

function DeleteDialog({ user, onClose, onDone }: { user: PanelUser; onClose: () => void; onDone: () => void }) {
  const [pw, setPw] = useState('')
  const [busy, setBusy] = useState(false)
  async function submit() {
    setBusy(true)
    try {
      // Eski sunucu sürümleri onay için şifre ister; yenisi yok sayar
      await api.del(`/api/users/${encodeURIComponent(user.username)}`, { currentPassword: pw })
      toast.ok(`${user.username} silindi`)
      onDone()
    } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Dialog open onClose={onClose} title={`${user.displayName || user.username} silinsin mi?`}
      description="Hesap ve tüm oturumları kalıcı olarak silinir. Sadece geçici olarak durdurmak istiyorsan askıya al."
      footer={<><Button variant="ghost" onClick={onClose}>Vazgeç</Button><Button variant="destructive" onClick={submit} loading={busy} disabled={!pw}>Kalıcı olarak sil</Button></>}>
      <Field label="Onay için şifren"><Input type="password" autoComplete="current-password" value={pw} onChange={(e) => setPw(e.target.value)} autoFocus /></Field>
    </Dialog>
  )
}

