// SQL editörü: sorgu çalıştırma, çoklu sonuç, onay akışı, geçmiş ve kayıtlı sorgular.
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Bookmark, BookmarkPlus, Braces, CheckCircle2, FileSpreadsheet, History, LoaderCircle, Play, Square, Trash2, TriangleAlert, XCircle } from 'lucide-react'
import { ApiError } from '../../lib/api'
import {
  dbApi, downloadPost, isAbort, isPg, num, when, type Conn, type HistoryItem, type QueryError, type QueryResult, type SavedQuery,
} from '../../lib/db'
import { Alert, Button, cn, ConfirmButton, Dialog, Empty, ErrorBox, Field, Input, Loading, Select, Tabs, toast } from '../ui'
import { BackButton, ReadOnlyTag } from './common'
import { useLoad } from './Explorer'
import { Grid } from './Grid'

const CodeEditor = lazy(() => import('./CodeEditor'))

const SQL_KEY = (id: string) => `kokpit-sql-${id}`
const limits = [100, 1000, 5000, 10000]
const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)

function readSql(id: string) {
  try { return localStorage.getItem(SQL_KEY(id)) ?? '' } catch { return '' }
}

type ErrState = { error: string; position?: number; statement?: string }

export function SqlPanel({ conn, db, schema, onDb, onSchema, onBack }: {
  conn: Conn; db: string; schema: string; onDb: (db: string) => void; onSchema: (s: string) => void; onBack: () => void
}) {
  const pg = isPg(conn.engine)
  const [text, setText] = useState(() => readSql(conn.id))
  const [maxRows, setMaxRows] = useState(1000)
  const [running, setRunning] = useState(false)
  const [results, setResults] = useState<QueryResult[] | null>(null)
  const [err, setErr] = useState<ErrState | null>(null)
  const [confirm, setConfirm] = useState<{ reasons: string[]; sql: string } | null>(null)
  const [active, setActive] = useState('0')
  const [panel, setPanel] = useState<'gecmis' | 'kayitli' | null>(null)
  const [saveOpen, setSaveOpen] = useState(false)
  const [lastSql, setLastSql] = useState('')
  const ac = useRef<AbortController | null>(null)

  const dbs = useLoad((s) => dbApi.databases(conn.id, s), [conn.id])
  const schemas = useLoad(pg && db ? (s) => dbApi.schemas(conn.id, db, s) : null, [conn.id, db, pg])
  const tables = useLoad(db && (!pg || schema) ? (s) => dbApi.tables(conn.id, db, schema || undefined, s) : null, [conn.id, db, schema])
  const tableNames = useMemo(() => (tables.data ?? []).map((t) => t.name), [tables.data])

  // Veritabanı seçili değilse bağlantının varsayılanını ya da ilk kullanıcı veritabanını seç
  useEffect(() => {
    if (db || !dbs.data?.length) return
    const pick = dbs.data.find((d) => d.name === conn.database) ?? dbs.data.find((d) => !d.system) ?? dbs.data[0]
    onDb(pick.name)
  }, [db, dbs.data, conn.database, onDb])
  useEffect(() => {
    if (!pg || schema || !schemas.data?.length) return
    onSchema(schemas.data.includes('public') ? 'public' : schemas.data[0])
  }, [pg, schema, schemas.data, onSchema])

  useEffect(() => {
    const t = window.setTimeout(() => { try { localStorage.setItem(SQL_KEY(conn.id), text) } catch { /* yoksay */ } }, 400)
    return () => window.clearTimeout(t)
  }, [text, conn.id])
  useEffect(() => () => ac.current?.abort(), [])

  const run = useCallback(async (sqlText: string, confirmed = false) => {
    const sqlTrim = sqlText.trim()
    if (!sqlTrim || !db) return
    ac.current?.abort()
    const c = new AbortController()
    ac.current = c
    setRunning(true)
    setErr(null)
    if (!confirmed) setConfirm(null)
    try {
      const r = await dbApi.query(conn.id, { db, schema: schema || undefined, sql: sqlTrim, confirm: confirmed || undefined, maxRows }, c.signal)
      if (r.needsConfirm && !confirmed) {
        setConfirm({ reasons: r.needsConfirm.reasons ?? [], sql: sqlTrim })
        return
      }
      setResults(r.results ?? [])
      setLastSql(sqlTrim)
      setActive(String(pickTab(r.results ?? [])))
    } catch (e) {
      if (isAbort(e)) { toast.ok('Sorgu iptal edildi'); return }
      const d = (e instanceof ApiError ? e.data : null) as QueryError | null
      setErr({ error: (e as Error).message, position: d?.position, statement: d?.statement })
      setResults(d?.results?.length ? d.results : null)
      setLastSql(sqlTrim)
      if (d?.results?.length) setActive(String(pickTab(d.results)))
    } finally {
      if (ac.current === c) { ac.current = null; setRunning(false) }
    }
  }, [conn.id, db, schema, maxRows])

  const runNow = useCallback(() => { if (!running) run(text) }, [run, text, running])

  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
      <div className="grid gap-1">
        <BackButton onClick={onBack} className="lg:hidden">{conn.name}</BackButton>
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="mr-auto text-lg font-semibold">SQL editörü</h2>
          {conn.readOnly && <ReadOnlyTag conn={conn} />}
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Select aria-label="Veritabanı" value={db} onChange={(e) => { onDb(e.target.value); if (pg) onSchema('') }} className="min-w-0 max-w-full flex-1 sm:flex-none sm:w-56">
          {!db && <option value="">Veritabanı seç</option>}
          {(dbs.data ?? []).map((d) => <option key={d.name} value={d.name}>{d.name}{d.system ? ' (sistem)' : ''}</option>)}
        </Select>
        {pg && schemas.data && schemas.data.length > 0 && (
          <Select aria-label="Şema" value={schema} onChange={(e) => onSchema(e.target.value)} className="min-w-0 flex-1 sm:flex-none sm:w-44">
            {schemas.data.map((s) => <option key={s} value={s}>Şema: {s}</option>)}
          </Select>
        )}
        <Select aria-label="Satır sınırı" value={maxRows} onChange={(e) => setMaxRows(Number(e.target.value))} className="w-auto">
          {limits.map((l) => <option key={l} value={l}>En çok {num(l)} satır</option>)}
        </Select>
      </div>
      {dbs.error && <ErrorBox>{dbs.error}</ErrorBox>}
      {conn.readOnly && (
        <p className="text-[13px] text-muted-foreground">{conn.roleLimited ? 'Rolün sadece görüntülemeye izin veriyor: okuma sorguları çalışır, veri değiştiren komutlar reddedilir.' : 'Sorgular salt okunur bir işlem içinde çalışır ve sonunda geri alınır; veri değiştiren komutlar reddedilir.'}</p>
      )}

      <div className="h-56 min-h-32 resize-y overflow-hidden rounded-lg border bg-background sm:h-72">
        <Suspense fallback={<div className="flex h-full items-center justify-center gap-2 text-sm text-muted-foreground"><LoaderCircle size={14} className="animate-spin" /> Editör yükleniyor</div>}>
          <CodeEditor value={text} onChange={setText} engine={conn.engine} tables={tableNames} onRun={runNow}
            placeholder={pg ? 'SELECT * FROM kullanicilar LIMIT 10;' : 'SELECT * FROM `kullanicilar` LIMIT 10;'} />
        </Suspense>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        {running ? (
          <Button variant="destructive" onClick={() => ac.current?.abort()}><Square size={14} /> Durdur</Button>
        ) : (
          <Button variant="default" onClick={runNow} disabled={!text.trim() || !db} title={`${isMac ? '⌘' : 'Ctrl'}+Enter`}>
            <Play size={14} /> Çalıştır
            <kbd className="hidden rounded border border-primary-foreground/30 px-1 text-[11px] font-sans opacity-70 sm:inline">{isMac ? '⌘' : 'Ctrl'}+Enter</kbd>
          </Button>
        )}
        {!conn.roleLimited && <Button onClick={() => setSaveOpen(true)} disabled={!text.trim()}><BookmarkPlus size={14} /> Kaydet</Button>}
        <Button variant="ghost" onClick={() => setPanel('kayitli')}><Bookmark size={14} /> Kayıtlı</Button>
        <Button variant="ghost" onClick={() => setPanel('gecmis')}><History size={14} /> Geçmiş</Button>
        {running && <span className="text-[13px] text-muted-foreground">Çalışıyor… (en çok 30 sn)</span>}
      </div>

      {err && <QueryErrorView e={err} sql={lastSql} />}
      {results && results.length === 0 && !err && <Alert tone="yesil">Sorgu çalıştı, sonuç döndürmedi.</Alert>}
      {results && results.length > 0 && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
          {results.length > 1 && (
            <div><Tabs value={active} onChange={setActive} items={results.map((r, i) => ({
              id: String(i),
              label: <span className="inline-flex items-center gap-1.5">{i + 1}. {verb(r.statement)}</span>,
            }))} /></div>
          )}
          {results[Number(active)] && <ResultView key={active} r={results[Number(active)]} conn={conn} db={db} schema={schema} />}
        </div>
      )}
      {!results && !err && !running && <Empty>Sorguyu yaz ve çalıştır. Birden çok komutu “;” ile ayırabilirsin; her biri ayrı sonuç olarak gösterilir.</Empty>}

      <Dialog open={!!confirm} onClose={() => setConfirm(null)} title="Bu sorgu için onay gerekiyor"
        description="Aşağıdaki komutlar veriyi kalıcı olarak değiştirebilir veya silebilir."
        footer={<>
          <Button onClick={() => setConfirm(null)}>Vazgeç</Button>
          <Button variant="destructive" onClick={() => { const c = confirm; setConfirm(null); if (c) run(c.sql, true) }}>Yine de çalıştır</Button>
        </>}>
        <ul className="grid gap-2 text-sm">
          {(confirm?.reasons ?? []).map((r, i) => (
            <li key={i} className="flex gap-2"><TriangleAlert size={16} className="mt-0.5 shrink-0 text-warning" /> <span>{r}</span></li>
          ))}
        </ul>
        <p className="mt-3 text-[13px] text-muted-foreground">Veritabanı: <b className="font-medium text-foreground">{db}</b>. Çalıştırılan komut işlem kayıtlarına yazılır.</p>
      </Dialog>

      <SaveDialog open={saveOpen} conn={conn} sql={text} db={db} onClose={() => setSaveOpen(false)} />
      <ListDialog kind={panel} conn={conn} onClose={() => setPanel(null)}
        onLoad={(sql, d) => { setText(sql); if (d && d !== db) { onDb(d); if (pg) onSchema('') } setPanel(null) }} />
    </div>
  )
}

