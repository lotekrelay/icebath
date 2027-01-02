# Icebath Terminal UI — Comprehensive Implementation Specification

> **Status**: Complete Architecture & Implementation Spec  
> **Target Module**: `github.com/lotekrelay/icebath/v3` (`/home/nick/code/icebath`)  
> **Server SDK**: `github.com/lotekrelay/icebath-server/v2` (88 ConnectRPC services, 76 `UI_ACTION_KIND_OPEN_VIEW` targets)  
> **UI Framework**: `github.com/lotekrelay/matrix` (Text-Mode-first reactive TUI, progressive Pixel Mode parity)

---

## 1. Non-Negotiable Engineering Principles

1. **Zero invented RPCs, zero server workarounds**: Every feature uses `github.com/lotekrelay/icebath-server/v2` (`icebath.Connect`, typed `Client.Follow*` / `SignIn` / `Voice` / `Archive` / `Own` / `Device` / `Settings` / `Widget` helpers, `pkg/*`, and generated Connect v2 stubs wired to `client.Conn()`). Never bypass `icebath-server` by reading server files, spawning backend processes, or inventing endpoints.
2. **Text Mode (`Cells`) first — zero Kitty Pixel Mode dependency**:
   - Every screen, component, control, border, indicator, and data visualization is designed, laid out, and verified in **pure Unicode character cells** (`KittyGraphics: false, RoundedCaps: false`) across `80×24` minimum through `200×60` ultra-wide terminals (SSH, tmux, Alacritty, WezTerm, Ghostty, Windows Terminal, iTerm2, VS Code terminal).
   - Matrix's Pixel Mode (`style.Pixel`, `Pixels` canvas callback, inline `component.Image`) is strictly progressive polish that never changes layout geometry, spacing, focus cues, or visual identity. Every `component.Canvas` implements `Cells` first.
3. **Single primary surface — full-width, flush-left conversation**:
   - Launch directly into **Chat** (`Width: style.Full`, flush left — never centered in a fixed narrow column).
   - **Zero top-level dashboard tab bar** and **zero invented pillar jargon**. Every label uses plain, self-evident English matching `icebath-server`'s domain concepts.
   - **Zero bottom footer keybind bar**: Top-right `?` opens a centered Matrix `component.Dialog` wrapping an expanded `component.HelpBar` (matching `matrix/cmd/guide`).
4. **Uniformity — 4 Reusable View Archetypes, zero one-off screens, zero flat-table / card-wall bloat**:
   - All **88 ConnectRPC services** and all **76 `UI_ACTION_KIND_OPEN_VIEW` targets** route through **one `ViewRegistry`** onto **4 uniform Matrix archetypes** (plus Primary Chat and 6 universal protocol engines).
   - Never merge unrelated settings sections. Settings render the exact hierarchical `ConfigService.List` `Section.parent` tree.
   - Never elevate optional extension widgets (such as a pet) into first-class chrome, landing-page buttons, or global shortcuts. Widgets render strictly inside Extensions or when invoked via `UI_ACTION_KIND_OPEN_WIDGET`.
5. **Minimalism & zero first-class truncation**:
   - No verbose tutorial paragraphs, no clipped status strips, no horizontal-scrolling wide tables. Information scales progressively: compact signal on the surface, full fidelity in the inspector/drawer on demand.
6. **Visual QA strictly via rendered PNGs**:
   - Never validate TUI layout from ASCII log dumps. Every visual check uses `matrix/utility.Render` + `har.Root().Image(image.Pt(10, 20))` inspecting **Text Mode PNGs first** (Dark `144×44`, Light `144×44`, Compact `80×24`) plus Pixel Mode parity.

---

## 2. Visual System (Text Mode First)

### 2.1 Official Brand Palette (from `assets/ICE_BATH_*.png`)

All colors flow from two `style.Seed` definitions read via `state.Use(c, app.Theme)` (toggled live via `Alt+T` or the Command Palette via `app.ThemeSeed`):

| Role | Dark Seed (`style.Dark`) | Light Seed (`style.Light`) | Usage |
| --- | --- | --- | --- |
| `Background` | `0x0B0F15` (deep steel-obsidian) | `0xF4F7FA` (frosted paper) | Root canvas |
| `Primary` | `0x7DD3FC` (glacier ice blue) | `0x0369A1` (deep glacier blue) | Active focus, links, stream cursor, ice highlights |
| `Secondary` | `0xEF233C` (surgical crimson) | `0xDC2626` (surgical crimson) | Brand `┃` divider, active voice `●`, high-priority / stop / danger edge accent |
| Semantic tones | `Success` / `Warning` / `Danger` / `Neutral` | Derived by Matrix `style.Theme` | Diffs, approvals, health, job states |

### 2.2 Character-Cell Geometry, Surfaces vs. Borders (Zero Half-Cell Bleed) & Typography

- **Outer margin**: `2` cols horizontal on roomy viewports (`W >= 104`), `1` col on compact viewports (`W < 104`).
- **IRON LAW — Surfaces vs. Borders (matching `matrix/cmd/guide`)**:
  - **NEVER place a `Border` on a container whose background differs from its parent (`Material: style.Panel`, `style.Tint`, `style.Solid`, or custom `BG`).** In character-cell terminals, box-drawing glyphs draw down the center of the cell while `BG` fills the whole cell — combining a filled background with a border is visually redundant and creates ugly half-cell background bleed outside the line.
  - **Use pure borderless tonal surfaces** (`Material: style.Panel` with `Elevation: -1` / `0` / `+1`, or `Material: style.Tint` for semantic banners/docks) for sidebars, user prompts, approval docks, settings rows, Kanban columns/cards, and consoles — zero borders, crisp edges through contrast and spacing alone.
  - **Only use a `Border` when `Material: style.Plain` (same `BG` as its parent container)** — such as the animated brand-gradient hero frame (`style.FrameRounded`) or an unfilled hairline outline — guaranteeing zero half-cell bleed.
  - Use `component.Divider` (`─` hairline) for clean horizontal section separation without boxing elements.
