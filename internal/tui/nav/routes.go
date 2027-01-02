package nav

import (
	"cmp"
	"strings"
)

// ViewID identifies one of the 5 canonical TUI destinations.
type ViewID string

const (
	ViewConversations ViewID = "conversations" // Default: Chat, Rooms, Bots, Meetings
	ViewWork          ViewID = "work"          // Boards, Projects, Files, Checkpoints, Goals
	ViewAutomations   ViewID = "automations"   // Schedules, Loops, Webhooks, Batches
	ViewActivity      ViewID = "activity"      // Overview, Subagents, Processes, Peers, Logs, Desktop
	ViewSettings      ViewID = "settings"      // Unified Settings (6 domain-free categories, 37 leaves)
)

// SettingsCategory identifies one of the 6 domain-free one-word Settings categories.
type SettingsCategory string

const (
	SettingsGeneral      SettingsCategory = "general"
	SettingsSecurity     SettingsCategory = "security"
	SettingsIntegrations SettingsCategory = "integrations"
	SettingsExtensions   SettingsCategory = "extensions"
	SettingsData         SettingsCategory = "data"
	SettingsSystem       SettingsCategory = "system"
)

// Route is a concrete navigation destination resolved from user intent or a server UiAction.
type Route struct {
	View      ViewID           // Canonical 5 views ("" treated as ViewConversations)
	Category  SettingsCategory // Populated when View == ViewSettings
	Leaf      string           // Canvas sub-view ("chat", "boards", ...) or Settings leaf ("preferences", "providers", ...)
	Tab       string           // Optional intra-leaf tab ("local", "bridges", "aliases", "swarms", "worktrees", ...)
	Target    string           // Exact server OPEN_VIEW target or ConfigService setting key
	Argument  string           // Raw UiAction.argument
	Extension string           // Extension name for OPEN_WIDGET
	IsWidget  bool
	NavSeq    uint64 // Monotonic navigation stamp
}

// EffectiveView normalizes an empty View to ViewConversations.
func (r Route) EffectiveView() ViewID {
	if r.View == "" {
		return ViewConversations
	}
	return r.View
}

// EffectiveLeaf returns the normalized sub-view or leaf ID for r.
func (r Route) EffectiveLeaf() string {
	if l := strings.ToLower(strings.TrimSpace(r.Leaf)); l != "" {
		return l
	}
	switch r.EffectiveView() {
	case ViewConversations:
		return "chat"
	case ViewWork:
		return "boards"
	case ViewAutomations:
		return "schedules"
	case ViewActivity:
		return "overview"
	case ViewSettings:
		return DefaultLeafForCategory(r.EffectiveCategory())
	default:
		return "chat"
	}
}

// EffectiveCategory returns the normalized SettingsCategory when View == ViewSettings.
func (r Route) EffectiveCategory() SettingsCategory {
	if r.Category != "" {
		return r.Category
	}
	return SettingsGeneral
}

// IsPrimaryChat reports whether r points to the default Conversations:Chat surface.
func (r Route) IsPrimaryChat() bool {
	return r.EffectiveView() == ViewConversations && r.EffectiveLeaf() == "chat"
}

// SameLocation reports whether two routes point to the same surface/leaf/tab/target (ignoring NavSeq).
func (r Route) SameLocation(other Route) bool {
	return r.EffectiveView() == other.EffectiveView() &&
		r.Category == other.Category &&
		r.EffectiveLeaf() == other.EffectiveLeaf() &&
		r.Tab == other.Tab &&
		r.Target == other.Target &&
		r.Argument == other.Argument
}

// SettingsRoute constructs a canonical Settings Route.
func SettingsRoute(cat SettingsCategory, leaf, target, argument string) Route {
	return Route{
		View:     ViewSettings,
		Category: cat,
		Leaf:     leaf,
		Target:   target,
		Argument: argument,
	}
}

// CanvasRoute constructs a canonical Live Canvas Route.
func CanvasRoute(view ViewID, leaf, tab, target, argument string) Route {
	return Route{
		View:     view,
		Leaf:     leaf,
		Tab:      tab,
		Target:   target,
		Argument: argument,
	}
}

// CanvasSpec describes one of the 4 Live Canvases shown at the top of the Command Palette.
type CanvasSpec struct {
	View        ViewID
	Title       string
	Description string
	Keywords    []string
	DefaultLeaf string
}

// Canvases lists the 4 Live Canvases in canonical order.
var Canvases = []CanvasSpec{
	{View: ViewConversations, Title: "Conversations", Description: "Chat, rooms, bots, meetings", Keywords: []string{"chat", "sessions", "rooms", "bots", "meetings"}, DefaultLeaf: "chat"},
	{View: ViewWork, Title: "Work", Description: "Boards, projects, files, checkpoints, goals", Keywords: []string{"boards", "kanban", "swarms", "projects", "files", "worktrees", "checkpoints", "goals", "tasks"}, DefaultLeaf: "boards"},
	{View: ViewAutomations, Title: "Automations", Description: "Schedules, loops, webhooks, batches", Keywords: []string{"cron", "schedules", "loops", "heartbeats", "webhooks", "batches", "inbox"}, DefaultLeaf: "schedules"},
	{View: ViewActivity, Title: "Activity", Description: "Live runs, subagents, processes, peers, logs, desktop", Keywords: []string{"runs", "subagents", "processes", "peers", "logs", "desktop", "services", "deliveries", "monitor"}, DefaultLeaf: "overview"},
}

// CategorySpec describes one of the 6 one-word Settings categories shown at the top of the Command Palette.
type CategorySpec struct {
	ID          SettingsCategory
	Title       string
	Description string
	Keywords    []string
	DefaultLeaf string
}

