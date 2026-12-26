// .sql / .sql.gz dosyasını bir veritabanına içe aktarma.
import { useEffect, useRef, useState } from 'react'
import { FileUp } from 'lucide-react'
import { bytes } from '../../lib/format'
import { dbApi, dumpTool, isAbort, q, uploadFile, type Conn, type DbTools, type ImportRes } from '../../lib/db'
import { Alert, Bar, Button, Dialog, ErrorBox } from '../ui'
import { Code } from './common'

const MAX = 100 * 1024 * 1024

export function ImportDialog({ conn, db, tools, onClose }: { conn: Conn; db: string | null; tools: DbTools | null; onClose: () => void }) {
  const [file, setFile] = useState<File | null>(null)
  const [ok, setOk] = useState(false)
  const [sent, setSent] = useState(0)
  const [phase, setPhase] = useState<'idle' | 'upload' | 'run' | 'done'>('idle')
  const [res, setRes] = useState<ImportRes | null>(null)
  const [err, setErr] = useState<{ msg: string; output?: string } | null>(null)
  const job = useRef<{ abort: () => void } | null>(null)
  const input = useRef<HTMLInputElement>(null)

  useEffect(() => {
    setFile(null); setOk(false); setSent(0); setPhase('idle'); setRes(null); setErr(null)
  }, [db])
  useEffect(() => () => job.current?.abort(), [])

  if (db == null) return null
  const t = dumpTool(conn.engine, tools)
  const busy = phase === 'upload' || phase === 'run'
  const badName = file && !/\.sql(\.gz)?$/i.test(file.name)
  const tooBig = file && file.size > MAX

  async function start() {
    if (!file || db == null) return
    setErr(null); setRes(null); setSent(0); setPhase('upload')
    const j = uploadFile<ImportRes>(`${dbApi.base(conn.id)}/import?${q({ db, confirm: '1' })}`, file, (s, total) => {
      setSent(s)
      if (s >= total) setPhase('run')
    })
    job.current = j
    try {
      const r = await j.done
      setRes(r)
      setPhase('done')
      if (!r.ok) setErr({ msg: 'İçe aktarma hatayla bitti. Çıktıya bak.' })
    } catch (e) {
      if (isAbort(e)) { setPhase('idle'); return }
      const d = (e as { data?: { output?: string } }).data
      setErr({ msg: (e as Error).message, output: d?.output })
      setPhase('done')
    } finally {
      job.current = null
    }
  }

  const close = () => { if (busy) { job.current?.abort() } onClose() }

  const blocked = conn.readOnly || !t.canImport

  return (
    <Dialog open onClose={close} wide title="SQL içe aktar" description={<>Dosyadaki komutlar <b className="font-medium text-foreground">{db}</b> veritabanında çalıştırılır.</>}
      footer={blocked || phase === 'done' ? <Button onClick={onClose}>Kapat</Button> : (
        <>
          <Button onClick={close}>{busy ? 'İptal et' : 'Vazgeç'}</Button>
          <Button variant="destructive" onClick={start} loading={busy} disabled={!file || !ok || !!badName || !!tooBig}>İçe aktar</Button>
        </>
      )}>
      {conn.readOnly ? (
        conn.roleLimited
          ? <Alert tone="amber" title="Yetkin yok">İçe aktarma için bu uygulamada düzenleme yetkisi gerekir.</Alert>
          : <Alert tone="amber" title="Sadece okuma">Bu bağlantı sadece okuma modunda olduğu için içe aktarma kapalı.</Alert>
      ) : !t.canImport ? (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
          <Alert tone="amber" title={`${t.client} kurulu değil`}>İçe aktarma için sunucuda {t.client} istemcisi gerekiyor. Aşağıdaki komutla kurabilirsin:</Alert>
          <Code copy wrap>{t.install}</Code>
        </div>
      ) : (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
          <Alert tone="kirmizi" title="Dikkat">
            Dosyadaki komutlar doğrudan çalışır: var olan tablolar silinip yeniden oluşturulabilir, veriler değişebilir. Bu işlem geri alınamaz.
            Başlamadan önce bu veritabanının SQL dökümünü almanı öneririz.
          </Alert>
          <input ref={input} type="file" accept=".sql,.gz,application/sql,application/gzip" className="hidden"
            onChange={(e) => { setFile(e.target.files?.[0] ?? null); setErr(null); setRes(null); setPhase('idle') }} />
          <button type="button" disabled={busy} onClick={() => input.current?.click()}
            className="flex items-center gap-3 rounded-lg border border-dashed p-4 text-left text-sm hover:bg-accent cursor-pointer disabled:opacity-50">
            <FileUp size={20} className="shrink-0 text-muted-foreground" />
            {file ? (
              <span className="min-w-0"><span className="block truncate font-medium">{file.name}</span><span className="text-muted-foreground">{bytes(file.size)}</span></span>
            ) : (
              <span><span className="block font-medium">Dosya seç</span><span className="text-muted-foreground">.sql veya .sql.gz, en çok 100 MB</span></span>
            )}
          </button>
          {badName && <ErrorBox>Sadece .sql veya .sql.gz dosyası yüklenebilir.</ErrorBox>}
          {tooBig && <ErrorBox>Dosya 100 MB sınırını aşıyor.</ErrorBox>}
          <label className="flex items-start gap-2 text-sm cursor-pointer">
            <input type="checkbox" checked={ok} onChange={(e) => setOk(e.target.checked)} disabled={busy} className="mt-0.5" />
            <span>Komutların <b className="font-medium">{db}</b> veritabanında çalışacağını ve geri alınamayacağını anladım.</span>
          </label>
          {phase === 'upload' && file && (
            <div className="grid gap-1.5 text-[13px] text-muted-foreground">
              <div className="flex justify-between"><span>Yükleniyor</span><span>{bytes(sent)} / {bytes(file.size)}</span></div>
              <Bar value={(sent / Math.max(1, file.size)) * 100} color="var(--info)" />
            </div>
          )}
          {phase === 'run' && <p className="text-[13px] text-muted-foreground">Dosya yüklendi, sunucuda çalıştırılıyor. Büyük dosyalarda bu birkaç dakika sürebilir (en çok 10 dakika).</p>}
        </div>
      )}
      {(res || err) && (
        <div className="mt-4 grid grid-cols-[minmax(0,1fr)] gap-3">
          {res?.ok && <Alert tone="yesil" title="İçe aktarma tamamlandı">Tabloları görmek için listeyi yenile.</Alert>}
          {err && <ErrorBox>{err.msg}</ErrorBox>}
          {(res?.output || err?.output) && (
            <div className="grid grid-cols-[minmax(0,1fr)] gap-1">
              <div className="text-xs text-muted-foreground">Çıktı (son 4 KB)</div>
              <Code wrap className="max-h-64">{res?.output || err?.output || ''}</Code>
            </div>
          )}
        </div>
      )}
    </Dialog>
  )
}
