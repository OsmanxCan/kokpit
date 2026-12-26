// Medya: Dosyalarım'daki videolar ve ses dosyaları. Kaldığın yerden devam, çalma listeleri, alt kısımda mini ses çalar.
// Adres çubuğu: ?oynat=<id> oynatıcıyı, ?liste=<id> çalma listesini, ?sekme=muzik|listeler sekmeyi açar.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { FolderOpen, Music, Play, Search, Video } from 'lucide-react'
import { api } from '../lib/api'
import type { FileItem } from '../lib/myfiles'
import { is503, type Source } from '../lib/gallery'
import { continueList, library, playlistsApi, type MediaItem, type MediaKind } from '../lib/media'
import { can, isAdmin, useMe, usePerm } from '../lib/me'
import { Button, ErrorBox, Input, Loading, Skeleton, Tabs, cn } from '../components/ui'
import { EmptyState, NoAccess, NotReady } from '../components/gallery/states'
import { AudioRow, ContinueRow, VideoCard, type ItemActions } from '../components/media/MediaLists'
import { MiniPlayer, useAudioPlayer } from '../components/media/player'
import { AddToPlaylistDialog, PlaylistsList, PlaylistView } from '../components/media/Playlists'
import { VideoPlayer } from '../components/media/VideoPlayer'

type Tab = 'video' | 'audio' | 'lists'
const tabParam: Record<Tab, string | null> = { video: null, audio: 'muzik', lists: 'listeler' }

const SOURCES: { id: Source; label: string }[] = [
  { id: 'all', label: 'Tümü' },
  { id: 'mine', label: 'Benim' },
  { id: 'shared', label: 'Paylaşılan' },
]

const num = (v: string | null) => (v && /^\d+$/.test(v) ? Number(v) : null)

