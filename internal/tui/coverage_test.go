package tui

import (
	"bufio"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) {
	silence := &harness.Silence{}
	harness.Main(m, func() error { return run(context.Background(), speak.Through(silence, silence)) })
}

const (
	sdkPath    = "github.com/lotekrelay/icebath-server/v2"
	clientPath = "github.com/lotekrelay/icebath/v3/internal/tui"
	exclusions = "testdata/exclusions.txt"
)

// owner says which page of which place has the controls for a service. Methods narrows it to those methods, for a service that two pages
// share. The page IDs are the ones a place registers.
type owner struct {
	place, page, service string
	methods              []string
}

// window is the place of the methods the window itself calls, whatever page shows: link and shell have their controls. The rest of such a
// service stays with its page, whose place has to call it, since a call of the window would hide that the page has no control.
const window = "window"

// core are the packages of the window itself.
var core = []string{"link", "shell"}

// owners is the place map: the page that has the controls of each service. A service the server gains without an owner here fails TestCoverage.
var owners = []owner{
	{"chat", "chat", "icebath.plugins.agent.v1.AgentService", nil},
	{"chat", "chat", "icebath.sessions.v1.SessionService", nil},
	{"chat", "chat", "icebath.slash.v1.SlashService", nil},
	{"chat", "chat", "icebath.references.v1.ReferencesService", nil},
	{"chat", "chat", "icebath.plugins.lines.v1.LineService", nil},
	{"chat", "chat", "icebath.plugins.workspace.v1.WorkspaceService", nil},
	{"chat", "chat", "icebath.terminal.v1.SudoService", nil},
	{"chat", "chat", "icebath.plugins.checkpoints.v1.CheckpointService", nil},
	{"chat", "chat", "icebath.speech.v1.SpeechService", nil},
	{"chat", "chat", "icebath.speech.v1.VoiceService", nil},
	{"chat", "chat", "icebath.tools.v1.ToolService", []string{"Saved", "ClientEnvRules"}},
	{"chat", "chat", "icebath.profile.v1.ProfileService", []string{"CollapsePaste"}},
	{"tasks", "goals", "icebath.plugins.agent.v1.AgentService", []string{"Goals"}},
	{"models", "usage", "icebath.sessions.v1.SessionService", []string{"Insights", "Analytics"}},
	{"system", "storage", "icebath.sessions.v1.SessionService", []string{"Stats", "Maintain", "Prune", "RefreshPrompts", "RepairPrompts", "Conditions", "ParseFilter",
		"Save", "Restore", "Upload", "Importers", "Importable", "Import"}},
	{"settings", "voice", "icebath.speech.v1.SpeechService", []string{"Services", "Choose", "Values", "Environment", "InstallEngine", "AddProgram", "ChangeProgram",
		"RemoveProgram", "Microphones", "Speakers", "SetWake", "WakeStatus", "Arm", "Disarm", "FeedWake", "Transcribe"}},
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
	{"safety", "approvals", "icebath.approvals.v1.ApprovalsService", nil},
	{"safety", "approvals", "icebath.pause.v1.PauseService", nil},
	{"safety", "sandbox", "icebath.terminal.v1.BackendService", nil},
	{"safety", "security", "icebath.security.v1.SecurityService", nil},
	{"safety", "security", "icebath.plugins.securityguidance.v1.SecurityGuidanceService", nil},
	{"safety", "egress", "icebath.plugins.egress.v1.EgressService", nil},
	{"safety", "secrets", "icebath.secrets.v1.SecretService", nil},
	{"system", "health", "icebath.doctor.v1.DoctorService", nil},
	{"system", "health", "icebath.doctor.v1.DoctorClientService", nil},
	{"system", "health", "icebath.status.v1.StatusService", nil},
	{"system", "health", "icebath.status.v1.StatusClientService", nil},
	{"system", "health", "icebath.debug.v1.DebugService", nil},
	{"system", "health", "icebath.diagnostics.v1.DiagnosticsService", nil},
	{"system", "logs", "icebath.logs.v1.LogsService", nil},
	{"system", "logs", "icebath.monitoring.v1.MonitoringService", nil},
	{"system", "services", "icebath.runner.v1.RunnerService", []string{"Services", "WatchServices", "Control", "Wait", "Jobs", "WatchJobs", "FollowJob", "StopJob", "ResumeJob", "RemoveJob"}},
	{"system", "services", "icebath.terminal.v1.ProcessService", nil},
	{"system", "storage", "icebath.plugins.diskcleanup.v1.DiskCleanupService", nil},
	{"system", "storage", "icebath.prompt.v1.PromptService", nil},
	{"system", "connection", "icebath.server.v1.ServerService", nil},
	{"system", "connection", "icebath.remote.v1.RemoteService", nil},
	{"system", "connection", "icebath.plugins.device.v1.DeviceService", nil},
	{"system", "connection", "icebath.install.v1.DaemonService", nil},
	{"system", "connection", "icebath.shellpath.v1.ShellPathService", nil},
	{"system", "connection", "icebath.machine.v1.MachineService", nil},
	{"system", "connection", "icebath.webapp.v1.WebappService", nil},
	{window, "web-client", "icebath.webapp.v1.WebappService", []string{"Get", "Watch", "Launch", "SignOut"}},
	{"system", "programs", "icebath.packages.v1.PackageService", nil},
	{"system", "updates", "icebath.update.v1.UpdateService", nil},
	{"system", "updates", "icebath.uninstall.v1.UninstallService", nil},
	{"system", "backups", "icebath.backup.v1.BackupService", nil},
	{"system", "backups", "icebath.migrate.v1.MigrateService", nil},
	{"settings", "general", "icebath.config.v1.ConfigService", nil},
	{"settings", "general", "icebath.languages.v1.LanguageService", nil},
	{"settings", "setup", "icebath.setup.v1.SetupService", nil},
	{"settings", "profiles", "icebath.profile.v1.ProfileService", nil},
}

