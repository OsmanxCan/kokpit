// Satır görüntüleme, düzenleme, ekleme ve silme penceresi.
import { useEffect, useMemo, useState } from 'react'
import { KeyRound, Trash2 } from 'lucide-react'
import { dbApi, isBin, type Cell, type ColMeta, type ColumnInfo, type Conn } from '../../lib/db'
import { Alert, Button, cn, ConfirmButton, Dialog, ErrorBox, Input, Textarea, toast } from '../ui'
import { CellView } from './Grid'

type Mode = 'value' | 'null' | 'skip'
type FieldState = { mode: Mode; text: string }

export type RowTarget = { kind: 'view' | 'edit'; row: Cell[] } | { kind: 'insert' }

export function RowDialog({ target, conn, db, schema, table, columns, info, primaryKey, canWrite, blockedReason, onClose, onDone }: {
  target: RowTarget | null; conn: Conn; db: string; schema?: string; table: string
  columns: ColMeta[]; info: ColumnInfo[]; primaryKey: string[]; canWrite: boolean; blockedReason: string
  onClose: () => void; onDone: () => void
}) {
  const [fields, setFields] = useState<Record<string, FieldState>>({})
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const meta = useMemo(() => new Map(info.map((c) => [c.name, c])), [info])
  const insert = target?.kind === 'insert'
  const editable = !!target && canWrite && target.kind !== 'view'

  useEffect(() => {
    setErr(null)
    if (!target) return
    const f: Record<string, FieldState> = {}
    columns.forEach((c, i) => {
      if (target.kind === 'insert') f[c.name] = { mode: 'skip', text: '' }
      else {
        const v = target.row[i]
        f[c.name] = v === null ? { mode: 'null', text: '' } : isBin(v) ? { mode: 'skip', text: '' } : { mode: 'value', text: v }
      }
    })
    setFields(f)
  }, [target, columns])

  if (!target) return null
  const row = target.kind === 'insert' ? null : target.row

  const original = (name: string): Cell => (row ? row[columns.findIndex((c) => c.name === name)] : null)

  const key = () => {
    const k: Record<string, Cell> = {}
    for (const p of primaryKey) k[p] = original(p)
    return k
  }

  async function save() {
    const values: Record<string, string | null> = {}
    for (const c of columns) {
      const f = fields[c.name]
      if (!f || f.mode === 'skip') continue
      const v = f.mode === 'null' ? null : f.text
      if (!insert) {
        const o = original(c.name)
        if (isBin(o)) continue
        if (o === v) continue
      }
      values[c.name] = v
    }
    if (!insert && Object.keys(values).length === 0) { toast.ok('Değişiklik yok'); onClose(); return }
    setBusy(true)
    setErr(null)
    try {
      const r = await dbApi.row(conn.id, { db, schema, table, action: insert ? 'insert' : 'update', key: insert ? undefined : key(), values })
      toast.ok(insert ? 'Satır eklendi' : `Satır güncellendi${r.affected !== 1 ? ` (${r.affected} satır etkilendi)` : ''}`)
      onDone()
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    setBusy(true)
    setErr(null)
    try {
      await dbApi.row(conn.id, { db, schema, table, action: 'delete', key: key() })
      toast.ok('Satır silindi')
      onDone()
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const title = insert ? 'Satır ekle' : editable ? 'Satırı düzenle' : 'Satır'
  return (
    <Dialog open onClose={onClose} wide title={title}
      description={insert ? `${table} tablosuna yeni satır. Boş bıraktığın alanlar veritabanının varsayılan değerini alır.` : table}
      footer={editable ? (
        <>
          {!insert && <ConfirmButton variant="outline" onConfirm={remove} disabled={busy} className="sm:mr-auto" confirmText="Silmek için tekrar dokun"><Trash2 size={14} /> Sil</ConfirmButton>}
          <Button onClick={onClose}>Vazgeç</Button>
          <Button variant="default" onClick={save} loading={busy}>{insert ? 'Ekle' : 'Kaydet'}</Button>
        </>
      ) : <Button onClick={onClose}>Kapat</Button>}
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
        {!editable && blockedReason && <Alert tone="amber">{blockedReason}</Alert>}
        {columns.map((c, i) => {
          const m = meta.get(c.name)
          const f = fields[c.name] ?? { mode: 'skip', text: '' }
          const orig = row ? row[i] : null
          const bin = isBin(orig)
          const nullable = m ? m.nullable : true
          const set = (p: Partial<FieldState>) => setFields((o) => ({ ...o, [c.name]: { ...f, ...p } }))
          const long = f.text.length > 80 || f.text.includes('\n')
          const placeholder = f.mode === 'null' ? 'NULL'
            : insert && f.mode === 'skip' ? (m?.autoIncrement ? 'otomatik' : m?.default != null ? `varsayılan: ${m.default}` : nullable ? 'varsayılan (NULL)' : 'varsayılan') : ''
          return (
            <div key={c.name} className="grid grid-cols-[minmax(0,1fr)] gap-1.5">
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
                {m?.primary && <KeyRound size={12} className="text-warning" aria-label="Birincil anahtar" />}
                <span className="font-medium break-all">{c.name}</span>
                <span className="font-mono text-xs text-muted-foreground">{c.type}</span>
                {m?.autoIncrement && <span className="text-xs text-muted-foreground">otomatik artan</span>}
                {editable && !bin && nullable && (
                  <label className="ml-auto inline-flex items-center gap-1.5 text-xs text-muted-foreground cursor-pointer">
                    <input type="checkbox" checked={f.mode === 'null'} onChange={(e) => set({ mode: e.target.checked ? 'null' : (insert ? 'skip' : 'value') })} className="accent-current" />
                    NULL
                  </label>
                )}
                {editable && insert && f.mode === 'value' && (
                  <button type="button" onClick={() => set({ mode: 'skip', text: '' })} className="text-xs text-muted-foreground underline cursor-pointer">varsayılana dön</button>
                )}
              </div>
              {!editable ? (
                <div className="max-h-48 overflow-auto rounded-md border bg-muted/40 px-3 py-2 font-mono text-xs whitespace-pre-wrap break-all"><CellView v={orig} full /></div>
              ) : bin ? (
                <p className="rounded-md border border-dashed px-3 py-2 text-xs text-muted-foreground"><CellView v={orig} /> · burada düzenlenemez</p>
              ) : long ? (
                <Textarea value={f.text} disabled={f.mode === 'null'} placeholder={placeholder} spellCheck={false}
                  onChange={(e) => set({ text: e.target.value, mode: 'value' })} className="font-mono text-xs" />
              ) : (
                <Input value={f.text} disabled={f.mode === 'null'} placeholder={placeholder} spellCheck={false} autoCapitalize="off"
                  onChange={(e) => set({ text: e.target.value, mode: 'value' })}
                  className={cn('font-mono text-xs', f.mode === 'null' && 'placeholder:italic')} />
              )}
              {m?.comment && <p className="text-xs text-muted-foreground">{m.comment}</p>}
            </div>
          )
        })}
        {err && <ErrorBox>{err}</ErrorBox>}
      </div>
    </Dialog>
  )
}
