package web

import (
	"bufio"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// owner says which page of which place has the controls for a service. Methods narrows it to those methods, for a service two pages share. The
// page IDs are those of the terminal client, so a link from one of its pages lands on the same page here.
type owner struct {
	place, page, service string
	methods              []string
}

// owners is the place map of the client. A service the server gains without an owner here fails TestCoverage. The place "shell" is what every
// page has: the connection, the windows and the requests that wait.
var owners = []owner{
	{"shell", "", "icebath.server.v1.ServerService", nil},
	{"shell", "", "icebath.webapp.v1.WebappService", nil},
	{"shell", "", "icebath.doctor.v1.DoctorClientService", nil},
	{"shell", "", "icebath.status.v1.StatusClientService", nil},
	{"shell", "", "icebath.terminal.v1.SudoService", nil},
	{"shell", "", "icebath.plugins.browser.v1.BrowserService", []string{"Codes", "Code"}},
	{"shell", "", "icebath.plugins.skills.v1.SkillsService", []string{"Secrets", "AnswerSecret"}},
	{"shell", "", "icebath.plugins.mcp.v1.McpService", []string{"Watch", "Respond", "Retry"}},
	{"shell", "", "icebath.plugins.agent.v1.AgentService", []string{"Watch", "Ongoing", "Changes", "Approve", "Deny", "Answer", "Dismiss", "WaitAccount", "SetAccount"}},
	{"chat", "chat", "icebath.plugins.agent.v1.AgentService", nil},
	{"chat", "chat", "icebath.sessions.v1.SessionService", nil},
	{"chat", "chat", "icebath.slash.v1.SlashService", nil},
	{"chat", "chat", "icebath.references.v1.ReferencesService", nil},
	{"chat", "chat", "icebath.plugins.lines.v1.LineService", nil},
	{"chat", "chat", "icebath.plugins.workspace.v1.WorkspaceService", nil},
	{"chat", "chat", "icebath.plugins.checkpoints.v1.CheckpointService", nil},
	{"chat", "chat", "icebath.speech.v1.SpeechService", nil},
	{"chat", "chat", "icebath.speech.v1.VoiceService", nil},
	{"chat", "chat", "icebath.tools.v1.ToolService", []string{"Saved", "ClientEnvRules"}},
	{"chat", "chat", "icebath.profile.v1.ProfileService", []string{"CollapsePaste"}},
	{"tasks", "goals", "icebath.plugins.agent.v1.AgentService", []string{"Goals"}},
	{"tasks", "board", "icebath.plugins.kanban.v1.KanbanService", nil},
	{"tasks", "projects", "icebath.plugins.projects.v1.ProjectService", nil},
	{"tasks", "projects", "icebath.plugins.verify.v1.VerifyService", nil},
	{"tasks", "worktrees", "icebath.plugins.worktrees.v1.WorktreeService", nil},
	{"automations", "runs", "icebath.runner.v1.RunnerService", nil},
	{"automations", "schedules", "icebath.plugins.cron.v1.CronService", nil},
	{"automations", "loops", "icebath.plugins.loops.v1.LoopsService", nil},
	{"automations", "webhooks", "icebath.plugins.webhooks.v1.WebhooksService", nil},
	{"automations", "batches", "icebath.plugins.batch.v1.BatchService", nil},
	{"automations", "batches", "icebath.trajectories.v1.TrajectoriesService", nil},
	{"messaging", "chat-apps", "icebath.setup.v1.ChatAppsService", nil},
	{"messaging", "chat-apps", "icebath.gateway.v1.GatewayService", nil},
	{"messaging", "chat-apps", "icebath.plugins.messaging.v1.MessagingService", nil},
	{"messaging", "rooms", "icebath.plugins.rooms.v1.RoomsService", nil},
	{"messaging", "people", "icebath.gateway.access.v1.AccessService", nil},
	{"messaging", "people", "icebath.plugins.connector.v1.ConnectorService", nil},
	{"messaging", "bots", "icebath.plugins.bots.v1.BotsService", nil},
	{"messaging", "peers", "icebath.peers.v1.PeersService", nil},
	{"toolbox", "tools", "icebath.tools.v1.ToolService", nil},
	{"toolbox", "mcp", "icebath.plugins.mcp.v1.McpService", nil},
	{"toolbox", "skills", "icebath.plugins.skills.v1.SkillsService", nil},
	{"toolbox", "skills", "icebath.plugins.curator.v1.CuratorService", nil},
	{"toolbox", "skills", "icebath.plugins.design.v1.DesignService", nil},
	{"toolbox", "memory", "icebath.memory.v1.MemoryService", nil},
	{"toolbox", "hooks", "icebath.plugins.hooks.v1.HooksService", nil},
	{"toolbox", "hooks", "icebath.plugins.nemorelay.v1.NemoRelayService", nil},
	{"toolbox", "extensions", "icebath.extensions.v1.ExtensionService", nil},
	{"toolbox", "extensions", "icebath.extensions.v1.WidgetService", nil},
	{"toolbox", "extensions", "icebath.plugins.pet.v1.PetService", nil},
	{"toolbox", "lsp", "icebath.plugins.lsp.v1.LspService", nil},
	{"toolbox", "browser", "icebath.plugins.browser.v1.BrowserService", nil},
	{"toolbox", "browser", "icebath.vault.v1.VaultService", nil},
	{"toolbox", "desktop", "icebath.botdesktop.v1.DesktopService", nil},
	{"toolbox", "desktop", "icebath.plugins.computeruse.v1.ComputerUseService", nil},
	{"toolbox", "web", "icebath.plugins.web.v1.WebService", nil},
	{"toolbox", "images", "icebath.plugins.generate.v1.GenerateService", nil},
	{"toolbox", "meetings", "icebath.plugins.googlemeet.v1.MeetService", nil},
	{"toolbox", "meetings", "icebath.plugins.teamspipeline.v1.TeamsPipelineService", nil},
	{"toolbox", "spotify", "icebath.plugins.spotify.v1.SpotifyService", nil},
	{"models", "providers", "icebath.provider.v1.ProviderService", nil},
	{"models", "providers", "icebath.signin.v1.SignInService", nil},
	{"models", "providers", "icebath.plugins.codexappserver.v1.CodexAppService", nil},
	{"models", "local-models", "icebath.plugins.llamacpp.v1.LocalModelsService", nil},
	{"models", "relay", "icebath.plugins.relay.v1.RelayService", nil},
	{"models", "relay", "icebath.proxy.v1.SignInProxyService", nil},
	{"models", "usage", "icebath.sessions.v1.SessionService", []string{"Insights", "Analytics"}},
	{"safety", "approvals", "icebath.approvals.v1.ApprovalsService", nil},
	{"safety", "approvals", "icebath.pause.v1.PauseService", nil},
	{"safety", "sandbox", "icebath.terminal.v1.BackendService", nil},
	{"safety", "security", "icebath.security.v1.SecurityService", nil},
	{"safety", "security", "icebath.plugins.securityguidance.v1.SecurityGuidanceService", nil},
	{"safety", "egress", "icebath.plugins.egress.v1.EgressService", nil},
	{"safety", "secrets", "icebath.secrets.v1.SecretService", nil},
	{"system", "health", "icebath.doctor.v1.DoctorService", nil},
	{"system", "health", "icebath.status.v1.StatusService", nil},
	{"system", "health", "icebath.debug.v1.DebugService", nil},
	{"system", "health", "icebath.diagnostics.v1.DiagnosticsService", nil},
	{"system", "logs", "icebath.logs.v1.LogsService", nil},
	{"system", "logs", "icebath.monitoring.v1.MonitoringService", nil},
	{"system", "services", "icebath.runner.v1.RunnerService", []string{"Services", "WatchServices", "Control", "Wait", "Jobs", "WatchJobs", "FollowJob", "StopJob", "ResumeJob", "RemoveJob"}},
	{"system", "services", "icebath.terminal.v1.ProcessService", nil},
	{"system", "storage", "icebath.plugins.diskcleanup.v1.DiskCleanupService", nil},
	{"system", "storage", "icebath.sessions.v1.SessionService", []string{"Stats", "Maintain", "Prune", "RefreshPrompts", "RepairPrompts", "Conditions", "ParseFilter",
		"Save", "Restore", "Upload", "UploadPart", "Importers", "Importable", "Import"}},
	{"system", "storage", "icebath.prompt.v1.PromptService", nil},
	{"system", "connection", "icebath.server.v1.ServerService", []string{"Link", "Busy"}},
	{"system", "connection", "icebath.remote.v1.RemoteService", nil},
	{"system", "connection", "icebath.plugins.device.v1.DeviceService", nil},
	{"system", "connection", "icebath.install.v1.DaemonService", nil},
	{"system", "connection", "icebath.shellpath.v1.ShellPathService", nil},
	{"system", "connection", "icebath.machine.v1.MachineService", nil},
	{"system", "programs", "icebath.packages.v1.PackageService", nil},
	{"system", "updates", "icebath.update.v1.UpdateService", nil},
	{"system", "updates", "icebath.uninstall.v1.UninstallService", nil},
	{"system", "backups", "icebath.backup.v1.BackupService", nil},
	{"system", "backups", "icebath.migrate.v1.MigrateService", nil},
	{"settings", "general", "icebath.config.v1.ConfigService", nil},
	{"settings", "language", "icebath.languages.v1.LanguageService", nil},
	{"settings", "setup", "icebath.setup.v1.SetupService", nil},
	{"settings", "profiles", "icebath.profile.v1.ProfileService", nil},
	{"settings", "general", "icebath.plugins.agent.v1.AgentService", []string{"Aliases", "SaveAlias", "RemoveAlias", "QuickCommands", "SaveQuickCommand", "RemoveQuickCommand", "Personalities", "SavePersonality", "RemovePersonality"}},
	{"settings", "voice", "icebath.speech.v1.SpeechService", []string{"Services", "Choose", "Values", "Environment", "InstallEngine", "AddProgram", "ChangeProgram",
		"RemoveProgram", "Microphones", "Speakers", "SetWake", "WakeStatus", "Arm", "Disarm", "FeedWake"}},
}

// TestCoverage holds the client to every RPC the server has, one place at a time: -run TestCoverage/settings. A place whose folder exists
// fails for a method of its services that the client neither calls nor excludes with a reason. A place without one lists them.
func TestCoverage(t *testing.T) {
	methods := served(t)
	calls := scan(t, methods)
	excluded := readExclusions(t, methods)
	for _, by := range owners {
		for _, name := range by.methods {
			if !methods[by.service+"/"+name] {
				t.Errorf("owners gives %s/%s to %s, and the server does not have it.", by.service, name, by.place)
			}
		}
	}
	for _, by := range owners {
		if _, err := os.Stat(filepath.Join("app/js", by.place)); err == nil && by.page != "" && !registers(t, by.place, by.page) {
			t.Errorf("The place %s registers no page with the ID %s, which the terminal client opens.", by.place, by.page)
		}
	}
	gaps, totals, reached := map[string][]string{}, map[string]int{}, map[string]int{}
	for _, method := range slices.Sorted(maps.Keys(methods)) {
		by := ownerOf(method)
		if by == nil {
			t.Errorf("%s has no owner. Give its service a page in owners.", method)
			continue
		}
		place := by.place
		totals[place]++
		switch {
		case calls[method] != "":
			reached[place]++
			if excluded[method] != "" {
				t.Errorf("%s is excluded, and %s calls it. Remove its line from testdata/exclusions.txt.", method, calls[method])
			}
		case excluded[method] == "":
			gaps[place] = append(gaps[place], fmt.Sprintf("%-14s %s", by.page, strings.TrimPrefix(method, "icebath.")))
		}
	}
	for _, place := range slices.Sorted(maps.Keys(totals)) {
		t.Run(place, func(t *testing.T) {
			missing := gaps[place]
			t.Logf("%s calls %d of %d methods, %d are excluded and %d are missing.", place, reached[place], totals[place], totals[place]-reached[place]-len(missing), len(missing))
			if len(missing) == 0 {
				return
			}
			_, err := os.Stat(filepath.Join("app/js", place))
			if list := "\n  " + strings.Join(missing, "\n  "); err == nil {
				t.Errorf("The place %s lacks a control for:%s", place, list)
			} else {
				t.Logf("The place %s is not built. It needs a control for:%s", place, list)
			}
		})
	}
}

// registers reports whether a place has a page with the ID.
func registers(t *testing.T, place, page string) bool {
	files, err := filepath.Glob(filepath.Join("app/js", place, "*.js"))
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(files, func(name string) bool {
		text, err := os.ReadFile(name)
		return err == nil && strings.Contains(string(text), "id: '"+page+"'")
	})
}

// ownerOf returns the owner of a method: the one that names it, else the one of its whole service.
func ownerOf(method string) *owner {
	service, name, _ := strings.Cut(method, "/")
	var whole *owner
	for i := range owners {
		switch by := &owners[i]; {
		case by.service != service:
		case by.methods == nil:
			whole = by
		case slices.Contains(by.methods, name):
			return by
		}
	}
	return whole
}

// served returns every method of every service of the server.
func served(t *testing.T) map[string]bool {
	all := map[string]bool{}
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			if !strings.HasPrefix(string(service.FullName()), "icebath.") {
				continue
			}
			for j := range service.Methods().Len() {
				all[string(service.FullName())+"/"+string(service.Methods().Get(j).Name())] = true
			}
		}
		return true
	})
	if len(all) < 900 {
		t.Fatalf("The registry has %d methods, so the server's services are not all linked in.", len(all))
	}
	return all
}