// TestCoverage holds the client to every RPC the server has. It runs for one place with -run TestCoverage/<place>, and for one page with
// -run TestCoverage/<place>/<page>. A page that is registered fails for a method of its services that the client neither calls nor
// excludes with a reason. A page that is not registered lists them. A registered page that leaves a method to the browser fails without a row
// that leads there.
func TestCoverage(t *testing.T) {
	methods := served(t)
	client := scan(t)
	excluded := readExclusions(t, methods)
	registered := map[string]bool{"web-client": true}
	registry, err := shell.New(Places(speak.Sound{})...)
	if err != nil {
		t.Fatal(err)
	}
	for _, place := range registry.Places() {
		for _, page := range place.Pages {
			registered[page.ID] = true
		}
	}
	for _, by := range owners {
		for _, name := range by.methods {
			if _, known := methods[by.service+"/"+name]; !known {
				t.Errorf("owners gives %s to %s, which the server does not have.", by.service+"/"+name, by.page)
			}
		}
	}
	split := map[string]bool{}
	for _, by := range owners {
		split[by.service] = split[by.service] || by.place == window
	}
	left := map[string][]string{}
	gaps, totals, reached := map[string][]string{}, map[string]int{}, map[string]int{}
	for _, method := range slices.Sorted(maps.Keys(methods)) {
		by := ownerOf(method)
		if by == nil {
			t.Errorf("%s has no owner. Give its service a page in owners.", method)
			continue
		}
		page := by.place + "/" + by.page
		totals[page]++
		switch {
		case client.calls[method] != "" && (!split[strings.Split(method, "/")[0]] || calledFrom(client.from[method], by.place)):
			reached[page]++
			if excluded[method] != "" {
				t.Errorf("%s is excluded, and %s calls it. Remove its line from %s.", method, client.calls[method], exclusions)
			}
		case excluded[method] == "":
			gaps[page] = append(gaps[page], strings.TrimPrefix(method, "icebath."))
		case strings.HasPrefix(excluded[method], "web:"):
			left[page] = append(left[page], strings.TrimPrefix(method, "icebath."))
		}
	}
	places := map[string][]string{}
	for page := range totals {
		place, _, _ := strings.Cut(page, "/")
		places[place] = append(places[place], page)
	}
	for _, place := range slices.Sorted(maps.Keys(places)) {
		t.Run(place, func(t *testing.T) {
			for _, page := range slices.Sorted(slices.Values(places[place])) {
				_, id, _ := strings.Cut(page, "/")
				t.Run(id, func(t *testing.T) {
					missing := gaps[page]
					if dead := deadEnd(id, left[page], client.leads[place]); dead != "" && registered[id] {
						t.Error(dead)
					} else if dead != "" {
						t.Log(dead)
					}
					t.Logf("%s calls %d of %d methods, %d are excluded and %d are missing.", page, reached[page], totals[page], totals[page]-reached[page]-len(missing), len(missing))
					if len(missing) == 0 {
						return
					}
					list := "\n  " + strings.Join(missing, "\n  ")
					if registered[id] {
						t.Errorf("The page %s is registered and lacks a control for:%s", id, list)
					} else {
						t.Logf("The page %s is not registered. It needs a control for:%s", id, list)
					}
				})
			}
		})
	}
}

// calledFrom reports whether a place calls a method that packages call. The window calls it from its own packages.
func calledFrom(packages map[string]bool, place string) bool {
	if place != window {
		return packages[place]
	}
	return slices.ContainsFunc(core, func(name string) bool { return packages[name] })
}

