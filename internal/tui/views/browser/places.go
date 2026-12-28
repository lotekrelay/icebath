package browser

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Agent browser settings that the view changes.
const (
	placeSetting   = "browser.cloud_provider"
	programSetting = "browser.executable_path"
	copySetting    = "browser.use_real_profile"
	sourceSetting  = "browser.real_profile_pin"
	camofoxAddress = "browser.camofox.url"
)

// browserView shows whether the agent uses the user's browser, the places where its own browser can run, and the browsers on the server's
// computer. Its argument is a place or a /browser verb.
var browserView = component.New(func(c *state.Ctx, to aim) element.Node {
	env := kit.Use(c)
	d := desk{env: env, profile: to.profile}
	client := browserv1connect.NewBrowserServiceClient(env.Conn())
	status := kit.UseQuery(c, func(ctx context.Context) (*browserv1.StatusResponse, error) {
		return client.Status(ctx, &browserv1.StatusRequest{Profile: d.profile})
	}, d.profile)
	services := kit.UseQuery(c, func(ctx context.Context) (*browserv1.ServicesResponse, error) {
		return client.Services(ctx, &browserv1.ServicesRequest{Profile: d.profile})
	}, d.profile)
	set := useSettings(c, d, "browser", programSetting, copySetting, sourceSetting)
	reload := func() {
		status.Reload()
		services.Reload()
	}
	useChanged(c, set.stamp(), reload)

	connect := func(address string) {
		env.Prompt(kit.Prompt{
			Title: kit.T("Connect to your browser"), Label: kit.T("Address"), Value: address, Optional: true, Yes: kit.T("Connect"),
			Hint: kit.T("The debugging address for a browser on the server's computer. If you leave it empty, icebath uses the local debugging " +
				"port, and starts your browser there if it is not running. The agent can then use every site you are signed in to."),
			Submit: func(_ context.Context, address string) error {
				env.Task(kit.Task{Title: kit.T("Connect to your browser"), Done: func(error) { reload() },
					Run: func(ctx context.Context, log *kit.Log) error {
						return connecting(ctx, client, &browserv1.ConnectRequest{Profile: d.profile, Url: strings.TrimSpace(address)}, log)
					}})
				return nil
			},
		})
	}
	state.UseEffect(c, func() state.Cleanup {
		if to.verb() == "connect" {
			connect(to.word(1))
		}
		return nil
	}, state.OnMount)

	connected := status.Value.GetConnected()
	actions := []kit.Action{
		{Label: kit.T("Connect to your browser"), Key: "c", Primary: !connected, Do: func() { connect("") }},
		{Label: kit.T("Disconnect"), Key: "x", Tone: style.Warning, Hidden: !connected,
			Confirm: kit.T("Detach the agent from your browser and clear the saved address?"),
			Run: func(ctx context.Context) error {
				answer, err := client.Disconnect(ctx, &browserv1.DisconnectRequest{Profile: d.profile})
				if err != nil {
					return err
				}
				tone := style.Success
				if answer.GetHeld() {
					tone = style.Warning
				}
				env.Notify(tone, kit.T("Disconnect"), answer.GetNote())
				reload()
				return nil
			}},
		{Label: kit.T("Settings"), Key: "s", Do: func() { d.settings("browser") }},
		{Label: kit.T("Reload"), Key: "r", Do: reload},
	}
	start, place := "places", ""
	switch to.verb() {
	case "", "status", "services", "connect", "disconnect":
	case "close-profile", "installed":
		start = "installed"
	default:
		place = to.verb()
	}
	return kit.Body(kit.BodyProps{
		About:   kit.T("The agent opens web pages in its own browser, or in your browser once you connect it."),
		Actions: actions,
	},
		about(d.profile),
		browsing(status, services.Value),
		kit.Tabs(start,
			kit.Tab{ID: "places", Label: kit.T("Places"), Content: kit.Load(services, func(r *browserv1.ServicesResponse) element.Node {
				return places(placesProps{desk: d, listed: r, start: place, reload: reload})
			})},
			kit.Tab{ID: "installed", Label: kit.T("Browsers on the server's computer"),
				Content: installed(installedProps{desk: d, set: set, start: to.word(1)})},
		),
	)
})