// SettingsCategories lists the 6 domain-free one-word Settings categories in canonical order.
var SettingsCategories = []CategorySpec{
	{ID: SettingsGeneral, Title: "General", Description: "Preferences, defaults, voice, setup", Keywords: []string{"settings", "preferences", "defaults", "voice", "setup", "theme", "language", "keybindings"}, DefaultLeaf: "preferences"},
	{ID: SettingsSecurity, Title: "Security", Description: "Profiles, credentials, vault, approvals, sandbox, egress, audit", Keywords: []string{"profiles", "credentials", "secrets", "vault", "approvals", "sandbox", "egress", "audit", "permissions"}, DefaultLeaf: "profiles"},
	{ID: SettingsIntegrations, Title: "Integrations", Description: "Providers, channels, meetings, relays, peers, search, media", Keywords: []string{"providers", "models", "channels", "chatapps", "meetings", "relays", "peers", "search", "media", "spotify"}, DefaultLeaf: "providers"},
	{ID: SettingsExtensions, Title: "Extensions", Description: "Tools, MCP, LSP, browser, desktop, skills, hooks, plugins", Keywords: []string{"tools", "mcp", "lsp", "browser", "desktop", "skills", "hooks", "plugins", "widgets"}, DefaultLeaf: "tools"},
	{ID: SettingsData, Title: "Data", Description: "Memory, storage, backups, migration, usage", Keywords: []string{"memory", "storage", "backups", "migration", "usage", "insights", "database", "cleanup"}, DefaultLeaf: "memory"},
	{ID: SettingsSystem, Title: "System", Description: "Server, packages, updates, diagnostics, telemetry, config", Keywords: []string{"server", "webapp", "packages", "programs", "updates", "diagnostics", "doctor", "telemetry", "config", "env"}, DefaultLeaf: "server"},
}

// Entry describes one canonical navigable destination (Canvas sub-view or Settings leaf) in the Palette.
type Entry struct {
	ID          string
	Title       string
	Description string
	Group       string // Canvas title or Settings Category title
	Scope       string // "actions" for Canvas sub-views, "settings" for Settings leaves
	Keywords    []string
	Route       Route
}

// DefaultLeafForCategory returns the primary leaf ID for a SettingsCategory.
func DefaultLeafForCategory(cat SettingsCategory) string {
	for _, c := range SettingsCategories {
		if c.ID == cat {
			return c.DefaultLeaf
		}
	}
	return "preferences"
}

// CategoryTitle returns the one-word display title for cat.
func CategoryTitle(cat SettingsCategory) string {
	for _, c := range SettingsCategories {
		if c.ID == cat {
			return c.Title
		}
	}
	return "General"
}

// CanvasTitle returns the one-word display title for v.
func CanvasTitle(v ViewID) string {
	for _, cv := range Canvases {
		if cv.View == v {
			return cv.Title
		}
	}
	if v == ViewSettings {
		return "Settings"
	}
	return "Conversations"
}

// LeafTitle returns the display title for a Canvas sub-view or Settings leaf.
func LeafTitle(v ViewID, cat SettingsCategory, leaf string) string {
	l := strings.ToLower(strings.TrimSpace(leaf))
	if l == "" {
		return ""
	}
	for _, e := range PaletteEntries {
		if e.Route.EffectiveView() == v && (v != ViewSettings || e.Route.Category == cat) && strings.EqualFold(e.Route.Leaf, l) {
			return e.Title
		}
	}
	return strings.ToUpper(l[:1]) + l[1:]
}

// ContextCrumb returns the clean top-bar breadcrumb label for r (empty for primary Chat with no session).
func (r Route) ContextCrumb(sessionTitle string) (label string, muted bool) {
	switch r.EffectiveView() {
	case ViewConversations:
		leaf := r.EffectiveLeaf()
		if leaf == "chat" {
			if st := strings.TrimSpace(sessionTitle); st != "" {
				return st, false
			}
			return "New conversation", true
		}
		return "Conversations / " + LeafTitle(ViewConversations, "", leaf), false
	case ViewSettings:
		catTitle := CategoryTitle(r.EffectiveCategory())
		if leaf := r.EffectiveLeaf(); leaf != "" {
			return "Settings / " + catTitle + " / " + LeafTitle(ViewSettings, r.EffectiveCategory(), leaf), false
		}
		return "Settings / " + catTitle, false
	default:
		ct := CanvasTitle(r.EffectiveView())
		if leaf := r.EffectiveLeaf(); leaf != "" {
			lt := LeafTitle(r.EffectiveView(), "", leaf)
			if lt != "" && !strings.EqualFold(lt, ct) {
				return ct + " / " + lt, false
			}
		}
		return ct, false
	}
}

// Title returns the short surface title for r (used in Return labels and headers).
func (r Route) Title() string {
	switch r.EffectiveView() {
	case ViewConversations:
		if r.EffectiveLeaf() == "chat" {
			return "Chat"
		}
		return LeafTitle(ViewConversations, "", r.EffectiveLeaf())
	case ViewSettings:
		return "Settings"
	default:
		return CanvasTitle(r.EffectiveView())
	}
}