export default function Media() {
  const { me } = useMe()
  const perm = usePerm('media')
  const canOpenFiles = can(me, 'files', 'view')
  const [params, setParams] = useSearchParams()
  const loc = useLocation()
  const nav = useNavigate()
  const audio = useAudioPlayer()
  const [notReady, setNotReady] = useState(false)
  const markNotReady = useCallback(() => setNotReady(true), [])
  const [addTo, setAddTo] = useState<MediaItem | null>(null)
  const cache = useRef(new Map<number, MediaItem>())
  const remember = useCallback((list: MediaItem[]) => { for (const it of list) cache.current.set(it.id, it) }, [])

  const oynat = num(params.get('oynat'))
  const liste = num(params.get('liste'))
  const sekme = params.get('sekme')
  const tab: Tab = sekme === 'muzik' ? 'audio' : sekme === 'listeler' || liste ? 'lists' : 'video'

  const [plCtx, setPlCtx] = useState<{ id: number; name: string; items: MediaItem[] } | null>(null)

  const go = useCallback((p: Record<string, string | number | null>, replace = false) => {
    const n = new URLSearchParams()
    for (const [k, v] of Object.entries(p)) if (v !== null && v !== undefined) n.set(k, String(v))
    setParams(n, { replace, state: replace ? (window.history.state?.usr ?? undefined) : { fromMedia: true } })
  }, [setParams])

  const setTab = (t: Tab) => go({ sekme: tabParam[t] }, true)
  const back = useCallback(() => {
    if ((loc.state as { fromMedia?: boolean } | null)?.fromMedia) nav(-1)
    else go({ sekme: liste ? 'listeler' : null, liste: oynat ? liste : null }, true)
  }, [loc.state, nav, go, liste, oynat])

  const playAudio = useCallback((list: MediaItem[], it: MediaItem) => {
    const q = list.filter((x) => x.kind === 'audio')
    const i = q.findIndex((x) => x.id === it.id)
    if (audio.current?.id === it.id) { audio.toggle(); return }
    audio.play(q, Math.max(0, i))
  }, [audio])

  const openItem = useCallback((list: MediaItem[], it: MediaItem, playlistId?: number) => {
    remember(list)
    if (it.kind === 'video') go({ oynat: it.id, liste: playlistId ?? null })
    else playAudio(list, it)
  }, [go, playAudio, remember])

  const actions: ItemActions = useMemo(() => ({
    me: me.username, canOpenFiles, onAddToPlaylist: perm.edit ? setAddTo : undefined,
  }), [me.username, canOpenFiles, perm.edit])

  if (!perm.view) return <NoAccess app="Medya" />
  if (notReady || (me.workspace && !me.workspace.ready)) return <NotReady app="Medya" admin={isAdmin(me)} />

  let body
  if (oynat) {
    body = (
      <PlayerRoute id={oynat} liste={liste} cache={cache.current} remember={remember} plCtx={plCtx} setPlCtx={setPlCtx}
        render={(item, playlist) => (
          <VideoPlayer key={item.id} item={item} me={me.username} playlist={playlist} canOpenFiles={canOpenFiles}
            onBack={back} onBeforePlay={audio.pause} onAddToPlaylist={actions.onAddToPlaylist}
            onSelect={(it) => {
              if (it.kind === 'video') go({ oynat: it.id, liste }, true)
              else { playAudio(playlist?.items ?? [it], it); back() }
            }} />
        )}
        onAudio={(item, playlist) => { playAudio(playlist?.items ?? [item], item); go({ sekme: playlist ? 'listeler' : 'muzik', liste: playlist?.id ?? null }, true) }}
        onNotReady={markNotReady} />
    )
  } else if (liste) {
    body = (
      <PlaylistView key={liste} id={liste} canEdit={perm.edit} me={me.username} currentAudio={audio.current?.id ?? null}
        onBack={() => go({ sekme: 'listeler' }, true)} onNotReady={markNotReady}
        onLoaded={(p, items) => { remember(items); setPlCtx({ id: p.id, name: p.name, items }) }}
        onPlay={(items, i, p) => openItem(items, items[i], p.id)} />
    )
  } else {
    body = (
      <>
        <div className="mb-4">
          <Tabs value={tab} onChange={setTab} items={[
            { id: 'video', label: <><Video size={15} /> Videolar</> },
            { id: 'audio', label: <><Music size={15} /> <span className="sm:hidden">Ses</span><span className="hidden sm:inline">Müzik ve ses</span></> },
            { id: 'lists', label: <><Play size={15} /> <span className="sm:hidden">Listeler</span><span className="hidden sm:inline">Çalma listeleri</span></> },
          ]} />
        </div>
        {tab === 'lists'
          ? <PlaylistsList canEdit={perm.edit} onOpen={(id) => go({ liste: id })} onNotReady={markNotReady} />
          : <Library key={tab} kind={tab} actions={actions} audioId={audio.current?.id ?? null} audioPlaying={audio.playing}
            onOpen={openItem} remember={remember} onNotReady={markNotReady} canOpenFiles={canOpenFiles} />}
      </>
    )
  }

  return (
    <div className="flex flex-1 flex-col">
      <div className={cn('mx-auto w-full max-w-[1600px] flex-1', audio.current && 'pb-6')}>{body}</div>
      <MiniPlayer ctl={audio} />
      <AddToPlaylistDialog item={addTo} onClose={() => setAddTo(null)} />
    </div>
  )
}