// deadEnd returns what is wrong with a page that leaves methods to the browser and has no row that leads there, empty when nothing is. leads
// are the pages the rows of its place open.
func deadEnd(page string, left []string, leads map[string]bool) string {
	if len(left) == 0 || leads[page] {
		return ""
	}
	return fmt.Sprintf("The page %s leaves these to the browser and has no row that leads there. Give it ui.InBrowser(label, key, %q, argument):\n  %s",
		page, page, strings.Join(left, "\n  "))
}

// leading returns the page that a call of ui.InBrowser or ui.UseInBrowser opens. It returns false for every other node, and an empty page for
// one that is not written out.
func leading(n ast.Node) (page string, ok bool) {
	call, isCall := n.(*ast.CallExpr)
	if !isCall {
		return "", false
	}
	at := map[string]int{"ui.InBrowser": 2, "ui.UseInBrowser": 3}
	fun, isSelector := call.Fun.(*ast.SelectorExpr)
	if !isSelector {
		return "", false
	}
	i, known := at[fmt.Sprint(fun.X)+"."+fun.Sel.Name]
	if !known || i >= len(call.Args) {
		return "", false
	}
	if text, literal := call.Args[i].(*ast.BasicLit); literal {
		page, _ = strconv.Unquote(text.Value)
	}
	return page, true
}

// TestRowsLeadToPages holds every row that leads to the browser to a page the web client has, by an ID written out where the scan reads it.
func TestRowsLeadToPages(t *testing.T) {
	client := scan(t)
	for place, rows := range client.leads {
		for page := range rows {
			if !slices.ContainsFunc(owners, func(by owner) bool { return by.page == page && by.place != window }) {
				t.Errorf("%s: A row leads to the page %q, which no place has. Write one of the page IDs in owners into the call.", place, page)
			}
		}
	}
}

// TestDeadEndsAreCaught holds the checks of the two clients' boundary to what they promise.
func TestDeadEndsAreCaught(t *testing.T) {
	for source, want := range map[string]string{`ui.InBrowser("All settings", "w", "general", "")`: "general", `ui.UseInBrowser(c, "Edit skills", "w", "skills", key)`: "skills",
		`ui.InBrowser("All settings", "w", page, "")`: ""} {
		tree, err := parser.ParseExpr(source)
		if err != nil {
			t.Fatal(err)
		}
		if page, ok := leading(tree); !ok || page != want {
			t.Errorf("%s leads to %q (%v), not to %q.", source, page, ok, want)
		}
	}
	if tree, _ := parser.ParseExpr(`ui.Can("general", "w", open)`); tree != nil {
		if _, ok := leading(tree); ok {
			t.Error("A plain command counts as a row that leads to the browser.")
		}
	}
	left := []string{"plugins.skills.v1.SkillsService/Install"}
	if deadEnd("skills", left, map[string]bool{"mcp": true}) == "" {
		t.Error("A page without a row that leads to its twin passes.")
	}
	if deadEnd("skills", left, map[string]bool{"skills": true}) != "" || deadEnd("skills", nil, nil) != "" {
		t.Error("A page with the row, or with nothing left to the browser, fails.")
	}
	if calledFrom(map[string]bool{"link": true, "shell": true}, "system") || !calledFrom(map[string]bool{"link": true, "system": true}, "system") || !calledFrom(map[string]bool{"shell": true}, window) {
		t.Error("A call of the window counts for a page, or a call of a page does not.")
	}
}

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

// served returns every method of every service of the server, with whether it streams, from the messages the SDK registers.
func served(t *testing.T) map[string]bool {
	all := map[string]bool{}
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			if !strings.HasPrefix(string(service.FullName()), "icebath.") {
				continue
			}
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				all[string(service.FullName())+"/"+string(method.Name())] = method.IsStreamingServer() || method.IsStreamingClient()
			}
		}
		return true
	})
	if len(all) < 900 {
		t.Fatalf("The registry has %d methods, so the server's services are not all linked in.", len(all))
	}
	return all
}

// readExclusions reads the methods left out on purpose with their reasons.
func readExclusions(t *testing.T, methods map[string]bool) map[string]string {
	f, err := os.Open(exclusions)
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
		if _, known := methods[method]; !known {
			t.Errorf("%s excludes %s, which the server does not have.", exclusions, method)
		}
		if len(strings.Fields(reason)) < 4 {
			t.Errorf("%s excludes %s without a reason.", exclusions, method)
		}
		all[method] = reason
	}
	return all
}

// source is the client's source as the scan read it.
type source struct {
	files *token.FileSet
	calls map[string]string          // Where each method is called, directly or through the SDK, by method.
	from  map[string]map[string]bool // The packages that call each method, directly or through an exported function of link or the SDK, by the first part of their path.
	leads map[string]map[string]bool // The pages the rows of each package open in the browser.
	uses  []use                      // Every direct use of a generated client method in the client.
	pkgs  []*pkg
}

