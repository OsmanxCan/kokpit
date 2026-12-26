// Sohbet (1.0): REST yardımcıları, tek WebSocket bağlantısı ve ortak durum.
//
// Bağlantı uygulama genelinde bir kez açılır (startChat). Kopunca üstel bekleme + rastgele
// sapma ile yeniden bağlanır; her bağlantıda kaçan mesajlar REST ile tamamlanır
// (GET /api/chats ve yüklü sohbetler için GET messages?after=<son id>).
// Durum küçük "store"larda tutulur; bileşenler useSyncExternalStore ile okur.
import { useSyncExternalStore } from 'react'
import { api, ApiError, notifyUnauthorized } from './api'

// ---------- tipler ----------

export type ChatKind = 'direct' | 'group'
export type ChatRole = 'admin' | 'member'

export interface ChatMember {
  username: string; displayName: string; role: ChatRole; online: boolean; avatar: boolean
  // Sözleşmede yok; sunucu ileride gönderirse okundu bilgisi sayfa yenilenince de görünür
  lastReadId?: number
}

export interface ChatAttachment { id: number; filename: string; mime: string; size: number; url: string }
export interface ReplyRef { id: number; author: string; authorName: string; body: string; deleted: boolean }

export interface Message {
  id: number; chatId: number; author: string; authorName: string; kind: 'text' | 'system'; body: string
  replyTo?: ReplyRef | null; createdAt: number; editedAt?: number | null; sentAt?: number | null; deleted: boolean
  attachments: ChatAttachment[] | null; mentions: string[] | null
  // Sadece istemcide: henüz gönderilmemiş (iyimser) mesaj
  local?: LocalInfo
}
export interface LocalInfo { tempId: string; status: 'sending' | 'failed'; error?: string; files: File[]; replyTo?: Message | null }

export interface Chat {
  id: number; kind: ChatKind; name: string; members: ChatMember[]; myRole: ChatRole
  unread: number; muted: boolean; hidden: boolean; lastMessage?: Message | null; updatedAt: number
}

export interface SearchHit { message: Message; chat: { id: number; kind: ChatKind; name: string } }

export type ChatEvent =
  | { type: 'hello'; user: string }
  | { type: 'message.new'; message: Message }
  | { type: 'message.updated'; message: Message }
  | { type: 'message.deleted'; chatId: number; id: number }
  | { type: 'chat.updated'; chat: Chat }
  | { type: 'chat.removed'; chatId: number }
  | { type: 'read'; chatId: number; username: string; lastId: number }
  | { type: 'typing'; chatId: number; username: string; displayName: string }
  | { type: 'presence'; username: string; online: boolean }
  | { type: 'pong' }

export const MAX_BODY = 4000
export const MAX_FILE = 20 * 1024 * 1024

const arr = <T,>(v: T[] | null | undefined): T[] => (Array.isArray(v) ? v : [])

function normMsg(m: Message): Message {
  return { ...m, attachments: arr(m.attachments), mentions: arr(m.mentions), deleted: !!m.deleted }
}
function normChat(c: Chat): Chat {
  return { ...c, members: arr(c.members), unread: c.unread || 0, lastMessage: c.lastMessage ? normMsg(c.lastMessage) : null }
}

// ---------- REST ----------

export const chatApi = {
  list: async () => arr(await api.get<Chat[] | null>('/api/chats')).map(normChat),
  unread: () => api.get<{ total: number; chats: Record<string, number> | null }>('/api/chats/unread'),
  get: async (id: number) => normChat(await api.get<Chat>(`/api/chats/${id}`)),
  direct: async (username: string) => normChat(await api.post<Chat>('/api/chats/direct', { username })),
  group: async (name: string, members: string[]) => normChat(await api.post<Chat>('/api/chats/groups', { name, members })),
  rename: (id: number, name: string) => api.send<unknown>('PATCH', `/api/chats/${id}`, { name }),
  members: (id: number, body: { add?: string[]; remove?: string[] }) => api.put<unknown>(`/api/chats/${id}/members`, body),
  role: (id: number, username: string, role: ChatRole) => api.put<unknown>(`/api/chats/${id}/members/${encodeURIComponent(username)}`, { role }),
  leave: (id: number) => api.post<unknown>(`/api/chats/${id}/leave`),
  prefs: (id: number, body: { muted?: boolean; hidden?: boolean }) => api.put<unknown>(`/api/chats/${id}/prefs`, body),
  messages: async (id: number, q: { before?: number; after?: number; limit?: number }) => {
    const p = new URLSearchParams()
    if (q.before) p.set('before', String(q.before))
    if (q.after) p.set('after', String(q.after))
    p.set('limit', String(q.limit ?? 50))
    const r = await api.get<{ messages: Message[] | null; hasMore: boolean }>(`/api/chats/${id}/messages?${p}`)
    return { messages: arr(r.messages).map(normMsg), hasMore: !!r.hasMore }
  },
  send: async (id: number, body: string, replyTo?: number) => normMsg(await api.post<Message>(`/api/chats/${id}/messages`, replyTo ? { body, replyTo } : { body })),
  edit: async (id: number, mid: number, body: string) => normMsg(await api.send<Message>('PATCH', `/api/chats/${id}/messages/${mid}`, { body })),
  del: (id: number, mid: number) => api.del<{ ok: boolean }>(`/api/chats/${id}/messages/${mid}`),
  read: (id: number, lastId: number) => api.post<{ ok: boolean }>(`/api/chats/${id}/read`, { lastId }),
  search: async (q: string, chat?: number) => {
    const p = new URLSearchParams({ q })
    if (chat) p.set('chat', String(chat))
    return arr(await api.get<SearchHit[] | null>(`/api/chat/search?${p}`)).map((h) => ({ ...h, message: normMsg(h.message) }))
  },
}

