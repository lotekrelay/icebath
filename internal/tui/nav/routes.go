package nav

import (
	"cmp"
	"strings"
)

// ViewID identifies a canonical top-level TUI destination.
type ViewID string

const (
	ViewChat         ViewID = "chat"
	ViewSettings     ViewID = "settings"     // Unified Settings + System/Server/Device/Doctor/Programs/Profiles/Backups
	ViewModels       ViewID = "models"       // Cloud Providers, Accounts, Routing & Local Models (llama.cpp)
	ViewTasks        ViewID = "tasks"        // Kanban Boards, Projects, Worktrees, Goals, Verify
	ViewSchedules    ViewID = "schedules"    // Cron, Loops, Webhooks, Unattended Runs & Batches
	ViewRooms        ViewID = "rooms"        // Rooms, Chat Apps, Pairing, Bots & Outbox
	ViewTools        ViewID = "tools"        // Tools, MCP Servers & Events, LSP, Sandbox
	ViewCapabilities ViewID = "capabilities" // Skills, Curator, Design, Memory/Journey, Hooks, Extensions & Widgets
	ViewIntegrations ViewID = "integrations" // Browser, Computer Use, Desktop, Web, Images/Videos, Meet, Spotify, Teams, Peers, Relay, NeMo Relay
	ViewSecurity     ViewID = "security"     // Approvals, Security Audit/Guidance, Egress Key Proxy, Vault & Secrets
	ViewConsole      ViewID = "console"      // Live Masked Logs, Interactive Processes, Background Services, Monitoring/Langfuse, Storage, Insights, Checkpoints, Trajectories, Updates, Disk Cleanup, Debug
)

// WorkspaceID identifies one of the 7 user-facing top-level workspaces in the persistent HeaderBar.
type WorkspaceID string

const (
	WorkspaceChat     WorkspaceID = "chat"
	WorkspaceWork     WorkspaceID = "work"
	WorkspaceModels   WorkspaceID = "models"
	WorkspaceTools    WorkspaceID = "tools"
	WorkspaceAutomate WorkspaceID = "automate"
	WorkspaceConnect  WorkspaceID = "connect"
	WorkspaceSystem   WorkspaceID = "system"
)

// WorkspaceSpec defines a top-level workspace shown in the HeaderBar and Command Palette.
type WorkspaceSpec struct {
	ID           WorkspaceID
	Label        string
	Description  string
	Shortcut     string
	KeyBinding   string
	DefaultRoute Route
}

// Workspaces lists the 7 canonical user-facing workspaces in persistent display order.
var Workspaces = []WorkspaceSpec{
	{
		ID:           WorkspaceChat,
		Label:        "Chat",
		Description:  "Conversations, sessions, and quick controls",
		Shortcut:     "Alt+1",
		KeyBinding:   "alt+1",
		DefaultRoute: Route{View: ViewChat},
	},
	{
		ID:           WorkspaceWork,
		Label:        "Work",
		Description:  "Boards, swarms, projects, goals, and worktrees",
		Shortcut:     "Alt+2",
		KeyBinding:   "alt+2",
		DefaultRoute: Route{View: ViewTasks, Section: "kanban", Target: "kanban"},
	},
	{
		ID:           WorkspaceModels,
		Label:        "Models",
		Description:  "Providers, routing, local inference, media, and API relay",
		Shortcut:     "Alt+3",
		KeyBinding:   "alt+3",
		DefaultRoute: Route{View: ViewModels, Section: "providers", Target: "providers"},
	},
	{
		ID:           WorkspaceTools,
		Label:        "Tools",
		Description:  "Extensions, skills, MCP servers, browser, LSP, hooks, and memory",
		Shortcut:     "Alt+4",
		KeyBinding:   "alt+4",
		DefaultRoute: Route{View: ViewTools, Section: "tools", Target: "tools"},
	},
	{
		ID:           WorkspaceAutomate,
		Label:        "Automate",
		Description:  "Schedules, inbound webhooks, and background runs",
		Shortcut:     "Alt+5",
		KeyBinding:   "alt+5",
		DefaultRoute: Route{View: ViewSchedules, Section: "cron", Target: "cron"},
	},
	{
		ID:           WorkspaceConnect,
		Label:        "Connect",
		Description:  "Web interface, chat apps, rooms, meetings, and peer servers",
		Shortcut:     "Alt+6",
		KeyBinding:   "alt+6",
		DefaultRoute: Route{View: ViewSettings, Section: "webapp", Target: "webapp"},
	},
	{
		ID:           WorkspaceSystem,
		Label:        "System",
		Description:  "Security, health, logs, storage, file undo, and preferences",
		Shortcut:     "Alt+7",
		KeyBinding:   "alt+7",
		DefaultRoute: Route{View: ViewSettings, Section: "config", Target: "settings"},
	},
}

