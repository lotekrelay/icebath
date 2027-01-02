package settings

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	languagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
	"github.com/lotekrelay/icebath/v3/internal/tui/views"
)

type leafAuxData struct {
	Profiles      *profilev1.ListResponse
	Backups       *backupv1.ArchivesResponse
	Programs      []*packagesv1.Program
	UpdateOffer   *updatev1.Offer
	MigrateSrcs   []*migratev1.Source
	Languages     *languagesv1.ListResponse
	SignIns       []*signinv1.SignIn
	ShellPath     *shellpathv1.ReportResponse
	ShellPathErr  string
	MicCount      int
	SpkCount      int
}

type leafModalCallbacks struct {
	OpenLanguage  func()
	OpenLibrary   func(tab string)
	OpenShellPath func()
	OpenUninstall func()
	OpenArchive   func(action engines.ArchiveAction, target string)
	OpenRaw       func(kind string)
}

func useLeafAuxLoader(c *state.Ctx, r *rt.Runtime, leafKey string, shell rt.ShellSnapshot) (leafAuxData, func()) {
	storeRef := state.UseRef(c, state.NewStore(leafAuxData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	update := func(fn func(*leafAuxData)) {
		muRef.Current.Lock()
		cp := storeRef.Current.Get()
		fn(&cp)
		storeRef.Current.Set(cp)
		muRef.Current.Unlock()
	}

	load := func() {
		svcs := r.Services()
		if svcs == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
			defer cancel()
			switch leafKey {
			case "general.preferences":
				if svcs.Language != nil {
					if resp, err := svcs.Language.List(bg, &languagesv1.ListRequest{}); err == nil {
						update(func(d *leafAuxData) { d.Languages = resp })
					}
				}
			case "general.voice":
				mics, _ := icebath.Microphones()
				spks, _ := icebath.Speakers()
				update(func(d *leafAuxData) { d.MicCount = len(mics); d.SpkCount = len(spks) })
			case "security.profiles":
				if svcs.Profiles != nil {
					if resp, err := svcs.Profiles.List(bg, &profilev1.ListRequest{}); err == nil {
						update(func(d *leafAuxData) { d.Profiles = resp })
					}
				}
			case "security.credentials":
				if svcs.SignIn != nil {
					if resp, err := svcs.SignIn.List(bg, &signinv1.ListRequest{}); err == nil {
						update(func(d *leafAuxData) { d.SignIns = resp.GetSignIns() })
					}
				}
			case "data.backups":
				if svcs.Backup != nil {
					if resp, err := svcs.Backup.Archives(bg, &backupv1.ArchivesRequest{}); err == nil {
						update(func(d *leafAuxData) { d.Backups = resp })
					}
				}
			case "data.migration":
				if svcs.Migrate != nil {
					if resp, err := svcs.Migrate.Sources(bg, &migratev1.SourcesRequest{}); err == nil {
						update(func(d *leafAuxData) { d.MigrateSrcs = resp.GetSources() })
					}
				}
			case "system.packages":
				if svcs.Packages != nil {
					if resp, err := svcs.Packages.List(bg, &packagesv1.ListRequest{}); err == nil {
						update(func(d *leafAuxData) { d.Programs = resp.GetPrograms() })
					}
				}
				if svcs.ShellPath != nil {
					resp, err := svcs.ShellPath.Report(bg, &shellpathv1.ReportRequest{})
					update(func(d *leafAuxData) {
						d.ShellPath = resp
						if err != nil {
							d.ShellPathErr = rt.DescribeError(err).Message
						} else {
							d.ShellPathErr = ""
						}
					})
				}
			case "system.updates":
				if svcs.Update != nil {
					if resp, err := svcs.Update.Check(bg, &updatev1.CheckRequest{}); err == nil {
						update(func(d *leafAuxData) { d.UpdateOffer = resp.GetOffer() })
					}
				}
			}
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		load()
		return nil
	}, state.On(r, leafKey, shell.Profile, shell.Connected))

	return data, load
}

// renderLeafWorkflow renders Part (2) — the domain Items / Actions / InlineWorkflow section —
// for every one of the 37 canonical Settings leaves (TUI_SPEC.md Section 5).
func renderLeafWorkflow(
	c *state.Ctx,
	t style.Theme,
	p ViewProps,
	leaf Leaf,
	aux leafAuxData,
	reloadAux func(),
	cfg configEngine,
	modals leafModalCallbacks,
	newProfName string,
	setNewProfName func(string),
	activeTab string,
	setActiveTab func(string),
	tabRev uint64,
	doctorLive bool,
	setDoctorLive func(bool),
) element.Node {
	compact := p.Viewport.W < kit.WideFrom
	shell := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)
	voiceSnap := state.Use(c, p.Runtime.Voice.Store)
	themeCtrl := state.Use(c, theme.Control)

	tabBar := func(id string, labels []string) element.Node {
		if len(labels) == 0 {
			return nil
		}
		opts := make([]kit.SegmentOption, 0, len(labels))
		for _, lbl := range labels {
			val := strings.ToLower(lbl)
			opts = append(opts, kit.SegmentOption{ID: id + "-" + val, Label: lbl, Value: val})
		}
		cur := strings.ToLower(strings.TrimSpace(activeTab))
		if cur == "" {
			cur = strings.ToLower(labels[0])
		}
		return kit.SegmentedBar(id, opts, cur, setActiveTab)
	}

	switch leaf.Key() {
	// ---------------- GENERAL ----------------
	case "general.preferences":
		var nodes []element.Node
		// Appearance card (theme preset + dark/light variant)
		if themeCtrl.Registry != nil && themeCtrl.Apply != nil {
			spec, variant := themeCtrl.Active()
			presets := themeCtrl.Registry.List()
			presetOpts := make([]component.Choice[string], 0, len(presets))
			for _, pr := range presets {
				presetOpts = append(presetOpts, component.Choice[string]{
					Item:  component.Item{Label: cmp.Or(pr.Name, pr.ID)},
					Value: pr.ID,
				})
			}
			varRows := []element.Node{
				component.ItemRow(component.ItemRowProps{
					Props: component.Props{ID: "pref-theme-row", Width: style.Full},
					Item:  component.Item{Label: "Theme", Description: "Visual color palette for the terminal interface"},
					Trailing: component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "pref-theme-select", MinWidth: style.Cells(18)},
							Value: state.Bind(spec.ID, func(next string) { themeCtrl.Apply(next, variant) }),
						},
						Choices: component.Choices[string]{Options: presetOpts},
					}),
				}),
			}
			if spec.HasBoth() {
				varRows = append(varRows, component.ItemRow(component.ItemRowProps{
					Props: component.Props{ID: "pref-variant-row", Width: style.Full},
					Item:  component.Item{Label: "Color mode", Description: "Dark, Light, or follow terminal"},
					Trailing: kit.SegmentedBar("pref-variant", []kit.SegmentOption{
						{ID: "pref-var-dark", Label: "Dark", Value: string(theme.VariantDark)},
						{ID: "pref-var-light", Label: "Light", Value: string(theme.VariantLight)},
					}, string(variant), func(v string) { themeCtrl.Apply(spec.ID, theme.Variant(v)) }),
				}))
			}
			nodes = append(nodes, kit.GroupCard(t, "Appearance", "", nil, varRows...))
		}
		// Language card
		langName := "Auto"
		if aux.Languages != nil {
			if activeLang := cmp.Or(aux.Languages.GetChosen(), aux.Languages.GetSpeaking()); activeLang != "" {
				langName = activeLang
			}
		}
		var reloadEnvBtn element.Node
		if svcs := p.Runtime.Services(); svcs != nil && svcs.Agent != nil {
			reloadEnvBtn = kit.SecondaryBtn("pref-reload-env", "Reload env", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Agent.ReloadEnv(bg, &agentv1.ReloadEnvRequest{}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Reloaded environment variables")
					}
				}()
			})
		}
		nodes = append(nodes, kit.GroupCard(t, "Language", "", reloadEnvBtn,
			component.ItemRow(component.ItemRowProps{
				Props: component.Props{ID: "pref-language-row", Width: style.Full},
				Item:  component.Item{Label: "Interface language", Description: "Active language: " + langName},
				Trailing: kit.SecondaryBtn("pref-open-language", "Choose", style.ToneAuto, modals.OpenLanguage),
			}),
		))
		// Client-local Keybindings editor
		nodes = append(nodes, KeybindingsPanel(KeybindingsPanelProps{OnNotice: p.OnNotice}))
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)

	case "general.defaults":
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			engines.PromptSizePanel(engines.PromptSizePanelProps{Runtime: p.Runtime}),
			kit.GroupCard(t, "Quick commands", "Reusable slash shortcuts for this profile", nil,
				component.ItemRow(component.ItemRowProps{
					Props:    component.Props{ID: "defaults-quick-cmds-row", Width: style.Full},
					Item:     component.Item{Label: "Quick commands", Description: "Create or edit custom slash command shortcuts"},
					Trailing: kit.SecondaryBtn("defaults-open-quick-cmds", "Manage", style.ToneAuto, func() { modals.OpenLibrary(engines.LibraryCommands) }),
				}),
			),
		)

	case "general.voice":
		var toggleBtn element.Node
		if voiceSnap.Active {
			toggleBtn = kit.SecondaryBtn("voice-stop-settings", "Stop voice", style.Danger, func() {
				_ = p.Runtime.Voice.Toggle(p.Runtime.Ctx(), p.Runtime.Client(), shell.Profile, sess.SessionID)
			})
		} else {
			toggleBtn = kit.PrimaryBtn("voice-start-settings", "Start voice", style.Primary, func() {
				if err := p.Runtime.Voice.Toggle(p.Runtime.Ctx(), p.Runtime.Client(), shell.Profile, sess.SessionID); err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
			})
		}
		vKey := cmp.Or(keys.Hint(c, keys.CmdVoice), "the voice shortcut")
		hwHint := fmt.Sprintf("Press %s to toggle hands-free voice.", vKey)
		if voiceSnap.WakeArmed && voiceSnap.WakePhrase != "" {
			hwHint = fmt.Sprintf("Wake word armed for %q.", voiceSnap.WakePhrase)
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			kit.GroupCard(t, "Audio devices", "", toggleBtn,
				kit.ListRow(t, "Local hardware", kit.Plural(aux.MicCount, "microphone", "microphones")+" · "+kit.Plural(aux.SpkCount, "speaker", "speakers"), hwHint, nil),
			),
			engines.VoicePanel(engines.VoicePanelProps{
				Runtime:        p.Runtime,
				InitialSection: p.Route.Argument,
				NavSeq:         p.Route.NavSeq,
				OnNavigate:     p.OnNavigate,
				OnNotice:       p.OnNotice,
				OnChanged:      cfg.Reload,
			}),
		)

	case "general.setup":
		return engines.SetupPanel(engines.SetupPanelProps{
			Runtime:    p.Runtime,
			Compact:    compact,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})

	// ---------------- SECURITY ----------------
	case "security.profiles":
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			engines.ProfilesPanel(engines.ProfilesPanelProps{
				Runtime:   p.Runtime,
				Profiles:  aux.Profiles,
				Compact:   compact,
				NewName:   newProfName,
				OnNewName: setNewProfName,
				OnArchive: modals.OpenArchive,
				OnReload:  reloadAux,
				OnNotice:  p.OnNotice,
			}),
			kit.GroupCard(t, "Personalities", "System personas and SOUL.md presets", nil,
				component.ItemRow(component.ItemRowProps{
					Props:    component.Props{ID: "profiles-personalities-row", Width: style.Full},
					Item:     component.Item{Label: "Personalities", Description: "Create or switch profile personalities"},
					Trailing: kit.SecondaryBtn("profiles-open-personalities", "Manage", style.ToneAuto, func() { modals.OpenLibrary(engines.LibraryPersonalities) }),
				}),
			),
		)

	case "security.credentials":
		var signInRows []element.Node
		svcs := p.Runtime.Services()
		for i, acc := range aux.SignIns {
			a := acc
			if a == nil || (!a.GetSignsOut() && strings.TrimSpace(a.GetIdentity()) == "") {
				continue
			}
			subj := a.GetSubject()
			label := cmp.Or(a.GetTitle(), subj.GetName(), subj.GetKind())
			sub := cmp.Or(strings.TrimSpace(a.GetIdentity()), strings.TrimSpace(a.GetDetail()), strings.TrimSpace(a.GetAbout()))
			if acct := strings.TrimSpace(subj.GetAccount()); acct != "" && acct != sub {
				sub = cmp.Or(acct+" · "+sub, acct)
			}
			var acts []element.Node
			if svcs != nil && svcs.SignIn != nil && a.GetSignsOut() {
				acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("cred-signout-%d", i), "Sign out", style.Danger, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						if _, err := svcs.SignIn.SignOut(bg, &signinv1.SignOutRequest{
							Subject: subj,
						}); err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						if p.OnNotice != nil {
							p.OnNotice("Signed out of " + label)
						}
						reloadAux()
					}()
				}))
			}
			signInRows = append(signInRows, component.ItemRow(component.ItemRowProps{
				Props:    component.Props{ID: fmt.Sprintf("cred-signin-%d", i), Width: style.Full},
				Item:     component.Item{Label: label, Description: sub},
				Trailing: component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, acts...),
			}))
		}
		var signInsCard element.Node
		if len(signInRows) > 0 {
			signInsCard = kit.GroupCard(t, "Active sign-ins", "", nil, signInRows...)
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			signInsCard,
			views.SecurityView(views.SecurityViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "secrets",
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
			}),
		)

	case "security.vault":
		return views.SecurityView(views.SecurityViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "vault",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
		})

	case "security.approvals":
		return views.SecurityView(views.SecurityViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "approvals",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
		})

	case "security.sandbox":
		return views.ToolsView(views.ToolsViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "sandbox",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
		})

	case "security.egress":
		return views.SecurityView(views.SecurityViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "egress",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
		})

	case "security.audit":
		sec := "security"
		if strings.EqualFold(activeTab, "guardrails") || strings.EqualFold(p.Route.Tab, "guidance") {
			sec = "guidance"
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("audit-tabs", leaf.Tabs),
			views.SecurityView(views.SecurityViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: sec,
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
			}),
		)

	// ---------------- INTEGRATIONS ----------------
	case "integrations.providers":
		curTab := strings.ToLower(cmp.Or(activeTab, p.Route.Tab, "providers"))
		var body element.Node
		switch curTab {
		case "aliases":
			body = kit.GroupCard(t, "Model aliases", "Shorthand aliases mapped to provider models", nil,
				component.ItemRow(component.ItemRowProps{
					Props:    component.Props{ID: "providers-aliases-row", Width: style.Full},
					Item:     component.Item{Label: "Model aliases", Description: "Add, edit, or remove reusable model aliases"},
					Trailing: kit.SecondaryBtn("providers-open-aliases", "Manage", style.ToneAuto, func() { modals.OpenLibrary(engines.LibraryAliases) }),
				}),
			)
		case "local":
			body = views.ModelsView(views.ModelsViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "local",
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq + tabRev,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
			})
		case "bridges":
			body = views.ModelsView(views.ModelsViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "agents",
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq + tabRev,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
			})
		default:
			body = views.ModelsView(views.ModelsViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "providers",
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq + tabRev,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
			})
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("providers-tabs", leaf.Tabs),
			body,
		)

	case "integrations.channels":
		curTab := strings.ToLower(cmp.Or(activeTab, p.Route.Tab, "channels"))
		sec := "chatapps"
		if curTab == "pairing" {
			sec = "pairing"
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("channels-tabs", leaf.Tabs),
			views.RoomsView(views.RoomsViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: sec,
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
			}),
		)

	case "integrations.meetings":
		var openLive element.Node
		if p.OnNavigate != nil {
			openLive = kit.PlainBtn("meetings-open-live", "Open live meetings →", t.Primary, false, func() {
				p.OnNavigate(nav.CanvasRoute(nav.ViewConversations, "meetings", "", "meet", ""))
			})
		}
		return kit.GroupCard(t, "Meeting pipelines", "Google Meet, Microsoft Teams, and calendar summary configuration", openLive,
			views.IntegrationsView(views.IntegrationsViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "teams",
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
			}),
		)

	case "integrations.relays":
		return views.IntegrationsView(views.IntegrationsViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "relay",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
		})

	case "integrations.peers":
		return views.IntegrationsView(views.IntegrationsViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "peers",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
		})

	case "integrations.search":
		return views.IntegrationsView(views.IntegrationsViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "web",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
		})

	case "integrations.media":
		curTab := strings.ToLower(cmp.Or(activeTab, p.Route.Tab, "images"))
		sec := "media"
		target := p.Route.Target
		if curTab == "playback" {
			sec = "spotify"
		} else if curTab == "videos" {
			target = "videos"
		} else {
			target = "images"
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("media-tabs", leaf.Tabs),
			views.IntegrationsView(views.IntegrationsViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: sec,
				Argument: p.Route.Argument, Target: target, NavSeq: p.Route.NavSeq,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
			}),
		)

	// ---------------- EXTENSIONS ----------------
	case "extensions.tools":
		curTab := strings.ToLower(cmp.Or(activeTab, p.Route.Tab, "groups"))
		sec := "tools"
		if curTab == "access" || curTab == "places" {
			sec = "places"
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("tools-tabs", leaf.Tabs),
			views.ToolsView(views.ToolsViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: sec,
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
			}),
		)

	case "extensions.mcp":
		return views.ToolsView(views.ToolsViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "mcp",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
		})

	case "extensions.lsp":
		return views.ToolsView(views.ToolsViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "lsp",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
		})

	case "extensions.browser":
		return views.IntegrationsView(views.IntegrationsViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "browser",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
		})

	case "extensions.desktop":
		return views.IntegrationsView(views.IntegrationsViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "computer",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
		})

	case "extensions.skills":
		curTab := strings.ToLower(cmp.Or(activeTab, p.Route.Tab, "skills"))
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("skills-tabs", leaf.Tabs),
			views.CapabilitiesView(views.CapabilitiesViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: curTab,
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn,
				OnOpenWidget: p.OnOpenWidget, OnNotice: p.OnNotice,
			}),
		)

	case "extensions.hooks":
		curTab := strings.ToLower(cmp.Or(activeTab, p.Route.Tab, "hooks"))
		var body element.Node
		if curTab == "relays" || curTab == "nemo" {
			body = views.IntegrationsView(views.IntegrationsViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "relay",
				Argument: p.Route.Argument, Target: "nemorelay", NavSeq: p.Route.NavSeq,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
			})
		} else {
			body = views.CapabilitiesView(views.CapabilitiesViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "hooks",
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn,
				OnOpenWidget: p.OnOpenWidget, OnNotice: p.OnNotice,
			})
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("hooks-tabs", leaf.Tabs),
			body,
		)

	case "extensions.plugins":
		return views.CapabilitiesView(views.CapabilitiesViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "extensions",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn,
			OnOpenWidget: p.OnOpenWidget, OnNotice: p.OnNotice,
		})

	// ---------------- DATA ----------------
	case "data.memory":
		curTab := strings.ToLower(cmp.Or(activeTab, p.Route.Tab, "memory"))
		sec := "memory"
		if curTab == "timeline" || curTab == "journey" {
			sec = "journey"
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("memory-tabs", leaf.Tabs),
			views.CapabilitiesView(views.CapabilitiesViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: sec,
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn,
				OnOpenWidget: p.OnOpenWidget, OnNotice: p.OnNotice,
			}),
		)

	case "data.storage":
		curTab := strings.ToLower(cmp.Or(activeTab, p.Route.Tab, "store"))
		sec := "storage"
		switch curTab {
		case "cleanup":
			sec = "cleanup"
		case "trajectories", "trajectory":
			sec = "trajectory"
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("storage-tabs", leaf.Tabs),
			views.ConsoleView(views.ConsoleViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: sec,
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
			}),
		)

	case "data.backups":
		return engines.BackupsPanel(engines.BackupsPanelProps{
			Runtime:   p.Runtime,
			Backups:   aux.Backups,
			Compact:   compact,
			OnArchive: modals.OpenArchive,
			OnReload:  reloadAux,
			OnNotice:  p.OnNotice,
		})

	case "data.migration":
		return engines.MigratePanel(engines.MigratePanelProps{
			Runtime:  p.Runtime,
			Sources:  aux.MigrateSrcs,
			Compact:  compact,
			OnReload: reloadAux,
			OnNotice: p.OnNotice,
		})

	case "data.usage":
		return views.ModelsView(views.ModelsViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "usage",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			RefreshRev: p.RefreshRev, Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnSignIn: p.OnSignIn, OnNotice: p.OnNotice,
		})

	// ---------------- SYSTEM ----------------
	case "system.server":
		devMode := strings.ToLower(strings.TrimSpace(shell.DeviceMode))
		if devMode == "" {
			devMode = icebath.DeviceOff
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			engines.WebClientPanel(engines.WebClientPanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}),
			engines.ServerPanel(engines.ServerPanelProps{Runtime: p.Runtime, HideWebClient: true, Compact: true, OnNotice: p.OnNotice}),
			engines.RemoteAccessPanel(engines.RemoteAccessPanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}),
			engines.ServicePanel(engines.ServicePanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}),
			kit.GroupCard(t, "Device bridge", "Allow this computer to handle local tool requests for remote servers", nil,
				component.ItemRow(component.ItemRowProps{
					Props: component.Props{ID: "server-device-bridge-row", Width: style.Full},
					Item:  component.Item{Label: "Bridge mode", Description: "Stored locally on this computer"},
					Trailing: kit.SegmentedBar("server-device-mode", []kit.SegmentOption{
						{ID: "dev-mode-off", Label: "Off", Value: icebath.DeviceOff},
						{ID: "dev-mode-ask", Label: "Ask", Value: icebath.DeviceAsk},
						{ID: "dev-mode-always", Label: "Always", Value: icebath.DeviceAlways},
					}, devMode, func(next string) {
						if err := p.Runtime.SetDeviceMode(next); err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if p.OnNotice != nil {
							p.OnNotice("Device bridge set to " + next)
						}
					}),
				}),
			),
		)

	case "system.packages":
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			kit.GroupCard(t, "Shell PATH", "Ensure managed binaries are reachable from interactive shells", nil,
				component.ItemRow(component.ItemRowProps{
					Props:    component.Props{ID: "packages-shell-path-row", Width: style.Full},
					Item:     component.Item{Label: "Shell PATH check", Description: "Inspect and repair shell profile PATH entries"},
					Trailing: kit.SecondaryBtn("packages-open-path", "Check PATH", style.ToneAuto, modals.OpenShellPath),
				}),
			),
			engines.ProgramsPanel(engines.ProgramsPanelProps{
				Runtime:    p.Runtime,
				Programs:   aux.Programs,
				Compact:    compact,
				OnNavigate: p.OnNavigate,
				OnNotice:   p.OnNotice,
			}),
		)

	case "system.updates":
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			engines.UpdatesPanel(engines.UpdatesPanelProps{
				Runtime:  p.Runtime,
				Offer:    aux.UpdateOffer,
				Compact:  compact,
				OnNotice: p.OnNotice,
			}),
			kit.GroupCard(t, "Uninstall", "Remove icebath binaries, services, or local profile data", nil,
				component.ItemRow(component.ItemRowProps{
					Props:    component.Props{ID: "updates-uninstall-row", Width: style.Full},
					Item:     component.Item{Label: "Uninstall icebath", Description: "Review removal plan before making any changes"},
					Trailing: kit.SecondaryBtn("updates-open-uninstall", "Uninstall...", style.Danger, modals.OpenUninstall),
				}),
			),
		)

	case "system.diagnostics":
		curTab := strings.ToLower(cmp.Or(activeTab, p.Route.Tab, "doctor"))
		var body element.Node
		switch curTab {
		case "status":
			body = views.ConsoleView(views.ConsoleViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "status",
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
			})
		case "debug":
			body = views.ConsoleView(views.ConsoleViewProps{
				Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "debug",
				Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
				Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
			})
		default:
			body = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				engines.HealthHostStatusPanel(engines.HealthHostStatusPanelProps{
					Runtime:      p.Runtime,
					OnOpenStatus: func() { setActiveTab("status") },
					OnOpenDebug:  func() { setActiveTab("debug") },
					OnNotice:     p.OnNotice,
				}),
				engines.DoctorPanel(engines.DoctorPanelProps{
					Runtime:      p.Runtime,
					IncludeLive:  doctorLive,
					OnToggleLive: setDoctorLive,
				}),
			)
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			tabBar("diag-tabs", leaf.Tabs),
			body,
		)

	case "system.telemetry":
		return views.ConsoleView(views.ConsoleViewProps{
			Runtime: p.Runtime, Viewport: p.Viewport, InitialSec: "monitoring",
			Argument: p.Route.Argument, Target: p.Route.Target, NavSeq: p.Route.NavSeq,
			Embedded: true, InlineFlow: true, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice,
		})

	case "system.config":
		return engines.EnvironmentPanel(engines.EnvironmentPanelProps{
			Runtime:   p.Runtime,
			Editing:   cfg.Data.RawKind != "",
			Compact:   compact,
			Embedded:  true,
			OnEdit:    modals.OpenRaw,
			OnChanged: cfg.Reload,
			OnNotice:  p.OnNotice,
		})
	}
	return nil
}

// Keep unused import check satisfied if extension widget callback is forwarded cleanly.
var _ *extensionsv1.Widget
