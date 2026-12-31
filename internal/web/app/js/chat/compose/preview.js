// The card of a link in the draft: what the server's services say about a pull request or an issue, and the way to attach it as a reference.

import { choose, h, when } from '../../core/dom.js'
import { settled } from '../../core/settled.js'
import { computed } from '../../core/signal.js'
import { ReferencesService, Stage } from '../../gen/references.js'
import { load } from '../../link/load.js'
import { ago } from '../../ui/format.js'
import { button, st, tag } from '../../ui/parts.js'
import { linksIn } from './text.js'

/** @typedef {import('../../gen/references.js').PreviewResponse} Card */

/** How long a link stands in the draft before the server looks it up, which can go out to the service. */
const AFTER = 400

/** The mark for how far along an item is. @type {Record<string, import('../../ui/parts.js').Mark>} */
const marks = { [Stage.DRAFT]: 'off', [Stage.WAITING]: 'off', [Stage.ACTIVE]: 'on', [Stage.DONE]: 'done', [Stage.DROPPED]: 'fail' }

/** @param {import('../chat.js').Chat} chat @param {import('./edit.js').Editor} edit */
export function linkCard(chat, edit) {
  const links = computed(() => linksIn(edit.text), (a, b) => a.join() === b.join())
  const services = load(() => (links.value.length ? ReferencesService.Previewers({ profile: chat.profile }) : null), { name: 'The link previews' })
  /** @param {string} link */
  const serviceOf = (link) => { try { const { host } = new URL(link); return services.value?.previewers.find((p) => p.hosts.some((x) => x === host || host === `www.${x}`)) } catch { return undefined } }
  /** The last link that a service previews. */
  const link = computed(() => links.value.findLast((l) => serviceOf(l)) ?? '')
  const lacks = () => (link.value ? serviceOf(link.value)?.lacks ?? '' : '')
  const asked = settled(() => (lacks() ? '' : link.value), AFTER)
  const card = load(async (call) => {
    const at = asked.value, profile = chat.profile
    if (!at) return null
    const found = await call(ReferencesService.Preview({ profile, link: at }))
    /** @type {string[]} */
    let more = []
    // Both answer from the lookup the card came from. The card stands without them.
    try {
      if (found.kind === 'pull_request') more = pullFacts(await call(ReferencesService.PullRequest({ profile, link: found.url || at })))
      else if (found.kind === 'issue') more = issueFacts(await call(ReferencesService.Issue({ profile, link: found.url || at })))
    } catch { /* The service of this item has no fields of its own. */ }
    return { link: at, found, more: more.length ? more : found.facts.map((f) => `${f.title} ${f.value}`) }
  }, { name: 'The preview of the link' })

  const now = () => {
    if (!link.value) return ''
    if (lacks()) return 'lacks'
    if (asked.value !== link.value) return ''
    // A link that leads to nothing the service previews says nothing.
    if (card.state === 'broken') return card.error?.code === 'invalid_argument' ? '' : 'broken'
    return card.value?.link === link.value ? 'card' : 'loading'
  }
  return choose(now, (what) => {
    switch (what) {
      case 'lacks': return h('p.linkcard.help', lacks)
      case 'loading': return h('p.linkcard.help', st('run', 'Looking at the link'))
      case 'broken': return h('p.linkcard.help', 'No preview of the link. ', () => card.error?.message ?? '')
      case 'card': return when(() => !!card.value, () => cardOf(/** @type {NonNullable<typeof card.value>} */ (card.value)))
    }
    return null
  })

  /** @param {{ link: string, found: Card, more: string[] }} c */
  function cardOf({ link: at, found, more }) {
    const facts = [...more, ...(found.updatedAt ? [`updated ${ago(new Date(found.updatedAt))}`] : []), ...(found.private ? ['private'] : [])]
    return h('div.linkcard', { role: 'group', 'aria-label': `Preview of ${found.name}` },
      h('div.row', st(marks[found.stage] ?? 'on', found.state), h('b', found.name), h('span.muted', `${found.sourceTitle} ${found.kindTitle.toLowerCase()}`), h('span.grow'),
        found.reference ? button({ title: 'Attach it', run: () => { edit.focus(); edit.swap(at, found.reference) } }, { small: true }) : null),
      h('p.t', found.title), h('p.help', facts.join(', ')), found.excerpt ? h('p.help.ex', found.excerpt) : null,
      found.labels.length ? h('div.row.tags', found.labels.map((l) => tag(l.name))) : null,
      found.stale ? h('p.help', `This is how it was earlier, because ${found.sourceTitle} limits requests.`) : null)
  }
}

/** @param {import('../../gen/references.js').PullRequestResponse} p */
const pullFacts = (p) => [
  p.author && `by ${p.author}`, p.headRef && `${p.headRef} into ${p.baseRef}`,
  p.additions !== null && p.deletions !== null && `+${p.additions} −${p.deletions}${p.changedFiles !== null ? ` in ${p.changedFiles} ${p.changedFiles === 1 ? 'file' : 'files'}` : ''}`,
].filter((x) => typeof x === 'string' && x !== '').map(String)

/** @param {import('../../gen/references.js').IssueResponse} i */
const issueFacts = (i) => [i.priorityLabel, i.teamName && `team ${i.teamName}`, i.projectName && `project ${i.projectName}`, i.assignee && `assigned to ${i.assignee}`].filter(Boolean)
