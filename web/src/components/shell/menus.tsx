// Ana ekranın sağ tık menüsü, duvar kağıdı seçici ve widget düzenleyici.
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { ArrowDown, ArrowUp, Check, Trash2, Upload } from 'lucide-react'
import { useMe } from '../../lib/me'
import { CUSTOM_WALLPAPER, MAX_WIDGETS, useDesktop, wallpaperOf, wallpapers, widgetAllowed, widgetNames, widgetOrder, type WidgetKey } from '../../lib/desktop'
import { Button, Dialog, Switch, cn, toast } from '../ui'

export interface MenuPos { x: number; y: number }
export interface CtxItem { label: string; icon?: ReactNode; onClick: () => void }

// İmleç (veya parmak) konumunda açılan küçük menü
export function ContextMenu({ pos, items, onClose }: { pos: MenuPos | null; items: CtxItem[]; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null)
  const [at, setAt] = useState<MenuPos | null>(null)
  useEffect(() => {
    if (!pos) return setAt(null)
    // Ekrandan taşmasın
    const w = 224, h = items.length * 36 + 10
    setAt({ x: Math.min(pos.x, window.innerWidth - w - 8), y: Math.min(pos.y, window.innerHeight - h - 8) })
    const out = (e: Event) => { if (!ref.current?.contains(e.target as Node)) onClose() }
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    document.addEventListener('pointerdown', out)
    window.addEventListener('keydown', esc)
    window.addEventListener('resize', onClose)
    window.addEventListener('scroll', onClose, true)
    return () => {
      document.removeEventListener('pointerdown', out); window.removeEventListener('keydown', esc)
      window.removeEventListener('resize', onClose); window.removeEventListener('scroll', onClose, true)
    }
  }, [pos, items.length, onClose])
  if (!at) return null
  return createPortal(
    <div ref={ref} role="menu" style={{ left: at.x, top: at.y }}
      className="dark cam cam-koyu sayfa-gir fixed z-[60] w-56 rounded-xl p-1 text-foreground">
      {items.map((it) => (
        <button key={it.label} role="menuitem" onClick={() => { onClose(); it.onClick() }}
          className="flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-sm hover:bg-white/10 cursor-pointer [&_svg]:size-4 [&_svg]:text-white/70">
          {it.icon}{it.label}
        </button>
      ))}
    </div>,
    document.body,
  )
}

// Telefonda basılı tutma: 500 ms sonra menüyü açar, kaydırma başlarsa iptal olur
export function useLongPress(onLong: (p: MenuPos) => void) {
  const t = useRef<number | undefined>(undefined)
  const start = useRef<MenuPos | null>(null)
  const fired = useRef(false)
  const cancel = () => { window.clearTimeout(t.current); start.current = null }
  return {
    fired,
    handlers: {
      onPointerDown: (e: React.PointerEvent) => {
        if (e.pointerType === 'mouse') return
        fired.current = false
        start.current = { x: e.clientX, y: e.clientY }
        const p = { x: e.clientX, y: e.clientY }
        t.current = window.setTimeout(() => { fired.current = true; navigator.vibrate?.(10); onLong(p) }, 500)
      },
      onPointerMove: (e: React.PointerEvent) => {
        if (start.current && Math.hypot(e.clientX - start.current.x, e.clientY - start.current.y) > 10) cancel()
      },
      onPointerUp: cancel,
      onPointerCancel: cancel,
    },
  }
}

