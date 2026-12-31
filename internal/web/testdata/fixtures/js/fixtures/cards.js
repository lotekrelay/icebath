// A conversation with the least there is to one: what was said, every request in place, and a field that keeps what is typed. The real page shows one
// card at a time, so what several cards do beside each other is tried here.
import { choose, each, h } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { AgentService } from '../gen/plugins_agent.js'
import { SURFACE } from '../link/host.js'
import { act } from '../link/act.js'
import { did } from '../link/outcome.js'
import { show } from '../link/sessions.js'
import { ongoing, waiting } from '../link/link.js'
import { layout, pageHead } from '../shell/layout.js'
import { messageDraft, openOutside } from '../shell/nav.js'
import { outcome } from '../ui/parts.js'
import { meaningOf, requestCard } from '../ui/request.js'

export const cardsPage = { id: 'cards', title: 'Cards', view }

function view(visit) {
  const send = act('Send the message', (text) => AgentService.Send({ sessionId: visit.item.value, text, surface: SURFACE }), (a) => { if (!visit.item.value) visit.go(a.sessionId); return did() })
  const said = signal([])
  const talk = (id) => {
    if (!id) return null
    const s = show('', id)
    s.listen({ restart: () => { said.value = [] }, event: (e) => { if (e.message) said.update((all) => [...all, `${e.message.role}: ${JSON.stringify(e.message).slice(0, 200)}`]) } })
    return null
  }
  const field = (id) => {
    const text = messageDraft(id)
    return h('div.composer', h('div.box', h('div.t', h('span'), h('textarea', { rows: 1, 'aria-label': 'Message', 'data-focus': true, value: text, oninput: (e) => { text.value = e.target.value },
      onkeydown: (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); if (text.value.trim()) send.run(text.value).then((o) => { if (o.tone !== 'bad') text.value = '' }) } } }))), outcome(send))
  }
  return layout({
    head: pageHead({ title: () => ongoing.value?.sessions.find((s) => s.sessionId === visit.item.value)?.title || 'Conversation' }),
    side: h('p.help.pad', () => `${ongoing.value?.sessions.length ?? 0} running`),
    main: [choose(() => visit.item.value, talk), h('div.talk', h('div.talk-in', () => said.value.map((line) => h('p.help', line)),
      each(() => waiting.value.filter((r) => r.session && r.session === visit.item.value), meaningOf, (r) => requestCard(r.peek(), { open: openOutside, page: () => {}, shown: () => visit.shown.value })))),
    choose(() => visit.item.value, field)],
  })
}
