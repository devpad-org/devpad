import { workspaceApi } from '@/api/workspaces'
import { useToastStore } from '@/stores/toasts'

// Opens a preview of a workspace port in a new tab, as the title bar's
// preview button does, saying in a toast when it can't. The tab opens before
// the preview's link is asked for, while the click still lets it.
export async function openPortPreview(workspaceId: number, port: number): Promise<void> {
  const toasts = useToastStore()
  const tab = window.open('about:blank', '_blank')
  if (!tab) {
    toasts.show({ tone: 'error', key: 'run-preview', text: 'Your browser blocked the preview tab. Allow pop-ups for devpad and try again.' })
    return
  }
  tab.opener = null
  try {
    tab.location.href = await workspaceApi.getPreviewURL(workspaceId, port)
  } catch (e) {
    tab.close()
    toasts.show({ tone: 'error', key: 'run-preview', text: `Couldn't open a preview of port ${port}`, detail: e instanceof Error ? e.message : undefined })
  }
}
