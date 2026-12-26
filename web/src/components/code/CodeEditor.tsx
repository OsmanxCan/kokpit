// Genel amaçlı CodeMirror 6 kod editörü (Kod uygulaması ve sunucu dosya gezgini).
// Büyük olduğu için ayrı parça olarak (lazy) yüklenir; dil desteği dosya adına göre @codemirror/language-data'dan,
// yalnızca gerektiğinde ayrıca indirilir.
// Birden fazla belge (sekme) tek editörde tutulur: her belgenin kendi durumu (geri alma geçmişi, imleç) docKey ile saklanır.
import { useEffect, useRef, type MutableRefObject } from 'react'
import { basicSetup, EditorView } from 'codemirror'
import { Compartment, EditorState, Prec, type Extension } from '@codemirror/state'
import { keymap } from '@codemirror/view'
import { HighlightStyle, syntaxHighlighting, type LanguageSupport } from '@codemirror/language'
import { openSearchPanel, closeSearchPanel, searchPanelOpen } from '@codemirror/search'
import { indentWithTab } from '@codemirror/commands'
import { tags as t } from '@lezer/highlight'

export interface CodeEditorApi {
  /** Belgenin şu anki metni (docKey verilmezse açık olan) */
  getText: (docKey?: string) => string | undefined
  /** Saklanan bir belgeyi unut (sekme kapandı) */
  forget: (docKey: string) => void
  /** Açık belgeyi verilen metinle sıfırla (ör. "sunucudakini yükle") */
  reset: (text: string) => void
  toggleSearch: () => void
  focus: () => void
}