// Önce satır döndüren son sonucu göster, yoksa sonuncuyu
const pickTab = (rs: QueryResult[]) => {
  for (let i = rs.length - 1; i >= 0; i--) if (rs[i].columns?.length) return i
  return Math.max(0, rs.length - 1)
}

const verb = (s: string) => {
  const m = /^\s*(?:--[^\n]*\n\s*|\/\*[\s\S]*?\*\/\s*)*([a-z]+)/i.exec(s)
  return m ? m[1].toUpperCase() : 'Komut'
}

// Konum, gönderilen SQL metninin tamamında 0 tabanlı karakter (kod noktası) sırasıdır.
function QueryErrorView({ e, sql }: { e: ErrState; sql: string }) {
  const chars = Array.from(sql)
  const pos = e.position
  const hasPos = pos != null && pos >= 0 && pos <= chars.length && sql !== ''
  let view = null
  if (hasPos) {
    const before = chars.slice(0, pos).join('')
    const line = before.split('\n').length
    const col = pos - before.lastIndexOf('\n')
    // Sadece hatalı satırı ve bir öncesini göster
    const lines = sql.split('\n')
    const from = Math.max(0, line - 2)
    const lineStart = lines.slice(0, line - 1).reduce((n, l) => n + Array.from(l).length + 1, 0)
    const cur = Array.from(lines[line - 1] ?? '')
    const i = pos - lineStart
    view = {
      line, col,
      body: <>
        {lines.slice(from, line - 1).map((l) => l + '\n').join('')}
        {cur.slice(0, i).join('')}
        <mark className="rounded-sm bg-destructive/25 text-destructive">{cur[i] ?? ' '}</mark>
        {cur.slice(i + 1).join('')}
      </>,
    }
  }
  const stmt = e.statement && e.statement.trim() !== sql.trim() ? e.statement : !hasPos ? sql : ''
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <ErrorBox><span className="inline-flex items-start gap-2"><XCircle size={16} className="mt-0.5 shrink-0" /> <span>{e.error}</span></span></ErrorBox>
      {view && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-1">
          <div className="text-xs text-muted-foreground">Hata konumu · satır {view.line}, sütun {view.col}</div>
          <pre className="max-h-48 overflow-auto rounded-lg border bg-muted/50 p-3 font-mono text-xs whitespace-pre-wrap break-all">{view.body}</pre>
        </div>
      )}
      {stmt && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-1">
          <div className="text-xs text-muted-foreground">Hatalı komut</div>
          <pre className="max-h-48 overflow-auto rounded-lg border bg-muted/50 p-3 font-mono text-xs whitespace-pre-wrap break-all">{stmt}</pre>
        </div>
      )}
    </div>
  )
}

