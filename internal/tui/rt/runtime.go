package rt

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	remotev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/matrix/state"
)

// ShellSnapshot holds global app-level live state streamed from icebath-server/v2.
type ShellSnapshot struct {
	Rev           uint64
	Connected     bool
	ServerName    string // "local" or remote host
	ServerAddress string
	Local         bool
	Profile       string
	Version       string
	DeviceMode    string // off / ask / always
	DeviceOffered bool
	Paused        bool
	PauseReason   string
	UpdateVersion string
	SetupDue        bool
	SetupReady      bool
	PrimaryProvider string
	PrimaryModel    string
	Sessions        []*sessionsv1.Session
	SlashCommands []*slashv1.Command
	SavedServer   string
	ReachFell     string // non-empty when saved remote server fell back locally
	ReachAnswers  bool   // true when previously unreachable saved remote server is reachable again
	Notice        string
}

// SessionSnapshot holds the live reactive state of the active conversation.
type SessionSnapshot struct {
	Rev              uint64
	SessionID        string
	Title            string
	Transcript       *icebath.Transcript
	Busy             bool
	Live             bool
	Model            string
	Provider         string
	Effort           string
	Speed            string
	Yolo             bool
	BusyMode         string
	ContextUse       int64
	ContextMax       int64
	CostUSD          float64
	Activity         string
	DraftTextLen     int
	DraftReasonLen   int
	ActiveTools      int
	RunningSubagents int
	ActivityPulse    uint64
	LastActivityAt   time.Time
	ErrorText        string
}

// Runtime owns the live icebath-server/v2 Client, all 88 ConnectRPC service accessors,
// reactive Matrix Stores, PromptBroker, and VoiceController.
type Runtime struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu          sync.Mutex
	srv         *icebath.Server // non-nil only when started explicitly in isolated test mode
	cli         *icebath.Client
	svcs        *Services
	presence    *icebath.Presence
	sessFollow  *icebath.SessionFollower
	codesFollow *icebath.CodesFollower
	watchers    []func()
	localDir    string // local settings folder (for local server.json reads/writes even while dialed remotely)
	localProf   string // local profile name owning local server.json

	shellRev atomic.Uint64
	sessRev  atomic.Uint64
	shell    ShellSnapshot
	session  SessionSnapshot
	cwd      string
	onAction func(*slashv1.UiAction)

	ShellStore   *state.Store[ShellSnapshot]
	SessionStore *state.Store[SessionSnapshot]
	Prompts      *PromptBroker
	Voice        *VoiceController
}

// NewOffline constructs an empty Runtime (used only before Connect finishes or in pure layout tests).
func NewOffline() *Runtime {
	ctx, cancel := context.WithCancel(context.Background())
	cwd, _ := os.Getwd()
	r := &Runtime{
		ctx:          ctx,
		cancel:       cancel,
		svcs:         NewServices(nil),
		cwd:          cwd,
		ShellStore:   state.NewStore(ShellSnapshot{ServerName: "local", Profile: "default", Local: true, Version: "v2.0", DeviceMode: icebath.DeviceOff}),
		SessionStore: state.NewStore(SessionSnapshot{}),
		Prompts:      NewPromptBroker(),
		Voice:        NewVoiceController(),
	}
	r.shell = r.ShellStore.Get()
	return r
}

// Connect starts/attaches to icebath-server via the canonical icebath.Connect flow
// (saved remote server -> local daemon -> in-process embedded server) and wires all live followers.
func Connect(parent context.Context, dir, version string) (*Runtime, error) {
	ctx, cancel := context.WithCancel(parent)
	cwd, _ := os.Getwd()
	if version == "" {
		version = "v2.0"
	}

	localDir := dir
	if localDir == "" {
		if h, err := icebath.Home(); err == nil {
			localDir = h
		}
	}
	r := &Runtime{
		ctx:          ctx,
		cancel:       cancel,
		cwd:          cwd,
		localDir:     localDir,
		localProf:    "default",
		ShellStore:   state.NewStore(ShellSnapshot{ServerName: "local", Profile: "default", Local: true, Version: version, DeviceMode: icebath.DeviceOff}),
		SessionStore: state.NewStore(SessionSnapshot{}),
		Prompts:      NewPromptBroker(),
		Voice:        NewVoiceController(),
	}
	r.shell = r.ShellStore.Get()

	cli, err := icebath.Connect(ctx, icebath.ConnectOptions{
		Dir:          dir,
		StartService: true,
		Client: icebath.ClientOptions{
			Label: icebath.Label{
				Name:    "icebath",
				Kind:    icebath.KindTUI,
				Version: version,
			},
			Answers:  true,
			Handles:  icebath.Requests(),
			Features: []string{icebath.FeatureOpen, icebath.FeatureWidgets},
			Own:      r.ownDiagnostics(),
			Device: &icebath.DeviceOptions{
				Dir:     dir,
				Consent: r.Prompts.AskDevice,
			},
			Events: r.onClientEvent,
		},
		Server: icebath.ServerOptions{
			Events: r.onServerEvent,
		},
	})
	if err != nil {
		cancel()
		return nil, err
	}

	r.attachClient(cli, nil)
	return r, nil
}

