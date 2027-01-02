package settings

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
)

// Leaf defines one canonical Settings destination inside the 6-category -> 37-leaf tree.
type Leaf struct {
	Category       nav.SettingsCategory
	ID             string
	Title          string   // Strictly one-word, domain-free, zero '&'
	Subtitle       string   // Concise plain-English subtitle
	Claims         []string // Exclusive ConfigService section/key prefixes owned by this leaf
	OpenViews      []string // Exclusive OPEN_VIEW targets routed here
	ManagedKeys    []string // Custom keys managed inline by this leaf's RPC UI (suppressed from generic rows)
	Tabs           []string // Optional intra-leaf tabs
	InlineWorkflow bool     // True for Providers, Voice, Vault, Diagnostics, Usage, Config
	Synthesized    bool     // True for dynamically discovered unknown areas or conditional System / Other
}

// Key returns the canonical "<category>.<leaf>" identifier.
func (l Leaf) Key() string {
	return string(l.Category) + "." + l.ID
}

// Registry enforces the single-owner rule across all Settings leaves:
// Register panics at init on duplicate leaf keys, duplicate ConfigService claims,
// duplicate OPEN_VIEW targets, or '&' compound titles.
type Registry struct {
	leaves      []Leaf
	byKey       map[string]Leaf
	claimOwner  map[string]string // normalized claim prefix -> "<category>.<leaf>"
	claimSorted []string          // sorted longest-first for deterministic nearest-claim prefix walks
	openViews   map[string]string // normalized OPEN_VIEW target -> "<category>.<leaf>"
}

// NewRegistry returns an empty Registry ready for leaf registration.
func NewRegistry() *Registry {
	return &Registry{
		byKey:      make(map[string]Leaf),
		claimOwner: make(map[string]string),
		openViews:  make(map[string]string),
	}
}

// Register adds leaf to r, panicking immediately on any duplicate claim, duplicate OPEN_VIEW,
// duplicate leaf ID, or '&' compound title.
func (r *Registry) Register(leaf Leaf) {
	if strings.Contains(leaf.Title, "&") {
		panic(fmt.Sprintf("settings.Registry: leaf title %q must not contain '&'", leaf.Title))
	}
	if leaf.Category == "" || strings.TrimSpace(leaf.ID) == "" {
		panic(fmt.Sprintf("settings.Registry: leaf %+v missing category or ID", leaf))
	}
	k := leaf.Key()
	if _, exists := r.byKey[k]; exists {
		panic(fmt.Sprintf("settings.Registry: duplicate leaf %q", k))
	}
	for _, rawClaim := range leaf.Claims {
		c := strings.ToLower(strings.TrimSpace(rawClaim))
		if c == "" {
			continue
		}
		if prev, exists := r.claimOwner[c]; exists {
			panic(fmt.Sprintf("settings.Registry: duplicate config claim %q (owned by %q, re-claimed by %q)", c, prev, k))
		}
		r.claimOwner[c] = k
		r.claimSorted = append(r.claimSorted, c)
	}
	for _, rawView := range leaf.OpenViews {
		v := strings.ToLower(strings.TrimSpace(rawView))
		if v == "" {
			continue
		}
		if prev, exists := r.openViews[v]; exists {
			panic(fmt.Sprintf("settings.Registry: duplicate OPEN_VIEW %q (owned by %q, re-claimed by %q)", v, prev, k))
		}
		r.openViews[v] = k
	}
	r.byKey[k] = leaf
	r.leaves = append(r.leaves, leaf)
	slices.SortFunc(r.claimSorted, func(a, b string) int {
		if len(a) != len(b) {
			return cmp.Compare(len(b), len(a))
		}
		return cmp.Compare(a, b)
	})
}

// Leaves returns all registered leaves in display order.
func (r *Registry) Leaves() []Leaf {
	return slices.Clone(r.leaves)
}

// LeavesIn returns all registered leaves belonging to cat in display order.
func (r *Registry) LeavesIn(cat nav.SettingsCategory) []Leaf {
	var out []Leaf
	for _, l := range r.leaves {
		if l.Category == cat {
			out = append(out, l)
		}
	}
	return out
}

