// Tam ekran görüntüleyici: kaydırarak geçiş, iki parmakla / çift dokunarak yakınlaştırma,
// masaüstünde ok tuşları, videoları yerinde oynatma, bilgi paneli ve işlemler.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Link } from 'react-router-dom'
import {
  ChevronLeft, ChevronRight, Download, FolderOpen, ImageOff, Info, MapPin, MoreVertical, Plus, Star, Trash2, X,
} from 'lucide-react'
import { api } from '../../lib/api'
import { bytes } from '../../lib/format'
import { clock, contentUrl, downloadUrl, filesLink, longDate, thumbUrl, type GalleryItem, type MyFile } from '../../lib/gallery'
import { Menu, MenuItem, cn } from '../ui'

export interface LightboxActions {
  canAddToAlbum?: (it: GalleryItem) => boolean
  onAddToAlbum?: (it: GalleryItem) => void
  canOpenFiles?: boolean
  // Albüm içinden açıldıysa (sadece albüm sahibine)
  onSetCover?: (it: GalleryItem) => void
  onRemove?: (it: GalleryItem) => void
}

type Zoom = { s: number; x: number; y: number }
const Z0: Zoom = { s: 1, x: 0, y: 0 }
const MAX = 5

export function Lightbox({ items, index, onIndex, onClose, onNearEnd, actions, me }: {
  items: GalleryItem[]; index: number; onIndex: (i: number) => void; onClose: () => void
  onNearEnd?: () => void; actions: LightboxActions; me: string
}) {
  const item = items[index]
  const [dx, setDx] = useState(0)
  const [anim, setAnim] = useState(false)
  const [zoom, setZoom] = useState<Zoom>(Z0)
  const [zoomAnim, setZoomAnim] = useState(false)
  const [chrome, setChrome] = useState(true)
  const [info, setInfo] = useState(false)
  const stage = useRef<HTMLDivElement>(null)
  const g = useRef<{
    mode: 'none' | 'swipe' | 'pan' | 'pinch' | 'ignore'
    sx: number; sy: number; t: number; moved: boolean
    start: Zoom; d0: number; lastTap: number; tapTimer: number; axis: '' | 'x' | 'y'; dy: number
  }>({ mode: 'none', sx: 0, sy: 0, t: 0, moved: false, start: Z0, d0: 1, lastTap: 0, tapTimer: 0, axis: '', dy: 0 })
  const zoomRef = useRef(zoom)
  zoomRef.current = zoom

  // Geçişte yakınlaştırma sıfırlanır
  useLayoutEffect(() => { setZoom(Z0); setDx(0); setAnim(false) }, [index])
  useEffect(() => { if (onNearEnd && index >= items.length - 4) onNearEnd() }, [index, items.length, onNearEnd])

  useEffect(() => {
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => { document.body.style.overflow = prev; window.clearTimeout(g.current.tapTimer) }
  }, [])

  const width = () => stage.current?.clientWidth || window.innerWidth
  const go = useCallback((dir: 1 | -1) => {
    const ni = index + dir
    if (ni < 0 || ni >= items.length || anim) return
    setAnim(true)
    setDx(-dir * width())
    window.setTimeout(() => { onIndex(ni) }, 200)
  }, [index, items.length, anim, onIndex])

  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if (document.querySelectorAll('[role="dialog"]').length > 1) return
      const tag = (e.target as HTMLElement)?.tagName
      if (tag === 'INPUT' || tag === 'TEXTAREA') return
      if (e.key === 'Escape') { if (info) setInfo(false); else onClose() }
      else if (e.key === 'ArrowRight') go(1)
      else if (e.key === 'ArrowLeft') go(-1)
      else if (e.key === 'i') setInfo((v) => !v)
    }
    window.addEventListener('keydown', k)
    return () => window.removeEventListener('keydown', k)
  }, [go, onClose, info])

  const clampZoom = (z: Zoom): Zoom => {
    const el = stage.current
    const W = el?.clientWidth || window.innerWidth, H = el?.clientHeight || window.innerHeight
    const s = Math.min(MAX, Math.max(1, z.s))
    if (s <= 1.01) return Z0
    const mx = (W * (s - 1)) / 2, my = (H * (s - 1)) / 2
    return { s, x: Math.max(-mx, Math.min(mx, z.x)), y: Math.max(-my, Math.min(my, z.y)) }
  }

  const toggleZoomAt = (cx: number, cy: number) => {
    const el = stage.current
    if (!el) return
    const r = el.getBoundingClientRect()
    setZoomAnim(true)
    if (zoomRef.current.s > 1) setZoom(Z0)
    else {
      const s = 2.5
      setZoom(clampZoom({ s, x: (r.width / 2 - (cx - r.left)) * (s - 1), y: (r.height / 2 - (cy - r.top)) * (s - 1) }))
    }
    window.setTimeout(() => setZoomAnim(false), 220)
  }

  const isVideo = item?.kind === 'video'

  const onTouchStart = (e: React.TouchEvent) => {
    const st = g.current
    if (anim) return
    setZoomAnim(false)
    if (e.touches.length === 2 && !isVideo) {
      const [a, b] = [e.touches[0], e.touches[1]]
      st.mode = 'pinch'
      st.d0 = Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY) || 1
      st.start = zoomRef.current
      st.moved = true
      setDx(0)
      return
    }
    if (e.touches.length !== 1) return
    const t = e.touches[0]
    st.sx = t.clientX; st.sy = t.clientY; st.t = Date.now(); st.moved = false; st.axis = ''; st.dy = 0
    st.start = zoomRef.current
    // Video kontrollerinin bulunduğu alt şerit kaydırmaya karışmaz
    const r = stage.current?.getBoundingClientRect()
    if (isVideo && r && t.clientY > r.bottom - 90) { st.mode = 'ignore'; return }
    st.mode = zoomRef.current.s > 1 ? 'pan' : 'swipe'
  }

  const onTouchMove = (e: React.TouchEvent) => {
    const st = g.current
    if (st.mode === 'pinch' && e.touches.length === 2) {
      const [a, b] = [e.touches[0], e.touches[1]]
      const d = Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)
      const s = Math.min(MAX, Math.max(0.8, st.start.s * (d / st.d0)))
      const k = s / st.start.s
      setZoom({ s, x: st.start.x * k, y: st.start.y * k })
      return
    }
    if (e.touches.length !== 1) return
    const t = e.touches[0]
    const mx = t.clientX - st.sx, my = t.clientY - st.sy
    if (Math.abs(mx) > 6 || Math.abs(my) > 6) st.moved = true
    if (st.mode === 'pan') setZoom(clampZoom({ s: st.start.s, x: st.start.x + mx, y: st.start.y + my }))
    else if (st.mode === 'swipe') {
      if (!st.axis && st.moved) st.axis = Math.abs(mx) > Math.abs(my) ? 'x' : 'y'
      if (st.axis === 'x') {
        // Uçlarda direnç
        const edge = (index === 0 && mx > 0) || (index === items.length - 1 && mx < 0)
        setDx(edge ? mx / 3 : mx)
      } else if (st.axis === 'y') st.dy = my
    }
  }

  const onTouchEnd = (e: React.TouchEvent) => {
    const st = g.current
    if (st.mode === 'pinch') {
      if (e.touches.length === 0) { setZoomAnim(true); setZoom((z) => clampZoom(z)); st.mode = 'none'; window.setTimeout(() => setZoomAnim(false), 220) }
      else if (e.touches.length === 1) { st.mode = 'pan'; st.sx = e.touches[0].clientX; st.sy = e.touches[0].clientY; st.start = zoomRef.current }
      return
    }
    if (e.touches.length > 0) return
    const mode = st.mode
    st.mode = 'none'
    if (mode === 'ignore') return
    if (mode === 'swipe' && st.axis === 'x') {
      const fast = Date.now() - st.t < 250 && Math.abs(dx) > 30
      const th = Math.min(90, width() * 0.18)
      if ((dx < -th || (fast && dx < 0)) && index < items.length - 1) { go(1); return }
      if ((dx > th || (fast && dx > 0)) && index > 0) { go(-1); return }
      setAnim(true); setDx(0); window.setTimeout(() => setAnim(false), 200)
      return
    }
    if (mode === 'swipe' && st.axis === 'y') {
      if (st.dy > 110) onClose()
      return
    }
    if (st.moved) return
    // Dokunma: tek dokunuş arayüzü gizler/gösterir, çift dokunuş yakınlaştırır
    const now = Date.now()
    const touch = e.changedTouches[0]
    if (!isVideo && now - st.lastTap < 300) {
      window.clearTimeout(st.tapTimer)
      st.lastTap = 0
      toggleZoomAt(touch.clientX, touch.clientY)
      e.preventDefault()
      return
    }
    st.lastTap = now
    if (!isVideo) {
      window.clearTimeout(st.tapTimer)
      st.tapTimer = window.setTimeout(() => setChrome((c) => !c), 300)
    }
  }

  // Masaüstü: tekerlekle yakınlaştırma, sürükleyerek kaydırma, çift tıklama
  const mouse = useRef<{ down: boolean; sx: number; sy: number; start: Zoom }>({ down: false, sx: 0, sy: 0, start: Z0 })
  const onWheel = (e: React.WheelEvent) => {
    if (isVideo) return
    const s = zoomRef.current.s * (e.deltaY < 0 ? 1.15 : 1 / 1.15)
    setZoom(clampZoom({ ...zoomRef.current, s, x: zoomRef.current.x * (s / zoomRef.current.s), y: zoomRef.current.y * (s / zoomRef.current.s) }))
  }

  if (!item) return null
  const slides = [index - 1, index, index + 1]
  const mine = item.owner === me
  const canAdd = actions.canAddToAlbum?.(item) && actions.onAddToAlbum
  const hasMore = canAdd || actions.canOpenFiles || actions.onSetCover || actions.onRemove

  return createPortal(
    <div role="dialog" aria-modal aria-label="Fotoğraf görüntüleyici" className="fixed inset-0 z-50 flex bg-black text-white select-none">
      <div className="relative min-w-0 flex-1 overflow-hidden">
        <div ref={stage} className="absolute inset-0 touch-none"
          onTouchStart={onTouchStart} onTouchMove={onTouchMove} onTouchEnd={onTouchEnd} onWheel={onWheel}
          onDoubleClick={(e) => { if (!isVideo && !('ontouchstart' in window)) toggleZoomAt(e.clientX, e.clientY) }}
          onMouseDown={(e) => { if (zoomRef.current.s > 1 && e.button === 0) { mouse.current = { down: true, sx: e.clientX, sy: e.clientY, start: zoomRef.current }; e.preventDefault() } }}
          onMouseMove={(e) => { const m = mouse.current; if (m.down) setZoom(clampZoom({ s: m.start.s, x: m.start.x + e.clientX - m.sx, y: m.start.y + e.clientY - m.sy })) }}
          onMouseUp={() => { mouse.current.down = false }} onMouseLeave={() => { mouse.current.down = false }}
          onClick={(e) => { if (!('ontouchstart' in window) && e.target === e.currentTarget && zoomRef.current.s === 1 && !isVideo) setChrome((c) => !c) }}>
          <div className={cn('flex h-full', anim && 'transition-transform duration-200 ease-out')}
            style={{ transform: `translate3d(calc(-100% + ${dx}px),0,0)` }}>
            {slides.map((i) => (
              <div key={i < 0 || i >= items.length ? `bos${i - index}` : items[i].id} className="relative h-full w-full shrink-0">
                {i >= 0 && i < items.length && (
                  <Slide item={items[i]} active={i === index} zoom={i === index ? zoom : Z0} zoomAnim={zoomAnim} />
                )}
              </div>
            ))}
          </div>
        </div>

        {/* Üst çubuk */}
        <div className={cn('absolute inset-x-0 top-0 flex items-center gap-1 bg-gradient-to-b from-black/70 to-transparent px-2 pb-6 pt-[max(0.5rem,env(safe-area-inset-top))] transition-opacity',
          chrome ? 'opacity-100' : 'pointer-events-none opacity-0')}>
          <IconBtn label="Kapat" onClick={onClose}><X size={22} /></IconBtn>
          <div className="min-w-0 flex-1 px-1 leading-tight">
            <div className="truncate text-sm font-medium">{shortDate(item.takenAt)}</div>
            <div className="truncate text-xs text-white/70">{index + 1} / {items.length}{!mine ? ` · ${item.ownerName || item.owner}` : ''}</div>
          </div>
          <IconBtn label="Bilgi" onClick={() => setInfo((v) => !v)} active={info}><Info size={20} /></IconBtn>
          <a href={downloadUrl(item.id)} aria-label="İndir" title="İndir" className="grid size-10 place-items-center rounded-full hover:bg-white/10"><Download size={20} /></a>
          {hasMore && (
            <Menu trigger={(t) => <IconBtn label="Diğer işlemler" onClick={t}><MoreVertical size={20} /></IconBtn>}>
              {(close) => (
                <div className="text-foreground">
                  {canAdd && <MenuItem onClick={() => { close(); actions.onAddToAlbum!(item) }}><Plus size={15} /> Albüme ekle</MenuItem>}
                  {actions.onSetCover && <MenuItem onClick={() => { close(); actions.onSetCover!(item) }}><Star size={15} /> Albüm kapağı yap</MenuItem>}
                  {actions.canOpenFiles && (
                    <Link to={filesLink(item.id)} onClick={close} className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-accent [&_svg]:text-muted-foreground">
                      <FolderOpen size={15} /> Dosyalarım'da aç
                    </Link>
                  )}
                  {actions.onRemove && <MenuItem danger onClick={() => { close(); actions.onRemove!(item) }}><Trash2 size={15} /> Albümden çıkar</MenuItem>}
                </div>
              )}
            </Menu>
          )}
        </div>

        {/* Masaüstü okları */}
        {index > 0 && (
          <button type="button" onClick={() => go(-1)} aria-label="Önceki"
            className={cn('absolute left-3 top-1/2 hidden size-11 -translate-y-1/2 place-items-center rounded-full bg-black/40 hover:bg-black/60 cursor-pointer [@media(hover:hover)]:grid', !chrome && 'opacity-0')}>
            <ChevronLeft size={24} />
          </button>
        )}
        {index < items.length - 1 && (
          <button type="button" onClick={() => go(1)} aria-label="Sonraki"
            className={cn('absolute right-3 top-1/2 hidden size-11 -translate-y-1/2 place-items-center rounded-full bg-black/40 hover:bg-black/60 cursor-pointer [@media(hover:hover)]:grid', !chrome && 'opacity-0')}>
            <ChevronRight size={24} />
          </button>
        )}
      </div>

      {info && <InfoPanel item={item} mine={mine} onClose={() => setInfo(false)} />}
    </div>,
    document.body,
  )
}

