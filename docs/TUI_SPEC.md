# Icebath Terminal UI Specification

Module: `github.com/lotekrelay/icebath/v3` | Server SDK: `github.com/lotekrelay/icebath-server/v2` | Framework: `github.com/lotekrelay/matrix`

## 1. Core Model

- **Text Mode first**: BMP Unicode cells (zero Nerd Font PUA); progressive Pixel Mode parity.
- **Launch**: Flush-left, full-width into `Conversations` (`Chat`); zero top-bar tabs, dropdowns, hamburgers, or footer bar; Palette-first (`Ctrl+K`).
- **Split**: 4 Live Canvases (stateful work) vs. 1 unified `Settings` (6 domain-free one-word categories, 37 one-word leaves, zero vendor category/leaf titles, zero Companion Pets).
- **Surface vs. border**: Never border a container whose background differs from its parent; separate tonal surfaces with hairlines; border only `Plain` surfaces.
- **Truncation and protocol**: Layout-driven truncation with 1-step full-value reconciliation before approvals; borderless tooltips only for icon-only, shortcut, or truncated controls. RPC, transcript, config write/reset/consent/watch, and 18-picker protocols follow `FRONTEND_CONTRACT.md`.

## 2. Top Bar and Command Palette

- **Top Bar** (bottom hairline; zero tabs):
  - **Left**: `ice┃bath` (resets to `Conversations`), `/`, Context Crumb (`New conversation`; `<session-title>` -> Session Details; `<Canvas>` or `<Canvas> / <Sub-view>` -> Palette; `Settings / <Category>` -> Palette).
  - **Right**: Conditional live indicators (0 cells idle: `❚❚ PAUSED` -> Emergency Stop, `● Voice`/`● Dictating`/`◎ Wake`, `● <N>` -> `Activity`, wide `↑ vX.Y` -> `System / Updates`); wide `local`/host (`System / Server`), `@<profile>` (`Profiles` dialog); always-legible Palette trigger (`Search`/`Jump`, `Ctrl+K`, never bare icon); Notifications bell (`Alt+N`, unread/blocking badge, right drawer); Help (`?`, shortcuts modal).
- **Command Palette (`Ctrl+K`)**: Top-anchored borderless overlay, **fixed height** (zero jump on scroll/filter), auto-focused `⌕` input, single-row scopes (`All`, `Sessions`, `Settings`, `Actions`, `/Commands`, `Skills`), reserved scrollbar, footer (count, description/keys).
  - **Browse (empty `All`)**: optional `<- Return`, **`CANVASES`** (all 4) and **`SETTINGS`** (all 6) at top, then **`RECENT SESSIONS`** and **`QUICK ACTIONS`** (`New chat`, `Toggle sessions`, `Toggle models`, `Toggle theme`, `Emergency stop`, `Run shell !`).
  - **Fuzzy search**: Multi-token AND across Canvases, Settings categories, 37 leaves/sub-views, Actions, live `ConfigService` keys, non-archived Sessions, deduplicated `/Commands`, Skills. Leading `/` boosts `/Commands`/`Skills` non-destructively; canonical `/commands` fold into keywords.

## 3. Navigation Contract

- **5 `ViewID`s**: `Conversations` (default), `Work`, `Automations`, `Activity`, `Settings`. **6 `SettingsCategory` values**: `General`, `Security`, `Integrations`, `Extensions`, `Data`, `System`.
- **`nav.Route`**: `View`, `Category`, `Leaf`, `Tab`, `Target`, `Argument`, `Extension`, `IsWidget`, `NavSeq`.
- **`nav.Stack`**: `NavPush` (`Configure ->`, header indicators, cross-canvas jumps; bounded deduped stack with selection/overlay), `NavReplace` (in-surface tabs/sub-views, Settings tree; keeps `Back`), `NavReset` (brand click clears `Back` to `Conversations`).
- **`Configure ->` / `Esc`**: Canvases link out via borderless `Configure <noun> ->` (`NavPush`) while staying warm (scroll, draft, selection, sidepanels); `Esc` or `<- Return` pops back and refreshes state.
- **`Esc` precedence**: (1) confirms, (2) modals/drawers (Palette clears query first), (3) inline/composer edit, (4) `navStack.Pop()` (or `Conversations`), (5) narrow detail -> list, (6) `Conversations` root: interrupt Voice -> finish Dictation -> stop turn.

## 4. Live Canvases

Wide: 2-pane split; narrow: list/detail (`<- Back`) or drawers. 1-row 1-word sub-bar on `Work`, `Automations`, `Activity`, and non-Chat `Conversations`; none on Primary `Chat`.

