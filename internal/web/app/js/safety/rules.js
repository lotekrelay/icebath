// The rules that decide without asking: what runs, what never runs, a command to try them on, and what the server suggests from what was approved before.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { effect, signal, untrack } from '../core/signal.js'
import { ApprovalsService } from '../gen/approvals.js'
import { ConfigService } from '../gen/config.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { load } from '../link/load.js'
import { did, note as nothing } from '../link/outcome.js'
import { form, input, search, segments } from '../ui/fields.js'
import { intoList, table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, cmdline, empty, inline, note, outcome, show, st, tag } from '../ui/parts.js'
import { DENIED, listOf, listSetting, standing } from './state.js'

/** @typedef {import('../gen/approvals.js').Entry} Entry */
/** @typedef {import('../gen/approvals.js').Kind} Kind */
/** @typedef {import('../link/act.js').Action<any, any>} Action */
/** @typedef {{ key: string, group: 'runs' | 'never', value: string, title: string, about: string, unset: string, kind: string, at: number }} Rule */

/** What the server's verdicts are, as TestResponse names them. @type {Record<string, [import('../ui/parts.js').Mark, string]>} */
const verdicts = { allow: ['ok', 'Runs without asking'], 'ask-approval': ['need', 'Asks you'], 'hardline-deny': ['fail', 'Never runs'], 'user-deny': ['fail', 'Never runs'] }
/** What kind of rule an entry of the list is, as Entry.kind names it. @type {Record<string, string>} */
const kinds = { kind: 'Whole kind', pattern: 'Pattern', command: 'Command' }