// use is one use of a generated client method.
type use struct {
	method string
	at     token.Pos
	file   *ast.File
}

// scan finds the RPCs the client makes. It type-checks the SDK's root package and the client with every other import left empty, which is
// enough to tell which function a name means, and takes the generated constructors by their import path.
var scan = func() func(t *testing.T) *source {
	var once sync.Once
	var s *source
	return func(t *testing.T) *source {
		once.Do(func() { s = scanned(t) })
		if s == nil {
			t.Fatal("The scan of the source failed.")
		}
		return s
	}
}()

func scanned(t *testing.T) *source {
	l := &loader{t: t, files: token.NewFileSet(), dirs: map[string]string{sdkPath: folderOf(t, sdkPath)}, loaded: map[string]*pkg{}}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		inside, err := filepath.Rel(root, path)
		if name := d.Name(); name == "testdata" || inside == "internal" {
			return filepath.SkipDir
		}
		l.dirs[filepath.ToSlash(filepath.Join(clientPath, inside))] = path
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &source{files: l.files, calls: map[string]string{}, from: map[string]map[string]bool{}, leads: map[string]map[string]bool{}}
	sdk, own := l.load(sdkPath), l.load(clientPath+"/link")

	// What each function of the SDK's root package and of link calls: RPCs, and other functions of the two.
	direct, deeper := map[types.Object][]string{}, map[types.Object][]types.Object{}
	for _, p := range []*pkg{sdk, own} {
		for _, f := range p.files {
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					continue
				}
				self := p.info.Defs[fn.Name]
				for _, u := range p.uses(fn) {
					direct[self] = append(direct[self], u.method)
				}
				ast.Inspect(fn, func(n ast.Node) bool {
					if id, ok := n.(*ast.Ident); ok {
						if to, ok := p.info.Uses[id].(*types.Func); ok && (to.Pkg() == sdk.types || to.Pkg() == own.types) {
							deeper[self] = append(deeper[self], to.Origin())
						}
					}
					return true
				})
			}
		}
	}
	set := func(all map[string]map[string]bool, key, value string) {
		if all[key] == nil {
			all[key] = map[string]bool{}
		}
		all[key][value] = true
	}
	for path := range l.dirs {
		if path == sdkPath {
			continue
		}
		p := l.load(path)
		if p == nil {
			continue
		}
		s.pkgs = append(s.pkgs, p)
		part, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(path, clientPath), "/"), "/")
		for _, f := range p.files {
			for _, u := range p.uses(f) {
				u.file = f
				s.uses = append(s.uses, u)
				s.calls[u.method] = s.where(u.at)
				set(s.from, u.method, part)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if page, ok := leading(n); ok {
					set(s.leads, part, page)
				}
				id, ok := n.(*ast.Ident)
				if !ok {
					return true
				}
				fn, ok := p.info.Uses[id].(*types.Func)
				if !ok || fn.Pkg() == nil || fn.Pkg() != sdk.types && fn.Pkg() != own.types || !fn.Exported() {
					return true
				}
				seen := map[types.Object]bool{}
				var follow func(types.Object)
				follow = func(o types.Object) {
					if seen[o] {
						return
					}
					seen[o] = true
					for _, method := range direct[o] {
						set(s.from, method, part)
						if s.calls[method] == "" {
							s.calls[method] = s.where(id.Pos()) + " through " + fn.Name()
						}
					}
					for _, next := range deeper[o] {
						follow(next)
					}
				}
				follow(fn.Origin())
				return true
			})
		}
	}
	return s
}

func (s *source) where(at token.Pos) string {
	p := s.files.Position(at)
	return filepath.Base(filepath.Dir(p.Filename)) + "/" + filepath.Base(p.Filename) + ":" + strconv.Itoa(p.Line)
}

// TestTheGoCommandFetchesNothing holds the harness to keeping the go command on the caches of the build. The checks in this file run it, and
// under the scratch home it would fetch every module from the network into a folder nothing removes.
func TestTheGoCommandFetchesNothing(t *testing.T) {
	folderOf(t, "github.com/lotekrelay/icebath-server/v2")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "go")); err == nil {
		t.Fatalf("The go command made %s, so it keeps a module cache of its own under the scratch home.", filepath.Join(home, "go"))
	}
	for name, want := range map[string]string{"GOPROXY": "off", "GOTOOLCHAIN": "local"} {
		if got := os.Getenv(name); got != want {
			t.Fatalf("%s is %q in a test, and the harness sets it to %q.", name, got, want)
		}
	}
	out, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	if inside, err := filepath.Rel(home, strings.TrimSpace(string(out))); err == nil && !strings.HasPrefix(inside, "..") {
		t.Fatalf("The module cache %s lies under the scratch home.", strings.TrimSpace(string(out)))
	}
}