// connecting connects the agent to a browser and writes each step to log. If it ends without a connection, the error is the server's
// explanation.
func connecting(ctx context.Context, client browserv1connect.BrowserServiceClient, request *browserv1.ConnectRequest, log *kit.Log) error {
	stream, err := client.Connect(ctx, request)
	if err != nil {
		return err
	}
	var end *browserv1.Connected
	err = kit.Each(stream, func(e *browserv1.ConnectEvent) {
		if step := e.GetProgress(); step != nil {
			tone := style.ToneAuto
			if step.GetLevel() == "error" {
				tone = style.Danger
			}
			log.Say(tone, step.GetMessage())
		}
		if e.GetConnected() != nil {
			end = e.GetConnected()
		}
	})
	switch {
	case err != nil:
		return err
	case end == nil:
		return errors.New(kit.T("The connection closed before the result arrived. Try again."))
	case !end.GetConnected():
		return errors.New(end.GetNote())
	}
	log.Say(style.Success, end.GetNote())
	return nil
}

// browsing shows in one line where the agent browses.
func browsing(status kit.Query[*browserv1.StatusResponse], services *browserv1.ServicesResponse) element.Node {
	r := status.Value
	switch {
	case status.Err != nil:
		return kit.Banner(style.Danger, kit.Said(status.Err))
	case r.GetConnected() && r.GetVariable() != "":
		return kit.Banner(style.Success, kit.T("The agent browses in your browser at %s, set by the variable %s.", r.GetUrl(), r.GetVariable()))
	case r.GetConnected():
		return kit.Banner(style.Success, kit.T("The agent browses in your browser at %s.", r.GetUrl()))
	}
	for _, s := range services.GetServices() {
		if s.GetChosen() {
			return kit.Banner(good(s.GetReady()), kit.T("The agent is not using your browser. Its own browser runs in this place: %s (%s).",
				kit.Or(s.GetTitle(), s.GetName()), s.GetState()))
		}
	}
	return kit.Banner(style.Neutral, kit.T("The agent is not using your browser."))
}

type placesProps struct {
	desk
	listed *browserv1.ServicesResponse
	start  string
	reload func()
}