// ?oynat=<id>: öğeyi bilinen listelerden bulur; yoksa kütüphaneden çeker
function PlayerRoute({ id, liste, cache, remember, plCtx, setPlCtx, render, onAudio, onNotReady }: {
  id: number; liste: number | null; cache: Map<number, MediaItem>; remember: (l: MediaItem[]) => void
  plCtx: { id: number; name: string; items: MediaItem[] } | null
  setPlCtx: (p: { id: number; name: string; items: MediaItem[] } | null) => void
  render: (item: MediaItem, playlist: { id: number; name: string; items: MediaItem[] } | null) => React.ReactNode
  onAudio: (item: MediaItem, playlist: { id: number; name: string; items: MediaItem[] } | null) => void
  onNotReady: () => void
}) {
  const [item, setItem] = useState<MediaItem | null | undefined>(() => cache.get(id))
  const [err, setErr] = useState('')
  const playlist = liste && plCtx?.id === liste ? plCtx : null

  useEffect(() => {
    if (!liste || plCtx?.id === liste) return
    playlistsApi.get(liste).then((d) => { remember(d.items ?? []); setPlCtx({ id: d.playlist.id, name: d.playlist.name, items: d.items ?? [] }) }).catch(() => {})
  }, [liste, plCtx?.id, remember, setPlCtx])

  useEffect(() => {
    const known = cache.get(id)
    if (known) { setItem(known); return }
    let alive = true
    setItem(undefined)
    ;(async () => {
      try {
        const [v, a] = await Promise.all([library('video', '', 'all'), library('audio', '', 'all')])
        remember([...(v ?? []), ...(a ?? [])])
        let found = cache.get(id)
        if (!found) {
          // Kütüphanede yoksa (ör. eski bağlantı) dosya kaydından
          const f = await api.get<FileItem>(`/api/myfiles/${id}`).catch(() => null)
          if (f && (f.kind === 'video' || f.kind === 'audio')) {
            found = { id: f.id, name: f.name, kind: f.kind, size: f.size, duration: f.duration, width: f.width, height: f.height, hasThumb: f.hasThumb, owner: f.owner, ownerName: f.ownerName }
          }
        }
        if (alive) setItem(found ?? null)
      } catch (e) {
        if (is503(e)) onNotReady()
        if (alive) { setErr((e as Error).message); setItem(null) }
      }
    })()
    return () => { alive = false }
  }, [id, cache, remember, onNotReady])

  useEffect(() => { if (item && item.kind === 'audio') onAudio(item, playlist) }, [item]) // eslint-disable-line react-hooks/exhaustive-deps

  if (item === undefined) return <Loading />
  if (!item) {
    return (
      <EmptyState icon={<Video size={24} />} title="Bu öğe açılamadı">
        {err || 'Silinmiş olabilir ya da artık seninle paylaşılmıyor.'}
      </EmptyState>
    )
  }
  if (item.kind === 'audio') return <Loading />
  return <>{render(item, playlist)}</>
}