export const isNotReady = (e: unknown) => e instanceof ApiError && e.status === 503
export const errText = (e: unknown) => (e instanceof Error ? e.message : String(e))

// ---------- küçük store ----------

function createStore<T>(initial: T) {
  let state = initial
  const subs = new Set<() => void>()
  return {
    get: () => state,
    set(next: T | ((s: T) => T)) {
      const v = typeof next === 'function' ? (next as (s: T) => T)(state) : next
      if (v === state) return
      state = v
      subs.forEach((f) => f())
    },
    subscribe(f: () => void) { subs.add(f); return () => { subs.delete(f) } },
  }
}
type Store<T> = ReturnType<typeof createStore<T>>
function useStore<T>(s: Store<T>): T {
  return useSyncExternalStore(s.subscribe, s.get, s.get)
}

export type ConnState = 'connected' | 'connecting' | 'offline'
interface ChatsState { list: Chat[] | null; error: string | null; notReady: boolean }
export interface ChatMsgs { messages: Message[]; hasMore: boolean; hasMoreAfter: boolean; loading: boolean; error: string | null }
export interface UploadItem { key: string; file: File; sent: number; total: number; error?: string; done?: boolean }
interface TypingEntry { name: string; until: number }

const conn = createStore<ConnState>('connecting')
const chats = createStore<ChatsState>({ list: null, error: null, notReady: false })
const unread = createStore<{ total: number; chats: Record<number, number> }>({ total: 0, chats: {} })
const msgs = createStore<Record<number, ChatMsgs>>({})
const typing = createStore<Record<number, Record<string, TypingEntry>>>({})
const reads = createStore<Record<number, Record<string, number>>>({})
const presence = createStore<Record<string, boolean>>({})
const uploads = createStore<Record<number, UploadItem[]>>({})
// Bağlantı bir kez kurulduktan sonra koparsa "yeniden bağlanılıyor" gösterilir
const everConnected = createStore(false)

export const useChatConnection = () => useStore(conn)
export const useEverConnected = () => useStore(everConnected)
export const useChats = () => useStore(chats)
export const useChatMsgs = (id: number | null): ChatMsgs | undefined => {
  const all = useStore(msgs)
  return id ? all[id] : undefined
}
export const usePresence = () => useStore(presence)
export const useReads = (id: number) => useStore(reads)[id]
export const useUploads = () => useStore(uploads)
export function useTyping(id: number | null): TypingEntry[] {
  const all = useStore(typing)
  const t = id ? all[id] : undefined
  return t ? Object.values(t) : EMPTY_TYPING
}
const EMPTY_TYPING: TypingEntry[] = []
export function useAllTyping() { return useStore(typing) }

// Okunmamış sayıları: sessize alınmış sohbetler toplam sayaca (rozet, sekme başlığı) katılmaz
export function useUnread() {
  const u = useStore(unread)
  const c = useStore(chats)
  if (!c.list) return { total: u.total, chats: u.chats }
  const muted = new Set(c.list.filter((x) => x.muted).map((x) => x.id))
  let total = 0
  for (const [k, n] of Object.entries(u.chats)) if (!muted.has(Number(k))) total += n || 0
  return { total, chats: u.chats }
}

export const isOnline = (m: ChatMember, p: Record<string, boolean>) => p[m.username] ?? m.online

// ---------- olay aboneliği ----------

const eventSubs = new Set<(e: ChatEvent) => void>()
export function onChatEvent(fn: (e: ChatEvent) => void) {
  eventSubs.add(fn)
  return () => { eventSubs.delete(fn) }
}

// ---------- bağlantı ----------

