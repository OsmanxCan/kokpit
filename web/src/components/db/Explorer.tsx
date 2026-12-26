// Gezgin: veritabanları, şemalar (PostgreSQL), tablolar ve görünümler.
import { useEffect, useMemo, useRef, useState } from 'react'
import { ChevronDown, ChevronRight, Database, Download, EllipsisVertical, Eye, RefreshCw, Search, SquareCode, Table2, Upload } from 'lucide-react'
import { bytes } from '../../lib/format'
import { dbApi, isAbort, isPg, shortNum, type Conn, type DbInfo, type TableInfo } from '../../lib/db'
import { Button, cn, Empty, ErrorBox, Input, Loading, Menu, MenuItem, Select } from '../ui'
import { BackButton } from './common'

export function useLoad<T>(fn: ((s: AbortSignal) => Promise<T>) | null, deps: unknown[]) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)
  const [tick, setTick] = useState(0)
  const key = useRef('')
  useEffect(() => {
    // Başka bir kaynağa geçildiyse eski veriyi gösterme (sadece yenilemede koru)
    const k = JSON.stringify(deps)
    if (k !== key.current) { key.current = k; setData(null) }
    if (!fn) { setLoading(false); setError(null); return }
    const ac = new AbortController()
    setLoading(true)
    setError(null)
    fn(ac.signal)
      .then((d) => { setData(d) })
      .catch((e) => { if (!isAbort(e)) setError((e as Error).message) })
      .finally(() => { if (!ac.signal.aborted) setLoading(false) })
    return () => ac.abort()
  }, [...deps, tick])
  return { data, error, loading, reload: () => setTick((t) => t + 1) }
}

export interface DbActions {
  openSql: (db: string) => void
  dump: (db: string) => void
  importSql: (db: string) => void
}

function DbMenu({ conn, db, actions }: { conn: Conn; db: string; actions: DbActions }) {
  return (
    <Menu trigger={(open) => (
      <button onClick={(e) => { e.stopPropagation(); open() }} aria-label={`${db} işlemleri`}
        className="inline-flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
        <EllipsisVertical size={16} />
      </button>
    )}>
      {(close) => (
        <>
          <MenuItem onClick={() => { close(); actions.openSql(db) }}><SquareCode size={14} /> SQL editöründe aç</MenuItem>
          <MenuItem onClick={() => { close(); actions.dump(db) }}><Download size={14} /> SQL dökümü indir</MenuItem>
          <MenuItem onClick={() => { close(); actions.importSql(db) }}>
            <Upload size={14} /> SQL içe aktar{conn.readOnly && <span className="ml-auto text-xs text-muted-foreground">kapalı</span>}
          </MenuItem>
        </>
      )}
    </Menu>
  )
}

function DbRow({ conn, d, onOpen, actions }: { conn: Conn; d: DbInfo; onOpen: () => void; actions: DbActions }) {
  return (
    <div className="group flex items-center gap-1 rounded-md hover:bg-accent">
      <button onClick={onOpen} className="flex min-w-0 flex-1 items-center gap-2 px-2 py-2 text-left text-sm cursor-pointer">
        <Database size={15} className="shrink-0 text-muted-foreground" />
        <span className="truncate font-medium">{d.name}</span>
        {d.sizeBytes != null && <span className="ml-auto shrink-0 text-xs text-muted-foreground">{bytes(d.sizeBytes)}</span>}
      </button>
      <DbMenu conn={conn} db={d.name} actions={actions} />
    </div>
  )
}

export function DatabaseList({ conn, onOpen, actions }: { conn: Conn; onOpen: (db: string) => void; actions: DbActions }) {
  const dbs = useLoad((s) => dbApi.databases(conn.id, s), [conn.id])
  const [showSys, setShowSys] = useState(false)
  const user = (dbs.data ?? []).filter((d) => !d.system)
  const sys = (dbs.data ?? []).filter((d) => d.system)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <div className="flex items-center justify-between gap-2 px-1">
        <h2 className="text-sm font-medium text-muted-foreground">Veritabanları</h2>
        <Button size="icon" variant="ghost" onClick={dbs.reload} title="Yenile" aria-label="Yenile"><RefreshCw size={14} className={dbs.loading ? 'animate-spin' : ''} /></Button>
      </div>
      {dbs.error && <ErrorBox>{dbs.error}</ErrorBox>}
      {dbs.loading && !dbs.data && <Loading />}
      {dbs.data && user.length === 0 && sys.length === 0 && <Empty>Bu kullanıcının görebildiği bir veritabanı yok.</Empty>}
      {dbs.data && user.length === 0 && sys.length > 0 && <p className="px-2 text-sm text-muted-foreground">Sadece sistem veritabanları var.</p>}
      <div className="grid gap-0.5">
        {user.map((d) => <DbRow key={d.name} conn={conn} d={d} onOpen={() => onOpen(d.name)} actions={actions} />)}
      </div>
      {sys.length > 0 && (
        <div className="grid gap-0.5">
          <button onClick={() => setShowSys(!showSys)} className="flex items-center gap-1 px-2 py-1.5 text-xs text-muted-foreground hover:text-foreground cursor-pointer">
            {showSys ? <ChevronDown size={14} /> : <ChevronRight size={14} />} Sistem veritabanları ({sys.length})
          </button>
          {showSys && sys.map((d) => <DbRow key={d.name} conn={conn} d={d} onOpen={() => onOpen(d.name)} actions={actions} />)}
        </div>
      )}
    </div>
  )
}