### Conversations (Default): `Chat`, `Rooms`, `Bots`, `Meetings`
- **Chat dual sidepanels**: `Sessions` left (sub-view switch, `+ New chat`/`New in folder` gated on `HasModel`, filter, `Pinned`/`Active`/`Recent`/`Archived`, item menu) and `Models` right (`Configure ->`, fuzzy filter, provider groups, active dot, unconfigured connect). Wide docks both; medium docks one; narrow uses drawers; narrow drag snaps shut.
- **Above-composer rail**: Hairline + borderless 1-row strip: left `◧ Sessions`, `+ Files` (staged chips above when non-empty), edit/queue state; right `<model> · <effort>` (`SessionSettingsDialog`), token meter, `■ Stop` or `Configure model ->` (`!HasModel`), `Models ◨`.
- **Full-width composer**: Flush recessed well locked across states; multiline `/`, `@`, `!` (`SlashService`, `ReferencesService`, `LineService`), file drops, clipboard images, PDF pages, paste collapse.
- **Flow and transcript**: Welcome stages attachments until submit (optimistic first turn) + quick-jump strip (`Work`, `Automations`, `Activity`, `Settings`, `Ctrl+K`). Deterministic `/new`, `/clear`, `/reset` (`AgentService.Command`). 10 `ToolResult` kinds (`DIFF`, `TERMINAL`, `FILE_READ`, `DELEGATION`, `TASK_LIST`, `SEARCH_RESULTS`, `CONTENT_BLOCKS`, `MEDIA_IMAGE`/`VIDEO`, `CONNECTIONS`, `CLARIFY`), folded tools, clickable remedies.
- **Rooms** (`RoomsService`): `FollowRoom`, files, presence, members (`-> integrations.channels`). **Bots** (`BotsService`): roster, threads/outbox. **Meetings** (`MeetService`): `Join`/`Speak`/`Leave`, transcript, recordings (`-> integrations.meetings`).

| Canvas | Sub-View | Services and Interaction | `Configure ->` |
|---|---|---|---|
| **Work** | **Boards** | `KanbanService`: `Kanban`/`Swarms`, columns + Inspector (wide), segmented + modal (narrow) | `general.defaults` |
| | **Projects** | `ProjectService`, `VerifyService`: git status, links, `Verify` runner | `general.defaults` |
| | **Files** | `WorkspaceService`, `WorktreeService`: `Files`/`Worktrees`, editor/diff, worktree ops | `general.defaults`, `data.storage` |
| | **Checkpoints** | `CheckpointService`: timeline (`List`/`Diff`/`Restore`) | `data.storage` |
| | **Goals** | `AgentService`: goals, criteria, gates, `Pause`/`Resume`/`Wake` | `general.defaults` |
| **Automations** | **Schedules** | `CronService`: cron CRUD/trigger, countdown, inline Inbox | `general.defaults` |
| | **Loops** | `LoopsService`: loops/heartbeats, tick, pause/resume/stop | `general.defaults` |
| | **Webhooks** | `WebhooksService`: HTTP triggers, secret rotation, test, deliveries, renew | `integrations.relays`, `extensions.hooks` |
| | **Batches** | `BatchService`: runs, progress, row inspector, pause/cancel, JSONL export | `data.storage` |
| **Activity** | **Overview** | `RunnerService`, `VoiceService`, `TeamsPipelineService`, `AgentService`: 4 KPIs, runs, services, jobs, deliveries, dead targets, voice, pipelines, sessions | `system.diagnostics` |
| | **Subagents** | `AgentService`: `Live`/`Trees`, tail, `Steer`, `Interrupt`, `Pause`, compare | `general.defaults` |
| | **Processes** | `ProcessService`: PTY console, PID/elapsed, stream, `stdin` | `security.sandbox` |
| | **Peers** | `PeersService`: peers, remote runs (`Start`/`Status`/`Stop`/`Forget`, transcript) | `integrations.peers` |
| | **Logs** | `LogsService`: masked stream, levels, subsystem, `Pause`/`Follow`, inspector | `system.telemetry` |
| | **Desktop** | `DesktopService`: lease, `Take control`/`Release`, `Refresh`, overlay | `extensions.desktop` |

## 5. Uniform Settings Engine