// ConnectIsolated starts a private in-process icebath.Server in dir (ideal for automated E2E visual tests)
// so every real ConnectRPC call runs live against icebath-server/v2 without touching user config.
func ConnectIsolated(parent context.Context, dir, version string) (*Runtime, error) {
	ctx, cancel := context.WithCancel(parent)
	cwd, _ := os.Getwd()
	if version == "" {
		version = "v2.0"
	}

	r := &Runtime{
		ctx:          ctx,
		cancel:       cancel,
		cwd:          cwd,
		localDir:     dir,
		localProf:    "default",
		ShellStore:   state.NewStore(ShellSnapshot{ServerName: "local", Profile: "default", Local: true, Version: version, DeviceMode: icebath.DeviceOff}),
		SessionStore: state.NewStore(SessionSnapshot{}),
		Prompts:      NewPromptBroker(),
		Voice:        NewVoiceController(),
	}
	r.shell = r.ShellStore.Get()

	srv, err := icebath.Start(ctx, icebath.ServerOptions{
		Dir:     dir,
		Private: true,
		Events:  r.onServerEvent,
	})
	if err != nil {
		cancel()
		return nil, err
	}
	cli, err := srv.Client(ctx, icebath.ClientOptions{
		Label: icebath.Label{
			Name:    "icebath",
			Kind:    icebath.KindTUI,
			Version: version,
		},
		Answers:  true,
		Handles:  icebath.Requests(),
		Features: []string{icebath.FeatureOpen, icebath.FeatureWidgets},
		Own:      r.ownDiagnostics(),
		Device: &icebath.DeviceOptions{
			Dir:     dir,
			Consent: r.Prompts.AskDevice,
		},
		Events: r.onClientEvent,
	})
	if err != nil {
		_ = srv.Stop()
		cancel()
		return nil, err
	}

	r.attachClient(cli, srv)
	return r, nil
}

func (r *Runtime) attachClient(cli *icebath.Client, srv *icebath.Server) {
	r.mu.Lock()
	r.cli = cli
	r.srv = srv
	r.svcs = NewServices(cli.Conn())
	reach := cli.Reach()
	r.shell.Connected = true
	r.shell.Local = reach.Local || srv != nil
	r.shell.ServerAddress = reach.Server
	r.shell.ServerName = shortServerName(reach)
	r.shell.ReachFell = reach.Fell
	r.shell.ReachAnswers = reach.Answers
	if prof := cli.Profile(); prof != "" {
		r.shell.Profile = prof
		if r.shell.Local {
			r.localProf = prof
		}
	}
	if r.localDir != "" {
		if saved, err := icebath.Saved(r.localDir, r.localProf); err == nil && saved != "" {
			r.shell.SavedServer = icebath.Redacted(saved)
		}
	}
	r.shell.DeviceMode = cli.DeviceMode()
	r.publishShellLocked()
	r.mu.Unlock()

	r.startCoreFollowers()
}

func shortServerName(reach icebath.Reach) string {
	if reach.Local || reach.Server == "" {
		return "local"
	}
	s := strings.TrimPrefix(strings.TrimPrefix(reach.Server, "https://"), "http://")
	if i := strings.IndexByte(s, '/'); i > 0 {
		s = s[:i]
	}
	return s
}