// PaletteEntries lists every canonical Canvas sub-view and all 37 one-word Settings leaves
// with zero `&` titles and zero vendor category/leaf titles.
var PaletteEntries = []Entry{
	// Conversations sub-views
	{ID: "conv-chat", Title: "Chat", Description: "Active conversation and composer", Group: "Conversations", Scope: "actions", Keywords: []string{"chat", "conversation", "sessions", "messages"}, Route: CanvasRoute(ViewConversations, "chat", "", "", "")},
	{ID: "conv-rooms", Title: "Rooms", Description: "Shared multi-agent rooms", Group: "Conversations", Scope: "actions", Keywords: []string{"rooms", "multiplayer", "team", "outbox"}, Route: CanvasRoute(ViewConversations, "rooms", "", "rooms", "")},
	{ID: "conv-bots", Title: "Bots", Description: "Agent handles, threads, outbox", Group: "Conversations", Scope: "actions", Keywords: []string{"bots", "handles", "personas", "outbox"}, Route: CanvasRoute(ViewConversations, "bots", "", "bots", "")},
	{ID: "conv-meetings", Title: "Meetings", Description: "Join calls, transcripts, recordings", Group: "Conversations", Scope: "actions", Keywords: []string{"meet", "google meet", "calls", "meetings", "recordings"}, Route: CanvasRoute(ViewConversations, "meetings", "", "meet", "")},

	// Work sub-views
	{ID: "work-boards", Title: "Boards", Description: "Kanban tasks, swarms, dispatch", Group: "Work", Scope: "actions", Keywords: []string{"kanban", "board", "tasks", "swarms", "workers", "triage", "dispatch"}, Route: CanvasRoute(ViewWork, "boards", "kanban", "kanban", "")},
	{ID: "work-projects", Title: "Projects", Description: "Repositories, git status, verify checks", Group: "Work", Scope: "actions", Keywords: []string{"projects", "repos", "workspace", "verify", "tests", "lint", "build"}, Route: CanvasRoute(ViewWork, "projects", "", "projects", "")},
	{ID: "work-files", Title: "Files", Description: "Workspace files, diffs, git worktrees", Group: "Work", Scope: "actions", Keywords: []string{"files", "worktrees", "worktree", "git", "branch", "editor"}, Route: CanvasRoute(ViewWork, "files", "", "worktrees", "")},
	{ID: "work-checkpoints", Title: "Checkpoints", Description: "File undo timeline and restore", Group: "Work", Scope: "actions", Keywords: []string{"checkpoints", "rollback", "restore", "undo"}, Route: CanvasRoute(ViewWork, "checkpoints", "", "rollback", "")},
	{ID: "work-goals", Title: "Goals", Description: "Multi-step objectives, criteria, gates", Group: "Work", Scope: "actions", Keywords: []string{"goals", "objectives", "plan", "subgoal", "gates"}, Route: CanvasRoute(ViewWork, "goals", "", "goals", "")},

	// Automations sub-views
	{ID: "auto-schedules", Title: "Schedules", Description: "Recurring cron jobs and inbox", Group: "Automations", Scope: "actions", Keywords: []string{"cron", "schedules", "timer", "inbox", "automation"}, Route: CanvasRoute(ViewAutomations, "schedules", "", "cron", "")},
	{ID: "auto-loops", Title: "Loops", Description: "Repeating check-ins and heartbeats", Group: "Automations", Scope: "actions", Keywords: []string{"loops", "loop", "heartbeat", "repeat"}, Route: CanvasRoute(ViewAutomations, "loops", "", "loops", "")},
	{ID: "auto-webhooks", Title: "Webhooks", Description: "Inbound HTTP triggers and deliveries", Group: "Automations", Scope: "actions", Keywords: []string{"webhooks", "webhook", "http", "incoming", "trigger"}, Route: CanvasRoute(ViewAutomations, "webhooks", "", "webhooks", "")},
	{ID: "auto-batches", Title: "Batches", Description: "Bulk dataset runs and JSONL export", Group: "Automations", Scope: "actions", Keywords: []string{"batch", "batches", "bulk", "dataset", "evals"}, Route: CanvasRoute(ViewAutomations, "batches", "", "batch", "")},

	// Activity sub-views
	{ID: "act-overview", Title: "Overview", Description: "Live jobs, sessions, and server health", Group: "Activity", Scope: "actions", Keywords: []string{"overview", "activity", "services", "jobs", "teams-pipeline", "background"}, Route: CanvasRoute(ViewActivity, "overview", "", "overview", "")},
	{ID: "act-runs", Title: "Runs", Description: "Unattended runs, deliveries, and targets", Group: "Activity", Scope: "actions", Keywords: []string{"runs", "deliveries", "targets", "unattended", "runner"}, Route: CanvasRoute(ViewActivity, "overview", "runs", "runs", "")},
	{ID: "act-subagents", Title: "Subagents", Description: "Live subagents, spawn trees, steer", Group: "Activity", Scope: "actions", Keywords: []string{"subagents", "agents", "trees", "steer", "compare"}, Route: CanvasRoute(ViewActivity, "subagents", "", "agents", "")},
	{ID: "act-processes", Title: "Processes", Description: "Interactive PTY consoles and stdin", Group: "Activity", Scope: "actions", Keywords: []string{"processes", "pty", "shell", "terminal"}, Route: CanvasRoute(ViewActivity, "processes", "", "processes", "")},
	{ID: "act-peers", Title: "Peers", Description: "Remote peer runs and transcripts", Group: "Activity", Scope: "actions", Keywords: []string{"peers", "remote runs", "mesh", "a2a"}, Route: CanvasRoute(ViewActivity, "peers", "", "peers", "runs")},
	{ID: "act-logs", Title: "Logs", Description: "Live masked server log stream", Group: "Activity", Scope: "actions", Keywords: []string{"logs", "live logs", "tail", "errors", "warnings"}, Route: CanvasRoute(ViewActivity, "logs", "", "logs", "")},
	{ID: "act-desktop", Title: "Desktop", Description: "Live virtual desktop screen and lease", Group: "Activity", Scope: "actions", Keywords: []string{"desktop", "vnc", "screen", "gui"}, Route: CanvasRoute(ViewActivity, "desktop", "", "desktop", "")},

	// Settings: General (4 leaves)
	{ID: "set-general-preferences", Title: "Preferences", Description: "Theme, language, keybindings, network", Group: "General", Scope: "settings", Keywords: []string{"settings", "preferences", "theme", "language", "locale", "i18n", "keybindings", "shortcuts", "network"}, Route: SettingsRoute(SettingsGeneral, "preferences", "settings", "")},
	{ID: "set-general-defaults", Title: "Defaults", Description: "Agent defaults, prompts, quick commands, orchestration", Group: "General", Scope: "settings", Keywords: []string{"defaults", "agent", "prompt", "quick commands", "size", "context", "delegation", "kanban", "cron", "loops", "runner", "batch"}, Route: SettingsRoute(SettingsGeneral, "defaults", "size", "")},
	{ID: "set-general-voice", Title: "Voice", Description: "Hands-free speech, TTS, STT, wake word", Group: "General", Scope: "settings", Keywords: []string{"voice", "speech", "tts", "stt", "wake", "recognition", "microphone"}, Route: SettingsRoute(SettingsGeneral, "voice", "voice", "")},
	{ID: "set-general-setup", Title: "Setup", Description: "Guided first-run setup checklist", Group: "General", Scope: "settings", Keywords: []string{"setup", "onboarding", "first-run", "checklist", "preset"}, Route: SettingsRoute(SettingsGeneral, "setup", "setup", "")},

	// Settings: Security (7 leaves)
	{ID: "set-security-profiles", Title: "Profiles", Description: "Workspaces, personas, SOUL.md", Group: "Security", Scope: "settings", Keywords: []string{"profiles", "workspace", "personality", "personalities", "soul", "persona"}, Route: SettingsRoute(SettingsSecurity, "profiles", "profiles", "")},
	{ID: "set-security-credentials", Title: "Credentials", Description: "Secret sources and active sign-ins", Group: "Security", Scope: "settings", Keywords: []string{"secrets", "credentials", "1password", "bitwarden", "keychain", "signin"}, Route: SettingsRoute(SettingsSecurity, "credentials", "secrets", "")},
	{ID: "set-security-vault", Title: "Vault", Description: "Encrypted logins and stored credentials", Group: "Security", Scope: "settings", Keywords: []string{"vault", "passwords", "logins", "tokens"}, Route: SettingsRoute(SettingsSecurity, "vault", "vault", "")},
	{ID: "set-security-approvals", Title: "Approvals", Description: "Command allowlists and pause policies", Group: "Security", Scope: "settings", Keywords: []string{"approvals", "allowlist", "permissions", "yolo", "pause"}, Route: SettingsRoute(SettingsSecurity, "approvals", "approvals", "")},
	{ID: "set-security-sandbox", Title: "Sandbox", Description: "Shell execution isolation backends", Group: "Security", Scope: "settings", Keywords: []string{"sandbox", "docker", "container", "terminal", "isolation", "backend"}, Route: SettingsRoute(SettingsSecurity, "sandbox", "sandbox", "")},
	{ID: "set-security-egress", Title: "Egress", Description: "Sandbox API key proxy and firewall", Group: "Security", Scope: "settings", Keywords: []string{"egress", "proxy", "firewall", "network", "iron-proxy"}, Route: SettingsRoute(SettingsSecurity, "egress", "egress", "")},
	{ID: "set-security-audit", Title: "Audit", Description: "Security scans, guardrails, findings", Group: "Security", Scope: "settings", Keywords: []string{"security", "audit", "guard", "security-guidance", "guardrails", "osv", "scan"}, Route: SettingsRoute(SettingsSecurity, "audit", "security", "")},

	// Settings: Integrations (7 leaves)
	{ID: "set-integrations-providers", Title: "Providers", Description: "Model providers, local runtimes, bridges, aliases", Group: "Integrations", Scope: "settings", Keywords: []string{"providers", "models", "openai", "anthropic", "gemini", "routing", "fallback", "local", "llamacpp", "gguf", "catalog", "codex", "acp", "aliases"}, Route: SettingsRoute(SettingsIntegrations, "providers", "providers", "")},
	{ID: "set-integrations-channels", Title: "Channels", Description: "Chat apps, platforms, gateways, connectors, pairing", Group: "Integrations", Scope: "settings", Keywords: []string{"chat apps", "chatapps", "channels", "gateway", "connector", "pairing", "slack", "telegram", "discord", "matrix", "whatsapp"}, Route: SettingsRoute(SettingsIntegrations, "channels", "chatapps", "")},
	{ID: "set-integrations-meetings", Title: "Meetings", Description: "Meeting providers and pipelines", Group: "Integrations", Scope: "settings", Keywords: []string{"meetings", "meet", "teams", "msgraph", "calendar"}, Route: SettingsRoute(SettingsIntegrations, "meetings", "meet", "")},
	{ID: "set-integrations-relays", Title: "Relays", Description: "Local API relay, sign-in proxy, listeners", Group: "Integrations", Scope: "settings", Keywords: []string{"relay", "signin_proxy", "signin-proxy", "api", "webhook_listener"}, Route: SettingsRoute(SettingsIntegrations, "relays", "relay", "")},
	{ID: "set-integrations-peers", Title: "Peers", Description: "Linked peer servers and invites", Group: "Integrations", Scope: "settings", Keywords: []string{"peers", "peer machines", "mesh", "a2a", "invite", "servers"}, Route: SettingsRoute(SettingsIntegrations, "peers", "peers", "")},
	{ID: "set-integrations-search", Title: "Search", Description: "Web search providers and blocklist", Group: "Integrations", Scope: "settings", Keywords: []string{"web", "search", "extract", "tavily", "brave", "blocklist", "x_search"}, Route: SettingsRoute(SettingsIntegrations, "search", "web", "")},
	{ID: "set-integrations-media", Title: "Media", Description: "Image generation, video generation, playback", Group: "Integrations", Scope: "settings", Keywords: []string{"media", "images", "videos", "generate", "spotify", "music", "playback"}, Route: SettingsRoute(SettingsIntegrations, "media", "images", "")},

	// Settings: Extensions (8 leaves)
	{ID: "set-extensions-tools", Title: "Tools", Description: "Built-in tool groups and session access", Group: "Extensions", Scope: "settings", Keywords: []string{"tools", "toolsets", "places", "vision", "code_execution"}, Route: SettingsRoute(SettingsExtensions, "tools", "tools", "")},
	{ID: "set-extensions-mcp", Title: "MCP", Description: "External tool servers, OAuth, events", Group: "Extensions", Scope: "settings", Keywords: []string{"mcp", "mcp servers", "mcp-events", "connections", "oauth", "catalog"}, Route: SettingsRoute(SettingsExtensions, "mcp", "mcp", "")},
	{ID: "set-extensions-lsp", Title: "LSP", Description: "Language servers and code intelligence", Group: "Extensions", Scope: "settings", Keywords: []string{"lsp", "gopls", "typescript", "diagnostics"}, Route: SettingsRoute(SettingsExtensions, "lsp", "lsp", "")},
	{ID: "set-extensions-browser", Title: "Browser", Description: "Headless or desktop browser control", Group: "Extensions", Scope: "settings", Keywords: []string{"browser", "chrome", "playwright", "camofox"}, Route: SettingsRoute(SettingsExtensions, "browser", "browser", "")},
	{ID: "set-extensions-desktop", Title: "Desktop", Description: "Virtual desktop install and computer use", Group: "Extensions", Scope: "settings", Keywords: []string{"desktop", "computer", "computer_use", "bot_desktop", "gui"}, Route: SettingsRoute(SettingsExtensions, "desktop", "computer", "")},
	{ID: "set-extensions-skills", Title: "Skills", Description: "Reusable instructions, curator, design packs", Group: "Extensions", Scope: "settings", Keywords: []string{"skills", "skill curator", "curator", "design", "hub", "bundles", "learn"}, Route: SettingsRoute(SettingsExtensions, "skills", "skills", "")},
	{ID: "set-extensions-hooks", Title: "Hooks", Description: "Lifecycle shell hooks and relays", Group: "Extensions", Scope: "settings", Keywords: []string{"hooks", "lifecycle", "events", "shell", "nemorelay", "nemo"}, Route: SettingsRoute(SettingsExtensions, "hooks", "hooks", "")},
	{ID: "set-extensions-plugins", Title: "Plugins", Description: "Installed extensions, packs, widgets", Group: "Extensions", Scope: "settings", Keywords: []string{"extensions", "plugins", "packs", "widgets"}, Route: SettingsRoute(SettingsExtensions, "plugins", "extensions", "")},

	// Settings: Data (5 leaves)
	{ID: "set-data-memory", Title: "Memory", Description: "Saved notes, timeline, staged review", Group: "Data", Scope: "settings", Keywords: []string{"memory", "journey", "notes", "recall", "timeline"}, Route: SettingsRoute(SettingsData, "memory", "memory", "")},
	{ID: "set-data-storage", Title: "Storage", Description: "Session store, cleanup, worktrees, trajectories", Group: "Data", Scope: "settings", Keywords: []string{"storage", "autoprune", "disk-cleanup", "cleanup", "trajectory", "trajectories", "database", "sqlite"}, Route: SettingsRoute(SettingsData, "storage", "storage", "")},
	{ID: "set-data-backups", Title: "Backups", Description: "Snapshots, verification, archive transfer", Group: "Data", Scope: "settings", Keywords: []string{"backup", "backups", "snapshot", "restore", "export", "import"}, Route: SettingsRoute(SettingsData, "backups", "backup", "")},
	{ID: "set-data-migration", Title: "Migration", Description: "Import history and config from other tools", Group: "Data", Scope: "settings", Keywords: []string{"migrate", "migration", "import", "transfer", "openclaw"}, Route: SettingsRoute(SettingsData, "migration", "migrate", "")},
	{ID: "set-data-usage", Title: "Usage", Description: "Token usage, spend, model analytics", Group: "Data", Scope: "settings", Keywords: []string{"usage", "insights", "cost", "tokens", "analytics", "spend"}, Route: SettingsRoute(SettingsData, "usage", "usage", "")},

	// Settings: System (6 leaves)
	{ID: "set-system-server", Title: "Server", Description: "Remote host, daemon, web interface, device bridge", Group: "System", Scope: "settings", Keywords: []string{"server", "service", "daemon", "webapp", "webui", "web ui", "remote", "host", "device", "bridge"}, Route: SettingsRoute(SettingsSystem, "server", "server", "")},
	{ID: "set-system-packages", Title: "Packages", Description: "Helper runtimes, downloads, shell PATH", Group: "System", Scope: "settings", Keywords: []string{"packages", "programs", "path", "binaries", "uv", "bun", "ffmpeg"}, Route: SettingsRoute(SettingsSystem, "packages", "programs", "")},
	{ID: "set-system-updates", Title: "Updates", Description: "Check releases, upgrade, uninstall", Group: "System", Scope: "settings", Keywords: []string{"update", "updates", "upgrade", "version", "release", "uninstall"}, Route: SettingsRoute(SettingsSystem, "updates", "update", "")},
	{ID: "set-system-diagnostics", Title: "Diagnostics", Description: "Health checks, status, debug bundle, hardware", Group: "System", Scope: "settings", Keywords: []string{"doctor", "diagnostics", "system", "status", "debug", "bundle", "health", "hardware"}, Route: SettingsRoute(SettingsSystem, "diagnostics", "doctor", "")},
	{ID: "set-system-telemetry", Title: "Telemetry", Description: "OpenTelemetry exporters, Langfuse, logging", Group: "System", Scope: "settings", Keywords: []string{"monitoring", "telemetry", "otel", "langfuse", "logging", "metrics", "traces"}, Route: SettingsRoute(SettingsSystem, "telemetry", "monitoring", "")},
	{ID: "set-system-config", Title: "Config", Description: "Raw config files, .env variables, check", Group: "System", Scope: "settings", Keywords: []string{"config", "yaml", "environment", "env", "files", "raw"}, Route: SettingsRoute(SettingsSystem, "config", "environment", "")},
}

