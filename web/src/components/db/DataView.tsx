// Tablonun "Veri" sekmesi: sayfalı satırlar, sıralama, filtre, satır işlemleri.
import { useEffect, useMemo, useState } from 'react'
import { ChevronLeft, ChevronRight, Filter as FilterIcon, Plus, RefreshCw, X } from 'lucide-react'
import { dbApi, isAbort, num, type ColMeta, type Conn, type Filter, type FilterOp, type RowsRes, type Sort, type Structure } from '../../lib/db'
import { Button, Empty, ErrorBox, Input, Loading, Select } from '../ui'
import { Grid } from './Grid'
import { RowDialog, type RowTarget } from './RowDialog'

const ops: { id: FilterOp; label: string }[] = [
  { id: '=', label: '= eşit' },
  { id: '!=', label: '≠ eşit değil' },
  { id: '<', label: '< küçük' },
  { id: '>', label: '> büyük' },
  { id: '<=', label: '≤ küçük veya eşit' },
  { id: '>=', label: '≥ büyük veya eşit' },
  { id: 'like', label: 'içerir (LIKE)' },
  { id: 'null', label: 'NULL' },
  { id: 'notnull', label: 'NULL değil' },
]
const noValue = (op: FilterOp) => op === 'null' || op === 'notnull'
const sizes = [25, 50, 100, 200, 500]
const SIZE_KEY = 'kokpit-db-sayfa'

function readSize() {
  try { const n = Number(localStorage.getItem(SIZE_KEY)); return sizes.includes(n) ? n : 50 } catch { return 50 }
}

