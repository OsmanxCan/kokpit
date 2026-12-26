// Kod: Dosyalarım'daki metin ve kod dosyalarını düzenleme. Klasör ağacı, sekmeler, CodeMirror (dil dosya adından).
// Kaydetmede sürüm kontrolü: dosya başka yerde değiştiyse çakışma şeridi çıkar (sunucudakini yükle / üzerine yaz).
// Telefonda ağaç soldan açılan bir çekmecede, aynı anda tek editör ve sekme seçici.
import { lazy, Suspense, useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Link, useSearchParams } from 'react-router-dom'
import {
  AlertTriangle, ChevronDown, ChevronRight, Circle, Download, EllipsisVertical, FilePlus, Folder, FolderOpen, FolderPlus, FolderTree,
  Lock, Pencil, RefreshCw, Save, Search, Trash2, WrapText, X,
} from 'lucide-react'
import { ApiError, api } from '../lib/api'
import { isAdmin, usePerm, useMe } from '../lib/me'
import { downloadItem, isConflict, isQuota, listFiles, QUOTA_HINT, type FileItem } from '../lib/myfiles'
import { Button, Dialog, Loading, Menu, MenuItem, cn, toast } from '../components/ui'
import { FileIcon, NoAccessCard, NotReady, useMedia } from '../components/myfiles/common'
import { ConflictDialog, NameDialog } from '../components/myfiles/dialogs'
import type { CodeEditorApi } from '../components/code/CodeEditor'

const CodeEditor = lazy(() => import('../components/code/CodeEditor'))

interface Tab {
  id: number
  name: string
  parentId: number | null
  version: number
  saved: string // sunucudaki son bilinen metin
  canEdit: boolean
  loading: boolean
  error?: string
  errorCode?: number
  conflict?: FileItem // kaydederken sürüm uyuşmadı: sunucudaki güncel kayıt
  file?: FileItem
}

type Children = FileItem[] | 'loading' | { error: string }
const key = (id: number | null) => (id === null ? 'root' : String(id))
const WRAP_KEY = 'kokpit-kod-sarma'

