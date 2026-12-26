// Görüntüleyici adres çubuğunda ?foto=<id> olarak durur: bildirimden / bağlantıdan doğrudan açılabilir,
// telefonda geri tuşu görüntüleyiciyi kapatır.
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { api } from '../../lib/api'
import type { GalleryItem, MyFile } from '../../lib/gallery'

export function useViewer(items: GalleryItem[] | null) {
  const [params, setParams] = useSearchParams()
  const loc = useLocation()
  const nav = useNavigate()
  const raw = params.get('foto')
  const fotoId = raw && /^\d+$/.test(raw) ? Number(raw) : null
  const [extra, setExtra] = useState<GalleryItem | null>(null)

  const idx = useMemo(() => (fotoId && items ? items.findIndex((i) => i.id === fotoId) : -1), [items, fotoId])

  // Listede olmayan bir fotoğraf (ör. eski bir bağlantı): tek başına açılır
  useEffect(() => {
    if (!fotoId || !items || idx >= 0) { setExtra(null); return }
    if (extra?.id === fotoId) return
    let alive = true
    api.get<MyFile>(`/api/myfiles/${fotoId}`).then((f) => {
      if (!alive) return
      if (f.kind !== 'image' && f.kind !== 'video') return
      setExtra({
        id: f.id, takenAt: f.takenAt || f.createdAt, kind: f.kind, hasThumb: f.hasThumb, owner: f.owner, ownerName: f.ownerName,
        width: f.width, height: f.height, duration: f.duration, name: f.name, size: f.size,
      })
    }).catch(() => {
      if (alive) setExtra({ id: fotoId, takenAt: 0, kind: 'image', hasThumb: true, owner: '', ownerName: '' })
    })
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [fotoId, items, idx])

  const list = idx >= 0 ? items! : extra ? [extra] : null
  const index = idx >= 0 ? idx : extra ? 0 : -1

  const setFoto = useCallback((id: number | null, replace: boolean) => {
    const p = new URLSearchParams(window.location.search)
    if (id) p.set('foto', String(id)); else p.delete('foto')
    setParams(p, { replace, state: id && !replace ? { fromGrid: true } : (window.history.state?.usr ?? undefined) })
  }, [setParams])

  const open = useCallback((i: number) => { if (items?.[i]) setFoto(items[i].id, false) }, [items, setFoto])
  const close = useCallback(() => {
    if ((loc.state as { fromGrid?: boolean } | null)?.fromGrid) nav(-1)
    else setFoto(null, true)
  }, [loc.state, nav, setFoto])
  const setIndex = useCallback((i: number) => { if (list?.[i]) setFoto(list[i].id, true) }, [list, setFoto])

  return { open: list !== null && index >= 0, list: list ?? [], index, openAt: open, close, setIndex }
}