export function DataView({ conn, db, schema, table, structure, isView }: {
  conn: Conn; db: string; schema?: string; table: string; structure: Structure | null; isView: boolean
}) {
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(readSize)
  const [sort, setSort] = useState<Sort | null>(null)
  const [filters, setFilters] = useState<Filter[]>([])
  const [draft, setDraft] = useState<Filter[]>([])
  const [showFilters, setShowFilters] = useState(false)
  const [data, setData] = useState<RowsRes | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [tick, setTick] = useState(0)
  const [target, setTarget] = useState<RowTarget | null>(null)

  useEffect(() => {
    const ac = new AbortController()
    setLoading(true)
    setError(null)
    dbApi.rows(conn.id, { db, schema, table, page, pageSize, sort: sort ?? undefined, filters: filters.length ? filters : undefined }, ac.signal)
      .then((d) => setData(d))
      .catch((e) => { if (!isAbort(e)) setError((e as Error).message) })
      .finally(() => { if (!ac.signal.aborted) setLoading(false) })
    return () => ac.abort()
  }, [conn.id, db, schema, table, page, pageSize, sort, filters, tick])

  const columns: ColMeta[] = useMemo(() => {
    if (data?.columns?.length) return data.columns
    return (structure?.columns ?? []).map((c) => ({ name: c.name, type: c.type }))
  }, [data, structure])

  const pk = data ? data.primaryKey ?? [] : structure?.primaryKey ?? []
  const blockedReason = conn.roleLimited
    ? 'Rolün bu uygulamada sadece görüntülemeye izin verdiği için satırlar değiştirilemez.'
    : conn.readOnly
    ? 'Bu bağlantı sadece okuma modunda olduğu için satırlar değiştirilemez.'
    : isView ? 'Bu bir görünüm (view); satırlar burada değiştirilemez.'
    : pk.length === 0 ? 'Bu tablonun birincil anahtarı yok. Satırları güvenle seçebilmek için düzenleme ve silme kapalı; gerekirse SQL editörünü kullan.'
    : ''
  const canWrite = !blockedReason
  const canInsert = !conn.readOnly && !isView

  const total = data?.total ?? 0
  const pages = Math.max(1, Math.ceil(total / pageSize))

  const toggleSort = (col: string) => {
    setPage(1)
    setSort((s) => (s?.column !== col ? { column: col, desc: false } : !s.desc ? { column: col, desc: true } : null))
  }

  const firstCol = columns[0]?.name ?? ''
  const applyFilters = () => {
    setFilters(draft.filter((f) => f.column && (noValue(f.op) || (f.value ?? '') !== '')).map((f) => (noValue(f.op) ? { column: f.column, op: f.op } : f)))
    setPage(1)
  }

  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" onClick={() => { if (!showFilters && draft.length === 0) setDraft([{ column: firstCol, op: '=', value: '' }]); setShowFilters(!showFilters) }}>
          <FilterIcon size={14} /> Filtre{filters.length > 0 && <span className="rounded bg-primary px-1.5 text-[11px] text-primary-foreground">{filters.length}</span>}
        </Button>
        {canInsert && <Button size="sm" onClick={() => setTarget({ kind: 'insert' })} disabled={!columns.length}><Plus size={14} /> Satır ekle</Button>}
        <Button size="icon" variant="ghost" onClick={() => setTick((t) => t + 1)} title="Yenile" aria-label="Yenile"><RefreshCw size={14} className={loading ? 'animate-spin' : ''} /></Button>
        <label className="ml-auto flex items-center gap-2 text-[13px] text-muted-foreground">
          Sayfa başına
          <Select value={pageSize} onChange={(e) => { const n = Number(e.target.value); setPageSize(n); setPage(1); try { localStorage.setItem(SIZE_KEY, String(n)) } catch { /* yoksay */ } }} className="h-8">
            {sizes.map((s) => <option key={s} value={s}>{s}</option>)}
          </Select>
        </label>
      </div>

      {showFilters && (
        <div className="grid gap-2 rounded-lg border p-3">
          {draft.map((f, i) => {
            const set = (p: Partial<Filter>) => setDraft((d) => d.map((x, j) => (j === i ? { ...x, ...p } : x)))
            return (
              <div key={i} className="grid grid-cols-[1fr_auto] gap-2 sm:grid-cols-[minmax(0,12rem)_minmax(0,11rem)_1fr_auto]">
                <Select aria-label="Sütun" value={f.column} onChange={(e) => set({ column: e.target.value })} className="min-w-0 w-full">
                  {columns.map((c) => <option key={c.name} value={c.name}>{c.name}</option>)}
                </Select>
                <Button size="icon" variant="ghost" className="sm:order-last" onClick={() => setDraft((d) => d.filter((_, j) => j !== i))} aria-label="Filtreyi kaldır"><X size={14} /></Button>
                <Select aria-label="Koşul" value={f.op} onChange={(e) => set({ op: e.target.value as FilterOp })} className="min-w-0 w-full">
                  {ops.map((o) => <option key={o.id} value={o.id}>{o.label}</option>)}
                </Select>
                {!noValue(f.op) ? (
                  <Input aria-label="Değer" value={f.value ?? ''} onChange={(e) => set({ value: e.target.value })}
                    onKeyDown={(e) => e.key === 'Enter' && applyFilters()}
                    placeholder={f.op === 'like' ? 'ör. %ahmet%' : 'Değer'} className="font-mono text-xs" spellCheck={false} autoCapitalize="off" />
                ) : <span className="hidden sm:block" />}
              </div>
            )
          })}
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="ghost" onClick={() => setDraft((d) => [...d, { column: firstCol, op: '=', value: '' }])}><Plus size={14} /> Koşul ekle</Button>
            <span className="text-xs text-muted-foreground">Koşulların hepsi birlikte uygulanır (VE).</span>
            <div className="ml-auto flex gap-2">
              {filters.length > 0 && <Button size="sm" variant="ghost" onClick={() => { setDraft([]); setFilters([]); setPage(1) }}>Temizle</Button>}
              <Button size="sm" variant="default" onClick={applyFilters}>Uygula</Button>
            </div>
          </div>
        </div>
      )}

      {!canWrite && <p className="text-[13px] text-muted-foreground">{blockedReason}{!conn.readOnly && !isView && ' Yeni satır eklemek yine mümkün.'}</p>}
      {canWrite && data && data.rows.length > 0 && <p className="text-[13px] text-muted-foreground">Düzenlemek veya silmek için satıra dokun.</p>}

      {error && <ErrorBox>{error}</ErrorBox>}
      {loading && !data && <Loading />}
      {data && (
        data.rows.length === 0 ? (
          <Empty>{filters.length ? 'Filtreye uyan satır yok.' : 'Bu tablo boş.'}</Empty>
        ) : (
          <div className={loading ? 'opacity-60 transition-opacity' : ''}>
            <Grid columns={columns} rows={data.rows} sort={sort} onSort={toggleSort} primaryKey={pk}
              onRowClick={(i) => setTarget({ kind: canWrite ? 'edit' : 'view', row: data.rows[i] })}
              startIndex={(page - 1) * pageSize} />
          </div>
        )
      )}

      {data && (
        <div className="flex flex-wrap items-center gap-2 text-[13px] text-muted-foreground">
          <span>
            {data.totalEstimated ? 'Yaklaşık ' : 'Toplam '}{num(total)} satır
            {data.totalEstimated && <span title="Büyük tablolarda satır sayısı veritabanının tahmininden alınır"> (yaklaşık)</span>}
          </span>
          <div className="ml-auto flex items-center gap-1">
            <Button size="icon" variant="ghost" disabled={page <= 1 || loading} onClick={() => setPage((p) => p - 1)} aria-label="Önceki sayfa"><ChevronLeft size={16} /></Button>
            <span className="min-w-20 text-center">Sayfa {num(page)} / {data.totalEstimated ? '~' : ''}{num(pages)}</span>
            <Button size="icon" variant="ghost" disabled={loading || (data.totalEstimated ? data.rows.length < pageSize : page >= pages)} onClick={() => setPage((p) => p + 1)} aria-label="Sonraki sayfa"><ChevronRight size={16} /></Button>
          </div>
        </div>
      )}

      <RowDialog target={target} conn={conn} db={db} schema={schema} table={table} columns={columns}
        info={structure?.columns ?? []} primaryKey={pk} canWrite={canWrite || target?.kind === 'insert'} blockedReason={blockedReason}
        onClose={() => setTarget(null)} onDone={() => { setTarget(null); setTick((t) => t + 1) }} />
    </div>
  )
}
