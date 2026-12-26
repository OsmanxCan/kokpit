// Telefonun paylaş menüsünden gelen içerik (1.2). Service worker dosyaları önbelleğe
// koyup buraya yönlendirir; kullanıcı Dosyalarım'a yükler veya bir sohbete gönderir.
import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { FileUp, MessagesSquare, Paperclip, Share2 } from 'lucide-react'
import { can, useMe } from '../lib/me'
import { enqueueUploads } from '../lib/upload'
import { sendMessage, useChats } from '../lib/chat'
import { useChatEnabled } from '../components/chat/ChatRuntime'
import { bytes } from '../lib/format'
import { Button, cn, toast } from '../components/ui'

interface Shared { title: string; text: string; url: string; files: File[] }

async function readShared(): Promise<Shared | null> {
  if (!('caches' in window)) return null
  const cache = await caches.open('kokpit-paylasim')
  const metaRes = await cache.match('/paylasim/meta')
  if (!metaRes) return null
  const meta = await metaRes.json() as { title: string; text: string; url: string; files: { name: string; type: string }[] }
  const files: File[] = []
  for (let i = 0; i < meta.files.length; i++) {
    const r = await cache.match('/paylasim/' + i)
    if (r) files.push(new File([await r.blob()], meta.files[i].name, { type: meta.files[i].type }))
  }
  return { title: meta.title, text: meta.text, url: meta.url, files }
}

async function clearShared() {
  if (!('caches' in window)) return
  await caches.delete('kokpit-paylasim')
}

export function Share() {
  const { me } = useMe()
  const nav = useNavigate()
  const chatOn = useChatEnabled()
  const { list } = useChats()
  const [data, setData] = useState<Shared | null | undefined>(undefined)
  const [pickChat, setPickChat] = useState(false)

  useEffect(() => { readShared().then(setData).catch(() => setData(null)) }, [])

  const text = data ? [data.title, data.text, data.url].filter(Boolean).filter((v, i, a) => a.indexOf(v) === i).join('\n') : ''
  const canFiles = can(me, 'files', 'edit') && !!me.workspace?.ready
  const canChat = chatOn && can(me, 'chat', 'edit')

  async function toFiles() {
    if (!data?.files.length) return
    enqueueUploads(data.files, null, { autoRename: true, folderName: 'Dosyalarım' })
    await clearShared()
    toast.ok(`${data.files.length} dosya yükleniyor`)
    nav('/dosyalarim')
  }
  async function toChat(id: number) {
    if (!data) return
    sendMessage(id, text, null, data.files)
    await clearShared()
    nav(`/sohbet?sohbet=${id}`)
  }

  const chats = [...(list ?? [])].filter((c) => !c.hidden).sort((a, b) => b.updatedAt - a.updatedAt)

  return (
    <div className="dark mx-auto mt-12 w-full max-w-lg text-white sm:mt-16">
      <div className="cam cam-koyu rounded-3xl p-5">
        <div className="mb-4 flex items-center gap-2 text-lg font-semibold"><Share2 size={18} /> Kokpit'e paylaş</div>
        {data === undefined ? <p className="text-sm text-white/70">Hazırlanıyor…</p> : !data || (!data.files.length && !text) ? (
          <p className="text-sm text-white/70">Paylaşılan içerik bulunamadı. Telefonunun paylaş menüsünden Kokpit'i seçerek dosya, fotoğraf veya bağlantı gönderebilirsin (uygulamanın ana ekrana eklenmiş olması gerekir).</p>
        ) : (
          <>
            {text && <p className="mb-3 whitespace-pre-wrap break-words rounded-xl bg-white/10 p-3 text-sm">{text}</p>}
            {data.files.length > 0 && (
              <ul className="mb-4 space-y-1.5">
                {data.files.map((f, i) => (
                  <li key={i} className="flex items-center gap-2 rounded-xl bg-white/10 px-3 py-2 text-sm">
                    <Paperclip size={14} className="shrink-0 text-white/60" />
                    <span className="min-w-0 flex-1 truncate">{f.name}</span>
                    <span className="shrink-0 text-xs text-white/55 tabular-nums">{bytes(f.size)}</span>
                  </li>
                ))}
              </ul>
            )}
            {!pickChat ? (
              <div className="flex flex-col gap-2 sm:flex-row">
                {data.files.length > 0 && canFiles && <Button variant="default" className="flex-1" onClick={toFiles}><FileUp size={15} /> Dosyalarım'a yükle</Button>}
                {canChat && <Button variant="outline" className="flex-1" onClick={() => setPickChat(true)}><MessagesSquare size={15} /> Sohbete gönder</Button>}
              </div>
            ) : (
              <div>
                <div className="mb-2 text-sm text-white/70">Hangi sohbete gönderilsin?</div>
                <ul className="max-h-72 space-y-1 overflow-y-auto">
                  {chats.length === 0 && <li className="text-sm text-white/60">Henüz sohbetin yok.</li>}
                  {chats.map((c) => (
                    <li key={c.id}>
                      <button onClick={() => toChat(c.id)} className={cn('flex w-full items-center gap-2 rounded-xl px-3 py-2.5 text-left text-sm hover:bg-white/10 cursor-pointer')}>
                        <MessagesSquare size={15} className="shrink-0 text-white/60" /><span className="truncate">{c.name}</span>
                      </button>
                    </li>
                  ))}
                </ul>
                <button onClick={() => setPickChat(false)} className="mt-2 text-xs text-white/60 hover:text-white cursor-pointer">Geri</button>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  )
}
