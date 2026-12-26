// Ana ekran (1.1): duvar kağıtları, vurgu rengi ve kullanıcının dock/widget tercihleri.
// Tercihler hesaba bağlıdır (PUT /api/me/desktop); her cihazda aynı görünür.
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { api, upload, type Me } from './api'
import { can, isAdmin } from './me'
import { toast } from '../components/ui'

export interface DesktopPrefs { wallpaper?: string; dock: string[]; widgets: string[]; custom?: number }

export interface Wallpaper { id: string; name: string; hue: number; chroma?: number; image?: string; thumb?: string; bg?: string }

// Hazır duvar kağıtları: Kokpit'le birlikte gelen, kodla üretilmiş manzaralar
// (web/scripts/duvar-uret.py). Telif sorunu yoktur.
const photo = (id: string, name: string, hue: number, chroma?: number): Wallpaper =>
  ({ id, name, hue, chroma, image: `/duvar/${id}.jpg`, thumb: `/duvar/${id}-k.jpg` })

export const wallpapers: Wallpaper[] = [
  photo('zirve', 'Zirve', 30),
  photo('aurora', 'Kutup ışığı', 165),
  photo('gece', 'Gece', 255),
  photo('sis', 'Sis', 160, 0.1),
  photo('kumul', 'Kumul', 55, 0.13),
  photo('okyanus', 'Okyanus', 225),
  { id: 'grafit', name: 'Grafit', hue: 255, chroma: 0.1, bg: 'radial-gradient(60% 55% at 28% 18%, oklch(0.42 0.025 250 / .9), transparent 70%), radial-gradient(60% 55% at 75% 82%, oklch(0.33 0.035 265 / .9), transparent 70%), oklch(0.19 0.01 250)' },
]

export const DEFAULT_WALLPAPER = 'zirve'
export const CUSTOM_WALLPAPER = 'ozel'

export function wallpaperOf(id: string | undefined, custom?: number): Wallpaper {
  if (id === CUSTOM_WALLPAPER && custom) {
    const url = `/api/me/wallpaper?v=${custom}`
    return { id: CUSTOM_WALLPAPER, name: 'Kendi fotoğrafın', hue: 250, image: url, thumb: url }
  }
  return wallpapers.find((w) => w.id === id) ?? wallpapers[0]
}

export const wallpaperCSS = (w: Wallpaper) => (w.image ? `center / cover no-repeat url("${w.image}"), oklch(0.2 0.02 ${w.hue})` : w.bg!)

// Vurgu rengi: düğmeler, anahtarlar, odak halkası ve marka rengi duvar kağıdından gelir.
export function applyAccent(hue: number, chroma = 0.16) {
  const r = document.documentElement.style
  r.setProperty('--wp-primary', `oklch(0.56 ${chroma} ${hue})`)
  r.setProperty('--wp-primary-fg', 'oklch(0.99 0 0)')
  r.setProperty('--wp-brand', `oklch(0.76 ${Math.min(chroma, 0.15)} ${hue})`)
  r.setProperty('--wp-hue', String(hue))
}

// Kendi fotoğrafının baskın rengini bulur (doygun piksellerin ağırlıklı ortalaması)
async function imageHue(url: string): Promise<{ hue: number; chroma: number } | null> {
  const img = new Image()
  img.src = url
  try { await img.decode() } catch { return null }
  const c = document.createElement('canvas'); c.width = 48; c.height = 27
  const g = c.getContext('2d'); if (!g) return null
  g.drawImage(img, 0, 0, 48, 27)
  const d = g.getImageData(0, 0, 48, 27).data
  let x = 0, y = 0, wsum = 0
  for (let i = 0; i < d.length; i += 4) {
    const r = d[i] / 255, gg = d[i + 1] / 255, b = d[i + 2] / 255
    const max = Math.max(r, gg, b), min = Math.min(r, gg, b), s = max - min
    if (s < 0.08 || max < 0.15) continue
    let h = max === r ? ((gg - b) / s) % 6 : max === gg ? (b - r) / s + 2 : (r - gg) / s + 4
    h *= 60
    const w = s * s
    x += Math.cos((h * Math.PI) / 180) * w; y += Math.sin((h * Math.PI) / 180) * w; wsum += w
  }
  if (wsum < 1) return { hue: 250, chroma: 0.04 }
  // HSL tonunu kabaca OKLCH tonuna çevir (kırmızı ~25, sarı ~100, yeşil ~145, mavi ~260)
  const hsl = (Math.atan2(y, x) * 180) / Math.PI + 360
  const map = [[0, 25], [60, 100], [120, 145], [180, 195], [240, 262], [300, 330], [360, 385]]
  const h = hsl % 360
  let ok = 25
  for (let i = 0; i < map.length - 1; i++) if (h >= map[i][0] && h <= map[i + 1][0]) { ok = map[i][1] + ((h - map[i][0]) / 60) * (map[i + 1][1] - map[i][1]); break }
  return { hue: Math.round(ok % 360), chroma: 0.15 }
}

// Uygulama ve widget kimlikleri (sunucu da aynı biçimi doğrular: [a-z0-9-])
export type AppKey = 'server' | 'fener' | 'chat' | 'files' | 'code' | 'notes' | 'tasks' | 'gallery' | 'media' | 'database' | 'contacts' | 'settings'
export type WidgetKey = 'alerts' | 'server' | 'tasks' | 'chat' | 'files' | 'storage'