/** @param {import('../shell/registry.js').Visit} _ */
export function rules(_) {
  const list = standing()
  // The commands that never run are a setting. It is read again whenever the rules are.
  const blocked = load(() => { list.value; return ConfigService.Get({ key: DENIED }) }, { name: 'The commands that never run' })
  /** @returns {string[]} */
  const never = () => listOf(blocked.value)
  const reread = () => { list.reload(); blocked.reload() }

  const allow = act('Let it run without asking', (/** @type {string[]} */ patterns) => ApprovalsService.Allow({ patterns }), (a, patterns) => {
    reread()
    return a.added.length ? did(`${a.added.length === 1 ? 'The rule is' : `${a.added.length} rules are`} there. ${a.size} in all.`) : nothing(patterns.length === 1 ? 'That rule was there already.' : 'Those rules were there already.')
  }, { confirm: (patterns) => widening(patterns, list.peek()?.kinds ?? []) })
  const change = act('Change the rule', (/** @type {string} */ old, /** @type {string} */ to) => ApprovalsService.Change({ old, new: to }), () => { reread(); return did() }, { confirm: (_, to) => widening([to], list.peek()?.kinds ?? []) })
  const disallow = act('Remove the rule', (/** @type {string} */ value) => ApprovalsService.Disallow({ patterns: [value] }), () => { reread(); return did('The rule is gone. What it let run asks again.') },
    { confirm: (value) => ({ title: 'Remove this rule?', text: 'What it let run without asking asks you again.', yes: 'Remove it', body: () => cmdline(value) }) })
  const block = listSetting(DENIED, 'Save the blocked commands', reread)
  /** What the server's question about a block that goes is called. @param {string} value */
  const looser = (value) => ({ title: `Take the block of “${value}” away?`, yes: 'Take it away' })
  /** @param {string} value */
  const blocking = (value) => block.change((now) => (now.includes(value) ? now : [...now, value]))

  /** @returns {Rule[]} */
  const all = () => [
    ...(list.value?.entries ?? []).map((/** @type {Entry} */ e, i) => ({ key: `runs ${e.value}`, group: /** @type {const} */ ('runs'), value: e.value, title: e.title, about: [e.through, e.about].filter(Boolean).join('. '), unset: e.unset, kind: kinds[e.kind] ?? e.kind, at: i })),
    ...never().map((value, i) => ({ key: `never ${i} ${value}`, group: /** @type {const} */ ('never'), value, title: value, about: blocked.value?.setting?.help ?? '', unset: '', kind: 'Blocked', at: i })),
  ]
  /** @type {HTMLElement} */
  let el
  /** Puts a blocked command higher or lower. @param {Rule} r @param {number} by */
  const move = async (r, by) => {
    let to = -1
    const o = await block.change((now) => {
      const next = [...now], at = next.indexOf(r.value)
      to = at + by
      if (at < 0 || to < 0 || to >= next.length) return now
      next.splice(to, 0, ...next.splice(at, 1))
      return next
    })
    if (o.tone !== 'bad') moved.value = `never ${to} ${r.value}`
  }
  /** The row that was moved, which keeps the focus once the list has its new order. */
  const moved = signal('')
  effect(() => {
    const key = moved.value
    if (!key || !all().some((r) => r.key === key)) return
    moved.value = ''
    queueMicrotask(() => /** @type {HTMLElement | null} */ (el?.querySelector(`[data-rule="${CSS.escape(key)}"]`)?.closest('tr'))?.focus())
  })
  /** @param {Rule} r */
  const edit = (r) => (r.group === 'runs'
    ? writing({ title: 'Change the rule', label: 'What runs without asking', start: r.value, action: change, submit: 'Change it', run: (v) => change.run(r.value, v) })
    : writing({ title: 'Change the block', label: 'What never runs', start: r.value, action: block.action, submit: 'Change it', help: r.about, run: (v) => block.change((now) => now.map((x) => (x === r.value ? v : x)), looser(r.value)) }))
  /** @param {Rule} r */
  const drop = (r) => { if (r.group === 'runs') disallow.run(r.value); else block.change((now) => now.filter((x) => x !== r.value), looser(r.value)) }
  const add = () => adding({ kinds: () => list.value?.kinds ?? [], never, allow, block: block.action, blocking, help: () => blocked.value?.setting?.help ?? '' })

  effect(() => { change.outcome.value })
  return h('div.rules', { ref: (/** @type {any} */ x) => { el = x } },
    tester({ allow, block: block.action, blocking, never }),
    h('div.set-h.flat', button({ title: 'Add a rule', key: 'n', run: add }, { kind: 'go' }), button({ title: 'Suggestions', key: 's', run: () => suggestions(allow) }), h('span.grow'), outcome(allow), outcome(disallow), outcome(block.action)),
    show(list, () => show(blocked, () => table({
      label: 'The rules', items: all, key: (r) => r.key, group: (r) => (r.group === 'runs' ? 'Run without asking' : 'Never run, whatever the mode'),
      open: edit,
      commands: (r) => [
        { title: 'Change the rule', key: 'e', run: () => edit(r) }, { title: 'Remove the rule', key: 'Delete', danger: r.group === 'never', run: () => drop(r) },
        { title: 'Higher', key: 'Alt+ArrowUp', when: () => r.group === 'never' && r.at > 0, run: () => { move(r, -1) } }, { title: 'Lower', key: 'Alt+ArrowDown', when: () => r.group === 'never' && r.at < untrack(never).length - 1, run: () => { move(r, 1) } },
      ],
      columns: [
        { title: 'Rule', class: 'name', cell: (r) => h('span.rule', { data: { rule: () => r().key } }, () => r().title, () => (r().unset ? h('p.e', st('fail', 'Broken', { bare: true }), h('span', r().unset)) : null)) },
        { title: 'Kind', width: '130px', wide: true, cell: (r) => () => (r().group === 'never' ? st('off', r().kind) : r().kind === kinds.kind ? st('warn', r().kind) : r().kind) },
        { title: 'What it covers', class: 'desc', wide: true, cell: (r) => () => inline(r().about) },
        { title: '', right: true, width: '230px', cell: (r) => h('span.row.rowacts', when(() => r().group === 'never', () => [h('button.icon', { type: 'button', tabindex: -1, 'aria-label': 'Higher', title: 'Higher', disabled: () => r().at === 0, onclick: () => { move(untrack(r), -1) } }, '↑'), h('button.icon', { type: 'button', tabindex: -1, 'aria-label': 'Lower', title: 'Lower', disabled: () => r().at >= never().length - 1, onclick: () => { move(untrack(r), 1) } }, '↓')]),
          h('button.btn.sm.ghost', { type: 'button', tabindex: -1, onclick: () => edit(untrack(r)) }, 'Change'), h('button.btn.sm.ghost', { type: 'button', tabindex: -1, onclick: () => drop(untrack(r)) }, 'Remove')) },
      ],
      empty: () => empty('No rules yet', 'Without a rule the mode decides about every risky command.', button({ title: 'Add a rule', run: add })),
    }), { what: 'The commands that never run' }), { what: 'The rules' }),
    h('p.help.pad', 'The order says nothing about which rule wins: a block always does. icebath keeps the rules that let things run sorted by kind and by name.'))
}