// LeafByKey looks up a registered leaf by "<category>.<leaf>".
func (r *Registry) LeafByKey(key string) (Leaf, bool) {
	l, ok := r.byKey[key]
	return l, ok
}

// LeafFor looks up a registered leaf by category and leaf ID.
func (r *Registry) LeafFor(cat nav.SettingsCategory, leafID string) (Leaf, bool) {
	return r.LeafByKey(string(cat) + "." + strings.ToLower(strings.TrimSpace(leafID)))
}

// LookupClaim finds the owning "<category>.<leaf>" for an exact or longest-prefix ConfigService key.
func (r *Registry) LookupClaim(key string) (string, bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return "", false
	}
	if owner, ok := r.claimOwner[k]; ok {
		return owner, true
	}
	if strings.HasPrefix(k, "auxiliary.") && strings.Contains(k, "meeting_summary") {
		return string(nav.SettingsIntegrations) + ".meetings", true
	}
	for _, prefix := range r.claimSorted {
		if k == prefix || strings.HasPrefix(k, prefix+".") {
			return r.claimOwner[prefix], true
		}
		// Match explicit wildcard prefix families such as auxiliary.kanban_* and packages_*.
		if strings.HasSuffix(prefix, "_") && strings.HasPrefix(k, prefix) {
			return r.claimOwner[prefix], true
		}
	}
	return "", false
}

// WayOut resolves the single owning "<category>.<leaf>" for any ConfigService setting or section key,
// walking claimOwner[at] -> cmp.Or(sec.Into, sec.Parent) -> prefixes -> AreaOf -> Domain -> extensions.* -> synthesized -> system.other.
func (r *Registry) WayOut(key string, sections map[string]*configv1.Section, st *configv1.Setting) (nav.SettingsCategory, string) {
	k := strings.ToLower(strings.TrimSpace(key))

	// 1. Direct or nearest registered claim on the setting key itself (handles explicit overrides like setup, proxy, llamacpp, agent.model).
	if owner, ok := r.LookupClaim(k); ok {
		return splitOwnerKey(owner)
	}

	// 2. Walk section chain: start at setting's section (or key), walking cmp.Or(sec.Into, sec.Parent) while checking claimOwner at every step!
	startSec := k
	if st != nil {
		if s := strings.ToLower(strings.TrimSpace(st.GetSection())); s != "" {
			startSec = s
		}
	}
	visited := make(map[string]bool, 8)
	for at := startSec; at != "" && !visited[at]; {
		visited[at] = true
		if owner, ok := r.LookupClaim(at); ok {
			return splitOwnerKey(owner)
		}
		sec := sections[at]
		if sec == nil {
			// Try parent dotted prefix when section map doesn't list intermediate keys.
			if dot := strings.LastIndexByte(at, '.'); dot > 0 {
				at = at[:dot]
				continue
			}
			break
		}
		next := strings.ToLower(strings.TrimSpace(cmp.Or(sec.GetInto(), sec.GetParent())))
		if next == "" {
			if ao := strings.ToLower(strings.TrimSpace(sec.GetAreaOf())); ao != "" && ao != at {
				if owner, ok := r.LookupClaim(ao); ok {
					return splitOwnerKey(owner)
				}
			}
			break
		}
		at = next
	}

	// 3. Domain metadata fallback (Domain.Domain or Domain.Service).
	var dom *configv1.Domain
	if st != nil && st.GetDomain() != nil {
		dom = st.GetDomain()
	} else if sec := sections[startSec]; sec != nil {
		dom = sec.GetDomain()
	}
	if dom != nil {
		if dName := strings.ToLower(strings.TrimSpace(dom.GetDomain())); dName != "" {
			if owner, ok := r.openViews[dName]; ok {
				return splitOwnerKey(owner)
			}
			if owner, ok := r.LookupClaim(dName); ok {
				return splitOwnerKey(owner)
			}
		}
	}

	// 4. Unknown extensions.* auto-bind to Extensions / Plugins.
	if strings.HasPrefix(k, "extensions.") || strings.HasPrefix(startSec, "extensions.") || startSec == "extensions" {
		return nav.SettingsExtensions, "plugins"
	}

	// 5. Unknown top-level area -> synthesized leaf under Extensions (tools.*) or System.
	if sec := sections[startSec]; sec != nil {
		area := strings.ToLower(strings.TrimSpace(cmp.Or(sec.GetAreaOf(), sec.GetKey())))
		if area != "" && !strings.Contains(area, ".") {
			if strings.HasPrefix(startSec, "tools.") {
				return nav.SettingsExtensions, area
			}
			return nav.SettingsSystem, area
		}
	}

	// 6. Remaining orphans collect into conditional System / Other.
	return nav.SettingsSystem, "other"
}

