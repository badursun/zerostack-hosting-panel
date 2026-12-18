// Loaded only when the editor opens (dynamic import): Monaco and its workers are bundled
// locally, never fetched from a CDN.
import { useEffect, useRef } from 'react'
import type * as Monaco from 'monaco-editor'
import { monaco } from './monaco'
import EditorWorker from 'monaco-esm/vs/editor/editor.worker.js?worker'
import CssWorker from 'monaco-esm/vs/language/css/css.worker.js?worker'
import HtmlWorker from 'monaco-esm/vs/language/html/html.worker.js?worker'
import JsonWorker from 'monaco-esm/vs/language/json/json.worker.js?worker'

self.MonacoEnvironment = {
  getWorker(_id: string, label: string) {
    if (label === 'json') return new JsonWorker()
    if (label === 'css' || label === 'scss' || label === 'less') return new CssWorker()
    if (label === 'html' || label === 'handlebars' || label === 'razor') return new HtmlWorker()
    return new EditorWorker()
  },
}

const languages: Record<string, string> = {
  html: 'html', htm: 'html', css: 'css', js: 'javascript', mjs: 'javascript', json: 'json', map: 'json',
  webmanifest: 'json', xml: 'xml', svg: 'xml', md: 'markdown', txt: 'plaintext', csv: 'plaintext',
}

export function languageFor(path: string): string {
  return languages[path.split('.').pop()?.toLowerCase() ?? ''] ?? 'plaintext'
}

/** Commands the editor header can run without hardware shortcuts (touch screens). */
export type EditorHandle = { undo: () => void; find: () => void }

export default function MonacoEditor({
  initial,
  revision,
  path,
  onChange,
  onSave,
  onReady,
  label,
  wrap,
}: {
  /** Text placed in the editor when it is created and whenever `revision` changes. */
  initial: string
  revision: number
  path: string
  onChange: (v: string) => void
  onSave: () => void
  /** Editor commands for on-screen buttons, or null while it is not ready. */
  onReady?: (handle: EditorHandle | null) => void
  label: string
  wrap: boolean
}) {
  const host = useRef<HTMLDivElement>(null)
  const editor = useRef<Monaco.editor.IStandaloneCodeEditor | null>(null)
  const save = useRef(onSave)
  const change = useRef(onChange)
  const ready = useRef(onReady)
  const text = useRef(initial)
  const wrapping = useRef(wrap)
  useEffect(() => {
    save.current = onSave
    change.current = onChange
    ready.current = onReady
    text.current = initial
  })

  useEffect(() => {
    if (!host.current) return
    const html = document.documentElement
    const dark = html.classList.contains('dark')
    const high = html.dataset.contrast === 'high'
    const narrow = window.matchMedia?.('(max-width: 640px)').matches
    const coarse = window.matchMedia?.('(pointer: coarse)').matches
    const e = monaco.editor.create(host.current, {
      value: text.current,
      language: languageFor(path),
      theme: high ? (dark ? 'hc-black' : 'hc-light') : dark ? 'vs-dark' : 'vs',
      automaticLayout: true,
      minimap: { enabled: false },
      wordWrap: wrapping.current ? 'on' : 'off',
      wrappingIndent: 'same',
      fontSize: coarse ? 16 : narrow ? 15 : 13,
      lineNumbers: 'on',
      scrollBeyondLastLine: false,
      tabSize: 2,
      ariaLabel: label,
    })
    e.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => save.current())
    e.onDidChangeModelContent(() => change.current(e.getValue()))
    editor.current = e
    ready.current?.({
      undo: () => e.trigger('toolbar', 'undo', null),
      find: () => {
        void e.getAction('actions.find')?.run()
      },
    })
    return () => {
      ready.current?.(null)
      e.getModel()?.dispose()
      e.dispose()
      editor.current = null
    }
    // The editor is created once per file; later value changes come from the user.
  }, [path])

  useEffect(() => {
    wrapping.current = wrap
    editor.current?.updateOptions({ wordWrap: wrap ? 'on' : 'off' })
  }, [wrap])

  // Replace the content only when the file was explicitly reloaded from the server.
  useEffect(() => {
    const e = editor.current
    if (e && revision > 0 && e.getValue() !== text.current) e.setValue(text.current)
  }, [revision])

  return <div ref={host} className="h-full min-h-64 w-full" data-testid="monaco" />
}