const theme = EditorView.theme({
  '&': { color: 'var(--foreground)', backgroundColor: 'transparent', fontSize: '13px', height: '100%' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '1.6' },
  '.cm-content': { caretColor: 'var(--foreground)', padding: '8px 0 30vh' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--foreground)' },
  '.cm-gutters': { backgroundColor: 'var(--cm-surface, var(--background))', color: 'var(--muted-foreground)', border: 'none', borderRight: '1px solid var(--border)' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in oklch, var(--muted) 60%, transparent)' },
  '.cm-activeLineGutter': { backgroundColor: 'transparent', color: 'var(--foreground)' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, ::selection':
    { backgroundColor: 'color-mix(in oklch, var(--brand) 28%, transparent) !important' },
  '.cm-selectionMatch': { backgroundColor: 'color-mix(in oklch, var(--brand) 15%, transparent)' },
  '.cm-searchMatch': { backgroundColor: 'color-mix(in oklch, var(--warning) 25%, transparent)', outline: '1px solid color-mix(in oklch, var(--warning) 50%, transparent)' },
  '.cm-searchMatch.cm-searchMatch-selected': { backgroundColor: 'color-mix(in oklch, var(--warning) 50%, transparent)' },
  '.cm-matchingBracket': { backgroundColor: 'color-mix(in oklch, var(--info) 20%, transparent)', outline: 'none' },
  '.cm-tooltip': { backgroundColor: 'var(--popover)', color: 'var(--foreground)', border: '1px solid var(--border)', borderRadius: '8px', overflow: 'hidden' },
  '.cm-tooltip-autocomplete > ul > li[aria-selected]': { backgroundColor: 'var(--accent)', color: 'var(--foreground)' },
  '.cm-panels': { backgroundColor: 'var(--popover)', color: 'var(--foreground)' },
  '.cm-panels.cm-panels-top': { borderBottom: '1px solid var(--border)' },
  '.cm-panels.cm-panels-bottom': { borderTop: '1px solid var(--border)' },
  '.cm-panel.cm-search': { padding: '6px 28px 6px 8px', fontFamily: 'inherit', fontSize: '13px', display: 'flex', flexWrap: 'wrap', gap: '4px', alignItems: 'center' },
  '.cm-panel.cm-search input, .cm-panel.cm-search button': { fontSize: '13px', borderRadius: '6px', margin: '0' },
  '.cm-panel.cm-search input[type=checkbox]': { marginRight: '3px' },
  '.cm-panel.cm-search label': { fontSize: '12px', display: 'inline-flex', alignItems: 'center', marginRight: '6px' },
  '.cm-textfield': { border: '1px solid var(--input)', backgroundColor: 'transparent', color: 'var(--foreground)', padding: '4px 8px', minHeight: '30px' },
  '.cm-button': { border: '1px solid var(--border)', backgroundImage: 'none', backgroundColor: 'var(--background)', color: 'var(--foreground)', padding: '4px 8px', minHeight: '30px' },
  '.cm-panel.cm-search [name=close]': { fontSize: '18px', top: '6px', right: '6px', color: 'var(--muted-foreground)' },
  '.cm-foldPlaceholder': { backgroundColor: 'var(--muted)', border: 'none', color: 'var(--muted-foreground)' },
})

// CodeMirror arayüz metinleri (arama paneli vb.)
const phrases = EditorState.phrases.of({
  'Find': 'Bul', 'Replace': 'Değiştir', 'next': 'sonraki', 'previous': 'önceki', 'all': 'tümü', 'match case': 'büyük/küçük harf',
  'regexp': 'regex', 'by word': 'tam kelime', 'replace': 'değiştir', 'replace all': 'tümünü değiştir', 'close': 'kapat',
  'current match': 'geçerli eşleşme', 'replaced match on line $': '$. satırdaki eşleşme değiştirildi', 'replaced $ matches': '$ eşleşme değiştirildi',
  'on line': 'satırda', 'Go to line': 'Satıra git', 'go': 'git', 'Folded lines': 'Katlanmış satırlar', 'Unfolded lines': 'Açılmış satırlar',
  'to': 'ile', 'folded code': 'katlanmış kod', 'unfold': 'aç', 'Fold line': 'Satırı katla', 'Unfold line': 'Satırı aç',
  'Control character': 'Kontrol karakteri',
})

const highlight = HighlightStyle.define([
  { tag: [t.keyword, t.operatorKeyword, t.modifier, t.controlKeyword, t.definitionKeyword, t.moduleKeyword], color: 'var(--info)', fontWeight: '500' },
  { tag: [t.string, t.special(t.string), t.regexp, t.character], color: 'var(--success)' },
  { tag: [t.number, t.bool, t.null, t.atom], color: 'var(--chart-1)' },
  { tag: [t.lineComment, t.blockComment, t.comment, t.docComment], color: 'var(--muted-foreground)', fontStyle: 'italic' },
  { tag: [t.typeName, t.className, t.standard(t.name), t.namespace], color: 'var(--chart-3)' },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.macroName], color: 'var(--chart-2)' },
  { tag: [t.special(t.name), t.propertyName, t.attributeName, t.labelName], color: 'var(--warning)' },
  { tag: [t.tagName, t.heading], color: 'var(--info)', fontWeight: '600' },
  { tag: [t.operator, t.punctuation, t.bracket, t.separator], color: 'var(--muted-foreground)' },
  { tag: [t.meta, t.processingInstruction, t.annotation], color: 'var(--chart-4)' },
  { tag: t.strong, fontWeight: '700' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: [t.link, t.url], color: 'var(--brand)', textDecoration: 'underline' },
  { tag: t.invalid, color: 'var(--destructive)' },
])

// Dil yükleme: dosya adına göre (Dockerfile, Makefile gibi adlar da tanınır). Yüklenen diller önbellekte.
const langCache = new Map<string, Promise<LanguageSupport | null>>()
export function loadLanguage(filename: string): Promise<LanguageSupport | null> {
  const key = filename.toLowerCase()
  let p = langCache.get(key)
  if (!p) {
    p = import('@codemirror/language-data').then(async ({ languages }) => {
      const { LanguageDescription } = await import('@codemirror/language')
      const d = LanguageDescription.matchFilename(languages, filename) ?? (key.endsWith('.env') || key.startsWith('.env') ? LanguageDescription.matchFilename(languages, 'x.properties') : null)
      return d ? await d.load() : null
    }).catch(() => null)
    langCache.set(key, p)
  }
  return p
}

interface Props {
  docKey: string
  value: string
  filename: string
  readOnly?: boolean
  wrap?: boolean
  onChange?: (text: string, docKey: string) => void
  onSave?: () => void
  apiRef?: MutableRefObject<CodeEditorApi | null>
  label?: string
  /** Arka plan rengi (satır numarası sütunu için): sayfa veya pencere */
  surface?: 'background' | 'popover'
}