let me = { username: '', displayName: '' }
let started = false
let ws: WebSocket | null = null
let attempt = 0
let retryTimer = 0
let pingTimer = 0
let lastRx = 0
let firstConnect = true

export const myName = () => me.username

export function startChat(user: { username: string; displayName: string }) {
  me = { username: user.username, displayName: user.displayName || user.username }
  if (started) return
  started = true
  document.addEventListener('visibilitychange', onVisible)
  window.addEventListener('online', reconnectNow)
  window.addEventListener('offline', onOffline)
  refreshUnread()
  loadChats()
  connect()
}

export function stopChat() {
  started = false
  document.removeEventListener('visibilitychange', onVisible)
  window.removeEventListener('online', reconnectNow)
  window.removeEventListener('offline', onOffline)
  window.clearTimeout(retryTimer)
  window.clearInterval(pingTimer)
  if (ws) { ws.onclose = null; ws.close() }
  ws = null
  firstConnect = true
  conn.set('connecting')
  everConnected.set(false)
  chats.set({ list: null, error: null, notReady: false })
  unread.set({ total: 0, chats: {} })
  msgs.set({})
  typing.set({})
  reads.set({})
  presence.set({})
}

function onVisible() {
  if (document.hidden) return
  // Telefon uyandığında bağlantı çoktan ölmüş olabilir: beklemeden dene
  if (!ws || ws.readyState > WebSocket.OPEN) reconnectNow()
  else if (Date.now() - lastRx > 40000) ws.close()
  active.notify()
}

function onOffline() {
  conn.set('offline')
}

export function reconnectNow() {
  if (!started) return
  if (ws && ws.readyState <= WebSocket.OPEN) return
  window.clearTimeout(retryTimer)
  attempt = 0
  connect()
}

function connect() {
  if (!started) return
  window.clearTimeout(retryTimer)
  conn.set(attempt >= 2 || !navigator.onLine ? 'offline' : 'connecting')
  const url = `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}/api/chat/ws`
  let sock: WebSocket
  try { sock = new WebSocket(url) } catch { return scheduleRetry() }
  ws = sock
  sock.onopen = () => {
    if (ws !== sock) return
    attempt = 0
    lastRx = Date.now()
    conn.set('connected')
    everConnected.set(true)
    window.clearInterval(pingTimer)
    pingTimer = window.setInterval(() => {
      if (ws !== sock || sock.readyState !== WebSocket.OPEN) return
      // 25 sn'de bir ping; uzun süre hiçbir şey gelmediyse bağlantı ölmüştür
      if (Date.now() - lastRx > 60000) { sock.close(); return }
      try { sock.send(JSON.stringify({ type: 'ping' })) } catch { /* kapanınca yeniden bağlanılır */ }
    }, 25000)
    if (!firstConnect) catchUp()
    firstConnect = false
  }
  sock.onmessage = (ev) => {
    if (ws !== sock) return
    lastRx = Date.now()
    let e: ChatEvent
    try { e = JSON.parse(String(ev.data)) } catch { return }
    if (!e || typeof e !== 'object' || typeof (e as { type?: unknown }).type !== 'string') return
    handle(e)
  }
  sock.onclose = () => {
    if (ws !== sock) return
    ws = null
    window.clearInterval(pingTimer)
    scheduleRetry()
  }
  sock.onerror = () => { /* onclose ardından gelir */ }
}

function scheduleRetry() {
  if (!started) return
  attempt++
  conn.set(attempt >= 2 || !navigator.onLine ? 'offline' : 'connecting')
  // 1 sn, 2 sn, 4 sn … en fazla 30 sn; aynı anda kopan sekmeler sunucuya yığılmasın diye rastgele sapma
  const base = Math.min(30000, 1000 * 2 ** Math.min(attempt - 1, 5))
  const delay = base / 2 + Math.random() * base / 2
  retryTimer = window.setTimeout(() => {
    // Oturum düştüyse (401) giriş ekranına dönülür, bağlantı denenmez
    api.get('/api/auth/me').then(() => connect()).catch((e) => {
      if (e instanceof ApiError && e.status === 401) notifyUnauthorized()
      else connect()
    })
  }, delay)
}

export function sendWs(obj: unknown) {
  if (ws && ws.readyState === WebSocket.OPEN) {
    try { ws.send(JSON.stringify(obj)); return true } catch { return false }
  }
  return false
}

const typingSent: Record<number, number> = {}
export function sendTyping(chatId: number) {
  const now = Date.now()
  if (now - (typingSent[chatId] ?? 0) < 3000) return
  if (sendWs({ type: 'typing', chatId })) typingSent[chatId] = now
}

// ---------- görüntülenen sohbet ----------
// Sohbet sayfası açık sohbeti ve en altta olup olmadığını bildirir: o sohbete gelen mesaj
// okunmamış sayılmaz ve bildirim (toast) gösterilmez.