// places is the table of places where the agent's browser can run, with details about the selected place.
var places = component.New(func(c *state.Ctx, props placesProps) element.Node {
	d, env := props.desk, props.env
	services := props.listed.GetServices()
	selected, row := useRow(c, services, (*browserv1.Service).GetName, props.start)
	use := func(ctx context.Context, title, value string) error {
		return d.save(ctx, title, props.reload, icebath.SettingValue{Key: placeSetting, Value: value})
	}
	var detail element.Node
	if row != nil {
		detail = kit.Panel(kit.Or((*row).GetTitle(), (*row).GetName()), placeDetail(*row))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Places"), Actions: []kit.Action{
		{Label: kit.T("Choose a place"), Key: "p", Do: func() {
			env.PickOption(kit.OptionPick{Title: kit.T("Where the agent's browser runs"), Picks: "browser place", Key: placeSetting,
				Pick: func(ctx context.Context, o *configv1.Option) error {
					return use(ctx, kit.T("Where the agent's browser runs"), o.GetValue())
				}})
		}},
		{Label: kit.T("Choose automatically"), Key: "a", Run: func(ctx context.Context) error {
			return use(ctx, kit.T("Choose automatically"), "auto")
		}},
	}},
		kit.Split("browser-places", 0.55, kit.Table(kit.TableProps[*browserv1.Service]{
			Label: kit.T("Places"), Items: services, Key: (*browserv1.Service).GetName, Selected: selected,
			Empty: kit.T("There is no place where the agent's browser can run."),
			Columns: []kit.Column[*browserv1.Service]{
				{Title: kit.T("In use"), Width: 9, Text: func(s *browserv1.Service) string { return yes(s.GetChosen()) },
					Tone: func(*browserv1.Service) style.Tone { return style.Success }},
				{Title: kit.T("Place"), Width: style.Fr(2), Text: func(s *browserv1.Service) string { return kit.Or(s.GetTitle(), s.GetName()) }},
				{Title: kit.T("State"), Width: style.Fr(2), Text: (*browserv1.Service).GetState,
					Tone: func(s *browserv1.Service) style.Tone { return good(s.GetReady()) }},
				{Title: kit.T("Group"), Width: style.Fr(2), Quiet: true, Text: (*browserv1.Service).GetGroup},
			},
			Actions: func(s *browserv1.Service) []kit.Action {
				title := kit.Or(s.GetTitle(), s.GetName())
				return []kit.Action{
					{Label: kit.T("Use this place"), Key: "u", Primary: !s.GetChosen(), Disabled: s.GetChosen(),
						Run: func(ctx context.Context) error { return use(ctx, title, s.GetName()) }},
					{Label: kit.T("Set the address"), Key: "m", Hidden: s.GetName() != "camofox", Primary: s.GetAddress() == "",
						Do: func() { d.camofox(s.GetAddress(), props.reload) }},
					{Label: kit.T("Set it up"), Key: "e", Hidden: s.GetSection() == "", Do: func() { d.settings(s.GetSection()) }},
					{Label: kit.T("Watch the browser"), Key: "w", Hidden: s.GetWatch() == "", Do: func() { env.OpenLink(s.GetWatch()) }},
				}
			},
		}), detail),
	)
})

// camofox asks for the Camofox server's address and saves it, which gives the agent the Camofox tools.
func (d desk) camofox(address string, done func()) {
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Camofox server address"), Label: kit.T("Address"), Value: kit.Or(address, "http://localhost:9377"), Optional: true,
		Hint: kit.T("The agent gets the Camofox tools once you set an address. icebath does not start Camofox itself. Leave it empty to " +
			"turn the tools off."),
		Submit: func(ctx context.Context, address string) error {
			return d.save(ctx, kit.T("Camofox server address"), done,
				icebath.SettingValue{Key: camofoxAddress, Value: strings.TrimSpace(address)})
		},
	})
}

// placeDetail shows everything known about a place.
func placeDetail(s *browserv1.Service) element.Node {
	return scroll(
		component.Text(s.GetAbout()),
		kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: s.GetState(), Tone: good(s.GetReady())},
			kit.Fact{Label: kit.T("Name"), Value: s.GetName()},
			kit.Fact{Label: kit.T("Group"), Value: s.GetGroup()},
			kit.Fact{Label: kit.T("Address"), Value: s.GetAddress()},
			kit.Fact{Label: kit.T("Browser user"), Value: s.GetIdentity()},
			kit.Fact{Label: kit.T("Watch it at"), Value: s.GetWatch()},
			kit.Fact{Label: kit.T("Cost"), Value: s.GetCost()},
			kit.Fact{Label: kit.T("Settings"), Value: s.GetSection()},
			kit.Fact{Label: kit.T("Also needs"), Value: strings.Join(s.GetKeys(), ", ")},
		),
	)
}

type installedProps struct {
	desk
	set   values
	start string
}