func readExclusions(t *testing.T, methods map[string]bool) map[string]string {
	f, err := os.Open("testdata/exclusions.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	all := map[string]string{}
	for lines := bufio.NewScanner(f); lines.Scan(); {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		method, reason, _ := strings.Cut(line, " ")
		if !methods[method] {
			t.Errorf("testdata/exclusions.txt excludes %s, which the server does not have.", method)
		}
		if len(strings.Fields(reason)) < 4 {
			t.Errorf("testdata/exclusions.txt excludes %s without a reason.", method)
		}
		all[method] = reason
	}
	return all
}

var (
	imported = regexp.MustCompile(`import\s*\{([^}]*)\}\s*from\s*'(?:\.\./|\./)+gen/(\w+)\.js'`)
	called   = regexp.MustCompile(`\b([A-Z]\w*Service)\.([A-Z]\w*)\(`)
	generic  = regexp.MustCompile(`service\('([\w.]+)', \{`)
)

// scan returns where the client calls each method. A call is written as the generated function, ConfigService.List({...}), with the service
// imported by its own name from js/gen, so the scan needs no table and misses none.
func scan(t *testing.T, methods map[string]bool) map[string]string {
	full := map[string]string{} // The full name of a service, by its module and its short name.
	entries, err := os.ReadDir("app/js/gen")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if module, ok := strings.CutSuffix(entry.Name(), ".js"); ok {
			text, _ := os.ReadFile(filepath.Join("app/js/gen", entry.Name()))
			for _, found := range generic.FindAllSubmatch(text, -1) {
				full[module+" "+strings.TrimPrefix(path.Ext(string(found[1])), ".")] = string(found[1])
			}
		}
	}
	calls := map[string]string{}
	err = filepath.WalkDir("app/js", func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(file, ".js") || strings.HasPrefix(file, "app/js/gen/") {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		text := uncommented(string(data))
		services := map[string]string{}
		for _, found := range imported.FindAllStringSubmatch(text, -1) {
			for name := range strings.SplitSeq(found[1], ",") {
				name = strings.TrimSpace(name)
				if strings.Contains(name, "Service as ") {
					t.Errorf("%s gives a service another name (%s), so its calls cannot be found.", file, name)
				}
				if of := full[found[2]+" "+name]; of != "" {
					services[name] = of
				}
			}
		}
		for _, found := range called.FindAllStringSubmatch(text, -1) {
			method := services[found[1]] + "/" + found[2]
			if services[found[1]] == "" || !methods[method] {
				t.Errorf("%s calls %s.%s, which js/gen does not have under that name.", file, found[1], found[2])
				continue
			}
			calls[method] = file
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return calls
}

// uncommented returns JavaScript without its comments. Text in quotes stays as it is.
func uncommented(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		switch rest := text[i:]; {
		case strings.HasPrefix(rest, "//"):
			end := strings.IndexByte(rest, '\n')
			if end < 0 {
				end = len(rest)
			}
			i += end
		case strings.HasPrefix(rest, "/*"):
			end := strings.Index(rest, "*/")
			if end < 0 {
				return b.String()
			}
			i += end + 2
		case rest[0] == '\'' || rest[0] == '"':
			end := 1
			for end < len(rest) && rest[end] != rest[0] && rest[end] != '\n' {
				if rest[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end+1, len(rest))
			b.WriteString(rest[:end])
			i += end
		default:
			b.WriteByte(rest[0])
			i++
		}
	}
	return b.String()
}