const active = (() => {
  let s = { chatId: 0, atBottom: true, listVisible: false }
  const subs = new Set<() => void>()
  return {
    get: () => s,
    set(p: Partial<typeof s>) { s = { ...s, ...p }; subs.forEach((f) => f()) },
    notify() { subs.forEach((f) => f()) },
    subscribe(f: () => void) { subs.add(f); return () => { subs.delete(f) } },
  }
})()
export const setActiveChat = (chatId: number, atBottom = true) => active.set({ chatId, atBottom })
export const setChatListVisible = (listVisible: boolean) => active.set({ listVisible })
export const isViewing = (chatId: number) => !document.hidden && active.get().chatId === chatId
export const isViewingBottom = (chatId: number) => isViewing(chatId) && active.get().atBottom
export const isListVisible = () => !document.hidden && active.get().listVisible

// ---------- sohbet listesi ----------

let chatsSeq = 0
export async function loadChats() {
  const my = ++chatsSeq
  try {
    const list = await chatApi.list()
    if (my !== chatsSeq) return
    chats.set({ list, error: null, notReady: false })
    // Listedeki sayılar okunmamış deposunu da tazeler
    unread.set((u) => {
      const next = { ...u.chats }
      for (const c of list) next[c.id] = c.unread
      return { total: u.total, chats: next }
    })
  } catch (e) {
    if (my !== chatsSeq) return
    chats.set((s) => ({ ...s, error: errText(e), notReady: isNotReady(e) }))
  }
}

let chatsReloadTimer = 0
function reloadChatsSoon() {
  window.clearTimeout(chatsReloadTimer)
  chatsReloadTimer = window.setTimeout(loadChats, 300)
}

export function upsertChat(c: Chat) {
  c = normChat(c)
  chats.set((s) => {
    const list = s.list ?? []
    const i = list.findIndex((x) => x.id === c.id)
    const next = i >= 0 ? list.map((x) => (x.id === c.id ? { ...x, ...c, lastMessage: c.lastMessage ?? x.lastMessage } : x)) : [c, ...list]
    return { ...s, list: sortChats(next) }
  })
}

// Kendi isteğimizle ayrıldığımız sohbetler: "çıkarıldın" uyarısı gösterilmez
const leaving = new Set<number>()
export const markChatLeaving = (id: number) => { leaving.add(id) }
export const wasLeaving = (id: number) => leaving.has(id)

export function removeChatLocal(id: number) {
  chats.set((s) => ({ ...s, list: s.list ? s.list.filter((x) => x.id !== id) : s.list }))
  msgs.set((m) => { const n = { ...m }; delete n[id]; return n })
  unread.set((u) => { const n = { ...u.chats }; delete n[id]; return { total: Math.max(0, u.total - (u.chats[id] ?? 0)), chats: n } })
}

export function patchChatLocal(id: number, p: Partial<Chat>) {
  chats.set((s) => ({ ...s, list: s.list ? s.list.map((x) => (x.id === id ? { ...x, ...p } : x)) : s.list }))
}

const activity = (c: Chat) => c.lastMessage?.createdAt ?? c.updatedAt ?? 0
const sortChats = (l: Chat[]) => [...l].sort((a, b) => activity(b) - activity(a))

export function getChat(id: number) {
  return chats.get().list?.find((c) => c.id === id)
}

// ---------- okunmamış ----------

export async function refreshUnread() {
  try {
    const r = await chatApi.unread()
    const per: Record<number, number> = {}
    for (const [k, v] of Object.entries(r.chats ?? {})) per[Number(k)] = v
    unread.set({ total: r.total || 0, chats: per })
  } catch { /* rozet kritik değil */ }
}

function setUnread(chatId: number, n: number | ((old: number) => number)) {
  unread.set((u) => {
    const old = u.chats[chatId] ?? 0
    const v = Math.max(0, typeof n === 'function' ? n(old) : n)
    if (v === old) return u
    return { total: Math.max(0, u.total + v - old), chats: { ...u.chats, [chatId]: v } }
  })
}

const readSent: Record<number, number> = {}
export function markRead(chatId: number, lastId: number) {
  if (lastId <= 0) return
  setUnread(chatId, 0)
  patchChatLocal(chatId, { unread: 0 })
  if ((readSent[chatId] ?? 0) >= lastId) return
  readSent[chatId] = lastId
  chatApi.read(chatId, lastId).catch(() => { readSent[chatId] = 0 })
}

// ---------- mesaj önbelleği ----------

