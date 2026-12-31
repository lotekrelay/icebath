// The Messaging place: the chat apps the agent is reached through, the rooms it sits in, who may talk to it, its bots, and other icebaths.

import { asking } from './access.js'
import { appsPage, openedAt, SECTIONS as APPS, settingAt } from './apps.js'
import { botsPage, SECTIONS as BOTS } from './bots.js'
import { needing } from './chatapps.js'
import { peersPage, SECTIONS as PEERS } from './peers.js'
import { peoplePage, SECTIONS as PEOPLE } from './people.js'
import { roomsPage, SECTIONS as ROOMS, waitingRooms } from './rooms.js'

/** What waits for the person anywhere in the place. */
function count() {
  const n = [needing(), waitingRooms(), asking()].reduce((sum, c) => sum + (c?.n ?? 0), 0)
  return n ? { n, need: true } : null
}

/** @type {import('../shell/registry.js').Place} */
export const messaging = {
  id: 'messaging', title: 'Messaging', letter: 'g', count,
  pages: [
    {
      id: 'chat-apps', title: 'Chat apps', aliases: ['messengers', 'gateway', 'channels', 'platforms', 'home chat'], targets: ['chatapps'], areas: APPS, count: needing, open: openedAt, setting: settingAt, view: appsPage,
      services: ['icebath.setup.v1.ChatAppsService', 'icebath.gateway.v1.GatewayService', 'icebath.plugins.messaging.v1.MessagingService'],
    },
    { id: 'rooms', title: 'Rooms', aliases: ['group discussion', 'team'], areas: ROOMS, count: waitingRooms, services: ['icebath.plugins.rooms.v1.RoomsService'], view: roomsPage },
    { id: 'people', title: 'People', aliases: ['access', 'allowlist', 'pairing codes', 'blocked'], targets: ['pairing', 'connector'], areas: PEOPLE, count: asking, open: (_, target) => ({ more: { tab: target === 'connector' ? 'linked' : 'waiting' } }), services: ['icebath.gateway.access.v1.AccessService', 'icebath.plugins.connector.v1.ConnectorService'], view: peoplePage },
    { id: 'bots', title: 'Bots', aliases: ['teammates', 'agents'], areas: BOTS, setting: (key) => ({ more: { view: 'settings', setting: key } }), services: ['icebath.plugins.bots.v1.BotsService'], view: botsPage },
    { id: 'peers', title: 'Other icebaths', aliases: ['peers', 'pair', 'remote agents'], areas: PEERS, setting: (key) => ({ more: { view: 'settings', setting: key } }), services: ['icebath.peers.v1.PeersService'], view: peersPage },
  ],
}