/** Asks before something runs without asking from now on. @param {string[]} patterns @param {Kind[]} known */
function widening(patterns, known) {
  return {
    title: 'Let this run without asking?', yes: 'Let it run', danger: true, text: 'The agent runs it from now on, in every conversation of the profile, and you are not asked.',
    body: () => patterns.map((p) => { const kind = known.find((k) => k.value === p); return kind ? note('warn', h('strong', kind.title), ' Every command of this kind.') : cmdline(p) }),
  }
}

/** One rule in a field. @param {{ title: string, label: string, start: string, help?: string, submit: string, action: Action, run: (value: string) => Promise<import('../link/outcome.js').Outcome> }} o */
function writing({ title, label, start, help, submit, action, run }) {
  const text = signal(start)
  action.clear()
  dialog(title, (close) => h('div.confirm', form({
    action, submit, cancel: close, ready: () => !!text.value.trim() && text.value.trim() !== start,
    run: async () => { const o = await run(text.peek().trim()); if (o.tone !== 'bad' && !o.error) { close(); if (o.said) tell({ tone: o.tone, said: o.said }) } },
  }, input({ label, value: text, focus: true, help }))))
}

/** A new rule: something that runs, a whole kind that runs, or something that never does. @param {{ kinds: () => Kind[], never: () => string[], allow: Action, block: Action, blocking: (value: string) => Promise<import('../link/outcome.js').Outcome>, help: () => string }} o */
function adding({ kinds: known, never, allow, block, blocking, help }) {
  const what = signal('never'), text = signal(''), words = signal(''), kind = signal('')
  allow.clear(); block.clear()
  const done = async (/** @type {() => void} */ close, /** @type {Promise<import('../link/outcome.js').Outcome>} */ going) => { const o = await going; if (o.tone !== 'bad' && !o.error) { close(); tell({ tone: o.tone, said: o.said || 'The rule is there.' }) } }
  /** @type {HTMLElement} */
  let el
  dialog('Add a rule', (close) => h('div.confirm', h('div', segments({ label: 'What the rule does', value: what, options: [{ value: 'never', title: 'Never run' }, { value: 'runs', title: 'Run without asking' }, { value: 'kind', title: 'Run a whole kind' }] })),
    () => {
      const now = what.value
      return untrack(() => {
        if (now === 'never') return form({ action: block, submit: 'Block it', cancel: close, ready: () => !!text.value.trim() && !never().includes(text.value.trim()), run: () => done(close, blocking(text.peek().trim())) },
          input({ label: 'Command or pattern', value: text, focus: true, help: help(), error: () => (never().includes(text.value.trim()) ? 'It is blocked already.' : '') }))
        if (now === 'runs') return form({ action: allow, submit: 'Let it run', cancel: close, danger: true, ready: () => !!text.value.trim(), run: () => done(close, allow.run([text.peek().trim()])) },
          input({ label: 'Command or pattern', value: text, focus: true, help: 'An exact command, or a pattern in which * stands for anything.' }))
        const found = () => { const q = words.value.trim().toLowerCase(); return known().filter((k) => !q || k.title.toLowerCase().includes(q)) }
        return form({ action: allow, submit: 'Let the whole kind run', cancel: close, danger: true, ready: () => !!kind.value, run: () => done(close, allow.run([kind.peek()])) },
          h('div', { ref: (/** @type {any} */ x) => { el = x } }, search({ value: words, label: 'Find a kind', focus: true, ondown: () => intoList(el) }),
            h('div.opts.kinds', { role: 'radiogroup', 'aria-label': 'Kinds of risky commands', 'data-rows': '' }, each(found, (k) => k.value, (k) => h('button', {
              type: 'button', role: 'radio', 'data-row': '', tabindex: -1, disabled: () => k.value.allowed, 'aria-checked': () => String(kind.value === k.value.value), onclick: () => { kind.value = k.peek().value },
            }, h('b', () => k.value.title), h('span.help', () => (k.value.allowed ? 'Runs without asking already' : k.value.about))), () => h('p.help.none', 'No kind is called that.')))))
      })
    }))
}

