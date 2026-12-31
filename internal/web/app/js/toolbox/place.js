// The Toolbox place: everything the agent can use. Each page is a folder here, and side.js has the column that groups them.

import { browserPage, codes } from './browser/browser.js'
import { outsideEditors } from './browser/editors.js'
import { withoutProfile } from './browser/shared.js'
import { desktopPage, holding } from './desktop/desktop.js'
import { extensionEditor, extensionsPage, openExtensions } from './extensions/extensions.js'
import { counted as extensionsCount } from './extensions/shared.js'
import { hooksPage, openHooks } from './hooks/hooks.js'
import { imagesPage } from './images/images.js'
import { lspPage, openLsp } from './lsp/lsp.js'
import { mcpPage, openMcp } from './mcp/mcp.js'
import { count as mcpCount } from './mcp/servers.js'
import { meetingsPage } from './meetings/meetings.js'
import { memoryPage, openMemory } from './memory/memory.js'
import { openSkills, skillsEditor, skillsPage } from './skills/skills.js'
import { counted as skillsCount } from './skills/shared.js'
import { spotifyPage } from './spotify/spotify.js'
import { countTools, toolsPage } from './tools/tools.js'
import { webPage } from './web/web.js'

/** @type {import('../shell/registry.js').Place} */
export const toolbox = {
  id: 'toolbox', title: 'Toolbox', letter: 'b',
  editors: { ...outsideEditors, skills: skillsEditor, extensions: extensionEditor },
  pages: [
    {
      id: 'tools', title: 'Tools', aliases: ['toolsets', 'functions', 'capabilities', 'vision', 'code execution'], areas: ['tools', 'auxiliary.vision', 'auxiliary.video'],
      services: ['icebath.tools.v1.ToolService'], count: countTools, view: toolsPage,
    },
    {
      id: 'mcp', title: 'MCP servers', aliases: ['connectors', 'model context protocol', 'integrations'], targets: ['mcp-events', 'connections'], areas: ['tools.mcp', 'auxiliary.mcp'],
      services: ['icebath.plugins.mcp.v1.McpService'], open: openMcp, count: mcpCount, view: mcpPage,
    },
    {
      id: 'skills', title: 'Skills', aliases: ['skill hub', 'curator', 'design packs', 'bundles', 'instructions'], targets: ['curator', 'design'], areas: ['skills', 'curator', 'auxiliary.curator'],
      services: ['icebath.plugins.skills.v1.SkillsService', 'icebath.plugins.curator.v1.CuratorService', 'icebath.plugins.design.v1.DesignService'], open: openSkills, count: skillsCount, view: skillsPage,
    },
    {
      id: 'extensions', title: 'Extensions', aliases: ['plugins', 'packs', 'widgets', 'pets', 'hatch'], targets: ['pets', 'hatch'], areas: ['extensions', 'widgets', 'auxiliary.extensions', 'auxiliary.extensions_images'],
      services: ['icebath.extensions.v1.ExtensionService', 'icebath.extensions.v1.WidgetService', 'icebath.plugins.pet.v1.PetService'], widgets: true, open: openExtensions, count: extensionsCount, view: extensionsPage,
    },
    {
      id: 'memory', title: 'Memory', aliases: ['notes', 'journey', 'what it learned', 'about you'], targets: ['journey'], areas: ['memory', 'auxiliary.background_review', 'auxiliary.memory_query_rewrite'],
      services: ['icebath.memory.v1.MemoryService'], open: openMemory, view: memoryPage,
    },
    {
      id: 'browser', title: 'Browser', aliases: ['autofill', 'vault', 'chromium', 'camofox', 'passwords', 'accounts', 'cards'], targets: ['vault'], areas: ['browser', 'vault', 'auxiliary.camofox_vision'],
      services: ['icebath.plugins.browser.v1.BrowserService', 'icebath.vault.v1.VaultService'],
      // /browser names a place it runs, and /vault a password manager or the key of the vault.
      open: (argument, target) => ({ item: withoutProfile(argument), more: { tab: target === 'vault' ? 'autofill' : '' } }),
      count: () => ({ n: codes().length, need: true }), view: browserPage,
    },
    {
      id: 'desktop', title: 'Desktop', aliases: ['computer use', 'screen', 'vnc', 'mouse and keyboard'], targets: ['computer'], areas: ['bot_desktop', 'tools.computer_use'],
      services: ['icebath.botdesktop.v1.DesktopService', 'icebath.plugins.computeruse.v1.ComputerUseService'],
      // /desktop opens on the screen, whatever verb it ran, and /computer on the driver.
      open: (_, target) => ({ more: { tab: target === 'computer' ? 'computer' : '' } }),
      count: () => ({ n: holding.value ? 1 : 0, need: true }), view: desktopPage,
    },
    { id: 'lsp', title: 'Language servers', aliases: ['diagnostics', 'code intelligence', 'language server protocol'], areas: ['tools.lsp'], services: ['icebath.plugins.lsp.v1.LspService'], open: openLsp, view: lspPage },
    { id: 'web', title: 'Web search', aliases: ['search engine', 'page reading', 'x search', 'blocklist'], areas: ['web', 'tools.web', 'tools.x_search'], services: ['icebath.plugins.web.v1.WebService'], open: (argument) => ({ item: withoutProfile(argument).split(/\s/)[0] }), view: webPage },
    { id: 'images', title: 'Images and video', aliases: ['image generation', 'video generation', 'pictures'], targets: ['videos'], areas: ['image_gen', 'video_gen'], services: ['icebath.plugins.generate.v1.GenerateService'],
      open: (argument, target) => ({ item: withoutProfile(argument), more: { tab: target === 'videos' ? 'videos' : '' } }), view: imagesPage },
    {
      id: 'meetings', title: 'Meetings', aliases: ['google meet', 'teams', 'transcript', 'summaries'], targets: ['meet', 'teams-pipeline'],
      areas: ['meet', 'teams_pipeline', 'msgraph', 'auxiliary.meeting_summary', 'auxiliary.teams_meeting_summary'],
      services: ['icebath.plugins.googlemeet.v1.MeetService', 'icebath.plugins.teamspipeline.v1.TeamsPipelineService'],
      open: (_, target) => ({ more: { tab: target === 'teams-pipeline' ? 'teams' : '' } }), view: meetingsPage,
    },
    { id: 'spotify', title: 'Spotify', aliases: ['music', 'playback'], areas: ['tools.spotify'], services: ['icebath.plugins.spotify.v1.SpotifyService'], view: spotifyPage },
    {
      id: 'hooks', title: 'Hooks', aliases: ['shell hooks', 'events', 'nemo relay', 'outbound webhooks'], targets: ['nemorelay'], areas: ['hooks', 'nemo_relay'],
      services: ['icebath.plugins.hooks.v1.HooksService', 'icebath.plugins.nemorelay.v1.NemoRelayService'], open: openHooks, view: hooksPage,
    },
  ],
}