const isTemp = (m: Message) => !!m.local
function insertSorted(list: Message[], m: Message): Message[] {
  const real = list.filter((x) => !isTemp(x))
  const temps = list.filter(isTemp)
  const i = real.findIndex((x) => x.id === m.id)
  if (i >= 0) {
    const copy = real.slice()
    copy[i] = m
    return [...copy, ...temps]
  }
  let at = real.length
  while (at > 0 && real[at - 1].id > m.id) at--
  return [...real.slice(0, at), m, ...real.slice(at), ...temps]
}

function setMsgs(chatId: number, fn: (c: ChatMsgs) => ChatMsgs) {
  msgs.set((all) => {
    const cur = all[chatId]
    if (!cur) return all
    return { ...all, [chatId]: fn(cur) }
  })
}

const lastServerId = (c: ChatMsgs | undefined) => {
  if (!c) return 0
  for (let i = c.messages.length - 1; i >= 0; i--) if (!isTemp(c.messages[i])) return c.messages[i].id
  return 0
}
const firstServerId = (c: ChatMsgs) => c.messages.find((m) => !isTemp(m))?.id ?? 0

const EMPTY_MSGS: ChatMsgs = { messages: [], hasMore: false, hasMoreAfter: false, loading: false, error: null }

export function getMsgs(chatId: number) { return msgs.get()[chatId] }

export async function loadLatest(chatId: number) {
  const temps = msgs.get()[chatId]?.messages.filter(isTemp) ?? []
  msgs.set((all) => ({ ...all, [chatId]: { ...(all[chatId] ?? EMPTY_MSGS), loading: true, error: null } }))
  try {
    const r = await chatApi.messages(chatId, { limit: 50 })
    msgs.set((all) => ({ ...all, [chatId]: { messages: [...r.messages, ...temps], hasMore: r.hasMore, hasMoreAfter: false, loading: false, error: null } }))
  } catch (e) {
    setMsgs(chatId, (c) => ({ ...c, loading: false, error: errText(e) }))
    throw e
  }
}

const loadingOlder = new Set<number>()
export async function loadOlder(chatId: number) {
  const cur = msgs.get()[chatId]
  if (!cur || !cur.hasMore || loadingOlder.has(chatId)) return
  const before = firstServerId(cur)
  if (!before) return
  loadingOlder.add(chatId)
  try {
    const r = await chatApi.messages(chatId, { before, limit: 50 })
    setMsgs(chatId, (c) => {
      let list = c.messages
      for (const m of r.messages) list = insertSorted(list, m)
      return { ...c, messages: list, hasMore: r.hasMore }
    })
  } finally {
    loadingOlder.delete(chatId)
  }
}

const loadingNewer = new Set<number>()
export async function loadNewer(chatId: number) {
  const cur = msgs.get()[chatId]
  if (!cur || !cur.hasMoreAfter || loadingNewer.has(chatId)) return
  loadingNewer.add(chatId)
  try {
    const r = await chatApi.messages(chatId, { after: lastServerId(cur), limit: 50 })
    setMsgs(chatId, (c) => {
      let list = c.messages
      for (const m of r.messages) list = insertSorted(list, m)
      return { ...c, messages: list, hasMoreAfter: r.hasMore }
    })
  } finally {
    loadingNewer.delete(chatId)
  }
}

// Belirli bir mesajın çevresini yükler (arama sonucundan veya bağlantıdan atlama)
export async function loadAround(chatId: number, mid: number) {
  const temps = msgs.get()[chatId]?.messages.filter(isTemp) ?? []
  msgs.set((all) => ({ ...all, [chatId]: { ...(all[chatId] ?? EMPTY_MSGS), loading: true, error: null } }))
  try {
    const [a, b] = await Promise.all([
      chatApi.messages(chatId, { before: mid + 1, limit: 30 }),
      chatApi.messages(chatId, { after: mid, limit: 30 }),
    ])
    msgs.set((all) => ({
      ...all,
      [chatId]: { messages: [...a.messages, ...b.messages, ...(b.hasMore ? [] : temps)], hasMore: a.hasMore, hasMoreAfter: b.hasMore, loading: false, error: null },
    }))
  } catch (e) {
    setMsgs(chatId, (c) => ({ ...c, loading: false, error: errText(e) }))
    throw e
  }
}

// Bağlantı geri gelince kaçanları tamamla
async function catchUp() {
  refreshUnread()
  loadChats()
  const all = msgs.get()
  for (const key of Object.keys(all)) {
    const id = Number(key)
    const c = all[id]
    if (!c || c.hasMoreAfter || c.loading) continue
    const after = lastServerId(c)
    try {
      if (!after) { await loadLatest(id); continue }
      const r = await chatApi.messages(id, { after, limit: 100 })
      if (r.hasMore) { await loadLatest(id); continue }
      setMsgs(id, (cur) => {
        let list = cur.messages
        for (const m of r.messages) list = dropMatchingTemp(insertSorted(list, m), m)
        return { ...cur, messages: list }
      })
      if (isViewingBottom(id) && r.messages.length) markRead(id, r.messages[r.messages.length - 1].id)
    } catch (e) {
      // Sohbetten çıkarıldıysak (403/404) önbellekten sil
      if (e instanceof ApiError && (e.status === 403 || e.status === 404)) removeChatLocal(id)
    }
  }
}

