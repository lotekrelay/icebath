package profiles

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	machinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/machine/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/machine/v1/machinev1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	remotev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1/remotev1connect"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The tabs in the server view.
const (
	tabNow     = "now"
	tabSaved   = "saved"
	tabLink    = "link"
	tabViewers = "viewers"
	tabOffers  = "offers"
)

// everyFew is the refresh interval for the server's status while it is visible.
const everyFew = 5 * time.Second

// server returns the client for the server's own status and link.
func server(env *kit.Env) serverv1connect.ServerServiceClient {
	return serverv1connect.NewServerServiceClient(env.Conn())
}

// remote returns the client for the profiles' saved servers.
func remote(env *kit.Env) remotev1connect.RemoteServiceClient {
	return remotev1connect.NewRemoteServiceClient(env.Conn())
}

// serverView shows the window's server and the ways to connect to another server. It takes the same argument as /server. The command
// has already run when the view opens, so the argument only selects the tab and the profile.
var serverView = component.New(func(c *state.Ctx, arg string) element.Node {
	profile, tab := "", tabNow
	for _, word := range strings.Fields(arg) {
		if name, ok := strings.CutPrefix(word, "@"); ok && profile == "" && tab == tabNow {
			profile, tab = name, tabSaved
			continue
		}
		switch strings.ToLower(word) {
		case "connect", "disconnect", "check":
			tab = tabSaved
		case "link":
			tab = tabLink
		}
		break
	}
	return kit.Body(kit.BodyProps{}, kit.Tabs(tab,
		kit.Tab{ID: tabNow, Label: kit.T("This window"), Content: nowTab()},
		kit.Tab{ID: tabSaved, Label: kit.T("Saved server"), Content: savedTab(profile)},
		kit.Tab{ID: tabLink, Label: kit.T("Link"), Content: linkTab()},
		kit.Tab{ID: tabViewers, Label: kit.T("Viewers"), Content: viewersTab()},
		kit.Tab{ID: tabOffers, Label: kit.T("About the server"), Content: offersTab()},
	))
})

// pinged is the server's response time.
type pinged struct{ took time.Duration }

// nowTab shows the window's connection, the server's health and its current activity.
var nowTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	kit.UseProfile(c)
	health := kit.UseQuery(c, func(ctx context.Context) (*serverv1.HealthResponse, error) {
		return server(env).Health(ctx, &serverv1.HealthRequest{})
	})
	busy := kit.UseQuery(c, func(ctx context.Context) (*serverv1.BusyResponse, error) {
		return server(env).Busy(ctx, &serverv1.BusyRequest{})
	})
	ping := kit.UseQuery(c, func(ctx context.Context) (pinged, error) {
		start := time.Now()
		_, err := server(env).Ping(ctx, &serverv1.PingRequest{})
		return pinged{took: time.Since(start)}, err
	})
	reload := func() {
		health.Reload()
		busy.Reload()
		ping.Reload()
	}
	state.UseInterval(c, everyFew, reload)
	reach := env.Client.Reach()
	remote := !icebath.SameComputer(reach.Server)
	where := kit.T("In this program")
	switch {
	case reach.Local:
		where = kit.T("%s, this computer's server", reach.Server)
	case reach.Server != "":
		where = reach.Server
	}
	computer := kit.T("This computer")
	if remote {
		computer = kit.T("Another computer")
	}
	var fell element.Node
	if reach.Fell != "" {
		said := joined(kit.T("This window should use the server at %s.", reach.Fell), reach.Why)
		tone := style.Warning
		if reach.Answers {
			said, tone = kit.T("The server at %s is available again.", reach.Fell), style.Success
		}
		fell = kit.Banner(tone, said)
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Switch back"), Key: "m", Primary: true, Hidden: reach.Fell == "", Run: func(ctx context.Context) error {
			var open []icebath.Open
			if s := env.Session(); s.ID != "" {
				open = append(open, icebath.Open{ID: s.ID, Profile: s.Profile})
			}
			if err := env.Client.Move(ctx, open); err != nil {
				return err
			}
			env.Done(kit.T("This window is connected to %s", env.Client.Reach().Server))
			return nil
		}},
		{Label: kit.T("Go back to this computer"), Key: "h", Hidden: !remote,
			Confirm: kit.T("Clear the saved server for the profile %s on this computer? Its windows here then use this computer's server.",
				env.Profile()),
			Run: func(ctx context.Context) error {
				if err := comeHome(ctx, env.Profile()); err != nil {
					return err
				}
				env.Done(kit.T("The saved server is cleared"))
				return nil
			}},
		{Label: kit.T("Reload"), Key: "r", Do: reload},
	}},
		fell,
		scroll(
			kit.Section(kit.T("Connection"), kit.Facts(
				kit.Fact{Label: kit.T("Server"), Value: where},
				kit.Fact{Label: kit.T("Runs on"), Value: computer},
				kit.Fact{Label: kit.T("Profile"), Value: kit.Or(reach.Profile, env.Profile())},
				answered(ping),
			)),
			kit.Section(kit.T("Health"), part(health, healthOf)),
			kit.Section(kit.T("Activity"), part(busy, busyOf)),
		))
})