- **Glyph Vocabulary** (100% safe BMP Unicode — zero Nerd Font requirement):
  - Brand mark: `ice┃bath` (`ice` Primary bold, `┃` Secondary crimson bold, `bath` FGHighlight bold).
  - Prompt / assistant / thinking / streaming: `❯` user, `●` assistant / active status, `◇` collapsed reasoning, `❄` streaming turn indicator (crimson), `✓` succeeded, `✕` failed, `▲` warning / approval, `❚❚` paused, `★` pinned, `·` subtle dot separator.
  - Tree & delegation connectors: `├─`, `│`, `└─`, `▾` expanded, `▸` collapsed.
  - High-resolution Text-Mode graphics: `2×4` Unicode Braille (`U+2800..U+28FF`) for welcome wave caustics, live voice FFT oscilloscope, and compact sparklines; `component.Plot` for time-series usage/telemetry charts.
- **Top Header Bar (single structural strip, zero dashboard tabs)**:
  - Roomy (`W >= 104 && H >= 30`): `Height: style.Cells(3)` (`kit.HeaderBar` so `Search` trigger button never clips).
  - Compact (`W < 104 || H < 30`): `Height: style.Cells(1)` with icon-only `⌕` search trigger.
  - **Left**: `☰` toggle + `ice┃bath / <session-title>` in Chat; `ice┃bath / <View Title>` in any on-demand view (`Esc` returns to Chat).
  - **Right**:
    - Quiet clickable connection and profile controls (`local` or host address -> `Settings > Server`; `@default` -> `Settings > Profiles`; hidden on compact `< 104` cols).
    - **Conditional live alerts** (ONLY rendered when active — zero noise when idle):
      - `❚❚ Paused` (`PauseService.Watch` active pause -> Emergency Stop dialog)
      - `●` / voice mic trigger (hands-free voice toggle `Alt+V`)
      - `↑ vX.Y` (standing update offer from `FollowUpdates` -> `Settings > Updates`)
    - `[⌕ Search   Ctrl+K]` trigger (icon-only `⌕` on compact), Notifications bell (`Alt+N`, tinted primary when unread), shortcuts `?` (`?`).
- **Responsive Breakpoints (`kit.WideFrom = 104`)**:
  - **Wide (`W >= 104`)**: Persistent `kit.ResponsiveWorkbench` `SplitPane` keeping the right pane mounted across resize (zero remounts or lost dialogs/drafts), full 3-column Kanban + inspector, 3-row header.
  - **Compact (`80 <= W < 104` or `H <= 26`)**: 1-row header (`Height: 1`), compact keyboard-focusable controls on Voice HUD / Prompt Dock / Composer, Sessions opens as an overlay drawer (`Ctrl+B`), `ResponsiveWorkbench` collapses the left pane while keeping the right pane fiber intact, Prompt Dock bounds diff height (`MaxHeight: 9`) so both `-` and `+` lines AND the composer remain visible simultaneously at `80×24`.

---

## 3. Startup, Process Model & Core Runtime Architecture

### 3.1 Binary Entrypoint (`cmd/icebath/main.go`)

`cmd/icebath/main.go` already enforces the dual-mode binary contract:
- Non-TTY (`!term.IsTerminal(stdin) || !term.IsTerminal(stdout)`): calls `icebath.Main()` (headless server).
- Interactive TTY: boots `internal/tui.Run(ctx)` via `matrix/app.Run`.

### 3.2 Connection, Embedded Server & Remote Switchboard (`icebath.Connect`)

`icebath.Connect(ctx, icebath.ConnectOptions{...})` handles the ENTIRE in-process vs. daemon vs. remote server lifecycle automatically on one persistent `Client.Conn()`:

```go
cli, err := icebath.Connect(ctx, icebath.ConnectOptions{
    StartService: true,
    Client: icebath.ClientOptions{
        Label: icebath.Label{
            Kind:    icebath.KindTUI,
            Title:   "icebath",
            Version: version,
        },
        Answers:  true,
        Handles:  icebath.Requests(), // approval, clarify, sudo, browser_code, secret
        Features: []string{icebath.FeatureOpen, icebath.FeatureWidgets},
        Own:      tuiOwnDiagnostics(termState), // DoctorClientService + StatusClientService
        Device: &icebath.DeviceOptions{
            Consent: deviceBridgeConsentFunc(promptBroker), // local device.json authority
        },
        Events:     onClientEvent,
        TimedOut:   onPromptTimedOut,
        Restarting: onServerRestarting,
    },
    Server: icebath.ServerOptions{
        Events: onServerEvent,
    },
})
```

**How In-Process vs. Remote Agentic Execution Works Seamlessly (Zero Mystery)**:
1. **Default (this computer)**: `icebath.Connect` attaches to an existing daemon serving the settings folder via its control channel (minting a local `HERE` ticket), or starts an in-process embedded server (`icebath.Server`) if none runs. Agent tools execute directly on this machine with `HERE` standing.
2. **Moving to a remote server (from inside the TUI)**:
   - User opens **Server & This Computer** (`Ctrl+K → Server` or clicks `● local · default`), supplies a remote URL / server link / password (`RemoteService.Save` + `icebath.Normalize` + `cli.SwitchBlock` check for active turns), and confirms move (`cli.Move`).
   - `cli.Conn()` stays the exact same object; all open followers receive `Unavailable` (`ErrMoved`) and automatically reopen on the new server with reset cursors.
   - If the embedded server was started by `Connect`, it stops cleanly once left.