export default function CodeEditor({ docKey, value, filename, readOnly, wrap, onChange, onSave, apiRef, label, surface = 'background' }: Props) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView | null>(null)
  const states = useRef(new Map<string, EditorState>())
  const cur = useRef(docKey)
  const comp = useRef({ lang: new Compartment(), wrap: new Compartment(), ro: new Compartment() })
  const cb = useRef({ onChange, onSave })
  cb.current = { onChange, onSave }
  const opts = useRef({ readOnly, wrap, filename, label })
  opts.current = { readOnly, wrap, filename, label }

  const makeState = (doc: string, key: string): EditorState => {
    const c = comp.current
    const o = opts.current
    const ext: Extension[] = [
      Prec.highest(keymap.of([{ key: 'Mod-s', preventDefault: true, run: () => { cb.current.onSave?.(); return true } }])),
      basicSetup,
      keymap.of([indentWithTab]),
      c.lang.of([]),
      c.wrap.of(o.wrap ? EditorView.lineWrapping : []),
      c.ro.of([EditorState.readOnly.of(!!o.readOnly), EditorView.editable.of(!o.readOnly)]),
      theme,
      phrases,
      syntaxHighlighting(highlight),
      EditorView.contentAttributes.of({ 'aria-label': o.label ?? 'Kod', autocapitalize: 'off', autocorrect: 'off', spellcheck: 'false' }),
      EditorView.updateListener.of((u) => { if (u.docChanged) cb.current.onChange?.(u.state.doc.toString(), key) }),
    ]
    return EditorState.create({ doc, extensions: ext })
  }

  const applyLanguage = (name: string, key: string) => {
    loadLanguage(name).then((l) => {
      const v = view.current
      if (!v || cur.current !== key) return
      v.dispatch({ effects: comp.current.lang.reconfigure(l ?? []) })
    })
  }

  // Kurulum
  useEffect(() => {
    const st = makeState(value, docKey)
    const v = new EditorView({ parent: host.current!, state: st })
    view.current = v
    cur.current = docKey
    applyLanguage(filename, docKey)
    return () => { v.destroy(); view.current = null }
    // Bir kez kurulur; belge değişimi aşağıdaki etkiyle yapılır
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // Belge (sekme) değişti: eskisini sakla, yenisini aç
  useEffect(() => {
    const v = view.current
    if (!v || cur.current === docKey) return
    states.current.set(cur.current, v.state)
    const saved = states.current.get(docKey)
    cur.current = docKey
    v.setState(saved ?? makeState(value, docKey))
    // Saklanan durumdaki sarma/salt-okuma ayarları güncel olmayabilir
    v.dispatch({ effects: [
      comp.current.wrap.reconfigure(opts.current.wrap ? EditorView.lineWrapping : []),
      comp.current.ro.reconfigure([EditorState.readOnly.of(!!opts.current.readOnly), EditorView.editable.of(!opts.current.readOnly)]),
    ] })
    applyLanguage(filename, docKey)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [docKey])

  // Dosya adı değişti (yeniden adlandırma): dili tekrar seç
  useEffect(() => { applyLanguage(filename, cur.current) }, [filename])

  useEffect(() => {
    view.current?.dispatch({ effects: comp.current.wrap.reconfigure(wrap ? EditorView.lineWrapping : []) })
  }, [wrap])

  useEffect(() => {
    view.current?.dispatch({ effects: comp.current.ro.reconfigure([EditorState.readOnly.of(!!readOnly), EditorView.editable.of(!readOnly)]) })
  }, [readOnly])

  if (apiRef) {
    apiRef.current = {
      getText: (k) => {
        const v = view.current
        if (!v) return undefined
        if (!k || k === cur.current) return v.state.doc.toString()
        return states.current.get(k)?.doc.toString()
      },
      forget: (k) => { states.current.delete(k) },
      reset: (text) => {
        const v = view.current
        if (!v) return
        v.setState(makeState(text, cur.current))
        applyLanguage(opts.current.filename, cur.current)
      },
      toggleSearch: () => {
        const v = view.current
        if (!v) return
        if (searchPanelOpen(v.state)) closeSearchPanel(v)
        else openSearchPanel(v)
      },
      focus: () => view.current?.focus(),
    }
  }

  return <div ref={host} className="h-full min-h-0 overflow-hidden [&_.cm-editor]:h-full" style={{ ['--cm-surface' as string]: `var(--${surface})` }} />
}