function IconBtn({ label, onClick, children, active }: { label: string; onClick: () => void; children: ReactNode; active?: boolean }) {
  return (
    <button type="button" onClick={onClick} aria-label={label} title={label}
      className={cn('grid size-10 shrink-0 place-items-center rounded-full hover:bg-white/10 cursor-pointer', active && 'bg-white/15')}>
      {children}
    </button>
  )
}

function shortDate(unix: number) {
  return new Date(unix * 1000).toLocaleDateString('tr-TR', { day: 'numeric', month: 'long', year: 'numeric' })
}

function Slide({ item, active, zoom, zoomAnim }: { item: GalleryItem; active: boolean; zoom: Zoom; zoomAnim: boolean }) {
  const [loaded, setLoaded] = useState(false)
  const [err, setErr] = useState(false)
  const [thumbErr, setThumbErr] = useState(false)
  const tf = { transform: `translate3d(${zoom.x}px, ${zoom.y}px, 0) scale(${zoom.s})` }

  if (item.kind === 'video') {
    if (!active) {
      return item.hasThumb && !thumbErr
        ? <img src={thumbUrl(item.id)} alt="" className="absolute inset-0 size-full object-contain" onError={() => setThumbErr(true)} draggable={false} />
        : null
    }
    return (
      <div className="absolute inset-0 flex items-center justify-center pt-14 pb-2">
        <video key={item.id} src={contentUrl(item.id)} poster={item.hasThumb ? thumbUrl(item.id) : undefined} controls playsInline preload="metadata"
          className="max-h-full max-w-full" onError={() => setErr(true)} />
        {err && <Unsupported id={item.id} video />}
      </div>
    )
  }

  return (
    <div className={cn('absolute inset-0 will-change-transform', zoomAnim && 'transition-transform duration-200 ease-out')} style={tf}>
      {!loaded && item.hasThumb && !thumbErr && (
        <img src={thumbUrl(item.id)} alt="" className="absolute inset-0 size-full object-contain" onError={() => setThumbErr(true)} draggable={false} />
      )}
      {!err && (
        <img src={contentUrl(item.id)} alt={item.name || ''} draggable={false} decoding="async"
          onLoad={() => setLoaded(true)} onError={() => setErr(true)}
          className={cn('absolute inset-0 size-full object-contain transition-opacity duration-150', loaded ? 'opacity-100' : 'opacity-0')} />
      )}
      {err && <Unsupported id={item.id} />}
    </div>
  )
}