func (r *Runtime) ownDiagnostics() icebath.Own {
	return icebath.Own{
		Checks: []icebath.Check{
			{
				Name:  "tui.client",
				Title: "Terminal client",
				Area:  icebath.AreaSystem,
				Order: 10,
				Reach: icebath.CheckLocal,
				Run: func(ctx context.Context, profile string) ([]icebath.Finding, error) {
					mics, _ := icebath.Microphones()
					spks, _ := icebath.Speakers()
					return []icebath.Finding{
						{
							Status: icebath.FindingGood,
							Text:   fmt.Sprintf("Matrix Text-Mode TUI (%s/%s) · %d mic(s), %d speaker(s)", runtime.GOOS, runtime.GOARCH, len(mics), len(spks)),
						},
					}, nil
				},
			},
		},
		Sections: func(ctx context.Context, ask icebath.Asked) ([]icebath.Section, error) {
			return []icebath.Section{
				{
					Name:  "tui",
					Title: "Terminal client",
					Order: 5,
					Rows: []icebath.Row{
						{Label: "Runtime", Value: fmt.Sprintf("Matrix TUI (%s/%s)", runtime.GOOS, runtime.GOARCH), Mark: icebath.MarkGood},
						{Label: "Device bridge", Value: r.DeviceMode(), Mark: icebath.MarkPlain},
					},
				},
			}, nil
		},
	}
}

func (r *Runtime) startCoreFollowers() {
	cli := r.Client()
	if cli == nil {
		return
	}
	r.presence = cli.Presence(r.ctx, nil)

	// 1. Sessions list watcher
	sf := cli.FollowSessions(r.ctx, func(msg *sessionsv1.WatchResponse) {
		r.RefreshSessions()
	}, icebath.FollowOptions{})
	r.watchers = append(r.watchers, sf.Stop)

	// 2. Emergency Pause watcher
	pf := cli.FollowPause(r.ctx, &pausev1.GetRequest{}, func(resp *pausev1.GetResponse) {
		r.mu.Lock()
		holding := resp.GetHolding()
		r.shell.Paused = holding != nil
		if holding != nil {
			r.shell.PauseReason = holding.GetReason()
		} else {
			r.shell.PauseReason = ""
		}
		r.publishShellLocked()
		r.mu.Unlock()
	}, icebath.FollowOptions{})
	r.watchers = append(r.watchers, pf.Stop)

	// 3. Standing update offer watcher
	uf := cli.FollowUpdates(r.ctx, &updatev1.WatchRequest{}, func(n icebath.UpdateNotice) {
		r.mu.Lock()
		if n.Kind == icebath.UpdateOffered {
			r.shell.UpdateVersion = n.Version
		} else if n.Kind == icebath.UpdateNone {
			r.shell.UpdateVersion = ""
		}
		r.publishShellLocked()
		r.mu.Unlock()
	}, nil, icebath.FollowOptions{})
	r.watchers = append(r.watchers, uf.Stop)

	// 4. First-run setup watcher
	stf := cli.FollowSetup(r.ctx, &setupv1.WatchRequest{}, func(resp *setupv1.StateResponse) {
		r.mu.Lock()
		r.shell.SetupDue = resp.GetDue()
		r.shell.SetupReady = resp.GetReady()
		r.publishShellLocked()
		r.mu.Unlock()
	}, icebath.FollowOptions{})
	r.watchers = append(r.watchers, stf.Stop)

	// 5. Saved remote server watcher (when local, reflects server.json changes; when remote, local Saved() stays authoritative)
	rf := cli.FollowSavedServer(r.ctx, &remotev1.GetRequest{}, func(resp *remotev1.GetResponse) {
		r.mu.Lock()
		if r.shell.Local {
			r.shell.SavedServer = resp.GetAddress()
		} else if r.localDir != "" {
			if saved, err := icebath.Saved(r.localDir, r.localProf); err == nil {
				r.shell.SavedServer = icebath.Redacted(saved)
			}
		}
		r.publishShellLocked()
		r.mu.Unlock()
	}, icebath.FollowOptions{})
	r.watchers = append(r.watchers, rf.Stop)

	// 6. Client-answered prompt streams (Sudo, Skill Secrets, MCP Connections) — atomic pointers prevent callback/assignment race
	var sudoPtr atomic.Pointer[icebath.SudoFollower]
	sudoF := cli.FollowSudo(r.ctx, &terminalv1.SudoAsksRequest{}, func(*terminalv1.SudoAsksResponse) {
		if f := sudoPtr.Load(); f != nil {
			r.Prompts.SetSudos(f.Pending())
		}
	}, icebath.FollowOptions{})
	sudoPtr.Store(sudoF)
	r.watchers = append(r.watchers, sudoF.Stop)

	var secPtr atomic.Pointer[icebath.SecretsFollower]
	secF := cli.FollowSecrets(r.ctx, &skillsv1.SecretsRequest{}, func(*skillsv1.SecretsResponse) {
		if f := secPtr.Load(); f != nil {
			r.Prompts.SetSecrets(f.Pending())
		}
	}, icebath.FollowOptions{})
	secPtr.Store(secF)
	r.watchers = append(r.watchers, secF.Stop)

	var connPtr atomic.Pointer[icebath.ConnectionsFollower]
	connF := cli.FollowConnections(r.ctx, &mcpv1.WatchRequest{}, func(*mcpv1.Operation, bool) {
		if f := connPtr.Load(); f != nil {
			r.Prompts.SetConnections(f.Open())
		}
	}, icebath.FollowOptions{})
	connPtr.Store(connF)
	r.watchers = append(r.watchers, connF.Stop)

	// Initial async hydration: sessions + slash commands + primary provider/model + voice/wake auto-detect
	go func() {
		r.RefreshSessions()
		r.RefreshSlashCommands()
		r.RefreshProviders()
		r.RefreshVoice()
	}()
}

