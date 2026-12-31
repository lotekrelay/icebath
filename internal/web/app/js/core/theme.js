// The theme: the system's until the person picks one, and then theirs in this browser.

import { effect, root, signal } from './signal.js'
import { choice } from './store.js'

/** What the person chose: system, dark or light. */
export const theme = choice('theme', 'system')
const light = matchMedia('(prefers-color-scheme: light)')
const system = signal(light.matches ? 'light' : 'dark')
light.addEventListener('change', () => { system.value = light.matches ? 'light' : 'dark' })

/** The theme that shows. */
export const shownTheme = () => (theme.value === 'dark' || theme.value === 'light' ? theme.value : system.value)

root(() => effect(() => { document.documentElement.dataset.theme = shownTheme() }))

/** Goes from one theme to the other. */
export const turnTheme = () => { theme.value = shownTheme() === 'dark' ? 'light' : 'dark' }