- **Single-owner rule**: `settings.Registry.Register` panics at init on duplicate `ConfigService`/`OPEN_VIEW` claims. Excludes `Internal`/`CoveredBy`/`EntryOf`. `wayOut(key)` walks `claimOwner[at]` -> `cmp.Or(sec.Into, sec.Parent)` -> prefixes -> `AreaOf` -> `Domain.Service`. Unknown `extensions.*` -> `extensions.plugins`; unknown areas -> synthesized `Extensions`/`System` leaves; orphans -> conditional `System / Other`. `Setting.custom` hides `ManagedKeys`, renders `CustomEditor`, or links to owner.
- **3-part renderer**: Left rail (wide 2-level tree; narrow select+filter) filters in place (local + `ConfigService.Find`, badges, highlights; raw files only in `System / Config`). Right pane: **(1) Header** (`<- Return`, title, badge, actions), **(2) Items/Actions** (list/tabs + detail, or `InlineWorkflow` slot for `Providers`, `Voice`, `Vault`, `Diagnostics`, `Usage`, `Config`), **(3) Owned Config** (`!Advanced` rows; `Advanced` accordion, auto-expanded on search/deep-link).

### 6 Categories to 37 Leaves (`<category>.<leaf>`)

| Category | Leaf | Exclusive `ConfigService` Claims | Bound Services |
|---|---|---|---|
| **General** | Preferences | `general` (`into`: `language`, `network`, `settings`) | `LanguageService`, Appearance, `AgentService.ReloadEnv` |
| | Defaults | `agent` (`prompt`, `loop`, `goals`, `busy_input_mode`, `quick_commands`), `context` (`compression`, `trim`), `prompt_cache`, `references`, `delegation`, `projects`, `tools.worktrees`, `tools.verify`, `kanban` (`dispatch`, `health`), `cron`, `loops`, `runner`, `batch`, `auxiliary.{goal_judge,monitor,triage_specifier,kanban_*}` | `PromptService`, `AgentService` (Quick Commands), `WorkspaceService.Trust`, `KanbanService.ConfigureOrchestration` |
| | Voice | `voice` (`into`: `stt`, `tts`, `wake_word`; `voice.live`, `voice.here`, STT/TTS/Wake backends) | `SpeechService`, `VoiceService` (config) |
| | Setup | `setup` (overrides `into: general`) | `SetupService` (`Onboarding`) |
| **Security** | Profiles | `profiles`, `agent.personalities` | `ProfileService`, `AgentService` (Personalities) |
| | Credentials | `secrets` (+children), `credentials` | `SecretService`, `SignInService` (`List`/`Renew`/`SignOut`) |
| | Vault | `vault` (+children) | `VaultService` |
| | Approvals | `approvals`, `pause`, `auxiliary.approval` | `ApprovalsService`, `PauseService` (policy) |
| | Sandbox | `terminal` (`into`: `tools.terminal`; backend children) | `BackendService` |
| | Egress | `proxy` (overrides `into: terminal`) | `EgressService` |
| | Audit | `security` (`into`: `security_host`), `security_guidance`, `osv` | `SecurityService`, `SecurityGuidanceService` |
| **Integrations** | Providers | `providers` (+children), `models` (`models.guards`), `transports`, `tokenizers`, `agent.{provider,model,fallback_providers,moa,aliases}`, `llamacpp` (overrides `into: providers`), `codex_app`, `acp`, `auxiliary` (unclaimed) | `ProviderService`, `LocalModelsService`, `CodexAppService`, `AgentService` (`Aliases`/`CheckFallbacks`); tabs: `Providers`, `Local`, `Bridges`, `Aliases` |
| | Channels | `gateway` (`into`: `gateway.*`, 28 platforms), `bots`, `rooms` (config) | `ChatAppsService`, `GatewayService`, `ConnectorService`, `AccessService` |
| | Meetings | `meet`, `teams_pipeline`, `msgraph`, `auxiliary.*meeting_summary` | Meeting config |
| | Relays | `relay`, `signin_proxy`, `api`, `webhook_listener` | `RelayService`, `SignInProxyService` |
| | Peers | `peers` | `PeersService` (CRUD) |
| | Search | `web` (`into`: `tools.web`, `web.blocklist`), `tools.x_search` | `WebService` |
| | Media | `image_gen`, `video_gen`, `tools.spotify` | `GenerateService`, `SpotifyService`; tabs: `Images`, `Videos`, `Playback` |
| **Extensions** | Tools | `tools` (`files`, `vision`, `code_execution`), `auxiliary.{vision,video}` | `ToolService` |
| | MCP | `tools.mcp` (`tools.mcp.serve`, dynamic sections), `auxiliary.mcp` | `McpService` |
| | LSP | `tools.lsp` | `LspService` |
| | Browser | `browser` (+children), `auxiliary.camofox_vision` | `BrowserService` |
| | Desktop | `bot_desktop`, `tools.computer_use` | `ComputerUseService`, `DesktopService` (`Install`/`Switch`) |
| | Skills | `skills` (`hub`, `values`, `curator`, `design`), `auxiliary.curator` | `SkillsService`, `CuratorService`, `DesignService` |
| | Hooks | `hooks` (`hooks.shell`, `hooks.spill`, `hooks.nemo_relay`) | `HooksService`, `NemoRelayService` |
| | Plugins | `extensions` (dynamic `into: extensions`), `widgets`, `auxiliary.extensions*` | `ExtensionService`, `WidgetService` |
| **Data** | Memory | `memory` (+children), `auxiliary.{background_review,memory_query_rewrite}` | `MemoryService` (staged review) |
| | Storage | `sessions` (`sqlite`, `auto_continue`, `into: media`), `tools.checkpoints`, `disk_cleanup`, `trajectories`, `auxiliary.trajectory_summary` | `SessionService` (store/prune/archive/maintain/repair), `DiskCleanupService`, `CheckpointService` (store), `WorktreeService` (audit/prune), `KanbanService` (GC/repair), `TrajectoriesService` |
| | Backups | `backup` | `BackupService` (`Archive Transfer`) |
| | Migration | `migrate` | `MigrateService`, `SessionService` (importers) |
| | Usage | Read-only | `SessionService` (`GetUsageInsights`/`GetUsageAnalytics`) |
| **System** | Server | `server`, `webapp`, `launch`, `lifecycle`, `power` | `ServerService` (`Link`), `RemoteService`, `DaemonService`, `WebappService`, `DeviceBridge` |
| | Packages | `packages` (`into`: `packages_downloads`, `packages_path`) | `PackageService`, `ShellPathService` |
| | Updates | `updates`, `uninstall` | `UpdateService`, `UninstallService` |
| | Diagnostics | `doctor`, `debug`, `diagnostics`, `status` | `DoctorService`, `StatusService`, `DebugService`, `DiagnosticsService`, `MachineService`, `AgentService.GetHostBattery` |
| | Telemetry | `monitoring` (`export`, `langfuse`), `logging` | `MonitoringService` |
| | Config | Raw files, `.env` (no claims) | `ConfigService` (`Files`/`Read`/`Write`/`Seed`/`Check`/`Show`/`Value`, `.env` `Set`/`Unset`) |