func (r *Runtime) onClientEvent(ev icebath.Event) {
	r.mu.Lock()
	switch ev.Kind {
	case icebath.EventJoined:
		r.shell.Connected = true
		r.shell.Local = ev.Reach.Local || r.srv != nil
		r.shell.ServerAddress = ev.Reach.Server
		r.shell.ServerName = shortServerName(ev.Reach)
		r.shell.ReachFell = ev.Reach.Fell
		r.shell.ReachAnswers = ev.Reach.Answers
		if ev.Profile != "" {
			r.shell.Profile = ev.Profile
			if r.shell.Local {
				r.localProf = ev.Profile
			}
		}
		if r.localDir != "" {
			if saved, err := icebath.Saved(r.localDir, r.localProf); err == nil {
				r.shell.SavedServer = icebath.Redacted(saved)
			}
		}
		if ev.Hello != nil {
			for _, f := range ev.Hello.Features {
				if f == icebath.DeviceBridge {
					r.shell.DeviceOffered = true
				}
			}
		}
	case icebath.EventProfile:
		if ev.Profile != "" {
			r.shell.Profile = ev.Profile
			if r.shell.Local {
				r.localProf = ev.Profile
			}
		}
	case icebath.EventFell:
		r.shell.ReachFell = ev.Reach.Fell
		r.shell.ReachAnswers = ev.Reach.Answers
		r.shell.Notice = "Fell back from saved server: " + ev.Reach.Why
	case icebath.EventAnswers:
		r.shell.ReachFell = ev.Reach.Fell
		r.shell.ReachAnswers = true
		r.shell.Notice = "Saved server is reachable again."
	case icebath.EventHostLeft:
		r.shell.Notice = "Server host left; reconnecting..."
	case icebath.EventRefused:
		if ev.Err != nil {
			r.shell.Notice = ev.Err.Error()
		}
	}
	r.publishShellLocked()
	r.mu.Unlock()
	if ev.Kind == icebath.EventJoined || ev.Kind == icebath.EventProfile {
		go r.RefreshVoice()
	}
}

func (r *Runtime) onServerEvent(ev icebath.Event) {
	if ev.Kind == icebath.EventNotice && ev.Text != "" {
		r.mu.Lock()
		r.shell.Notice = ev.Text
		r.publishShellLocked()
		r.mu.Unlock()
	}
}

func (r *Runtime) publishShellLocked() {
	r.shell.Rev = r.shellRev.Add(1)
	cp := r.shell
	cp.Sessions = append([]*sessionsv1.Session(nil), r.shell.Sessions...)
	cp.SlashCommands = append([]*slashv1.Command(nil), r.shell.SlashCommands...)
	r.ShellStore.Set(cp)
}

func (r *Runtime) publishSessionLocked() {
	r.session.Rev = r.sessRev.Add(1)
	r.SessionStore.Set(r.session)
}

// Client returns the active *icebath.Client (nil when offline).
func (r *Runtime) Client() *icebath.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cli
}

// Services returns all 88 ConnectRPC v2 service clients.
func (r *Runtime) Services() *Services {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.svcs
}

// Ctx returns the runtime lifecycle context.
func (r *Runtime) Ctx() context.Context { return r.ctx }

// CWD returns the current working directory.
func (r *Runtime) CWD() string { return r.cwd }