function ResultView({ r, conn, db, schema }: { r: QueryResult; conn: Conn; db: string; schema: string }) {
  const [exporting, setExporting] = useState<string | null>(null)
  const hasRows = !!r.columns?.length
  async function exportAs(format: 'csv' | 'json') {
    setExporting(format)
    try {
      await downloadPost(`${dbApi.base(conn.id)}/export`, { db, schema: schema || undefined, sql: r.statement, format }, `sorgu.${format}`)
    } catch (e) {
      toast.err((e as Error).message)
    } finally {
      setExporting(null)
    }
  }
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-muted-foreground">
        <span className="inline-flex items-center gap-1 text-success"><CheckCircle2 size={14} /> {Math.round(r.durationMs)} ms</span>
        {hasRows && <span>{num(r.rows?.length ?? 0)} satır</span>}
        {r.affected != null && <span>{num(r.affected)} satır etkilendi</span>}
        {r.truncated && <span className="text-warning">İlk {num(r.rows?.length ?? 0)} satır gösteriliyor</span>}
        {hasRows && (
          <span className="ml-auto inline-flex gap-1">
            <Button size="sm" variant="ghost" loading={exporting === 'csv'} onClick={() => exportAs('csv')}><FileSpreadsheet size={14} /> CSV</Button>
            <Button size="sm" variant="ghost" loading={exporting === 'json'} onClick={() => exportAs('json')}><Braces size={14} /> JSON</Button>
          </span>
        )}
      </div>
      <pre className="max-h-20 overflow-auto rounded-md bg-muted/50 px-3 py-1.5 font-mono text-[11px] text-muted-foreground whitespace-pre-wrap break-all">{r.statement}</pre>
      {hasRows ? (
        r.rows && r.rows.length > 0 ? <Grid columns={r.columns!} rows={r.rows} maxH="max-h-[60vh]" /> : <Empty>Sorgu satır döndürmedi.</Empty>
      ) : r.affected == null ? <p className="text-sm text-muted-foreground">Komut çalıştı.</p> : null}
      {hasRows && r.truncated && <p className="text-xs text-muted-foreground">Tümünü almak için CSV veya JSON olarak indir (en çok 1.000.000 satır).</p>}
    </div>
  )
}