function Library({ kind, actions, audioId, audioPlaying, onOpen, remember, onNotReady, canOpenFiles }: {
  kind: MediaKind; actions: ItemActions; audioId: number | null; audioPlaying: boolean
  onOpen: (list: MediaItem[], it: MediaItem) => void; remember: (l: MediaItem[]) => void; onNotReady: () => void; canOpenFiles: boolean
}) {
  const [source, setSource] = useState<Source>(() => (localStorage.getItem('medya-kaynak') as Source) || 'all')
  const [q, setQ] = useState('')
  const [dq, setDq] = useState('')
  const [items, setItems] = useState<MediaItem[] | null>(null)
  const [cont, setCont] = useState<MediaItem[]>([])
  const [err, setErr] = useState('')
  const seq = useRef(0)

  useEffect(() => { const t = window.setTimeout(() => setDq(q.trim()), 300); return () => window.clearTimeout(t) }, [q])
  useEffect(() => { localStorage.setItem('medya-kaynak', source) }, [source])

  useEffect(() => {
    const my = ++seq.current
    setItems(null)
    // Oynatıcıdan dönünce son konum kaydının yetişmesi için küçük gecikme
    const t = window.setTimeout(() => {
      library(kind, dq, source).then((l) => { if (my !== seq.current) return; setItems(l ?? []); remember(l ?? []); setErr('') })
        .catch((e) => { if (my !== seq.current) return; if (is503(e)) onNotReady(); setErr((e as Error).message); setItems([]) })
    }, 150)
    return () => window.clearTimeout(t)
  }, [kind, dq, source, remember, onNotReady])

  useEffect(() => {
    continueList().then((l) => { const f = (l ?? []).filter((x) => x.kind === kind); setCont(f); remember(f) }).catch(() => setCont([]))
  }, [kind, remember])

  const noun = kind === 'video' ? 'video' : 'ses dosyası'
  return (
    <div>
      <div className="mb-4 flex flex-col gap-2 sm:flex-row sm:items-center">
        <div className="relative sm:max-w-xs sm:flex-1">
          <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" />
          <Input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={kind === 'video' ? 'Videolarda ara' : 'Seslerde ara'}
            aria-label="Ara" className="h-10 pl-9 text-base sm:h-9 sm:text-sm" />
        </div>
        <div className="flex gap-1" role="radiogroup" aria-label="Kaynak">
          {SOURCES.map((s) => (
            <button key={s.id} type="button" role="radio" aria-checked={source === s.id} onClick={() => setSource(s.id)}
              className={cn('h-8 rounded-full border px-3 text-[13px] font-medium transition-colors cursor-pointer',
                source === s.id ? 'border-transparent bg-primary text-primary-foreground' : 'text-muted-foreground hover:bg-accent hover:text-foreground')}>
              {s.label}
            </button>
          ))}
        </div>
      </div>

      {!dq && <ContinueRow items={cont} onPlay={(it) => onOpen(cont, it)} />}

      {err && <div className="mb-3"><ErrorBox>{err}</ErrorBox></div>}
      {items === null ? (
        kind === 'video'
          ? <div className="grid grid-cols-2 gap-x-3 gap-y-5 md:grid-cols-3 xl:grid-cols-4 2xl:grid-cols-5">{Array.from({ length: 8 }, (_, i) => <div key={i}><Skeleton className="aspect-video w-full rounded-lg" /><Skeleton className="mt-2 h-4 w-3/4" /></div>)}</div>
          : <div className="space-y-2">{Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="h-14 w-full" />)}</div>
      ) : items.length === 0 ? (
        !err && (dq ? (
          <EmptyState icon={<Search size={24} />} title="Sonuç yok">"{dq}" ile eşleşen {noun} bulunamadı.</EmptyState>
        ) : (
          <EmptyState icon={kind === 'video' ? <Video size={24} /> : <Music size={24} />} title={kind === 'video' ? 'Henüz video yok' : 'Henüz ses dosyası yok'}
            action={canOpenFiles ? <Link to="/dosyalarim"><Button><FolderOpen size={15} /> Dosyalarım'ı aç</Button></Link> : undefined}>
            {source === 'shared'
              ? `Biri Dosyalarım'da bir klasörü seninle paylaşınca içindeki ${kind === 'video' ? 'videolar' : 'sesler'} burada görünür.`
              : `Medya, Dosyalarım'a yüklediğin ${kind === 'video' ? 'videoları' : 'müzik ve ses kayıtlarını'} burada toplar. Tarayıcının desteklediği biçimler (${kind === 'video' ? 'MP4, WebM' : 'MP3, M4A, OGG, WAV'}) dönüştürülmeden oynatılır.`}
          </EmptyState>
        ))
      ) : kind === 'video' ? (
        <div className="grid grid-cols-2 gap-x-3 gap-y-5 md:grid-cols-3 xl:grid-cols-4 2xl:grid-cols-5">
          {items.map((it) => <VideoCard key={it.id} item={it} actions={actions} onPlay={() => onOpen(items, it)} />)}
        </div>
      ) : (
        <div className="-mx-2 space-y-0.5">
          {items.map((it) => (
            <AudioRow key={it.id} item={it} actions={actions} active={audioId === it.id} playing={audioId === it.id && audioPlaying} onPlay={() => onOpen(items, it)} />
          ))}
        </div>
      )}
    </div>
  )
}
