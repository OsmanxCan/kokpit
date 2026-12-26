// Sohbet (1.0): birebir sohbetler ve gruplar.
// Geniş ekranda iki sütun (liste | sohbet), telefonda tek seviye ve geri tuşu.
// Açık sohbet adres çubuğunda ?sohbet=<id>, atlanacak mesaj ?mesaj=<id> olarak durur.
import { closeChatNotifications } from '../lib/pwa'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { LoaderCircle, MessagesSquare, WifiOff } from 'lucide-react'
import { ApiError } from '../lib/api'
import { isAdmin, useMe, usePerm } from '../lib/me'
import {
  chatApi, loadChats, onChatEvent, reconnectNow, setChatListVisible, upsertChat, useChatConnection, useChats, useEverConnected,
  wasLeaving, type Chat,
} from '../lib/chat'
import { NotReady } from '../components/myfiles/common'
import { ChatList } from '../components/chat/ChatList'
import { Conversation } from '../components/chat/Conversation'
import { NewDirectDialog, NewGroupDialog } from '../components/chat/dialogs'
import { Button, toast } from '../components/ui'

function useMedia(q: string) {
  const [m, setM] = useState(() => window.matchMedia(q).matches)
  useEffect(() => {
    const mq = window.matchMedia(q)
    const f = () => setM(mq.matches)
    mq.addEventListener('change', f)
    return () => mq.removeEventListener('change', f)
  }, [q])
  return m
}

export default function ChatPage() {
  const { me } = useMe()
  const perm = usePerm('chat')
  const canSend = perm.edit
  const [params, setParams] = useSearchParams()
  const loc = useLocation()
  const nav = useNavigate()
  const wide = useMedia('(min-width: 768px)')
  const { list, error, notReady } = useChats()
  const [dialog, setDialog] = useState<'' | 'direct' | 'group'>('')
  const [missing, setMissing] = useState<number | null>(null)
  const fetching = useRef(0)

  const selRaw = params.get('sohbet')
  const sel = selRaw && /^\d+$/.test(selRaw) ? Number(selRaw) : null
  // Açılan sohbetin telefon bildirimleri bildirim merkezinden kalksın
  useEffect(() => { if (sel) closeChatNotifications(sel) }, [sel])
  const mesaj = params.get('mesaj')
  const target = mesaj && /^\d+$/.test(mesaj) ? Number(mesaj) : null
  const chat = sel ? list?.find((c) => c.id === sel) ?? null : null

  const open = useCallback((id: number | null, opts: { replace?: boolean; mid?: number } = {}) => {
    const p = new URLSearchParams(window.location.search)
    if (id) p.set('sohbet', String(id)); else p.delete('sohbet')
    if (opts.mid) p.set('mesaj', String(opts.mid)); else p.delete('mesaj')
    const fromList = !!id && !opts.replace && !new URLSearchParams(window.location.search).get('sohbet')
    setParams(p, { replace: opts.replace, state: fromList ? { fromList: true } : (window.history.state?.usr ?? undefined) })
  }, [setParams])

  const back = useCallback(() => {
    if ((loc.state as { fromList?: boolean } | null)?.fromList) nav(-1)
    else open(null, { replace: true })
  }, [loc.state, nav, open])

  // Listede olmayan sohbet (gizli ya da yeni) doğrudan istenir
  useEffect(() => {
    if (!sel || !list || chat || fetching.current === sel || missing === sel) return
    fetching.current = sel
    chatApi.get(sel).then((c) => upsertChat(c)).catch((e) => {
      if (e instanceof ApiError && e.status === 503) return
      setMissing(sel)
    }).finally(() => { fetching.current = 0 })
  }, [sel, list, chat, missing])

  // Sohbetten çıkarılınca açık sohbet kapanır
  useEffect(() => onChatEvent((e) => {
    if (e.type !== 'chat.removed') return
    const cur = Number(new URLSearchParams(window.location.search).get('sohbet'))
    if (cur === e.chatId) {
      if (!wasLeaving(e.chatId)) toast.err('Bu sohbetten çıkarıldın')
      setMissing(null)
      open(null, { replace: true })
    }
  }), [open])

  useEffect(() => {
    setChatListVisible(wide || !sel)
    return () => setChatListVisible(false)
  }, [wide, sel])

  if (!me.workspace?.ready || notReady) return <NotReady admin={isAdmin(me)} app="Sohbet" />

  const showList = wide || !sel
  const showConv = wide || !!sel
  const visible = (list ?? []).filter((c) => !c.hidden || c.id === sel)

  const created = (c: Chat) => {
    setDialog('')
    upsertChat(c)
    open(c.id, { replace: !!sel && !wide })
  }

  return (
    <div className="-mx-4 -my-4 flex h-[var(--app-h)] min-h-0 flex-col md:-my-6 lg:-mx-6">
      <ConnectionBanner />
      <div className="flex min-h-0 flex-1">
        {showList && (
          <section className={wide ? 'flex w-80 shrink-0 flex-col border-r lg:w-96' : 'flex w-full flex-col'}>
            <ChatList list={list ? visible : null} error={error} sel={sel} me={me.username} canSend={canSend}
              onOpen={(id) => open(id, { replace: wide && !!sel })}
              onJump={(cid, mid) => open(cid, { mid, replace: wide && !!sel })}
              onNewDirect={() => setDialog('direct')} onNewGroup={() => setDialog('group')} onRetry={loadChats} />
          </section>
        )}
        {showConv && (
          <section className="flex min-h-0 min-w-0 flex-1 flex-col">
            {chat ? (
              <Conversation key={chat.id} chat={chat} me={me.username} canSend={canSend} target={target}
                onTargetDone={() => {
                  const p = new URLSearchParams(window.location.search)
                  if (!p.has('mesaj')) return
                  p.delete('mesaj')
                  setParams(p, { replace: true, state: window.history.state?.usr ?? undefined })
                }}
                onBack={back} onGone={() => open(null, { replace: true })} />
            ) : sel && missing === sel ? (
              <Placeholder title="Sohbet bulunamadı" text="Bu sohbet silinmiş olabilir ya da artık üyesi değilsin." onBack={wide ? undefined : back} />
            ) : sel ? (
              <div className="grid flex-1 place-items-center text-muted-foreground"><LoaderCircle size={18} className="animate-spin" /></div>
            ) : (
              <Placeholder title="Bir sohbet seç" text={canSend ? 'Soldaki listeden bir sohbet aç ya da “Yeni” ile birini başlat.' : 'Soldaki listeden bir sohbet aç.'} />
            )}
          </section>
        )}
      </div>

      <NewDirectDialog open={dialog === 'direct'} onClose={() => setDialog('')} me={me.username} onCreated={created} />
      <NewGroupDialog open={dialog === 'group'} onClose={() => setDialog('')} me={me.username} onCreated={created} />
    </div>
  )
}

