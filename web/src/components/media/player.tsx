// Ses çalar: sayfa boyunca yaşayan tek bir <audio>, kuyruk, ilerleme kaydı ve kilit ekranı kontrolleri
// (Media Session API). Mini çalar Medya sayfasının altında sabit durur.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ListMusic, Music, Pause, Play, SkipBack, SkipForward, X } from 'lucide-react'
import { clock, contentUrl, thumbUrl } from '../../lib/gallery'
import { resumable, saveProgress, saveProgressBeacon, stripExt, type MediaItem } from '../../lib/media'
import { Sheet, cn, toast } from '../ui'

export interface AudioCtl {
  queue: MediaItem[]
  index: number
  current: MediaItem | null
  playing: boolean
  time: number
  duration: number
  play: (queue: MediaItem[], index: number) => void
  toggle: () => void
  pause: () => void
  next: () => void
  prev: () => void
  seek: (t: number) => void
  jump: (index: number) => void
  stop: () => void
}

// Uzun kayıtlar (podcast, kitap) kaldığı yerden sessizce devam eder; şarkılar baştan başlar
const AUTO_RESUME_MIN = 600

export function useAudioPlayer(): AudioCtl {
  const [audio] = useState(() => new Audio())
  const [queue, setQueue] = useState<MediaItem[]>([])
  const [index, setIndex] = useState(-1)
  const [playing, setPlaying] = useState(false)
  const [time, setTime] = useState(0)
  const [duration, setDuration] = useState(0)
  const st = useRef({ queue, index, pendingSeek: 0, lastSave: 0, lastPos: 0 })
  st.current.queue = queue
  st.current.index = index

  const save = useCallback((beacon = false) => {
    const it = st.current.queue[st.current.index]
    if (!it) return
    const d = audio.duration && isFinite(audio.duration) ? audio.duration : (it.duration || 0)
    if (!d) return
    const pos = audio.ended ? d : audio.currentTime
    if (pos < 1) return
    st.current.lastSave = Date.now()
    if (beacon) saveProgressBeacon(it.id, pos, d)
    else saveProgress(it.id, pos, d).catch(() => {})
  }, [audio])

  const load = useCallback((q: MediaItem[], i: number) => {
    const it = q[i]
    if (!it) return
    if (st.current.queue[st.current.index]) save()
    const d = it.duration ?? it.progress?.duration ?? 0
    st.current.pendingSeek = it.progress && resumable(it.progress, it.duration) && d >= AUTO_RESUME_MIN ? it.progress.position : 0
    setQueue(q)
    setIndex(i)
    setTime(0)
    setDuration(d)
    audio.src = contentUrl(it.id)
    audio.play().catch(() => { /* tarayıcı otomatik oynatmayı engelledi: kullanıcı oynat'a basar */ })
  }, [audio, save])

  const next = useCallback(() => {
    const { queue: q, index: i } = st.current
    if (i < q.length - 1) load(q, i + 1)
  }, [load])
  const prev = useCallback(() => {
    const { queue: q, index: i } = st.current
    if (audio.currentTime > 3 || i <= 0) { audio.currentTime = 0; return }
    load(q, i - 1)
  }, [audio, load])
  const toggle = useCallback(() => { if (audio.paused) audio.play().catch(() => {}); else audio.pause() }, [audio])
  const pause = useCallback(() => audio.pause(), [audio])
  const seek = useCallback((t: number) => { if (isFinite(t)) { audio.currentTime = t; setTime(t) } }, [audio])
  const jump = useCallback((i: number) => load(st.current.queue, i), [load])
  const stop = useCallback(() => {
    save()
    audio.pause()
    audio.removeAttribute('src')
    audio.load()
    setQueue([]); setIndex(-1); setPlaying(false); setTime(0)
  }, [audio, save])

  useEffect(() => {
    const onMeta = () => {
      if (audio.duration && isFinite(audio.duration)) setDuration(audio.duration)
      if (st.current.pendingSeek) { audio.currentTime = st.current.pendingSeek; st.current.pendingSeek = 0 }
    }
    const onTime = () => {
      setTime(audio.currentTime)
      if (!audio.paused && Date.now() - st.current.lastSave > 10000) save()
      if ('mediaSession' in navigator && audio.duration && isFinite(audio.duration)) {
        try { navigator.mediaSession.setPositionState({ duration: audio.duration, position: Math.min(audio.currentTime, audio.duration), playbackRate: audio.playbackRate }) } catch { /* eski tarayıcı */ }
      }
    }
    const onPlay = () => { setPlaying(true); st.current.lastSave = Date.now() }
    const onPause = () => { setPlaying(false); if (!audio.ended) save() }
    const onEnded = () => {
      save()
      const { queue: q, index: i } = st.current
      if (i < q.length - 1) load(q, i + 1)
      else setPlaying(false)
    }
    const onError = () => {
      if (!audio.getAttribute('src')) return
      const it = st.current.queue[st.current.index]
      toast.err(`${it ? `"${stripExt(it.name)}" ` : ''}tarayıcıda çalınamıyor (biçim desteklenmiyor olabilir).`)
      setPlaying(false)
    }
    const onHide = () => { if (document.visibilityState === 'hidden' && !audio.paused) save(true) }
    const onUnload = () => save(true)
    audio.addEventListener('loadedmetadata', onMeta)
    audio.addEventListener('durationchange', onMeta)
    audio.addEventListener('timeupdate', onTime)
    audio.addEventListener('play', onPlay)
    audio.addEventListener('pause', onPause)
    audio.addEventListener('ended', onEnded)
    audio.addEventListener('error', onError)
    document.addEventListener('visibilitychange', onHide)
    window.addEventListener('pagehide', onUnload)
    return () => {
      audio.removeEventListener('loadedmetadata', onMeta)
      audio.removeEventListener('durationchange', onMeta)
      audio.removeEventListener('timeupdate', onTime)
      audio.removeEventListener('play', onPlay)
      audio.removeEventListener('pause', onPause)
      audio.removeEventListener('ended', onEnded)
      audio.removeEventListener('error', onError)
      document.removeEventListener('visibilitychange', onHide)
      window.removeEventListener('pagehide', onUnload)
    }
  }, [audio, save, load])

  // Sayfadan çıkınca çalma durur (konum kaydedilir)
  useEffect(() => () => {
    save(true)
    audio.pause()
    audio.removeAttribute('src')
    if ('mediaSession' in navigator) navigator.mediaSession.metadata = null
  }, [audio, save])

  const current = index >= 0 ? queue[index] ?? null : null

  // Kilit ekranı / bildirim alanı kontrolleri
  useEffect(() => {
    if (!('mediaSession' in navigator)) return
    const ms = navigator.mediaSession
    if (!current) { ms.metadata = null; return }
    try {
      ms.metadata = new MediaMetadata({
        title: stripExt(current.name),
        artist: current.ownerName || current.owner,
        album: 'Kokpit Medya',
        artwork: current.hasThumb ? [{ src: new URL(thumbUrl(current.id), location.href).href, sizes: '480x480', type: 'image/jpeg' }] : [],
      })
    } catch { /* MediaMetadata yok */ }
    const set = (a: MediaSessionAction, h: MediaSessionActionHandler | null) => { try { ms.setActionHandler(a, h) } catch { /* desteklenmiyor */ } }
    set('play', () => { audio.play().catch(() => {}) })
    set('pause', () => audio.pause())
    set('previoustrack', index > 0 ? prev : null)
    set('nexttrack', index < queue.length - 1 ? next : null)
    set('seekto', (d) => { if (d.seekTime !== undefined) seek(d.seekTime) })
    set('seekbackward', (d) => seek(Math.max(0, audio.currentTime - (d.seekOffset || 10))))
    set('seekforward', (d) => seek(Math.min(audio.duration || 0, audio.currentTime + (d.seekOffset || 10))))
  }, [current, index, queue.length, audio, prev, next, seek])
  useEffect(() => {
    if ('mediaSession' in navigator) navigator.mediaSession.playbackState = current ? (playing ? 'playing' : 'paused') : 'none'
  }, [playing, current])

  return useMemo(() => ({ queue, index, current, playing, time, duration, play: load, toggle, pause, next, prev, seek, jump, stop }),
    [queue, index, current, playing, time, duration, load, toggle, pause, next, prev, seek, jump, stop])
}

