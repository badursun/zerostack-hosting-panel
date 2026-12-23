// Lines of the Compose file that the architecture page explains. The build stops when one of them is gone,
// so the page cannot promise a protection that the installation no longer has.
const WANTED = {
  user: /^\s+user: "65532:65532"$/m,
  readonly: /^\s+read_only: true$/m,
  caps: /^\s+cap_drop: \[ALL\]$/m,
  privileges: /^\s+security_opt: \[no-new-privileges:true\]$/m,
  content: /^\s+- content:\/var\/lib\/zerostack\/content:ro,nocopy$/m,
  memory: /^\s+limits: \{memory: 1G\}$/m,
}

/** `text` is one Compose file. */
export function composeLines(text) {
  const shared = text.slice(0, text.indexOf('\nservices:'))
  const origin = text.slice(text.indexOf('\n  origin:'), text.indexOf('\nvolumes:'))
  if (!origin.includes('<<: *zerostack') || !/\n {2}control:\n {4}<<: \*zerostack/.test(text)) throw new Error('compose.yml: control and origin no longer share their limits')
  if (/\n\s+- control:/.test(origin)) throw new Error('compose.yml: origin can reach the volume with the database')
  return Object.fromEntries(Object.entries(WANTED).map(([name, line]) => {
    const found = line.exec(['content', 'memory'].includes(name) ? origin : shared)
    if (!found) throw new Error(`compose.yml: the line "${name}" was not found`)
    return [name, found[0].trim().replace(/^- /, '')]
  }))
}
