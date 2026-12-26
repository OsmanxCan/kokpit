// Telefon uygulaması (PWA, 1.2): service worker, "uygulamayı yükle", bildirim aboneliği ve ikon rozeti.
import { useSyncExternalStore } from 'react'
import { api } from './api'
import { inApp } from './app'

// ---------------------------------------------------------------- service worker

let openHandler: ((path: string) => void) | null = null

/** Bildirime dokununca açık pencerede gidilecek yolu alır (App içinden bağlanır). */
export function onNotificationOpen(fn: (path: string) => void) {
  openHandler = fn
  return () => { if (openHandler === fn) openHandler = null }
}

export function registerServiceWorker() {
  if (inApp || !('serviceWorker' in navigator) || !window.isSecureContext) return
  navigator.serviceWorker.register('/sw.js').catch(() => { /* eski tarayıcı veya http */ })
  navigator.serviceWorker.addEventListener('message', (e) => {
    const m = e.data || {}
    if (m.type === 'kokpit-ac' && typeof m.url === 'string') {
      const u = new URL(m.url, location.origin)
      if (u.origin === location.origin) openHandler?.(u.pathname + u.search)
    }
  })
}

// ---------------------------------------------------------------- uygulamayı yükle

interface InstallEvent extends Event { prompt: () => Promise<void>; userChoice: Promise<{ outcome: string }> }
let deferred: InstallEvent | null = null
const installListeners = new Set<() => void>()
const emitInstall = () => installListeners.forEach((l) => l())

if (typeof window !== 'undefined') {
  window.addEventListener('beforeinstallprompt', (e) => { e.preventDefault(); deferred = e as InstallEvent; emitInstall() })
  window.addEventListener('appinstalled', () => { deferred = null; emitInstall() })
}

export const isStandalone = () =>
  window.matchMedia?.('(display-mode: standalone)').matches || (navigator as unknown as { standalone?: boolean }).standalone === true
export const isIOS = () => /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)

/** Tarayıcı kurulum penceresi açılabilir mi? (Chrome/Edge/Android) */
export function useCanInstall() {
  return useSyncExternalStore((l) => { installListeners.add(l); return () => { installListeners.delete(l) } }, () => !!deferred, () => false)
}

export async function promptInstall(): Promise<boolean> {
  if (!deferred) return false
  const e = deferred
  await e.prompt()
  const r = await e.userChoice
  deferred = null
  emitInstall()
  return r.outcome === 'accepted'
}

// ---------------------------------------------------------------- bildirimler

export const pushSupported = () =>
  window.isSecureContext && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window

function keyBytes(b64: string): Uint8Array {
  const pad = '='.repeat((4 - (b64.length % 4)) % 4)
  const raw = atob((b64 + pad).replace(/-/g, '+').replace(/_/g, '/'))
  const out = new Uint8Array(raw.length)
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i)
  return out
}

export interface PushState { supported: boolean; enabled: boolean; permission: NotificationPermission | 'unsupported'; subscribed: boolean; devices: number }

export async function pushState(): Promise<PushState> {
  if (!pushSupported()) return { supported: false, enabled: false, permission: 'unsupported', subscribed: false, devices: 0 }
  const reg = await navigator.serviceWorker.getRegistration()
  const sub = await reg?.pushManager.getSubscription()
  const st = await api.get<{ enabled: boolean; subscribed?: boolean; devices?: number }>('/api/push' + (sub ? `?endpoint=${encodeURIComponent(sub.endpoint)}` : ''))
  return { supported: true, enabled: st.enabled, permission: Notification.permission, subscribed: !!sub && !!st.subscribed, devices: st.devices ?? 0 }
}

export async function enablePush() {
  const st = await api.get<{ enabled: boolean; publicKey?: string }>('/api/push')
  if (!st.enabled || !st.publicKey) throw new Error('Sunucuda bildirimler kullanılamıyor')
  const perm = await Notification.requestPermission()
  if (perm !== 'granted') throw new Error('Bildirim izni verilmedi. Tarayıcının site ayarlarından izin verebilirsin.')
  const reg = await navigator.serviceWorker.ready
  let sub = await reg.pushManager.getSubscription()
  // Sunucunun anahtarı değiştiyse (yeni kurulum) eski aboneliği yenile
  if (sub && sub.options?.applicationServerKey) {
    const cur = new Uint8Array(sub.options.applicationServerKey)
    const want = keyBytes(st.publicKey)
    if (cur.length !== want.length || cur.some((b, i) => b !== want[i])) { await sub.unsubscribe(); sub = null }
  }
  if (!sub) sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(st.publicKey) as BufferSource })
  await api.post('/api/push/subscriptions', sub.toJSON())
}

export async function disablePush() {
  const reg = await navigator.serviceWorker.getRegistration()
  const sub = await reg?.pushManager.getSubscription()
  if (!sub) return
  await api.post('/api/push/unsubscribe', { endpoint: sub.endpoint }).catch(() => {})
  await sub.unsubscribe()
}

export const testPush = () => api.post<{ sent: number }>('/api/push/test')

// ---------------------------------------------------------------- rozet

/** Uygulama ikonundaki sayı (destekleyen cihazlarda). */
export function setBadge(n: number) {
  const nav = navigator as Navigator & { setAppBadge?: (n?: number) => Promise<void>; clearAppBadge?: () => Promise<void> }
  if (!nav.setAppBadge) return
  ;(n > 0 ? nav.setAppBadge(n) : nav.clearAppBadge?.())?.catch(() => {})
}

/** Açılan sohbetin bildirimlerini bildirim merkezinden kaldırır. */
export function closeChatNotifications(chatId: number) {
  navigator.serviceWorker?.controller?.postMessage({ type: 'bildirimleri-kapat', tag: `sohbet-${chatId}` })
}
