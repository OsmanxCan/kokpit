// Tablonun "Yapı" sekmesi: sütunlar, indeksler, yabancı anahtarlar, DDL.
import { KeyRound } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Structure } from '../../lib/db'
import { Empty, Tag } from '../ui'
import { Code } from './common'

function Section({ title, children, count }: { title: string; children: ReactNode; count?: number }) {
  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <h3 className="text-sm font-medium">{title}{count != null && <span className="ml-1.5 text-muted-foreground">{count}</span>}</h3>
      {children}
    </section>
  )
}

function T({ head, children }: { head: string[]; children: ReactNode }) {
  return (
    <div className="overflow-x-auto rounded-lg border">
      <table className="w-full min-w-max text-sm">
        <thead className="bg-muted/60 text-left text-xs text-muted-foreground">
          <tr>{head.map((h) => <th key={h} className="h-9 px-3 font-medium whitespace-nowrap">{h}</th>)}</tr>
        </thead>
        <tbody className="[&_td]:border-t [&_td]:px-3 [&_td]:py-2 [&_td]:align-top">{children}</tbody>
      </table>
    </div>
  )
}

const cols = (c: string[]) => <span className="font-mono text-xs">{c.join(', ')}</span>

export function StructureView({ s }: { s: Structure }) {
  const idx = s.indexes ?? []
  const fks = s.foreignKeys ?? []
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <Section title="Sütunlar" count={s.columns.length}>
        <T head={['Ad', 'Tür', 'Boş olabilir', 'Varsayılan', 'Ek bilgi']}>
          {s.columns.map((c) => (
            <tr key={c.name}>
              <td className="whitespace-nowrap font-medium">
                <span className="inline-flex items-center gap-1.5">{c.primary && <KeyRound size={12} className="text-warning" aria-label="Birincil anahtar" />}{c.name}</span>
              </td>
              <td className="font-mono text-xs whitespace-nowrap">{c.type}</td>
              <td>{c.nullable ? 'Evet' : <span className="text-muted-foreground">Hayır</span>}</td>
              <td className="max-w-64 break-all font-mono text-xs">{c.default == null ? <span className="text-muted-foreground">—</span> : c.default}</td>
              <td className="text-xs">
                <div className="flex flex-wrap gap-1">
                  {c.primary && <Tag tone="amber">birincil anahtar</Tag>}
                  {c.autoIncrement && <Tag>otomatik artan</Tag>}
                </div>
                {c.comment && <p className="mt-1 max-w-72 text-muted-foreground">{c.comment}</p>}
              </td>
            </tr>
          ))}
        </T>
      </Section>

      <Section title="İndeksler" count={idx.length}>
        {idx.length === 0 ? <Empty>İndeks yok.</Empty> : (
          <T head={['Ad', 'Sütunlar', 'Tür']}>
            {idx.map((i) => (
              <tr key={i.name}>
                <td className="font-mono text-xs whitespace-nowrap">{i.name}</td>
                <td>{cols(i.columns)}</td>
                <td>{i.primary ? <Tag tone="amber">birincil</Tag> : i.unique ? <Tag tone="mavi">benzersiz</Tag> : <Tag>normal</Tag>}</td>
              </tr>
            ))}
          </T>
        )}
      </Section>

      <Section title="Yabancı anahtarlar" count={fks.length}>
        {fks.length === 0 ? <Empty>Yabancı anahtar yok.</Empty> : (
          <T head={['Ad', 'Sütunlar', 'Bağlı olduğu', 'Silinince', 'Güncellenince']}>
            {fks.map((f) => (
              <tr key={f.name}>
                <td className="font-mono text-xs whitespace-nowrap">{f.name}</td>
                <td>{cols(f.columns)}</td>
                <td className="font-mono text-xs whitespace-nowrap">{f.refSchema ? `${f.refSchema}.` : ''}{f.refTable} ({f.refColumns.join(', ')})</td>
                <td className="text-xs whitespace-nowrap">{f.onDelete || '—'}</td>
                <td className="text-xs whitespace-nowrap">{f.onUpdate || '—'}</td>
              </tr>
            ))}
          </T>
        )}
      </Section>

      {s.ddl && (
        <Section title="Oluşturma komutu (DDL)">
          <Code copy className="max-h-96">{s.ddl}</Code>
        </Section>
      )}
    </div>
  )
}
