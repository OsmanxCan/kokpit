// Mesaj yazma alanı: kendiliğinden uzayan metin kutusu, @bahsetme önerileri, yanıtlama ve
// düzenleme kipleri, dosya ekleme. Masaüstünde Enter gönderir (Shift+Enter yeni satır),
// telefonda Enter yeni satırdır ve gönder düğmesi kullanılır.
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { FileText, Paperclip, Pencil, Reply, SendHorizontal, WifiOff, X } from 'lucide-react'
import { bytes } from '../../lib/format'
import {
  MAX_BODY, MAX_FILE, applyLocalEdit, chatApi, errText, plainPreview, sendMessage, sendTyping, type Chat, type ChatMember, type Message,
} from '../../lib/chat'
import { Avatar } from '../people'
import { cn, toast } from '../ui'

const drafts = new Map<number, string>()
const finePointer = () => window.matchMedia('(hover: hover) and (pointer: fine)').matches

export function Composer({ chat, me, canSend, offline, reply, editing, onCancel, onEditLast, onSent }: {
  chat: Chat; me: string; canSend: boolean; offline: boolean
  reply: Message | null; editing: Message | null
  onCancel: () => void; onEditLast: () => void; onSent: () => void
}) {
  const [text, setText] = useState(() => drafts.get(chat.id) ?? '')
  const [files, setFiles] = useState<File[]>([])
  const [mention, setMention] = useState<{ start: number; q: string } | null>(null)
  const [mi, setMi] = useState(0)
  const [saving, setSaving] = useState(false)
  const ta = useRef<HTMLTextAreaElement>(null)
  const pick = useRef<HTMLInputElement>(null)

  // Sohbet değişince taslak saklanır, yenisinin taslağı gelir
  const prevChat = useRef(chat.id)
  useEffect(() => {
    if (prevChat.current !== chat.id) {
      setText(drafts.get(chat.id) ?? '')
      setFiles([])
      setMention(null)
      prevChat.current = chat.id
    }
  }, [chat.id])
  useEffect(() => { if (!editing) drafts.set(chat.id, text) }, [text, chat.id, editing])

  // Düzenleme kipine girince mevcut metin yüklenir; çıkınca taslak geri gelir
  useEffect(() => {
    if (editing) { setText(editing.body); setFiles([]) } else setText(drafts.get(chat.id) ?? '')
    if (editing || reply) window.setTimeout(() => focusEnd(), 0)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [editing?.id, reply?.id])

  useLayoutEffect(() => {
    const el = ta.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, 168)}px`
  }, [text])

  const focusEnd = () => {
    const el = ta.current
    if (!el) return
    el.focus()
    el.setSelectionRange(el.value.length, el.value.length)
  }

  const candidates = useMemo(() => {
    if (!mention) return []
    const q = mention.q.toLocaleLowerCase('tr-TR')
    return chat.members.filter((m) => m.username !== me && (m.username.toLowerCase().startsWith(q) ||
      m.displayName.toLocaleLowerCase('tr-TR').split(/\s+/).some((w) => w.startsWith(q)))).slice(0, 6)
  }, [mention, chat.members, me])

  function detectMention(value: string, caret: number) {
    const before = value.slice(0, caret)
    const m = /(^|\s)@([\p{L}\p{N}_.-]{0,32})$/u.exec(before)
    if (m) { setMention({ start: caret - m[2].length - 1, q: m[2] }); setMi(0) } else setMention(null)
  }

  function insertMention(m: ChatMember) {
    if (!mention) return
    const el = ta.current
    const caret = el?.selectionStart ?? text.length
    const next = `${text.slice(0, mention.start)}@${m.username} ${text.slice(caret)}`
    setText(next)
    setMention(null)
    const pos = mention.start + m.username.length + 2
    window.setTimeout(() => { el?.focus(); el?.setSelectionRange(pos, pos) }, 0)
  }

  function addFiles(list: File[]) {
    const ok: File[] = []
    for (const f of list) {
      if (f.size > MAX_FILE) toast.err(`${f.name}: dosya 20 MB sınırını aşıyor`)
      else ok.push(f)
    }
    if (ok.length) setFiles((x) => [...x, ...ok].slice(0, 10))
  }

  const tooLong = text.length > MAX_BODY
  const blocked = !canSend || offline || saving
  const empty = !text.trim() && files.length === 0

  async function submit() {
    if (blocked || empty || tooLong) return
    const body = text.trim()
    if (editing) {
      if (!body) { toast.err('Mesaj boş olamaz. Silmek için mesajın menüsünden Sil’i kullan.'); return }
      if (body === editing.body.trim()) { onCancel(); return }
      setSaving(true)
      try {
        applyLocalEdit(await chatApi.edit(chat.id, editing.id, body))
        onCancel()
      } catch (e) { toast.err(errText(e)) } finally { setSaving(false) }
      return
    }
    sendMessage(chat.id, body, reply, files)
    setText('')
    drafts.delete(chat.id)
    setFiles([])
    setMention(null)
    onSent()
    // Telefonda klavye kapanmasın diye odak metin kutusunda kalır
    ta.current?.focus()
  }

  function onKey(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (mention && candidates.length) {
      if (e.key === 'ArrowDown') { e.preventDefault(); setMi((i) => (i + 1) % candidates.length); return }
      if (e.key === 'ArrowUp') { e.preventDefault(); setMi((i) => (i - 1 + candidates.length) % candidates.length); return }
      if (e.key === 'Enter' || e.key === 'Tab') { e.preventDefault(); insertMention(candidates[mi]); return }
      if (e.key === 'Escape') { e.preventDefault(); setMention(null); return }
    }
    if (e.key === 'Escape' && (reply || editing)) { e.preventDefault(); onCancel(); return }
    if (e.key === 'ArrowUp' && !text && !editing && finePointer()) { e.preventDefault(); onEditLast(); return }
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && finePointer()) { e.preventDefault(); submit() }
  }

  if (!canSend) {
    return (
      <div className="shrink-0 border-t bg-muted/30 px-4 py-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] text-center text-[13px] text-muted-foreground">
        Bu sohbeti sadece okuyabilirsin. Mesaj göndermek için rolüne Sohbet düzenleme izni verilmeli.
      </div>
    )
  }

  return (
    <div className="relative shrink-0 border-t bg-background px-2 pb-[max(0.5rem,env(safe-area-inset-bottom))] pt-2 sm:px-3">
      {mention && candidates.length > 0 && (
        <ul role="listbox" aria-label="Bahsedilecek kişi" className="absolute inset-x-2 bottom-full z-20 mb-1 max-h-64 overflow-y-auto rounded-lg border bg-popover p-1 shadow-lg sm:inset-x-3 sm:max-w-sm">
          {candidates.map((m, i) => (
            <li key={m.username} role="option" aria-selected={i === mi}>
              <button type="button" onMouseDown={(e) => { e.preventDefault(); insertMention(m) }} onMouseEnter={() => setMi(i)}
                className={cn('flex w-full items-center gap-2.5 rounded-md px-2 py-1.5 text-left cursor-pointer', i === mi && 'bg-accent')}>
                <Avatar username={m.username} name={m.displayName} has={m.avatar} size={26} />
                <span className="min-w-0 flex-1 truncate text-sm">{m.displayName || m.username}</span>
                <span className="text-xs text-muted-foreground">@{m.username}</span>
              </button>
            </li>
          ))}
        </ul>
      )}

      {(reply || editing) && (
        <div className="mb-2 flex items-center gap-2 rounded-lg border-l-2 border-brand bg-muted/60 py-1.5 pl-3 pr-1">
          {editing ? <Pencil size={14} className="shrink-0 text-muted-foreground" /> : <Reply size={14} className="shrink-0 text-muted-foreground" />}
          <span className="flex min-w-0 flex-1 flex-col leading-tight">
            <span className="text-xs font-medium">{editing ? 'Mesajı düzenliyorsun' : `Yanıtlanıyor: ${reply!.author === me ? 'kendi mesajın' : reply!.authorName || reply!.author}`}</span>
            <span className="truncate text-xs text-muted-foreground">{plainPreview((editing ?? reply)!.body, 140) || '📎 dosya'}</span>
          </span>
          <button onClick={onCancel} aria-label={editing ? 'Düzenlemeyi bırak' : 'Yanıtı bırak'} className="rounded-md p-1.5 text-muted-foreground hover:bg-accent cursor-pointer"><X size={15} /></button>
        </div>
      )}

      {files.length > 0 && (
        <ul className="mb-2 flex gap-2 overflow-x-auto pb-1">
          {files.map((f, i) => <FileChip key={`${f.name}-${i}`} f={f} onRemove={() => setFiles((x) => x.filter((_, j) => j !== i))} />)}
        </ul>
      )}

      {offline && (
        <p className="mb-1.5 flex items-center gap-1.5 px-1 text-xs text-muted-foreground"><WifiOff size={12} /> Bağlantı yok. Yazdıkların kaybolmaz, bağlantı gelince gönderebilirsin.</p>
      )}

      <div className="flex items-end gap-1.5">
        {!editing && (
          <>
            <button type="button" onClick={() => pick.current?.click()} aria-label="Dosya veya resim ekle" disabled={saving}
              className="grid size-10 shrink-0 place-items-center rounded-full text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
              <Paperclip size={19} />
            </button>
            <input ref={pick} type="file" multiple hidden onChange={(e) => { addFiles(Array.from(e.target.files ?? [])); e.target.value = '' }} />
          </>
        )}
        <div className="relative min-w-0 flex-1">
          <textarea
            ref={ta}
            value={text}
            rows={1}
            onChange={(e) => {
              setText(e.target.value)
              detectMention(e.target.value, e.target.selectionStart)
              if (e.target.value.trim() && !editing) sendTyping(chat.id)
            }}
            onKeyDown={onKey}
            onClick={(e) => detectMention(e.currentTarget.value, e.currentTarget.selectionStart)}
            onBlur={() => window.setTimeout(() => setMention(null), 150)}
            onPaste={(e) => {
              const fl = Array.from(e.clipboardData.files ?? [])
              if (fl.length && !editing) { e.preventDefault(); addFiles(fl) }
            }}
            placeholder={editing ? 'Mesajı düzenle' : 'Mesaj yaz'}
            aria-label="Mesaj"
            enterKeyHint={finePointer() ? 'send' : 'enter'}
            className={cn('block max-h-[168px] min-h-10 w-full resize-none rounded-[1.25rem] border border-input bg-muted/40 px-4 py-2 text-base leading-6 outline-none',
              'placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/30 sm:text-sm sm:leading-6 dark:bg-input/30',
              tooLong && 'border-destructive')}
          />
        </div>
        <button type="button" onClick={submit} disabled={blocked || empty || tooLong}
          aria-label={editing ? 'Değişikliği kaydet' : 'Gönder'} title={offline ? 'Bağlantı yok' : undefined}
          className="grid size-10 shrink-0 place-items-center rounded-full bg-primary text-primary-foreground shadow-xs transition-opacity hover:bg-primary/90 disabled:opacity-40 cursor-pointer disabled:cursor-default">
          {editing ? <Pencil size={17} /> : <SendHorizontal size={18} />}
        </button>
      </div>
      {(tooLong || text.length > MAX_BODY - 300) && (
        <p className={cn('mt-1 px-2 text-right text-xs tabular-nums', tooLong ? 'text-destructive' : 'text-muted-foreground')}>{text.length} / {MAX_BODY}</p>
      )}
    </div>
  )
}

function FileChip({ f, onRemove }: { f: File; onRemove: () => void }) {
  const img = f.type.startsWith('image/')
  const [url, setUrl] = useState('')
  useEffect(() => {
    if (!img) return
    const u = URL.createObjectURL(f)
    setUrl(u)
    return () => URL.revokeObjectURL(u)
  }, [f, img])
  return (
    <li className="relative flex h-14 max-w-56 shrink-0 items-center gap-2 rounded-lg border bg-muted/40 pl-1 pr-7">
      {img && url ? <img src={url} alt="" className="size-12 rounded-md object-cover" />
        : <span className="grid size-12 place-items-center rounded-md bg-muted text-muted-foreground"><FileText size={18} /></span>}
      <span className="flex min-w-0 flex-col leading-tight">
        <span className="truncate text-xs font-medium">{f.name}</span>
        <span className="text-[11px] text-muted-foreground">{bytes(f.size)}</span>
      </span>
      <button onClick={onRemove} aria-label={`${f.name} kaldır`} className="absolute right-1 top-1 rounded-full p-1 text-muted-foreground hover:bg-accent cursor-pointer"><X size={13} /></button>
    </li>
  )
}
