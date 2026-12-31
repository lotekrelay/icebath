// A conversation with the least there is to one: what was said, the requests in place, and a field that keeps what is typed.
import { choose, each, h } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { AgentService } from '../gen/plugins_agent.js'
import { SURFACE } from '../link/host.js'
import { act } from '../link/act.js'
import { did } from '../link/outcome.js'
import { show } from '../link/sessions.js'
import { ongoing, waiting } from '../link/link.js'
import { layout, pageHead } from '../shell/layout.js'
import { openOutside } from '../shell/nav.js'
import { meaningOf, requestCard } from '../ui/request.js'
import { composer } from '../shell/composer.js'

export const chat = {
  id: 'chat', title: 'Chat', letter: 'c',
  pages: [{ id: 'chat', title: 'Chat', console: true, targets: ['resume'], services: ['icebath.plugins.agent.v1.AgentService'], view }],
  commands: () => [],
}

function view(visit) {
  const send = act('Send the message', (text) => AgentService.Send({ sessionId: visit.item.value, text, surface: SURFACE }), (a) => { if (!visit.item.value) visit.go(a.sessionId); return did() })
  const said = signal([])
  const talk = (id) => {
    if (!id) return null
    const s = show('', id)
    s.listen({ restart: () => { said.value = [] }, event: (e) => { if (e.message) said.update((all) => [...all, `${e.message.role}: ${JSON.stringify(e.message).slice(0, 200)}`]) } })
    return null
  }
  return layout({
    head: pageHead({ title: () => ongoing.value?.sessions.find((s) => s.sessionId === visit.item.value)?.title || 'Conversation' }),
    side: h('p.help.pad', () => `${ongoing.value?.sessions.length ?? 0} running`),
    main: [choose(() => visit.item.value, talk), h('div.talk', h('div.talk-in', () => said.value.map((line) => h('p.help', line)),
      each(() => waiting.value.filter((r) => r.session && r.session === visit.item.value), meaningOf, (r) => requestCard(r.peek(), { open: openOutside, say: () => {}, page: () => {}, shown: () => visit.shown.value })))),
    composer({ session: () => visit.item.value, send: (text) => send.run(text), action: send })],
  })
}