func folderOf(t *testing.T, module string) string {
	out, err := exec.Command("go", "list", "-tags", "goolm", "-f", "{{.Dir}}", module).Output()
	if err != nil {
		t.Fatal("go list found no source of the SDK: ", err)
	}
	return strings.TrimSpace(string(out))
}

// pkg is a package read from source.
type pkg struct {
	path  string
	files []*ast.File
	types *types.Package
	info  *types.Info
	held  map[types.Object]string // The service of each variable and field that holds a generated client.
}

// loader reads the packages in dirs from source and takes every other import as empty.
type loader struct {
	t      *testing.T
	files  *token.FileSet
	dirs   map[string]string
	loaded map[string]*pkg
}

// Import implements types.Importer.
func (l *loader) Import(path string) (*types.Package, error) {
	if l.dirs[path] != "" {
		if p := l.load(path); p != nil {
			return p.types, nil
		}
	}
	empty := types.NewPackage(path, nameOf(path))
	empty.MarkComplete()
	return empty, nil
}

// nameOf guesses the name of a package from its path, leaving out a major version.
func nameOf(path string) string {
	name := path[strings.LastIndexByte(path, '/')+1:]
	if len(name) > 1 && name[0] == 'v' && strings.Trim(name[1:], "0123456789") == "" && strings.Contains(path, "/") && !strings.Contains(path, "/gen/") {
		return nameOf(path[:strings.LastIndexByte(path, '/')])
	}
	return name
}

func (l *loader) load(path string) *pkg {
	if p, ok := l.loaded[path]; ok {
		return p
	}
	l.loaded[path] = nil
	entries, err := os.ReadDir(l.dirs[path])
	if err != nil {
		l.t.Fatal(err)
	}
	p := &pkg{path: path, held: map[types.Object]string{}, info: &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{}}}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(l.files, filepath.Join(l.dirs[path], e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			l.t.Fatal(err)
		}
		p.files = append(p.files, f)
	}
	if len(p.files) == 0 {
		return nil
	}
	// The empty imports leave errors behind, which say nothing about the names this scan reads.
	p.types, _ = (&types.Config{Importer: l, Error: func(error) {}}).Check(path, l.files, p.files, p.info)
	for _, f := range p.files {
		p.hold(f)
	}
	l.loaded[path] = p
	return p
}

// generated returns the service of a name in a package of generated clients: its constructor or its client type.
func (p *pkg) generated(e ast.Expr) string {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}
	from, ok := p.info.Uses[id].(*types.PkgName)
	if !ok {
		return ""
	}
	_, path, ok := strings.Cut(from.Imported().Path(), sdkPath+"/pkg/gen/")
	name, isClient := strings.CutSuffix(strings.TrimPrefix(sel.Sel.Name, "New"), "Client")
	if !ok || !isClient {
		return ""
	}
	return strings.ReplaceAll(path[:strings.LastIndexByte(path, '/')], "/", ".") + "." + name
}

// made returns the service of an expression that makes a generated client.
func (p *pkg) made(e ast.Expr) string {
	if call, ok := e.(*ast.CallExpr); ok {
		return p.generated(call.Fun)
	}
	return ""
}

// hold finds the variables and fields that hold a generated client.
func (p *pkg) hold(root ast.Node) {
	object := func(id *ast.Ident) types.Object {
		if o := p.info.Defs[id]; o != nil {
			return o
		}
		return p.info.Uses[id]
	}
	set := func(e ast.Expr, service string) {
		if service == "" {
			return
		}
		switch e := e.(type) {
		case *ast.Ident:
			if o := object(e); o != nil {
				p.held[o] = service
			}
		case *ast.SelectorExpr:
			if o := object(e.Sel); o != nil {
				p.held[o] = service
			}
		}
	}
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, from := range n.Rhs {
				if len(n.Lhs) == len(n.Rhs) {
					set(n.Lhs[i], p.made(from))
				}
			}
		case *ast.ValueSpec:
			for i, name := range n.Names {
				if n.Type != nil {
					set(name, p.generated(n.Type))
				}
				if i < len(n.Values) {
					set(name, p.made(n.Values[i]))
				}
			}
		case *ast.KeyValueExpr:
			if key, ok := n.Key.(*ast.Ident); ok {
				set(key, p.made(n.Value))
			}
		case *ast.Field:
			for _, name := range n.Names {
				set(name, p.generated(n.Type))
			}
		}
		return true
	})
}

// uses returns every use of a generated client method below a node, called or passed on.
func (p *pkg) uses(root ast.Node) []use {
	var all []use
	ast.Inspect(root, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		service := p.made(sel.X)
		switch x := sel.X.(type) {
		case *ast.Ident:
			if o := p.info.Uses[x]; o != nil {
				service = p.held[o]
			}
		case *ast.SelectorExpr:
			if o := p.info.Uses[x.Sel]; o != nil {
				service = p.held[o]
			}
		}
		if service != "" {
			all = append(all, use{method: service + "/" + sel.Sel.Name, at: sel.Sel.Pos()})
		}
		return true
	})
	return all
}

