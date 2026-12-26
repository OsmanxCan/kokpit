// Video oynatıcı sayfası: tarayıcının kendi oynatıcısı, kaldığın yerden devam sorusu,
// ~10 sn'de bir ve duraklatınca / sayfadan çıkınca konum kaydı, hız, tam ekran ve çalma listesinde sıradaki.
import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowLeft, Download, Expand, FolderOpen, ListPlus, Music, Play, RotateCcw, SkipForward } from 'lucide-react'
import { Link } from 'react-router-dom'
import { bytes } from '../../lib/format'
import { clock, contentUrl, downloadUrl, filesLink, thumbUrl } from '../../lib/gallery'
import { resumable, saveProgress, saveProgressBeacon, stripExt, type MediaItem } from '../../lib/media'
import { Button, Select, cn } from '../ui'

const SPEEDS = [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2]

export function VideoPlayer({ item, me, playlist, onBack, onSelect, canOpenFiles, onAddToPlaylist, onBeforePlay }: {
  item: MediaItem
  me: string
  playlist?: { id: number; name: string; items: MediaItem[] } | null
  onBack: () => void
  onSelect: (it: MediaItem) => void // çalma listesinde başka öğe (ses de olabilir)
  canOpenFiles: boolean
  onAddToPlaylist?: (it: MediaItem) => void
  onBeforePlay?: () => void // ses çalıyorsa durdurmak için
}) {
  const video = useRef<HTMLVideoElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const lastSave = useRef(0)
  const [askResume, setAskResume] = useState(() => resumable(item.progress, item.duration))
  const [speed, setSpeed] = useState(() => Number(localStorage.getItem('medya-hiz')) || 1)
  const [err, setErr] = useState(false)

  const idx = playlist ? playlist.items.findIndex((x) => x.id === item.id) : -1
  const nextItem = playlist && idx >= 0 && idx < playlist.items.length - 1 ? playlist.items[idx + 1] : null

  const save = useCallback((beacon = false) => {
    const v = video.current
    if (!v) return
    const d = v.duration && isFinite(v.duration) ? v.duration : (item.duration || 0)
    if (!d) return
    const pos = v.ended ? d : v.currentTime
    if (pos < 1) return
    lastSave.current = Date.now()
    if (beacon) saveProgressBeacon(item.id, pos, d)
    else saveProgress(item.id, pos, d).catch(() => {})
  }, [item.id, item.duration])

  useEffect(() => {
    const onHide = () => { if (document.visibilityState === 'hidden') save(true) }
    const onUnload = () => save(true)
    document.addEventListener('visibilitychange', onHide)
    window.addEventListener('pagehide', onUnload)
    return () => {
      document.removeEventListener('visibilitychange', onHide)
      window.removeEventListener('pagehide', onUnload)
      save(true)
    }
  }, [save])

  useEffect(() => { if (video.current) video.current.playbackRate = speed; localStorage.setItem('medya-hiz', String(speed)) }, [speed])

  // Kilit ekranında başlık (video için de)
  useEffect(() => {
    if (!('mediaSession' in navigator)) return
    try {
      navigator.mediaSession.metadata = new MediaMetadata({
        title: stripExt(item.name), artist: item.ownerName || item.owner, album: playlist?.name || 'Kokpit Medya',
        artwork: item.hasThumb ? [{ src: new URL(thumbUrl(item.id), location.href).href, sizes: '480x270', type: 'image/jpeg' }] : [],
      })
    } catch { /* yoksay */ }
    try { navigator.mediaSession.setActionHandler('nexttrack', nextItem ? () => onSelect(nextItem) : null) } catch { /* yoksay */ }
  }, [item, playlist?.name, nextItem, onSelect])

  const resume = (fromStart: boolean) => {
    const v = video.current
    setAskResume(false)
    if (!v) return
    if (!fromStart && item.progress) v.currentTime = item.progress.position
    else v.currentTime = 0
    v.play().catch(() => {})
  }

  const fullscreen = () => {
    const v = video.current as (HTMLVideoElement & { webkitEnterFullscreen?: () => void }) | null
    const el = box.current
    if (document.fullscreenElement) { document.exitFullscreen().catch(() => {}); return }
    if (el?.requestFullscreen) el.requestFullscreen().catch(() => v?.webkitEnterFullscreen?.())
    else v?.webkitEnterFullscreen?.() // iPhone Safari
  }

  const shared = item.owner !== me

  return (
    <div className="mx-auto w-full max-w-6xl lg:grid lg:grid-cols-[minmax(0,1fr)_20rem] lg:gap-6">
      <div className="min-w-0">
        <div className="mb-3 flex items-center gap-2">
          <Button variant="ghost" size="icon" className="size-9" onClick={onBack} aria-label="Geri"><ArrowLeft size={18} /></Button>
          <h2 className="min-w-0 flex-1 truncate text-base font-semibold">{stripExt(item.name)}</h2>
        </div>

        <div ref={box} className="relative -mx-4 overflow-hidden bg-black sm:mx-0 sm:rounded-xl [&:fullscreen]:rounded-none">
          <video ref={video} key={item.id} src={contentUrl(item.id)} poster={item.hasThumb ? thumbUrl(item.id) : undefined}
            controls={!askResume} playsInline preload="metadata" autoPlay={!askResume}
            className="mx-auto block aspect-video max-h-[75dvh] w-full bg-black [:fullscreen_&]:max-h-none [:fullscreen_&]:h-full"
            onLoadedMetadata={(e) => { e.currentTarget.playbackRate = speed }}
            onPlay={() => { onBeforePlay?.(); lastSave.current = Date.now() }}
            onPause={(e) => { if (!e.currentTarget.ended) save() }}
            onTimeUpdate={(e) => { if (!e.currentTarget.paused && Date.now() - lastSave.current > 10000) save() }}
            onEnded={() => { save(); if (nextItem) onSelect(nextItem) }}
            onError={() => setErr(true)} />
          {askResume && item.progress && (
            <div className="absolute inset-0 grid place-items-center bg-black/55 p-4">
              <div className="w-full max-w-xs rounded-xl bg-popover p-4 text-center text-foreground shadow-lg">
                <p className="text-sm font-medium">Kaldığın yerden devam et ({clock(item.progress.position)})?</p>
                <div className="mt-3 flex justify-center gap-2">
                  <Button size="sm" className="h-9" onClick={() => resume(true)}><RotateCcw size={14} /> Baştan başla</Button>
                  <Button size="sm" variant="default" className="h-9" onClick={() => resume(false)} autoFocus><Play size={14} fill="currentColor" /> Devam et</Button>
                </div>
              </div>
            </div>
          )}
          {err && (
            <div className="absolute inset-0 grid place-items-center bg-black/70 p-4 text-center text-white">
              <div className="max-w-xs">
                <p className="text-sm">Bu video tarayıcıda oynatılamıyor.</p>
                <p className="mt-1 text-xs text-white/60">Kokpit videoları dönüştürmez; tarayıcının desteklediği biçimler (çoğunlukla MP4/H.264, WebM) oynatılır. İndirip cihazında açabilirsin.</p>
                <a href={downloadUrl(item.id)} className="mt-3 inline-flex h-9 items-center gap-2 rounded-md bg-white px-4 text-sm font-medium text-black"><Download size={15} /> İndir</a>
              </div>
            </div>
          )}
        </div>

        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Select value={String(speed)} onChange={(e) => setSpeed(Number(e.target.value))} aria-label="Oynatma hızı" className="h-9 w-auto text-[13px]">
            {SPEEDS.map((s) => <option key={s} value={s}>{s === 1 ? 'Normal hız' : `${String(s).replace('.', ',')}×`}</option>)}
          </Select>
          <Button size="sm" className="h-9" onClick={fullscreen} aria-label="Tam ekran"><Expand size={15} /> <span className="hidden sm:inline">Tam ekran</span></Button>
          {nextItem && <Button size="sm" className="h-9" onClick={() => onSelect(nextItem)} aria-label="Sonraki"><SkipForward size={15} /> <span className="hidden min-[380px]:inline">Sonraki</span></Button>}
          <div className="ml-auto flex items-center gap-1">
            {onAddToPlaylist && <Button variant="ghost" size="icon" className="size-9" onClick={() => onAddToPlaylist(item)} aria-label="Çalma listesine ekle" title="Çalma listesine ekle"><ListPlus size={17} /></Button>}
            <a href={downloadUrl(item.id)} aria-label="İndir" title="İndir" className="grid size-9 place-items-center rounded-md hover:bg-accent"><Download size={17} /></a>
            {canOpenFiles && <Link to={filesLink(item.id)} aria-label="Dosyalarım'da aç" title="Dosyalarım'da aç" className="grid size-9 place-items-center rounded-md hover:bg-accent"><FolderOpen size={17} /></Link>}
          </div>
        </div>
        <p className="mt-2 text-xs text-muted-foreground">
          {[item.duration ? clock(item.duration) : null, item.width && item.height ? `${item.width}×${item.height}` : null, bytes(item.size), shared ? `${item.ownerName || item.owner} paylaştı` : null].filter(Boolean).join(' · ')}
        </p>
      </div>

      {playlist && (
        <aside className="mt-6 lg:mt-12">
          <h3 className="mb-2 text-sm font-semibold">{playlist.name} <span className="font-normal text-muted-foreground">· {idx + 1}/{playlist.items.length}</span></h3>
          <ul className="space-y-1">
            {playlist.items.map((p, i) => (
              <li key={p.id}>
                <button type="button" onClick={() => p.id !== item.id && onSelect(p)}
                  className={cn('flex w-full items-center gap-2.5 rounded-lg p-1.5 text-left hover:bg-accent cursor-pointer', p.id === item.id && 'bg-accent')}>
                  <span className="w-4 shrink-0 text-right text-xs tabular-nums text-muted-foreground">{p.id === item.id ? <Play size={11} fill="currentColor" className="ml-auto" /> : i + 1}</span>
                  {p.kind === 'video'
                    ? <span className="relative block aspect-video w-24 shrink-0 overflow-hidden rounded bg-muted">{p.hasThumb && <img src={thumbUrl(p.id)} alt="" loading="lazy" className="size-full object-cover" />}</span>
                    : <span className="grid aspect-video w-24 shrink-0 place-items-center rounded bg-muted text-muted-foreground"><Music size={16} /></span>}
                  <span className="grid min-w-0 flex-1">
                    <span className={cn('line-clamp-2 text-[13px] leading-snug', p.id === item.id && 'font-semibold')}>{stripExt(p.name)}</span>
                    <span className="text-xs text-muted-foreground">{p.duration ? clock(p.duration) : ''}</span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </aside>
      )}
    </div>
  )
}