## 6. On-Demand Overlays

1. **Onboarding** (`SetupService`): Skippable modal (`General / Setup`, Palette); `Setup preset` (`Quick`/`Full`/`Minimal`) confirms before mutations; checklist uses `Configure ->`; single `Reset` menu, `Skip`, one CTA (transient toast).
2. **Prompt Dock**: Above composer rail (or floating), `1 / N` pager, full-screen expand modal. 7 blocking kinds: (1) Approvals (`AgentService`, `RoomsService`, `ProviderService`), (2) Local Device Bridge (`DeviceService`, hidden-char reveal), (3) Question Batch (`AgentService`), (4) Sudo/Desktop Passwords (`SudoService`, `DesktopService`), (5) Browser OTP (`BrowserService`), (6) Skill Secret (`SkillsService`), (7) MCP Connect/OAuth (`McpService`, `SignInService`). Staged writes (`MemoryService`, `SkillsService`) surface non-blocking in Bell/Settings.
3. **Voice HUD**: Absent idle (`◎ Wake` in Top Bar); active 1-row borderless bar (`Hearing`/`Speaking`/`Thinking`, Braille meter, transcript tail, `Interrupt`/`Done`/`Stop`).
4. **Sign-In Sheet** (`SignInService`): All subjects; unclipped URL, open/copy, device code, file picker, conditional redirect paste.
5. **Archive Transfer**: Shared `Export`/`Import` modal (file picker, SHA-256 progress, remotes) for Sessions, Profiles, Backups.
6. **Emergency Stop** (`Alt+.`, `PauseService`): Danger-tinted modal listing active turns/jobs/loops/processes with `Pause`/`Resume` toggle.
7. **Desktop View and Widgets**: Full-viewport `DesktopService` overlay (`Activity:Desktop`, `OPEN_VIEW:desktop`); on-demand `WidgetService` drawer/modal (`Extensions / Plugins`, `OPEN_WIDGET`).

## 7. Global Keyboard Shortcuts

