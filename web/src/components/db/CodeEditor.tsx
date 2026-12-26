// CodeMirror 6 tabanlı SQL editörü. Büyük olduğu için ayrı parça olarak (lazy) yüklenir.
import { useEffect, useRef } from 'react'
import { basicSetup, EditorView } from 'codemirror'
import { Compartment, EditorState, Prec } from '@codemirror/state'
import { keymap, placeholder as cmPlaceholder } from '@codemirror/view'
import { closeCompletion } from '@codemirror/autocomplete'
import { HighlightStyle, syntaxHighlighting } from '@codemirror/language'
import { tags as t } from '@lezer/highlight'
import { MariaSQL, MySQL, PostgreSQL, sql } from '@codemirror/lang-sql'
import type { Engine } from '../../lib/db'

// Renkler tema değişkenlerinden gelir; açık/koyu temaya kendiliğinden uyar.
const theme = EditorView.theme({
  '&': { color: 'var(--foreground)', backgroundColor: 'transparent', fontSize: '13px', height: '100%' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '1.6' },
  '.cm-content': { caretColor: 'var(--foreground)', padding: '8px 0' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--foreground)' },
  '.cm-gutters': { backgroundColor: 'transparent', color: 'var(--muted-foreground)', border: 'none', borderRight: '1px solid var(--border)' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in oklch, var(--muted) 60%, transparent)' },
  '.cm-activeLineGutter': { backgroundColor: 'transparent', color: 'var(--foreground)' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, ::selection':
    { backgroundColor: 'color-mix(in oklch, var(--brand) 28%, transparent) !important' },
  '.cm-selectionMatch': { backgroundColor: 'color-mix(in oklch, var(--brand) 15%, transparent)' },
  '.cm-matchingBracket': { backgroundColor: 'color-mix(in oklch, var(--info) 20%, transparent)', outline: 'none' },
  '.cm-placeholder': { color: 'var(--muted-foreground)' },
  '.cm-tooltip': { backgroundColor: 'var(--popover)', color: 'var(--foreground)', border: '1px solid var(--border)', borderRadius: '8px', overflow: 'hidden' },
  '.cm-tooltip-autocomplete > ul > li[aria-selected]': { backgroundColor: 'var(--accent)', color: 'var(--foreground)' },
  '.cm-panels': { backgroundColor: 'var(--popover)', color: 'var(--foreground)' },
  '.cm-foldPlaceholder': { backgroundColor: 'var(--muted)', border: 'none', color: 'var(--muted-foreground)' },
})

const highlight = HighlightStyle.define([
  { tag: [t.keyword, t.operatorKeyword, t.modifier], color: 'var(--info)', fontWeight: '500' },
  { tag: [t.string, t.special(t.string)], color: 'var(--success)' },
  { tag: [t.number, t.bool, t.null], color: 'var(--chart-1)' },
  { tag: [t.lineComment, t.blockComment, t.comment], color: 'var(--muted-foreground)', fontStyle: 'italic' },
  { tag: [t.typeName, t.standard(t.name)], color: 'var(--chart-3)' },
  { tag: [t.special(t.name), t.propertyName], color: 'var(--warning)' },
  { tag: [t.operator, t.punctuation, t.bracket], color: 'var(--muted-foreground)' },
])

const dialect = (e: Engine) => (e === 'postgres' ? PostgreSQL : e === 'mariadb' ? MariaSQL : MySQL)

export default function CodeEditor({ value, onChange, engine, tables, onRun, placeholder }: {
  value: string; onChange: (v: string) => void; engine: Engine; tables: string[]; onRun: () => void; placeholder?: string
}) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView | null>(null)
  const lang = useRef(new Compartment())
  const cb = useRef({ onChange, onRun })
  cb.current = { onChange, onRun }

  useEffect(() => {
    const v = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc: value,
        extensions: [
          Prec.highest(keymap.of([{ key: 'Mod-Enter', preventDefault: true, run: (view) => { closeCompletion(view); cb.current.onRun(); return true } }])),
          // odak editörden çıkınca (ör. Çalıştır butonu, onay penceresi) tamamlama kutusu açık kalmasın
          EditorView.domEventHandlers({ blur: (_e, view) => { closeCompletion(view) } }),
          basicSetup,
          lang.current.of(sql({ dialect: dialect(engine), schema: tables, upperCaseKeywords: true })),
          theme,
          syntaxHighlighting(highlight),
          EditorView.lineWrapping,
          EditorView.contentAttributes.of({ 'aria-label': 'SQL sorgusu', autocapitalize: 'off', autocorrect: 'off', spellcheck: 'false' }),
          cmPlaceholder(placeholder ?? ''),
          EditorView.updateListener.of((u) => { if (u.docChanged) cb.current.onChange(u.state.doc.toString()) }),
        ],
      }),
    })
    view.current = v
    return () => { v.destroy(); view.current = null }
    // Editör bir kez kurulur; değişiklikler aşağıdaki etkilerle aktarılır
  }, [])

  useEffect(() => {
    view.current?.dispatch({ effects: lang.current.reconfigure(sql({ dialect: dialect(engine), schema: tables, upperCaseKeywords: true })) })
  }, [engine, tables])

  // Dışarıdan gelen değer (geçmişten yükleme vb.)
  useEffect(() => {
    const v = view.current
    if (v && v.state.doc.toString() !== value) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: value } })
  }, [value])

  return <div ref={host} className="h-full min-h-0 overflow-hidden [&_.cm-editor]:h-full" />
}