// installed shows the browsers on the server's computer and the default browser's profiles, which the agent can copy. The server lists them
// only for a client on its own computer.
var installed = component.New(func(c *state.Ctx, props installedProps) element.Node {
	d, env, set := props.desk, props.env, props.set
	client := browserv1connect.NewBrowserServiceClient(env.Conn())
	listed := kit.UseQuery(c, func(ctx context.Context) (*browserv1.InstalledResponse, error) {
		return client.Installed(ctx, &browserv1.InstalledRequest{})
	})
	closing := func(key, name string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := client.CloseProfile(ctx, &browserv1.CloseProfileRequest{Profile: d.profile, Browser: key, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			env.Notify(good(answer.GetClosed()), name, answer.GetMessage())
			return nil
		}
	}
	lost := kit.T("Anything typed in its pages but not sent is lost. Its tabs close so that the agent can copy its profile and sign-ins.")
	program, source := set.text(programSetting), set.text(sourceSetting)
	copies := set.on(copySetting)
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Browsers on the server's computer"), Actions: []kit.Action{
		{Label: kit.T("Choose the program"), Key: "p", Do: func() {
			env.PickOption(kit.OptionPick{Title: kit.T("The agent's browser program"), Picks: "browser program", Key: programSetting,
				Pick: func(ctx context.Context, o *configv1.Option) error {
					return d.save(ctx, kit.T("The agent's browser program"), nil, icebath.SettingValue{Key: programSetting, Value: o.GetValue()})
				}})
		}},
		{Label: kit.T("Enter a path"), Key: "n", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("The agent's browser program"), Label: kit.T("Program path"), Value: program,
				Hint: kit.T("A Chromium-based browser on the server's computer."),
				Submit: func(ctx context.Context, path string) error {
					return d.save(ctx, kit.T("The agent's browser program"), nil,
						icebath.SettingValue{Key: programSetting, Value: strings.TrimSpace(path)})
				},
			})
		}},
		{Label: kit.T("Use its own Chromium"), Key: "b", Hidden: program == "", Run: func(ctx context.Context) error {
			return d.save(ctx, kit.T("Use its own Chromium"), nil, icebath.SettingValue{Key: programSetting})
		}},
		{Label: kit.T("Choose the profile to copy"), Key: "o", Do: func() {
			env.PickOption(kit.OptionPick{Title: kit.T("Browser profile to copy"), Picks: "browser profile", Key: sourceSetting,
				Pick: func(ctx context.Context, o *configv1.Option) error {
					return d.save(ctx, kit.T("Browser profile to copy"), nil, icebath.SettingValue{Key: copySetting, Value: true},
						icebath.SettingValue{Key: sourceSetting, Value: o.GetValue()})
				}})
		}},
		{Label: kit.T("Stop using a copy"), Key: "f", Hidden: !copies, Run: func(ctx context.Context) error {
			return d.save(ctx, kit.T("Stop using a copy"), nil, icebath.SettingValue{Key: copySetting, Value: false})
		}},
		{Label: kit.T("Close the default browser"), Key: "q", Tone: style.Danger,
			Confirm: kit.T("Close your default browser on the server's computer?") + " " + lost,
			Run:     closing("", kit.T("Close the default browser"))},
	}},
		copying(copies, source),
		kit.Load(listed, func(r *browserv1.InstalledResponse) element.Node {
			start := ""
			for _, p := range r.GetPrograms() {
				if strings.EqualFold(p.GetKey(), props.start) {
					start = p.GetPath()
				}
			}
			return column(
				programs(programsProps{listed: r.GetPrograms(), start: start, inUse: program,
					use: func(p *browserv1.Program) kit.Action {
						return kit.Action{Label: kit.T("Use this program"), Key: "u", Disabled: p.GetPath() == program, Run: func(ctx context.Context) error {
							return d.save(ctx, p.GetTitle(), nil, icebath.SettingValue{Key: programSetting, Value: p.GetPath()})
						}}
					},
					close: func(p *browserv1.Program) kit.Action {
						return kit.Action{Label: kit.T("Close this browser"), Key: "d", Tone: style.Danger, Hidden: p.GetKey() == "",
							Confirm: kit.T("Close %s on the server's computer?", p.GetTitle()) + " " + lost, Run: closing(p.GetKey(), p.GetTitle())}
					}}),
				kit.Section(kit.T("Profiles in %s", kit.Or(r.GetBrowser(), kit.T("the default browser"))),
					kit.Table(kit.TableProps[*browserv1.OwnProfile]{
						Label: kit.T("Browser profiles"), Items: r.GetProfiles(), Key: (*browserv1.OwnProfile).GetFolder, Rows: 5,
						Empty: kit.T("The default browser has no profiles that the agent can copy."),
						Columns: []kit.Column[*browserv1.OwnProfile]{
							{Title: kit.T("Copied"), Width: 9, Text: func(p *browserv1.OwnProfile) string {
								return yes(copies && (source == p.GetFolder() || source == "" && p.GetLast()))
							}, Tone: func(*browserv1.OwnProfile) style.Tone { return style.Success }},
							{Title: kit.T("Profile"), Width: style.Fr(2), Text: func(p *browserv1.OwnProfile) string { return kit.Or(p.GetName(), p.GetFolder()) }},
							{Title: kit.T("Folder"), Width: style.Fr(1), Quiet: true, Text: (*browserv1.OwnProfile).GetFolder},
							{Title: kit.T("Used last"), Width: 12, Text: func(p *browserv1.OwnProfile) string { return yes(p.GetLast()) }},
						},
						Actions: func(p *browserv1.OwnProfile) []kit.Action {
							return []kit.Action{{Label: kit.T("Let the agent use a copy"), Key: "y",
								Confirm: kit.T("Let the agent browse with a copy of the profile %s? It will be signed in wherever you are.",
									kit.Or(p.GetName(), p.GetFolder())),
								Run: func(ctx context.Context) error {
									return d.save(ctx, kit.T("Browser profile to copy"), nil, icebath.SettingValue{Key: copySetting, Value: true},
										icebath.SettingValue{Key: sourceSetting, Value: p.GetFolder()})
								}}}
						},
					})),
			)
		}),
	)
})