// DeviceMode returns the current local Device Bridge mode ("off", "ask", "always").
func (r *Runtime) DeviceMode() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cli != nil {
		return r.cli.DeviceMode()
	}
	return r.shell.DeviceMode
}

// SetDeviceMode updates this computer's local Device Bridge mode (stored strictly in local device.json).
func (r *Runtime) SetDeviceMode(mode string) error {
	r.mu.Lock()
	cli := r.cli
	r.mu.Unlock()
	if cli != nil {
		if err := cli.SetDeviceMode(mode); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.shell.DeviceMode = mode
	r.publishShellLocked()
	r.mu.Unlock()
	return nil
}

// SetActionHandler registers the callback invoked when a slash command returns a UiAction.
func (r *Runtime) SetActionHandler(fn func(*slashv1.UiAction)) {
	r.mu.Lock()
	r.onAction = fn
	r.mu.Unlock()
}

// SaveRemoteServer writes or clears the LOCAL laptop's per-profile server.json (never accidentally
// editing a remote host's server.json), allowing icebath.Connect's watcher to transition cleanly.
func (r *Runtime) SaveRemoteServer(ctx context.Context, rawAddr, password string) (string, error) {
	r.mu.Lock()
	cli := r.cli
	dir := r.localDir
	prof := r.localProf
	if prof == "" {
		prof = r.shell.Profile
	}
	if prof == "" {
		prof = "default"
	}
	r.mu.Unlock()

	addr := strings.TrimSpace(rawAddr)
	if addr != "" {
		var err error
		addr, err = icebath.Normalize(addr, strings.TrimSpace(password))
		if err != nil {
			return "", err
		}
	}
	if cli != nil {
		blk, err := cli.SwitchBlock(ctx, prof, addr)
		if err != nil {
			return "", err
		}
		if msg := blk.Summary("switch servers"); msg != "" {
			return "", fmt.Errorf("%s", msg)
		}
	}
	if dir == "" {
		if h, err := icebath.Home(); err == nil {
			dir = h
		}
	}
	if err := icebath.Save(dir, prof, addr); err != nil {
		return "", err
	}
	redacted := ""
	if addr != "" {
		redacted = icebath.Redacted(addr)
	}
	r.mu.Lock()
	r.shell.SavedServer = redacted
	r.publishShellLocked()
	r.mu.Unlock()
	return redacted, nil
}

// SwitchProfile switches profiles safely across both local and remote server connections:
// local connections use cli.Switch (which also hops per-profile saved remote servers);
// remote connections validate via ProfileService.Switch and update the active remote profile via cli.Use.
func (r *Runtime) SwitchProfile(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("profile name is required")
	}
	r.mu.Lock()
	cli := r.cli
	svcs := r.svcs
	isLocal := r.shell.Local
	r.mu.Unlock()
	if cli == nil {
		return fmt.Errorf("not connected to icebath-server")
	}
	if isLocal {
		blk, err := cli.SwitchBlock(ctx, name, "")
		if err != nil {
			return err
		}
		if msg := blk.Summary("switch profiles"); msg != "" {
			return fmt.Errorf("%s", msg)
		}
		if err := cli.Switch(ctx, name); err != nil {
			return err
		}
	} else {
		if svcs != nil && svcs.Profiles != nil {
			if _, err := svcs.Profiles.Switch(ctx, &profilev1.SwitchRequest{Name: name}); err != nil {
				return err
			}
		}
		cli.Use(name)
	}
	r.mu.Lock()
	r.shell.Profile = name
	if isLocal {
		r.localProf = name
	}
	r.publishShellLocked()
	r.mu.Unlock()
	r.OpenSession("")
	go func() {
		r.RefreshSessions()
		r.RefreshSlashCommands()
		r.RefreshProviders()
		r.RefreshVoice()
	}()
	return nil
}

// ActiveSessionID returns the currently open session ID, if any.
func (r *Runtime) ActiveSessionID() string {
	return r.SessionStore.Get().SessionID
}

// RefreshVoice queries voice/wake-word availability and arms wake-word auto-detect when enabled.
func (r *Runtime) RefreshVoice() {
	r.mu.Lock()
	cli := r.cli
	svcs := r.svcs
	prof := r.shell.Profile
	r.mu.Unlock()
	if cli == nil || svcs == nil {
		return
	}
	r.Voice.SyncStatus(r.ctx, cli, svcs, prof, r.ActiveSessionID)
}

