// Publishing a skill of this profile to a registry, with what that registry asks for.

import { each, h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { SkillsService } from '../../gen/plugins_skills.js'
import { load } from '../../link/load.js'
import { did, failed } from '../../link/outcome.js'
import { form, input, select } from '../../ui/fields.js'
import { dialog } from '../../ui/overlay.js'
import { empty, note, show } from '../../ui/parts.js'
import { lined, lines, troubles } from './shared.js'

/** @param {import('../../gen/plugins_skills.js').Skill} s */
export function publishSkill(s) {
  const folder = s.path.replace(/[\\/][^\\/]*$/, '')
  dialog(`Publish ${s.name}`, (close) => {
    const targets = load(() => SkillsService.PublishTargets({}), { name: 'The registries' })
    const to = signal('')
    const given = signal(/** @type {Record<string, string>} */ ({}))
    const target = () => targets.value?.targets.find((t) => t.name === to.value) ?? targets.value?.targets[0]
    const publish = lined('Publish the skill', () => SkillsService.Publish({ path: folder, to: target()?.name ?? '', values: Object.fromEntries((target()?.asks ?? []).map((a) => [a.name, given.peek()[a.name]?.trim() ?? '']).filter(([, v]) => v)) }),
      (m, all) => (m.ok ? did(`${s.name} is published.`) : failed(troubles(all) || 'It was not published. The lines above say why.')))
    return h('div.confirm', show(targets, (now) => (!now().targets.length ? empty('No registry takes skills', 'The server knows none that a skill can be published to.')
      : form({ action: publish, submit: 'Scan and publish it', cancel: close, run: () => publish.run(), ready: () => !target()?.lacks && (target()?.asks ?? []).every((a) => !a.need || !!given.value[a.name]?.trim()) },
        h('p.prose', 'Everybody can read what is published. The skill is scanned first, and one the scan calls dangerous is not sent.'),
        select({ label: 'Where to', value: { get value() { return target()?.name ?? '' }, set value(v) { to.value = v } }, focus: true, options: () => now().targets.map((t) => ({ value: t.name, title: t.title })), help: () => target()?.about }),
        () => (target()?.lacks ? note('warn', target()?.lacks) : null),
        each(() => target()?.asks ?? [], (a) => a.name, (a) => input({ label: a.value.need ? a.value.title : `${a.value.title}, if you like`, help: a.value.about, value: { get value() { return given.value[a.value.name] ?? '' }, set value(v) { given.value = { ...given.peek(), [a.peek().name]: v } } } })),
        lines(publish, 'What publishing did'))), { what: 'The registries' }), when(() => publish.outcome.value?.tone === 'good', () => h('p.help', 'You can close this.')))
  }, { wide: true })
}