// copying shows whether the agent browses with a copy of the user's browser profile.
func copying(on bool, source string) element.Node {
	switch {
	case !on:
		return kit.Quiet(kit.T("The agent browses with an empty profile, without your sign-ins."))
	case source == "":
		return kit.Quiet(kit.T("The agent browses with a copy of the profile you used last."))
	}
	return kit.Quiet(kit.T("The agent browses with a copy of your profile in the folder %s.", source))
}

type programsProps struct {
	listed     []*browserv1.Program
	start      string
	inUse      string
	use, close func(p *browserv1.Program) kit.Action
}

// programs is the table of browsers installed on the server's computer.
var programs = component.New(func(c *state.Ctx, props programsProps) element.Node {
	selected, _ := useRow(c, props.listed, (*browserv1.Program).GetPath, props.start)
	return kit.Table(kit.TableProps[*browserv1.Program]{
		Label: kit.T("Installed browsers"), Items: props.listed, Key: (*browserv1.Program).GetPath, Selected: selected, Rows: 6,
		Empty: kit.T("icebath did not find a supported browser on the server's computer."),
		Columns: []kit.Column[*browserv1.Program]{
			{Title: kit.T("In use"), Width: 9, Text: func(p *browserv1.Program) string { return yes(p.GetPath() == props.inUse) },
				Tone: func(*browserv1.Program) style.Tone { return style.Success }},
			{Title: kit.T("Browser"), Width: style.Fr(1), Text: (*browserv1.Program).GetTitle},
			{Title: kit.T("Program"), Width: style.Fr(2), Quiet: true, Text: (*browserv1.Program).GetPath},
			{Title: kit.T("Name"), Width: 13, Quiet: true, Text: (*browserv1.Program).GetKey},
		},
		Actions: func(p *browserv1.Program) []kit.Action { return []kit.Action{props.use(p), props.close(p)} },
	})
})
