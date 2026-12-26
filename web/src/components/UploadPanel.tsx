// Yüzen yükleme paneli: her sayfada sağ altta, kuyruktaki dosyaların ilerlemesi, iptal ve tekrar deneme.
import { useEffect, useRef, useState } from 'react'
import { AlertCircle, CheckCircle2, ChevronDown, ChevronUp, LoaderCircle, PauseCircle, RotateCw, Upload, X } from 'lucide-react'
import { useUploads, type UploadEntry } from '../lib/upload'
import { bytes } from '../lib/format'
import { cn, toast } from './ui'

export function UploadPanel() {
  const { list, cancel, retry, resume, cancelAll, clear } = useUploads()
  const [min, setMin] = useState(false)
  const active = list.filter((e) => e.status === 'queued' || e.status === 'uploading')
  const failed = list.filter((e) => e.status === 'error' || e.status === 'conflict')
  const paused = list.filter((e) => e.status === 'paused')

  // Hepsi başarıyla bittiyse panel birkaç saniye sonra kendiliğinden kapanır
  const allDone = list.length > 0 && list.every((e) => e.status === 'done' || e.status === 'canceled')
  useEffect(() => {
    if (!allDone) return
    const t = window.setTimeout(() => clear(true), 6000)
    return () => window.clearTimeout(t)
  }, [allDone, clear])

  if (!list.length) return null
  const total = active.reduce((s, e) => s + e.size, 0)
  const sent = active.reduce((s, e) => s + e.sent, 0)
  const pct = total ? Math.floor((sent / total) * 100) : 0
  const title = active.length
    ? `${active.length} dosya yükleniyor · %${pct}`
    : paused.length ? `${paused.length} yükleme yarım kaldı` : failed.length ? `${failed.length} dosya yüklenemedi` : `${list.filter((e) => e.status === 'done').length} dosya yüklendi`

  return (
    <div role="region" aria-label="Yüklemeler"
      className="fixed inset-x-2 bottom-2 z-40 overflow-hidden rounded-xl border bg-popover text-foreground shadow-lg sm:inset-x-auto sm:bottom-4 sm:right-4 sm:w-96 pb-[env(safe-area-inset-bottom)]">
      <div className="flex items-center gap-2 px-3 py-2.5">
        {active.length ? <LoaderCircle size={16} className="shrink-0 animate-spin text-brand" />
          : paused.length ? <PauseCircle size={16} className="shrink-0 text-amber-500" />
          : failed.length ? <AlertCircle size={16} className="shrink-0 text-destructive" />
            : <CheckCircle2 size={16} className="shrink-0 text-success" />}
        <span className="min-w-0 flex-1 truncate text-sm font-medium" aria-live="polite">{title}</span>
        <button onClick={() => setMin((m) => !m)} className="grid size-8 place-items-center rounded-md text-muted-foreground hover:bg-accent cursor-pointer"
          aria-label={min ? 'Listeyi göster' : 'Listeyi gizle'} aria-expanded={!min}>
          {min ? <ChevronUp size={16} /> : <ChevronDown size={16} />}
        </button>
        <button onClick={() => { if (active.length) { if (window.confirm('Süren yüklemeler iptal edilsin mi?')) { cancelAll(); clear(true) } } else clear(true) }}
          className="grid size-8 place-items-center rounded-md text-muted-foreground hover:bg-accent cursor-pointer" aria-label={active.length ? 'Tümünü iptal et' : 'Kapat'}>
          <X size={16} />
        </button>
      </div>
      {active.length > 0 && <div className="h-0.5 bg-muted"><div className="h-full bg-brand transition-[width]" style={{ width: `${pct}%` }} /></div>}
      {!min && (
        <ul className="max-h-[40dvh] divide-y overflow-y-auto border-t sm:max-h-72">
          {list.map((e) => <Row key={e.id} e={e} onCancel={() => cancel(e.id)} onRetry={(autoRename) => retry(e.id, { autoRename })}
            onResume={(f) => { const err = resume(e.id, f); if (err) toast.err(err) }} />)}
        </ul>
      )}
    </div>
  )
}

function Row({ e, onCancel, onRetry, onResume }: { e: UploadEntry; onCancel: () => void; onRetry: (autoRename?: boolean) => void; onResume: (f: File) => void }) {
  const pick = useRef<HTMLInputElement>(null)
  const p = e.size ? Math.floor((e.sent / e.size) * 100) : e.status === 'done' ? 100 : 0
  const speed = e.status === 'uploading' && e.startedAt ? e.sent / Math.max(1, (Date.now() - e.startedAt) / 1000) : 0
  const sub = {
    queued: 'Sırada',
    uploading: `${bytes(e.sent)} / ${bytes(e.size)}${speed > 0 ? ` · ${bytes(speed)}/sn` : ''}`,
    done: `${bytes(e.size)}${e.folderName ? ` · ${e.folderName}` : ''}`,
    error: e.error ?? 'Yüklenemedi',
    conflict: e.error ?? 'Bu adda bir öğe zaten var',
    canceled: 'İptal edildi',
    paused: 'Sayfa yenilendi. Devam etmek için aynı dosyayı tekrar seç.',
  }[e.status]
  return (
    <li className="px-3 py-2">
      <div className="flex items-center gap-2">
        <Upload size={14} className={cn('shrink-0', e.status === 'done' ? 'text-success' : 'text-muted-foreground')} />
        <div className="min-w-0 flex-1">
          <div className="truncate text-[13px]">{e.name}</div>
          <div className={cn('text-xs tabular-nums', e.status === 'error' || e.status === 'conflict' ? 'text-destructive' : 'truncate text-muted-foreground')} title={sub}>{sub}</div>
        </div>
        {(e.status === 'uploading' || e.status === 'queued') && (
          <button onClick={onCancel} className="grid size-8 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-accent cursor-pointer" aria-label={`${e.name} yüklemesini iptal et`}><X size={15} /></button>
        )}
        {(e.status === 'error' || e.status === 'canceled') && (
          <button onClick={() => onRetry()} className="grid size-8 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-accent cursor-pointer" aria-label={`${e.name} tekrar dene`}><RotateCw size={15} /></button>
        )}
        {e.status === 'done' && <CheckCircle2 size={15} className="shrink-0 text-success" aria-label="Yüklendi" />}
      </div>
      {e.status === 'paused' && (
        <div className="mt-1.5 flex flex-wrap gap-2 pl-6">
          <button onClick={() => pick.current?.click()} className="h-8 rounded-md border px-2.5 text-xs font-medium hover:bg-accent cursor-pointer">Dosyayı seç ve devam et</button>
          <button onClick={onCancel} className="h-8 rounded-md px-2.5 text-xs text-muted-foreground hover:bg-accent cursor-pointer">Vazgeç</button>
          <input ref={pick} type="file" hidden onChange={(ev) => { const f = ev.target.files?.[0]; ev.target.value = ''; if (f) onResume(f) }} />
        </div>
      )}
      {e.status === 'conflict' && (
        <div className="mt-1.5 flex flex-wrap gap-2 pl-6">
          <button onClick={() => onRetry(true)} className="h-8 rounded-md border px-2.5 text-xs font-medium hover:bg-accent cursor-pointer">Otomatik yeniden adlandır</button>
        </div>
      )}
      {e.status === 'uploading' && <div className="mt-1.5 ml-6 h-1 overflow-hidden rounded-full bg-muted"><div className="h-full bg-brand transition-[width]" style={{ width: `${p}%` }} /></div>}
    </li>
  )
}
