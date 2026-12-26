// Sonuç tablosu: yapışkan başlık, yatay kaydırma, eş aralıklı değerler.
import { ArrowDown, ArrowUp, KeyRound } from 'lucide-react'
import { cn } from '../ui'
import { isBin, num, type Cell, type ColMeta, type Sort } from '../../lib/db'

export function CellView({ v, full }: { v: Cell; full?: boolean }) {
  if (v === null) return <span className="rounded bg-muted px-1 text-[11px] font-sans font-medium italic text-muted-foreground">NULL</span>
  if (isBin(v)) return <span className="text-info">binary ({num(v.size)} bayt)</span>
  if (v === '') return <span className="text-muted-foreground/60 font-sans italic text-[11px]">boş</span>
  if (full) return <>{v}</>
  return <>{v.length > 200 ? v.slice(0, 200) + '…' : v}</>
}

export const cellTitle = (v: Cell) => (v === null ? 'NULL' : isBin(v) ? `binary (${v.size} bayt)` : v.length > 60 ? v.slice(0, 2000) : undefined)

export function Grid({ columns, rows, sort, onSort, onRowClick, primaryKey, maxH = 'max-h-[65vh]', startIndex = 0 }: {
  columns: ColMeta[]; rows: Cell[][]; sort?: Sort | null; onSort?: (col: string) => void
  onRowClick?: (i: number) => void; primaryKey?: string[] | null; maxH?: string; startIndex?: number
}) {
  const pk = new Set(primaryKey ?? [])
  return (
    <div className={cn('relative w-full overflow-auto rounded-lg border', maxH)}>
      <table className="w-max min-w-full border-separate border-spacing-0 text-xs">
        <thead>
          <tr>
            <th className="sticky top-0 left-0 z-20 h-9 w-10 border-b border-r bg-muted px-2 text-right font-medium text-muted-foreground">#</th>
            {columns.map((c) => {
              const active = sort?.column === c.name
              return (
                <th key={c.name} className="sticky top-0 z-10 h-9 border-b bg-muted p-0 text-left font-medium whitespace-nowrap">
                  <button
                    type="button"
                    disabled={!onSort}
                    onClick={() => onSort?.(c.name)}
                    title={onSort ? `${c.name} sütununa göre sırala` : undefined}
                    className={cn('flex h-9 w-full items-center gap-1.5 px-3 text-left', onSort && 'cursor-pointer hover:bg-accent')}
                  >
                    {pk.has(c.name) && <KeyRound size={11} className="text-warning" aria-label="Birincil anahtar" />}
                    <span className="text-foreground">{c.name}</span>
                    <span className="font-normal text-muted-foreground">{c.type}</span>
                    {active && (sort!.desc ? <ArrowDown size={12} /> : <ArrowUp size={12} />)}
                  </button>
                </th>
              )
            })}
          </tr>
        </thead>
        <tbody className="font-mono">
          {rows.map((r, i) => (
            <tr key={i} onClick={onRowClick ? () => onRowClick(i) : undefined}
              className={cn('group', onRowClick && 'cursor-pointer')}>
              <td className="sticky left-0 border-b border-r bg-background px-2 py-1.5 text-right font-sans text-muted-foreground group-hover:bg-muted">{startIndex + i + 1}</td>
              {r.map((v, j) => (
                <td key={j} title={cellTitle(v)} className="max-w-[22rem] truncate border-b px-3 py-1.5 whitespace-nowrap group-hover:bg-muted/60">
                  <CellView v={v} />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
