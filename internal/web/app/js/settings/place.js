// The Settings place: every setting the server has, the profiles, first-run setup and the languages.

import { AgentService } from '../gen/plugins_agent.js'
import { camel, managedTable, snake } from '../settingsform/managed.js'
import { schema } from '../settingsform/schema.js'
import { allSettings } from './all.js'
import { languagesPage } from './languages.js'
import { profilesPage } from './profiles.js'
import { due, setupPage } from './setup.js'
import { SECTIONS, speechEditors, voicePage } from './voice.js'

/** @type {import('../shell/registry.js').Place} */
export const settings = {
  id: 'settings', title: 'Settings', letter: ',',
  count: due,
  editors: {
    'agent.aliases': managedTable({
      list: () => AgentService.Aliases({}), entries: (a) => a.aliases, fields: ({ hasApiKey, ...alias }) => snake({ ...alias, apiKey: hasApiKey ? schema().mask() : '' }),
      save: (name, entry) => AgentService.SaveAlias({ alias: { ...camel(entry), name } }), named: (a) => a.alias?.name ?? '', remove: (name) => AgentService.RemoveAlias({ name }),
    }),
    'agent.quick_commands': managedTable({
      list: () => AgentService.QuickCommands({}), entries: (a) => a.commands,
      save: (name, entry) => AgentService.SaveQuickCommand({ command: { ...camel(entry), name } }), named: (a) => a.command?.name ?? '', remove: (name) => AgentService.RemoveQuickCommand({ name }),
    }),
    'agent.personalities': managedTable({
      list: () => AgentService.Personalities({}), entries: (a) => a.personalities,
      save: (name, entry) => AgentService.SavePersonality({ personality: { ...camel(entry), name } }), named: (a) => a.personality?.name ?? '', remove: (name) => AgentService.RemovePersonality({ name }),
    }),
    ...speechEditors,
  },
  pages: [
    {
      id: 'general', title: 'All settings', everywhere: true, aliases: ['preferences', 'options', 'configuration', 'config.yaml', '.env', 'environment variables'],
      targets: ['settings'], areas: ['*'], services: ['icebath.config.v1.ConfigService'],
      open: (argument) => ({ more: { setting: argument } }), setting: (key) => ({ more: { setting: key } }),
      view: allSettings,
    },
    {
      id: 'profiles', title: 'Profiles', everywhere: true, aliases: ['accounts', 'persona', 'soul', 'distribution'], targets: ['profile'], services: ['icebath.profile.v1.ProfileService'],
      open: (argument) => ({ item: argument.replace(/^@/, '') }), view: profilesPage,
    },
    {
      id: 'voice', title: 'Voice', aliases: ['speech', 'text to speech', 'speech to text', 'wake word', 'microphone', 'dictation'], targets: ['speech', 'recognition', 'wake'],
      areas: SECTIONS, services: ['icebath.speech.v1.SpeechService'],
      open: (argument, target) => ({ item: ['speech', 'recognition', 'wake'].find((part) => part === argument || part === target) }),
      setting: (key) => ({ item: 'settings', more: { setting: key } }), view: voicePage,
    },
    { id: 'setup', title: 'First-run setup', aliases: ['onboarding', 'getting started', 'blank slate', 'reset settings'], services: ['icebath.setup.v1.SetupService'], count: due, view: setupPage },
    {
      id: 'language', title: 'Languages', aliases: ['translation', 'locale'], areas: ['language'], services: ['icebath.languages.v1.LanguageService'],
      setting: (key) => ({ more: { setting: key } }), view: languagesPage,
    },
  ],
}