| Chord | Scope | Action |
|---|---|---|
| `Ctrl+K` | Global | Toggle Command Palette |
| `Esc` | Global | Precedence ladder (Section 3) |
| `Ctrl+B` | Non-input / Shell | Toggle Sessions sidepanel |
| `Alt+M` | Global | Toggle Models sidepanel |
| `Ctrl+N` | Non-input / Shell | New chat (`HasModel` gated) |
| `Alt+V` | Global | Toggle hands-free voice |
| `Alt+D` | Non-input / Shell | Dictate into composer |
| `Alt+N` | Global | Toggle Notifications drawer |
| `Alt+T` | Global | Toggle Dark / Light theme |
| `Alt+.` | Global | Emergency Stop (over modals) |
| `Ctrl+Q` | Global | Graceful quit (`Parting` -> `Depart`) |
| `?` | Non-input | Open `Keyboard shortcuts` modal |

## 8. `UI_ACTION_KIND_OPEN_VIEW` Resolver (127 Keys)

| Destination | Mapped Targets |
|---|---|
| `Conversations:Chat` | `resume`, `search`, `queue`, `model` (Model picker), `context`, `history`, `reasoning` |
| `Conversations:Rooms` / `Bots` / `Meetings` | `rooms`; `bots`; `meet` |
| `Work:Boards` / `Projects` / `Files` / `Checkpoints` / `Goals` | `kanban`, `swarms`; `projects`, `project`, `verify`; `worktree`, `worktrees`; `rollback`; `goals`, `goal` |
| `Automations:Schedules` / `Loops` / `Webhooks` / `Batches` | `cron`, `inbox`; `loops`, `loop`, `heartbeat`; `webhooks`; `batch` |
| `Activity:Overview` / `Subagents` / `Processes` / `Logs` | `runs`, `services`, `deliveries`, `teams-pipeline`; `agents`; `processes`; `logs` |
| `Overlay:Onboarding` / `Emergency Stop` / `Desktop View` / `Prompt Dock` | `setup`; `pause`; `desktop`; `connections` (fallback `extensions.mcp`) |
| `Settings:General` | `settings`, `language` -> `general.preferences`; `size`, `agent.quick_commands` -> `general.defaults`; `voice`, `speech`, `speech.tts`, `speech.stt`, `speech.live`, `speech.wake`, `recognition`, `wake` -> `general.voice` |
| `Settings:Security` | `profiles`, `personality`, `agent.personalities` -> `security.profiles`; `secrets` -> `security.credentials`; `vault` -> `security.vault`; `approvals` -> `security.approvals`; `sandbox`, `terminal` -> `security.sandbox`; `egress` -> `security.egress`; `security`, `guard`, `security-guidance` -> `security.audit` |
| `Settings:Integrations` | `providers`, `models`, `add`, `add-provider`, `templates`, `routing`, `llamacpp`, `local`, `catalog`, `model-catalog`, `codex`, `codex-app`, `acp`, `agent.aliases` -> `integrations.providers`; `chatapps`, `connector`, `pairing` -> `integrations.channels`; `relay`, `signin_proxy`, `signin-proxy` -> `integrations.relays`; `peers` -> `integrations.peers` (arg `runs` -> `Activity:Peers`); `web` -> `integrations.search`; `images`, `videos`, `generate.images`, `generate.videos`, `spotify` -> `integrations.media` |
| `Settings:Extensions` | `tools`, `tools.places` -> `extensions.tools`; `mcp`, `mcp-events` -> `extensions.mcp`; `lsp` -> `extensions.lsp`; `browser` -> `extensions.browser`; `computer` -> `extensions.desktop`; `skills`, `curator`, `design` -> `extensions.skills`; `hooks`, `nemorelay` -> `extensions.hooks`; `extensions` -> `extensions.plugins` |
| `Settings:Data` | `memory`, `journey` -> `data.memory`; `storage`, `autoprune`, `disk-cleanup`, `trajectory` -> `data.storage`; `backup`, `snapshot` -> `data.backups`; `migrate` -> `data.migration`; `insights`, `usage` -> `data.usage` |
| `Settings:System` | `server`, `service`, `daemon`, `webapp` -> `system.server`; `programs`, `path` -> `system.packages`; `update`, `uninstall` -> `system.updates`; `doctor`, `system`, `debug` -> `system.diagnostics`; `monitoring`, `langfuse` -> `system.telemetry`; `environment` -> `system.config` |
| Unknown future target `t` | Resolves dynamically via `settings.Registry.Resolve()` (`ConfigService` fallback) |