export function WallpaperDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { wallpaper, prefs, save, uploadWallpaper, removeCustom } = useDesktop()
  const [busy, setBusy] = useState(false)
  const file = useRef<HTMLInputElement>(null)
  const custom = prefs.custom ? wallpaperOf(CUSTOM_WALLPAPER, prefs.custom) : null
  const list = [...(custom ? [custom] : []), ...wallpapers]

  async function pick(f?: File) {
    if (!f) return
    setBusy(true)
    try { await uploadWallpaper(f); toast.ok('Duvar kağıdı güncellendi') } catch (e) { toast.err((e as Error).message) } finally { setBusy(false) }
  }

  return (
    <Dialog open={open} onClose={onClose} title="Duvar kağıdı" description="Düğmeler ve vurgular duvar kağıdının rengini alır. Kendi fotoğrafını da yükleyebilirsin; sadece sen görürsün." wide>
      <ul className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        {list.map((w) => {
          const on = w.id === wallpaper.id
          return (
            <li key={w.id}>
              <button onClick={() => save({ wallpaper: w.id })} aria-pressed={on}
                className="group w-full rounded-xl text-left outline-none cursor-pointer focus-visible:ring-[3px] focus-visible:ring-ring/50">
                <span style={{ background: w.thumb ? `center / cover url("${w.thumb}")` : w.bg }}
                  className={cn('relative block aspect-[16/10] w-full overflow-hidden rounded-lg ring-2 ring-offset-2 ring-offset-popover transition-shadow',
                    on ? 'ring-primary' : 'ring-transparent group-hover:ring-border')}>
                  {on && <span className="absolute right-1.5 top-1.5 grid size-5 place-items-center rounded-full bg-primary text-primary-foreground"><Check size={12} strokeWidth={3} /></span>}
                </span>
                <span className="mt-1.5 block truncate text-sm">{w.name}</span>
              </button>
            </li>
          )
        })}
        <li>
          <button onClick={() => file.current?.click()} disabled={busy}
            className="flex aspect-[16/10] w-full flex-col items-center justify-center gap-1.5 rounded-lg border-2 border-dashed text-sm text-muted-foreground hover:border-ring hover:text-foreground cursor-pointer disabled:opacity-60">
            <Upload size={18} />{busy ? 'Yükleniyor…' : 'Fotoğraf yükle'}
          </button>
          <input ref={file} type="file" accept="image/jpeg,image/png" hidden onChange={(e) => { pick(e.target.files?.[0]); e.target.value = '' }} />
          <span className="mt-1.5 block text-xs text-muted-foreground">JPEG veya PNG, en fazla 12 MB</span>
        </li>
      </ul>
      {custom && (
        <div className="mt-4 flex justify-end">
          <Button variant="outline" size="sm" onClick={() => removeCustom().catch((e) => toast.err((e as Error).message))}><Trash2 size={14} /> Kendi fotoğrafımı kaldır</Button>
        </div>
      )}
    </Dialog>
  )
}

export function WidgetsDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { me } = useMe()
  const { prefs, save } = useDesktop()
  const allowed = widgetOrder.filter((w) => widgetAllowed(me, w))
  // Görünenler kayıttaki sırayla, gizlenenler sonda varsayılan sırayla
  const shown = prefs.widgets.filter((w): w is WidgetKey => allowed.includes(w as WidgetKey))
  const list = [...shown, ...allowed.filter((w) => !shown.includes(w))]

  const setShown = (next: WidgetKey[]) => save({ widgets: next })
  const toggle = (w: WidgetKey, on: boolean) => {
    if (on && shown.length >= MAX_WIDGETS) return toast.err(`Ana ekranda en fazla ${MAX_WIDGETS} widget gösterilir`)
    setShown(on ? list.filter((x) => x === w || shown.includes(x)) : shown.filter((x) => x !== w))
  }
  const move = (w: WidgetKey, d: -1 | 1) => {
    const i = shown.indexOf(w), j = i + d
    if (i < 0 || j < 0 || j >= shown.length) return
    const n = [...shown];[n[i], n[j]] = [n[j], n[i]]
    setShown(n)
  }

  return (
    <Dialog open={open} onClose={onClose} title="Widget'ları düzenle" description={`Ana ekranda görünecek widget'ları (en fazla ${MAX_WIDGETS}) ve sıralarını seç.`}
      footer={<Button onClick={onClose}>Tamam</Button>}>
      {allowed.length === 0
        ? <p className="text-sm text-muted-foreground">Rolün için kullanılabilir widget yok.</p>
        : (
          <ul className="divide-y rounded-lg border">
            {list.map((w) => {
              const on = shown.includes(w), i = shown.indexOf(w)
              return (
                <li key={w} className="flex items-center gap-2 px-3 py-2.5">
                  <Switch checked={on} onChange={(v) => toggle(w, v)} label={widgetNames[w]} />
                  <span className={cn('flex-1 text-sm', !on && 'text-muted-foreground')}>{widgetNames[w]}</span>
                  <button disabled={!on || i === 0} onClick={() => move(w, -1)} aria-label="Yukarı taşı"
                    className="grid size-7 place-items-center rounded-md hover:bg-accent disabled:opacity-30 cursor-pointer disabled:cursor-default"><ArrowUp size={14} /></button>
                  <button disabled={!on || i === shown.length - 1} onClick={() => move(w, 1)} aria-label="Aşağı taşı"
                    className="grid size-7 place-items-center rounded-md hover:bg-accent disabled:opacity-30 cursor-pointer disabled:cursor-default"><ArrowDown size={14} /></button>
                </li>
              )
            })}
          </ul>
        )}
    </Dialog>
  )
}
