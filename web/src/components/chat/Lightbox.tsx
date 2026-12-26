// Sohbetteki resimler için sade tam ekran görüntüleyici (oklar, kaydırma, indirme).
import { useEffect, useRef } from 'react'
import { createPortal } from 'react-dom'
import { ChevronLeft, ChevronRight, Download, X } from 'lucide-react'
import type { ChatAttachment } from '../../lib/chat'

export const attUrl = (a: ChatAttachment) => a.url || `/api/attachments/${a.id}`

export function ChatLightbox({ items, index, onIndex, onClose }: { items: ChatAttachment[]; index: number; onIndex: (i: number) => void; onClose: () => void }) {
  const a = items[index]
  const touch = useRef<{ x: number; y: number } | null>(null)
  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
      else if (e.key === 'ArrowRight' && index < items.length - 1) onIndex(index + 1)
      else if (e.key === 'ArrowLeft' && index > 0) onIndex(index - 1)
    }
    window.addEventListener('keydown', k)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => { window.removeEventListener('keydown', k); document.body.style.overflow = prev }
  }, [index, items.length, onIndex, onClose])
  if (!a) return null
  const btn = 'grid size-10 place-items-center rounded-full bg-white/10 text-white hover:bg-white/20 cursor-pointer'
  return createPortal(
    <div role="dialog" aria-modal aria-label={a.filename} className="fixed inset-0 z-[70] flex flex-col bg-black/95"
      onTouchStart={(e) => { touch.current = { x: e.touches[0].clientX, y: e.touches[0].clientY } }}
      onTouchEnd={(e) => {
        const t = touch.current
        touch.current = null
        if (!t) return
        const dx = e.changedTouches[0].clientX - t.x
        const dy = e.changedTouches[0].clientY - t.y
        if (Math.abs(dy) > 90 && Math.abs(dy) > Math.abs(dx)) onClose()
        else if (dx < -50 && index < items.length - 1) onIndex(index + 1)
        else if (dx > 50 && index > 0) onIndex(index - 1)
      }}>
      <div className="flex shrink-0 items-center gap-2 p-3 pt-[max(0.75rem,env(safe-area-inset-top))] text-white">
        <span className="min-w-0 flex-1 truncate text-sm">{a.filename}{items.length > 1 ? ` · ${index + 1}/${items.length}` : ''}</span>
        <a href={attUrl(a)} download={a.filename} className={btn} aria-label="İndir"><Download size={18} /></a>
        <button onClick={onClose} className={btn} aria-label="Kapat"><X size={18} /></button>
      </div>
      <div className="relative flex min-h-0 flex-1 items-center justify-center p-2" onClick={(e) => { if (e.target === e.currentTarget) onClose() }}>
        <img src={attUrl(a)} alt={a.filename} className="max-h-full max-w-full select-none object-contain" draggable={false} />
        {index > 0 && <button onClick={() => onIndex(index - 1)} className={`${btn} absolute left-3 hidden sm:grid`} aria-label="Önceki"><ChevronLeft size={20} /></button>}
        {index < items.length - 1 && <button onClick={() => onIndex(index + 1)} className={`${btn} absolute right-3 hidden sm:grid`} aria-label="Sonraki"><ChevronRight size={20} /></button>}
      </div>
    </div>,
    document.body,
  )
}
