// Veritabanları: MySQL, MariaDB ve PostgreSQL bağlantıları, gezgin, veri, SQL editörü.
// Konum adres çubuğunda tutulur (?b=bağlantı&db=&sema=&tablo=&sql=1) ki geri/ileri ve yenileme çalışsın.
import { useCallback, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Database, Globe, Pencil, Plus, PlugZap, Server, SquareCode, Trash2, HardDrive, ChevronRight } from 'lucide-react'
import { api } from '../lib/api'
import { usePerm } from '../lib/me'
import { usePoll } from '../lib/hooks'
import { dbApi, dumpTool, engineLabel, type Conn, type ConnTest, type DbTools } from '../lib/db'
import { Alert, Button, Card, ConfirmButton, ErrorBox, Loading, PageHeader, toast } from '../components/ui'
import { ConnDialog, TestResult } from '../components/db/ConnDialog'
import { BackButton, EngineTag, MissingTool, ReadOnlyNote, ReadOnlyTag } from '../components/db/common'
import { DatabaseList, TableList, type DbActions } from '../components/db/Explorer'
import { ImportDialog } from '../components/db/ImportDialog'
import { SqlPanel } from '../components/db/SqlPanel'
import { TableView, type TableTab } from '../components/db/TableView'

export function Databases() {
  const conns = usePoll<Conn[]>('/api/db/connections')
  const tools = usePoll<DbTools>('/api/db/tools')
  const [params, setParams] = useSearchParams()
  const [edit, setEdit] = useState<Conn | 'new' | null>(null)
  const b = params.get('b')
  // Rol izinleri: bağlantı ekleme/düzenleme/silme "yönet", veri değiştirme "düzenle" ister (API de kontrol eder)
  const perm = usePerm('database')

  const dialog = (
    <ConnDialog open={edit !== null} conn={edit === 'new' ? null : edit} onClose={() => setEdit(null)}
      onSaved={(c) => {
        const isNew = edit === 'new'
        setEdit(null)
        conns.reload()
        if (isNew) setParams({ b: c.id })
      }} />
  )

  if (conns.loading && !conns.data) return <Loading />

  if (b) {
    const conn = conns.data?.find((c) => c.id === b)
    if (!conn) {
      return (
        <div className="grid gap-4">
          <BackButton onClick={() => setParams({})}>Bağlantılar</BackButton>
          <ErrorBox>{conns.error ?? 'Bu bağlantı bulunamadı. Silinmiş olabilir.'}</ErrorBox>
        </div>
      )
    }
    const shown = perm.edit ? conn : { ...conn, readOnly: true, roleLimited: true }
    return <>
      <Workspace key={conn.id} conn={shown} tools={tools.data} onEdit={perm.manage ? () => setEdit(conn) : undefined} />
      {dialog}
    </>
  }

  const list = conns.data ?? []
  return (
    <>
      <PageHeader title="Veritabanları" desc="MySQL, MariaDB ve PostgreSQL veritabanlarını tarayıcıdan yönet: tabloları gez, veriyi düzenle, SQL çalıştır, yedek al."
        action={list.length > 0 && perm.manage ? <Button variant="default" onClick={() => setEdit('new')}><Plus size={14} /> Bağlantı ekle</Button> : undefined} />
      {conns.error && <ErrorBox>{conns.error}</ErrorBox>}
      {list.length === 0 && !conns.error ? (perm.manage ? <Intro onAdd={() => setEdit('new')} /> : <NoConns />) : (
        <div className="grid gap-3 md:grid-cols-2 2xl:grid-cols-3">
          {list.map((c) => (
            <ConnCard key={c.id} c={c} manage={perm.manage} onOpen={() => setParams({ b: c.id })} onEdit={() => setEdit(c)} onDeleted={conns.reload} />
          ))}
        </div>
      )}
      {dialog}
    </>
  )
}

function NoConns() {
  return (
    <Card className="mx-auto w-full max-w-xl">
      <div className="grid gap-2 p-6 text-center">
        <div className="mx-auto grid size-10 place-items-center rounded-lg bg-muted"><Database size={20} /></div>
        <h2 className="text-lg font-semibold">Sana açık bir bağlantı yok</h2>
        <p className="text-sm text-muted-foreground">Rolüne henüz bir veritabanı bağlantısı tanımlanmamış. Gerekiyorsa yöneticinden eklemesini iste.</p>
      </div>
    </Card>
  )
}