// TestStreamsAreRead fails for a server stream that is opened outside [link.Drain] and the SDK's followers, since only those read it to
// its end.
func TestStreamsAreRead(t *testing.T) {
	streams, client := served(t), scan(t)
	for _, u := range client.uses {
		if !streams[u.method] {
			continue
		}
		read := false
		ast.Inspect(u.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || u.at < call.Pos() || u.at > call.End() {
				return true
			}
			fun := call.Fun
			if index, ok := fun.(*ast.IndexListExpr); ok {
				fun = index.X
			}
			name := ""
			switch f := fun.(type) {
			case *ast.SelectorExpr:
				name = f.Sel.Name
			case *ast.Ident:
				name = f.Name
			}
			read = read || name == "Drain" || name == "Opens"
			return true
		})
		if !read && !returned(u) {
			t.Errorf("%s: %s opens a stream outside link.Drain, so nothing reads it to its end.", client.where(u.at), u.method)
		}
	}
}

// returned reports whether a stream is what a function returns, which hands it to whoever called.
func returned(u use) bool {
	found := false
	ast.Inspect(u.file, func(n ast.Node) bool {
		if r, ok := n.(*ast.ReturnStmt); ok && r.Pos() <= u.at && u.at <= r.End() && len(r.Results) == 1 {
			found = true
		}
		return true
	})
	return found
}

// TestPlacesAreThin holds the packages of places to the layers: no goroutine, timeout, lock or color in a screen.
func TestPlacesAreThin(t *testing.T) {
	banned := map[string]string{
		"sync": "Shared state belongs in link.", "sync/atomic": "Shared state belongs in link.",
		"os/exec": "Work on this computer belongs in link or the SDK.",
	}
	calls := map[string]string{
		"context.WithTimeout": "link bounds what needs a bound.", "context.WithDeadline": "link bounds what needs a bound.",
		"context.Background": "Use the context the primitive hands over.", "time.Sleep": "Use a primitive of link or a timer hook of matrix.",
		"os.Args": "The program takes no arguments.", "style.RGB": "Colors live in ui/theme.go.", "style.Mix": "Colors live in ui/theme.go.",
		"style.OKLCH": "Colors live in ui/theme.go.", "style.ANSI": "Colors live in ui/theme.go.",
	}
	client := scan(t)
	for _, p := range client.pkgs {
		part := strings.TrimPrefix(strings.TrimPrefix(p.path, clientPath), "/")
		if part == "link" || part == "" {
			continue
		}
		for _, f := range p.files {
			name := filepath.Base(client.files.Position(f.Pos()).Filename)
			for _, imported := range f.Imports {
				path, _ := strconv.Unquote(imported.Path.Value)
				if why := banned[path]; why != "" {
					t.Errorf("%s/%s imports %s. %s", part, name, path, why)
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.GoStmt:
					t.Errorf("%s: A screen starts a goroutine. Use link.Load, Live, Do or Task.", client.where(n.Pos()))
				case *ast.SelectorExpr:
					x, ok := n.X.(*ast.Ident)
					if !ok {
						return true
					}
					full := x.Name + "." + n.Sel.Name
					if why := calls[full]; why != "" && !(part == "ui" && name == "theme.go") {
						t.Errorf("%s: %s is used. %s", client.where(n.Pos()), full, why)
					}
					if full == "app.Viewport" && part != "shell" {
						t.Errorf("%s: A screen reads the viewport. Use style.When or component.Responsive.", client.where(n.Pos()))
					}
				case *ast.BasicLit:
					if n.Kind == token.INT && len(n.Value) == 8 && strings.HasPrefix(n.Value, "0x") && !(part == "ui" && name == "theme.go") {
						t.Errorf("%s: A color is written as %s. Colors live in ui/theme.go.", client.where(n.Pos()), n.Value)
					}
				}
				return true
			})
		}
	}
}

// layered returns why a node could put something over the window that holds nothing back behind it, or take keys past what is open, empty when
// it could not. part is the package of the node.
func layered(n ast.Node, part string) string {
	sel, ok := n.(*ast.SelectorExpr)
	if !ok || part == "ui" {
		return ""
	}
	made := map[string]string{
		"component.Dialog": "ui.Dialog", "component.Popover": "ui.Popover", "component.CommandPalette": "ui.Palette", "component.Select": "ui.Select",
		"component.UseCommands": "ui.UseCommands", "component.Commands": "ui.Commands", "element.Portal": "what ui has for it, or give ui.UseLayer what is open",
	}
	full := fmt.Sprint(sel.X) + "." + sel.Sel.Name
	if use := made[full]; use != "" {
		return full + " is used. The commands of the page behind it would go on working. Use " + use + "."
	}
	if full == "ui.UseEverywhere" && part != "shell" {
		return "ui.UseEverywhere is for the window's own keys, which work over a question. Use ui.UseCommands."
	}
	return ""
}