// RefreshSessions reloads the profile's session tree (including archived sessions for filtering) from SessionService.List.
func (r *Runtime) RefreshSessions() {
	svcs := r.Services()
	if svcs == nil || svcs.Sessions == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	resp, err := svcs.Sessions.List(ctx, &sessionsv1.ListRequest{
		Filter: &sessionsv1.Filter{Tree: true, IncludeArchived: true, Limit: 80},
	})
	if err != nil {
		return
	}
	r.mu.Lock()
	r.shell.Sessions = resp.GetSessions()
	r.publishShellLocked()
	r.mu.Unlock()
}

// RefreshSlashCommands loads available server slash commands for completion and Ctrl+K.
func (r *Runtime) RefreshSlashCommands() {
	svcs := r.Services()
	if svcs == nil || svcs.Slash == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	resp, err := svcs.Slash.List(ctx, &slashv1.ListRequest{
		Surface: icebath.KindTUI,
		Folder:  r.cwd,
	})
	if err != nil {
		return
	}
	r.mu.Lock()
	r.shell.SlashCommands = resp.GetCommands()
	r.publishShellLocked()
	r.mu.Unlock()
}

// RefreshProviders hydrates the active profile's primary provider and model for the composer status.
func (r *Runtime) RefreshProviders() {
	svcs := r.Services()
	if svcs == nil || svcs.Providers == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	resp, err := svcs.Providers.List(ctx, &providerv1.ListRequest{})
	if err != nil {
		return
	}
	r.mu.Lock()
	r.shell.PrimaryProvider = resp.GetPrimaryProvider()
	r.shell.PrimaryModel = resp.GetPrimaryModel()
	r.publishShellLocked()
	r.mu.Unlock()
}

// OpenSession starts following a session via Client.FollowSession and BrowserService.Codes.
func (r *Runtime) OpenSession(sessionID string) {
	r.mu.Lock()
	if r.sessFollow != nil {
		r.sessFollow.Stop()
		r.sessFollow = nil
	}
	if r.codesFollow != nil {
		r.codesFollow.Stop()
		r.codesFollow = nil
	}
	cli := r.cli
	if sessionID == "" {
		r.session = SessionSnapshot{}
		r.publishSessionLocked()
		r.mu.Unlock()
		r.Prompts.SetSessionPrompts("", nil, nil)
		r.Prompts.SetCodes(nil)
		if r.presence != nil {
			r.presence.Report(icebath.Activity{})
		}
		return
	}
	r.session = SessionSnapshot{SessionID: sessionID}
	r.publishSessionLocked()
	r.mu.Unlock()

	if r.presence != nil {
		r.presence.Report(icebath.Activity{Sessions: []string{sessionID}})
	}
	if cli == nil {
		return
	}

	var sessPtr atomic.Pointer[icebath.SessionFollower]
	f := cli.FollowSession(r.ctx, sessionID, icebath.SessionOptions{
		Events: func(ev icebath.SessionEvent) {
			if sf := sessPtr.Load(); sf != nil {
				tr := sf.Transcript()
				r.syncTranscript(ev.Session, tr)
			}
		},
	})
	sessPtr.Store(f)

	var codesPtr atomic.Pointer[icebath.CodesFollower]
	cf := cli.FollowCodes(r.ctx, &browserv1.CodesRequest{Session: sessionID}, func(*browserv1.CodeAsk) {
		if c := codesPtr.Load(); c != nil {
			r.Prompts.SetCodes(c.Pending())
		}
	}, icebath.FollowOptions{})
	codesPtr.Store(cf)

	r.mu.Lock()
	r.sessFollow = f
	r.codesFollow = cf
	r.mu.Unlock()
}

