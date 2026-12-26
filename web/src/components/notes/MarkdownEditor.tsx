// CodeMirror 6 tabanlı Markdown editörü. Büyük olduğu için notlar sayfasında ayrı parça olarak (lazy) yüklenir.
// Biçimlendirme komutları (kalın, liste, bağlantı…) araç çubuğundan editorApi üzerinden çağrılır.
import { useEffect, useRef, type MutableRefObject } from 'react'
import { minimalSetup } from 'codemirror'
import { EditorView, keymap, placeholder as cmPlaceholder, highlightActiveLine } from '@codemirror/view'
import { EditorSelection, EditorState, Prec } from '@codemirror/state'
import { HighlightStyle, syntaxHighlighting } from '@codemirror/language'
import { markdown, markdownLanguage } from '@codemirror/lang-markdown'
import { tags as t } from '@lezer/highlight'

export interface EditorApi {
  wrap: (mark: string, placeholder?: string) => void
  linePrefix: (prefix: string) => void
  link: () => void
  code: () => void
  insert: (text: string, pos?: number) => void
  focus: () => void
}

const theme = EditorView.theme({
  '&': { color: 'var(--foreground)', backgroundColor: 'transparent', height: '100%' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'inherit', lineHeight: '1.65', overflowX: 'hidden' },
  '.cm-content': { caretColor: 'var(--foreground)', padding: '12px 0 40vh' },
  '.cm-line': { padding: '0 16px' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--foreground)', borderLeftWidth: '2px' },
  '.cm-activeLine': { backgroundColor: 'transparent' },
  '&.cm-focused .cm-activeLine': { backgroundColor: 'color-mix(in oklch, var(--muted) 45%, transparent)' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, ::selection':
    { backgroundColor: 'color-mix(in oklch, var(--brand) 28%, transparent) !important' },
  '.cm-placeholder': { color: 'var(--muted-foreground)' },
})

const highlight = HighlightStyle.define([
  { tag: t.heading1, fontSize: '1.35em', fontWeight: '700' },
  { tag: t.heading2, fontSize: '1.2em', fontWeight: '650' },
  { tag: [t.heading3, t.heading4, t.heading5, t.heading6], fontWeight: '650' },
  { tag: t.strong, fontWeight: '700' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: t.strikethrough, textDecoration: 'line-through' },
  { tag: [t.link, t.url], color: 'var(--brand)' },
  { tag: t.monospace, fontFamily: 'var(--font-mono)', fontSize: '0.9em', color: 'var(--chart-3)' },
  { tag: t.quote, color: 'var(--muted-foreground)', fontStyle: 'italic' },
  { tag: [t.processingInstruction, t.meta, t.punctuation, t.contentSeparator], color: 'var(--muted-foreground)' },
  { tag: t.list, color: 'var(--muted-foreground)' },
])

export default function MarkdownEditor({ value, onChange, onFiles, apiRef, placeholder, label }: {
  value: string; onChange: (v: string) => void
  // Yapıştırılan veya bırakılan dosyalar; pos bırakılan yer
  onFiles?: (files: File[], pos?: number) => void
  apiRef?: MutableRefObject<EditorApi | null>
  placeholder?: string; label?: string
}) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView | null>(null)
  const cb = useRef({ onChange, onFiles })
  cb.current = { onChange, onFiles }

  useEffect(() => {
    const v = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc: value,
        extensions: [
          Prec.high(keymap.of([
            { key: 'Mod-b', run: () => { wrap('**', 'kalın'); return true } },
            { key: 'Mod-i', run: () => { wrap('*', 'italik'); return true } },
            { key: 'Mod-k', run: () => { link(); return true } },
          ])),
          minimalSetup,
          highlightActiveLine(),
          markdown({ base: markdownLanguage }),
          theme,
          syntaxHighlighting(highlight),
          EditorView.lineWrapping,
          EditorView.contentAttributes.of({ 'aria-label': label ?? 'Not metni', autocapitalize: 'sentences', spellcheck: 'true' }),
          cmPlaceholder(placeholder ?? ''),
          EditorView.domEventHandlers({
            paste: (e) => {
              const files = Array.from(e.clipboardData?.files ?? [])
              if (!files.length || !cb.current.onFiles) return false
              e.preventDefault()
              cb.current.onFiles(files)
              return true
            },
            drop: (e, view) => {
              const files = Array.from(e.dataTransfer?.files ?? [])
              if (!files.length || !cb.current.onFiles) return false
              e.preventDefault()
              const pos = view.posAtCoords({ x: e.clientX, y: e.clientY }) ?? undefined
              cb.current.onFiles(files, pos)
              return true
            },
          }),
          EditorView.updateListener.of((u) => { if (u.docChanged) cb.current.onChange(u.state.doc.toString()) }),
        ],
      }),
    })
    view.current = v
    return () => { v.destroy(); view.current = null }
    // Editör bir kez kurulur; dışarıdan gelen değer aşağıdaki etkiyle aktarılır
  }, [])

  // Dışarıdan gelen değer (ör. çakışmada "onların sürümünü yükle")
  useEffect(() => {
    const v = view.current
    if (v && v.state.doc.toString() !== value) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: value } })
  }, [value])

  // Seçimi işaretle sarar; zaten sarılıysa işareti kaldırır
  function wrap(mark: string, ph = 'metin') {
    const v = view.current
    if (!v) return
    const n = mark.length
    v.dispatch(v.state.changeByRange((r) => {
      const doc = v.state.doc
      const before = doc.sliceString(Math.max(0, r.from - n), r.from)
      const after = doc.sliceString(r.to, Math.min(doc.length, r.to + n))
      if (before === mark && after === mark) {
        return { changes: [{ from: r.from - n, to: r.from }, { from: r.to, to: r.to + n }], range: EditorSelection.range(r.from - n, r.to - n) }
      }
      if (r.empty) {
        return { changes: { from: r.from, insert: mark + ph + mark }, range: EditorSelection.range(r.from + n, r.from + n + ph.length) }
      }
      return { changes: [{ from: r.from, insert: mark }, { from: r.to, insert: mark }], range: EditorSelection.range(r.from + n, r.to + n) }
    }))
    v.focus()
  }

  // Seçili satırların başına ön ek ekler (hepsinde varsa kaldırır). Başlıkta diğer başlık seviyeleri değiştirilir.
  function linePrefix(prefix: string) {
    const v = view.current
    if (!v) return
    const doc = v.state.doc
    const lines = new Set<number>()
    for (const r of v.state.selection.ranges) {
      for (let l = doc.lineAt(r.from).number; l <= doc.lineAt(r.to).number; l++) lines.add(l)
    }
    const all = [...lines].map((n) => doc.line(n))
    const strip = /^(#{1,6} |[-*+] \[[ xX]\] |[-*+] |\d+\. )/
    const has = all.every((l) => l.text.startsWith(prefix))
    const changes = all.map((l) => {
      const m = l.text.match(strip)
      if (has) return { from: l.from, to: l.from + prefix.length, insert: '' }
      return { from: l.from, to: l.from + (m ? m[0].length : 0), insert: prefix }
    })
    v.dispatch({ changes })
    v.focus()
  }

  function link() {
    const v = view.current
    if (!v) return
    const r = v.state.selection.main
    const text = v.state.sliceDoc(r.from, r.to) || 'bağlantı'
    const url = 'https://'
    const ins = `[${text}](${url})`
    const start = r.from + text.length + 3
    v.dispatch({ changes: { from: r.from, to: r.to, insert: ins }, selection: EditorSelection.range(start, start + url.length) })
    v.focus()
  }

  function code() {
    const v = view.current
    if (!v) return
    const r = v.state.selection.main
    const sel = v.state.sliceDoc(r.from, r.to)
    if (!sel.includes('\n')) return wrap('`', 'kod')
    const line = v.state.doc.lineAt(r.from)
    const pre = r.from === line.from ? '' : '\n'
    v.dispatch({ changes: { from: r.from, to: r.to, insert: `${pre}\`\`\`\n${sel}\n\`\`\`\n` } })
    v.focus()
  }

  // Metni imlecin (veya verilen konumun) olduğu yere ekler; resimler kendi satırında durur
  function insert(text: string, pos?: number) {
    const v = view.current
    if (!v) return
    const r = v.state.selection.main
    const from = pos ?? r.from
    const to = pos ?? r.to
    const line = v.state.doc.lineAt(from)
    const pre = from === line.from ? '' : '\n'
    const ins = pre + text + '\n'
    v.dispatch({ changes: { from, to, insert: ins }, selection: EditorSelection.cursor(from + ins.length), scrollIntoView: true })
  }

  if (apiRef) apiRef.current = { wrap, linePrefix, link, code, insert, focus: () => view.current?.focus() }

  return <div ref={host} className="h-full min-h-0 overflow-hidden text-base lg:text-[15px] [&_.cm-editor]:h-full" />
}