// TestLayersAreKnown holds everything that stands over the window to ui, which keeps the commands behind it from working.
func TestLayersAreKnown(t *testing.T) {
	client := scan(t)
	for _, p := range client.pkgs {
		part := strings.TrimPrefix(strings.TrimPrefix(p.path, clientPath), "/")
		for _, f := range p.files {
			ast.Inspect(f, func(n ast.Node) bool {
				if why := layered(n, part); why != "" {
					t.Errorf("%s: %s", client.where(n.Pos()), why)
				}
				return true
			})
		}
	}
}

// TestLayersAreCaught holds the check itself to what it promises.
func TestLayersAreCaught(t *testing.T) {
	for source, caught := range map[string]bool{
		"component.Dialog(component.DialogProps{Title: title}, body)": true, "ui.Dialog(component.DialogProps{Title: title}, body)": false,
		"component.Select(component.SelectProps[string]{})": true, "component.Select[string](p)": true, "ui.Select(component.SelectProps[string]{})": false,
		"component.MultiSelect(component.MultiSelectProps[string]{})": false, "component.Popover(p, trigger)": true, "component.CommandPalette(p)": true,
		"element.Portal(element.PortalProps{FocusTrap: true}, body)": true, "component.UseCommands(c, k)": true, "state.Use(c, component.Commands)": true,
		"ui.UseCommands(c, k)": false, "ui.UseEverywhere(c, k)": true,
	} {
		tree, err := parser.ParseExpr(source)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		ast.Inspect(tree, func(n ast.Node) bool { found = found || layered(n, "toolbox/hooks") != ""; return true })
		if found != caught {
			t.Errorf("%s was caught: %v, not %v.", source, found, caught)
		}
	}
}

