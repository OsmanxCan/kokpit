// Kullanıcı içeriğini güvenli biçimde Markdown olarak gösterir.
// Ham HTML kapalı (html: false): kullanıcının yazdığı <script>, <img onerror> gibi etiketler
// metin olarak görünür. markdown-it javascript:, vbscript:, data: (resim dışı) bağlantıları reddeder.
// Dış bağlantılar yeni sekmede ve rel="noopener noreferrer nofollow" ile açılır.
import MarkdownIt from 'markdown-it'
import { useMemo } from 'react'
import { cn } from './ui'

const md = new MarkdownIt({ html: false, linkify: true, breaks: true, typographer: false })

const defaultLink = md.renderer.rules.link_open ?? ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))
md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
  const href = String(tokens[idx].attrGet('href') ?? '')
  if (!href.startsWith('/') || href.startsWith('//')) {
    tokens[idx].attrSet('target', '_blank')
    tokens[idx].attrSet('rel', 'noopener noreferrer nofollow')
  }
  return defaultLink(tokens, idx, options, env, self)
}
// Resimler sadece panelin kendi eklerinden (tam olarak /api/attachments/<sayı>) yüklenir;
// dış adresler ziyaretçinin IP'sini üçüncü taraflara sızdırmasın, ../ gibi yollarla başka
// panel uçlarına istek atılmasın diye bağlantı olarak gösterilir.
const attachmentSrc = /^\/api\/attachments\/\d+$/
md.renderer.rules.image = (tokens, idx) => {
  const t = tokens[idx]
  const src = String(t.attrGet('src') ?? '')
  const alt = md.utils.escapeHtml(t.content)
  if (attachmentSrc.test(src)) {
    return `<img src="${md.utils.escapeHtml(src)}" alt="${alt}" loading="lazy" />`
  }
  return `<a href="${md.utils.escapeHtml(src)}" target="_blank" rel="noopener noreferrer nofollow">${alt || src}</a>`
}

export function renderMarkdown(text: string): string {
  return md.render(text ?? '')
}

export function Markdown({ text, className }: { text: string; className?: string }) {
  const html = useMemo(() => renderMarkdown(text), [text])
  return <div className={cn('markdown', className)} dangerouslySetInnerHTML={{ __html: html }} />
}
