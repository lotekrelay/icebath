# icebath: what the server has, and what each layer above it reaches

Written by `go run -tags goolm ./scripts/inventory` from the source of both repositories. Do not edit it: run the command again.
"Reaches" means that code names the method of the server, directly or through a function of the SDK. It does not say that the
control is right. Every method is a row of `feature-map-methods.csv` beside this file.

## The layers

| Layer | What it is | Size | Loses from the layer below | Adds |
|---|---|---|---|---|
| Server | `icebath-server/internal`: 74 packages and 190 plugins of 24 kinds | 1204763 lines | | |
| RPC | 89 services with 994 methods | 994 mounted | see the packages without a service below | |
| SDK | the root package of icebath-server, 313 exported functions | wraps 104 methods | 890 methods have no function: a client uses the generated client on `Client.Conn()` | 213 functions that call no method |
| `cmd/icebath` | the program: the terminal client in a terminal, else the server with the web client's files | | a command line: it reads no arguments, and neither does the server | |
| Terminal client | `internal/tui` | reaches 910 | leaves 84 out on purpose, 0 of them to the browser | |
| Web client | `internal/web` | reaches 916 | leaves 78 out on purpose | 21 methods the terminal client does not reach |
| Both clients | | reach 931 of 994 | **63 methods have no client** | |

## Every service against each layer

By the view of `internal/tui` that calls it.

