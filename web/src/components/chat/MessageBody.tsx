import { useMemo } from 'react'
import { renderMarkdown } from '../Markdown'
import { cn } from '../ui'

// Mesaj gövdesi: mevcut güvenli Markdown işleyicisi (ham HTML kapalı). Ardından sadece metin
// parçalarındaki @kullanıcı adları vurgulanır; etiketlere, bağlantılara ve koda dokunulmaz.
export function MessageBody({ text, mentions, me, className }: { text: string; mentions: string[]; me: string; className?: string }) {
  const html = useMemo(() => highlightMentions(renderMarkdown(text), mentions, me), [text, mentions, me])
  return <div className={cn('markdown chat-md', className)} dangerouslySetInnerHTML={{ __html: html }} />
}

function highlightMentions(html: string, mentions: string[], me: string) {
  if (!mentions.length) return html
  const set = new Set(mentions)
  const parts = html.split(/(<[^>]+>)/)
  let skip = 0
  for (let i = 0; i < parts.length; i++) {
    const p = parts[i]
    if (p.startsWith('<')) {
      if (/^<(a|code|pre)[\s>]/i.test(p)) skip++
      else if (/^<\/(a|code|pre)>/i.test(p)) skip = Math.max(0, skip - 1)
      continue
    }
    if (skip) continue
    parts[i] = p.replace(/(^|[^\w@.])@([A-Za-z0-9_.-]+)/g, (all, pre: string, u: string) => {
      const name = u.replace(/[.]+$/, '')
      if (!set.has(name)) return all
      const rest = u.slice(name.length)
      return `${pre}<span class="mention${name === me ? ' mention-me' : ''}">@${name}</span>${rest}`
    })
  }
  return parts.join('')
}