func (r *Runtime) syncTranscript(sessionID string, tr *icebath.Transcript) {
	if tr == nil {
		return
	}
	st := tr.State()
	draftText, draftReason := tr.Draft()
	activeTools := len(tr.Progress())
	runningSubs := 0
	for _, s := range tr.Subagents() {
		switch s.GetStatus() {
		case "", "running", "queued":
			runningSubs++
		}
	}
	r.mu.Lock()
	r.session.SessionID = sessionID
	r.session.Transcript = tr
	r.session.Title = tr.Title()
	r.session.Busy = tr.Busy()
	r.session.Live = tr.Live()
	r.session.Activity = tr.Activity()
	r.session.DraftTextLen = len(draftText)
	r.session.DraftReasonLen = len(draftReason)
	r.session.ActiveTools = activeTools
	r.session.RunningSubagents = runningSubs
	r.session.ActivityPulse++
	r.session.LastActivityAt = time.Now()
	if st != nil {
		r.session.Model = st.GetModel()
		r.session.Provider = st.GetProvider()
		r.session.Effort = st.GetReasoningEffort()
		r.session.Speed = st.GetSpeed()
		r.session.Yolo = st.GetYolo()
		r.session.BusyMode = st.GetBusyInputMode()
		r.session.ContextUse = st.GetContextUsed()
		r.session.ContextMax = st.GetContextMax()
		r.session.CostUSD = st.GetCost()
	}
	r.publishSessionLocked()
	r.mu.Unlock()

	r.Prompts.SetSessionPrompts(sessionID, tr.Approvals(), tr.Questions())
}

// Send submits user text (prompt, slash command, or both) through AgentService.Send.
func (r *Runtime) Send(ctx context.Context, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	svcs := r.Services()
	cli := r.Client()
	if svcs == nil || svcs.Agent == nil || cli == nil {
		return fmt.Errorf("not connected to icebath-server")
	}

	r.mu.Lock()
	sid := r.session.SessionID
	r.mu.Unlock()

	req := &agentv1.SendRequest{
		SessionId: sid,
		Text:      text,
		Surface:   icebath.KindTUI,
		RequestId: fmt.Sprintf("tui-%d", time.Now().UnixNano()),
	}
	if sid == "" {
		req.Start = &agentv1.NewSession{Directory: r.cwd}
		if env, err := cli.Environment(ctx, ""); err == nil && env != nil {
			env.Send(req)
		}
	}

	resp, err := svcs.Agent.Send(ctx, req)
	if err != nil {
		r.mu.Lock()
		r.session.ErrorText = DescribeError(err).Message
		r.publishSessionLocked()
		r.mu.Unlock()
		return err
	}

	if newID := resp.GetSessionId(); newID != "" && newID != sid {
		r.OpenSession(newID)
		go r.RefreshSessions()
	}
	if act := resp.GetUiAction(); act != nil {
		r.mu.Lock()
		fn := r.onAction
		r.mu.Unlock()
		if fn != nil {
			fn(act)
		}
	}
	return nil
}

// Stop cancels the running reply in the active session via AgentService.Stop.
func (r *Runtime) Stop(ctx context.Context) error {
	svcs := r.Services()
	if svcs == nil || svcs.Agent == nil {
		return nil
	}
	sid := r.SessionStore.Get().SessionID
	if sid == "" {
		return nil
	}
	_, err := svcs.Agent.Stop(ctx, &agentv1.StopRequest{SessionId: sid})
	return err
}

// Parting queries AgentService.Parting to check whether active work would be interrupted by quitting.
func (r *Runtime) Parting(ctx context.Context) (*agentv1.PartingResponse, error) {
	svcs := r.Services()
	if svcs == nil || svcs.Agent == nil {
		return nil, nil
	}
	return svcs.Agent.Parting(ctx, &agentv1.PartingRequest{})
}

// Close gracefully stops followers, calls AgentService.Depart, and closes Client (+ private test Server).
func (r *Runtime) Close() {
	r.Voice.Stop()

	r.mu.Lock()
	if r.sessFollow != nil {
		r.sessFollow.Stop()
		r.sessFollow = nil
	}
	if r.codesFollow != nil {
		r.codesFollow.Stop()
		r.codesFollow = nil
	}
	for _, stop := range r.watchers {
		stop()
	}
	r.watchers = nil
	cli := r.cli
	srv := r.srv
	svcs := r.svcs
	r.mu.Unlock()

	if svcs != nil && svcs.Agent != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = svcs.Agent.Depart(ctx, &agentv1.DepartRequest{Reason: "quit"})
		cancel()
	}
	r.cancel()
	if cli != nil {
		_ = cli.Close()
	}
	if srv != nil {
		_ = srv.Stop()
	}
}

// SeedShellFixture updates shell snapshot for deterministic visual verification.
func (r *Runtime) SeedShellFixture(fn func(*ShellSnapshot)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(&r.shell)
	r.publishShellLocked()
}

// SeedSessionFixture updates session snapshot for deterministic visual verification.
func (r *Runtime) SeedSessionFixture(fn func(*SessionSnapshot)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(&r.session)
	r.publishSessionLocked()
}