function Intro({ onAdd }: { onAdd: () => void }) {
  const items = [
    { icon: HardDrive, title: 'Bu sunucu', text: 'Kokpit ile aynı sunucudaki MySQL, MariaDB veya PostgreSQL. Sunucu olarak 127.0.0.1 yazman yeterli.' },
    { icon: Server, title: 'Başka bir sunucu', text: 'Uzak bir VPS veya veritabanı sunucusu. Veritabanının dışarıdan bağlantı kabul etmesi ve güvenlik duvarında portun açık olması gerekir.' },
    { icon: Globe, title: 'Hosting veritabanı', text: 'Paylaşımlı hostingdeki veritabanı. Hosting panelindeki “Remote MySQL” listesine Kokpit sunucusunun IP adresini eklemelisin.' },
  ]
  return (
    <Card className="mx-auto w-full max-w-3xl">
      <div className="grid gap-6 p-6 sm:p-8">
        <div className="grid gap-2">
          <div className="grid size-10 place-items-center rounded-lg bg-muted"><Database size={20} /></div>
          <h2 className="text-lg font-semibold">Henüz bağlantı yok</h2>
          <p className="text-muted-foreground">
            Bir veritabanı bağlantısı ekle; tablolarını gez, satırları gör ve düzenle, SQL sorguları çalıştır, sonuçları CSV veya JSON olarak indir,
            SQL dökümü al ya da içe aktar. Şifreler sunucuda şifreli saklanır, tarayıcıya gönderilmez.
          </p>
        </div>
        <div className="grid gap-3 sm:grid-cols-3">
          {items.map((it) => (
            <div key={it.title} className="grid content-start gap-1.5 rounded-lg border p-4">
              <it.icon size={18} className="text-muted-foreground" />
              <div className="font-medium">{it.title}</div>
              <p className="text-[13px] text-muted-foreground">{it.text}</p>
            </div>
          ))}
        </div>
        <p className="text-[13px] text-muted-foreground">
          İpucu: Sadece görüntülemek istediğin veritabanları için “Sadece okuma”yı aç; o bağlantıdan hiçbir veri değiştirilemez.
        </p>
        <div><Button variant="default" onClick={onAdd}><Plus size={14} /> Bağlantı ekle</Button></div>
      </div>
    </Card>
  )
}

function ConnCard({ c, manage, onOpen, onEdit, onDeleted }: { c: Conn; manage: boolean; onOpen: () => void; onEdit: () => void; onDeleted: () => void }) {
  async function remove() {
    try {
      await api.del(`/api/db/connections/${encodeURIComponent(c.id)}`)
      toast.ok('Bağlantı silindi')
      onDeleted()
    } catch (e) {
      toast.err((e as Error).message)
    }
  }
  return (
    <Card className="flex flex-col">
      <button onClick={onOpen} className="grid gap-2 p-4 pb-3 text-left cursor-pointer rounded-t-xl hover:bg-muted/40">
        <div className="flex items-center gap-2">
          <Database size={16} className="shrink-0 text-muted-foreground" />
          <span className="min-w-0 flex-1 truncate font-medium">{c.name}</span>
          <ChevronRight size={16} className="shrink-0 text-muted-foreground" />
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <EngineTag engine={c.engine} />
          {c.readOnly && <ReadOnlyTag />}
        </div>
        <div className="grid gap-0.5 text-[13px] text-muted-foreground">
          <span className="truncate font-mono text-xs">{c.host}:{c.port}</span>
          <span className="truncate">{c.user}{c.database ? ` · ${c.database}` : ''}</span>
        </div>
      </button>
      {manage && (
        <div className="mt-auto flex items-center gap-1 border-t px-2 py-1.5">
          <Button size="sm" variant="ghost" onClick={onEdit}><Pencil size={14} /> Düzenle</Button>
          <ConfirmButton size="sm" variant="ghost" onConfirm={remove} className="ml-auto" confirmText="Silmek için tekrar dokun"><Trash2 size={14} /> Sil</ConfirmButton>
        </div>
      )}
    </Card>
  )
}