/** A command to try, answered by the server as it is typed. @param {{ allow: Action, block: Action, blocking: (value: string) => Promise<any>, never: () => string[] }} o */
function tester({ allow, block, blocking, never }) {
  const text = signal(''), asked = settled(() => text.value.trim(), 250)
  const list = standing()
  const verdict = load(() => { list.value; never(); return asked.value ? ApprovalsService.Test({ command: asked.value }) : null }, { name: 'The verdict' })
  return h('section.tester', h('div.row', h('i.cut.ice'), h('div.grow', input({ label: 'Try a command', value: text, placeholder: 'rm -rf build', help: 'It does not run. The server says what would happen to it.' }))),
    show(verdict, (now) => h('div.verdict', { role: 'status' },
      h('div.row', () => { const [mark, word] = verdicts[now().verdict] ?? ['warn', now().verdict]; return st(mark, word) }, () => tag(now().backendTitle), () => (now().isolated ? tag('sandbox', { ice: true }) : null), h('span.grow'),
        when(() => now().verdict === 'ask-approval', () => button({ title: 'Let exactly this run', run: () => { allow.run([now().command]) } }, { small: true, action: allow })),
        when(() => now().verdict !== 'user-deny' && now().verdict !== 'hardline-deny', () => button({ title: 'Never run it', run: () => { blocking(now().command) } }, { small: true, kind: 'ghost', action: block }))),
      h('p.help', () => inline(now().detail)), () => (now().rule ? h('p.help', 'Rule: ', h('code', now().rule)) : null)), { what: 'The verdict', loading: () => st('run', 'Asking the server') }))
}

/** Rules the server proposes from what was approved most. @param {Action} allow */
function suggestions(allow) {
  const days = signal(''), least = signal('')
  const typed = (/** @type {string} */ v) => (/^\d+$/.test(v.trim()) ? Number(v) : null)
  allow.clear()
  dialog('Suggestions', () => {
    const asked = settled(() => `${typed(days.value) ?? ''} ${typed(least.value) ?? ''}`, 400)
    const list = load(() => {
      const [d, n] = asked.value.split(' ')
      return ApprovalsService.Suggest({ ...(d ? { days: Number(d) } : {}), ...(n ? { minCount: Number(n) } : {}) })
    }, { name: 'The suggestions' })
    return h('div.confirm', h('p.prose', 'What you approved again and again could run without asking.'),
      h('div.row.bottom', input({ label: 'Days of history', value: days, inputmode: 'numeric', placeholder: 'As the server has it', help: '0 looks at all of it.' }), input({ label: 'Times approved', value: least, inputmode: 'numeric', placeholder: 'As the server has it', help: 'At least this often.' })),
      show(list, (now) => h('div.list', each(() => now().proposals, (p) => p.pattern, (p) => h('div.line', h('div.row.apart', h('b', () => p.value.pattern), button({ title: 'Let it run', run: async () => { const o = await allow.run([p.peek().pattern]); if (o.tone !== 'bad') list.reload() } }, { small: true, action: allow })),
        h('p.help', () => `Approved ${p.value.count} times. ${p.value.classes.join(', ')}`), () => p.value.examples.map((x) => h('code.example', x))), () => h('p.help', () => `Nothing was approved ${now().minCount} times or more ${now().days ? `in the last ${now().days} days` : 'so far'} that is safe to let run.`))), { what: 'The suggestions' }), outcome(allow))
  }, { wide: true })
}
