// What every page of the Safety place shows whatever it is about: whether icebath is paused, and whether the agent asks before it runs something
// risky. Both are read once for the whole window, the first time a page of the place opens, and followed from then on.

import { root } from '../core/signal.js'
import { ApprovalsService } from '../gen/approvals.js'
import { ConfigService } from '../gen/config.js'
import { PauseService } from '../gen/pause.js'
import { here } from '../link/here.js'
import { act } from '../link/act.js'
import { ask } from '../link/desk.js'
import { live, signals } from '../link/live.js'
import { load } from '../link/load.js'
import { did, note } from '../link/outcome.js'
import { stopped } from '../link/refusal.js'
import { parseValue, writeValue } from '../settingsform/yaml.js'

/** The settings the approvals service is about, by the names its proto gives them. */
export const MODE = 'approvals.mode', ALLOWED = 'approvals.allowlist', DENIED = 'approvals.deny'

/** @type {import('../link/load.js').Source<import('../gen/pause.js').GetResponse> | null} */
let stops_ = null
/** The emergency stops. */
export const stops = () => (stops_ ??= root(() => live(() => PauseService.Watch({}), { resting: true, name: 'Whether icebath is paused' })))

/** Whether the emergency stops are known now. What was read before the connection or the stream broke does not count. */
export const stopsKnown = () => stops().state === 'ready' && here.phase.value === 'on'

/** @type {import('../link/load.js').Source<import('../gen/approvals.js').ListResponse> | null} */
let standing_ = null
/** The rules and the mode of the profile. They are read again when anyone changes them. */
export const standing = () => (standing_ ??= root(() => {
  const source = load(() => ApprovalsService.List({}), { name: 'The approval rules' })
  live(() => ConfigService.Watch({ keys: [MODE, ALLOWED, DENIED] }), { ...signals({ opened: () => false, on: () => source.reload(), name: 'Changes to the approval rules' }), resting: true })
  return source
}))

/** The name of the modes that never ask, as the approvals service has it. */
export const OFF = 'off'

/** The list a setting holds. @param {{ setting: import('../gen/config.js').Setting | null } | undefined} answer @returns {string[]} */
export function listOf(answer) {
  const v = parseValue(answer?.setting?.value || '[]')
  return Array.isArray(v) ? v.map(String) : []
}

/**
 * Changes a list that is one setting. The server takes the whole list, so what it has at that moment is read first: a list made from an older one would
 * take back what was added since, and nobody would notice that a block is gone. The server asks before a change that takes a protection away.
 * @param {string} key @param {string} name What the person did, for the title of a notice. @param {() => void} [after]
 */
export function listSetting(key, name, after) {
  /** @type {string[]} */
  let now = []
  /** What the server's question is called. */
  let named = { title: 'Go on with this?', yes: 'Go on' }
  const read = act(name, () => ConfigService.Get({ key }), (a) => { now = listOf(a); return did() })
  const save = act(name, (/** @type {string[]} */ next) => ConfigService.Set({ key, value: writeValue(next) }), (a) => { after?.(); return did(a.note) }, { worded: () => named })
  return {
    action: save,
    /** @param {(now: string[]) => string[]} edit @param {{ title: string, yes: string }} [words] @param {import('../link/desk.js').Question | null} [question] Asked first, where the server asks nothing. @returns {Promise<import('../link/outcome.js').Outcome>} */
    async change(edit, words, question) {
      if (question && !(await ask(question))) return { ...note(''), error: stopped() }
      if (words) named = words
      const o = await read.run()
      return o.tone === 'bad' ? o : save.run(edit(now))
    },
  }
}