function Placeholder({ title, text, onBack }: { title: string; text: string; onBack?: () => void }) {
  return (
    <div className="grid flex-1 place-items-center p-6">
      <div className="max-w-xs text-center">
        <div className="mx-auto mb-3 grid size-14 place-items-center rounded-2xl bg-muted"><MessagesSquare size={24} className="text-muted-foreground" /></div>
        <p className="font-medium">{title}</p>
        <p className="mt-1 text-sm text-muted-foreground">{text}</p>
        {onBack && <Button className="mt-4" onClick={onBack}>Sohbetlere dön</Button>}
      </div>
    </div>
  )
}

// Bağlantı koptuğunda üstte ince bir şerit; ilk bağlanma sırasında kısa süre beklenir (yanıp sönmesin)
function ConnectionBanner() {
  const state = useChatConnection()
  const ever = useEverConnected()
  const [show, setShow] = useState(false)
  useEffect(() => {
    if (state === 'connected') { setShow(false); return }
    const t = window.setTimeout(() => setShow(true), ever ? 600 : 2500)
    return () => window.clearTimeout(t)
  }, [state, ever])
  if (!show || state === 'connected') return null
  const offline = state === 'offline'
  return (
    <div role="status" className={offline ? 'flex shrink-0 items-center gap-2 border-b border-destructive/30 bg-destructive/10 px-4 py-2 text-[13px] text-destructive'
      : 'flex shrink-0 items-center gap-2 border-b border-warning/30 bg-warning/10 px-4 py-2 text-[13px] text-warning'}>
      {offline ? <WifiOff size={14} className="shrink-0" /> : <LoaderCircle size={14} className="shrink-0 animate-spin" />}
      <span className="min-w-0 flex-1">
        {offline
          ? (ever ? 'Bağlantı koptu. Tekrar deneniyor…' : 'Sohbete bağlanılamıyor. Tekrar deneniyor…')
          : 'Yeniden bağlanılıyor…'}
      </span>
      {offline && <button onClick={reconnectNow} className="shrink-0 rounded-md px-2 py-0.5 font-medium underline-offset-2 hover:underline cursor-pointer">Şimdi dene</button>}
    </div>
  )
}

