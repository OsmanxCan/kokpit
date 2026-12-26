// Dosyalarım ve Kod için ortak küçük parçalar: simgeler, küçük resim, durum ekranları.
import { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import {
  Database, File, FileArchive, FileAudio, FileCode2, FileImage, FileText, FileVideo, Folder, FolderSymlink, ShieldAlert,
} from 'lucide-react'
import { ext, filesUrl, isPdf, isTextFile, type FileItem } from '../../lib/myfiles'
import { Button, Card, cn } from '../ui'

export function useMedia(q: string) {
  const [m, setM] = useState(() => window.matchMedia(q).matches)
  useEffect(() => {
    const mq = window.matchMedia(q)
    const on = () => setM(mq.matches)
    mq.addEventListener('change', on)
    return () => mq.removeEventListener('change', on)
  }, [q])
  return m
}

const ARC = new Set(['zip', 'gz', 'tgz', 'xz', 'bz2', '7z', 'rar', 'zst', 'tar'])
const CODE = new Set(['js', 'mjs', 'ts', 'tsx', 'jsx', 'json', 'go', 'py', 'sh', 'php', 'css', 'scss', 'html', 'htm', 'yml', 'yaml', 'toml', 'conf',
  'env', 'sql', 'rs', 'c', 'h', 'cpp', 'java', 'kt', 'xml', 'ini', 'rb', 'vue', 'svelte', 'dart', 'swift', 'cs', 'lua'])

export function fileIconFor(f: Pick<FileItem, 'name' | 'kind' | 'mime' | 'isDir'> & { shared?: boolean }) {
  if (f.isDir) return f.shared ? FolderSymlink : Folder
  if (f.kind === 'image') return FileImage
  if (f.kind === 'video') return FileVideo
  if (f.kind === 'audio') return FileAudio
  const x = ext(f.name)
  if (ARC.has(x)) return FileArchive
  if (CODE.has(x)) return FileCode2
  if (isPdf(f) || isTextFile(f)) return FileText
  return File
}

export function FileIcon({ f, size = 18, className }: { f: FileItem; size?: number; className?: string }) {
  const I = fileIconFor(f)
  return <I size={size} strokeWidth={1.75} aria-hidden className={cn('shrink-0', f.isDir ? 'text-brand fill-brand/15' : 'text-muted-foreground', className)} />
}

// Küçük resim (varsa); yüklenemezse simgeye döner
export function Thumb({ f, className, iconSize = 28 }: { f: FileItem; className?: string; iconSize?: number }) {
  const [bad, setBad] = useState(false)
  if (f.hasThumb && !bad) {
    return <img src={filesUrl.thumb(f.id, f.version)} alt="" loading="lazy" decoding="async" onError={() => setBad(true)}
      className={cn('size-full object-cover', className)} draggable={false} />
  }
  return <span className={cn('grid size-full place-items-center', className)}><FileIcon f={f} size={iconSize} /></span>
}

export function kindLabel(f: FileItem) {
  if (f.isDir) return 'Klasör'
  const x = ext(f.name).toUpperCase()
  const k = { image: 'Görsel', video: 'Video', audio: 'Ses', text: 'Metin', other: '' }[f.kind]
  if (isPdf(f)) return 'PDF belgesi'
  return [k, x].filter(Boolean).join(' · ') || 'Dosya'
}

export function NotReady({ admin, app = 'Dosyalarım' }: { admin: boolean; app?: string }) {
  const nav = useNavigate()
  return (
    <div className="grid flex-1 place-items-center py-10">
      <Card className="w-full max-w-sm p-6 text-center">
        <div className="mx-auto mb-4 grid size-12 place-items-center rounded-xl bg-muted"><Database size={22} className="text-muted-foreground" /></div>
        <h2 className="text-lg font-semibold">{app} şu an kullanılamıyor</h2>
        <p className="mt-1.5 text-sm text-muted-foreground">
          {admin
            ? 'Çalışma alanı veritabanı hazır değil ya da ulaşılamıyor. Ayarlar → Çalışma alanı bölümünden durumu kontrol et.'
            : 'Çalışma alanı veritabanına şu an ulaşılamıyor. Biraz sonra tekrar dene; sorun sürerse yöneticine haber ver.'}
        </p>
        <div className="mt-5 flex justify-center gap-2">
          <Button onClick={() => window.location.reload()}>Tekrar dene</Button>
          {admin && <Button variant="default" onClick={() => nav('/ayarlar?sekme=calisma-alani')}>Çalışma alanı</Button>}
        </div>
      </Card>
    </div>
  )
}

export function NoAccessCard({ text }: { text?: string }) {
  return (
    <div className="grid flex-1 place-items-center py-10">
      <Card className="w-full max-w-sm p-6 text-center">
        <div className="mx-auto mb-4 grid size-12 place-items-center rounded-xl bg-muted"><ShieldAlert size={22} className="text-muted-foreground" /></div>
        <h2 className="text-lg font-semibold">Bu öğeye erişimin yok</h2>
        <p className="mt-1.5 text-sm text-muted-foreground">{text ?? 'Silinmiş olabilir ya da seninle paylaşılmamış olabilir.'}</p>
        <Link to="/dosyalarim" className="mt-5 inline-block"><Button variant="default">Dosyalarıma dön</Button></Link>
      </Card>
    </div>
  )
}