// WorkspaceByID returns the WorkspaceSpec matching id, falling back to Chat.
func WorkspaceByID(id WorkspaceID) WorkspaceSpec {
	for _, ws := range Workspaces {
		if ws.ID == id {
			return ws
		}
	}
	return Workspaces[0]
}

// WorkspaceFor maps any Route (including legacy ViewIDs and sections) to its parent WorkspaceID.
func WorkspaceFor(r Route) WorkspaceID {
	switch r.View {
	case ViewChat, "":
		return WorkspaceChat
	case ViewTasks:
		return WorkspaceWork
	case ViewModels:
		return WorkspaceModels
	case ViewTools:
		if r.Section == "sandbox" {
			return WorkspaceSystem
		}
		return WorkspaceTools
	case ViewCapabilities:
		return WorkspaceTools
	case ViewSchedules:
		return WorkspaceAutomate
	case ViewRooms:
		return WorkspaceConnect
	case ViewIntegrations:
		switch r.Section {
		case "media", "relay":
			return WorkspaceModels
		case "peers", "meet", "teams":
			return WorkspaceConnect
		default:
			return WorkspaceTools
		}
	case ViewSettings:
		if r.Section == "server" || r.Section == "webapp" {
			return WorkspaceConnect
		}
		return WorkspaceSystem
	case ViewSecurity, ViewConsole:
		return WorkspaceSystem
	default:
		return WorkspaceSystem
	}
}

// Route is a concrete navigation destination resolved from user intent or a server UiAction.
type Route struct {
	View      ViewID
	Section   string // optional sub-section / area / tab inside the view
	Target    string // exact server OPEN_VIEW target or setting key
	Argument  string // raw UiAction.argument
	Extension string // extension name for OPEN_WIDGET
	IsWidget  bool
	NavSeq    uint64 // monotonic navigation stamp so re-clicking e.g. local/@default re-selects its target section
}

// Entry describes one canonical navigable destination in the Command Palette and ViewRegistry.
type Entry struct {
	ID          string
	Title       string
	Description string
	Group       string
	Keywords    []string
	Route       Route
}