// Kendi gönderdiğimiz mesaj WebSocket'ten POST yanıtından önce gelirse geçici kopya kalkar
function dropMatchingTemp(list: Message[], m: Message): Message[] {
  if (m.author !== me.username) return list
  const i = list.findIndex((x) => x.local?.status === 'sending' && x.body.trim() === m.body.trim() && (x.replyTo?.id ?? 0) === (m.replyTo?.id ?? 0))
  if (i < 0) return list
  const t = list[i]
  pendingMatch.set(t.local!.tempId, m.id)
  return list.filter((_, j) => j !== i)
}
const pendingMatch = new Map<string, number>()

// ---------- olay işleme ----------

function handle(e: ChatEvent) {
  switch (e.type) {
    case 'hello':
      break
    case 'message.new': {
      const m = normMsg(e.message)
      setMsgs(m.chatId, (c) => (c.hasMoreAfter ? c : { ...c, messages: dropMatchingTemp(insertSorted(c.messages, m), m) }))
      const known = getChat(m.chatId)
      if (known) {
        chats.set((s) => ({ ...s, list: s.list ? sortChats(s.list.map((x) => (x.id === m.chatId ? { ...x, lastMessage: m, hidden: false } : x))) : s.list }))
      } else reloadChatsSoon()
      if (m.author !== me.username) {
        if (!isViewingBottom(m.chatId)) {
          setUnread(m.chatId, (n) => n + 1)
          patchChatLocal(m.chatId, { unread: (unread.get().chats[m.chatId] ?? 0) })
        }
        clearTyping(m.chatId, m.author)
      }
      break
    }
    case 'message.updated': {
      const m = normMsg(e.message)
      setMsgs(m.chatId, (c) => (c.messages.some((x) => x.id === m.id) ? { ...c, messages: insertSorted(c.messages, m) } : c))
      chats.set((s) => ({ ...s, list: s.list ? s.list.map((x) => (x.id === m.chatId && x.lastMessage?.id === m.id ? { ...x, lastMessage: m } : x)) : s.list }))
      break
    }
    case 'message.deleted': {
      const gone = (m: Message): Message => ({ ...m, deleted: true, body: '', attachments: [], mentions: [] })
      setMsgs(e.chatId, (c) => ({
        ...c,
        messages: c.messages.map((m) => (m.id === e.id ? gone(m) : m.replyTo?.id === e.id ? { ...m, replyTo: { ...m.replyTo, body: '', deleted: true } } : m)),
      }))
      chats.set((s) => ({ ...s, list: s.list ? s.list.map((x) => (x.id === e.chatId && x.lastMessage?.id === e.id ? { ...x, lastMessage: gone(x.lastMessage) } : x)) : s.list }))
      break
    }
    case 'chat.updated':
      if (e.chat) upsertChat(e.chat)
      break
    case 'chat.removed':
      removeChatLocal(e.chatId)
      break
    case 'read': {
      reads.set((r) => {
        const cur = r[e.chatId] ?? {}
        if ((cur[e.username] ?? 0) >= e.lastId) return r
        return { ...r, [e.chatId]: { ...cur, [e.username]: e.lastId } }
      })
      // Başka sekmede / cihazda okuduk
      if (e.username === me.username) {
        const last = lastServerId(msgs.get()[e.chatId]) || getChat(e.chatId)?.lastMessage?.id || 0
        if (e.lastId >= last) { setUnread(e.chatId, 0); patchChatLocal(e.chatId, { unread: 0 }) }
      }
      break
    }
    case 'typing':
      if (e.username !== me.username) setTyping(e.chatId, e.username, e.displayName || e.username)
      break
    case 'presence':
      presence.set((p) => (p[e.username] === e.online ? p : { ...p, [e.username]: e.online }))
      break
    case 'pong':
      break
  }
  eventSubs.forEach((f) => { try { f(e) } catch { /* bir dinleyicinin hatası diğerlerini durdurmasın */ } })
}

// Testler ve geliştirme için: sunucudan gelmiş gibi olay işle
export const dispatchChatEvent = handle