function Workspace({ conn, tools, onEdit }: { conn: Conn; tools: DbTools | null; onEdit?: () => void }) {
  const [params, setParams] = useSearchParams()
  const db = params.get('db') ?? ''
  const schema = params.get('sema') ?? ''
  const table = params.get('tablo') ?? ''
  const isView = params.get('tur') === 'gorunum'
  const sql = params.get('sql') === '1'
  const tab: TableTab = params.get('sekme') === 'yapi' ? 'yapi' : 'veri'
  const [importDb, setImportDb] = useState<string | null>(null)
  const [missing, setMissing] = useState<{ tool: string; hint: string; error?: string } | null>(null)

  // Adres parametrelerini değiştirir; boş değerleri atar.
  const go = useCallback((p: Record<string, string>, replace = false) => {
    const next: Record<string, string> = { b: conn.id }
    for (const [k, v] of Object.entries(p)) if (v) next[k] = v
    setParams(next, { replace })
  }, [conn.id, setParams])

  const cur = useMemo(() => ({ db, sema: schema, tablo: table, tur: isView ? 'gorunum' : '', sql: sql ? '1' : '', sekme: tab === 'yapi' ? 'yapi' : '' }), [db, schema, table, isView, sql, tab])

  const t = dumpTool(conn.engine, tools)
  const actions: DbActions = useMemo(() => ({
    openSql: (d) => go({ db: d, sema: d === db ? schema : '', sql: '1' }),
    dump: async (d) => {
      if (!t.canDump) return setMissing({ tool: t.dump, hint: t.install })
      // İndirmeyi tarayıcı yapar (akış olarak, belleğe almadan)
      window.location.href = dbApi.dumpUrl(conn.id, d)
    },
    importSql: (d) => setImportDb(d),
  }), [go, db, schema, t.canDump, t.dump, t.install, conn.id])

  const dumpTable = (d: string, tbl?: string) => {
    if (!t.canDump) return setMissing({ tool: t.dump, hint: t.install })
    window.location.href = dbApi.dumpUrl(conn.id, d, tbl)
  }

  const onSchema = useCallback((s: string) => go({ ...cur, sema: s, tablo: '', tur: '' }, !cur.sema), [go, cur])
  const onSqlDb = useCallback((d: string) => go({ ...cur, db: d, sema: '', tablo: '', tur: '' }, !cur.db), [go, cur])
  const onSqlSchema = useCallback((s: string) => go({ ...cur, sema: s }, true), [go, cur])

  const detail = !!table || sql
  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4">
      {/* Bağlantı başlığı */}
      <div className={detail ? 'hidden lg:grid lg:gap-2' : 'grid gap-2'}>
        <BackButton onClick={() => setParams({})}>Bağlantılar</BackButton>
        <div className="grid gap-3 sm:flex sm:items-center">
          <div className="grid min-w-0 flex-1 gap-1">
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <h1 className="min-w-0 truncate text-xl font-semibold tracking-tight">{conn.name}</h1>
              <EngineTag engine={conn.engine} />
              {conn.readOnly && <ReadOnlyTag conn={conn} />}
            </div>
            <span className="truncate font-mono text-xs text-muted-foreground">{conn.user}@{conn.host}:{conn.port}</span>
          </div>
          <div className="flex gap-2">
            <Button size="sm" variant={sql ? 'secondary' : 'outline'} onClick={() => go({ db, sema: schema, sql: '1' })}><SquareCode size={14} /> SQL editörü</Button>
            {onEdit && <Button size="sm" onClick={onEdit}><Pencil size={14} /> Düzenle</Button>}
          </div>
        </div>
      </div>

      <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 lg:grid-cols-[17rem_minmax(0,1fr)] lg:items-start xl:grid-cols-[19rem_minmax(0,1fr)]">
        {/* Gezgin: mobilde ayrıntı açıkken gizlenir */}
        <aside className={detail ? 'hidden lg:block' : 'block'}>
          <div className="rounded-xl border bg-card p-2 lg:sticky lg:top-4 lg:max-h-[calc(var(--app-h)-3rem)] lg:overflow-y-auto">
            {db ? (
              <TableList conn={conn} db={db} schema={schema} table={table} actions={actions}
                onBack={() => go({})}
                onSchema={onSchema}
                onTable={(tb) => go({ db, sema: schema, tablo: tb.name, tur: tb.type === 'view' ? 'gorunum' : '', sekme: cur.sekme })} />
            ) : (
              <DatabaseList conn={conn} actions={actions} onOpen={(d) => go({ db: d })} />
            )}
          </div>
        </aside>

        <section className={detail ? 'min-w-0' : 'hidden min-w-0 lg:block'}>
          {sql ? (
            <SqlPanel conn={conn} db={db} schema={schema} onDb={onSqlDb} onSchema={onSqlSchema} onBack={() => go({ db, sema: schema })} />
          ) : table ? (
            <TableView conn={conn} db={db} schema={schema || undefined} table={table} tab={tab} isView={isView}
              onTab={(x) => go({ ...cur, sekme: x === 'yapi' ? 'yapi' : '' }, true)}
              onBack={() => go({ db, sema: schema })} onDump={dumpTable} />
          ) : db ? (
            <DbOverview conn={conn} db={db} actions={actions} />
          ) : (
            <ConnOverview conn={conn} />
          )}
        </section>
      </div>

      <ImportDialog conn={conn} db={importDb} tools={tools} onClose={() => setImportDb(null)} />
      <MissingTool open={!!missing} onClose={() => setMissing(null)} tool={missing?.tool ?? ''} hint={missing?.hint ?? ''} error={missing?.error} />
    </div>
  )
}

