// The Models place: what can answer, on which account, and what it costs. It also brings what the window shows when an action anywhere needs a
// sign-in or a model first.

import { needModel, needSignIn } from './connect.js'
import { editors } from './editors.js'
import { localPage } from './local.js'
import { providersPage } from './providers.js'
import { sharingPage } from './sharing.js'
import { troubled } from './side.js'
import { usagePage } from './usage.js'

/** @type {import('../shell/registry.js').Place} */
export const models = {
  id: 'models', title: 'Models', letter: 'm', count: troubled, editors, sheets: { signin: needSignIn, model: needModel },
  pages: [
    {
      id: 'providers', title: 'Providers', aliases: ['accounts', 'api keys', 'sign in', 'default model', 'fallbacks', 'route', 'catalog', 'codex', 'context window', 'timeouts', 'model overrides'],
      targets: ['model', 'models', 'provider', 'login', 'logout', 'codex'], areas: ['providers', 'models', 'credentials', 'tokenizers', 'codex_app', 'agent.provider', 'agent.model', 'agent.fallback_providers'],
      services: ['icebath.provider.v1.ProviderService', 'icebath.signin.v1.SignInService', 'icebath.plugins.codexappserver.v1.CodexAppService'],
      open: (argument, target) => /** @type {{ item?: string, more?: Record<string, string> }} */ (target === 'codex' ? { more: { view: 'codex' } } : target === 'models' ? { more: { view: 'catalog', q: argument } } : target === 'login' ? { more: { connect: argument || 'any' } } : { item: argument }),
      // What the route shows is chosen there. Everything else is a row of the settings.
      setting: (key) => (key.startsWith('agent.') ? {} : { more: { view: 'settings', setting: key } }), count: troubled, view: providersPage,
    },
    { id: 'local-models', title: 'On this computer', aliases: ['local models', 'llama.cpp', 'download a model', 'gpu', 'engine'], targets: ['llamacpp'], areas: ['llamacpp'], services: ['icebath.plugins.llamacpp.v1.LocalModelsService'], view: localPage },
    { id: 'relay', title: 'Share with other apps', aliases: ['relay', 'sign-in proxy', 'openai compatible', 'api for other programs'], targets: ['signin-proxy'], areas: ['relay', 'signin_proxy'],
      services: ['icebath.plugins.relay.v1.RelayService', 'icebath.proxy.v1.SignInProxyService'], open: (_, target) => ({ more: { tab: target === 'signin-proxy' ? 'proxy' : '' } }), view: sharingPage },
    { id: 'usage', title: 'Usage and cost', aliases: ['spending', 'tokens', 'limits', 'quota', 'insights', 'analytics'], targets: ['insights'], open: () => ({}), view: usagePage },
  ],
}