// PartitionResult maps each leaf key ("<category>.<leaf>") to its exclusive non-internal settings,
// along with any synthesized leaves for unknown future areas or non-empty System / Other.
type PartitionResult struct {
	ByLeaf      map[string][]*configv1.Setting
	Synthesized []Leaf
}

// PartitionSettings assigns every editable ConfigService setting to its single exclusive owning leaf.
// Internal, CoveredBy, and EntryOf settings are excluded per config.proto.
func (r *Registry) PartitionSettings(sections []*configv1.Section, settings []*configv1.Setting) PartitionResult {
	secMap := make(map[string]*configv1.Section, len(sections))
	for _, s := range sections {
		if s != nil && s.GetKey() != "" {
			secMap[strings.ToLower(strings.TrimSpace(s.GetKey()))] = s
		}
	}
	res := PartitionResult{
		ByLeaf: make(map[string][]*configv1.Setting, len(r.leaves)),
	}
	synthSeen := make(map[string]bool)
	for _, st := range settings {
		if st == nil || st.GetInternal() || st.GetCoveredBy() != "" || st.GetEntryOf() != "" {
			continue
		}
		cat, leafID := r.WayOut(st.GetKey(), secMap, st)
		ownerKey := string(cat) + "." + leafID
		res.ByLeaf[ownerKey] = append(res.ByLeaf[ownerKey], st)
		if _, known := r.byKey[ownerKey]; !known && !synthSeen[ownerKey] {
			synthSeen[ownerKey] = true
			title := strings.ToUpper(leafID[:1]) + leafID[1:]
			sub := "Additional settings"
			if sec := secMap[leafID]; sec != nil {
				if t := strings.TrimSpace(sec.GetTitle()); t != "" && !strings.Contains(t, "&") {
					title = t
				}
				if d := strings.TrimSpace(sec.GetDescription()); d != "" {
					sub = d
				}
			}
			res.Synthesized = append(res.Synthesized, Leaf{
				Category:    cat,
				ID:          leafID,
				Title:       title,
				Subtitle:    sub,
				Synthesized: true,
			})
		}
	}
	return res
}

// Resolve maps an unknown target or setting key dynamically to its owning Settings Route.
func (r *Registry) Resolve(target string, sections []*configv1.Section, settings []*configv1.Setting) nav.Route {
	t := strings.ToLower(strings.TrimSpace(target))
	if owner, ok := r.openViews[t]; ok {
		cat, leaf := splitOwnerKey(owner)
		return nav.SettingsRoute(cat, leaf, t, "")
	}
	secMap := make(map[string]*configv1.Section, len(sections))
	for _, s := range sections {
		if s != nil && s.GetKey() != "" {
			secMap[strings.ToLower(strings.TrimSpace(s.GetKey()))] = s
		}
	}
	var matched *configv1.Setting
	for _, st := range settings {
		if st != nil && strings.EqualFold(st.GetKey(), t) {
			matched = st
			break
		}
	}
	cat, leaf := r.WayOut(t, secMap, matched)
	return nav.SettingsRoute(cat, leaf, t, "")
}

func splitOwnerKey(owner string) (nav.SettingsCategory, string) {
	cat, leaf, ok := strings.Cut(owner, ".")
	if !ok {
		return nav.SettingsSystem, "other"
	}
	return nav.SettingsCategory(cat), leaf
}

// DefaultRegistry is the canonical 6-category -> 37-leaf Icebath Settings registry (TUI_SPEC.md Section 5).
var DefaultRegistry = buildDefaultRegistry()