| View | Service | Methods | SDK | Terminal | Web | No client |
|---|---|---:|---:|---:|---:|---:|
| (none) | doctor.v1.DoctorClientService | 2 |  |  | 2 |  |
| (none) | status.v1.StatusClientService | 2 |  |  | 2 |  |
| (none) | plugins.device.v1.DeviceService | 1 |  |  |  | 1 |
| **(none)** | | **5** | **0** | **0** | **4** | **1** |
| automation | plugins.cron.v1.CronService | 27 | 1 | 25 | 26 | 1 |
| automation | runner.v1.RunnerService | 23 | 4 | 20 | 19 | 3 |
| automation | plugins.loops.v1.LoopsService | 10 | 1 | 9 | 9 | 1 |
| automation | plugins.webhooks.v1.WebhooksService | 9 | 2 | 7 | 7 | 2 |
| automation | plugins.batch.v1.BatchService | 4 |  | 4 | 4 |  |
| **automation** | | **73** | **8** | **65** | **65** | **7** |
| board | plugins.kanban.v1.KanbanService | 57 | 2 | 54 | 56 |  |
| board | plugins.projects.v1.ProjectService | 18 |  | 17 | 17 | 1 |
| board | plugins.worktrees.v1.WorktreeService | 13 |  | 13 | 13 |  |
| board | plugins.verify.v1.VerifyService | 2 |  | 2 | 2 |  |
| **board** | | **90** | **2** | **86** | **88** | **1** |
| capabilities | plugins.skills.v1.SkillsService | 34 | 1 | 33 | 34 |  |
| capabilities | extensions.v1.ExtensionService | 30 | 2 | 28 | 29 | 1 |
| capabilities | plugins.curator.v1.CuratorService | 19 |  | 19 | 19 |  |
| capabilities | plugins.hooks.v1.HooksService | 19 | 1 | 18 | 18 | 1 |
| capabilities | plugins.pet.v1.PetService | 19 | 2 | 18 | 19 |  |
| capabilities | memory.v1.MemoryService | 12 |  | 12 | 12 |  |
| capabilities | signin.v1.SignInService | 6 | 3 | 6 | 6 |  |
| capabilities | plugins.design.v1.DesignService | 1 |  | 1 | 1 |  |
| **capabilities** | | **140** | **9** | **135** | **138** | **2** |
| console | monitoring.v1.MonitoringService | 7 | 1 | 6 | 6 | 1 |
| console | plugins.checkpoints.v1.CheckpointService | 6 |  | 6 | 6 |  |
| console | plugins.diskcleanup.v1.DiskCleanupService | 6 | 1 | 5 | 5 | 1 |
| console | trajectories.v1.TrajectoriesService | 5 |  | 5 | 5 |  |
| console | debug.v1.DebugService | 4 |  | 4 | 4 |  |
| console | diagnostics.v1.DiagnosticsService | 3 |  | 3 | 3 |  |
| console | logs.v1.LogsService | 3 | 2 | 3 | 3 |  |
| console | status.v1.StatusService | 3 |  | 3 | 3 |  |
| **console** | | **37** | **4** | **35** | **35** | **2** |
| engines | plugins.agent.v1.AgentService | 94 | 5 | 81 | 80 | 13 |
| engines | sessions.v1.SessionService | 43 | 12 | 40 | 41 | 2 |
| engines | speech.v1.SpeechService | 26 | 8 | 24 | 25 | 1 |
| engines | profile.v1.ProfileService | 24 | 4 | 23 | 23 | 1 |
| engines | config.v1.ConfigService | 18 | 4 | 18 | 18 |  |
| engines | backup.v1.BackupService | 15 | 2 | 14 | 14 | 1 |
| engines | packages.v1.PackageService | 14 | 1 | 13 | 13 | 1 |
| engines | update.v1.UpdateService | 13 | 1 | 13 | 13 |  |
| engines | server.v1.ServerService | 10 | 1 | 4 | 6 | 4 |
| engines | setup.v1.SetupService | 10 | 1 | 9 | 9 | 1 |
| engines | migrate.v1.MigrateService | 9 | 1 | 9 | 9 |  |
| engines | speech.v1.VoiceService | 9 | 5 | 9 | 8 |  |
| engines | install.v1.DaemonService | 8 |  | 6 | 6 | 2 |
| engines | plugins.workspace.v1.WorkspaceService | 8 |  | 7 | 8 |  |
| engines | extensions.v1.WidgetService | 6 | 5 | 6 | 5 |  |
| engines | languages.v1.LanguageService | 6 | 3 | 4 | 3 | 2 |
| engines | terminal.v1.ProcessService | 6 | 2 | 5 | 5 | 1 |
| engines | webapp.v1.WebappService | 5 |  | 5 | 4 |  |
| engines | pause.v1.PauseService | 4 | 1 | 3 | 3 | 1 |
| engines | remote.v1.RemoteService | 4 | 1 | 3 | 3 | 1 |
| engines | doctor.v1.DoctorService | 3 |  | 3 | 3 |  |
| engines | plugins.lines.v1.LineService | 2 |  | 2 | 1 |  |
| engines | prompt.v1.PromptService | 2 |  | 2 | 2 |  |
| engines | shellpath.v1.ShellPathService | 2 |  | 2 | 1 |  |
| engines | uninstall.v1.UninstallService | 2 |  | 2 | 2 |  |
| engines | machine.v1.MachineService | 1 |  | 1 | 1 |  |
| **engines** | | **344** | **57** | **308** | **306** | **31** |
| integrations | botdesktop.v1.DesktopService | 12 | 1 | 10 | 10 | 1 |
| integrations | peers.v1.PeersService | 10 | 1 | 9 | 9 | 1 |
| integrations | plugins.browser.v1.BrowserService | 8 | 1 | 8 | 8 |  |
| integrations | plugins.generate.v1.GenerateService | 7 |  | 7 | 7 |  |
| integrations | plugins.relay.v1.RelayService | 7 | 1 | 7 | 6 |  |
| integrations | plugins.googlemeet.v1.MeetService | 6 |  | 6 | 6 |  |
| integrations | plugins.computeruse.v1.ComputerUseService | 5 |  | 5 | 5 |  |
| integrations | plugins.nemorelay.v1.NemoRelayService | 5 | 1 | 5 | 4 |  |
| integrations | plugins.teamspipeline.v1.TeamsPipelineService | 5 | 1 | 5 | 4 |  |
| integrations | plugins.spotify.v1.SpotifyService | 3 |  | 3 | 3 |  |
| integrations | plugins.web.v1.WebService | 2 |  | 2 | 2 |  |
| **integrations** | | **70** | **6** | **67** | **64** | **2** |
| models | provider.v1.ProviderService | 37 |  | 37 | 37 |  |
| models | plugins.llamacpp.v1.LocalModelsService | 16 | 2 | 14 | 14 | 2 |
| models | plugins.codexappserver.v1.CodexAppService | 3 |  | 3 | 3 |  |
| models | proxy.v1.SignInProxyService | 1 |  | 1 | 1 |  |
| **models** | | **57** | **2** | **55** | **55** | **2** |
| rooms | plugins.rooms.v1.RoomsService | 29 | 6 | 26 | 26 | 3 |
| rooms | plugins.bots.v1.BotsService | 19 | 2 | 12 | 12 | 7 |
| rooms | gateway.v1.GatewayService | 11 | 1 | 11 | 10 |  |
| rooms | gateway.access.v1.AccessService | 8 |  | 8 | 8 |  |
| rooms | setup.v1.ChatAppsService | 4 | 1 | 3 | 3 | 1 |
| rooms | plugins.connector.v1.ConnectorService | 3 |  | 3 | 3 |  |
| rooms | plugins.messaging.v1.MessagingService | 3 |  | 3 | 3 |  |
| **rooms** | | **77** | **10** | **66** | **65** | **11** |
| rt | terminal.v1.SudoService | 2 | 1 | 2 | 2 |  |
| **rt** | | **2** | **1** | **2** | **2** | **0** |
| security | secrets.v1.SecretService | 13 |  | 13 | 13 |  |
| security | vault.v1.VaultService | 9 |  | 9 | 9 |  |
| security | approvals.v1.ApprovalsService | 8 |  | 8 | 8 |  |
| security | security.v1.SecurityService | 4 |  | 4 | 4 |  |
| security | plugins.egress.v1.EgressService | 3 |  | 3 | 3 |  |
| security | plugins.securityguidance.v1.SecurityGuidanceService | 3 | 1 | 2 | 2 | 1 |
| **security** | | **40** | **1** | **39** | **39** | **1** |
| shell | references.v1.ReferencesService | 7 |  | 5 | 7 |  |
| shell | slash.v1.SlashService | 4 |  | 3 | 4 |  |
| **shell** | | **11** | **0** | **8** | **11** | **0** |
| tools | plugins.mcp.v1.McpService | 31 | 3 | 27 | 28 | 3 |
| tools | plugins.lsp.v1.LspService | 8 |  | 8 | 8 |  |
| tools | tools.v1.ToolService | 6 | 1 | 6 | 5 |  |
| tools | terminal.v1.BackendService | 3 |  | 3 | 3 |  |
| **tools** | | **48** | **4** | **44** | **44** | **3** |
| **all** | | **994** | **104** | **910** | **916** | **63** |

