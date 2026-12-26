// Sohbet bilgisi paneli: üyeler, roller, çevrimiçi durumu; grup yöneticisine yeniden adlandırma,
// üye ekleme/çıkarma ve yönetici yapma. Herkese sessize alma, gizleme ve gruptan ayrılma.
import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { BellOff, Crown, EyeOff, LogOut, MoreHorizontal, Pencil, ShieldCheck, UserMinus, UserPlus, X } from 'lucide-react'
import { chatApi, errText, isOnline, markChatLeaving, patchChatLocal, upsertChat, usePresence, type Chat, type ChatMember } from '../../lib/chat'
import { Avatar } from '../people'
import { Button, Dialog, Input, Menu, MenuItem, Switch, Tag, toast } from '../ui'
import { ChatAvatar, otherMember } from './common'
import { AddMembersDialog } from './dialogs'

export function ChatInfo({ chat, me, canSend, onClose, onGone }: {
  chat: Chat; me: string; canSend: boolean; onClose: () => void; onGone: () => void
}) {
  const presence = usePresence()
  const admin = chat.kind === 'group' && chat.myRole === 'admin' && canSend
  const [renaming, setRenaming] = useState(false)
  const [name, setName] = useState(chat.name)
  const [busy, setBusy] = useState('')
  const [adding, setAdding] = useState(false)
  const [confirm, setConfirm] = useState<null | { kind: 'leave' } | { kind: 'remove'; m: ChatMember }>(null)

  useEffect(() => {
    const k = (e: KeyboardEvent) => { if (e.key === 'Escape' && document.querySelectorAll('[role="dialog"]').length <= 1) onClose() }
    window.addEventListener('keydown', k)
    return () => window.removeEventListener('keydown', k)
  }, [onClose])
  useEffect(() => { if (!renaming) setName(chat.name) }, [chat.name, renaming])

  async function run(key: string, fn: () => Promise<unknown>, ok?: string) {
    setBusy(key)
    try { await fn(); if (ok) toast.ok(ok) } catch (e) { toast.err(errText(e)) } finally { setBusy('') }
  }

  const refresh = async () => { try { upsertChat(await chatApi.get(chat.id)) } catch { /* WebSocket olayı da günceller */ } }

  const members = [...chat.members].sort((a, b) =>
    (a.username === me ? -1 : b.username === me ? 1 : 0) || (a.role === b.role ? 0 : a.role === 'admin' ? -1 : 1) ||
    a.displayName.localeCompare(b.displayName, 'tr'))
  const onlineCount = chat.members.filter((m) => isOnline(m, presence)).length
  const other = chat.kind === 'direct' ? otherMember(chat, me) : null

  return createPortal(
    <div className="fixed inset-0 z-40 flex justify-end bg-black/40" onMouseDown={onClose}>
      <aside role="dialog" aria-modal aria-label="Sohbet bilgisi" onMouseDown={(e) => e.stopPropagation()}
        className="alt-gir flex h-full w-full flex-col bg-popover text-foreground shadow-xl sm:w-[24rem] sm:border-l">
        <div className="flex h-14 shrink-0 items-center gap-2 border-b px-3">
          <h2 className="flex-1 truncate text-base font-semibold">{chat.kind === 'group' ? 'Grup bilgisi' : 'Kişi bilgisi'}</h2>
          <button onClick={onClose} aria-label="Kapat" className="rounded-md p-2 text-muted-foreground hover:bg-accent cursor-pointer"><X size={18} /></button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto pb-[env(safe-area-inset-bottom)]">
          <div className="flex flex-col items-center gap-2 px-4 pb-4 pt-6 text-center">
            <ChatAvatar chat={chat} me={me} size={72} />
            {renaming ? (
              <form className="mt-1 flex w-full max-w-xs gap-2" onSubmit={(e) => {
                e.preventDefault()
                const n = name.trim()
                if (!n || n === chat.name) { setRenaming(false); return }
                run('rename', async () => { await chatApi.rename(chat.id, n); patchChatLocal(chat.id, { name: n }); setRenaming(false) })
              }}>
                <Input autoFocus value={name} maxLength={100} onChange={(e) => setName(e.target.value)} aria-label="Grup adı" className="h-10 text-base sm:text-sm" />
                <Button type="submit" variant="default" loading={busy === 'rename'}>Kaydet</Button>
              </form>
            ) : (
              <div className="flex items-center gap-1">
                <h3 className="text-lg font-semibold">{chat.name}</h3>
                {admin && <button onClick={() => setRenaming(true)} aria-label="Grubu yeniden adlandır" className="rounded-md p-1.5 text-muted-foreground hover:bg-accent cursor-pointer"><Pencil size={14} /></button>}
              </div>
            )}
            <p className="text-[13px] text-muted-foreground">
              {chat.kind === 'group'
                ? `Grup · ${chat.members.length} üye · ${onlineCount} çevrimiçi`
                : other ? `@${other.username} · ${isOnline(other, presence) ? 'Çevrimiçi' : 'Çevrimdışı'}` : ''}
            </p>
          </div>

          <div className="mx-3 divide-y rounded-xl border">
            <label className="flex items-center gap-3 px-3 py-3 cursor-pointer">
              <BellOff size={16} className="text-muted-foreground" />
              <span className="grid flex-1 leading-tight">
                <span className="text-sm font-medium">Sessize al</span>
                <span className="text-xs text-muted-foreground">Bildirim gösterilmez, toplam sayaca katılmaz. Senden bahsedilirse yine haber verilir.</span>
              </span>
              <Switch checked={chat.muted} label="Sessize al" disabled={busy === 'mute'}
                onChange={(v) => run('mute', async () => { await chatApi.prefs(chat.id, { muted: v }); patchChatLocal(chat.id, { muted: v }) })} />
            </label>
            <button className="flex w-full items-center gap-3 px-3 py-3 text-left hover:bg-accent/50 cursor-pointer" disabled={!!busy}
              onClick={() => run('hide', async () => { await chatApi.prefs(chat.id, { hidden: true }); patchChatLocal(chat.id, { hidden: true }); onGone() }, 'Sohbet gizlendi. Yeni mesaj gelince tekrar görünür.')}>
              <EyeOff size={16} className="text-muted-foreground" />
              <span className="grid flex-1 leading-tight">
                <span className="text-sm font-medium">Sohbeti gizle</span>
                <span className="text-xs text-muted-foreground">Listeden kalkar; mesajlar silinmez.</span>
              </span>
            </button>
          </div>

          {chat.kind === 'group' && (
            <div className="mt-5">
              <div className="flex items-center gap-2 px-4 pb-1">
                <span className="flex-1 text-xs font-medium uppercase tracking-wider text-muted-foreground">Üyeler · {chat.members.length}</span>
                {admin && <Button size="sm" variant="ghost" onClick={() => setAdding(true)}><UserPlus size={14} /> Üye ekle</Button>}
              </div>
              <ul className="px-2">
                {members.map((m) => (
                  <li key={m.username} className="flex items-center gap-3 rounded-lg px-2 py-2">
                    <Avatar username={m.username} name={m.displayName} has={m.avatar} size={38} online={isOnline(m, presence)} />
                    <span className="flex min-w-0 flex-1 flex-col leading-tight">
                      <span className="truncate text-sm font-medium">{m.displayName || m.username}{m.username === me && <span className="font-normal text-muted-foreground"> (sen)</span>}</span>
                      <span className="truncate text-xs text-muted-foreground">@{m.username} · {isOnline(m, presence) ? 'çevrimiçi' : 'çevrimdışı'}</span>
                    </span>
                    {m.role === 'admin' && <Tag tone="amber"><Crown size={11} /> Yönetici</Tag>}
                    {admin && m.username !== me && (
                      <Menu trigger={(open) => (
                        <button onClick={open} aria-label={`${m.displayName} için işlemler`} disabled={!!busy}
                          className="rounded-md p-1.5 text-muted-foreground hover:bg-accent cursor-pointer"><MoreHorizontal size={16} /></button>
                      )}>
                        {(close) => (
                          <>
                            {m.role === 'admin'
                              ? <MenuItem onClick={() => { close(); run('role', async () => { await chatApi.role(chat.id, m.username, 'member'); await refresh() }, 'Yöneticilik alındı') }}><ShieldCheck size={16} /> Yöneticiliği al</MenuItem>
                              : <MenuItem onClick={() => { close(); run('role', async () => { await chatApi.role(chat.id, m.username, 'admin'); await refresh() }, `${m.displayName} artık yönetici`) }}><Crown size={16} /> Yönetici yap</MenuItem>}
                            <MenuItem danger onClick={() => { close(); setConfirm({ kind: 'remove', m }) }}><UserMinus size={16} /> Gruptan çıkar</MenuItem>
                          </>
                        )}
                      </Menu>
                    )}
                  </li>
                ))}
              </ul>
              <div className="px-3 pb-6 pt-3">
                <Button variant="ghost" className="w-full justify-start text-destructive hover:bg-destructive/10 hover:text-destructive" onClick={() => setConfirm({ kind: 'leave' })}>
                  <LogOut size={16} /> Gruptan ayrıl
                </Button>
              </div>
            </div>
          )}
        </div>
      </aside>

      <div onMouseDown={(e) => e.stopPropagation()}>
        {adding && <AddMembersDialog open onClose={() => setAdding(false)} chat={chat} onDone={() => { setAdding(false); refresh(); toast.ok('Üyeler eklendi') }} />}
        <Dialog open={!!confirm} onClose={() => setConfirm(null)}
          title={confirm?.kind === 'leave' ? 'Gruptan ayrıl' : 'Gruptan çıkar'}
          footer={<>
            <Button onClick={() => setConfirm(null)}>Vazgeç</Button>
            <Button variant="destructive" loading={busy === 'confirm'} onClick={() => {
              const c = confirm
              if (!c) return
              if (c.kind === 'leave') {
                run('confirm', async () => { markChatLeaving(chat.id); await chatApi.leave(chat.id); setConfirm(null); onGone() }, 'Gruptan ayrıldın')
              } else {
                run('confirm', async () => { await chatApi.members(chat.id, { remove: [c.m.username] }); setConfirm(null); await refresh() }, 'Üye çıkarıldı')
              }
            }}>{confirm?.kind === 'leave' ? 'Ayrıl' : 'Çıkar'}</Button>
          </>}>
          <p className="text-sm text-muted-foreground">
            {confirm?.kind === 'leave'
              ? 'Ayrılınca bu grubun mesajlarını, eski mesajlar dahil, artık göremezsin. Tekrar eklenmen gerekir.'
              : confirm?.kind === 'remove' ? `${confirm.m.displayName || confirm.m.username} gruptan çıkarılınca eski mesajlar dahil bu gruba erişimi hemen kesilir.` : ''}
          </p>
        </Dialog>
      </div>
    </div>,
    document.body,
  )
}
