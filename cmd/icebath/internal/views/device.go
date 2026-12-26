package views

import (
	"cmp"
	"context"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// deviceView shows how this computer is offered to a remote server's agents, and changes it.
func deviceView() View {
	return View{
		Target: "device", Title: "This computer", About: "Let a remote server's agent use this computer, with or without asking you",
		Group: GroupSafety, Words: "device bridge remote offer allow ask always off commands",
		Render: func(open Open) m.Node { return devicePage(open) },
	}
}

// deviceMode is one way to offer this computer.
type deviceMode struct {
	// value is the mode this computer keeps
	value string
	// title is what the mode is called, short says in a few words what it allows, and about says it in two sentences
	title, short, about string
	// tone is how safe the mode is
	tone core.Tone
}

// deviceModes returns the three ways to offer this computer, the safest first.
func deviceModes(w *lang.Language) []deviceMode {
	return []deviceMode{
		{value: icebath.DeviceOff, title: w.T("Off"), short: w.T("nothing runs here"), tone: core.ToneGood,
			about: w.T("A remote agent cannot run anything on this computer. The server learns only that this computer is off.")},
		{value: icebath.DeviceAsk, title: w.T("Ask"), short: w.T("asks you before each action"), tone: core.ToneInfo,
			about: w.T("A remote agent asks you before each action on this computer. You allow it once, allow it for the session, or deny it.")},
		{value: icebath.DeviceAlways, title: w.T("Always"), short: w.T("runs commands without asking"), tone: core.ToneWarn,
			about: w.T("A remote agent runs commands on this computer without asking you. Choose it only for a server and agents you trust completely.")},
	}
}

// devicePage lists the ways to offer this computer with the mode in use marked, says whether this window offers it at all, and switches
// between them.
var devicePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	mode := kit.UseLoad(c, func(context.Context, core.Conn) (string, error) {
		client := app.Client()
		if client == nil {
			return "", core.ErrOffline
		}
		return client.DeviceMode(), nil
	}, nil)

	server := cmp.Or(link.Reach.Server, w.T("the server"))
	remote := link.Reach.Server != "" && !link.Reach.Local
	bridged := link.Has(icebath.DeviceBridge)
	offered := remote && bridged && mode.Value != "" && mode.Value != icebath.DeviceOff
	where, note, said := "", "", w.T("No")
	tone := core.ToneGood
	switch {
	case !remote:
		where = w.T("This window works with a server on this computer, so there is no other computer to offer this one to. The mode applies " +
			"once you connect to a server on another computer.")
		note = w.T("not offered: the server runs here")
	case !bridged:
		where = w.T("The server at %s does not take a computer from its clients, so this window offers it nothing.", server)
		note = w.T("not offered to this server")
		tone = core.ToneWarn
	case offered:
		where = w.T("This window offers this computer to the server at %s.", server)
		note = w.T("offered to %s", server)
		said = w.T("Yes, to %s", server)
		tone = core.ToneWarn
	default:
		where = w.T("The server at %s could use this computer, and this computer is off for it.", server)
		note = w.T("off for %s", server)
	}

	use := func(chosen deviceMode) {
		set := func(context.Context) error {
			client := app.Client()
			if client == nil {
				return core.ErrOffline
			}
			if err := client.SetDeviceMode(chosen.value); err != nil {
				return err
			}
			mode.Reload()
			return nil
		}
		if chosen.value != icebath.DeviceAlways {
			run.Do(w.T("This computer"), func(ctx context.Context, _ core.Conn) error { return set(ctx) })
			return
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Let remote agents act without asking?"), Danger: true, Action: w.T("Always allow"),
				Detail: chosen.about,
				About: w.T("Every command a remote agent sends then runs on this computer at once, with your files and your sign-ins. You can " +
					"switch back to Ask or Off at any time."),
				Run: set, Close: close})
		})
	}

	page := kit.PageProps{
		Title: w.T("This computer"), Note: note, Close: open.Close, Busy: run.Busy || (mode.Loading && mode.Ready),
		Actions: []kit.Action{
			{Key: "o", Title: w.T("servers"), Run: func() { nav.Open("server", "") }},
			{Key: "R", Title: w.T("refresh"), Run: mode.Reload},
		},
	}
	if !mode.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: mode.Problem == "", Problem: mode.Problem}))
	}
	modes := deviceModes(w)
	current := ""
	for _, each := range modes {
		if each.value == mode.Value {
			current = each.title
		}
	}
	return kit.Browse(kit.BrowseProps[deviceMode]{
		Page:   page,
		ID:     "device",
		Items:  modes,
		Choose: cmp.Or(strings.ToLower(strings.TrimSpace(open.Argument)), mode.Value),
		Row: func(each deviceMode) kit.Row {
			row := kit.Row{Key: each.value, Title: each.title, Note: each.short, Tone: each.tone, Find: each.about}
			if each.value == mode.Value {
				row.Badge = w.T("in use")
			}
			return row
		},
		Detail: func(each deviceMode) m.Node {
			var asks m.Node
			if each.value == icebath.DeviceOff {
				asks = kit.Quiet(th, w.T("Every request a remote server sends is refused, and the server learns nothing about this computer "+
					"but that it is off."))
			} else {
				asks = kit.Items(th, core.ToneInfo,
					w.T("Permission for one tool call. In Ask you answer it in the conversation, and in Always it is given at once for the session."),
					w.T("Running one command with bash on this computer under a permission it gave, and sending back what the command printed "+
						"and its exit code."),
					w.T("Stopping a command it started on this computer."),
					w.T("Dropping a permission for one tool call once that call ends."),
				)
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, each.title, each.about),
				kit.Facts([]kit.Fact{
					{Name: w.T("Mode in use"), Value: current},
					{Name: w.T("Server"), Value: link.Reach.Server, Code: true},
					{Name: w.T("Offered"), Value: said, Tone: tone},
				}),
				kit.Part(th, w.T("Where it applies"), kit.Quiet(th, where)),
				kit.Part(th, w.T("Requests a remote server may send"), asks),
				kit.Part(th, w.T("Good to know"), kit.Items(th, core.ToneInfo,
					w.T("A permission for the session lasts up to 12 hours."),
					w.T("Commands get this computer's environment, minus the variables with credentials and icebath's own variables."),
					w.T("A change of mode forgets every permission you gave, and Off also stops every command still running."),
					w.T("This computer keeps the mode in its own settings folder, so no server can set it or widen it."),
				)),
			)
		},
		Actions: func(each deviceMode) []kit.Action {
			return []kit.Action{{Key: "enter", Title: w.T("use"), Main: true,
				Off: off(each.value == mode.Value, w.T("This computer is offered this way already.")), Run: func() { use(each) }}}
		},
	})
})