func buildDefaultRegistry() *Registry {
	r := NewRegistry()

	// General (4 leaves)
	r.Register(Leaf{
		Category:  nav.SettingsGeneral,
		ID:        "preferences",
		Title:     "Preferences",
		Subtitle:  "Appearance, language, keybindings, and network",
		Claims:    []string{"general", "language", "network", "settings"},
		OpenViews: []string{"settings", "language"},
	})
	r.Register(Leaf{
		Category: nav.SettingsGeneral,
		ID:       "defaults",
		Title:    "Defaults",
		Subtitle: "Agent behavior, prompts, quick commands, and orchestration",
		Claims: []string{
			"agent", "context", "prompt_cache", "references", "delegation",
			"projects", "tools.worktrees", "tools.verify", "kanban",
			"cron", "loops", "runner", "batch",
			"auxiliary.goal_judge", "auxiliary.monitor", "auxiliary.triage_specifier", "auxiliary.kanban_",
		},
		OpenViews:   []string{"size", "agent.quick_commands"},
		ManagedKeys: []string{"agent.quick_commands"},
	})
	r.Register(Leaf{
		Category:       nav.SettingsGeneral,
		ID:             "voice",
		Title:          "Voice",
		Subtitle:       "Hands-free duplex audio, speech recognition, synthesis, and wake word",
		Claims:         []string{"voice", "stt", "tts", "wake_word", "speech"},
		OpenViews:      []string{"voice", "speech", "speech.tts", "speech.stt", "speech.live", "speech.wake", "recognition", "wake"},
		InlineWorkflow: true,
	})
	r.Register(Leaf{
		Category:  nav.SettingsGeneral,
		ID:        "setup",
		Title:     "Setup",
		Subtitle:  "Guided first-run preset and readiness checklist",
		Claims:    []string{"setup"},
		OpenViews: []string{"setup"},
	})

	// Security (7 leaves)
	r.Register(Leaf{
		Category:    nav.SettingsSecurity,
		ID:          "profiles",
		Title:       "Profiles",
		Subtitle:    "Isolated workspaces, personas, and SOUL.md",
		Claims:      []string{"profiles", "agent.personalities"},
		OpenViews:   []string{"profiles", "personality", "agent.personalities"},
		ManagedKeys: []string{"agent.personalities"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsSecurity,
		ID:        "credentials",
		Title:     "Credentials",
		Subtitle:  "External secret managers and active sign-ins",
		Claims:    []string{"secrets", "credentials"},
		OpenViews: []string{"secrets"},
	})
	r.Register(Leaf{
		Category:       nav.SettingsSecurity,
		ID:             "vault",
		Title:          "Vault",
		Subtitle:       "Encrypted credentials and stored service logins",
		Claims:         []string{"vault"},
		OpenViews:      []string{"vault"},
		InlineWorkflow: true,
	})
	r.Register(Leaf{
		Category:  nav.SettingsSecurity,
		ID:        "approvals",
		Title:     "Approvals",
		Subtitle:  "Command allowlists, execution confirmations, and pause policy",
		Claims:    []string{"approvals", "pause", "auxiliary.approval"},
		OpenViews: []string{"approvals"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsSecurity,
		ID:        "sandbox",
		Title:     "Sandbox",
		Subtitle:  "Shell execution isolation backends and terminal limits",
		Claims:    []string{"terminal", "tools.terminal"},
		OpenViews: []string{"sandbox", "terminal"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsSecurity,
		ID:        "egress",
		Title:     "Egress",
		Subtitle:  "Outbound API key isolation proxy and network rules",
		Claims:    []string{"proxy", "egress"},
		OpenViews: []string{"egress"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsSecurity,
		ID:        "audit",
		Title:     "Audit",
		Subtitle:  "Security posture scans, vulnerability checks, and code guardrails",
		Claims:    []string{"security", "security_host", "security_guidance", "osv"},
		OpenViews: []string{"security", "guard", "security-guidance"},
		Tabs:      []string{"Audit", "Guardrails"},
	})

	// Integrations (7 leaves)
	r.Register(Leaf{
		Category: nav.SettingsIntegrations,
		ID:       "providers",
		Title:    "Providers",
		Subtitle: "Model providers, local runtimes, coding bridges, and aliases",
		Claims: []string{
			"providers", "models", "transports", "tokenizers",
			"agent.provider", "agent.model", "agent.fallback_providers", "agent.moa", "agent.aliases",
			"llamacpp", "codex_app", "acp", "auxiliary",
		},
		OpenViews: []string{
			"providers", "models", "add", "add-provider", "templates", "routing",
			"llamacpp", "local", "catalog", "model-catalog", "codex", "codex-app", "acp", "agent.aliases",
		},
		ManagedKeys:    []string{"providers", "agent.aliases"},
		Tabs:           []string{"Providers", "Local", "Bridges", "Aliases"},
		InlineWorkflow: true,
	})
	r.Register(Leaf{
		Category:  nav.SettingsIntegrations,
		ID:        "channels",
		Title:     "Channels",
		Subtitle:  "Chat platforms, shared gateways, connectors, and DM pairing",
		Claims:    []string{"gateway", "bots", "rooms"},
		OpenViews: []string{"chatapps", "connector", "pairing"},
		Tabs:      []string{"Channels", "Pairing"},
	})
	r.Register(Leaf{
		Category: nav.SettingsIntegrations,
		ID:       "meetings",
		Title:    "Meetings",
		Subtitle: "Meeting provider settings, calendars, and summary pipelines",
		Claims:   []string{"meet", "teams_pipeline", "msgraph"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsIntegrations,
		ID:        "relays",
		Title:     "Relays",
		Subtitle:  "Local API relay, sign-in proxy, and inbound listeners",
		Claims:    []string{"relay", "signin_proxy", "api", "webhook_listener", "webhooks"},
		OpenViews: []string{"relay", "signin_proxy", "signin-proxy"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsIntegrations,
		ID:        "peers",
		Title:     "Peers",
		Subtitle:  "Linked Icebath servers and peer invitations",
		Claims:    []string{"peers"},
		OpenViews: []string{"peers"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsIntegrations,
		ID:        "search",
		Title:     "Search",
		Subtitle:  "Web search backends, page extraction, and domain blocklist",
		Claims:    []string{"web", "tools.web", "tools.x_search"},
		OpenViews: []string{"web"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsIntegrations,
		ID:        "media",
		Title:     "Media",
		Subtitle:  "Image generation, video generation, and audio playback",
		Claims:    []string{"image_gen", "video_gen", "tools.spotify"},
		OpenViews: []string{"images", "videos", "generate.images", "generate.videos", "spotify"},
		Tabs:      []string{"Images", "Videos", "Playback"},
	})

	// Extensions (8 leaves)
	r.Register(Leaf{
		Category:  nav.SettingsExtensions,
		ID:        "tools",
		Title:     "Tools",
		Subtitle:  "Built-in tool groups and per-surface tool access",
		Claims:    []string{"tools", "auxiliary.vision", "auxiliary.video"},
		OpenViews: []string{"tools", "tools.places"},
		Tabs:      []string{"Groups", "Access"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsExtensions,
		ID:        "mcp",
		Title:     "MCP",
		Subtitle:  "External MCP servers, OAuth connections, and event subscriptions",
		Claims:    []string{"tools.mcp", "auxiliary.mcp"},
		OpenViews: []string{"mcp", "mcp-events", "connections"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsExtensions,
		ID:        "lsp",
		Title:     "LSP",
		Subtitle:  "Language servers for diagnostics and code navigation",
		Claims:    []string{"tools.lsp"},
		OpenViews: []string{"lsp"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsExtensions,
		ID:        "browser",
		Title:     "Browser",
		Subtitle:  "Browser automation backends and desktop Chrome control",
		Claims:    []string{"browser", "auxiliary.camofox_vision"},
		OpenViews: []string{"browser"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsExtensions,
		ID:        "desktop",
		Title:     "Desktop",
		Subtitle:  "Virtual desktop environment and GUI computer use",
		Claims:    []string{"bot_desktop", "tools.computer_use"},
		OpenViews: []string{"computer"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsExtensions,
		ID:        "skills",
		Title:     "Skills",
		Subtitle:  "Reusable skills, curator maintenance, and design packs",
		Claims:    []string{"skills", "auxiliary.curator"},
		OpenViews: []string{"skills", "curator", "design"},
		Tabs:      []string{"Skills", "Curator", "Design"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsExtensions,
		ID:        "hooks",
		Title:     "Hooks",
		Subtitle:  "Lifecycle shell hooks, spill outputs, and hook relays",
		Claims:    []string{"hooks"},
		OpenViews: []string{"hooks", "nemorelay"},
		Tabs:      []string{"Hooks", "Relays"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsExtensions,
		ID:        "plugins",
		Title:     "Plugins",
		Subtitle:  "Extensions, community packs, and on-demand widgets",
		Claims:    []string{"extensions", "plugins", "widgets", "auxiliary.extensions"},
		OpenViews: []string{"extensions"},
	})

	// Data (5 leaves)
	r.Register(Leaf{
		Category:  nav.SettingsData,
		ID:        "memory",
		Title:     "Memory",
		Subtitle:  "Saved notes, memory timeline, and staged review",
		Claims:    []string{"memory", "auxiliary.background_review", "auxiliary.memory_query_rewrite"},
		OpenViews: []string{"memory", "journey"},
		Tabs:      []string{"Memory", "Timeline"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsData,
		ID:        "storage",
		Title:     "Storage",
		Subtitle:  "Session database, auto-prune, disk cleanup, and trajectories",
		Claims:    []string{"sessions", "media", "tools.checkpoints", "disk_cleanup", "trajectories", "auxiliary.trajectory_summary"},
		OpenViews: []string{"storage", "autoprune", "disk-cleanup", "trajectory"},
		Tabs:      []string{"Store", "Cleanup", "Trajectories"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsData,
		ID:        "backups",
		Title:     "Backups",
		Subtitle:  "Profile snapshots, integrity verification, and archive transfer",
		Claims:    []string{"backup"},
		OpenViews: []string{"backup", "snapshot"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsData,
		ID:        "migration",
		Title:     "Migration",
		Subtitle:  "Import sessions and settings from other coding tools",
		Claims:    []string{"migrate"},
		OpenViews: []string{"migrate"},
	})
	r.Register(Leaf{
		Category:       nav.SettingsData,
		ID:             "usage",
		Title:          "Usage",
		Subtitle:       "Token usage, cost breakdown, and session analytics",
		OpenViews:      []string{"insights", "usage"},
		InlineWorkflow: true,
	})

	// System (6 leaves)
	r.Register(Leaf{
		Category:  nav.SettingsSystem,
		ID:        "server",
		Title:     "Server",
		Subtitle:  "Remote host, web interface, background daemon, and device bridge",
		Claims:    []string{"server", "webapp", "launch", "lifecycle", "power"},
		OpenViews: []string{"server", "service", "daemon", "webapp"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsSystem,
		ID:        "packages",
		Title:     "Packages",
		Subtitle:  "Managed helper runtimes, downloads, and shell PATH",
		Claims:    []string{"packages", "packages_"},
		OpenViews: []string{"programs", "path"},
	})
	r.Register(Leaf{
		Category:  nav.SettingsSystem,
		ID:        "updates",
		Title:     "Updates",
		Subtitle:  "Release channel, server upgrades, and uninstall",
		Claims:    []string{"updates", "uninstall"},
		OpenViews: []string{"update", "uninstall"},
	})
	r.Register(Leaf{
		Category:       nav.SettingsSystem,
		ID:             "diagnostics",
		Title:          "Diagnostics",
		Subtitle:       "Health checks, system status, hardware, and debug bundles",
		Claims:         []string{"doctor", "debug", "diagnostics", "status"},
		OpenViews:      []string{"doctor", "system", "debug"},
		Tabs:           []string{"Doctor", "Status", "Debug"},
		InlineWorkflow: true,
	})
	r.Register(Leaf{
		Category:  nav.SettingsSystem,
		ID:        "telemetry",
		Title:     "Telemetry",
		Subtitle:  "OpenTelemetry exporters, Langfuse tracing, and log levels",
		Claims:    []string{"monitoring", "langfuse", "logging"},
		OpenViews: []string{"monitoring", "langfuse"},
	})
	r.Register(Leaf{
		Category:       nav.SettingsSystem,
		ID:             "config",
		Title:          "Config",
		Subtitle:       "Raw settings files, .env variables, and schema verification",
		OpenViews:      []string{"environment"},
		InlineWorkflow: true,
	})

	return r
}