## What each client lacks

- **No client** (63): AgentService 13, BotsService 7, ServerService 4, McpService 3, RoomsService 3, RunnerService 3, DaemonService 2, LanguageService 2, LocalModelsService 2, SessionService 2, WebhooksService 2, BackupService 1, ChatAppsService 1, CronService 1, DesktopService 1, DeviceService 1, DiskCleanupService 1, ExtensionService 1, HooksService 1, LoopsService 1, and 11 more services.
- **Only the web client** (21): KanbanService 3, DoctorClientService 2, ReferencesService 2, ServerService 2, StatusClientService 2, CronService 1, DesktopService 1, ExtensionService 1, McpService 1, PetService 1, SessionService 1, SkillsService 1, SlashService 1, SpeechService 1, and 1 more services.
- **Only the terminal client** (15): AgentService 1, DesktopService 1, GatewayService 1, KanbanService 1, LanguageService 1, LineService 1, NemoRelayService 1, RelayService 1, RunnerService 1, ShellPathService 1, TeamsPipelineService 1, ToolService 1, VoiceService 1, WebappService 1, and 1 more services.
- **The terminal client neither reaches nor leaves out** (0): none.
- **The web client neither reaches nor leaves out** (0): none.
- **Functions of the SDK that reach the server and that the terminal client does not name** (16): `Client.Carry`, `Client.FollowExtensionEvents`, `Client.FollowLanguage`, `Client.FollowOutbox`, `Client.PushToTalk`, `Client.Report`, `Client.Reread`, `Client.RestoreSessions`, `Client.Run`, `Client.ServeMCP`, `Client.Value`, `Client.WakeWord`, `Client.Words`, `Local`, `Remote`, `WakeListener.Disarm`.

