// Tablo görünümü: Veri ve Yapı sekmeleri, dışa aktarma menüsü.
import { useState } from 'react'
import { Braces, Download, Eye, FileSpreadsheet, FileCode2, LoaderCircle, Table2 } from 'lucide-react'
import { dbApi, downloadPost, type Conn } from '../../lib/db'
import { Button, ErrorBox, Loading, Menu, MenuItem, Tabs, toast } from '../ui'
import { BackButton } from './common'
import { DataView } from './DataView'
import { useLoad } from './Explorer'
import { StructureView } from './StructureView'

export type TableTab = 'veri' | 'yapi'

export function TableView({ conn, db, schema, table, tab, onTab, onBack, onDump, isView }: {
  conn: Conn; db: string; schema?: string; table: string; tab: TableTab; onTab: (t: TableTab) => void
  onBack: () => void; onDump: (db: string, table?: string) => void; isView: boolean
}) {
  const st = useLoad((s) => dbApi.structure(conn.id, db, schema, table, s), [conn.id, db, schema, table])
  const [exporting, setExporting] = useState<string | null>(null)

  async function exportAs(format: 'csv' | 'json') {
    setExporting(format)
    try {
      await downloadPost(`${dbApi.base(conn.id)}/export`, { db, schema, table, format }, `${table}.${format}`)
    } catch (e) {
      toast.err((e as Error).message)
    } finally {
      setExporting(null)
    }
  }

  const Icon = isView ? Eye : Table2
  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4">
      <div className="grid gap-1">
        <BackButton onClick={onBack} className="lg:hidden">{schema ? `${db} · ${schema}` : db}</BackButton>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <Icon size={18} className="shrink-0 text-muted-foreground" />
            <h2 className="min-w-0 truncate text-lg font-semibold" title={table}>{table}</h2>
            {isView && <span className="text-xs text-muted-foreground">görünüm</span>}
          </div>
          <Menu trigger={(open) => (
            <Button size="sm" onClick={open} disabled={!!exporting}>
              {exporting ? <LoaderCircle size={14} className="animate-spin" /> : <Download size={14} />} Dışa aktar
            </Button>
          )}>
            {(close) => (
              <>
                <div className="px-2 py-1.5 text-xs text-muted-foreground">Tablonun tamamı (filtreler uygulanmaz)</div>
                <MenuItem onClick={() => { close(); exportAs('csv') }}><FileSpreadsheet size={14} /> CSV olarak indir</MenuItem>
                <MenuItem onClick={() => { close(); exportAs('json') }}><Braces size={14} /> JSON olarak indir</MenuItem>
                {!isView && <MenuItem onClick={() => { close(); onDump(db, table) }}><FileCode2 size={14} /> SQL dökümü indir</MenuItem>}
              </>
            )}
          </Menu>
        </div>
      </div>
      <div><Tabs value={tab} onChange={onTab} items={[{ id: 'veri', label: 'Veri' }, { id: 'yapi', label: 'Yapı' }]} /></div>
      {tab === 'veri' ? (
        <DataView key={`${db}.${schema}.${table}`} conn={conn} db={db} schema={schema} table={table} structure={st.data} isView={isView} />
      ) : (
        <>
          {st.error && <ErrorBox>{st.error}</ErrorBox>}
          {st.loading && !st.data && <Loading />}
          {st.data && <StructureView s={st.data} />}
        </>
      )}
    </div>
  )
}