// ResolveOpenView deterministically maps every one of the 127 canonical OPEN_VIEW targets
// (TUI_SPEC.md Section 8) plus dynamic ConfigService keys to a canonical 5-View / 6-Category Route.
func ResolveOpenView(target, argument string) Route {
	t := strings.ToLower(strings.TrimSpace(target))
	arg := strings.TrimSpace(argument)

	canvas := func(v ViewID, leaf, tab string) Route {
		return Route{View: v, Leaf: leaf, Tab: tab, Target: t, Argument: arg}
	}
	setting := func(cat SettingsCategory, leaf, tab string) Route {
		return Route{View: ViewSettings, Category: cat, Leaf: leaf, Tab: tab, Target: t, Argument: arg}
	}

	switch t {
	// Conversations:Chat (7)
	case "resume", "search", "queue", "model", "context", "history", "reasoning":
		return canvas(ViewConversations, "chat", "")

	// Conversations:Rooms / Bots / Meetings (3)
	case "rooms":
		return canvas(ViewConversations, "rooms", "")
	case "bots":
		return canvas(ViewConversations, "bots", "")
	case "meet":
		return canvas(ViewConversations, "meetings", "")

	// Work (10)
	case "kanban", "boards":
		return canvas(ViewWork, "boards", "kanban")
	case "swarms":
		return canvas(ViewWork, "boards", "swarms")
	case "projects", "project":
		return canvas(ViewWork, "projects", "")
	case "verify":
		return canvas(ViewWork, "projects", "verify")
	case "worktree", "worktrees":
		return canvas(ViewWork, "files", "worktrees")
	case "files":
		return canvas(ViewWork, "files", "files")
	case "rollback", "checkpoints":
		return canvas(ViewWork, "checkpoints", "")
	case "goals", "goal":
		return canvas(ViewWork, "goals", "")

	// Automations (7)
	case "cron", "schedules":
		return canvas(ViewAutomations, "schedules", "")
	case "inbox":
		return canvas(ViewAutomations, "schedules", "inbox")
	case "loops", "loop", "heartbeat":
		return canvas(ViewAutomations, "loops", "")
	case "webhooks":
		return canvas(ViewAutomations, "webhooks", "")
	case "batch", "batches":
		return canvas(ViewAutomations, "batches", "")

	// Activity (7)
	case "runs", "services", "deliveries", "teams-pipeline":
		return canvas(ViewActivity, "overview", t)
	case "agents", "subagents":
		return canvas(ViewActivity, "subagents", "")
	case "processes":
		return canvas(ViewActivity, "processes", "")
	case "logs":
		return canvas(ViewActivity, "logs", "")

	// Overlays (4)
	case "setup":
		return setting(SettingsGeneral, "setup", "")
	case "pause":
		return canvas(ViewConversations, "chat", "")
	case "desktop":
		return canvas(ViewActivity, "desktop", "")
	case "connections":
		return setting(SettingsExtensions, "mcp", "connections")

	// Settings:General (12)
	case "settings", "language":
		return setting(SettingsGeneral, "preferences", "")
	case "size", "agent.quick_commands":
		return setting(SettingsGeneral, "defaults", "")
	case "voice":
		return setting(SettingsGeneral, "voice", "")
	case "speech", "speech.tts", "speech.stt", "speech.live", "speech.wake", "recognition", "wake":
		return Route{View: ViewSettings, Category: SettingsGeneral, Leaf: "voice", Target: t, Argument: cmp.Or(arg, t)}

	// Settings:Security (12)
	case "profiles", "personality", "agent.personalities":
		return setting(SettingsSecurity, "profiles", "")
	case "secrets":
		return setting(SettingsSecurity, "credentials", "")
	case "vault":
		return setting(SettingsSecurity, "vault", "")
	case "approvals":
		return setting(SettingsSecurity, "approvals", "")
	case "sandbox", "terminal":
		return setting(SettingsSecurity, "sandbox", "")
	case "egress":
		return setting(SettingsSecurity, "egress", "")
	case "security", "guard":
		return setting(SettingsSecurity, "audit", "")
	case "security-guidance":
		return setting(SettingsSecurity, "audit", "guidance")

	// Settings:Integrations (27)
	case "providers", "models", "add", "add-provider", "templates", "routing":
		return setting(SettingsIntegrations, "providers", "providers")
	case "llamacpp", "local", "catalog", "model-catalog":
		return setting(SettingsIntegrations, "providers", "local")
	case "codex", "codex-app", "acp":
		return setting(SettingsIntegrations, "providers", "bridges")
	case "agent.aliases":
		return setting(SettingsIntegrations, "providers", "aliases")
	case "chatapps", "connector":
		return setting(SettingsIntegrations, "channels", "")
	case "pairing":
		return setting(SettingsIntegrations, "channels", "pairing")
	case "relay", "signin_proxy", "signin-proxy":
		return setting(SettingsIntegrations, "relays", "")
	case "peers":
		if strings.EqualFold(arg, "runs") {
			return canvas(ViewActivity, "peers", "")
		}
		return setting(SettingsIntegrations, "peers", "")
	case "web":
		return setting(SettingsIntegrations, "search", "")
	case "images":
		return setting(SettingsIntegrations, "media", "images")
	case "videos":
		return setting(SettingsIntegrations, "media", "videos")
	case "generate.images":
		return Route{View: ViewSettings, Category: SettingsIntegrations, Leaf: "media", Tab: "images", Target: "images", Argument: arg}
	case "generate.videos":
		return Route{View: ViewSettings, Category: SettingsIntegrations, Leaf: "media", Tab: "videos", Target: "videos", Argument: arg}
	case "spotify":
		return setting(SettingsIntegrations, "media", "playback")

	// Settings:Extensions (13)
	case "tools":
		return setting(SettingsExtensions, "tools", "")
	case "tools.places":
		return setting(SettingsExtensions, "tools", "places")
	case "mcp":
		return setting(SettingsExtensions, "mcp", "")
	case "mcp-events":
		return setting(SettingsExtensions, "mcp", "events")
	case "lsp":
		return setting(SettingsExtensions, "lsp", "")
	case "browser":
		return setting(SettingsExtensions, "browser", "")
	case "computer":
		return setting(SettingsExtensions, "desktop", "")
	case "skills":
		return setting(SettingsExtensions, "skills", "")
	case "curator":
		return setting(SettingsExtensions, "skills", "curator")
	case "design":
		return setting(SettingsExtensions, "skills", "design")
	case "hooks":
		return setting(SettingsExtensions, "hooks", "")
	case "nemorelay":
		return setting(SettingsExtensions, "hooks", "nemo")
	case "extensions":
		return setting(SettingsExtensions, "plugins", "")

	// Settings:Data (11)
	case "memory":
		return setting(SettingsData, "memory", "")
	case "journey":
		return setting(SettingsData, "memory", "journey")
	case "storage", "autoprune":
		return setting(SettingsData, "storage", "")
	case "disk-cleanup":
		return setting(SettingsData, "storage", "cleanup")
	case "trajectory":
		return setting(SettingsData, "storage", "trajectory")
	case "backup", "snapshot":
		return setting(SettingsData, "backups", "")
	case "migrate":
		return setting(SettingsData, "migration", "")
	case "insights", "usage":
		return setting(SettingsData, "usage", "")

	// Settings:System (14)
	case "server", "service", "daemon":
		return setting(SettingsSystem, "server", "")
	case "webapp":
		return setting(SettingsSystem, "server", "webapp")
	case "programs":
		return setting(SettingsSystem, "packages", "")
	case "path":
		return setting(SettingsSystem, "packages", "path")
	case "update":
		return setting(SettingsSystem, "updates", "")
	case "uninstall":
		return setting(SettingsSystem, "updates", "uninstall")
	case "doctor":
		return setting(SettingsSystem, "diagnostics", "")
	case "system":
		return setting(SettingsSystem, "diagnostics", "status")
	case "debug":
		return setting(SettingsSystem, "diagnostics", "debug")
	case "monitoring", "langfuse":
		return setting(SettingsSystem, "telemetry", "")
	case "environment":
		return setting(SettingsSystem, "config", "")
	}

	// Dynamic fallback: resolve ConfigService section or key prefix before falling back to System / Config.
	if cat, leaf, ok := ResolveConfigTarget(t); ok {
		return Route{View: ViewSettings, Category: cat, Leaf: leaf, Target: t, Argument: arg}
	}
	return setting(SettingsSystem, "config", "")
}

