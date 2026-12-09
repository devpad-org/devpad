import { defineStore } from 'pinia'
import { shallowRef } from 'vue'

// What an action just did, shown over the page's bottom corner by ToastHost.
// A toast is for the result of something the user, the assistant or devpad
// did: what is so, such as a page that couldn't load or a rebase stopped
// part-way, stays in the page, and so does a form's error beside the button
// that caused it. A toast takes no room in the page, so nothing moves when
// it comes or goes.

export type ToastTone = 'success' | 'error' | 'info'

export interface ToastInput {
  tone: ToastTone
  text: string
  // What was printed, such as git's output, shown beneath the text.
  detail?: string
  // What it is about, such as Source Control. A toast takes the place of one
  // still showing with its key, so a subject shows only its latest result
  // and its errors don't pile up.
  key?: string
  // How long it shows, in milliseconds; 0 keeps it until dismissed. Absent,
  // an error stays until dismissed and anything else goes after a few
  // seconds, longer the more there is to read.
  duration?: number
}

export interface Toast extends ToastInput {
  id: number
}

// How long a toast that isn't an error shows at least, and how much longer
// for each character of its text past what that gives time to read.
const TOAST_MS = 5000
const NOTICED_MS = 2000
const READ_MS_PER_CHAR = 50
// How many show at once, which keeps the stack within a laptop's screen. One
// more drops the oldest that would have gone by itself, or the oldest when
// none would.
const MAX_TOASTS = 4

function lifetime(toast: ToastInput): number {
  if (toast.duration !== undefined) return toast.duration
  if (toast.tone === 'error') return 0
  return Math.max(TOAST_MS, NOTICED_MS + toast.text.length * READ_MS_PER_CHAR)
}

export const useToastStore = defineStore('toasts', () => {
  // The toasts showing, oldest first, the list replaced rather than changed.
  const items = shallowRef<readonly Toast[]>([])
  const timers = new Map<number, ReturnType<typeof setTimeout>>()
  let nextId = 1
  let held = false

  // Shows a toast, returning its id for dismiss.
  function show(input: ToastInput): number {
    const toast: Toast = { ...input, id: nextId++ }
    let rest = input.key === undefined ? [...items.value] : items.value.filter((t) => t.key !== input.key)
    if (rest.length >= MAX_TOASTS) {
      const drop = rest.find((t) => lifetime(t) > 0) ?? rest[0]
      rest = rest.filter((t) => t !== drop)
    }
    set([...rest, toast])
    return toast.id
  }

  function dismiss(id: number) {
    keep((t) => t.id !== id)
  }

  function dismissKey(key: string) {
    keep((t) => t.key !== key)
  }

  function clear() {
    keep(() => false)
  }

  // Takes down the toasts that don't pass, leaving the list as it is when
  // all do.
  function keep(pass: (toast: Toast) => boolean) {
    const next = items.value.filter(pass)
    if (next.length !== items.value.length) set(next)
  }

  // Stops the clocks while the user is reading the toasts or can't see them,
  // so none goes unread; release starts each again from its full time.
  function hold() {
    if (held) return
    held = true
    for (const timer of timers.values()) clearTimeout(timer)
    timers.clear()
  }

  function release() {
    if (!held) return
    held = false
    for (const toast of items.value) start(toast)
  }

  function set(next: readonly Toast[]) {
    const showing = new Set(next.map((t) => t.id))
    for (const [id, timer] of timers) {
      if (showing.has(id)) continue
      clearTimeout(timer)
      timers.delete(id)
    }
    items.value = next
    if (!held) for (const toast of next) start(toast)
  }

  function start(toast: Toast) {
    const ms = lifetime(toast)
    if (ms <= 0 || timers.has(toast.id)) return
    timers.set(toast.id, setTimeout(() => dismiss(toast.id), ms))
  }

  return { items, show, dismiss, dismissKey, clear, hold, release }
})
