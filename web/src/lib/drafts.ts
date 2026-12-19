/**
 * Unsaved editor text kept only in this tab's memory. It never goes to localStorage,
 * sessionStorage or the URL: a session closed elsewhere must not leave a copy behind on disk,
 * while a remote sign-out followed by signing in again in the same tab can restore the draft.
 */
export type EditorDraft = { content: string; etag: string }

const drafts = new Map<string, EditorDraft>()

function keyOf(siteId: string, path: string) {
  return `${siteId}\u0000${path}`
}

export function getEditorDraft(siteId: string, path: string): EditorDraft | undefined {
  return drafts.get(keyOf(siteId, path))
}

export function setEditorDraft(siteId: string, path: string, draft: EditorDraft) {
  drafts.set(keyOf(siteId, path), draft)
}

export function clearEditorDraft(siteId: string, path: string) {
  drafts.delete(keyOf(siteId, path))
}

export function hasDrafts(): boolean {
  return drafts.size > 0
}

/** Explicit sign-out discards every draft after asking the person. */
export function clearAllDrafts() {
  drafts.clear()
}