3. **Remote Server Executing Commands on *This* Computer (`DeviceService` / Device Bridge)**:
   - Only offered over remote connections whose `Hello` advertises `icebath.DeviceBridge` (`"device_bridge"`).
   - Stored strictly in local `device.json` (`DeviceOff`, `DeviceAsk`, `DeviceAlways`) via `cli.SetDeviceMode(mode)`. A remote server can **never** read, set, or widen grants.
   - Mode change immediately drops all local grants; `DeviceOff` kills running local commands and closes `DeviceService.Serve`.
   - In `DeviceAsk`, `DeviceOptions.Consent(ctx, ask)` pushes an interactive `THIS COMPUTER` authorization card into the TUI's **Unified Prompt Dock**, revealing any hidden/control characters (`ask.Hidden` + client-side `pkg/safetext` re-verification), allowing `DeviceAllowOnce` (2 min), `DeviceAllowSession` (12 hr), or `DeviceDeny`. If `ctx` cancels (`withdrawn`), the prompt vanishes immediately.
   - Sticky per-session binding: sending in a session binds that session to this computer (`device: "user"` vs. `device: "agent"`).
4. **Profile Attendance (`ProfileService.Attend`) & Presence (`Client.Presence`)**:
   - `cli.Attend(ctx, profile)` holds the active profile and reacts to live renames/deletions.
   - `cli.Presence(ctx, onFail)` publishes active window/session focus (`Report(Activity)`) so multi-window fencing and fail-closed prompt routing know this TUI window is actively watching and can answer prompts.
5. **Graceful Exit (`AgentService.Parting` → `AgentService.Depart`)**:
   - On `Ctrl+Q`, call `Parting{}`. If turns, subagents, or background processes remain running, display a crisp `component.Confirm` showing `words` + `visit` summary before calling `Depart{reason: "quit"}` and `cli.Close()`.

### 3.3 Reactive Bridge: `icebath-server` Goroutines ↔ Matrix UI Thread

`icebath-server` delivers all `Events`, `Follow*`, `Voice`, `Device`, and `Widget` callbacks on background goroutines with a strict contract: **callbacks must return quickly and never block**.