## Methods that can answer "not implemented"

- `gateway.v1.GatewayService/Mute` at `internal/gateway/server/controls.go:65`, in some case.
- `gateway.v1.GatewayService/Pause` at `internal/gateway/server/controls.go:122`, in some case.
- `plugins.agent.v1.AgentService/Call` at `internal/plugins/defaults/agents/agent/server/served.go:86`, in some case.
- `provider.v1.ProviderService/Renew` at `internal/provider/server/auth.go:228`, in some case.
- `provider.v1.ProviderService/SetPrimary` at `internal/provider/server/server.go:956`, in some case.
- `provider.v1.ProviderService/Usage` at `internal/provider/server/server.go:596`, in some case.

## The server's packages and the way into each

`own`: the package mounts a service. `linked`: it mounts none, and a package that mounts one imports it, which says where to look and
not that every feature inside has a method. `none`: neither. Tools are what the model can call, slash is what a person can type, and HTTP
is the plain HTTP API. The three counts are the ones written out in source, and more are made as the server runs.

| Package | Lines | Way in | Services | Tools | Slash | HTTP | What it says it is |
|---|---:|---|---|---:|---:|---:|---|
| `heic` | 19246 | none |  |  |  |  | decodes HEIC images and image sequences and registers the format with package image on import. Used by: images. |
| `kernel` | 3699 | none |  |  |  |  | Used by: (SDK). |
| `msgraph` | 2818 | none |  |  |  | 1 | manages Microsoft Graph authentication, subscription lifecycle, and encrypted webhook notification delivery. Used by: automation/teamspipeline, automation/webho |
| `osv` | 1652 | none |  |  |  |  | queries the OSV database for package malware advisories and security vulnerabilities, caching results per profile. Used by: kernel, security, skills/skills, too |
| `mediacache` | 680 | none |  |  |  |  | stores received and outgoing media files in per-profile caches, organized by content type and pruned by retention age. Used by: api, automation/kanban, gateway, |
| `network` | 384 | none |  |  |  |  | manages global connection settings such as IPv4 preference and synchronizes them with config changes. Used by: kernel. |
| `skills` | 18583 | linked | ConfigService, AgentService, CronService, CuratorService, +1 |  |  |  |  |
| `transport` | 13286 | linked | AgentService, CronService, KanbanService, RelayService, +2 |  |  |  |  |
| `credentials` | 9810 | linked | AgentService, CronService, KanbanService, RelayService, +1 |  |  |  |  |
| `api` | 8233 | linked | AgentService, McpService, StatusClientService, StatusService |  |  | 35 | serves the HTTP API for external clients, including OpenAI-compatible endpoints, sessions, runs, and plugin routes. |
| `models` | 8148 | linked | AgentService, CronService, RelayService, ProviderService |  |  |  |  |
| `mcp` | 8019 | linked | McpService |  |  |  | implements the Model Context Protocol: the client icebath's agent reaches MCP servers with (stdio, Streamable HTTP, SSE and OAuth), the server side icebath answ |
| `worktrees` | 7254 | linked | AgentService, CronService, ProjectService, WorktreeService, +1 |  |  |  | manages isolated git worktrees for sessions: the worktree a session starts in or makes later, which the session owns and the server settles when it ends and mak |
| `client` | 4845 | linked | DaemonService |  |  |  | holds the mechanics a program uses to reach an icebath server: the identity its requests carry, the in-process, local and remote transports, per-call waits and  |
| `generation` | 4788 | linked | GenerateService |  |  |  |  |
| `checkpoints` | 4096 | linked | AgentService, CheckpointService |  |  |  | manages project file snapshots in a shared bare git store per profile. |
| `auxiliary` | 3627 | linked | AgentService, CronService, CuratorService, KanbanService, +1 |  |  |  |  |
| `promptcache` | 3621 | linked | AgentService |  |  |  | tracks each session's provider prompt cache clock, per-route cache behavior, and expiry actions. |
| `images` | 3596 | linked | AgentService |  |  |  | sniffs, decodes, and re-encodes images, and extracts image URLs from text. |
| `hooks` | 3566 | linked | AgentService, CronService, HooksService, KanbanService, +3 |  |  |  | defines the agent's lifecycle hook points and executes registered plugin and shell callbacks. |
| `web` | 3527 | linked | AgentService, BatchService, CronService, WebService |  |  |  |  |
| `contexts` | 3021 | linked | AgentService, SessionService |  |  |  |  |
| `acp` | 2968 | linked | AgentService, ProjectService |  |  |  | exposes the agent to code editors over the Agent Client Protocol. |
| `git` | 2894 | linked | AgentService, CronService, WorktreeService, SessionService |  |  |  | runs git commands in non-interactive, sanitized environments and manages shared repository maintenance. |
| `projects` | 2558 | linked | AgentService, KanbanService, ProjectService, WorktreeService |  |  |  | manages named groups of workspace folders shared across profiles in projects.json. |
| `tokenizers` | 2197 | linked | AgentService |  |  |  | counts text and request tokens for models using provider endpoints, cached local tokenizers, or length estimates. |
| `browser` | 2180 | linked | BrowserService |  |  |  | manages local Chromium binaries, cloud browser providers, and page-hosting extensions. |
| `running` | 1353 | linked | AgentService |  |  |  | tracks active icebath processes, their windows, and spawned child processes under a shared config directory. |
| `launch` | 911 | linked | AgentService |  |  |  | arms the startup and exit watchdogs and the restart-storm backoff of the server process. |
| `delegation` | 700 | linked | AgentService |  |  |  | resolves subagent execution backends, model routing, and backend settings. |
| `power` | 493 | linked | CuratorService |  |  |  | coordinates background work deferral while on battery power or in power-saver mode. |
| `surface` | 351 | linked | AgentService, LineService, PromptService, SessionService, +1 |  |  |  | names the places a person or a program reaches icebath from and answers every question icebath asks about them. |
| `approvals` | 44241 | own | ApprovalsService |  |  |  |  |
| `gateway` | 37834 | own | AccessService, GatewayService, ChatAppsService |  | 6 |  | manages chat app connections, incoming message routing, and outgoing reply delivery. |
| `sessions` | 30456 | own | SessionService |  | 1 |  |  |
| `tools` | 27979 | own | ToolService | 2 | 1 |  |  |
| `config` | 26851 | own | ConfigService |  |  |  |  |
| `speech` | 23223 | own | SpeechService, VoiceService |  | 1 |  | provides the TTS, STT, and wake-word registries and shared audio pipelines. |
| `terminal` | 22574 | own | BackendService, ProcessService, SudoService |  | 1 |  |  |
| `packages` | 20668 | own | PackageService |  | 1 |  | manages shared pinned tools, runtimes, and isolated Python environments across icebath profiles. |
| `extensions` | 19650 | own | ExtensionService, WidgetService |  | 2 |  | manages profile-installed and project-local extensions, their runtimes, registrations, manifests, packs, and host requests. |
| `provider` | 14958 | own | ProviderService |  |  |  |  |
| `install` | 12854 | own | DaemonService |  | 1 |  | detects how icebath was installed, reads installer stamps, and reports package-manager ownership and PATH setup. |
| `profile` | 12609 | own | ProfileService |  | 1 |  |  |
| `runner` | 12184 | own | RunnerService |  | 1 |  |  |
| `server` | 8797 | own | MachineService, ServerService |  | 1 |  |  |
| `update` | 8653 | own | UpdateService |  | 1 |  | manages self-updates, update checks, process handovers, recovery, and post-update tasks. |
| `backup` | 7706 | own | BackupService |  | 1 |  | implements signed backup archives, quick state snapshots, scheduled backups, pre-update backups, integrity verification, and live-reloading restores. |
| `memory` | 5720 | own | MemoryService |  | 2 |  | manages per-profile persistent notes (MEMORY.md and USER.md), staged write approvals, external memory services, and the learning journey. |
| `botdesktop` | 5662 | own | DesktopService |  |  |  | manages each profile's headless Xfce desktop, on the server's computer or in the agent's command sandbox, with a control lease a human viewer takes from the age |
| `vault` | 5249 | own | VaultService |  |  |  | manages encrypted autofill credentials and password manager integrations, exposing only handles and metadata to agents. |
| `migrate` | 4864 | own | MigrateService |  | 1 |  | imports configurations, memories, skills, and servers from other agent applications. |
| `monitoring` | 4709 | own | MonitoringService |  | 1 |  | collects bounded, redacted metrics and events from registered features for OpenTelemetry export and Prometheus scraping. |
| `languages` | 4579 | own | LanguageService |  | 1 |  | manages the translation catalogs icebath bundles, those a program that embeds the server carries for its own words, those a client carries over the network for  |
| `logs` | 4489 | own | LogsService |  | 1 |  | routes structured process logs to profile and shared log files, masks secrets, manages log rotation, and tracks unexpected process exits. |
| `diagnostics` | 3990 | own | DiagnosticsService |  | 1 |  | manages CPU profiles, memory dumps, and the memory monitor that warns on rapid growth, clears caches at the high threshold, and dumps and exits cleanly before a |
| `secrets` | 3828 | own | SecretService |  |  |  | loads API keys and environment variables from the external secret stores plugins register. |
| `trajectories` | 3806 | own | TrajectoriesService |  | 1 |  | saves session transcripts as training trajectories, manages trajectory files, uploads them to the places registered for sessions, and compresses trajectories to |
| `status` | 3440 | own | StatusClientService, StatusService |  | 1 |  | builds the system status report that StatusService and /system serve, from the sections that registered features and the calling client program build. |
| `security` | 3381 | own | SecurityService |  | 1 | 4 | implements configuration, host, and package vulnerability audits with automated remediation. |
| `webapp` | 3001 | own | WebappService |  | 1 |  | hosts the web client: a browser client whose files the program that runs the server hands it. |
| `setup` | 2618 | own | SetupService |  | 1 |  | manages first-run onboarding for icebath profiles, inspecting local state without network calls, tracking progress per profile, running verification checks, and |
| `prompt` | 2600 | own | PromptService |  |  |  |  |
| `slash` | 2570 | own | SlashService |  |  |  |  |
| `uninstall` | 2547 | own | UninstallService |  | 1 |  | removes the icebath binary, installation artifacts, and profile data using registered feature cleaners. |
| `peers` | 2436 | own | PeersService |  | 1 | 2 | manages named remote icebath connections per profile, storing server URLs in config and API keys in the profile .env file. |
| `doctor` | 2161 | own | DoctorClientService, DoctorService |  | 1 |  | runs installation diagnostics across registered feature checks and applies supported repairs. |
| `references` | 2148 | own | ReferencesService |  |  |  | parses and expands @ references (such as @file:main.go or @diff) in user messages. |
| `proxy` | 1841 | own | SignInProxyService |  | 1 |  | runs the sign-in proxy: a local OpenAI-compatible address that forwards each request to an upstream provider with the operator's provider sign-in attached, so o |
| `debug` | 1809 | own | DebugService |  | 1 |  | collects redacted diagnostic reports, uploads them to registered paste services, and deletes expired pastes. |
| `shellpath` | 1502 | own | ShellPathService |  | 1 |  | audits and repairs how shells on the server's computer find the icebath program and the profile launchers, and runs, once per install, the work the installer le |
| `signin` | 1473 | own | SignInService |  |  |  | runs every sign-in in icebath: the sign-ins to model providers, MCP servers and extensions' OAuth clients, and to the accounts for tools and programs. |
| `remote` | 1210 | own | RemoteService |  |  |  | keeps the server the clients of each profile use on this computer: another icebath server whose address and password a profile saved, in a file of the profile's |
| `pause` | 1204 | own | PauseService |  | 1 |  | implements global and per-profile emergency stops. |