// TestIsolation holds every test to the harness: a server is started and reached through it alone, and every package with tests has it
// isolate the process first.
func TestIsolation(t *testing.T) {
	files := token.NewFileSet()
	tested, isolated := map[string]string{}, map[string]bool{}
	reach := map[string]bool{"Start": true, "Connect": true, "Local": true, "Remote": true, "Main": true, "Ensure": true, "Observe": true}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		tested[dir] = path
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "TestMain" {
				ast.Inspect(fn, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok && fmt.Sprint(sel.X) == "harness" && sel.Sel.Name == "Main" {
						isolated[dir] = true
					}
					return true
				})
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if why := browses(n); why != "" && dir != filepath.Join("internal", "harness") {
				t.Errorf("%s: %s", files.Position(n.Pos()), why)
			}
			if why := device(n, dir == "."); why != "" {
				t.Errorf("%s: %s", files.Position(n.Pos()), why)
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch from := fmt.Sprint(sel.X); {
			case from == "icebath" && reach[sel.Sel.Name], from == "link" && sel.Sel.Name == "Open", from == "tui" && sel.Sel.Name == "Run":
				t.Errorf("%s: %s.%s starts or reaches a server without the harness, which could touch the person's settings folder.", files.Position(call.Pos()), from, sel.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir, path := range tested {
		if !isolated[dir] {
			t.Errorf("%s: its package lacks func TestMain(m *testing.M) { harness.Main(m) }.", path)
		}
	}
}

// TestOneWayToTheBrowser holds the client to the opener the program is given: tui.go alone names the real one, and everything else goes through
// link.Link.Browse, which a test replaces.
func TestOneWayToTheBrowser(t *testing.T) {
	client := scan(t)
	named := 0
	for _, p := range client.pkgs {
		for _, f := range p.files {
			at := client.files.Position(f.Pos()).Filename
			ast.Inspect(f, func(n ast.Node) bool {
				why := browses(n)
				switch {
				case why == "":
				case p.path == clientPath && filepath.Base(at) == "tui.go":
					named++
				case p.path == clientPath+"/link" && filepath.Base(at) == "browser.go":
				default:
					t.Errorf("%s: %s", client.where(n.Pos()), why)
				}
				return true
			})
		}
	}
	if named != 1 {
		t.Errorf("tui.go names the browser of this computer %d times, not once.", named)
	}
}

// browses returns why a node could open the browser of this computer past the opener the program is given, empty when it could not.
func browses(n ast.Node) string {
	switch n := n.(type) {
	case *ast.SelectorExpr:
		switch fmt.Sprint(n.X) + "." + n.Sel.Name {
		case "link.ThisBrowser", "browser.Open":
			return "This opens the browser of this computer. Use link.Link.Browse, whose opener a test replaces."
		}
	case *ast.CallExpr:
		if fun, ok := n.Fun.(*ast.SelectorExpr); ok && fmt.Sprint(fun.X)+"."+fun.Sel.Name == "icebath.OpenAction" && len(n.Args) == 3 && fmt.Sprint(n.Args[2]) == "nil" {
			return "icebath.OpenAction without an opener opens the browser of this computer. Use link.Link.Browse."
		}
	case *ast.CompositeLit:
		of, ok := n.Type.(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		field, why := "", ""
		switch fmt.Sprint(of.X) + "." + of.Sel.Name {
		case "icebath.SignInOptions":
			field, why = "Open", "icebath.SignInOptions without Open opens links in the browser of this computer. Set Open to link.Link.Browse."
		case "component.MarkdownProps":
			field, why = "OnLinkClick", "Markdown without OnLinkClick opens a clicked link in the browser of this computer. Set it to link.Link.Follow."
		default:
			return ""
		}
		for _, set := range n.Elts {
			if pair, ok := set.(*ast.KeyValueExpr); ok && fmt.Sprint(pair.Key) == field && fmt.Sprint(pair.Value) != "nil" {
				return ""
			}
		}
		return why
	}
	return ""
}

// TestBrowsersAreCaught holds the check itself to what it promises.
func TestBrowsersAreCaught(t *testing.T) {
	for source, caught := range map[string]bool{
		"link.Options{Browser: link.ThisBrowser}": true, "link.Options{Browser: fails}": false, "browser.Open(ctx, address)": true,
		"icebath.OpenAction(ctx, action, nil)": true, "icebath.OpenAction(ctx, action, open)": false,
		"icebath.SignInOptions{Ask: ask}": true, "icebath.SignInOptions{Open: nil}": true, "icebath.SignInOptions{Open: l.Browse}": false,
		"component.MarkdownProps{Content: text}": true, "component.MarkdownProps{OnLinkClick: nil}": true, "component.MarkdownProps{OnLinkClick: l.Follow}": false,
	} {
		tree, err := parser.ParseExpr(source)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		ast.Inspect(tree, func(n ast.Node) bool { found = found || browses(n) != ""; return true })
		if found != caught {
			t.Errorf("%s was caught: %v, not %v.", source, found, caught)
		}
	}
}

// sounds are the SDK's options that open a microphone or a speaker of this computer unless they bring a sound of their own.
var sounds = map[string][]string{"VoiceOptions": {"Source", "Sink"}, "DictationOptions": {"Source"}, "SpeechOptions": {"Sink"}, "WakeOptions": {"Source"}}

// device returns why a node of a test could open a microphone or a speaker of this computer, empty when it could not. root is set in the
// package of the program, whose Run brings the real ones.
func device(n ast.Node, root bool) string {
	switch n := n.(type) {
	case *ast.CallExpr:
		if name, ok := n.Fun.(*ast.Ident); ok && root && name.Name == "Run" {
			return "Run brings this computer's microphone and speaker. A test calls run with a sound of its own."
		}
	case *ast.SelectorExpr:
		if fmt.Sprint(n.X) == "speak" && n.Sel.Name == "Computer" {
			return "speak.Computer is this computer's microphone and speaker. A test brings its own sound, or none."
		}
	case *ast.CompositeLit:
		sel, ok := n.Type.(*ast.SelectorExpr)
		if !ok || fmt.Sprint(sel.X) != "icebath" {
			return ""
		}
		brings := map[string]bool{}
		for _, field := range n.Elts {
			if pair, ok := field.(*ast.KeyValueExpr); ok {
				brings[fmt.Sprint(pair.Key)] = true
			}
		}
		for _, needs := range sounds[sel.Sel.Name] {
			if !brings[needs] {
				return "icebath." + sel.Sel.Name + " without a " + needs + " uses a device of this computer. A test brings its own."
			}
		}
	}
	return ""
}

// TestDevicesAreCaught holds the check itself to what it promises.
func TestDevicesAreCaught(t *testing.T) {
	for source, caught := range map[string]bool{
		"chat.Place(speak.Computer())": true, "chat.Place(speak.Sound{})": false,
		"icebath.VoiceOptions{}": true, "icebath.VoiceOptions{Source: quiet}": true, "icebath.VoiceOptions{Source: quiet, Sink: quiet}": false,
		"icebath.DictationOptions{Session: id}": true, "icebath.SpeechOptions{Sink: quiet}": false,
		"Run(ctx)": true, "run(ctx, speak.Computer())": true, "run(ctx, speak.Through(silence, silence))": false,
	} {
		tree, err := parser.ParseExpr(source)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		ast.Inspect(tree, func(n ast.Node) bool { found = found || device(n, true) != ""; return true })
		if found != caught {
			t.Errorf("%s was caught: %v, not %v.", source, found, caught)
		}
	}
}