function Unsupported({ id, video }: { id: number; video?: boolean }) {
  return (
    <div className="absolute inset-0 grid place-items-center p-6">
      <div className="max-w-xs rounded-xl bg-black/70 p-5 text-center">
        <ImageOff size={26} className="mx-auto mb-2 text-white/70" />
        <p className="text-sm">{video ? 'Bu video tarayıcıda oynatılamıyor.' : 'Bu fotoğraf tarayıcıda gösterilemiyor.'}</p>
        <p className="mt-1 text-xs text-white/60">Biçim desteklenmiyor olabilir (ör. HEIC). İndirip cihazında açabilirsin.</p>
        <a href={downloadUrl(id)} className="mt-3 inline-flex h-9 items-center gap-2 rounded-md bg-white px-4 text-sm font-medium text-black"><Download size={15} /> İndir</a>
      </div>
    </div>
  )
}

const detailCache = new Map<number, MyFile | null>()

function InfoPanel({ item, mine, onClose }: { item: GalleryItem; mine: boolean; onClose: () => void }) {
  const [file, setFile] = useState<MyFile | null | undefined>(() => detailCache.get(item.id))
  useEffect(() => {
    if (detailCache.has(item.id)) { setFile(detailCache.get(item.id)); return }
    setFile(undefined)
    let alive = true
    // Dosyalarım iznin yoksa ayrıntılar zaman çizelgesindeki bilgilerle sınırlı kalır
    api.get<MyFile>(`/api/myfiles/${item.id}`).then((f) => { detailCache.set(item.id, f); if (alive) setFile(f) })
      .catch(() => { detailCache.set(item.id, null); if (alive) setFile(null) })
    return () => { alive = false }
  }, [item.id])

  const w = file?.width ?? item.width, h = file?.height ?? item.height
  const dur = file?.duration ?? item.duration
  const size = file?.size ?? item.size
  const name = file?.name ?? item.name
  const loc = item.location

  return (
    <aside className="alt-gir absolute inset-x-0 bottom-0 z-10 max-h-[60dvh] overflow-y-auto rounded-t-2xl border-t border-white/10 bg-neutral-900 pb-[env(safe-area-inset-bottom)] md:static md:inset-auto md:max-h-none md:w-80 md:shrink-0 md:rounded-none md:border-l md:border-t-0">
      <div className="flex items-center justify-between px-4 pb-1 pt-3">
        <h2 className="text-sm font-semibold">Bilgi</h2>
        <button type="button" onClick={onClose} aria-label="Bilgiyi kapat" className="grid size-8 place-items-center rounded-full hover:bg-white/10 cursor-pointer"><X size={16} /></button>
      </div>
      <dl className="grid grid-cols-2 gap-x-4 gap-y-3 px-4 pb-5 pt-2 text-sm md:grid-cols-1">
        <Row label="Tarih" wide>{longDate(item.takenAt)}</Row>
        {name && <Row label="Ad" wide><span className="break-all">{name}</span></Row>}
        {size ? <Row label="Boyut">{bytes(size)}</Row> : null}
        {w && h ? <Row label="Çözünürlük">{w} × {h}{item.kind === 'image' ? ` · ${((w * h) / 1e6).toFixed(1).replace('.', ',')} MP` : ''}</Row> : null}
        {item.kind === 'video' && dur ? <Row label="Süre">{clock(dur)}</Row> : null}
        <Row label="Sahibi">{mine ? 'Sen' : (item.ownerName || item.owner)}</Row>
        {loc && (
          <Row label="Konum" wide>
            <span className="inline-flex items-center gap-1"><MapPin size={13} /> {loc.lat.toFixed(5)}, {loc.lon.toFixed(5)}</span>
            <a href={`https://www.openstreetmap.org/?mlat=${loc.lat}&mlon=${loc.lon}#map=16/${loc.lat}/${loc.lon}`} target="_blank" rel="noreferrer noopener"
              className="mt-0.5 block text-xs text-white/60 underline underline-offset-2">Haritada aç (OpenStreetMap)</a>
          </Row>
        )}
        {file === undefined && <p className="col-span-full text-xs text-white/50">Ayrıntılar yükleniyor…</p>}
      </dl>
    </aside>
  )
}

function Row({ label, children, wide }: { label: string; children: ReactNode; wide?: boolean }) {
  return (
    <div className={wide ? 'col-span-full' : ''}>
      <dt className="text-xs text-white/50">{label}</dt>
      <dd className="mt-0.5">{children}</dd>
    </div>
  )
}