export default function Code() {
  const { me } = useMe()
  const perm = usePerm('files')
  const lg = useMedia('(min-width: 1024px)')
  const [params, setParams] = useSearchParams()
  const klasorP = params.get('klasor')
  const dosyaP = params.get('dosya')
  const rootId = klasorP && /^\d+$/.test(klasorP) ? Number(klasorP) : null
  const singleFile = !klasorP && !!dosyaP // sadece bir dosya açıldı: ağaç yok

  const [notReady, setNotReady] = useState(false)
  const [noAccess, setNoAccess] = useState(false)
  const [root, setRoot] = useState<{ name: string; canEdit: boolean; owner: string } | null>(null)
  const [children, setChildren] = useState<Record<string, Children>>({})
  const [expanded, setExpanded] = useState<Set<number>>(new Set())
  const [tabs, setTabs] = useState<Tab[]>([])
  const [active, setActive] = useState<number | null>(null)
  const [dirty, setDirty] = useState<Set<number>>(new Set())
  const [wrap, setWrap] = useState(() => { try { return localStorage.getItem(WRAP_KEY) === '1' } catch { return false } })
  const [treeOpen, setTreeOpen] = useState(false)
  const [saving, setSaving] = useState<number | null>(null)
  const [nameDlg, setNameDlg] = useState<{ mode: 'file' | 'folder' | 'rename'; parentId: number | null; item?: FileItem } | null>(null)
  const [delDlg, setDelDlg] = useState<FileItem | null>(null)
  const [conflict, setConflict] = useState<{ message: string; retry: () => Promise<void> } | null>(null)

  const docs = useRef(new Map<number, string>())
  const editorApi = useRef<CodeEditorApi | null>(null)
  const tabsRef = useRef(tabs)
  tabsRef.current = tabs
  const lastLoaded = useRef<number | null>(null)

  const fail = (e: unknown) => {
    if (e instanceof ApiError && e.status === 503) { setNotReady(true); return true }
    return false
  }

  // ------------------------------------------------ ağaç

  const loadChildren = useCallback(async (id: number | null) => {
    setChildren((c) => ({ ...c, [key(id)]: c[key(id)] && c[key(id)] !== 'loading' ? c[key(id)] : 'loading' }))
    try {
      const r = await listFiles({ parent: id })
      const coll = new Intl.Collator('tr', { numeric: true, sensitivity: 'base' })
      const list = [...(r.items ?? [])].sort((a, b) => (a.isDir !== b.isDir ? (a.isDir ? -1 : 1) : coll.compare(a.name, b.name)))
      setChildren((c) => ({ ...c, [key(id)]: list }))
      if (id === rootId) {
        setRoot(r.folder ? { name: r.folder.name, canEdit: r.folder.canEdit, owner: r.folder.owner } : { name: 'Dosyalarım', canEdit: true, owner: me.username })
      }
    } catch (e) {
      if (fail(e)) return
      if (id === rootId && e instanceof ApiError && (e.status === 404 || e.status === 403)) { setNoAccess(true); return }
      setChildren((c) => ({ ...c, [key(id)]: { error: (e as Error).message } }))
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rootId, me.username])

  useEffect(() => {
    setChildren({}); setExpanded(new Set()); setRoot(null); setNoAccess(false)
    if (!singleFile) loadChildren(rootId)
  }, [rootId, singleFile, loadChildren])

  const toggleDir = (f: FileItem) => {
    const opening = !expanded.has(f.id)
    setExpanded((s) => {
      const n = new Set(s)
      if (opening) n.add(f.id); else n.delete(f.id)
      return n
    })
    const c = children[key(f.id)]
    if (opening && (!c || (!Array.isArray(c) && c !== 'loading'))) loadChildren(f.id)
  }

  // ------------------------------------------------ sekmeler

  const patchTab = (id: number, p: Partial<Tab>) => setTabs((ts) => ts.map((t) => (t.id === id ? { ...t, ...p } : t)))

  const markDirty = (id: number, isDirty: boolean) => setDirty((s) => {
    if (s.has(id) === isDirty) return s
    const n = new Set(s)
    if (isDirty) n.add(id); else n.delete(id)
    return n
  })

  const openFile = useCallback(async (f: FileItem) => {
    setTreeOpen(false)
    setActive(f.id)
    if (tabsRef.current.some((t) => t.id === f.id)) return
    setTabs((ts) => [...ts, { id: f.id, name: f.name, parentId: f.parentId, version: f.version, saved: '', canEdit: f.canEdit, loading: true, file: f }])
    try {
      const r = await api.get<{ text: string; version: number; mime: string }>(`/api/myfiles/${f.id}/text`)
      docs.current.set(f.id, r.text)
      patchTab(f.id, { loading: false, saved: r.text, version: r.version, error: undefined })
    } catch (e) {
      if (fail(e)) return
      const st = e instanceof ApiError ? e.status : 0
      patchTab(f.id, {
        loading: false, errorCode: st,
        error: st === 415 ? 'Bu dosya metin olarak açılamıyor (metin değil ya da 5 MB’tan büyük).' : (e as Error).message,
      })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // ?dosya=<id>
  useEffect(() => {
    if (!dosyaP || !/^\d+$/.test(dosyaP)) return
    api.get<FileItem>(`/api/myfiles/${dosyaP}`).then((f) => {
      if (f.isDir) { setParams({ klasor: String(f.id) }, { replace: true }); return }
      openFile(f)
      // Bulunduğu klasörü ağaçta aç
      if (f.parentId !== null && f.parentId !== rootId && klasorP) { setExpanded((s) => new Set(s).add(f.parentId!)); loadChildren(f.parentId) }
    }).catch((e) => { if (!fail(e)) setNoAccess(true) })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dosyaP])

  const closeTab = (id: number) => {
    if (dirty.has(id) && !window.confirm('Kaydedilmemiş değişiklikler kaybolacak. Sekme kapatılsın mı?')) return
    const idx = tabs.findIndex((t) => t.id === id)
    const rest = tabs.filter((t) => t.id !== id)
    setTabs(rest)
    docs.current.delete(id)
    editorApi.current?.forget(String(id))
    markDirty(id, false)
    if (lastLoaded.current === id) lastLoaded.current = null
    if (active === id) setActive(rest.length ? rest[Math.min(idx, rest.length - 1)].id : null)
  }

  const cur = tabs.find((t) => t.id === active) ?? null
  const readOnly = !perm.edit || !cur?.canEdit
  if (cur && !cur.loading && !cur.error) lastLoaded.current = cur.id
  const editorTab = cur && !cur.loading && !cur.error ? cur : tabs.find((t) => t.id === lastLoaded.current && !t.loading && !t.error) ?? null

  // ------------------------------------------------ kaydetme

  const save = useCallback(async (id?: number, force?: FileItem) => {
    const t = tabsRef.current.find((x) => x.id === (id ?? active))
    if (!t || t.loading || t.error || !perm.edit || !t.canEdit) return
    const text = editorApi.current?.getText(String(t.id)) ?? docs.current.get(t.id) ?? t.saved
    if (text === t.saved && !force) return
    setSaving(t.id)
    try {
      const f = await api.put<FileItem>(`/api/myfiles/${t.id}/text`, { text, version: force ? force.version : t.version })
      patchTab(t.id, { saved: text, version: f.version, conflict: undefined, name: f.name, file: f })
      const now = editorApi.current?.getText(String(t.id)) ?? text
      markDirty(t.id, now !== text)
      toast.ok('Kaydedildi')
    } catch (e) {
      if (fail(e)) return
      if (e instanceof ApiError && e.status === 409 && e.data?.current) patchTab(t.id, { conflict: e.data.current as FileItem })
      else if (isQuota(e)) toast.err(`${(e as Error).message || 'Depolama kotası doldu'}. Değişikliklerin kaydedilmedi. ${QUOTA_HINT}`)
      else toast.err((e as Error).message)
    } finally { setSaving(null) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, perm.edit])

  const reloadTheirs = async (t: Tab) => {
    if (dirty.has(t.id) && !window.confirm('Senin değişikliklerin silinip sunucudaki sürüm yüklenecek. Devam edilsin mi?')) return
    try {
      const r = await api.get<{ text: string; version: number }>(`/api/myfiles/${t.id}/text`)
      patchTab(t.id, { saved: r.text, version: r.version, conflict: undefined })
      docs.current.set(t.id, r.text)
      if (active === t.id) editorApi.current?.reset(r.text)
      else editorApi.current?.forget(String(t.id))
      markDirty(t.id, false)
    } catch (e) { toast.err((e as Error).message) }
  }

  // Editör dışındayken de Ctrl/⌘+S
  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
        // Editörün kendi kısayolu zaten kaydettiyse (preventDefault) tekrar kaydetme
        if (e.defaultPrevented) return
        e.preventDefault(); save()
      }
    }
    window.addEventListener('keydown', k)
    return () => window.removeEventListener('keydown', k)
  }, [save])

  // Kaydedilmemiş değişiklik koruması: sekme kapanması ve panel içi bağlantılar
  const anyDirty = dirty.size > 0
  useEffect(() => {
    if (!anyDirty) return
    const before = (e: BeforeUnloadEvent) => { e.preventDefault(); e.returnValue = '' }
    const click = (e: MouseEvent) => {
      const a = (e.target as HTMLElement)?.closest?.('a[href]') as HTMLAnchorElement | null
      if (!a || a.target === '_blank' || a.hasAttribute('download') || e.defaultPrevented) return
      const url = new URL(a.href, location.href)
      if (url.origin !== location.origin || url.pathname === location.pathname) return
      if (!window.confirm('Kaydedilmemiş değişiklikler var. Sayfadan çıkılsın mı?')) { e.preventDefault(); e.stopPropagation() }
    }
    // Tarayıcının geri tuşu: aynı adrese bir "bekçi" kaydı eklenir; geri basılınca önce o
    // çıkar ve sorulur. Vazgeçilirse bekçi tekrar eklenir, onaylanırsa gerçekten geri gidilir.
    let leaving = false
    if (!(history.state && history.state.kokpitGuard)) history.pushState({ ...(history.state ?? {}), kokpitGuard: true }, '', location.href)
    const pop = () => {
      if (leaving) return
      if (window.confirm('Kaydedilmemiş değişiklikler var. Sayfadan çıkılsın mı?')) {
        leaving = true
        window.removeEventListener('beforeunload', before)
        history.back()
      } else {
        history.pushState({ ...(history.state ?? {}), kokpitGuard: true }, '', location.href)
      }
    }
    window.addEventListener('beforeunload', before)
    window.addEventListener('popstate', pop)
    document.addEventListener('click', click, true)
    return () => {
      window.removeEventListener('beforeunload', before)
      window.removeEventListener('popstate', pop)
      document.removeEventListener('click', click, true)
    }
  }, [anyDirty])

  // ------------------------------------------------ ağaç işlemleri

  const canEditFolder = (parentId: number | null) => {
    if (!perm.edit) return false
    if (parentId === rootId) return root?.canEdit ?? false
    for (const v of Object.values(children)) {
      if (Array.isArray(v)) { const f = v.find((x) => x.id === parentId); if (f) return f.canEdit }
    }
    return false
  }

  const doName = async (name: string) => {
    if (!nameDlg) return
    const { mode, parentId, item } = nameDlg
    // Ad çakışırsa "otomatik yeniden adlandır" önerilir
    const run = async (autoRename: boolean) => {
      const ar = autoRename ? { autoRename: true } : {}
      if (mode === 'rename' && item) {
        if (name === item.name) return
        const f = await api.send<FileItem>('PATCH', `/api/myfiles/${item.id}`, { name, ...ar })
        patchTab(item.id, { name: f.name, file: f })
        await loadChildren(item.parentId === rootId ? rootId : item.parentId)
        return
      }
      if (mode === 'folder') {
        const f = await api.post<FileItem>('/api/myfiles/folders', { parentId, name, ...ar })
        await loadChildren(parentId)
        if (parentId !== rootId && parentId !== null) setExpanded((s) => new Set(s).add(parentId))
        setExpanded((s) => new Set(s).add(f.id))
        setChildren((c) => ({ ...c, [key(f.id)]: [] }))
        return
      }
      const f = await api.post<FileItem>('/api/myfiles/text', { parentId, name, text: '', ...ar })
      await loadChildren(parentId)
      if (parentId !== rootId && parentId !== null) setExpanded((s) => new Set(s).add(parentId))
      openFile(f)
    }
    try { await run(false) } catch (e) {
      if (!isConflict(e)) throw e
      setConflict({ message: `Bu klasörde “${name}” adında bir öğe var.`, retry: () => run(true) })
    }
  }

  const doDelete = async () => {
    const f = delDlg
    if (!f) return
    try {
      await api.del(`/api/myfiles/${f.id}`)
      toast.ok('Çöp kutusuna taşındı')
      setDelDlg(null)
      // Silinen dosya veya klasördeki açık sekmeler kapanır (kaydedilmemişler dahil: kullanıcı onay verdi)
      const gone = new Set<number>([f.id])
      if (f.isDir) {
        const walk = (id: number) => { const v = children[key(id)]; if (Array.isArray(v)) v.forEach((x) => { gone.add(x.id); if (x.isDir) walk(x.id) }) }
        walk(f.id)
      }
      const rest = tabs.filter((t) => !gone.has(t.id) && !(t.parentId !== null && gone.has(t.parentId)))
      tabs.filter((t) => !rest.includes(t)).forEach((t) => { docs.current.delete(t.id); editorApi.current?.forget(String(t.id)); markDirty(t.id, false) })
      setTabs(rest)
      if (active !== null && !rest.some((t) => t.id === active)) setActive(rest[0]?.id ?? null)
      loadChildren(f.parentId === rootId ? rootId : f.parentId)
    } catch (e) { toast.err((e as Error).message) }
  }

  const toggleWrap = () => setWrap((w) => { try { localStorage.setItem(WRAP_KEY, w ? '0' : '1') } catch { /* yoksay */ } return !w })

  if (notReady || (me.workspace && me.workspace.enabled && !me.workspace.ready)) return <NotReady admin={isAdmin(me)} app="Kod" />
  if (noAccess) return <NoAccessCard />

  const showTree = !singleFile
  const tree = showTree && (
    <TreePane root={root} rootId={rootId} kids={children} appEdit={perm.edit} expanded={expanded} active={active} dirty={dirty}
      canEditFolder={canEditFolder} onToggle={toggleDir} onOpen={openFile} onRefresh={() => { setChildren({}); loadChildren(rootId); expanded.forEach((id) => loadChildren(id)) }}
      onNewFile={(p) => setNameDlg({ mode: 'file', parentId: p })} onNewFolder={(p) => setNameDlg({ mode: 'folder', parentId: p })}
      onRename={(f) => setNameDlg({ mode: 'rename', parentId: f.parentId, item: f })} onDelete={setDelDlg} onDownload={downloadItem}
      onClose={!lg ? () => setTreeOpen(false) : undefined} />
  )

  return (
    <div className="-mx-4 -my-4 flex h-[var(--app-h)] min-h-0 md:-my-6 lg:-mx-6">
      {lg && showTree && <aside className="flex w-64 shrink-0 flex-col border-r">{tree}</aside>}
      {!lg && showTree && treeOpen && <Drawer onClose={() => setTreeOpen(false)}>{tree}</Drawer>}

      <section className="flex min-w-0 flex-1 flex-col">
        {/* Üst çubuk: sekmeler (geniş) / sekme seçici (telefon) + araçlar */}
        <div className="flex h-11 shrink-0 items-center gap-1 border-b pl-1 pr-1.5">
          {!lg && showTree && (
            <Button size="icon" variant="ghost" className="size-9 shrink-0" onClick={() => setTreeOpen(true)} aria-label="Dosya ağacı"><FolderTree size={17} /></Button>
          )}
          {lg ? (
            <div className="flex h-full min-w-0 flex-1 items-stretch overflow-x-auto [scrollbar-width:thin]" role="tablist" aria-label="Açık dosyalar">
              {tabs.map((t) => (
                <div key={t.id} role="tab" aria-selected={t.id === active}
                  className={cn('group flex max-w-52 shrink-0 items-center gap-1.5 border-r pl-3 pr-1 text-[13px]',
                    t.id === active ? 'bg-background font-medium text-foreground shadow-[inset_0_-2px_0_var(--brand)]' : 'text-muted-foreground hover:bg-muted/50')}>
                  <button onClick={() => setActive(t.id)} className="flex min-w-0 items-center gap-1.5 cursor-pointer" title={t.name}>
                    <FileIcon f={(t.file ?? { name: t.name, isDir: false, kind: 'text', mime: '' }) as FileItem} size={14} />
                    <span className="truncate">{t.name}</span>
                  </button>
                  <button onClick={() => closeTab(t.id)} aria-label={`${t.name} sekmesini kapat`}
                    className="group/x grid size-6 shrink-0 place-items-center rounded hover:bg-accent cursor-pointer">
                    {dirty.has(t.id)
                      ? <><Circle size={9} className="fill-current group-hover/x:hidden" aria-label="kaydedilmedi" /><X size={13} className="hidden group-hover/x:block" /></>
                      : <X size={13} className="opacity-0 group-hover:opacity-100" />}
                  </button>
                </div>
              ))}
            </div>
          ) : (
            <div className="min-w-0 flex-1">
              {tabs.length > 0 && (
                <Menu align="start" trigger={(open) => (
                  <button onClick={open} className="flex h-9 max-w-full items-center gap-1.5 rounded-md px-2 text-sm font-medium hover:bg-accent cursor-pointer" aria-label="Açık dosyalar">
                    <span className="truncate">{cur?.name ?? 'Dosya seç'}</span>
                    {cur && dirty.has(cur.id) && <Circle size={8} className="shrink-0 fill-current text-brand" aria-label="kaydedilmedi" />}
                    {tabs.length > 1 && <span className="shrink-0 rounded bg-muted px-1.5 text-[11px] text-muted-foreground">{tabs.length}</span>}
                    <ChevronDown size={14} className="shrink-0 text-muted-foreground" />
                  </button>
                )}>
                  {(c) => tabs.map((t) => (
                    <div key={t.id} className={cn('flex items-center rounded-md', t.id === active && 'bg-accent')}>
                      <button onClick={() => { c(); setActive(t.id) }} className="flex min-h-10 min-w-0 flex-1 items-center gap-2 px-2 text-left text-sm cursor-pointer">
                        <span className="truncate">{t.name}</span>
                        {dirty.has(t.id) && <Circle size={8} className="shrink-0 fill-current text-brand" />}
                      </button>
                      <button onClick={() => closeTab(t.id)} className="grid size-9 shrink-0 place-items-center text-muted-foreground cursor-pointer" aria-label={`${t.name} sekmesini kapat`}><X size={14} /></button>
                    </div>
                  ))}
                </Menu>
              )}
            </div>
          )}
          {cur && !cur.loading && !cur.error && (
            <>
              {readOnly && <span className="hidden shrink-0 items-center gap-1 px-1 text-xs text-muted-foreground sm:flex"><Lock size={12} /> salt okunur</span>}
              {readOnly && <Lock size={14} className="shrink-0 text-muted-foreground sm:hidden" aria-label="salt okunur" />}
              <ToolBtn label="Bul ve değiştir (Ctrl+F)" onClick={() => editorApi.current?.toggleSearch()}><Search size={16} /></ToolBtn>
              <ToolBtn label="Satırları kaydır" pressed={wrap} onClick={toggleWrap}><WrapText size={16} /></ToolBtn>
              {!readOnly && (
                <Button size="sm" variant={dirty.has(cur.id) ? 'default' : 'outline'} className="h-8 shrink-0 px-2.5" onClick={() => save()}
                  loading={saving === cur.id} disabled={!dirty.has(cur.id)} title="Kaydet (Ctrl+S)">
                  {saving !== cur.id && <Save size={14} />}<span className="hidden sm:inline">Kaydet</span>
                </Button>
              )}
            </>
          )}
        </div>

        {cur?.conflict && (
          <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-warning/30 bg-warning/10 px-3 py-2 text-sm">
            <AlertTriangle size={16} className="shrink-0 text-warning" />
            <span className="min-w-0 flex-1 basis-48">
              Bu dosya sen düzenlerken değişti.
              <span className="text-muted-foreground"> Sunucudaki sürümü yükleyebilir ya da kendi metninle üzerine yazabilirsin.</span>
            </span>
            <div className="flex gap-2">
              <Button size="sm" className="h-8" onClick={() => reloadTheirs(cur)}><RefreshCw size={14} /> Sunucudakini yükle</Button>
              <Button size="sm" variant="destructive" className="h-8" onClick={() => save(cur.id, cur.conflict)}>Üzerine yaz</Button>
            </div>
          </div>
        )}

        <div className="relative min-h-0 flex-1">
          {editorTab && (
            <Suspense fallback={<Loading />}>
              <CodeEditor docKey={String(editorTab.id)} value={editorTab.saved} filename={editorTab.name} wrap={wrap}
                readOnly={!perm.edit || !editorTab.canEdit} apiRef={editorApi} label={editorTab.name}
                onChange={(text, k) => { const id = Number(k); docs.current.set(id, text); const t = tabsRef.current.find((x) => x.id === id); if (t) markDirty(id, text !== t.saved) }}
                onSave={() => save()} />
            </Suspense>
          )}
          {cur && (cur.loading || cur.error) && (
            <div className="absolute inset-0 z-10 grid place-items-center bg-background p-6">
              {cur.loading ? <Loading /> : (
                <div className="max-w-sm text-center">
                  <p className="text-sm text-muted-foreground">{cur.error}</p>
                  {cur.errorCode === 415 && cur.file && (
                    <div className="mt-4 flex justify-center gap-2">
                      <Button size="sm" onClick={() => downloadItem(cur.file!)}><Download size={14} /> İndir</Button>
                      <Link to={`/dosyalarim?dosya=${cur.id}`}><Button size="sm">Dosyalarım’da aç</Button></Link>
                    </div>
                  )}
                </div>
              )}
            </div>
          )}
          {!cur && (
            <div className="absolute inset-0 grid place-items-center p-6 text-center">
              <div>
                <div className="mx-auto mb-3 grid size-12 place-items-center rounded-xl bg-muted text-muted-foreground"><FolderOpen size={22} /></div>
                <p className="text-sm text-muted-foreground">{showTree ? 'Düzenlemek için ağaçtan bir dosya aç.' : 'Dosya açılıyor…'}</p>
                {showTree && !lg && <Button className="mt-4" onClick={() => setTreeOpen(true)}><FolderTree size={15} /> Dosyaları göster</Button>}
                {showTree && canEditFolder(rootId) && <Button className="mt-4 ml-2" onClick={() => setNameDlg({ mode: 'file', parentId: rootId })}><FilePlus size={15} /> Yeni dosya</Button>}
              </div>
            </div>
          )}
        </div>
      </section>

      <NameDialog open={!!nameDlg}
        title={nameDlg?.mode === 'rename' ? 'Yeniden adlandır' : nameDlg?.mode === 'folder' ? 'Yeni klasör' : 'Yeni dosya'}
        label={nameDlg?.mode === 'folder' ? 'Klasör adı' : nameDlg?.mode === 'rename' ? 'Yeni ad' : 'Dosya adı (ör. notlar.md, app.ts)'}
        initial={nameDlg?.item?.name ?? ''} submit={nameDlg?.mode === 'rename' ? 'Kaydet' : 'Oluştur'} selectBase={nameDlg?.mode === 'rename' && !nameDlg.item?.isDir}
        onClose={() => setNameDlg(null)} onDone={doName} />
      <ConflictDialog open={!!conflict} message={conflict?.message ?? ''} onClose={() => setConflict(null)} onAutoRename={async () => { await conflict?.retry() }} />
      <Dialog open={!!delDlg} onClose={() => setDelDlg(null)} title="Çöp kutusuna taşınsın mı?" description={delDlg ? `“${delDlg.name}”` : ''}
        footer={<><Button onClick={() => setDelDlg(null)}>Vazgeç</Button><Button variant="destructive" onClick={doDelete}>Sil</Button></>}>
        <p className="text-sm text-muted-foreground">
          {delDlg?.isDir ? 'Klasör ve içindeki her şey çöp kutusuna taşınır.' : 'Dosya çöp kutusuna taşınır.'} Açık sekmeleri kapanır.
          {delDlg && delDlg.owner !== me.username && ' Başkasına ait öğeler sahibinin çöp kutusuna gider.'}
        </p>
      </Dialog>
    </div>
  )
}

function ToolBtn({ label, onClick, pressed, children }: { label: string; onClick: () => void; pressed?: boolean; children: ReactNode }) {
  return (
    <button onClick={onClick} title={label} aria-label={label} aria-pressed={pressed}
      className={cn('grid size-8 shrink-0 place-items-center rounded-md cursor-pointer', pressed ? 'bg-accent text-foreground' : 'text-muted-foreground hover:bg-accent hover:text-foreground')}>
      {children}
    </button>
  )
}

function Drawer({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  useEffect(() => {
    const k = (e: KeyboardEvent) => { if (e.key === 'Escape' && document.querySelectorAll('[role="dialog"]').length <= 1) onClose() }
    window.addEventListener('keydown', k)
    return () => window.removeEventListener('keydown', k)
  }, [onClose])
  return createPortal(
    <div className="fixed inset-0 z-40 bg-black/50" onMouseDown={onClose}>
      <div role="dialog" aria-modal aria-label="Dosya ağacı" onMouseDown={(e) => e.stopPropagation()}
        className="sayfa-gir absolute inset-y-0 left-0 flex w-[min(20rem,86vw)] flex-col border-r bg-popover pt-[env(safe-area-inset-top)] shadow-xl">
        {children}
      </div>
    </div>,
    document.body,
  )
}

// ---------------------------------------------------------------- ağaç

interface TreeProps {
  root: { name: string; canEdit: boolean; owner: string } | null
  rootId: number | null
  kids: Record<string, Children>
  appEdit: boolean
  expanded: Set<number>
  active: number | null
  dirty: Set<number>
  canEditFolder: (id: number | null) => boolean
  onToggle: (f: FileItem) => void
  onOpen: (f: FileItem) => void
  onRefresh: () => void
  onNewFile: (parentId: number | null) => void
  onNewFolder: (parentId: number | null) => void
  onRename: (f: FileItem) => void
  onDelete: (f: FileItem) => void
  onDownload: (f: FileItem) => void
  onClose?: () => void
}

function TreePane(p: TreeProps) {
  const top = p.kids[p.rootId === null ? 'root' : String(p.rootId)]
  const canNew = p.canEditFolder(p.rootId)
  return (
    <>
      <div className="flex h-11 shrink-0 items-center gap-1 border-b pl-3 pr-1">
        <Folder size={15} className="shrink-0 text-brand fill-brand/15" />
        <span className="min-w-0 flex-1 truncate text-sm font-semibold" title={p.root?.name}>{p.root?.name ?? '…'}</span>
        {canNew && <ToolBtn label="Yeni dosya" onClick={() => p.onNewFile(p.rootId)}><FilePlus size={15} /></ToolBtn>}
        {canNew && <ToolBtn label="Yeni klasör" onClick={() => p.onNewFolder(p.rootId)}><FolderPlus size={15} /></ToolBtn>}
        <ToolBtn label="Yenile" onClick={p.onRefresh}><RefreshCw size={14} /></ToolBtn>
        {p.onClose && <ToolBtn label="Kapat" onClick={p.onClose}><X size={16} /></ToolBtn>}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto py-1" role="tree" aria-label="Dosyalar">
        <Nodes {...p} list={top} depth={0} />
      </div>
      <div className="shrink-0 border-t px-3 py-2 text-xs">
        <Link to={p.rootId === null ? '/dosyalarim' : `/dosyalarim?klasor=${p.rootId}`} className="text-muted-foreground hover:text-foreground">Dosyalarım’da göster</Link>
      </div>
    </>
  )
}

function Nodes(p: TreeProps & { list: Children | undefined; depth: number }) {
  const pad = { paddingLeft: 8 + p.depth * 14 }
  if (p.list === undefined || p.list === 'loading') return <div className="py-1.5 text-xs text-muted-foreground" style={pad}>Yükleniyor…</div>
  if (!Array.isArray(p.list)) return <div className="py-1.5 text-xs text-destructive" style={pad}>{p.list.error}</div>
  if (p.list.length === 0) return <div className="py-1.5 text-xs text-muted-foreground" style={pad}>Boş</div>
  return (
    <ul role="group">
      {p.list.map((f) => <Node key={f.id} {...p} f={f} />)}
    </ul>
  )
}

function Node(p: TreeProps & { f: FileItem; depth: number }) {
  const { f } = p
  const open = p.expanded.has(f.id)
  const canEdit = p.appEdit && f.canEdit
  const canNewInside = f.isDir && canEdit
  return (
    <li role="treeitem" aria-expanded={f.isDir ? open : undefined} aria-selected={p.active === f.id}>
      <div className={cn('group flex items-center pr-1', p.active === f.id ? 'bg-accent text-foreground' : 'hover:bg-muted/60')}>
        <button onClick={() => (f.isDir ? p.onToggle(f) : p.onOpen(f))} style={{ paddingLeft: 6 + p.depth * 14 }}
          className="flex min-h-9 min-w-0 flex-1 items-center gap-1.5 text-left text-[13px] cursor-pointer lg:min-h-7">
          <span className="grid w-4 shrink-0 place-items-center text-muted-foreground">
            {f.isDir && (open ? <ChevronDown size={14} /> : <ChevronRight size={14} />)}
          </span>
          {f.isDir ? (open ? <FolderOpen size={15} className="shrink-0 text-brand" /> : <Folder size={15} className="shrink-0 text-brand fill-brand/15" />) : <FileIcon f={f} size={15} />}
          <span className="truncate">{f.name}</span>
          {p.dirty.has(f.id) && <Circle size={7} className="shrink-0 fill-current text-brand" aria-label="kaydedilmedi" />}
        </button>
        <Menu trigger={(o) => (
          <button onClick={o} aria-label={`${f.name} işlemleri`}
            className="grid size-8 shrink-0 place-items-center rounded text-muted-foreground opacity-100 hover:bg-accent cursor-pointer lg:size-6 lg:opacity-0 lg:group-hover:opacity-100 lg:focus-visible:opacity-100">
            <EllipsisVertical size={14} />
          </button>
        )}>
          {(c) => <>
            {f.isDir && canNewInside && <MenuItem onClick={() => { c(); p.onNewFile(f.id) }}><FilePlus size={15} /> Yeni dosya</MenuItem>}
            {f.isDir && canNewInside && <MenuItem onClick={() => { c(); p.onNewFolder(f.id) }}><FolderPlus size={15} /> Yeni klasör</MenuItem>}
            {canEdit && <MenuItem onClick={() => { c(); p.onRename(f) }}><Pencil size={15} /> Yeniden adlandır</MenuItem>}
            <MenuItem onClick={() => { c(); p.onDownload(f) }}><Download size={15} /> {f.isDir ? 'ZIP olarak indir' : 'İndir'}</MenuItem>
            {canEdit && <MenuItem danger onClick={() => { c(); p.onDelete(f) }}><Trash2 size={15} /> Sil</MenuItem>}
          </>}
        </Menu>
      </div>
      {f.isDir && open && <Nodes {...p} list={p.kids[String(f.id)]} depth={p.depth + 1} />}
    </li>
  )
}