function SaveDialog({ open, conn, sql, db, onClose }: { open: boolean; conn: Conn; sql: string; db: string; onClose: () => void }) {
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  useEffect(() => { if (open) { setName(''); setErr(null) } }, [open])
  async function save() {
    setBusy(true)
    setErr(null)
    try {
      await dbApi.save(conn.id, { name: name.trim(), sql, db: db || undefined })
      toast.ok('Sorgu kaydedildi')
      onClose()
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open={open} onClose={onClose} title="Sorguyu kaydet"
      footer={<><Button onClick={onClose}>Vazgeç</Button><Button variant="default" onClick={save} loading={busy} disabled={!name.trim()}>Kaydet</Button></>}>
      <div className="grid gap-3">
        <Field label="Ad"><Input value={name} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && name.trim() && save()} placeholder="ör. Son 7 günün siparişleri" autoFocus /></Field>
        <pre className="max-h-32 overflow-auto rounded-md bg-muted/50 px-3 py-2 font-mono text-xs whitespace-pre-wrap break-all">{sql}</pre>
        {err && <ErrorBox>{err}</ErrorBox>}
      </div>
    </Dialog>
  )
}

function ListDialog({ kind, conn, onClose, onLoad }: { kind: 'gecmis' | 'kayitli' | null; conn: Conn; onClose: () => void; onLoad: (sql: string, db?: string) => void }) {
  const hist = useLoad<HistoryItem[]>(kind === 'gecmis' ? () => dbApi.history(conn.id) : null, [kind, conn.id])
  const saved = useLoad<SavedQuery[]>(kind === 'kayitli' ? () => dbApi.saved(conn.id) : null, [kind, conn.id])
  const cur = kind === 'gecmis' ? hist : saved
  async function remove(id: string) {
    try {
      await dbApi.unsave(conn.id, id)
      toast.ok('Kayıtlı sorgu silindi')
      saved.reload()
    } catch (e) {
      toast.err((e as Error).message)
    }
  }
  return (
    <Dialog open={!!kind} onClose={onClose} wide title={kind === 'gecmis' ? 'Sorgu geçmişi' : 'Kayıtlı sorgular'}
      description={kind === 'gecmis' ? 'Bu bağlantıda çalıştırılan son 100 sorgu. Yüklemek için dokun.' : 'Editöre yüklemek için dokun.'}>
      {cur.error && <ErrorBox>{cur.error}</ErrorBox>}
      {cur.loading && !cur.data && <Loading />}
      {kind === 'gecmis' && hist.data && (hist.data.length === 0 ? <Empty>Henüz sorgu çalıştırılmadı.</Empty> : (
        <ul className="grid gap-1.5">
          {hist.data.map((h, i) => (
            <li key={i}>
              <button onClick={() => onLoad(h.sql, h.db)} className="grid w-full gap-1 rounded-lg border p-2.5 text-left hover:bg-accent cursor-pointer">
                <span className="line-clamp-3 font-mono text-xs break-all whitespace-pre-wrap">{h.sql}</span>
                <span className={cn('flex flex-wrap gap-x-3 text-xs', h.ok ? 'text-muted-foreground' : 'text-destructive')}>
                  <span>{when(h.at)}</span>
                  {h.db && <span>{h.db}</span>}
                  <span>{Math.round(h.durationMs)} ms</span>
                  {!h.ok && <span className="min-w-0 truncate">Hata: {h.error}</span>}
                </span>
              </button>
            </li>
          ))}
        </ul>
      ))}
      {kind === 'kayitli' && saved.data && (saved.data.length === 0 ? <Empty>Kayıtlı sorgu yok. Editördeki sorguyu “Kaydet” ile ekleyebilirsin.</Empty> : (
        <ul className="grid gap-1.5">
          {saved.data.map((s) => (
            <li key={s.id} className="flex items-start gap-1 rounded-lg border hover:bg-accent">
              <button onClick={() => onLoad(s.sql, s.db)} className="grid min-w-0 flex-1 gap-1 p-2.5 text-left cursor-pointer">
                <span className="truncate text-sm font-medium">{s.name}</span>
                <span className="line-clamp-2 font-mono text-xs text-muted-foreground break-all whitespace-pre-wrap">{s.sql}</span>
                <span className="text-xs text-muted-foreground">{s.db ? `${s.db} · ` : ''}{when(s.createdAt)}</span>
              </button>
              {!conn.roleLimited && (
                <ConfirmButton size="icon" variant="ghost" className="m-1.5" onConfirm={() => remove(s.id)} confirmText="Sil" aria-label={`${s.name} sorgusunu sil`}>
                  <Trash2 size={14} />
                </ConfirmButton>
              )}
            </li>
          ))}
        </ul>
      ))}
    </Dialog>
  )
}
