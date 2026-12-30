package nav

import "strings"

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
	ID       string
	Title    string
	Group    string
	Keywords []string
	Route    Route
}

// PaletteEntries lists clean, plain-English Command Palette groups (ZERO fake "A & B" merged labels)
// with Keywords so searching any underlying feature (e.g. "browser", "egress", "cron", "llama") jumps straight there.
var PaletteEntries = []Entry{
	// Work & Automation
	{ID: "go-tasks", Title: "Tasks", Group: "Work", Keywords: []string{"kanban", "board"}, Route: Route{View: ViewTasks, Section: "kanban", Target: "kanban"}},
	{ID: "go-projects", Title: "Projects", Group: "Work", Keywords: []string{"repos", "workspace"}, Route: Route{View: ViewTasks, Section: "projects", Target: "projects"}},
	{ID: "go-worktrees", Title: "Worktrees", Group: "Work", Keywords: []string{"git", "branch", "worktree"}, Route: Route{View: ViewTasks, Section: "worktrees", Target: "worktrees"}},
	{ID: "go-goals", Title: "Goals", Group: "Work", Keywords: []string{"objectives", "plan"}, Route: Route{View: ViewTasks, Section: "goals", Target: "goals"}},
	{ID: "go-verify", Title: "Verify", Group: "Work", Keywords: []string{"checks", "tests", "lint"}, Route: Route{View: ViewTasks, Section: "verify", Target: "verify"}},
	{ID: "go-cron", Title: "Cron jobs", Group: "Work", Keywords: []string{"schedules", "cron", "timer", "automation"}, Route: Route{View: ViewSchedules, Section: "cron", Target: "cron"}},
	{ID: "go-loops", Title: "Loops", Group: "Work", Keywords: []string{"schedules", "automation", "repeat"}, Route: Route{View: ViewSchedules, Section: "loops", Target: "loops"}},
	{ID: "go-webhooks", Title: "Webhooks", Group: "Work", Keywords: []string{"schedules", "automation", "hooks", "http"}, Route: Route{View: ViewSchedules, Section: "webhooks", Target: "webhooks"}},
	{ID: "go-runs", Title: "Unattended runs", Group: "Work", Keywords: []string{"runner", "background", "jobs", "automation"}, Route: Route{View: ViewSchedules, Section: "runs", Target: "runs"}},
	{ID: "go-batches", Title: "Batches", Group: "Work", Keywords: []string{"batch", "bulk", "dataset", "automation"}, Route: Route{View: ViewSchedules, Section: "batch", Target: "batch"}},
	{ID: "go-rooms", Title: "Rooms", Group: "Work", Keywords: []string{"multiplayer", "team", "outbox"}, Route: Route{View: ViewRooms, Section: "rooms", Target: "rooms"}},
	{ID: "go-chatapps", Title: "Chat apps", Group: "Work", Keywords: []string{"telegram", "slack", "discord", "whatsapp", "gateway", "channels"}, Route: Route{View: ViewRooms, Section: "chatapps", Target: "chatapps"}},
	{ID: "go-pairing", Title: "Pairing", Group: "Work", Keywords: []string{"chatapps", "dm", "code", "approve"}, Route: Route{View: ViewRooms, Section: "pairing", Target: "pairing"}},
	{ID: "go-bots", Title: "Bots", Group: "Work", Keywords: []string{"chatapps", "personas", "accounts"}, Route: Route{View: ViewRooms, Section: "bots", Target: "bots"}},

	// Agent & Capabilities
	{ID: "go-models", Title: "Models", Group: "Agent", Keywords: []string{"providers", "openai", "anthropic", "gemini", "accounts", "routing"}, Route: Route{View: ViewModels, Section: "providers", Target: "providers"}},
	{ID: "go-local", Title: "Local inference", Group: "Agent", Keywords: []string{"llamacpp", "local models", "gguf", "ollama", "gpu", "vram", "ram"}, Route: Route{View: ViewModels, Section: "llamacpp", Target: "llamacpp"}},
	{ID: "go-tools", Title: "Tools", Group: "Agent", Keywords: []string{"permissions", "toolsets"}, Route: Route{View: ViewTools, Section: "tools", Target: "tools"}},
	{ID: "go-mcp", Title: "MCP servers", Group: "Agent", Keywords: []string{"connections", "oauth", "events"}, Route: Route{View: ViewTools, Section: "mcp", Target: "mcp"}},
	{ID: "go-lsp", Title: "Language servers", Group: "Agent", Keywords: []string{"lsp", "gopls", "typescript", "diagnostics"}, Route: Route{View: ViewTools, Section: "lsp", Target: "lsp"}},
	{ID: "go-sandbox", Title: "Sandbox", Group: "Agent", Keywords: []string{"docker", "container", "backend", "isolation"}, Route: Route{View: ViewTools, Section: "sandbox", Target: "sandbox"}},
	{ID: "go-skills", Title: "Skills", Group: "Agent", Keywords: []string{"capabilities", "instructions"}, Route: Route{View: ViewCapabilities, Section: "skills", Target: "skills"}},
	{ID: "go-curator", Title: "Skill curator", Group: "Agent", Keywords: []string{"skills", "curate", "learn"}, Route: Route{View: ViewCapabilities, Section: "curator", Target: "curator"}},
	{ID: "go-design", Title: "Design system", Group: "Agent", Keywords: []string{"design", "packs", "tokens"}, Route: Route{View: ViewCapabilities, Section: "design", Target: "design"}},
	{ID: "go-memory", Title: "Memory", Group: "Agent", Keywords: []string{"journey", "notes", "recall"}, Route: Route{View: ViewCapabilities, Section: "memory", Target: "memory"}},
	{ID: "go-hooks", Title: "Hooks", Group: "Agent", Keywords: []string{"lifecycle", "events", "scripts"}, Route: Route{View: ViewCapabilities, Section: "hooks", Target: "hooks"}},
	{ID: "go-extensions", Title: "Extensions", Group: "Agent", Keywords: []string{"widgets", "plugins", "pets", "hatch"}, Route: Route{View: ViewCapabilities, Section: "extensions", Target: "extensions"}},

	// Integrations
	{ID: "go-browser", Title: "Browser", Group: "Integrations", Keywords: []string{"integrations", "chrome", "playwright", "web"}, Route: Route{View: ViewIntegrations, Section: "browser", Target: "browser"}},
	{ID: "go-computer", Title: "Computer use", Group: "Integrations", Keywords: []string{"integrations", "gui", "screen"}, Route: Route{View: ViewIntegrations, Section: "computer", Target: "computer"}},
	{ID: "go-desktop", Title: "Virtual desktop", Group: "Integrations", Keywords: []string{"integrations", "desktop", "vnc"}, Route: Route{View: ViewIntegrations, Section: "desktop", Target: "desktop"}},
	{ID: "go-web", Title: "Web search", Group: "Integrations", Keywords: []string{"integrations", "search", "extract", "tavily", "brave"}, Route: Route{View: ViewIntegrations, Section: "web", Target: "web"}},
	{ID: "go-media", Title: "Media generation", Group: "Integrations", Keywords: []string{"integrations", "images", "videos", "generate"}, Route: Route{View: ViewIntegrations, Section: "media", Target: "images"}},
	{ID: "go-meet", Title: "Google Meet", Group: "Integrations", Keywords: []string{"integrations", "meet", "calls"}, Route: Route{View: ViewIntegrations, Section: "meet", Target: "meet"}},
	{ID: "go-spotify", Title: "Spotify", Group: "Integrations", Keywords: []string{"integrations", "music", "playback"}, Route: Route{View: ViewIntegrations, Section: "spotify", Target: "spotify"}},
	{ID: "go-teams", Title: "Teams pipeline", Group: "Integrations", Keywords: []string{"integrations", "teams", "microsoft"}, Route: Route{View: ViewIntegrations, Section: "teams", Target: "teams-pipeline"}},
	{ID: "go-peers", Title: "Peer agents", Group: "Integrations", Keywords: []string{"integrations", "peers", "mesh", "a2a"}, Route: Route{View: ViewIntegrations, Section: "peers", Target: "peers"}},
	{ID: "go-relay", Title: "Model relay", Group: "Integrations", Keywords: []string{"integrations", "relay", "nemorelay", "proxy"}, Route: Route{View: ViewIntegrations, Section: "relay", Target: "relay"}},

	// Control & Settings
	{ID: "go-settings", Title: "Settings", Group: "Control", Keywords: []string{"config", "yaml", "language", "theme"}, Route: Route{View: ViewSettings, Section: "config", Target: "settings"}},
	{ID: "go-setup", Title: "Setup", Group: "Control", Keywords: []string{"onboarding", "first-run", "checklist"}, Route: Route{View: ViewSettings, Section: "setup", Target: "setup"}},
	{ID: "go-server", Title: "Server", Group: "Control", Keywords: []string{"daemon", "device", "bridge", "remote", "host"}, Route: Route{View: ViewSettings, Section: "server", Target: "server"}},
	{ID: "go-profiles", Title: "Profiles", Group: "Control", Keywords: []string{"switch", "workspace", "environments"}, Route: Route{View: ViewSettings, Section: "profiles", Target: "profiles"}},
	{ID: "go-voice", Title: "Voice", Group: "Control", Keywords: []string{"speech", "tts", "stt", "wake", "microphone"}, Route: Route{View: ViewSettings, Section: "voice", Target: "voice"}},
	{ID: "go-backups", Title: "Backups", Group: "Control", Keywords: []string{"snapshot", "restore", "export", "import"}, Route: Route{View: ViewSettings, Section: "backup", Target: "backup"}},
	{ID: "go-migrate", Title: "Migrate", Group: "Control", Keywords: []string{"import", "transfer", "openclaw"}, Route: Route{View: ViewSettings, Section: "migrate", Target: "migrate"}},
	{ID: "go-security", Title: "Security", Group: "Control", Keywords: []string{"approvals", "allowlist", "permissions"}, Route: Route{View: ViewSecurity, Section: "approvals", Target: "approvals"}},
	{ID: "go-audit", Title: "Security audit", Group: "Control", Keywords: []string{"security", "findings", "guidance", "scan"}, Route: Route{View: ViewSecurity, Section: "security", Target: "security"}},
	{ID: "go-egress", Title: "Egress proxy", Group: "Control", Keywords: []string{"security", "firewall", "network", "keys"}, Route: Route{View: ViewSecurity, Section: "egress", Target: "egress"}},
	{ID: "go-vault", Title: "Vault", Group: "Control", Keywords: []string{"secrets", "keys", "credentials", "tokens"}, Route: Route{View: ViewSecurity, Section: "vault", Target: "vault"}},
	{ID: "go-secrets", Title: "Secret sources", Group: "Control", Keywords: []string{"secrets", "1password", "keychain", "env"}, Route: Route{View: ViewSecurity, Section: "secrets", Target: "secrets"}},

	// Diagnostics
	{ID: "go-logs", Title: "Live logs", Group: "Diagnostics", Keywords: []string{"tail", "errors", "warnings"}, Route: Route{View: ViewConsole, Section: "logs", Target: "logs"}},
	{ID: "go-processes", Title: "Processes", Group: "Diagnostics", Keywords: []string{"pty", "shell", "terminal"}, Route: Route{View: ViewConsole, Section: "processes", Target: "processes"}},
	{ID: "go-services", Title: "Background services", Group: "Diagnostics", Keywords: []string{"daemons", "runner", "units"}, Route: Route{View: ViewConsole, Section: "services", Target: "services"}},
	{ID: "go-status", Title: "System status", Group: "Diagnostics", Keywords: []string{"system", "health", "overview"}, Route: Route{View: ViewConsole, Section: "status", Target: "system"}},
	{ID: "go-monitoring", Title: "Monitoring", Group: "Diagnostics", Keywords: []string{"langfuse", "telemetry", "traces"}, Route: Route{View: ViewConsole, Section: "monitoring", Target: "monitoring"}},
	{ID: "go-insights", Title: "Insights", Group: "Diagnostics", Keywords: []string{"usage", "tokens", "cost", "size", "analytics"}, Route: Route{View: ViewConsole, Section: "insights", Target: "insights"}},
	{ID: "go-storage", Title: "Storage", Group: "Diagnostics", Keywords: []string{"disk", "autoprune", "database"}, Route: Route{View: ViewConsole, Section: "storage", Target: "storage"}},
	{ID: "go-rollback", Title: "Checkpoints", Group: "Diagnostics", Keywords: []string{"rollback", "restore", "undo"}, Route: Route{View: ViewConsole, Section: "rollback", Target: "rollback"}},
	{ID: "go-trajectories", Title: "Trajectories", Group: "Diagnostics", Keywords: []string{"compress", "training", "export"}, Route: Route{View: ViewConsole, Section: "trajectory", Target: "trajectory"}},
	{ID: "go-cleanup", Title: "Disk cleanup", Group: "Diagnostics", Keywords: []string{"cleanup", "prune", "cache", "space"}, Route: Route{View: ViewConsole, Section: "cleanup", Target: "disk-cleanup"}},
	{ID: "go-debug", Title: "Debug", Group: "Diagnostics", Keywords: []string{"bundle", "diagnostics", "report"}, Route: Route{View: ViewConsole, Section: "debug", Target: "debug"}},
	{ID: "go-doctor", Title: "Doctor", Group: "Diagnostics", Keywords: []string{"diagnostics", "checks", "repair"}, Route: Route{View: ViewSettings, Section: "doctor", Target: "doctor"}},
	{ID: "go-programs", Title: "Programs", Group: "Diagnostics", Keywords: []string{"packages", "binaries", "uv", "bun", "ffmpeg"}, Route: Route{View: ViewSettings, Section: "programs", Target: "programs"}},
	{ID: "go-updates", Title: "Updates", Group: "Diagnostics", Keywords: []string{"upgrade", "version", "release"}, Route: Route{View: ViewSettings, Section: "update", Target: "update"}},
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
		return "Tasks"
	case ViewSchedules:
		return "Automation"
	case ViewRooms:
		return "Rooms"
	case ViewTools:
		return "Tools"
	case ViewCapabilities:
		return "Capabilities"
	case ViewIntegrations:
		return "Integrations"
	case ViewSecurity:
		return "Security"
	case ViewConsole:
		return "Diagnostics"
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
	case "resume", "search", "queue", "agents":
		return route(ViewChat, t)

	// Unified Settings + System/Server/Device/Doctor/Programs/Profiles/Backups/Setup/Language/Voice
	case "settings":
		return route(ViewSettings, "config")
	case "setup":
		return route(ViewSettings, "setup")
	case "server", "daemon":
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

	// Models & Local Inference
	case "model", "providers", "signin_proxy", "signin-proxy":
		return route(ViewModels, "providers")
	case "llamacpp":
		return route(ViewModels, "llamacpp")

	// Tasks, Projects, Goals & Verify
	case "kanban":
		return route(ViewTasks, "kanban")
	case "projects":
		return route(ViewTasks, "projects")
	case "goals":
		return route(ViewTasks, "goals")
	case "verify":
		return route(ViewTasks, "verify")

	// Schedules, Automation, Runs & Batches
	case "cron":
		return route(ViewSchedules, "cron")
	case "loops":
		return route(ViewSchedules, "loops")
	case "webhooks":
		return route(ViewSchedules, "webhooks")
	case "runs":
		return route(ViewSchedules, "runs")
	case "batch":
		return route(ViewSchedules, "batch")

	// Rooms, Chat Apps, Pairing & Bots
	case "rooms":
		return route(ViewRooms, "rooms")
	case "chatapps":
		return route(ViewRooms, "chatapps")
	case "pairing":
		return route(ViewRooms, "pairing")
	case "bots":
		return route(ViewRooms, "bots")

	// Tools, MCP, LSP & Execution Sandbox
	case "tools":
		return route(ViewTools, "tools")
	case "mcp", "mcp-events", "connections":
		return route(ViewTools, "mcp")
	case "lsp":
		return route(ViewTools, "lsp")
	case "sandbox":
		return route(ViewTools, "sandbox")

	// Skills, Curator, Design, Memory, Hooks, Extensions & Widgets (pets live ONLY here!)
	case "skills":
		return route(ViewCapabilities, "skills")
	case "curator":
		return route(ViewCapabilities, "curator")
	case "design":
		return route(ViewCapabilities, "design")
	case "memory", "journey":
		return route(ViewCapabilities, "memory")
	case "hooks":
		return route(ViewCapabilities, "hooks")
	case "extensions", "pets", "hatch":
		return route(ViewCapabilities, "extensions")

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
	case "security":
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
	case "insights", "size":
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
