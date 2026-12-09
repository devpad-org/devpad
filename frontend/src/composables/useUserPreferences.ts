import { ref } from 'vue'
import { settingsApi, type UserPreferences } from '@/api/settings'

// The theme is a preference too, but it is in use the moment it is chosen,
// so it lives in @/theme (currentTheme, chooseTheme) and not here.
type Preferences = Omit<UserPreferences, 'theme'>

const defaultPreferences: Preferences = {
  diffViewSideBySide: true,
  editorWordWrap: false,
}

function fromResponse(response: UserPreferences): Preferences {
  return { diffViewSideBySide: response.diffViewSideBySide, editorWordWrap: response.editorWordWrap }
}

export function useUserPreferences() {
  const preferences = ref<Preferences>({ ...defaultPreferences })
  const loading = ref(false)
  const saving = ref(false)
  const error = ref('')

  async function loadPreferences() {
    loading.value = true
    error.value = ''
    try {
      preferences.value = fromResponse(await settingsApi.getPreferences())
    } catch (e) {
      error.value = e instanceof Error ? e.message : 'Failed to load preferences'
    } finally {
      loading.value = false
    }
  }

  // Shows a change straight away and saves it, going back to what was
  // before if it can't be saved. Returns whether it was saved.
  async function update(change: Partial<Preferences>): Promise<boolean> {
    const previous = preferences.value
    preferences.value = { ...preferences.value, ...change }
    saving.value = true
    error.value = ''
    try {
      preferences.value = fromResponse(await settingsApi.updatePreferences(change))
      return true
    } catch (e) {
      preferences.value = previous
      error.value = e instanceof Error ? e.message : 'Failed to save preferences'
      return false
    } finally {
      saving.value = false
    }
  }

  async function setDiffViewSideBySide(sideBySide: boolean) {
    await update({ diffViewSideBySide: sideBySide })
  }

  function setEditorWordWrap(wrap: boolean): Promise<boolean> {
    return update({ editorWordWrap: wrap })
  }

  return {
    preferences,
    loading,
    saving,
    error,
    loadPreferences,
    setDiffViewSideBySide,
    setEditorWordWrap,
  }
}