// ResolveConfigRoute maps any ConfigService setting key (and optional section key) to its exact
// owning Settings leaf with Target set to key for auto-scroll / highlight.
func ResolveConfigRoute(key, section string) Route {
	k := strings.TrimSpace(key)
	if cat, leaf, ok := ResolveConfigTarget(k); ok {
		return SettingsRoute(cat, leaf, k, "")
	}
	if cat, leaf, ok := ResolveConfigTarget(section); ok {
		return SettingsRoute(cat, leaf, k, "")
	}
	return SettingsRoute(SettingsSystem, "config", k, "")
}

// configPrefixRule binds a ConfigService key/section prefix to its single owning Settings leaf.
// More specific prefixes MUST appear before shorter parent prefixes.
type configPrefixRule struct {
	prefix   string
	category SettingsCategory
	leaf     string
}

var configPrefixRules = []configPrefixRule{
	// Specific overrides before broader parent prefixes
	{"agent.personalities", SettingsSecurity, "profiles"},
	{"agent.provider", SettingsIntegrations, "providers"},
	{"agent.model", SettingsIntegrations, "providers"},
	{"agent.fallback_providers", SettingsIntegrations, "providers"},
	{"agent.moa", SettingsIntegrations, "providers"},
	{"agent.aliases", SettingsIntegrations, "providers"},

	{"auxiliary.goal_judge", SettingsGeneral, "defaults"},
	{"auxiliary.monitor", SettingsGeneral, "defaults"},
	{"auxiliary.triage_specifier", SettingsGeneral, "defaults"},
	{"auxiliary.kanban", SettingsGeneral, "defaults"},
	{"auxiliary.approval", SettingsSecurity, "approvals"},
	{"auxiliary.vision", SettingsExtensions, "tools"},
	{"auxiliary.video", SettingsExtensions, "tools"},
	{"auxiliary.mcp", SettingsExtensions, "mcp"},
	{"auxiliary.camofox_vision", SettingsExtensions, "browser"},
	{"auxiliary.curator", SettingsExtensions, "skills"},
	{"auxiliary.extensions", SettingsExtensions, "plugins"},
	{"auxiliary.background_review", SettingsData, "memory"},
	{"auxiliary.memory_query_rewrite", SettingsData, "memory"},
	{"auxiliary.trajectory_summary", SettingsData, "storage"},

	{"tools.worktrees", SettingsGeneral, "defaults"},
	{"tools.verify", SettingsGeneral, "defaults"},
	{"tools.terminal", SettingsSecurity, "sandbox"},
	{"tools.web", SettingsIntegrations, "search"},
	{"tools.x_search", SettingsIntegrations, "search"},
	{"tools.spotify", SettingsIntegrations, "media"},
	{"tools.mcp", SettingsExtensions, "mcp"},
	{"tools.lsp", SettingsExtensions, "lsp"},
	{"tools.computer_use", SettingsExtensions, "desktop"},
	{"tools.checkpoints", SettingsData, "storage"},

	// General
	{"setup", SettingsGeneral, "setup"},
	{"general", SettingsGeneral, "preferences"},
	{"language", SettingsGeneral, "preferences"},
	{"network", SettingsGeneral, "preferences"},
	{"settings", SettingsGeneral, "preferences"},
	{"voice", SettingsGeneral, "voice"},
	{"stt", SettingsGeneral, "voice"},
	{"tts", SettingsGeneral, "voice"},
	{"wake_word", SettingsGeneral, "voice"},
	{"speech", SettingsGeneral, "voice"},
	{"agent", SettingsGeneral, "defaults"},
	{"context", SettingsGeneral, "defaults"},
	{"prompt_cache", SettingsGeneral, "defaults"},
	{"references", SettingsGeneral, "defaults"},
	{"delegation", SettingsGeneral, "defaults"},
	{"projects", SettingsGeneral, "defaults"},
	{"kanban", SettingsGeneral, "defaults"},
	{"cron", SettingsGeneral, "defaults"},
	{"loops", SettingsGeneral, "defaults"},
	{"runner", SettingsGeneral, "defaults"},
	{"batch", SettingsGeneral, "defaults"},

	// Security
	{"profiles", SettingsSecurity, "profiles"},
	{"secrets", SettingsSecurity, "credentials"},
	{"credentials", SettingsSecurity, "credentials"},
	{"vault", SettingsSecurity, "vault"},
	{"approvals", SettingsSecurity, "approvals"},
	{"pause", SettingsSecurity, "approvals"},
	{"terminal", SettingsSecurity, "sandbox"},
	{"proxy", SettingsSecurity, "egress"},
	{"egress", SettingsSecurity, "egress"},
	{"security_guidance", SettingsSecurity, "audit"},
	{"security_host", SettingsSecurity, "audit"},
	{"security", SettingsSecurity, "audit"},
	{"osv", SettingsSecurity, "audit"},

	// Integrations
	{"providers", SettingsIntegrations, "providers"},
	{"models", SettingsIntegrations, "providers"},
	{"transports", SettingsIntegrations, "providers"},
	{"tokenizers", SettingsIntegrations, "providers"},
	{"llamacpp", SettingsIntegrations, "providers"},
	{"codex_app", SettingsIntegrations, "providers"},
	{"acp", SettingsIntegrations, "providers"},
	{"auxiliary", SettingsIntegrations, "providers"},
	{"gateway", SettingsIntegrations, "channels"},
	{"bots", SettingsIntegrations, "channels"},
	{"rooms", SettingsIntegrations, "channels"},
	{"meet", SettingsIntegrations, "meetings"},
	{"teams_pipeline", SettingsIntegrations, "meetings"},
	{"msgraph", SettingsIntegrations, "meetings"},
	{"relay", SettingsIntegrations, "relays"},
	{"signin_proxy", SettingsIntegrations, "relays"},
	{"api", SettingsIntegrations, "relays"},
	{"webhook_listener", SettingsIntegrations, "relays"},
	{"webhooks", SettingsIntegrations, "relays"},
	{"peers", SettingsIntegrations, "peers"},
	{"web", SettingsIntegrations, "search"},
	{"image_gen", SettingsIntegrations, "media"},
	{"video_gen", SettingsIntegrations, "media"},

	// Extensions
	{"tools", SettingsExtensions, "tools"},
	{"browser", SettingsExtensions, "browser"},
	{"bot_desktop", SettingsExtensions, "desktop"},
	{"skills", SettingsExtensions, "skills"},
	{"hooks", SettingsExtensions, "hooks"},
	{"extensions", SettingsExtensions, "plugins"},
	{"plugins", SettingsExtensions, "plugins"},
	{"widgets", SettingsExtensions, "plugins"},

	// Data
	{"memory", SettingsData, "memory"},
	{"sessions", SettingsData, "storage"},
	{"media", SettingsData, "storage"},
	{"disk_cleanup", SettingsData, "storage"},
	{"trajectories", SettingsData, "storage"},
	{"backup", SettingsData, "backups"},
	{"migrate", SettingsData, "migration"},

	// System
	{"server", SettingsSystem, "server"},
	{"webapp", SettingsSystem, "server"},
	{"launch", SettingsSystem, "server"},
	{"lifecycle", SettingsSystem, "server"},
	{"power", SettingsSystem, "server"},
	{"packages", SettingsSystem, "packages"},
	{"updates", SettingsSystem, "updates"},
	{"uninstall", SettingsSystem, "updates"},
	{"doctor", SettingsSystem, "diagnostics"},
	{"debug", SettingsSystem, "diagnostics"},
	{"diagnostics", SettingsSystem, "diagnostics"},
	{"status", SettingsSystem, "diagnostics"},
	{"monitoring", SettingsSystem, "telemetry"},
	{"langfuse", SettingsSystem, "telemetry"},
	{"logging", SettingsSystem, "telemetry"},
}

// ResolveConfigTarget maps any ConfigService section key, area key, or setting key to its single owning
// Settings category and leaf according to TUI_SPEC.md Section 5.
func ResolveConfigTarget(key string) (SettingsCategory, string, bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return "", "", false
	}
	// Handle auxiliary.*meeting_summary dynamically.
	if strings.HasPrefix(k, "auxiliary.") && strings.Contains(k, "meeting_summary") {
		return SettingsIntegrations, "meetings", true
	}
	for _, rule := range configPrefixRules {
		if k == rule.prefix || strings.HasPrefix(k, rule.prefix+".") || strings.HasPrefix(k, rule.prefix+"_") {
			// Guard prefix_ matches only for known underscore prefixes (e.g. auxiliary.kanban_*, packages_*).
			if strings.HasPrefix(k, rule.prefix+"_") &&
				rule.prefix != "auxiliary.kanban" &&
				rule.prefix != "packages" &&
				rule.prefix != "security" {
				continue
			}
			return rule.category, rule.leaf, true
		}
	}
	return "", "", false
}