const typingTimers: Record<string, number> = {}
function setTyping(chatId: number, username: string, name: string) {
  typing.set((t) => ({ ...t, [chatId]: { ...(t[chatId] ?? {}), [username]: { name, until: Date.now() + 6000 } } }))
  const k = `${chatId}:${username}`
  window.clearTimeout(typingTimers[k])
  typingTimers[k] = window.setTimeout(() => clearTyping(chatId, username), 6000)
}
function clearTyping(chatId: number, username: string) {
  typing.set((t) => {
    if (!t[chatId]?.[username]) return t
    const c = { ...t[chatId] }
    delete c[username]
    return { ...t, [chatId]: c }
  })
}

// ---------- gönderme ----------

let tempSeq = 0

export function sendMessage(chatId: number, body: string, replyTo: Message | null, files: File[]) {
  tempSeq++
  const tempId = `gecici-${tempSeq}`
  const m: Message = {
    id: -tempSeq, chatId, author: me.username, authorName: me.displayName, kind: 'text', body,
    replyTo: replyTo ? { id: replyTo.id, author: replyTo.author, authorName: replyTo.authorName, body: replyTo.body.slice(0, 200), deleted: replyTo.deleted } : null,
    createdAt: Math.floor(Date.now() / 1000), deleted: false, attachments: [], mentions: [],
    local: { tempId, status: 'sending', files, replyTo },
  }
  if (!msgs.get()[chatId]) msgs.set((all) => ({ ...all, [chatId]: { messages: [], hasMore: false, hasMoreAfter: false, loading: false, error: null } }))
  setMsgs(chatId, (c) => ({ ...c, messages: [...c.messages, m] }))
  void deliver(chatId, m)
}

export function retrySend(chatId: number, tempId: string) {
  const cur = msgs.get()[chatId]?.messages.find((x) => x.local?.tempId === tempId)
  if (!cur || !cur.local) return
  const m: Message = { ...cur, local: { ...cur.local, status: 'sending', error: undefined } }
  setMsgs(chatId, (c) => ({ ...c, messages: c.messages.map((x) => (x.local?.tempId === tempId ? m : x)) }))
  void deliver(chatId, m)
}

export function discardTemp(chatId: number, tempId: string) {
  setMsgs(chatId, (c) => ({ ...c, messages: c.messages.filter((x) => x.local?.tempId !== tempId) }))
}

async function deliver(chatId: number, m: Message) {
  const local = m.local!
  try {
    const real = await chatApi.send(chatId, m.body, m.replyTo?.id)
    pendingMatch.delete(local.tempId)
    setMsgs(chatId, (c) => {
      const list = c.messages.filter((x) => x.local?.tempId !== local.tempId)
      const exists = list.find((x) => x.id === real.id)
      return { ...c, messages: c.hasMoreAfter ? list : insertSorted(list, exists ? { ...real, attachments: exists.attachments } : real) }
    })
    chats.set((s) => ({ ...s, list: s.list ? sortChats(s.list.map((x) => (x.id === chatId ? { ...x, lastMessage: real, hidden: false } : x))) : s.list }))
    markRead(chatId, real.id)
    if (local.files.length) await uploadAll(chatId, real.id, local.files)
  } catch (e) {
    const matched = pendingMatch.get(local.tempId)
    pendingMatch.delete(local.tempId)
    if (matched) return // WebSocket'ten zaten geldi
    setMsgs(chatId, (c) => ({
      ...c,
      messages: c.messages.map((x) => (x.local?.tempId === local.tempId ? { ...x, local: { ...local, status: 'failed', error: errText(e) } } : x)),
    }))
  }
}

async function uploadAll(chatId: number, messageId: number, files: File[]) {
  const items: UploadItem[] = files.map((f, i) => ({ key: `${messageId}-${i}`, file: f, sent: 0, total: f.size }))
  uploads.set((u) => ({ ...u, [messageId]: items }))
  for (const it of items) await uploadOne(chatId, messageId, it.key)
}

export async function retryUpload(chatId: number, messageId: number, key: string) {
  await uploadOne(chatId, messageId, key)
}

function patchUpload(messageId: number, key: string, p: Partial<UploadItem>) {
  uploads.set((u) => {
    const list = u[messageId]
    if (!list) return u
    const next = list.map((x) => (x.key === key ? { ...x, ...p } : x))
    // Hepsi bitince ilerleme listesi kalkar
    if (next.every((x) => x.done)) { const c = { ...u }; delete c[messageId]; return c }
    return { ...u, [messageId]: next }
  })
}

async function uploadOne(chatId: number, messageId: number, key: string) {
  const it = uploads.get()[messageId]?.find((x) => x.key === key)
  if (!it) return
  if (it.file.size > MAX_FILE) { patchUpload(messageId, key, { error: 'Dosya 20 MB sınırını aşıyor' }); return }
  patchUpload(messageId, key, { error: undefined, sent: 0 })
  try {
    const a = await xhrUpload(`/api/attachments?kind=chat&ref=${messageId}`, it.file, (sent) => patchUpload(messageId, key, { sent }))
    setMsgs(chatId, (c) => ({
      ...c,
      messages: c.messages.map((x) => (x.id === messageId && !(x.attachments ?? []).some((y) => y.id === a.id) ? { ...x, attachments: [...(x.attachments ?? []), a] } : x)),
    }))
    patchUpload(messageId, key, { done: true, sent: it.total })
  } catch (e) {
    patchUpload(messageId, key, { error: errText(e) })
  }
}

