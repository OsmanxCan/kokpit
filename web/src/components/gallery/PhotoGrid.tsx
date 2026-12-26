// Fotoğraf ızgarası: aylara göre gruplu kare küçük resimler, video rozeti, seçim modu.
import { memo, useMemo, useState } from 'react'
import { createPortal } from 'react-dom'
import { Check, ImageOff, Play, Users, X } from 'lucide-react'
import { clock, groupByMonth, thumbUrl, type GalleryItem } from '../../lib/gallery'
import { cn } from '../ui'
import { useLongPress } from './states'

export function PhotoGrid({ items, grouped = true, selecting, selected, onOpen, onToggle, me, selectable = true }: {
  items: GalleryItem[]
  grouped?: boolean
  selecting: boolean
  selected: Set<number>
  onOpen: (index: number) => void
  onToggle: (id: number) => void
  me: string
  selectable?: boolean
}) {
  const groups = useMemo(() => grouped ? groupByMonth(items) : [{ key: 0, label: '', items }], [items, grouped])
  let offset = 0
  return (
    <div className="space-y-5">
      {groups.map((g) => {
        const start = offset
        offset += g.items.length
        const ids = g.items.map((i) => i.id)
        const allSel = selecting && ids.every((id) => selected.has(id))
        return (
          <section key={g.key} className="[content-visibility:auto] [contain-intrinsic-size:auto_600px]">
            {g.label && (
              <div className="mb-2 flex items-center justify-between gap-2 px-0.5">
                <h2 className="text-sm font-semibold">{g.label}</h2>
                {selecting && (
                  <button type="button" className="text-xs font-medium text-muted-foreground hover:text-foreground cursor-pointer"
                    onClick={() => ids.forEach((id) => { if (allSel ? selected.has(id) : !selected.has(id)) onToggle(id) })}>
                    {allSel ? 'Seçimi kaldır' : 'Hepsini seç'}
                  </button>
                )}
              </div>
            )}
            <div className="grid grid-cols-3 gap-0.5 sm:grid-cols-4 sm:gap-1 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-8">
              {g.items.map((it, i) => (
                <Tile key={it.id} item={it} selecting={selecting} selected={selected.has(it.id)} mine={it.owner === me}
                  index={start + i} onOpen={onOpen} onToggle={onToggle} selectable={selectable} />
              ))}
            </div>
          </section>
        )
      })}
    </div>
  )
}

const Tile = memo(function Tile({ item, index, selecting, selected, mine, onOpen: open, onToggle: toggle, selectable }: {
  item: GalleryItem; index: number; selectable: boolean; selecting: boolean; selected: boolean; mine: boolean; onOpen: (i: number) => void; onToggle: (id: number) => void
}) {
  const onOpen = () => open(index)
  const onToggle = () => toggle(item.id)
  const [broken, setBroken] = useState(false)
  const lp = useLongPress(() => { if (!selecting && selectable) onToggle() })
  const label = `${item.kind === 'video' ? 'Video' : 'Fotoğraf'}${item.name ? `: ${item.name}` : ''}`
  return (
    <div className="group relative aspect-square overflow-hidden bg-muted sm:rounded-sm">
      <button type="button" {...lp.handlers} aria-label={label} aria-pressed={selecting ? selected : undefined}
        onClick={() => { if (lp.wasLong()) return; if (selecting) onToggle(); else onOpen() }}
        className="block size-full cursor-pointer select-none [-webkit-touch-callout:none]">
        {item.hasThumb && !broken ? (
          <img src={thumbUrl(item.id)} alt="" loading="lazy" decoding="async" draggable={false} onError={() => setBroken(true)}
            className={cn('size-full object-cover transition-transform duration-150', selected && 'scale-[0.86] rounded-md')} />
        ) : (
          <span className={cn('grid size-full place-items-center text-muted-foreground transition-transform', selected && 'scale-[0.86]')}>
            {item.kind === 'video' ? <Play size={22} /> : <ImageOff size={20} />}
          </span>
        )}
      </button>
      {item.kind === 'video' && (
        <span className="pointer-events-none absolute bottom-1 right-1 inline-flex items-center gap-0.5 rounded bg-black/60 px-1 py-px text-[11px] font-medium text-white">
          <Play size={10} fill="currentColor" />{item.duration ? clock(item.duration) : null}
        </span>
      )}
      {!mine && (
        <span className="pointer-events-none absolute bottom-1 left-1 grid size-5 place-items-center rounded-full bg-black/50 text-white" title={`${item.ownerName || item.owner} paylaştı`}>
          <Users size={11} />
        </span>
      )}
      {/* Seçim dairesi: seçim modunda her zaman, masaüstünde üzerine gelince */}
      {selectable && <button type="button" onClick={onToggle} aria-label={selected ? 'Seçimi kaldır' : 'Öğeyi seç'} tabIndex={selecting ? 0 : -1}
        className={cn('absolute left-1 top-1 grid size-6 place-items-center rounded-full border-2 transition-opacity cursor-pointer',
          selected ? 'border-transparent bg-primary text-primary-foreground opacity-100' : 'border-white/90 bg-black/20 text-transparent',
          selecting ? 'opacity-100' : 'opacity-0 pointer-events-none [@media(hover:hover)]:group-hover:pointer-events-auto [@media(hover:hover)]:group-hover:opacity-100')}>
        <Check size={14} strokeWidth={3} />
      </button>}
    </div>
  )
})

// Seçim çubuğu: telefonda altta sabit, masaüstünde ortada yüzen
export function SelectionBar({ count, onCancel, children }: { count: number; onCancel: () => void; children: React.ReactNode }) {
  return createPortal(
    <div className="alt-gir fixed inset-x-0 bottom-0 z-40 flex justify-center p-2 pb-[max(0.5rem,env(safe-area-inset-bottom))] sm:bottom-4">
      <div className="flex w-full max-w-xl items-center gap-1 rounded-xl border bg-popover p-1.5 shadow-lg">
        <button type="button" onClick={onCancel} aria-label="Seçimi bitir" className="grid size-9 shrink-0 place-items-center rounded-md hover:bg-accent cursor-pointer"><X size={18} /></button>
        <span className="min-w-0 flex-1 truncate px-1 text-sm font-medium">{count ? `${count} seçildi` : 'Seçmek için dokun'}</span>
        {children}
      </div>
    </div>,
    document.body,
  )
}