// answered shows the server's response time, or the error if it did not answer.
func answered(q kit.Query[pinged]) kit.Fact {
	f := kit.Fact{Label: kit.T("Response time"), Value: "-"}
	switch {
	case q.Err != nil:
		f.Value, f.Tone = kit.Said(q.Err), style.Danger
	case q.Loaded:
		f.Value = kit.T("%.1f ms", float64(q.Value.took.Microseconds())/1000)
	}
	return f
}

// part shows a query as one of several parts on a page. It is only as high as its content.
func part[R any](q kit.Query[R], render func(R) element.Node) element.Node {
	switch {
	case q.Err != nil:
		return kit.Banner(style.Danger, kit.Said(q.Err))
	case !q.Loaded && q.Pending:
		return kit.Loading("")
	}
	return render(q.Value)
}

// healthOf shows the server's health.
func healthOf(r *serverv1.HealthResponse) element.Node {
	said, tone := kit.T("Everything works"), style.Success
	if !r.GetWell() {
		said, tone = kit.T("Something is wrong"), style.Danger
	}
	address := r.GetAddress()
	switch {
	case r.GetInside():
		address = kit.T("None. It runs inside this program and serves only this program.")
	case address == "":
		address = kit.T("None")
	}
	since := ""
	if r.GetSince() != nil {
		since = kit.When(r.GetSince().AsTime().Local())
	}
	all := []element.Node{kit.Facts(
		kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
		kit.Fact{Label: kit.T("Address"), Value: address},
		kit.Fact{Label: kit.T("Running since"), Value: since},
	)}
	for _, p := range r.GetProblems() {
		all = append(all, kit.Banner(style.Danger, joined(kit.Or(p.GetTitle(), kit.Humanize(p.GetName()))+":", p.GetWhy())))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// busyOf shows the server's current activity.
func busyOf(r *serverv1.BusyResponse) element.Node {
	return component.Col(component.Props{FlexShrink: style.Off},
		component.Text(kit.Or(r.GetSummary(), kit.T("Nothing is running. You can safely quit or stop the server."))),
		kit.Facts(
			kit.Fact{Label: kit.T("Running sessions"), Value: kit.Number(r.GetWorkingSessions())},
			kit.Fact{Label: kit.T("Sessions waiting for you"), Value: kit.Number(r.GetWaitingSessions())},
			kit.Fact{Label: kit.T("Subagents"), Value: kit.Number(r.GetRunningSubagents())},
			kit.Fact{Label: kit.T("Profile folders"), Value: kit.Or(r.GetProfileBusy(), kit.T("Free to move or delete"))},
		))
}

// comeHome clears a profile's saved server on this computer. It asks this computer's server to do it. If that server is not running, it
// deletes the file that clients read instead. The client watches that file and joins this computer's server automatically.
func comeHome(ctx context.Context, profile string) error {
	local, err := icebath.Local(ctx, "", icebath.ClientOptions{Label: icebath.Label{Name: "icebath", Kind: icebath.KindTUI}})
	if err == nil {
		defer local.Close()
		_, err = remotev1connect.NewRemoteServiceClient(local.Conn()).Set(ctx, &remotev1.SetRequest{Profile: profile, Clear: true})
		return err
	}
	if _, ok := errors.AsType[*icebath.AttachError](err); !ok {
		return err
	}
	home, err := icebath.Home()
	if err != nil {
		return err
	}
	if profile == "" || filepath.Base(profile) != profile || strings.HasPrefix(profile, ".") {
		return errors.New(kit.T("The profile %s has no folder on this computer.", profile))
	}
	err = os.Remove(filepath.Join(home, "profiles", profile, "server.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// savedTab shows and changes the server for a profile's clients.
var savedTab = component.New(func(c *state.Ctx, start string) element.Node {
	env := kit.Use(c)
	current := kit.UseProfile(c)
	profile, setProfile := state.UseState(c, start)
	checked, setChecked := state.UseState[*remotev1.CheckResponse](c, nil)
	job := useWork(c)
	saved := kit.UseFollow(c, func(ctx context.Context, each func(*remotev1.GetResponse)) *icebath.Follower {
		return env.Client.FollowSavedServer(ctx, &remotev1.GetRequest{Profile: profile}, func(r *remotev1.GetResponse) {
			// An earlier check does not apply to the new server.
			setChecked(nil)
			each(r)
		}, icebath.FollowOptions{}).Follower
	}, profile)
	now := saved.Value
	is := now.GetShown() != ""
	name := kit.Or(now.GetProfile(), profile, current)
	check := func(r *remotev1.CheckRequest) {
		setChecked(nil)
		job.run(kit.T("Checking the server"), func(ctx context.Context, _ func(string)) error {
			answer, err := remote(env).Check(ctx, r)
			if err == nil {
				setChecked(answer)
			}
			return err
		})
	}
	labels := map[string]string{"address": kit.T("Address or link"), "password": kit.T("Password")}
	return kit.Body(kit.BodyProps{Plain: true,
		About: kit.T("A profile can use an icebath server on another computer. All the profile's clients on the server's computer then connect to it."),
		Actions: []kit.Action{
			{Label: kit.T("Set the server"), Key: "e", Primary: true, Do: func() {
				env.Ask(kit.T("Server for %s", name), kit.FormProps{
					Message: &remotev1.SetRequest{Profile: profile, Address: now.GetShown()}, Only: []string{"address", "password"},
					Yes: kit.T("Save"), Labels: labels,
					Hints: map[string]string{
						"address":  kit.T("The link shown on the other computer, or its address. The defaults are http:// and port 7433."),
						"password": kit.T("If you leave it empty, icebath uses the password in the link or the saved password for the same computer."),
					},
					OnSubmit: func(ctx context.Context, m proto.Message) error {
						r, err := remote(env).Set(ctx, m.(*remotev1.SetRequest))
						if err == nil {
							env.Notify(style.Success, kit.T("The server is saved"), r.GetNote())
						}
						return err
					},
				})
			}},
			{Label: kit.T("Check it"), Key: "c", Disabled: !is || job.busy != "", Do: func() { check(&remotev1.CheckRequest{Profile: profile}) }},
			{Label: kit.T("Check an address"), Key: "k", Disabled: job.busy != "", Do: func() {
				env.Ask(kit.T("Check an address"), kit.FormProps{
					Message: &remotev1.CheckRequest{Profile: profile}, Only: []string{"address", "password"}, Yes: kit.T("Check"), Labels: labels,
					Hints: map[string]string{
						"address":  kit.T("A server's link or address. Nothing is saved."),
						"password": kit.T("If you leave it empty, icebath uses the password in the link."),
					},
					OnSubmit: func(_ context.Context, m proto.Message) error {
						check(m.(*remotev1.CheckRequest))
						return nil
					},
				})
			}},
			{Label: kit.T("Clear"), Key: "d", Tone: style.Danger, Disabled: !is && now.GetProblem() == "",
				Confirm: kit.T("Forget the server at %s and its password? All clients in the profile %s then use their own computer's server.",
					kit.Or(now.GetShown(), "-"), name),
				Run: func(ctx context.Context) error {
					r, err := remote(env).Set(ctx, &remotev1.SetRequest{Profile: profile, Clear: true})
					if err == nil {
						env.Notify(style.Success, kit.T("The saved server is cleared"), r.GetNote())
					}
					return err
				}},
			{Label: kit.T("Another profile"), Key: "o", Run: func(ctx context.Context) error {
				r, err := service(env).List(ctx, &profilev1.ListRequest{})
				if err != nil {
					return err
				}
				var options []kit.Choice
				for _, p := range r.GetProfiles() {
					about := kit.T("No saved server")
					if held, err := remote(env).Get(ctx, &remotev1.GetRequest{Profile: p.GetName()}); err != nil {
						about = kit.Said(err)
					} else if said := kit.Or(held.GetShown(), held.GetProblem()); said != "" {
						about = said
					}
					options = append(options, kit.Choice{Value: p.GetName(), Label: title(p), About: about})
				}
				env.Choose(kit.Choosing{Title: kit.T("Profile"), Options: options, Pick: func(_ context.Context, picked string) error {
					setProfile(picked)
					return nil
				}})
				return nil
			}},
		}},
		job.status(),
		checkOf(checked),
		kit.Load(saved, func(r *remotev1.GetResponse) element.Node { return savedOf(env, r) }))
})

// checkOf shows the result of a server check, or nothing if r is nil.
func checkOf(r *remotev1.CheckResponse) element.Node {
	switch {
	case r == nil:
		return nil
	case r.GetAnswers():
		return kit.Banner(style.Success, kit.T("The server at %s answers and accepts the password.", r.GetAddress()))
	case r.GetRejected():
		return kit.Banner(style.Warning, r.GetProblem())
	}
	return kit.Banner(style.Danger, r.GetProblem())
}

// savedOf shows a profile's saved server.
func savedOf(env *kit.Env, r *remotev1.GetResponse) element.Node {
	var all []element.Node
	if !icebath.SameComputer(env.Client.Reach().Server) {
		all = append(all, kit.Banner(style.Warning, kit.T("This window is connected to a server on another computer, so this tab shows "+
			"the saved server on that computer. To go back to this computer's server, open the \"This window\" tab.")))
	}
	if r.GetProblem() != "" {
		all = append(all, kit.Banner(style.Danger, r.GetProblem()))
	}
	if r.GetCleartext() {
		all = append(all, kit.Banner(style.Warning, kit.T("The connection to this server is not encrypted. Others on the network can read "+
			"its password and everything you send. Use https or a private network.")))
	}
	facts := []kit.Fact{{Label: kit.T("Profile"), Value: r.GetProfile()}}
	if r.GetShown() == "" {
		facts = append(facts, kit.Fact{Label: kit.T("Server"), Value: kit.T("None. The profile's clients use their own computer's server.")})
	} else {
		facts = append(facts, kit.Fact{Label: kit.T("Server"), Value: r.GetShown()},
			kit.Fact{Label: kit.T("Password"), Value: either(r.GetHasPassword(), kit.T("Saved"), kit.T("None"))})
	}
	return scroll(stack(all), kit.Facts(facts...))
}

// either returns one of two texts.
func either(yes bool, one, other string) string {
	if yes {
		return one
	}
	return other
}

// linkTab shows the link for connecting to the server from another computer.
var linkTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	open, setOpen := state.UseState(c, false)
	link := kit.UseQuery(c, func(ctx context.Context) (*serverv1.LinkResponse, error) {
		return server(env).Link(ctx, &serverv1.LinkRequest{})
	})
	now := link.Value
	none := now.GetUrl() == ""
	return kit.Body(kit.BodyProps{Plain: true,
		About: kit.T("Use this link to connect from another computer. It includes the server's password, which gives access to every profile."),
		Actions: []kit.Action{
			{Label: kit.T("Copy the link"), Key: "c", Primary: true, Disabled: none, Do: func() { env.Copy(now.GetUrl()) }},
			{Label: kit.T("Copy the address"), Key: "a", Disabled: now.GetAddress() == "", Do: func() { env.Copy(now.GetAddress()) }},
			{Label: kit.T("Copy the password"), Key: "p", Disabled: now.GetPassword() == "", Do: func() { env.Copy(now.GetPassword()) }},
			{Label: either(open, kit.T("Hide the password"), kit.T("Show the password")), Key: "v", Disabled: none, Do: func() { setOpen(!open) }},
			{Label: kit.T("Server settings"), Key: "g", Do: func() { env.Open(kit.SettingsView, "server") }},
			{Label: kit.T("Reload"), Key: "r", Do: link.Reload},
		}},
		kit.Load(link, func(r *serverv1.LinkResponse) element.Node {
			var problem element.Node
			if r.GetProblem() != "" {
				problem = kit.Banner(style.Warning, r.GetProblem())
			}
			url, password := r.GetUrl(), r.GetPassword()
			if !open && password != "" {
				// The password can be escaped in the link, so the masked link is built from the address instead of by replacing the password.
				scheme, host, _ := strings.Cut(r.GetAddress(), "://")
				password = "********"
				if url != "" {
					url = scheme + "://icebath:" + password + "@" + host
				}
			}
			return scroll(problem, kit.Facts(
				kit.Fact{Label: kit.T("Link"), Value: url},
				kit.Fact{Label: kit.T("Address"), Value: kit.Or(r.GetAddress(), kit.T("None"))},
				kit.Fact{Label: kit.T("Password"), Value: kit.Or(password, either(r.GetHasPassword(), kit.T("Set"), kit.T("None")))},
			))
		}))
})

// viewersTab lists the windows that show the chat's session.
var viewersTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	session := kit.UseSession(c)
	viewers := kit.UseQuery(c, func(ctx context.Context) (*serverv1.ViewersResponse, error) {
		if session.ID == "" {
			return nil, nil
		}
		return server(env).Viewers(ctx, &serverv1.ViewersRequest{Profile: session.Profile, SessionId: session.ID})
	}, session.ID, session.Profile)
	state.UseInterval(c, everyFew, viewers.Reload)
	if session.ID == "" {
		return kit.Body(kit.BodyProps{Plain: true}, kit.Empty(
			kit.T("The chat has no session yet. After you start a session, this tab lists the windows that show it.")))
	}
	return kit.Body(kit.BodyProps{Plain: true,
		About:   kit.T("These windows show the session \"%s\" right now.", kit.Or(session.Title, session.ID)),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: viewers.Reload}},
	}, kit.Load(viewers, func(r *serverv1.ViewersResponse) element.Node {
		return kit.Table(kit.TableProps[*serverv1.Viewer]{
			Label: kit.T("Viewers"), Items: r.GetViewers(), Empty: kit.T("The session is not open in any window."),
			Columns: []kit.Column[*serverv1.Viewer]{
				{Title: kit.T("Client"), Width: style.Fr(1), Text: func(v *serverv1.Viewer) string { return kit.Or(v.GetName(), kit.T("Unnamed")) }},
				{Title: kit.T("Kind"), Width: style.Fr(1), Text: func(v *serverv1.Viewer) string { return kindOf(v.GetKind()) }},
				{Title: kit.T("Last used"), Width: style.Fr(1), Text: func(v *serverv1.Viewer) string {
					if v.IdleSeconds == nil {
						return "-"
					}
					return kit.Ago(time.Now().Add(-time.Duration(v.GetIdleSeconds() * float64(time.Second))))
				}},
				{Title: kit.T("Based on"), Width: style.Fr(2), Quiet: true, Text: func(v *serverv1.Viewer) string { return basisOf(v.GetBasis()) }},
				{Title: kit.T("Can alert you"), Width: 16, Text: func(v *serverv1.Viewer) string {
					if v.CanAlert == nil {
						return "-"
					}
					return yesNo(v.GetCanAlert())
				}},
			},
		})
	}))
})