export function dismissUploads(messageId: number) {
  uploads.set((u) => { const c = { ...u }; delete c[messageId]; return c })
}

function xhrUpload(url: string, file: File, onProgress: (sent: number) => void): Promise<ChatAttachment> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', url)
    xhr.setRequestHeader('X-Panel', '1')
    xhr.upload.onprogress = (e) => onProgress(e.loaded)
    xhr.onload = () => {
      let data: any = null
      try { data = JSON.parse(xhr.responseText) } catch { /* HTML hata sayfası olabilir */ }
      if (xhr.status >= 200 && xhr.status < 300 && data) return resolve(data as ChatAttachment)
      if (xhr.status === 401) notifyUnauthorized()
      reject(new ApiError(xhr.status, data?.error || `Yükleme başarısız (HTTP ${xhr.status})`, data))
    }
    xhr.onerror = () => reject(new Error('Bağlantı koptu, dosya yüklenemedi'))
    const f = new FormData()
    f.append('file', file)
    xhr.send(f)
  })
}

// Düzenleme ve silme sonrası yerel önbelleği hemen güncelle (WebSocket olayı da gelir)
export function applyLocalEdit(m: Message) {
  handle({ type: 'message.updated', message: m })
}
export function applyLocalDelete(chatId: number, id: number) {
  handle({ type: 'message.deleted', chatId, id })
}

// ---------- biçim yardımcıları ----------

export function plainPreview(body: string, max = 120) {
  const s = (body || '')
    .replace(/```[\s\S]*?```/g, ' [kod] ')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/[*_~`#>]+/g, '')
    .replace(/\s+/g, ' ')
    .trim()
  return s.length > max ? s.slice(0, max - 1) + '…' : s
}

export function messagePreview(m: Message | null | undefined, chat: Chat, meName: string) {
  if (!m) return ''
  if (m.deleted) return 'Bu mesaj silindi'
  if (m.kind === 'system') return plainPreview(m.body)
  let text = plainPreview(m.body)
  if (!text && (m.attachments?.length ?? 0) > 0) {
    const imgs = m.attachments!.every((a) => a.mime.startsWith('image/'))
    text = imgs ? '📷 fotoğraf' : '📎 dosya'
  } else if (!text) text = '📎 dosya'
  if (m.author === meName) return `Sen: ${text}`
  if (chat.kind === 'group') return `${(m.authorName || m.author).split(/\s+/)[0]}: ${text}`
  return text
}

const sameDay = (a: Date, b: Date) => a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()

export function listTime(unix: number) {
  if (!unix) return ''
  const d = new Date(unix * 1000)
  const now = new Date()
  if (sameDay(d, now)) return clockTime(unix)
  const y = new Date(now); y.setDate(now.getDate() - 1)
  if (sameDay(d, y)) return 'Dün'
  if (now.getTime() - d.getTime() < 6 * 86400000) return d.toLocaleDateString('tr-TR', { weekday: 'short' })
  return d.toLocaleDateString('tr-TR', { day: '2-digit', month: '2-digit', year: '2-digit' })
}

export function dayLabel(unix: number) {
  const d = new Date(unix * 1000)
  const now = new Date()
  if (sameDay(d, now)) return 'Bugün'
  const y = new Date(now); y.setDate(now.getDate() - 1)
  if (sameDay(d, y)) return 'Dün'
  return d.toLocaleDateString('tr-TR', { day: 'numeric', month: 'long', weekday: 'long', year: d.getFullYear() === now.getFullYear() ? undefined : 'numeric' })
}

export const dayKey = (unix: number) => { const d = new Date(unix * 1000); return `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}` }
export const clockTime = (unix: number) => new Date(unix * 1000).toLocaleTimeString('tr-TR', { hour: '2-digit', minute: '2-digit' })

export function typingText(list: { name: string }[]) {
  if (list.length === 0) return ''
  const first = (n: string) => n.split(/\s+/)[0]
  if (list.length === 1) return `${first(list[0].name)} yazıyor…`
  if (list.length === 2) return `${first(list[0].name)} ve ${first(list[1].name)} yazıyor…`
  return `${list.length} kişi yazıyor…`
}

export function messageLink(chatId: number, mid: number) {
  return `${location.origin}/sohbet?sohbet=${chatId}&mesaj=${mid}`
}