export function TableList({ conn, db, schema, table, onBack, onSchema, onTable, actions }: {
  conn: Conn; db: string; schema: string; table: string
  onBack: () => void; onSchema: (s: string) => void; onTable: (t: TableInfo) => void; actions: DbActions
}) {
  const pg = isPg(conn.engine)
  const schemas = useLoad(pg ? (s) => dbApi.schemas(conn.id, db, s) : null, [conn.id, db, pg])
  // PostgreSQL'de şema seçilmeden tablo listesi istenmez
  const waitSchema = pg && !schema
  const tables = useLoad(waitSchema ? null : (s) => dbApi.tables(conn.id, db, schema || undefined, s), [conn.id, db, schema, waitSchema])
  const [search, setSearch] = useState('')
  useEffect(() => setSearch(''), [db, schema])

  useEffect(() => {
    if (!pg || schema || !schemas.data) return
    const list = schemas.data
    if (list.length) onSchema(list.includes('public') ? 'public' : list[0])
  }, [pg, schema, schemas.data, onSchema])

  const list = useMemo(() => {
    const s = search.trim().toLocaleLowerCase('tr')
    return (tables.data ?? []).filter((t) => !s || t.name.toLocaleLowerCase('tr').includes(s))
  }, [tables.data, search])

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <div className="flex items-center gap-1">
        <BackButton onClick={onBack}>Veritabanları</BackButton>
      </div>
      <div className="flex items-center gap-2 px-1">
        <Database size={16} className="shrink-0 text-muted-foreground" />
        <h2 className="min-w-0 flex-1 truncate font-semibold" title={db}>{db}</h2>
        <Button size="icon" variant="ghost" onClick={tables.reload} title="Yenile" aria-label="Yenile"><RefreshCw size={14} className={tables.loading ? 'animate-spin' : ''} /></Button>
        <DbMenu conn={conn} db={db} actions={actions} />
      </div>
      {pg && (
        <div className="grid gap-1 px-1">
          {schemas.error && <ErrorBox>{schemas.error}</ErrorBox>}
          {schemas.data && schemas.data.length > 0 && (
            <Select aria-label="Şema" value={schema} onChange={(e) => onSchema(e.target.value)} className="w-full">
              {schemas.data.map((s) => <option key={s} value={s}>Şema: {s}</option>)}
            </Select>
          )}
          {schemas.data && schemas.data.length === 0 && <p className="text-sm text-muted-foreground">Bu veritabanında şema bulunamadı.</p>}
        </div>
      )}
      <div className="relative px-1">
        <Search size={14} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-muted-foreground" />
        <Input type="search" value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Tablo ara" className="pl-8" aria-label="Tablo ara" />
      </div>
      {tables.error && <ErrorBox>{tables.error}</ErrorBox>}
      {(tables.loading && !tables.data) || (waitSchema && schemas.loading) ? <Loading /> : null}
      {tables.data && tables.data.length === 0 && <Empty>Bu {pg ? 'şemada' : 'veritabanında'} tablo yok.</Empty>}
      {tables.data && tables.data.length > 0 && list.length === 0 && <Empty>“{search}” ile eşleşen tablo yok.</Empty>}
      <div className="grid gap-0.5">
        {list.map((t) => {
          const Icon = t.type === 'view' ? Eye : Table2
          const active = t.name === table
          return (
            <button key={`${t.schema ?? ''}.${t.name}`} onClick={() => onTable(t)}
              className={cn('flex min-w-0 items-center gap-2 rounded-md px-2 py-2 text-left text-sm cursor-pointer', active ? 'bg-accent font-medium' : 'hover:bg-accent')}>
              <Icon size={15} className="shrink-0 text-muted-foreground" aria-label={t.type === 'view' ? 'Görünüm' : 'Tablo'} />
              <span className="min-w-0 flex-1 truncate">{t.name}</span>
              <span className="shrink-0 text-right text-xs leading-tight text-muted-foreground">
                {t.type === 'view' ? 'görünüm' : t.rows != null ? `~${shortNum(t.rows)} satır` : ''}
                {t.sizeBytes != null && t.type !== 'view' && <span className="block">{bytes(t.sizeBytes)}</span>}
              </span>
            </button>
          )
        })}
      </div>
      {tables.data && tables.data.length > 0 && (
        <p className="px-2 text-xs text-muted-foreground">Satır sayıları tahminidir.</p>
      )}
    </div>
  )
}