function DbOverview({ conn, db, actions }: { conn: Conn; db: string; actions: DbActions }) {
  return (
    <Card>
      <div className="grid gap-4 p-6">
        <div className="grid gap-1">
          <h2 className="flex items-center gap-2 text-lg font-semibold"><Database size={18} className="text-muted-foreground" /> {db}</h2>
          <p className="text-muted-foreground">Verisini ve yapısını görmek için soldan bir tablo seç.</p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => actions.openSql(db)}><SquareCode size={14} /> SQL editöründe aç</Button>
          <Button onClick={() => actions.dump(db)}>SQL dökümü indir</Button>
          <Button onClick={() => actions.importSql(db)} disabled={conn.readOnly} title={conn.readOnly ? 'Sadece okuma modunda kapalı' : undefined}>SQL içe aktar</Button>
        </div>
        <ReadOnlyNote conn={conn} />
      </div>
    </Card>
  )
}

function ConnOverview({ conn }: { conn: Conn }) {
  const [busy, setBusy] = useState(false)
  const [res, setRes] = useState<ConnTest | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const tlsLabel = { off: 'Kapalı', prefer: 'Tercih edilir', require: 'Zorunlu', verify: 'Zorunlu, sertifika doğrulamalı' }[conn.tls]
  async function test() {
    setBusy(true); setErr(null); setRes(null)
    try { setRes(await api.post<ConnTest>('/api/db/test', { id: conn.id })) } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Card>
      <div className="grid gap-4 p-6">
        <div className="grid gap-1">
          <h2 className="text-lg font-semibold">Bağlantı</h2>
          <p className="text-muted-foreground">Soldan bir veritabanı seç. Sistem veritabanları listenin sonunda kapalı durur.</p>
        </div>
        <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 text-sm">
          <dt className="text-muted-foreground">Motor</dt><dd>{engineLabel[conn.engine]}</dd>
          <dt className="text-muted-foreground">Sunucu</dt><dd className="font-mono text-xs leading-5 break-all">{conn.host}:{conn.port}</dd>
          <dt className="text-muted-foreground">Kullanıcı</dt><dd className="font-mono text-xs leading-5 break-all">{conn.user}</dd>
          <dt className="text-muted-foreground">Veritabanı</dt><dd>{conn.database || <span className="text-muted-foreground">belirtilmedi</span>}</dd>
          <dt className="text-muted-foreground">TLS</dt><dd>{tlsLabel}</dd>
          <dt className="text-muted-foreground">Mod</dt><dd>{conn.roleLimited ? 'Sadece görüntüleme (rolün gereği)' : conn.readOnly ? 'Sadece okuma' : 'Okuma ve yazma'}</dd>
        </dl>
        <div><Button onClick={test} loading={busy}><PlugZap size={14} /> Bağlantıyı test et</Button></div>
        {res && <TestResult t={res} />}
        {err && <ErrorBox>{err}</ErrorBox>}
        {conn.tls === 'off' && !['127.0.0.1', 'localhost', '::1'].includes(conn.host) && (
          <Alert tone="amber" title="Şifresiz bağlantı">Uzak bir sunucuya TLS kapalı bağlanıyorsun; şifre ve veriler ağda açık gider. Mümkünse TLS'yi “Zorunlu” yap.</Alert>
        )}
      </div>
    </Card>
  )
}
