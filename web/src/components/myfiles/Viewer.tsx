// Tam ekran önizleme: görseller (kaydırarak / oklarla gezinme), video ve ses oynatıcı.
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { ChevronLeft, ChevronRight, Download, EllipsisVertical, Music, X } from 'lucide-react'
import { bytes } from '../../lib/format'
import { filesUrl, type FileItem } from '../../lib/myfiles'
import { cn } from '../ui'

export function Viewer({ items, index, onIndex, onClose, onDownload, onMore }: {
  items: FileItem[]; index: number; onIndex: (i: number) => void; onClose: () => void
  onDownload: (f: FileItem) => void; onMore: (f: FileItem) => void
}) {
  const f = items[index]
  const touch = useRef<{ x: number; y: number } | null>(null)
  const [loaded, setLoaded] = useState(false)
  const prev = index > 0 ? () => onIndex(index - 1) : undefined
  const next = index < items.length - 1 ? () => onIndex(index + 1) : undefined

  useEffect(() => { setLoaded(false) }, [f?.id])
  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if (document.querySelectorAll('[role="dialog"]').length > 1) return
      if (e.key === 'Escape') onClose()
      if (e.key === 'ArrowLeft' && f?.kind === 'image') prev?.()
      if (e.key === 'ArrowRight' && f?.kind === 'image') next?.()
    }
    window.addEventListener('keydown', k)
    const o = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => { window.removeEventListener('keydown', k); document.body.style.overflow = o }
  })
  if (!f) return null
  const src = filesUrl.content(f.id)

  return createPortal(
    <div role="dialog" aria-modal aria-label={f.name} className="fixed inset-0 z-50 flex flex-col bg-black text-white">
      <div className="flex shrink-0 items-center gap-1 px-2 pt-[env(safe-area-inset-top)]">
        <button onClick={onClose} className="grid size-11 place-items-center rounded-full hover:bg-white/10 cursor-pointer" aria-label="Kapat"><X size={20} /></button>
        <div className="min-w-0 flex-1 px-1">
          <div className="truncate text-sm font-medium">{f.name}</div>
          <div className="truncate text-xs text-white/60">{bytes(f.size)}{f.width && f.height ? ` · ${f.width}×${f.height}` : ''}{items.length > 1 ? ` · ${index + 1}/${items.length}` : ''}</div>
        </div>
        <button onClick={() => onDownload(f)} className="grid size-11 place-items-center rounded-full hover:bg-white/10 cursor-pointer" aria-label="İndir"><Download size={19} /></button>
        <button onClick={() => onMore(f)} className="grid size-11 place-items-center rounded-full hover:bg-white/10 cursor-pointer" aria-label="Diğer işlemler"><EllipsisVertical size={19} /></button>
      </div>
      <div className="relative flex min-h-0 flex-1 items-center justify-center p-2 select-none"
        onTouchStart={(e) => { touch.current = { x: e.touches[0].clientX, y: e.touches[0].clientY } }}
        onTouchEnd={(e) => {
          const s = touch.current
          touch.current = null
          if (!s || f.kind !== 'image') return
          const dx = e.changedTouches[0].clientX - s.x, dy = e.changedTouches[0].clientY - s.y
          if (Math.abs(dx) > 50 && Math.abs(dx) > Math.abs(dy) * 1.5) (dx < 0 ? next : prev)?.()
          else if (dy > 90 && Math.abs(dy) > Math.abs(dx) * 1.5) onClose()
        }}>
        {f.kind === 'image' && (
          <>
            {!loaded && f.hasThumb && <img src={filesUrl.thumb(f.id, f.version)} alt="" className="absolute max-h-full max-w-full object-contain opacity-60 blur-sm" />}
            <img key={f.id} src={src} alt={f.name} onLoad={() => setLoaded(true)} draggable={false}
              className={cn('relative max-h-full max-w-full object-contain transition-opacity', loaded ? 'opacity-100' : 'opacity-0')} />
          </>
        )}
        {f.kind === 'video' && (
          <video key={f.id} src={src} controls autoPlay playsInline preload="metadata" poster={f.hasThumb ? filesUrl.thumb(f.id, f.version) : undefined}
            className="max-h-full max-w-full bg-black" />
        )}
        {f.kind === 'audio' && (
          <div className="flex w-full max-w-md flex-col items-center gap-6 px-4">
            <div className="grid size-40 place-items-center overflow-hidden rounded-2xl bg-white/10">
              {f.hasThumb ? <img src={filesUrl.thumb(f.id, f.version)} alt="" className="size-full object-cover" /> : <Music size={56} className="text-white/60" />}
            </div>
            <audio key={f.id} src={src} controls autoPlay preload="metadata" className="w-full" />
          </div>
        )}
        {prev && f.kind === 'image' && (
          <button onClick={prev} className="absolute left-2 top-1/2 hidden size-11 -translate-y-1/2 place-items-center rounded-full bg-black/40 hover:bg-black/60 sm:grid cursor-pointer" aria-label="Önceki"><ChevronLeft size={22} /></button>
        )}
        {next && f.kind === 'image' && (
          <button onClick={next} className="absolute right-2 top-1/2 hidden size-11 -translate-y-1/2 place-items-center rounded-full bg-black/40 hover:bg-black/60 sm:grid cursor-pointer" aria-label="Sonraki"><ChevronRight size={22} /></button>
        )}
      </div>
    </div>,
    document.body,
  )
}