// kindOf returns the label for a client kind.
func kindOf(kind string) string {
	switch kind {
	case "":
		return "-"
	case "desktop":
		return kit.T("Desktop app")
	case "webapp":
		return kit.T("Web app")
	case "tui":
		return kit.T("Terminal client")
	case "mobile":
		return kit.T("Mobile app")
	case "cli":
		return kit.T("Command line")
	}
	return kit.Humanize(kind)
}

// basisOf returns the evidence for a window's last use.
func basisOf(basis string) string {
	switch basis {
	case "":
		return "-"
	case "input":
		return kit.T("Input sent from the window")
	case "system":
		return kit.T("Activity on its computer")
	case "window":
		return kit.T("Activity in the window")
	}
	return kit.Humanize(basis)
}

// offersTab shows the server's computer and capabilities.
var offersTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	facts := kit.UseQuery(c, func(ctx context.Context) (*machinev1.FactsResponse, error) {
		return machinev1connect.NewMachineServiceClient(env.Conn()).Facts(ctx, &machinev1.FactsRequest{})
	})
	offers := kit.UseQuery(c, func(ctx context.Context) (*serverv1.CapabilitiesResponse, error) {
		return server(env).Capabilities(ctx, &serverv1.CapabilitiesRequest{})
	})
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: func() {
		facts.Reload()
		offers.Reload()
	}}}}, scroll(
		kit.Section(kit.T("The server's computer"), part(facts, machineOf)),
		kit.Section(kit.T("Capabilities"), part(offers, func(r *serverv1.CapabilitiesResponse) element.Node {
			return kit.Facts(
				kit.Fact{Label: kit.T("Features"), Value: words(r.GetFeatures())},
				kit.Fact{Label: kit.T("Requests to clients"), Value: words(r.GetRequests())},
				kit.Fact{Label: kit.T("Resumes after a disconnect"), Value: yesNo(r.GetResumedHandshake())},
				kit.Fact{Label: kit.T("Tracks client activity"), Value: yesNo(r.GetClientActivity())},
			)
		})),
	))
})

