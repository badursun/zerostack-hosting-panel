import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

// A small Markdown subset for release notes: headings, paragraphs, lists, code, emphasis and
// safe http(s) links. Everything is built as React nodes; raw HTML is shown as text, never parsed.

function isBlockStart(line: string): boolean {
  return (
    /^\s*```/.test(line) ||
    /^#{1,6}\s+/.test(line) ||
    /^\s*([-*+]|\d+[.)])\s+/.test(line) ||
    /^\s*>\s?/.test(line) ||
    /^\s*(-{3,}|\*{3,}|_{3,})\s*$/.test(line)
  )
}

function safeUrl(url: string): boolean {
  for (let i = 0; i < url.length; i++) {
    const code = url.charCodeAt(i)
    if (code <= 0x20 || code === 0x7f || /\s/.test(url[i]!)) return false
  }
  return true
}

function closing(text: string, marker: string, from: number): number {
  let at = text.indexOf(marker, from)
  while (at !== -1) {
    if (at > from) return at
    at = text.indexOf(marker, at + marker.length)
  }
  return -1
}

function inline(text: string, prefix: string): ReactNode[] {
  const out: ReactNode[] = []
  let plain = ''
  let n = 0
  const flush = () => {
    if (plain) {
      out.push(plain)
      plain = ''
    }
  }
  let i = 0
  while (i < text.length) {
    const ch = text[i]!
    if (ch === '`') {
      const end = text.indexOf('`', i + 1)
      if (end > i + 1) {
        flush()
        out.push(
          <code key={`${prefix}-c${n++}`} className="bg-muted rounded px-1 py-0.5 font-mono text-[0.85em]">
            {text.slice(i + 1, end)}
          </code>,
        )
        i = end + 1
        continue
      }
    }
    if (ch === '*' || ch === '_') {
      const double = text[i + 1] === ch
      const marker = double ? ch + ch : ch
      const start = i + marker.length
      const end = closing(text, marker, start)
      const wordy =
        ch === '_' &&
        !double &&
        ((i > 0 && /\w/.test(text[i - 1]!)) || (end !== -1 && end + 1 < text.length && /\w/.test(text[end + 1]!)))
      if (end > start && !wordy) {
        flush()
        const inner = inline(text.slice(start, end), `${prefix}-${double ? 'b' : 'i'}${n}`)
        out.push(
          double ? (
            <strong key={`${prefix}-b${n++}`} className="font-semibold">
              {inner}
            </strong>
          ) : (
            <em key={`${prefix}-i${n++}`}>{inner}</em>
          ),
        )
        i = end + marker.length
        continue
      }
    }
    if (ch === '[') {
      const close = text.indexOf(']', i + 1)
      if (close > i + 1 && text[close + 1] === '(') {
        const end = text.indexOf(')', close + 2)
        if (end > close + 2) {
          const label = text.slice(i + 1, close)
          const url = text.slice(close + 2, end).trim()
          flush()
          if (/^https?:\/\//i.test(url) && safeUrl(url)) {
            out.push(
              <a
                key={`${prefix}-a${n++}`}
                href={url}
                target="_blank"
                rel="noopener noreferrer nofollow"
                className="text-primary underline underline-offset-2"
              >
                {inline(label, `${prefix}-at${n}`)}
              </a>,
            )
          } else {
            out.push(...inline(label, `${prefix}-al${n++}`))
          }
          i = end + 1
          continue
        }
      }
    }
    plain += ch
    i++
  }
  flush()
  return out
}

