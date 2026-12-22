// Some libraries create <style> elements at runtime (the code editor's themes, the scroll
// lock of menus). The panel's CSP only allows styles from files or carrying the per-page
// nonce the server puts into <meta name="csp-nonce">. This module is imported first by
// main.tsx: it stamps that nonce on every <style> element created afterwards, so no
// 'unsafe-inline' is needed for <style>.
const nonce = document.querySelector<HTMLMetaElement>('meta[name="csp-nonce"]')?.content ?? ''
if (nonce && !nonce.startsWith('%')) {
  const create = document.createElement.bind(document)
  document.createElement = ((tag: string, options?: ElementCreationOptions) => {
    const el = create(tag, options)
    if (tag.toLowerCase() === 'style') {
      el.setAttribute('nonce', nonce)
      ;(el as HTMLStyleElement).nonce = nonce
    }
    return el
  }) as typeof document.createElement
}