// words joins the server's feature names into a readable list.
func words(names []string) string {
	all := make([]string, len(names))
	for i, name := range names {
		all[i] = kit.Humanize(name)
	}
	return kit.Or(strings.Join(all, ", "), "-")
}

// machineOf shows the facts about the server's computer.
func machineOf(r *machinev1.FactsResponse) element.Node {
	m := r.GetMachine()
	memory := ""
	if m.RamGb != nil {
		memory = kit.Size(float64(m.GetRamGb() << 30))
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Kind"), Value: machineKind(r.GetMachineKind())},
		kit.Fact{Label: kit.T("System"), Value: joined(system(m.GetOsFamily()), m.GetOsRelease())},
		kit.Fact{Label: kit.T("Processor"), Value: kit.Or(m.GetCpuModel(), m.GetVendor())},
		kit.Fact{Label: kit.T("Architecture"), Value: m.GetNativeArch()},
		kit.Fact{Label: kit.T("Memory"), Value: memory},
		kit.Fact{Label: kit.T("Graphics"), Value: joined(graphics(m.GetGpuClass()), nvidia(r.GetNvidiaPlatform()))},
		kit.Fact{Label: kit.T("NVIDIA graphics"), Value: yesNo(r.GetHasNvidiaGpu())},
		kit.Fact{Label: kit.T("In a container"), Value: known(m.Container)},
		kit.Fact{Label: kit.T("In Windows (WSL)"), Value: known(m.Wsl)},
		kit.Fact{Label: kit.T("Language"), Value: r.GetLocale()},
	)
}

// known returns yes or no, or an empty string if on is nil.
func known(on *bool) string {
	if on == nil {
		return ""
	}
	return yesNo(*on)
}

// machineKind returns the label for a computer kind.
func machineKind(kind string) string {
	if kind == "computer" {
		return kit.T("Computer")
	}
	return kind
}

// system returns an operating system's name.
func system(family string) string {
	switch family {
	case "linux":
		return "Linux"
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	}
	return family
}

// graphics returns the label for a graphics processor kind.
func graphics(class string) string {
	switch class {
	case "nvidia":
		return "NVIDIA"
	case "amd":
		return "AMD"
	case "intel":
		return "Intel"
	case "apple_silicon":
		return kit.T("Part of the Apple chip")
	case "none":
		return kit.T("None")
	case "":
		return kit.T("Unknown")
	}
	return kit.Humanize(class)
}

// nvidia returns the label for an NVIDIA platform.
func nvidia(platform string) string {
	switch platform {
	case "rtx_spark":
		return "(RTX Spark)"
	case "dgx_spark":
		return "(DGX Spark)"
	case "discrete":
		return kit.T("(separate card)")
	}
	return platform
}