export function MiniPlayer({ ctl }: { ctl: AudioCtl }) {
  const [queueOpen, setQueueOpen] = useState(false)
  const it = ctl.current
  if (!it) return null
  const d = ctl.duration || it.duration || 0
  const pct = d ? Math.min(100, (ctl.time / d) * 100) : 0
  return (
    <div className="sticky bottom-0 z-20 -mx-4 -mb-4 mt-auto border-t bg-background/95 pb-[env(safe-area-inset-bottom)] backdrop-blur md:-mb-6 md:rounded-b-xl lg:-mx-6" role="region" aria-label="Ses çalar">
      <div className="relative h-1 bg-muted">
        <div className="h-full bg-primary" style={{ width: `${pct}%` }} />
        <input type="range" min={0} max={d || 0} step={0.5} value={Math.min(ctl.time, d || 0)} onChange={(e) => ctl.seek(Number(e.target.value))}
          aria-label="Konum" className="absolute inset-x-0 -top-2 h-5 w-full cursor-pointer opacity-0" />
      </div>
      <div className="flex items-center gap-2 px-3 py-2 lg:px-5">
        <Art item={it} className="size-10 rounded-md" />
        {/* Başlığa dokununca çalma sırası açılır (telefonda ayrı düğme yer kaplamasın) */}
        <button type="button" onClick={() => setQueueOpen(true)} className="min-w-0 flex-1 text-left leading-tight cursor-pointer" title="Çalma sırasını göster">
          <span className="block truncate text-sm font-medium">{stripExt(it.name)}</span>
          <span className="block truncate text-xs tabular-nums text-muted-foreground">{clock(ctl.time)} / {clock(d)}{ctl.queue.length > 1 ? ` · ${ctl.index + 1}/${ctl.queue.length}` : ''}</span>
        </button>
        <RoundBtn label="Önceki" onClick={ctl.prev} className="hidden min-[400px]:grid"><SkipBack size={18} /></RoundBtn>
        <RoundBtn label={ctl.playing ? 'Duraklat' : 'Oynat'} onClick={ctl.toggle} primary>
          {ctl.playing ? <Pause size={18} fill="currentColor" /> : <Play size={18} fill="currentColor" className="translate-x-px" />}
        </RoundBtn>
        <RoundBtn label="Sonraki" onClick={ctl.next} disabled={ctl.index >= ctl.queue.length - 1}><SkipForward size={18} /></RoundBtn>
        <RoundBtn label="Sıra" onClick={() => setQueueOpen(true)} className="hidden sm:grid"><ListMusic size={18} /></RoundBtn>
        <RoundBtn label="Çaları kapat" onClick={ctl.stop}><X size={18} /></RoundBtn>
      </div>
      <Sheet open={queueOpen} onClose={() => setQueueOpen(false)} label="Çalma sırası">
        <div className="p-4 pt-3">
          <h2 className="mb-2 pr-8 text-base font-semibold">Çalma sırası</h2>
          <ul className="divide-y">
            {ctl.queue.map((q, i) => (
              <li key={`${q.id}-${i}`}>
                <button type="button" onClick={() => { ctl.jump(i); setQueueOpen(false) }}
                  className={cn('flex w-full items-center gap-3 py-2 text-left cursor-pointer hover:bg-accent/50', i === ctl.index && 'font-semibold')}>
                  <span className="w-5 text-right text-xs tabular-nums text-muted-foreground">{i === ctl.index ? <Play size={12} fill="currentColor" className="ml-auto" /> : i + 1}</span>
                  <span className="min-w-0 flex-1 truncate text-sm">{stripExt(q.name)}</span>
                  <span className="text-xs tabular-nums text-muted-foreground">{q.duration ? clock(q.duration) : ''}</span>
                </button>
              </li>
            ))}
          </ul>
        </div>
      </Sheet>
    </div>
  )
}

function RoundBtn({ label, onClick, children, primary, disabled, className }: {
  label: string; onClick: () => void; children: React.ReactNode; primary?: boolean; disabled?: boolean; className?: string
}) {
  return (
    <button type="button" onClick={onClick} aria-label={label} title={label} disabled={disabled}
      className={cn('grid size-9 shrink-0 place-items-center rounded-full cursor-pointer disabled:opacity-40',
        primary ? 'bg-primary text-primary-foreground hover:bg-primary/90' : 'hover:bg-accent', className)}>
      {children}
    </button>
  )
}

export function Art({ item, className }: { item: MediaItem; className?: string }) {
  const [broken, setBroken] = useState(false)
  useEffect(() => setBroken(false), [item.id])
  return (
    <span className={cn('grid shrink-0 place-items-center overflow-hidden bg-muted text-muted-foreground', className)}>
      {item.hasThumb && !broken ? <img src={thumbUrl(item.id)} alt="" loading="lazy" onError={() => setBroken(true)} className="size-full object-cover" /> : <Music size={18} />}
    </span>
  )
}
