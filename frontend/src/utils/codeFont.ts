// The font code is set in, for what takes its font as a string rather than
// from CSS: the editors and the terminals. They read the tokens of main.css,
// so code in an editor, a terminal and the UI is one font.

function token(name: string): string {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim()
}

/** The code font's stack: --font-mono. */
export function codeFontFamily(): string {
  return token('--font-mono')
}

/** The font features code is set with, its coding ligatures: --font-features-code. */
export function codeFontFeatures(): string {
  return token('--font-features-code')
}

// How long a terminal waits for the code font before opening without it.
const FONT_WAIT_MS = 3000

/**
 * Resolves once the code font is there to measure, or can't be had, or has
 * taken too long. A terminal sizes its cells from the font once, as it opens,
 * so one opened sooner would keep the cells of the font that stood in.
 */
export function codeFontReady(): Promise<void> {
  const loaded = document.fonts.load(`1em ${codeFontFamily()}`).then(
    () => undefined,
    () => undefined,
  )
  const waited = new Promise<void>((resolve) => setTimeout(resolve, FONT_WAIT_MS))
  return Promise.race([loaded, waited])
}