// PaletteEntries lists every canonical destination grouped under the 7 human Workspaces,
// with plain-English descriptions and search keywords so any feature is immediately reachable.
var PaletteEntries = []Entry{
	// Work
	{ID: "go-tasks", Title: "Boards (Kanban)", Description: "Manage tasks, columns, and dispatch", Group: "Work", Keywords: []string{"tasks", "kanban", "board", "triage", "subscriptions"}, Route: Route{View: ViewTasks, Section: "kanban", Target: "kanban"}},
	{ID: "go-swarms", Title: "Swarms & workers", Description: "Run parallel agents on one goal", Group: "Work", Keywords: []string{"swarm", "swarms", "workers", "dispatch", "blackboard", "parallel"}, Route: Route{View: ViewTasks, Section: "swarms", Target: "kanban"}},
	{ID: "go-projects", Title: "Projects", Description: "Manage repositories and workspaces", Group: "Work", Keywords: []string{"repos", "workspace", "folders"}, Route: Route{View: ViewTasks, Section: "projects", Target: "projects"}},
	{ID: "go-goals", Title: "Goals", Description: "Track multi-step objectives and gates", Group: "Work", Keywords: []string{"objectives", "plan", "subgoal", "gates", "judge", "contract"}, Route: Route{View: ViewTasks, Section: "goals", Target: "goals"}},
	{ID: "go-worktrees", Title: "Worktrees", Description: "Manage isolated git branches", Group: "Work", Keywords: []string{"git", "branch", "worktree"}, Route: Route{View: ViewTasks, Section: "worktrees", Target: "worktrees"}},
	{ID: "go-verify", Title: "Verify", Description: "Run build, test, and readiness checks", Group: "Work", Keywords: []string{"checks", "tests", "lint", "build", "recipe"}, Route: Route{View: ViewTasks, Section: "verify", Target: "verify"}},

	// Models
	{ID: "go-models", Title: "Model providers", Description: "Connect OpenAI, Anthropic, Gemini, and more", Group: "Models", Keywords: []string{"models", "providers", "openai", "anthropic", "gemini", "accounts", "api key"}, Route: Route{View: ViewModels, Section: "providers", Target: "providers"}},
	{ID: "go-routing", Title: "Model routing", Description: "Default model, fallback order, and aliases", Group: "Models", Keywords: []string{"routing", "default", "fallback", "primary", "aliases"}, Route: Route{View: ViewModels, Section: "routing", Target: "routing"}},
	{ID: "go-signin-proxy", Title: "Sign-in proxy", Description: "Share subscription auth with other apps", Group: "Models", Keywords: []string{"signin-proxy", "signin_proxy", "proxy", "oauth", "models"}, Route: Route{View: ViewModels, Section: "providers", Target: "signin_proxy"}},
	{ID: "go-local", Title: "Local models", Description: "Run local GGUF models on this machine", Group: "Models", Keywords: []string{"llamacpp", "local inference", "local models", "gguf", "ollama", "gpu", "vram", "ram"}, Route: Route{View: ViewModels, Section: "llamacpp", Target: "llamacpp"}},
	{ID: "go-catalog", Title: "Local model catalog", Description: "Download hardware-matched models", Group: "Models", Keywords: []string{"gguf", "huggingface", "download", "catalog"}, Route: Route{View: ViewModels, Section: "catalog", Target: "catalog"}},
	{ID: "go-codex", Title: "Codex app", Description: "Connect OpenAI Codex coding agent", Group: "Models", Keywords: []string{"codex", "openai", "plugins", "sandbox"}, Route: Route{View: ViewModels, Section: "codex", Target: "codex"}},
	{ID: "go-acp", Title: "Coding agents (ACP)", Description: "External local coding agents", Group: "Models", Keywords: []string{"acp", "coding agents", "claude", "agent client protocol"}, Route: Route{View: ViewModels, Section: "acp", Target: "acp"}},
	{ID: "go-media", Title: "Media generation", Description: "Generate images and videos", Group: "Models", Keywords: []string{"integrations", "images", "videos", "generate"}, Route: Route{View: ViewIntegrations, Section: "media", Target: "images"}},
	{ID: "go-relay", Title: "API relay", Description: "Expose your models as a local API", Group: "Models", Keywords: []string{"model relay", "integrations", "relay", "proxy", "openai api"}, Route: Route{View: ViewIntegrations, Section: "relay", Target: "relay"}},
	{ID: "go-nemo", Title: "NeMo Relay", Description: "NVIDIA NeMo proxy runtime and plugins", Group: "Models", Keywords: []string{"nemo", "relay", "nvidia", "nemorelay", "integrations"}, Route: Route{View: ViewIntegrations, Section: "relay", Target: "nemorelay"}},

	// Tools
	{ID: "go-extensions", Title: "Extensions", Description: "Install plugins, packs, and widgets", Group: "Tools", Keywords: []string{"widgets", "plugins", "packs", "catalog"}, Route: Route{View: ViewCapabilities, Section: "extensions", Target: "extensions"}},
	{ID: "go-skills", Title: "Skills", Description: "Manage reusable agent instructions", Group: "Tools", Keywords: []string{"capabilities", "instructions", "hub", "bundles"}, Route: Route{View: ViewCapabilities, Section: "skills", Target: "skills"}},
	{ID: "go-curator", Title: "Skill maintenance", Description: "Auto-consolidate and prune local skills", Group: "Tools", Keywords: []string{"skill curator", "skills", "curate", "learn", "maintenance"}, Route: Route{View: ViewCapabilities, Section: "curator", Target: "curator"}},
	{ID: "go-tools", Title: "Tool groups", Description: "Inspect and enable built-in tools", Group: "Tools", Keywords: []string{"tools", "permissions", "toolsets"}, Route: Route{View: ViewTools, Section: "tools", Target: "tools"}},
	{ID: "go-toolsets", Title: "Session tool access", Description: "Configure tool presets by session type", Group: "Tools", Keywords: []string{"toolsets", "places", "channels", "session types"}, Route: Route{View: ViewTools, Section: "places", Target: "tools"}},
	{ID: "go-mcp", Title: "MCP servers", Description: "Connect external tool servers and catalogs", Group: "Tools", Keywords: []string{"mcp", "connections", "oauth", "events", "catalog"}, Route: Route{View: ViewTools, Section: "mcp", Target: "mcp"}},
	{ID: "go-browser", Title: "Browser", Description: "Connect headless or real Chrome control", Group: "Tools", Keywords: []string{"integrations", "chrome", "playwright", "web"}, Route: Route{View: ViewIntegrations, Section: "browser", Target: "browser"}},
	{ID: "go-web", Title: "Web search", Description: "Configure search and page extraction", Group: "Tools", Keywords: []string{"integrations", "search", "extract", "tavily", "brave"}, Route: Route{View: ViewIntegrations, Section: "web", Target: "web"}},
	{ID: "go-desktop", Title: "Virtual desktop", Description: "Run a sandboxed GUI desktop for the agent", Group: "Tools", Keywords: []string{"integrations", "desktop", "vnc", "screen"}, Route: Route{View: ViewIntegrations, Section: "desktop", Target: "desktop"}},
	{ID: "go-computer", Title: "Computer use", Description: "Drive desktop UI and permissions", Group: "Tools", Keywords: []string{"integrations", "gui", "screen", "desktop"}, Route: Route{View: ViewIntegrations, Section: "computer", Target: "computer"}},
	{ID: "go-lsp", Title: "Language servers (LSP)", Description: "Code intelligence and diagnostics", Group: "Tools", Keywords: []string{"lsp", "gopls", "typescript", "diagnostics"}, Route: Route{View: ViewTools, Section: "lsp", Target: "lsp"}},
	{ID: "go-hooks", Title: "Hooks", Description: "Shell lifecycle hooks and outbound webhooks", Group: "Tools", Keywords: []string{"lifecycle", "events", "scripts", "shell", "outbound webhook", "webhooks"}, Route: Route{View: ViewCapabilities, Section: "hooks", Target: "hooks"}},
	{ID: "go-memory", Title: "Memory", Description: "Saved notes, learned timeline, and stores", Group: "Tools", Keywords: []string{"journey", "notes", "recall"}, Route: Route{View: ViewCapabilities, Section: "memory", Target: "memory"}},
	{ID: "go-journey", Title: "Memory timeline", Description: "Browse learned notes and skills", Group: "Tools", Keywords: []string{"memory journey", "timeline", "learned", "notes"}, Route: Route{View: ViewCapabilities, Section: "journey", Target: "journey"}},
	{ID: "go-design", Title: "Design system", Description: "UI lint packs and design tokens", Group: "Tools", Keywords: []string{"design", "packs", "tokens", "lint"}, Route: Route{View: ViewCapabilities, Section: "design", Target: "design"}},
	{ID: "go-spotify", Title: "Spotify", Description: "Control music playback and devices", Group: "Tools", Keywords: []string{"integrations", "music", "playback"}, Route: Route{View: ViewIntegrations, Section: "spotify", Target: "spotify"}},

	// Automate
	{ID: "go-cron", Title: "Schedules (Cron)", Description: "Run recurring prompts and scripts", Group: "Automate", Keywords: []string{"schedules", "cron", "timer", "automation"}, Route: Route{View: ViewSchedules, Section: "cron", Target: "cron"}},
	{ID: "go-loops", Title: "Loops & heartbeats", Description: "Session-bound repeating check-ins", Group: "Automate", Keywords: []string{"schedules", "automation", "repeat", "heartbeat", "loops"}, Route: Route{View: ViewSchedules, Section: "loops", Target: "loops"}},
	{ID: "go-webhooks", Title: "Inbound webhooks", Description: "Trigger agent work over HTTP", Group: "Automate", Keywords: []string{"schedules", "automation", "webhook", "http", "incoming", "endpoint"}, Route: Route{View: ViewSchedules, Section: "webhooks", Target: "webhooks"}},
	{ID: "go-inbox", Title: "Automation inbox", Description: "Unread outputs from scheduled jobs", Group: "Automate", Keywords: []string{"inbox", "results", "cron", "automation"}, Route: Route{View: ViewSchedules, Section: "inbox", Target: "inbox"}},
	{ID: "go-runs", Title: "Unattended runs", Description: "Monitor live and past background runs", Group: "Automate", Keywords: []string{"runner", "background", "jobs", "automation"}, Route: Route{View: ViewSchedules, Section: "runs", Target: "runs"}},
	{ID: "go-deliveries", Title: "Deliveries", Description: "Track and resend automation outputs", Group: "Automate", Keywords: []string{"delivery", "resend", "targets", "automation"}, Route: Route{View: ViewSchedules, Section: "deliveries", Target: "deliveries"}},
	{ID: "go-batches", Title: "Batches", Description: "Run prompts across bulk JSONL datasets", Group: "Automate", Keywords: []string{"batch", "bulk", "dataset", "automation", "evals"}, Route: Route{View: ViewSchedules, Section: "batch", Target: "batch"}},

	// Connect
	{ID: "go-web-interface", Title: "Web interface", Description: "Use Icebath from any browser", Group: "Connect", Keywords: []string{"webui", "web ui", "web client", "browser", "webapp"}, Route: Route{View: ViewSettings, Section: "webapp", Target: "webapp"}},
	{ID: "go-chatapps", Title: "Chat apps", Description: "Connect Slack, Telegram, Discord, Matrix", Group: "Connect", Keywords: []string{"telegram", "slack", "discord", "whatsapp", "matrix", "gateway", "channels", "shared bot", "relay connector"}, Route: Route{View: ViewRooms, Section: "chatapps", Target: "chatapps"}},
	{ID: "go-pairing", Title: "Access control (DM)", Description: "Approve or block chat app senders", Group: "Connect", Keywords: []string{"pairing", "chatapps", "dm", "code", "approve", "allowlist"}, Route: Route{View: ViewRooms, Section: "pairing", Target: "pairing"}},
	{ID: "go-rooms", Title: "Group rooms", Description: "Multi-agent shared conversation rooms", Group: "Connect", Keywords: []string{"rooms", "multiplayer", "team", "outbox"}, Route: Route{View: ViewRooms, Section: "rooms", Target: "rooms"}},
	{ID: "go-bots", Title: "Agent handles (Bots)", Description: "Manage profile handles for rooms", Group: "Connect", Keywords: []string{"bots", "chatapps", "personas", "accounts"}, Route: Route{View: ViewRooms, Section: "bots", Target: "bots"}},
	{ID: "go-meet", Title: "Google Meet", Description: "Join and speak in Meet calls", Group: "Connect", Keywords: []string{"integrations", "meet", "calls", "meetings"}, Route: Route{View: ViewIntegrations, Section: "meet", Target: "meet"}},
	{ID: "go-teams", Title: "Teams meetings", Description: "Microsoft Teams meeting pipeline", Group: "Connect", Keywords: []string{"teams pipeline", "integrations", "teams", "microsoft", "meetings"}, Route: Route{View: ViewIntegrations, Section: "teams", Target: "teams-pipeline"}},
	{ID: "go-server", Title: "Server & remote", Description: "Remote host, share link, and daemon", Group: "Connect", Keywords: []string{"daemon", "device", "bridge", "remote", "host", "service", "uninstall", "path", "public_url"}, Route: Route{View: ViewSettings, Section: "server", Target: "server"}},
	{ID: "go-peers", Title: "Peer machines", Description: "Link and delegate across Icebath servers", Group: "Connect", Keywords: []string{"peer agents", "integrations", "peers", "mesh", "a2a", "invite"}, Route: Route{View: ViewIntegrations, Section: "peers", Target: "peers"}},

	// System
	{ID: "go-security", Title: "Approvals", Description: "Control command allowlists and prompts", Group: "System", Keywords: []string{"security", "approvals", "allowlist", "permissions", "yolo"}, Route: Route{View: ViewSecurity, Section: "approvals", Target: "approvals"}},
	{ID: "go-sandbox", Title: "Execution sandbox", Description: "Isolate agent shell commands in Docker", Group: "System", Keywords: []string{"sandbox", "docker", "container", "backend", "isolation"}, Route: Route{View: ViewTools, Section: "sandbox", Target: "sandbox"}},
	{ID: "go-egress", Title: "Sandbox key isolation", Description: "Hide real API keys from sandboxes", Group: "System", Keywords: []string{"egress", "egress proxy", "security", "firewall", "network", "keys", "iron-proxy"}, Route: Route{View: ViewSecurity, Section: "egress", Target: "egress"}},
	{ID: "go-vault", Title: "Credentials & vault", Description: "Saved logins and password managers", Group: "System", Keywords: []string{"vault", "secrets", "keys", "credentials", "tokens", "1password", "bitwarden"}, Route: Route{View: ViewSecurity, Section: "vault", Target: "vault"}},
	{ID: "go-secrets", Title: "Secret sources", Description: "Inject API keys from password managers", Group: "System", Keywords: []string{"secrets", "1password", "bitwarden", "keychain", "env"}, Route: Route{View: ViewSecurity, Section: "secrets", Target: "secrets"}},
	{ID: "go-audit", Title: "Security audit", Description: "Run security checks and code scans", Group: "System", Keywords: []string{"security", "findings", "guidance", "scan", "guard"}, Route: Route{View: ViewSecurity, Section: "security", Target: "security"}},
	{ID: "go-guidance", Title: "Security guardrails", Description: "Configure automated code safety rules", Group: "System", Keywords: []string{"security guidance", "guardrails", "rules", "safety"}, Route: Route{View: ViewSecurity, Section: "guidance", Target: "security-guidance"}},
	{ID: "go-doctor", Title: "Health doctor", Description: "Run system diagnostics and repairs", Group: "System", Keywords: []string{"doctor", "diagnostics", "checks", "repair", "health", "hardware"}, Route: Route{View: ViewSettings, Section: "doctor", Target: "doctor"}},
	{ID: "go-status", Title: "System status", Description: "Server health, memory, and disk overview", Group: "System", Keywords: []string{"system", "health", "overview", "status"}, Route: Route{View: ViewConsole, Section: "status", Target: "system"}},
	{ID: "go-logs", Title: "Live logs", Description: "Stream and filter server logs", Group: "System", Keywords: []string{"tail", "errors", "warnings", "logs"}, Route: Route{View: ViewConsole, Section: "logs", Target: "logs"}},
	{ID: "go-processes", Title: "Processes", Description: "Inspect interactive shell processes", Group: "System", Keywords: []string{"pty", "shell", "terminal", "processes"}, Route: Route{View: ViewConsole, Section: "processes", Target: "processes"}},
	{ID: "go-services", Title: "Background services", Description: "Start, stop, and inspect runner units", Group: "System", Keywords: []string{"daemons", "runner", "units", "services"}, Route: Route{View: ViewConsole, Section: "services", Target: "services"}},
	{ID: "go-insights", Title: "Usage & insights", Description: "Token usage, cost, and model analytics", Group: "System", Keywords: []string{"insights", "usage", "tokens", "cost", "size", "analytics"}, Route: Route{View: ViewConsole, Section: "insights", Target: "insights"}},
	{ID: "go-rollback", Title: "File undo (Checkpoints)", Description: "Restore files changed by the agent", Group: "System", Keywords: []string{"checkpoints", "rollback", "restore", "undo", "files"}, Route: Route{View: ViewConsole, Section: "rollback", Target: "rollback"}},
	{ID: "go-storage", Title: "Storage & database", Description: "Session DB size, maintenance, and prune", Group: "System", Keywords: []string{"storage", "disk", "autoprune", "database"}, Route: Route{View: ViewConsole, Section: "storage", Target: "storage"}},
	{ID: "go-cleanup", Title: "Disk cleanup", Description: "Track and clean temporary files", Group: "System", Keywords: []string{"cleanup", "prune", "cache", "space"}, Route: Route{View: ViewConsole, Section: "cleanup", Target: "disk-cleanup"}},
	{ID: "go-backups", Title: "Backups & snapshots", Description: "Create, verify, and restore archives", Group: "System", Keywords: []string{"backup", "snapshot", "restore", "export", "import"}, Route: Route{View: ViewSettings, Section: "backup", Target: "backup"}},
	{ID: "go-debug", Title: "Debug bundle", Description: "Collect diagnostics and profiles", Group: "System", Keywords: []string{"bundle", "diagnostics", "report", "cpu", "heap"}, Route: Route{View: ViewConsole, Section: "debug", Target: "debug"}},
	{ID: "go-monitoring", Title: "Monitoring (OTel)", Description: "OpenTelemetry exporters and metrics", Group: "System", Keywords: []string{"langfuse", "telemetry", "traces", "metrics", "monitoring"}, Route: Route{View: ViewConsole, Section: "monitoring", Target: "monitoring"}},
	{ID: "go-trajectories", Title: "Training datasets", Description: "Compress and upload session trajectories", Group: "System", Keywords: []string{"trajectories", "compress", "training", "export", "datasets"}, Route: Route{View: ViewConsole, Section: "trajectory", Target: "trajectory"}},
	{ID: "go-settings", Title: "Settings", Description: "Preferences, theme, timezone, language, and YAML", Group: "System", Keywords: []string{"settings", "config", "yaml", "language", "theme", "preferences"}, Route: Route{View: ViewSettings, Section: "config", Target: "settings"}},
	{ID: "go-profiles", Title: "Profiles & personas", Description: "Switch workspaces and edit SOUL.md", Group: "System", Keywords: []string{"profiles", "switch", "workspace", "environments", "persona", "soul"}, Route: Route{View: ViewSettings, Section: "profiles", Target: "profiles"}},
	{ID: "go-voice", Title: "Voice & speech", Description: "Hands-free voice, TTS, STT, wake word", Group: "System", Keywords: []string{"voice", "speech", "tts", "stt", "wake", "microphone"}, Route: Route{View: ViewSettings, Section: "voice", Target: "voice"}},
	{ID: "go-environment", Title: "Environment (.env)", Description: "Manage .env variables and config files", Group: "System", Keywords: []string{"env", "variables", "keys", "config check"}, Route: Route{View: ViewSettings, Section: "environment"}},
	{ID: "go-setup", Title: "Setup checklist", Description: "Guided first-run configuration", Group: "System", Keywords: []string{"setup", "onboarding", "first-run", "checklist"}, Route: Route{View: ViewSettings, Section: "setup", Target: "setup"}},
	{ID: "go-languages", Title: "Languages", Description: "Interface and agent language settings", Group: "System", Keywords: []string{"translation", "locale", "i18n", "language"}, Route: Route{View: ViewSettings, Section: "language", Target: "language"}},
	{ID: "go-programs", Title: "Programs & runtimes", Description: "Install helper tools (uv, bun, ffmpeg)", Group: "System", Keywords: []string{"packages", "binaries", "uv", "bun", "ffmpeg", "programs"}, Route: Route{View: ViewSettings, Section: "programs", Target: "programs"}},
	{ID: "go-updates", Title: "Updates", Description: "Check version and restart servers", Group: "System", Keywords: []string{"upgrade", "version", "release", "updates"}, Route: Route{View: ViewSettings, Section: "update", Target: "update"}},
	{ID: "go-migrate", Title: "Migrate", Description: "Import from other coding agents", Group: "System", Keywords: []string{"import", "transfer", "openclaw", "migrate"}, Route: Route{View: ViewSettings, Section: "migrate", Target: "migrate"}},
	{ID: "go-pets", Title: "Pets & companions", Description: "Manage animated desktop companions", Group: "System", Keywords: []string{"pets", "hatch", "companion", "widgets"}, Route: Route{View: ViewCapabilities, Section: "pets", Target: "pets"}},
}

