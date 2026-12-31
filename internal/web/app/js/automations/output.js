// What a run answered, in full. The list of runs carries the start of the answer alone, so the rest comes from the run's conversation, or from the
// output a scheduled job saved when it ran no agent.

import { h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { CronService } from '../gen/plugins_cron.js'
import { Role, SessionService } from '../gen/sessions.js'
import { load } from '../link/load.js'
import { choices } from '../ui/fields.js'
import { bytes } from '../ui/format.js'
import { markdown } from '../ui/markdown.js'
import { copyButton, note, show } from '../ui/parts.js'
import { runTime } from './parts.js'

/** Draws what a run said. It is Markdown of the outside: HTML in it is text, and a link asks the window to open it. @param {string} text */
export const answer = (text) => h('div.codebox', h('div.spoken', { role: 'region', tabindex: 0, 'aria-label': 'Output' }, markdown(text)), copyButton(() => text))

/** @typedef {{ text: string, whole: boolean, from: 'conversation' | 'file' | 'list' }} Answer */

/**
 * @param {() => { id: string, session: string, reply: string, source: string, started: Date | null, active: boolean }} run
 * @param {() => string} job The scheduled job that ran, when the server said it.
 */
export function answerOf(run, job) {
  return load(async (call) => {
    const { session, reply, source, started, active } = run(), of = job()
    /** @type {Answer} */
    const start = { text: reply, whole: false, from: 'list' }
    if (active) return start
    if (session) {
      try {
        const a = await call(SessionService.Get({ id: session }))
        const said = a.messages.filter((m) => m.role === Role.ASSISTANT && m.text)
        // A conversation that several runs share has an answer of each, and the one of this run begins like what the list has.
        const head = reply.trim().slice(0, 60)
        const mine = head ? said.findLast((m) => m.text.trim().startsWith(head)) : said.at(-1)
        if (mine) return { text: mine.text, whole: true, from: 'conversation' }
      } catch (error) { if (!reply && source !== 'cron') throw error }
    }
    if (source === 'cron' && of && started) {
      const { outputs } = await call(CronService.Outputs({ id: of }))
      const near = outputs.filter((o) => o.at && Math.abs(o.at.getTime() - started.getTime()) < 120_000).sort((a, b) => Math.abs((a.at?.getTime() ?? 0) - started.getTime()) - Math.abs((b.at?.getTime() ?? 0) - started.getTime()))[0]
      if (near) return { text: (await call(CronService.Output({ id: of, path: near.path }))).text, whole: true, from: 'file' }
    }
    return start
  }, { name: 'The output of the run' })
}

/** @param {import('../link/load.js').Source<Answer>} source @param {() => boolean} active */
export const answerView = (source, active) => show(source, (now) => [
  () => (now().text ? answer(now().text) : h('p.help', active() ? 'It has said nothing yet. What it says shows here once it ended.' : 'This run left no output.')),
  when(() => !!now().text && !now().whole && !active(), () => note('', 'This is the start of what it said. The rest was not kept with the run.')),
], { what: 'The output of the run' })

/** The outputs a scheduled job saved, each with the prompt and the answer. @param {string} job */
export function savedOutputs(job) {
  const list = load(() => CronService.Outputs({ id: job }), { name: 'The outputs of the job', topics: ['cron'], every: 20_000 })
  return show(list, (now) => {
    const at = pick(() => now().outputs[0]?.path ?? '')
    const text = load(() => (at.value ? CronService.Output({ id: job, path: at.value }) : null), { name: 'The output' })
    return h('div.pad.stackish', () => (now().outputs.length ? h('div.row', h('div.narrow.grow', choices({ label: 'Which run', value: at, options: () => now().outputs.map((o) => ({ value: o.path, title: `${o.at ? runTime(o.at) : o.path}, ${bytes(o.size)}` })) }))) : h('p.help', 'This job has saved no output yet. Each run saves one.')),
      show(text, (it) => () => answer(it().text), { what: 'The output' }))
  }, { what: 'The outputs of the job' })
}

/** What is chosen in a list that grows: the first until the person picks another. @param {() => string} first */
function pick(first) {
  const own = signal('')
  return { get value() { return own.value || first() }, set value(v) { own.value = v } }
}