### Plugins by kind

| Kind | Plugins | Lines | With a service | With tools | With HTTP | Services | Without a service |
|---|---:|---:|---:|---:|---:|---|---|
| agents | 3 | 123044 | 3 | 2 | 2 | AgentService, BotsService, RoomsService |  |
| automation | 7 | 63453 | 6 | 3 | 3 | BatchService, CronService, KanbanService, LoopsService, TeamsPipelineService, WebhooksService | delivery |
| browsers | 2 | 433 |  |  |  |  | browserbase, browseruse |
| companions | 1 | 6120 | 1 |  |  | PetService |  |
| contexts | 1 | 6826 |  |  |  |  | compressor |
| delegation | 1 | 50 |  |  |  |  | delegationdefault |
| egress | 1 | 3359 | 1 |  |  | EgressService |  |
| extensions | 3 | 12994 |  |  |  |  | installed, program, wasm |
| generators | 7 | 7935 |  | 1 |  |  | deepinfra, fal, krea, metaai, openai, openrouter, xai |
| hooks | 5 | 24909 | 4 |  |  | DiskCleanupService, HooksService, NemoRelayService, SecurityGuidanceService | langfuse |
| importers | 6 | 5291 |  |  |  |  | claudecode, codex, cursor, grokbot, openbot, openclaw |
| memory | 3 | 3908 |  | 1 |  |  | byterover, notes, retaindb |
| modelproviders | 37 | 41936 | 1 |  |  | LocalModelsService | acpagent, actual, aigateway, alibaba, anthropic, arcee, azurefoundry, bedrock, commandcode, custom, deepinfra, deepseek, fireworks, githubcopilot, gmi, google, huggingface, kilocode, kimicoding, lmstudio, metaai, minimax, nebiustokenfactory, novita, nvidia, ollamacloud, openai, opencodezen, openrouter, router, stepfun, tencenttokenhub, upstage, xai, xiaomi, zai |
| pastes | 2 | 183 |  |  |  |  | dpaste, pasters |
| platforms | 29 | 82477 | 1 | 6 |  | ConnectorService | a2a, bluebubbles, buzz, dingtalk, discord, email, feishu, googlechat, homeassistant, irc, line, matrix, mattermost, ntfy, photon, qqbot, raft, signal, simplex, slack, sms, teams, telegram, wecom, weixin, whatsapp, whatsappcloud, yuanbao |
| references | 2 | 1309 |  |  |  |  | github, linear |
| secrets | 3 | 3617 |  |  |  |  | bitwarden, command, onepassword |
| sessions | 1 | 57814 |  |  |  |  | sqlite |
| skills | 5 | 25010 | 3 | 1 |  | CuratorService, DesignService, SkillsService | bundled, optional |
| speech | 19 | 11677 |  |  |  |  | commands, deepinfra, edge, elevenlabs, fasterwhisper, gateway, gemini, groq, kittentts, minimax, mistral, neutts, openai, openwakeword, piper, porcupine, sherpa, whispercpp, xai |
| terminals | 8 | 11812 | 1 |  |  | DeviceService | daytona, docker, local, modal, singularity, ssh, vercel |
| tools | 25 | 109179 | 15 | 21 | 2 | BrowserService, CheckpointService, ComputerUseService, GenerateService, LineService, LspService, McpService, MeetService, MessagingService, ProjectService, SpotifyService, VerifyService, WebService, WorkspaceService, WorktreeService | camofox, clarify, codeexec, files, sessionsearch, todo, toolsets, tts, vision, xsearch |
| transports | 8 | 28839 | 2 | 1 |  | CodexAppService, RelayService | acp, anthropicmessages, bedrockconverse, chatcompletions, codexresponses, gemininative |
| webbackends | 11 | 5410 |  |  |  |  | brave, ddgs, exa, firecrawl, keenable, openainative, parallel, perplexity, searxng, tavily, xai |