- Every reactive domain maintains a thread-safe Go store (`sync.RWMutex` + immutable snapshot struct + version counter) implementing a Matrix-compatible subscription channel (`state.UseEffect` subscribes, triggers `setState(snap)` via Matrix's thread-safe state dispatcher).
- High-frequency streams (`delta` tokens, Braille oscilloscope FFT frames, log appends) coalesce at 16–33ms (30–60 fps) so rapid token bursts never flood Matrix reconciliation.
- Long-running RPC mutations (`Send`, `Approve`, `ConfigService.SetAll`, `SignIn`, `BackupService.Restore`, `PackageService.Install`) run inside `state.Action` (Matrix's built-in async goroutine primitive) with typed `icebath.RefusalOf(err)` error mapping and automatic `request_id` idempotency.

---

## 4. The 6 Universal Protocol Engines

Instead of writing bespoke code for 88 services, the TUI implements **6 universal engines** matching `icebath-server`'s exact contracts:

### Engine 1: Primary Chat, Transcript Reducer & Composer (`internal/tui/chat/`)

1. **First-Run Gate (`SetupService.State` + `FollowSetup`)**:
   - On join, check `SetupService.State`. When `attention == ATTENTION_RUN` or `ATTENTION_STEP`, show the non-blocking server-driven Setup workflow (`Plan`, `Ways`, `Mark`, `Prove`, `PreviewBlank`/`ApplyBlank`, `Skip`) before or alongside Chat.
2. **Welcome / Empty Chat Surface**:
   - Rendered when no session is open (`New chat`, `Ctrl+N`) or `SessionService.Continue` returns empty.
   - **Text Mode Hero**: Full-width rounded panel with animated brand-gradient border (`ice blue → crystal white → crimson`) containing crisp `i c e ┃ b a t h` lockup, live connection status (`● in-process · default`), and a live `2×4` Unicode Braille wave canvas (`theme.Water`, transparent surface, 3 delicate intertwined ribbons). In Pixel Mode (`caps.KittyGraphics`), upgrades progressively to embed trimmed `ICE_BATH_BANNER_TEXT_*.png` + `ICE_BATH_BANNER_ART.png` + anti-aliased water waves.
   - **Recent Sessions**: Workspace-prioritized rows from `SessionService.List` with `★` pinned, title, folder/branch, message count, and relative age, plus first-run Setup or missing-model banners when relevant.
3. **Full-Width Transcript Stream (`Client.FollowSession` — Section 2.3 Exact Reducer)**:
   - Always `Width: style.Full`, flush left, inside `component.ScrollView{FollowEnd: true}` with jump-to-bottom pill when scrolled up.
   - Implements EVERY reducer rule in `FRONTEND_CONTRACT.md` §2.3: cursor/epoch dedupe, `snapshot_end`, `changed` by `id`, `rewind` restoring dropped user text into composer, `latest_only` tool collapsing, `continued`/`renewed` session follow-through, `todos` highest-revision rail, `subagent` depth+task_index tree, `tool_risk` warnings, `mixture` progress, `side` results, and `TurnBoundary.summary`.
   - **All 10 Typed Tool Result Renderers (`ToolResult.kind` + `ToolDisplay` + `ToolLabel`)**:
     - `DIFF` → `component.DiffView` (`WordDiff: true`, left hairline rail, collapsible header with `+N -M`).
     - `TERMINAL` → command line + exit badge + compact output + `[Expand saved output]` streaming `ToolService.Saved` in 64 KiB chunks.
     - `FILE_READ` → `component.CodeBlock` with language syntax highlighting & line numbers.
     - `DELEGATION` → live nested `├─`/`└─` subagent tree (goal, token count, live step/status, click/Enter to open subagent `Tail` / `LoadTree` / `CompareTrees` / `Interrupt` / `Pause`).
     - `TASK_LIST` → compact live session checklist rail (synced with `todos` event).
     - `SEARCH_RESULTS` → grouped file-path match tree (collapsible per file).
     - `CONTENT_BLOCKS` → MCP rich blocks + `component.Inspector` for `structured` JSON.
     - `MEDIA_IMAGE` / `MEDIA_VIDEO` → Text-Mode metadata + ANSI/Braille thumbnail preview (Pixel Mode: `component.Image`), plus save/open action.
     - `CONNECTIONS` → inline MCP server status rows.
     - `CLARIFY` → compact Q&A transcript summary.
   - **Routine Tool Folding**: Consecutive succeeded read/search/find calls collapse cleanly into a single muted summary line (`Read 4 files, searched 5 patterns, ran 2 shell commands ▸`) expandable with Enter/click.
   - **Structured Remedies (`failure`, `sign_in`, `exhausted`)**: Render `words` + clickable `Remedy` action buttons (`Remedy.line` → `Send`, `SIGN_IN` → Engine 3 `SignIn`, `RETRY_AT` → live countdown timer).
4. **Full-Duplex Voice HUD (`internal/tui/chat/voice_hud.go` & `internal/tui/rt/voice.go`)**:
   - Triggered by `Alt+V` (hands-free voice), `Alt+D` (dictate message), or `Settings > Voice` (`VoiceService` & `SpeechService`).
   - **Idle**: Completely invisible (zero chrome cost).
   - **Active**: Single-row crimson-tinted bar pinned cleanly above the stream: `● HEARING` / `● SPEAKING` / `● WAKE` + live `2×4` Braille FFT spectrum (`Cells` first, Pixel bars progressive) + live partial transcript + `[Stop]` / barge-in key. Reports played progress accurately so server knows exact `heard` text on interruption.
5. **Multimodal, Server-Completed Composer**:
   - `component.TextArea` (`Rows: 1, MaxRows: 6, SubmitOnEnter: true`) with:
     - `/` completion popover from `SlashService.Complete` & `Suggest` (respecting `CallerKind`, `busy`, `argument_required`, and executing returned `UiAction`s!).
     - `@` reference completion popover from `ReferencesService.Prefixes` & `Complete`, plus live pasted-URL preview cards via `ReferencesService.Previewers` & `Preview` (GitHub PRs, Linear issues, etc.).
     - `!` direct shell command execution via `LineService.Run`.
     - File drops (`AgentService.DetectDrop` + `pkg/filedrop` → `ReferencesService.Reference` / `AgentService.Attach`), clipboard images (`pkg/clipimage`), PDF page selection (`pkg/pdfpages`), large paste collapse (`pkg/pasted`).
   - **Queued Message Strip** (visible ONLY when `queue` is non-empty): inline chips to edit (`EditQueued`), reorder (`MoveQueued`), promote to steer (`SteerQueued`), remove (`RemoveQueued`), or clear (`ClearQueue`).
   - **Compact Meta Row** (1 line under `TextArea`, NEVER a keybind footer!):
     - Left (clickable pickers): `<provider/model> · <effort> · <speed> · <busy-mode>` + optional `[YOLO]` warning tag + `[This PC]` badge if Device Bridge bound.
     - Right: `<ctx-used>/<ctx-max> (<pct>%) · $<cost>` · `● Voice` · `[Send]` / `[Stop]`.

### Engine 2: Unified 7-Kind Interactive Prompt Dock (`internal/tui/prompts/`)

ALL 7 client-answered server/device prompts flow into **ONE docked interactive deck** anchored immediately above the composer (strictly bounded height so the composer NEVER pushes off-screen even at `80×24`, with `Prev / Next` queue pager `1 of N` when multiple prompts wait):

| # | Prompt Kind | Source Stream | Answer RPC | Rendered Controls (Text Mode First) |
| --- | --- | --- | --- | --- |
| 1 | **Session Approval** | `FollowSession` (`approvals`) | `AgentService.Approve` / `Deny` / `Acknowledge` | Amber left-rail card, `smart_denied` crimson warning, deadline countdown, `DiffView` for `edits` or highlighted `command`, rule `keys`, buttons `Allow once` / `Session` / `Always` / `Deny` (+ optional reason input). |
| 2 | **Device Bridge Authorization** | `DeviceOptions.Consent` | Local `DeviceDecision` | Crimson-accented `THIS COMPUTER` badge, `pkg/safetext` hidden-character alert (`ask.Hidden`), `tool` + `summary` + expandable `detail`, `Allow once (2m)` / `Session (12h)` / `Deny`. |
| 3 | **Question Batch** | `FollowSession` (`questions`) | `AgentService.Answer` / `Dismiss` | Step-by-step wizard (`1/K`), `RadioGroup` (`closed`/single), `MultiSelect` (`multi_select`), `Input` (with `Mask: '*'` when `secret`), custom free-text option when not `closed`, `Dismiss`. |
| 4 | **Sudo Password** | `FollowSudo` | `SudoService.Answer` | Masked `Input`, command preview, `again` wrong-password warning, `Submit` / `Decline` (empty password). |
| 5 | **Browser One-Time Code** | `FollowCodes` | `BrowserService.Code` | `site` host + `hint` + deadline countdown + masked OTP `Input`. |
| 6 | **Skill Secret** | `FollowSecrets` | `SkillsService.AnswerSecret` | `skill` + `variable` + `prompt` + `help` + `required_for` + masked `Input` + `Skip`. |
| 7 | **MCP Connection Prompt** | `FollowConnections` | `McpService.Respond` / `Retry` + `SignInService.Answer` | Target rows (`mcp`/`plugin`/`skill`) with approve/skip toggle, inline required env fields, `connect_url` browser launch / pasted callback, `Retry`, `Continue now` (`settle`). |

### Engine 3: Universal Sign-In Sheet (`internal/tui/signin/`)

One reusable `component.Dialog` driving `Client.SignIn(ctx, SignInOptions{...})` for **every subject kind** (`provider`, `provider_kind`, `mcp`, `extension`, `tool`, `program`, or any unknown future kind):
- Lists subjects & methods via `SignInService.List`.
- Displays `Say` transcript lines, `Show(link, code)` copyable URL + big monospace device code, automatic local browser launch (`pkg/browser`) when `!icebath.RemoteShell()` (or explicit link + `Paste` callback URL input when remote/SSH), `File` picker via `component.FilePicker`, `Ask` inline question/secret prompt, `Progress` status bar, plus `Renew` and `SignOut`.

### Engine 4: Universal Schema-Driven Settings & Pickers (`internal/tui/settings/`)

100% metadata-driven from `ConfigService` (zero hardcoded section merges, zero `"&"` hacks):
- **Left Pane (`component.Tree`)**: Exact hierarchy built from `Section.parent` (`Agent → Compression / Subagents`, `Programs`, `Monitoring → Langfuse`, `Server`, `Voice`, `Security`, etc.), showing live `Section.changed` dot counts and scope badges (`Profile` / `Global`).
- **Right Pane**:
  - Live `ConfigService.Find` search bar + raw file buttons (`config.yaml`, global config, `.env` via `Read`/`Write`/`Seed` with secret-mask preservation).
  - Setting rows mapped strictly by `Setting.kind`:
    - `KIND_TOGGLE` → `component.Switch` (intercepting `NemoRelayService.Switch` live progress stream for `nemo_relay.enabled`!).
    - `KIND_NUMBER` / `KIND_DURATION` → `component.Input` with `input_tag` unit suffix (`GiB`, `%`, `min`, `steps`) + live `ConfigService.Validate`.
    - `KIND_CHOICE` → `component.Select` (or searchable picker dialog when `picker.searchable`).
    - `KIND_TEXT` → `component.Input` (`Mask: '*'` when `secret`, preserving server `mask` untouched).
    - `KIND_LIST` → chip list with add/remove/reorder (`ordered`) or `component.MultiSelect`.
    - `KIND_TABLE` → nested entry editor with `Rename`, `need` validation, and entry field groups.
  - **All 18 Picker Kinds (`ConfigService.Options`)**: Single reusable Picker Dialog handling `model`, `provider`, `account`, `effort`, `chat`, `deliver`, `image-model`, `video-model`, `speech.microphone`, `speech.speaker`, `browser place`, `browser program`, `browser profile`, `onepassword-account`, `tool-pattern`, `language`, `project`, `shell`. Automatically saves `Option.sets` (`beside` keys) atomically via `ConfigService.SetAll`, resets together with `null`, and resolves `PICKER_LOCALITY_CLIENT_PREFERRED` locally when connected to a remote server.
  - **Consent & Refusals**: `config_consent` opens a `component.Confirm` showing the exact server consent text and retries with `consented: true`. `config_custom` (`Setting.domain`) renders a clean `[Manage in <Domain> →]` deep-link directly to the owning view. Locked / env-overridden / admin-managed keys show exact `locked` / `variable` / `source` badges.

### Engine 5: Universal Archive, Background Job & Interactive Process Engines (`internal/tui/ops/`)

- **Archives (`archive.go`)**: One uniform transfer dialog pairing `component.FilePicker` + byte/SHA-256 progress bar (`SaveExport`, `SaveBackup`, `SaveSessions`, `UploadProfile`, `UploadBackup`, `UploadDistribution`, `UploadSessions`, `RestoreSessions`) plus schema-driven remote upload forms (`SessionService.Destinations`).
- **Background Jobs (`RunnerService.WatchJobs` + `FollowJob`)**: One reusable Job Drawer/Panel rendering ANY server background job (`local-models`, `lmstudio`, `trajectories`, `batches`, slow service unit starts) via `Job.facts` + typed `CompressionOf` / `BatchOf` / `ModelJobOf`, with `Stop`/`Pause`/`Resume`/`Remove` (confirming `Job.deletes`).
- **Interactive Processes (`ProcessService.Watch` + `Follow` + `Input`)**: One reusable live terminal-output stream (`component.Stream`) with interactive stdin input bar (shown ONLY when `Process.interactive`), `completion_reason` (`killed` shown as "Stopped", never raw `-15`), and `Kill`/`Stop`.

### Engine 6: Universal Extension & Widget Host (`internal/tui/extensions/`)

- Manages extensions, packs, project extensions, catalog install, and extension sign-ins (`ExtensionService` + `FollowExtensions` + `FollowExtensionEvents`).
- Renders extension widgets **strictly on demand** when opened from Extensions or via `UI_ACTION_KIND_OPEN_WIDGET` (`Client.OpenWidget` + `WidgetOptions.Viewed` + `Resize` on viewport changes). Optional widgets (including companion pets via `PetService`) live strictly inside Extensions / `OPEN_VIEW("pets"|"hatch")` / `OPEN_WIDGET` — NEVER in top-level navigation, welcome screen, or global shortcuts.

---

## 5. The 4 Reusable Matrix View Archetypes & Complete 88-Service / 76-View Map

Every view outside Primary Chat renders inside ONE of **4 uniform Matrix archetypes** (with `← Chat / <View>` breadcrumb and `Esc` back to Chat):

- **Archetype A — Master-Detail Workbench**: `kit.ResponsiveWorkbench` + `kit.SidebarWorkbench` (`SplitPane` with zero-remount collapse below `104` cols). Left: structured sidebar/filter with live status dots; Right: contextual inspector with live actions, inline controls, and sign-in/settings deep-links.
- **Archetype B — Spatial Board & Lineage Graph**: Multi-column equal-height Kanban board (`AlignItems: style.Stretch`) with right task/run inspector drawer, OR interactive tree/timeline/chart views (`component.Tree` + `component.Plot` + `component.DiffView`).
- **Archetype C — Live Stream & Telemetry Console**: Top summary/control bar + filter strip + full-width `component.Stream` (auto-following tail until user scrolls up) or structured health findings list with 1-click repair/apply actions.
- **Archetype D — Focused Modal / Drawer / Picker**: Centered `component.Dialog`, `component.CommandPalette`, `component.Confirm`, or step wizard opened without losing Chat scroll state.

### 5.1 Complete Command Palette (`Ctrl+K`) Taxonomy (Plain English, Zero Jargon)

`Ctrl+K` (`component.CommandPalette`, `Grouped: true`) is the single universal jump bar across the entire platform:
1. **Sessions** — Pinned & recent sessions (`SessionService.List`) + live search (`SessionService.Search`).
2. **Work** — `Tasks` (Kanban), `Schedules` (Cron & Loops), `Rooms`, `Projects & Worktrees`, `Runs & Batches`, `Goals`, `Checkpoints & Trajectories`.
3. **Models & Tools** — `Models`, `Local Models`, `Tools & MCP`, `Skills & Curator`, `Memory`, `Voice & Speech`, `Extensions & Hooks`, `Integrations` (Chat Apps, Browser, Computer Use, Desktop, Web, Media, Meet, Spotify, Teams, LSP).
4. **Control & Security** — `Settings`, `Approvals`, `Security & Egress`, `Vault & Secrets`, `Profiles`, `Backups & Migrate`, `Server & This Computer` (Remote Switchboard & Device Bridge).
5. **Diagnostics** — `Doctor`, `System Status`, `Services`, `Processes`, `Logs`, `Programs`, `Monitoring`, `Updates`, `Storage & Cleanup`, `Debug`.
6. **Slash Commands & Actions** — Live fuzzy search across views, recent sessions, `SlashService.List`, and modal commands (`Session settings`, `Workspace files`, `Dictate message`, etc.); settings keys are searched live inside `Settings` via `ConfigService.Find`.

### 5.2 Complete 100% Coverage Table — All 88 ConnectRPC Services & All 76 `OPEN_VIEW` Targets

Every single service in `FRONTEND_CONTRACT.md` §5 and every single `OPEN_VIEW` target in §2.6 is mapped below with zero omissions:

| Domain | ConnectRPC Service(s) (88 Total) | `OPEN_VIEW` Target(s) (76 Total) | Archetype | Primary SDK Follower / Driver |
| --- | --- | --- | --- | --- |
| **Chat & Agent Core** | `AgentService`, `SessionService`, `SlashService`, `ReferencesService`, `PromptService`, `LineService`, `CheckpointService`, `TrajectoriesService` | `resume`, `search`, `queue`, `agents`, `goals`, `insights`, `storage`, `autoprune`, `size`, `rollback`, `trajectory` | Primary Chat + Archetype B (Lineage/Timeline/Insights `Plot`) + Archetype D (`queue`, `size`) | `FollowSession`, `FollowSessions`, `FollowOngoing`, `FollowChanges`, `SaveSessions`/`RestoreSessions`/`MaintainSessions`, `CompressionOf` |
| **Server, Profiles & Device Bridge** | `ServerService`, `RemoteService`, `ProfileService`, `DeviceService`, `MachineService`, `DaemonService`, `ShellPathService`, `UninstallService`, `PauseService` | `server`, `system`, `daemon` | Archetype D (Switchboard & Device Bridge Modal) + Archetype A (`profiles`) | `Connect`, `Move`, `Attend`, `Presence`, `FollowSavedServer`, `FollowPause`, `SetDeviceMode`, `UploadProfile`/`SaveExport` |
| **Settings & Setup** | `ConfigService`, `SetupService`, `LanguageService` | `settings` (+ `OPEN_AREA`/`OPEN_SETTING`), `setup`, `language` | Archetype A (`Tree` + Schema Editor) + Archetype D (`setup` Wizard, `language` Picker) | `FollowSettings`, `SaveSettings`, `FollowSetup`, `PickLanguage`, `FollowLanguage` |
| **Auth & Sign-In** | `SignInService`, `SignInProxyService` | *(invoked universally by every service & remedy)* | Engine 3 (`SignIn` Dialog) + Archetype A (`signin_proxy.*` settings) | `Client.SignIn`, `FollowSignIn`, `OpenAction` |
| **Models & Local Inference** | `ProviderService`, `LocalModelsService` | `model`, `providers`, `llamacpp` | Archetype A (Providers/Accounts/Catalog + Local VRAM gauge + Job drawer) + Archetype D (quick model/effort picker) | `FollowLocalModels`, `FollowModelCatalog`, `FollowJob`, `ModelJobOf`, `SignIn` |
| **Voice & Speech** | `VoiceService`, `SpeechService` | `voice` (args: `speech`, `recognition`, `wake`) | Primary Chat Voice HUD + Archetype D (Audio Devices / Engine Setup / Wake Config) | `PushToTalk`, `HandsFree`, `WakeWord`, `Dictate`, `ReadAloud`, `ListenForWake`, `FollowConversation` |
| **Tasks & Projects** | `KanbanService`, `ProjectService`, `WorktreeService`, `WorkspaceService`, `VerifyService` | `kanban`, `projects`, `verify` | Archetype B (`Kanban` 3-col spatial board + task/run drawer) + Archetype A (`projects`/`worktrees`) + Archetype C (`verify` live run) | `FollowBoards`, `FollowBoardEvents` (with `missed` cursor resync), `WorkspaceService.Stream` |
| **Automation & Runs** | `CronService`, `LoopsService`, `WebhooksService`, `RunnerService`, `BatchService` | `cron`, `loops`, `webhooks`, `runs`, `services`, `batch` | Archetype A (`cron`/`loops`/`webhooks` with `deliver` picker) + Archetype C (`runs`/`services`/`batch` live console + Job Inspector) | `FollowCron`, `FollowLoops`, `FollowWebhooks`, `FollowWebhookDeliveries`, `FollowUnattendedRuns`, `FollowBackgroundServices`, `FollowJobs`, `BatchOf` |
| **Rooms, Bots & Chat Apps** | `RoomsService`, `BotsService`, `GatewayService`, `ChatAppsService`, `AccessService`, `MessagingService` | `rooms`, `bots`, `chatapps`, `pairing` | Archetype A (Room list + live `FollowRoom` transcript & file uploads; Chat Apps setup/status + `AccessService` pairing queues; Bots roster/outbox) | `FollowRooms`, `FollowRoom`, `UploadRoomFile`/`SaveRoomFile`, `FollowBots`, `FollowOutbox`, `FollowChatApps`, `FollowChatAppConnections` |
| **Tools, MCP & Code** | `ToolService`, `McpService`, `LspService`, `CodexAppService`, `BackendService`, `ProcessService` | `tools`, `mcp`, `mcp-events`, `connections`, `lsp`, `sandbox`, `processes` | Archetype A (`tools` groups with `GroupLink`, `mcp` servers/events, `lsp` servers) + Archetype C (`processes` live interactive terminal) + Archetype D (`sandbox`, `connections`) | `FollowConnections`, `FollowProcesses`, `FollowProcess`, `ToolService.Saved`, `ServeMCP`, `SignIn` |
| **Skills, Memory & Extensions** | `SkillsService`, `CuratorService`, `DesignService`, `MemoryService`, `ExtensionService`, `WidgetService`, `HooksService`, `PetService` | `skills`, `curator`, `design`, `memory`, `journey`, `extensions`, `hooks`, `pets`, `hatch` (+ `OPEN_WIDGET`) | Archetype A (`skills`/hub/audit, `curator`, `design`, `memory`/`journey` approvals & timeline, `extensions` + packs, `hooks`) + Engine 6 (on-demand Widgets; `pets`/`hatch` strictly inside Extensions/slash) | `FollowSecrets`, `FollowExtensions`, `FollowExtensionEvents`, `FollowWidgets`, `OpenWidget`, `FollowHooks`, `FollowHatch` |
| **Integrations & Remote Media** | `BrowserService`, `ComputerUseService`, `DesktopService`, `WebService`, `GenerateService`, `MeetService`, `SpotifyService`, `TeamsPipelineService`, `PeersService`, `RelayService`, `NemoRelayService`, `ConnectorService` | `browser`, `computer`, `desktop`, `web`, `images`, `videos`, `meet`, `spotify`, `teams-pipeline`, `peers`, `relay`, `nemorelay` | Archetype A (Integrations directory & inspector — `peers` live runs, `relay`/`nemorelay` with `NemoRelayService.Switch` progress stream, `teams-pipeline`, `meet`, `spotify`, `web`, `images`/`videos` previews) + Archetype D (`browser`/`computer`/`desktop` status & RFB handoff) | `FollowCodes`, `FollowBotDesktop`, `FollowPeerRuns`, `FollowRelay`, `FollowNemoRelay`, `FollowTeamsPipeline`, `SignIn` |
| **Security, Vault & Approvals** | `ApprovalsService`, `SecurityService`, `SecurityGuidanceService`, `EgressService`, `VaultService`, `SecretService`, `SudoService` | `approvals`, `security`, `security-guidance`, `egress`, `vault`, `secrets` | Archetype A (`approvals` allowlist/mode/suggestions, `vault` items/providers/key, `secrets` stores) + Archetype C (`security` audit + 1-click fixes, `security-guidance`, `egress` key-proxy) + Engine 2 (`SudoService`) | `FollowSecurityGuidance`, `FollowSudo`, `RunnerService.Control(key-proxy)` |
| **Diagnostics, Packages & Backups** | `DoctorService`, `DoctorClientService`, `StatusService`, `StatusClientService`, `LogsService`, `MonitoringService`, `DiagnosticsService`, `DebugService`, `PackageService`, `UpdateService`, `BackupService`, `MigrateService`, `DiskCleanupService` | `doctor`, `logs`, `monitoring`, `langfuse`, `debug`, `programs`, `update`, `backup`, `snapshot`, `migrate`, `disk-cleanup` | Archetype C (`doctor` merged client+server checks & repairs, `logs` live follow-tail + filters, `monitoring`/`langfuse`, `debug`, `update`, `disk-cleanup`) + Archetype A (`programs` managed tool runs/updates, `backup`/`snapshot` verified archives, `migrate` import plans) | `ClientOptions.Own`, `FollowLog`, `FollowMonitoring`, `FollowUpdates`, `FollowMigrations`, `FollowDiskCleanup`, `SaveBackup`/`UploadBackup` |

> **Count Verification**: Every single one of the **88** ConnectRPC services in `FRONTEND_CONTRACT.md` §5 and every single one of the **76** `UI_ACTION_KIND_OPEN_VIEW` targets in §2.6 is explicitly assigned above — zero orphaned services, zero unhandled `UiAction`s, zero proto guesswork.

---

## 6. Package Layout (`internal/tui/`)

```text
internal/tui/
├── app.go                 // Matrix app.Run bootstrap, ThemeSeed, ToastProvider, global commands, unified route/modal navigation
├── chat_*.go              // Session lifecycle, composer handlers, turn actions, and session notices hooks
├── kit/
│   └── kit.go             // Shared Matrix layout primitives: HeaderBar, ResponsiveWorkbench, SidebarWorkbench, KeyedScrollBody, GroupCard, ListRow, ModalDialog, Plural
├── rt/
│   ├── runtime.go         // icebath.Connect lifecycle, Move/Switch/Attend/Presence, Own checks/status, Parting/Depart, reactive stores
│   ├── services.go        // Typed ConnectRPC service client bundle bound to Client.Conn()
│   ├── prompts.go         // DeviceOptions.Consent broker + local device.json controls + unified prompt queues
│   ├── voice.go           // VoiceService/SpeechService full-duplex, dictation, and audio level state
│   └── errors.go          // Typed icebath.RefusalOf(err) -> user-facing message mapper
├── theme/
│   ├── palette.go         // Official Dark/Light Seeds (#0B0F15/#F4F7FA, #7DD3FC/#0369A1, #EF233C/#DC2626), glyphs, frames
│   ├── registry.go        // Built-in theme seed registry
│   └── water.go           // Text-Mode-first 2x4 Braille wave caustics + voice FFT spectrum (Pixels progressive parity)
├── nav/
│   ├── routes.go          // Deterministic Route resolver mapping all OPEN_VIEW targets & Setting.Domain keys + Palette entries
│   └── palette.go         // Ctrl+K CommandPalette merging Views, Sessions, SlashService.List, and global actions
├── chat/
│   ├── view.go            // Primary full-width Chat container (Welcome Hero vs. Active Transcript + zero-remount Sessions sidebar)
│   ├── stream*.go         // Section 2.3 Transcript renderer + all 10 typed ToolResult renderers + ToolService.Saved viewer
│   ├── composer*.go       // TextArea + / SlashService + @ ReferencesService + PR/Issue previews + attachments + queue strip
│   └── voice_hud.go       // Live single-row Braille Voice HUD (HandsFree / Dictate / Speaking)
├── prompts/
│   ├── dock.go            // Unified 7-kind Prompt Dock (Approval, Device Bridge, Clarify, Sudo, Browser Code, Secret, MCP)
│   └── dock_connection.go // Interactive MCP connection & OAuth prompt card
├── engines/
│   ├── signin.go          // Universal SignInService dialog (all subject kinds, browser loopback, device code, paste, file)
│   ├── settings*.go       // Schema-driven ConfigService workbench + Server, Profiles, Backups, Migrate, Programs, Updates, Doctor, Language, Voice
│   ├── setup.go           // SetupService first-run guided plan, Prove, Blank Slate, Skip
│   ├── archives.go        // Universal archive download/upload/verify/restore + export format/options
│   ├── jobs.go            // Universal RunnerService.WatchJobs / FollowJob inspector
│   ├── processes.go       // Universal ProcessService.Watch / Follow / interactive Input console
│   ├── stop.go            // Emergency Stop & Pause dialog (PauseService.Hold / Release)
│   ├── sessions*.go       // Session details, import, upload, and SessionSettingsDialog / ContextUsageDialog
│   ├── subagents*.go      // Running subagents, spawn trees, and workspace/library dialogs
│   └── widgets.go         // ExtensionService + on-demand WidgetService.Open/Watch host
├── views/
│   ├── router.go          // Dispatches non-Chat nav.Routes to domain views
│   ├── board*.go          // Kanban boards, tasks, projects, worktrees, goals, and verify
│   ├── automation*.go     // Cron, inbox, loops, webhooks, unattended runs, deliveries, and batches
│   ├── models*.go         // Providers, accounts, Codex, local models, catalog, and sign-in proxy
│   ├── capabilities*.go   // Skills, memory, extensions, hooks, curator, design system, and on-demand pets/widgets
│   ├── tools*.go          // Tool groups, MCP servers/events/endpoint, execution backends, and LSP servers
│   ├── rooms*.go          // Chat apps, pairing/access, rooms, bots, and messaging gateway
│   ├── integrations*.go   // Browser, computer use, desktop, web search, media, meet, spotify, teams pipeline, peers, relay, NeMo relay
│   ├── security*.go       // Approvals, security audit & guidance, vault, secret sources, and egress proxy
│   └── console*.go        // Status, monitoring, disk cleanup, debug, trajectories, logs, checkpoints, storage, services, insights
└── visual_qa_test.go      // Matrix utility.Render + Root().Image(10x20) PNG snapshot suite (Text Mode FIRST + Pixel Mode parity)
```

---

## 7. Global Keyboard Map (Minimal & Non-Conflicting)

No bottom footer keybind bar is ever rendered. Press `?` anywhere outside text entry (or click top-right `?`) to open the centered `Keyboard shortcuts` dialog:

| Chord | Scope | Action |
| --- | --- | --- |
| `Ctrl+K` | Global | Jump to any view, session, or `/command` (`CommandPalette`) |
| `Esc` | Global | Close overlay/modal, return to Chat from any view, or stop a running response when in Chat |
| `Ctrl+B` | Global | Toggle Sessions tree sidebar / drawer |
| `Ctrl+N` | Global | Start new chat session |
| `Alt+V` | Global | Toggle hands-free voice mode |
| `Alt+D` | Global | Dictate a message into the composer |
| `Alt+N` | Global | Open Notifications drawer |
| `Alt+T` | Global | Toggle Dark / Light theme |
| `Alt+.` | Global | Emergency stop / pause dialog (works over any modal or prompt) |
| `Ctrl+Q` | Global | Graceful quit (`Parting` check → `Depart`) |
| `?` | Non-input | Open `Keyboard shortcuts` dialog (`HelpBar` expanded) |

---

## 8. Visual Verification Contract

Every PR modifying `internal/tui/` must pass `go test -tags goolm ./internal/tui -run TestRealE2ETextModeVisualQA`, rendering PNGs via `matrix/utility.Render` + `har.Root().Image(image.Pt(10, 20))` across:
1. **Text Mode (`KittyGraphics: false, RoundedCaps: false`)** — Primary baseline across `144×44` Dark, `144×44` Light, and `80×24` Dark covering Welcome, Active Full-Width Chat, Voice + Unified Prompt Dock (with full `-`/`+` diff), Command Palette, Shortcuts Dialog, and all domain views (Settings, Models, Tasks, Automation, Rooms, Tools, Capabilities, Integrations, Security, Diagnostics).
2. **Pixel Mode (`KittyGraphics: true, RoundedCaps: true`)** — Parity check verifying progressive artwork/rim rendering without breaking alignment or legibility.
3. Every rendered PNG is visually inspected — zero clipped buttons, zero truncated headers, zero overlapping overlays, zero empty diff frames at `80×24`, zero footer keybind bars.
