// Medya listeleri: video kartları, ses satırları, "Kaldığın yerden devam et" şeridi ve öğe menüsü.
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { Download, FolderOpen, ListPlus, MoreVertical, Music, Pause, Play, Users, Video } from 'lucide-react'
import { bytes } from '../../lib/format'
import { clock, downloadUrl, filesLink, thumbUrl } from '../../lib/gallery'
import { stripExt, type MediaItem } from '../../lib/media'
import { Sheet, cn } from '../ui'
import { Art } from './player'

export interface ItemActions {
  me: string
  canOpenFiles: boolean
  onAddToPlaylist?: (it: MediaItem) => void
}

// Öğe işlemleri alttan açılan panelde (telefonda kenara taşan açılır menü yerine)
export function ItemMenu({ item, actions, className }: { item: MediaItem; actions: ItemActions; className?: string }) {
  const [open, setOpen] = useState(false)
  const row = 'flex w-full items-center gap-3 rounded-lg px-3 py-2.5 text-left text-sm hover:bg-accent cursor-pointer [&_svg]:text-muted-foreground'
  return (
    <>
      <button type="button" onClick={(e) => { e.stopPropagation(); setOpen(true) }} aria-label={`${stripExt(item.name)} işlemleri`}
        className={cn('grid size-9 shrink-0 place-items-center rounded-full text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer', className)}>
        <MoreVertical size={17} />
      </button>
      <Sheet open={open} onClose={() => setOpen(false)} label={`${stripExt(item.name)} işlemleri`}>
        <div className="p-3 pt-4">
          <div className="mb-2 flex items-center gap-3 px-2 pr-8">
            <Art item={item} className={item.kind === 'video' ? 'aspect-video w-16 rounded' : 'size-10 rounded-md'} />
            <span className="grid min-w-0">
              <span className="truncate text-sm font-semibold">{stripExt(item.name)}</span>
              <span className="truncate text-xs text-muted-foreground">{[item.duration ? clock(item.duration) : null, bytes(item.size), item.owner !== actions.me ? (item.ownerName || item.owner) : null].filter(Boolean).join(' · ')}</span>
            </span>
          </div>
          {actions.onAddToPlaylist && <button type="button" className={row} onClick={() => { setOpen(false); actions.onAddToPlaylist!(item) }}><ListPlus size={17} /> Çalma listesine ekle</button>}
          <a href={downloadUrl(item.id)} onClick={() => setOpen(false)} className={row}><Download size={17} /> İndir</a>
          {actions.canOpenFiles && <Link to={filesLink(item.id)} onClick={() => setOpen(false)} className={row}><FolderOpen size={17} /> Dosyalarım'da aç</Link>}
        </div>
      </Sheet>
    </>
  )
}

function Poster({ item, className }: { item: MediaItem; className?: string }) {
  const [broken, setBroken] = useState(false)
  return (
    <span className={cn('relative block overflow-hidden bg-muted', className)}>
      {item.hasThumb && !broken
        ? <img src={thumbUrl(item.id)} alt="" loading="lazy" onError={() => setBroken(true)} className="size-full object-cover" />
        : <span className="grid size-full place-items-center text-muted-foreground"><Video size={26} /></span>}
    </span>
  )
}

function ProgressLine({ item }: { item: MediaItem }) {
  const p = item.progress
  const d = p?.duration || item.duration || 0
  if (!p || !d || p.position < 5) return null
  return (
    <span className="block h-1 w-full bg-black/40">
      <span className="block h-full bg-destructive" style={{ width: `${Math.min(100, (p.position / d) * 100)}%` }} />
    </span>
  )
}

export function VideoCard({ item, onPlay, actions }: { item: MediaItem; onPlay: () => void; actions: ItemActions }) {
  const shared = item.owner !== actions.me
  return (
    <div className="group min-w-0">
      <button type="button" onClick={onPlay} className="relative block w-full cursor-pointer" aria-label={`${stripExt(item.name)} oynat`}>
        <Poster item={item} className="aspect-video w-full rounded-lg" />
        <span className="absolute inset-0 grid place-items-center rounded-lg bg-black/0 opacity-0 transition group-hover:bg-black/25 group-hover:opacity-100">
          <span className="grid size-11 place-items-center rounded-full bg-black/60 text-white"><Play size={20} fill="currentColor" className="translate-x-px" /></span>
        </span>
        {item.duration ? <span className="absolute bottom-1.5 right-1.5 rounded bg-black/70 px-1 py-px text-[11px] font-medium tabular-nums text-white">{clock(item.duration)}</span> : null}
        <span className="absolute inset-x-0 bottom-0 overflow-hidden rounded-b-lg"><ProgressLine item={item} /></span>
      </button>
      <div className="mt-1.5 flex items-start gap-1">
        <button type="button" onClick={onPlay} className="min-w-0 flex-1 text-left cursor-pointer">
          <span className="line-clamp-2 text-sm font-medium leading-snug break-words">{stripExt(item.name)}</span>
          <span className="mt-0.5 flex items-center gap-1 truncate text-xs text-muted-foreground">
            {shared && <Users size={11} className="shrink-0" />}
            {shared ? (item.ownerName || item.owner) : bytes(item.size)}
            {item.width && item.height ? ` · ${item.height >= 2160 ? '4K' : item.height >= 1080 ? '1080p' : item.height >= 720 ? '720p' : `${item.height}p`}` : ''}
          </span>
        </button>
        <ItemMenu item={item} actions={actions} className="-mr-2 -mt-1" />
      </div>
    </div>
  )
}

export function AudioRow({ item, active, playing, onPlay, actions, index }: {
  item: MediaItem; active: boolean; playing: boolean; onPlay: () => void; actions: ItemActions; index?: number
}) {
  const shared = item.owner !== actions.me
  return (
    <div className={cn('flex items-center gap-3 rounded-lg px-2 py-1.5 transition-colors hover:bg-accent/60', active && 'bg-accent')}>
      <button type="button" onClick={onPlay} className="flex min-w-0 flex-1 items-center gap-3 text-left cursor-pointer" aria-label={`${stripExt(item.name)} çal`}>
        <span className="relative">
          <Art item={item} className="size-11 rounded-md" />
          {active && (
            <span className="absolute inset-0 grid place-items-center rounded-md bg-black/45 text-white">
              {playing ? <Pause size={16} fill="currentColor" /> : <Play size={16} fill="currentColor" />}
            </span>
          )}
        </span>
        <span className="grid min-w-0 flex-1">
          <span className={cn('truncate text-sm', active ? 'font-semibold' : 'font-medium')}>
            {index !== undefined && <span className="mr-1.5 text-xs tabular-nums text-muted-foreground">{index + 1}.</span>}
            {stripExt(item.name)}
          </span>
          <span className="flex items-center gap-1 truncate text-xs text-muted-foreground">
            {shared && <Users size={11} className="shrink-0" />}
            {[item.duration ? clock(item.duration) : null, shared ? (item.ownerName || item.owner) : null, item.progress && item.progress.position > 5 ? `${clock(item.progress.position)}'da kaldı` : null].filter(Boolean).join(' · ') || bytes(item.size)}
          </span>
        </span>
      </button>
      <ItemMenu item={item} actions={actions} />
    </div>
  )
}

export function ContinueRow({ items, onPlay }: { items: MediaItem[]; onPlay: (it: MediaItem) => void }) {
  if (!items.length) return null
  return (
    <section className="mb-6">
      <h2 className="mb-2 text-sm font-semibold">Kaldığın yerden devam et</h2>
      <div className="-mx-4 flex snap-x gap-3 overflow-x-auto px-4 pb-1 [scrollbar-width:none] lg:-mx-6 lg:px-6">
        {items.map((it) => {
          const d = it.progress?.duration || it.duration || 0
          const left = d && it.progress ? Math.max(0, d - it.progress.position) : 0
          return (
            <button key={it.id} type="button" onClick={() => onPlay(it)} className="w-44 shrink-0 snap-start text-left cursor-pointer sm:w-52">
              <span className="relative block">
                {it.kind === 'video'
                  ? <Poster item={it} className="aspect-video w-full rounded-lg" />
                  : <span className="grid aspect-video w-full place-items-center overflow-hidden rounded-lg bg-muted text-muted-foreground">
                    {it.hasThumb ? <img src={thumbUrl(it.id)} alt="" className="size-full object-cover" /> : <Music size={26} />}
                  </span>}
                <span className="absolute left-1.5 top-1.5 grid size-7 place-items-center rounded-full bg-black/60 text-white"><Play size={13} fill="currentColor" className="translate-x-px" /></span>
                <span className="absolute inset-x-0 bottom-0 overflow-hidden rounded-b-lg"><ProgressLine item={it} /></span>
              </span>
              <span className="mt-1.5 block truncate text-sm font-medium">{stripExt(it.name)}</span>
              <span className="block truncate text-xs text-muted-foreground">{left ? `${clock(left)} kaldı` : ''}</span>
            </button>
          )
        })}
      </div>
    </section>
  )
}
