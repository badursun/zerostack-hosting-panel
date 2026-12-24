/**
 * Opens a signed preview link in a new tab. The tab is opened at once, while the click still
 * counts as the user's (popup blockers), and says that the preview is being prepared until the
 * link arrives and the preview loads, instead of staying blank. When the link cannot be fetched the
 * tab is closed again and the error is thrown. Without a new tab the preview opens in this one.
 */
export async function openPreviewTab(getUrl: () => Promise<string>, waitingText: string): Promise<'tab' | 'same'> {
  const tab = window.open('', '_blank')
  if (tab) {
    try {
      // A blank page of the panel's own origin: plain text only, no script or style.
      tab.document.title = waitingText
      const note = tab.document.createElement('p')
      note.textContent = waitingText
      tab.document.body.replaceChildren(note)
    } catch {
      // Some browsers do not give access to the new tab; it then stays blank until the link.
    }
  }
  let url: string
  try {
    url = await getUrl()
  } catch (e) {
    tab?.close()
    throw e
  }
  if (!tab) {
    window.location.assign(url)
    return 'same'
  }
  tab.opener = null
  tab.location.href = url
  return 'tab'
}