export const appOrder: AppKey[] = ['server', 'fener', 'chat', 'files', 'code', 'notes', 'tasks', 'gallery', 'media', 'database', 'contacts', 'settings']

export function appAllowed(me: Me, id: AppKey): boolean {
  switch (id) {
    case 'server': case 'fener': return isAdmin(me)
    case 'settings': return true
    case 'code': return can(me, 'files', 'view')
    default: return can(me, id, 'view')
  }
}

export const widgetNames: Record<WidgetKey, string> = {
  alerts: 'Uyarılar', server: 'Canlı kullanım', tasks: 'Görevler', chat: 'Sohbet', files: 'Dosyalar', storage: 'Depolama',
}
export const widgetOrder: WidgetKey[] = ['files', 'storage', 'server', 'alerts', 'tasks', 'chat']
export const MAX_WIDGETS = 6

export function widgetAllowed(me: Me, id: WidgetKey): boolean {
  const ws = !!me.workspace?.ready
  switch (id) {
    case 'alerts': case 'server': return isAdmin(me)
    case 'tasks': return ws && can(me, 'tasks', 'view')
    case 'chat': return ws && can(me, 'chat', 'view')
    case 'files': case 'storage': return ws && can(me, 'files', 'view')
  }
}

function defaults(me: Me): DesktopPrefs {
  const dock: AppKey[] = isAdmin(me) ? ['server', 'chat', 'files', 'tasks', 'notes', 'settings'] : ['chat', 'files', 'tasks', 'notes', 'gallery', 'settings']
  const widgets: WidgetKey[] = isAdmin(me) ? ['files', 'alerts', 'server'] : ['files', 'storage', 'tasks']
  return { wallpaper: DEFAULT_WALLPAPER, dock, widgets }
}

function fromMe(me: Me): DesktopPrefs {
  const d = me.desktop
  if (!d) return defaults(me)
  return { wallpaper: d.wallpaper || DEFAULT_WALLPAPER, dock: d.dock ?? [], widgets: d.widgets ?? [], custom: d.custom }
}

interface Ctx {
  prefs: DesktopPrefs
  wallpaper: Wallpaper
  dock: AppKey[]        // izinli ve sıralı
  widgets: WidgetKey[]  // izinli, görünür ve sıralı
  save: (p: Partial<DesktopPrefs>) => void
  togglePin: (id: AppKey) => void
  uploadWallpaper: (f: File) => Promise<void>
  removeCustom: () => Promise<void>
}

const DesktopCtx = createContext<Ctx | null>(null)

export function DesktopProvider({ me, children }: { me: Me; children: ReactNode }) {
  const [prefs, setPrefs] = useState<DesktopPrefs>(() => fromMe(me))
  const pending = useRef(0)
  const serverJSON = JSON.stringify(me.desktop ?? null)

  // Başka cihazda değiştiyse (me yenilenince) yerel durumu güncelle; kaydetme sürerken dokunma
  useEffect(() => { if (!pending.current) setPrefs(fromMe(me)) }, [serverJSON]) // eslint-disable-line react-hooks/exhaustive-deps

  const wallpaper = wallpaperOf(prefs.wallpaper, prefs.custom)
  useEffect(() => {
    if (wallpaper.id !== CUSTOM_WALLPAPER) return applyAccent(wallpaper.hue, wallpaper.chroma)
    let alive = true
    imageHue(wallpaper.image!).then((r) => { if (alive && r) applyAccent(r.hue, r.chroma) })
    return () => { alive = false }
  }, [wallpaper])

  const uploadWallpaper = useCallback(async (f: File) => {
    const fd = new FormData(); fd.append('file', f)
    const j = await upload<{ wallpaper: string; custom: number }>('/api/me/wallpaper', fd)
    setPrefs((cur) => ({ ...cur, wallpaper: j.wallpaper, custom: j.custom }))
  }, [])
  const removeCustom = useCallback(async () => {
    const j = await api.del<{ wallpaper?: string; custom?: number } | null>('/api/me/wallpaper')
    setPrefs((cur) => ({ ...cur, wallpaper: j?.wallpaper || DEFAULT_WALLPAPER, custom: 0 }))
  }, [])

  const save = useCallback((p: Partial<DesktopPrefs>) => {
    setPrefs((cur) => {
      const next = { ...cur, ...p }
      pending.current++
      api.put('/api/me/desktop', { wallpaper: next.wallpaper, dock: next.dock, widgets: next.widgets })
        .catch((e) => toast.err((e as Error).message))
        .finally(() => { pending.current-- })
      return next
    })
  }, [])

  const value = useMemo<Ctx>(() => {
    const dock = prefs.dock.filter((id): id is AppKey => (appOrder as string[]).includes(id) && appAllowed(me, id as AppKey))
    const widgets = prefs.widgets.filter((id): id is WidgetKey => (widgetOrder as string[]).includes(id) && widgetAllowed(me, id as WidgetKey)).slice(0, MAX_WIDGETS)
    return {
      prefs, wallpaper, dock, widgets, save, uploadWallpaper, removeCustom,
      togglePin: (id) => save({ dock: prefs.dock.includes(id) ? prefs.dock.filter((x) => x !== id) : [...prefs.dock, id] }),
    }
  }, [prefs, wallpaper, me, save, uploadWallpaper, removeCustom])

  return <DesktopCtx.Provider value={value}>{children}</DesktopCtx.Provider>
}

export function useDesktop() {
  const c = useContext(DesktopCtx)
  if (!c) throw new Error('DesktopProvider yok')
  return c
}