function renderBlocks(source: string): ReactNode[] {
  const lines = source.replace(/\r\n?/g, '\n').split('\n')
  const out: ReactNode[] = []
  let i = 0
  let key = 0

  while (i < lines.length) {
    const line = lines[i]!
    if (!line.trim()) {
      i++
      continue
    }

    if (/^\s*```/.test(line)) {
      const code: string[] = []
      i++
      while (i < lines.length && !/^\s*```/.test(lines[i]!)) {
        code.push(lines[i]!)
        i++
      }
      if (i < lines.length) i++
      out.push(
        <pre
          key={`b${key++}`}
          tabIndex={0}
          className="bg-muted focus-visible:ring-ring/50 overflow-x-auto rounded p-3 font-mono text-xs leading-5 outline-none focus-visible:ring-[3px]"
        >
          <code>{code.join('\n')}</code>
        </pre>,
      )
      continue
    }

    const heading = line.match(/^(#{1,6})\s+(.+?)\s*#*\s*$/)
    if (heading) {
      const level = heading[1]!.length
      const content = inline(heading[2]!, `h${key}`)
      out.push(
        level <= 2 ? (
          <h3 key={`b${key++}`} className="text-base font-semibold tracking-tight">
            {content}
          </h3>
        ) : (
          <h4 key={`b${key++}`} className="text-sm font-semibold tracking-tight">
            {content}
          </h4>
        ),
      )
      i++
      continue
    }

    if (/^\s*(-{3,}|\*{3,}|_{3,})\s*$/.test(line)) {
      out.push(<hr key={`b${key++}`} className="border-border" />)
      i++
      continue
    }

    if (/^\s*[-*+]\s+/.test(line)) {
      const items: string[] = []
      while (i < lines.length) {
        const current = lines[i]!
        const m = current.match(/^\s*[-*+]\s+(.*)$/)
        if (m) {
          items.push(m[1]!)
          i++
          continue
        }
        if (current.trim() && /^\s+/.test(current) && items.length > 0) {
          items[items.length - 1] = `${items[items.length - 1]} ${current.trim()}`
          i++
          continue
        }
        break
      }
      const k = key++
      out.push(
        <ul key={`b${k}`} className="ms-5 grid list-disc gap-1">
          {items.map((item, idx) => (
            <li key={idx} className="ps-0.5 break-words marker:text-[var(--muted-foreground)]">
              {inline(item, `ul${k}-${idx}`)}
            </li>
          ))}
        </ul>,
      )
      continue
    }

    const ordered = line.match(/^\s*(\d+)[.)]\s+(.*)$/)
    if (ordered) {
      const start = Number(ordered[1])
      const items: string[] = [ordered[2]!]
      i++
      while (i < lines.length) {
        const current = lines[i]!
        const m = current.match(/^\s*\d+[.)]\s+(.*)$/)
        if (m) {
          items.push(m[1]!)
          i++
          continue
        }
        if (current.trim() && /^\s+/.test(current) && items.length > 0) {
          items[items.length - 1] = `${items[items.length - 1]} ${current.trim()}`
          i++
          continue
        }
        break
      }
      const k = key++
      out.push(
        <ol key={`b${k}`} start={start} className="ms-5 grid list-decimal gap-1">
          {items.map((item, idx) => (
            <li key={idx} className="ps-0.5 break-words marker:text-[var(--muted-foreground)]">
              {inline(item, `ol${k}-${idx}`)}
            </li>
          ))}
        </ol>,
      )
      continue
    }

    if (/^\s*>\s?/.test(line)) {
      const quote: string[] = []
      while (i < lines.length) {
        const m = lines[i]!.match(/^\s*>\s?(.*)$/)
        if (!m) break
        quote.push(m[1]!)
        i++
      }
      out.push(
        <blockquote key={`b${key++}`} className="border-s-2 ps-3 text-[var(--muted-foreground)]">
          {inline(quote.join(' '), `q${key}`)}
        </blockquote>,
      )
      continue
    }

    const para: string[] = []
    while (i < lines.length) {
      const current = lines[i]!
      if (!current.trim()) break
      if (para.length > 0 && isBlockStart(current)) break
      para.push(current.trim())
      i++
    }
    const k = key++
    out.push(
      <p key={`b${k}`} className="break-words">
        {inline(para.join(' '), `p${k}`)}
      </p>,
    )
  }
  return out
}

/** Renders a release's Markdown in a safe, fixed subset. */
export function Markdown({ source, className }: { source: string; className?: string }) {
  return <div className={cn('grid min-w-0 gap-3 text-sm leading-relaxed break-words', className)}>{renderBlocks(source)}</div>
}