// Title returns the clean top-bar breadcrumb label for a Route (empty when in Chat).
func (r Route) Title() string {
	switch r.View {
	case ViewChat, "":
		return ""
	case ViewSettings:
		return "Settings"
	case ViewModels:
		return "Models"
	case ViewTasks:
		return "Work"
	case ViewSchedules:
		return "Automate"
	case ViewRooms:
		return "Connect"
	case ViewTools:
		return "Tools"
	case ViewCapabilities:
		return "Tools"
	case ViewIntegrations:
		return WorkspaceByID(WorkspaceFor(r)).Label
	case ViewSecurity:
		return "Security"
	case ViewConsole:
		return "System"
	default:
		return string(r.View)
	}
}

// ResolveOpenView deterministically maps EVERY ONE of icebath-server's 76 UI_ACTION_KIND_OPEN_VIEW
// targets (FRONTEND_CONTRACT.md Section 2.6) to its exact View + Section. Zero dead ends.
func ResolveOpenView(target, argument string) Route {
	t := strings.ToLower(strings.TrimSpace(target))
	arg := strings.TrimSpace(argument)

	route := func(v ViewID, sec string) Route {
		return Route{View: v, Section: sec, Target: t, Argument: arg}
	}

	switch t {
	// Primary Chat & Session inline targets
	case "resume", "search", "queue", "agents", "pause", "context", "history":
		return route(ViewChat, t)
	case "reasoning":
		return route(ViewChat, "session-settings")
	case "personality", "agent.personalities":
		return route(ViewChat, "personalities")
	case "agent.aliases":
		return route(ViewChat, "aliases")
	case "agent.quick_commands":
		return route(ViewChat, "quick-commands")

	// Unified Settings + System/Server/Device/Doctor/Programs/Profiles/Backups/Setup/Language/Voice
	case "settings":
		return route(ViewSettings, "config")
	case "setup":
		return route(ViewSettings, "setup")
	case "environment":
		return route(ViewSettings, "environment")
	case "webapp":
		return route(ViewSettings, "webapp")
	case "server", "daemon", "uninstall", "service", "path":
		return route(ViewSettings, "server")
	case "system":
		return route(ViewConsole, "status")
	case "profiles":
		return route(ViewSettings, "profiles")
	case "doctor":
		return route(ViewSettings, "doctor")
	case "programs":
		return route(ViewSettings, "programs")
	case "update":
		return route(ViewSettings, "update")
	case "backup", "snapshot":
		return route(ViewSettings, "backup")
	case "migrate":
		return route(ViewSettings, "migrate")
	case "language":
		return route(ViewSettings, "language")
	case "voice":
		return route(ViewSettings, "voice")
	case "speech", "speech.tts", "speech.stt", "speech.live", "speech.wake", "recognition", "wake":
		return Route{View: ViewSettings, Section: "voice", Target: t, Argument: cmp.Or(arg, t)}

	// Models & Local Inference
	case "model", "models", "providers", "signin_proxy", "signin-proxy":
		return route(ViewModels, "providers")
	case "routing":
		return route(ViewModels, "routing")
	case "acp":
		return route(ViewModels, "acp")
	case "llamacpp":
		return route(ViewModels, "llamacpp")
	case "codex", "codex-app":
		return route(ViewModels, "codex")

	// Tasks, Projects, Worktrees, Goals & Verify
	case "kanban":
		return route(ViewTasks, "kanban")
	case "swarms":
		return route(ViewTasks, "swarms")
	case "project", "projects":
		return route(ViewTasks, "projects")
	case "worktree", "worktrees":
		return route(ViewTasks, "worktrees")
	case "goal", "goals":
		return route(ViewTasks, "goals")
	case "verify":
		return route(ViewTasks, "verify")

	// Schedules, Automation, Runs & Batches
	case "cron":
		return route(ViewSchedules, "cron")
	case "inbox":
		return route(ViewSchedules, "inbox")
	case "loop", "loops", "heartbeat":
		return route(ViewSchedules, "loops")
	case "webhooks":
		return route(ViewSchedules, "webhooks")
	case "runs":
		return route(ViewSchedules, "runs")
	case "deliveries":
		return route(ViewSchedules, "deliveries")
	case "batch":
		return route(ViewSchedules, "batch")

	// Rooms, Chat Apps, Pairing & Bots
	case "rooms":
		return route(ViewRooms, "rooms")
	case "chatapps", "connector":
		return route(ViewRooms, "chatapps")
	case "pairing":
		return route(ViewRooms, "pairing")
	case "bots":
		return route(ViewRooms, "bots")

	// Tools, MCP, LSP & Execution Sandbox
	case "tools":
		return route(ViewTools, "tools")
	case "tools.places":
		return route(ViewTools, "places")
	case "mcp", "mcp-events", "connections":
		return route(ViewTools, "mcp")
	case "lsp":
		return route(ViewTools, "lsp")
	case "sandbox", "terminal":
		return route(ViewTools, "sandbox")

	// Skills, Curator, Design, Memory, Hooks, Extensions & Widgets
	case "skills":
		return route(ViewCapabilities, "skills")
	case "curator":
		return route(ViewCapabilities, "curator")
	case "design":
		return route(ViewCapabilities, "design")
	case "memory":
		return route(ViewCapabilities, "memory")
	case "journey":
		return route(ViewCapabilities, "journey")
	case "hooks":
		return route(ViewCapabilities, "hooks")
	case "extensions":
		return route(ViewCapabilities, "extensions")
	case "pets":
		return route(ViewCapabilities, "pets")
	case "hatch":
		return route(ViewCapabilities, "hatch")

	// Integrations & External Services
	case "browser":
		return route(ViewIntegrations, "browser")
	case "computer":
		return route(ViewIntegrations, "computer")
	case "desktop":
		return route(ViewIntegrations, "desktop")
	case "web":
		return route(ViewIntegrations, "web")
	case "images", "videos":
		return route(ViewIntegrations, "media")
	case "generate.images", "generate.videos":
		return Route{View: ViewIntegrations, Section: "media", Target: strings.TrimPrefix(t, "generate."), Argument: arg}
	case "meet":
		return route(ViewIntegrations, "meet")
	case "spotify":
		return route(ViewIntegrations, "spotify")
	case "teams-pipeline":
		return route(ViewIntegrations, "teams")
	case "peers":
		return route(ViewIntegrations, "peers")
	case "relay", "nemorelay":
		return route(ViewIntegrations, "relay")

	// Security, Approvals, Egress, Vault & Secrets
	case "approvals":
		return route(ViewSecurity, "approvals")
	case "security", "guard":
		return route(ViewSecurity, "security")
	case "security-guidance":
		return route(ViewSecurity, "guidance")
	case "egress":
		return route(ViewSecurity, "egress")
	case "vault":
		return route(ViewSecurity, "vault")
	case "secrets":
		return route(ViewSecurity, "secrets")

	// Diagnostics, Live Logs, Processes, Services, Monitoring, Storage, Rollback, Trajectories, Debug
	case "logs":
		return route(ViewConsole, "logs")
	case "processes":
		return route(ViewConsole, "processes")
	case "services":
		return route(ViewConsole, "services")
	case "monitoring", "langfuse":
		return route(ViewConsole, "monitoring")
	case "insights", "size", "usage":
		return route(ViewConsole, "insights")
	case "storage", "autoprune":
		return route(ViewConsole, "storage")
	case "rollback":
		return route(ViewConsole, "rollback")
	case "trajectory":
		return route(ViewConsole, "trajectory")
	case "disk-cleanup":
		return route(ViewConsole, "cleanup")
	case "debug":
		return route(ViewConsole, "debug")

	default:
		return route(ViewSettings, "config")
	}
}
