package views

import (
	"cmp"
	"context"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	camofoxv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/camofox/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/camofox/v1/camofoxv1connect"
)

// camofoxSection is the settings section of the Camofox server.
const camofoxSection = "browser.camofox"

// camofoxView shows the Camofox browser server the agent browses with, and sets it up.
func camofoxView() View {
	return View{
		Target: "camofox", Title: "Camofox", About: "The Camofox browser server the agent browses with", Group: GroupWorkspace,
		Words:  "firefox browser server vnc stealth",
		Render: func(open Open) m.Node { return camofoxPage(open) },
	}
}

// camofoxPage draws where the Camofox server is, whether it answers and where to watch its browser, and saves its address and key.
// It honors an "@profile" first in its argument, and setup with an address after it opens the form with that address.
var camofoxPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	profile, rest := desktopSplit(open.Argument)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*camofoxv1.StatusResponse, error) {
		return camofoxv1connect.NewCamofoxServiceClient(conn).Status(ctx, &camofoxv1.StatusRequest{Profile: profile})
	}, nil, profile)
	opened := m.UseRef(c, false)
	st := status.Value

	setup := func(address string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Set up Camofox"), Action: w.T("Save"), Close: close,
				About: w.T("Camofox is a browser server that runs separately, on this computer or elsewhere. icebath does not install or start " +
					"it. Give the address it listens at, and its API key if the server asks for a key."),
				Fields: []kit.Field{
					{Key: "url", Label: w.T("Address"), Hint: "http://localhost:9377", Value: cmp.Or(address, st.GetUrl()),
						Help: w.T("Leave it blank for the local default address.")},
					{Key: "key", Label: w.T("API key"), Kind: kit.FieldSecret,
						Help: w.T("The key the server reads from CAMOFOX_API_KEY. Leave it blank to keep the saved key.")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					saved, err := core.Call(app, func(_ context.Context, conn core.Conn) (*camofoxv1.SetupResponse, error) {
						return camofoxv1connect.NewCamofoxServiceClient(conn).Setup(ctx, &camofoxv1.SetupRequest{Profile: profile,
							Url: strings.TrimSpace(values["url"]), ApiKey: strings.TrimSpace(values["key"])})
					})
					if err != nil {
						return err
					}
					status.Reload()
					tone, text := core.ToneGood, w.T("Saved. The agent can use the Camofox tools from its next reply.")
					if !saved.GetStatus().GetReachable() {
						tone, text = core.ToneWarn, w.T("Saved, but the server at %s does not answer yet. Check that Camofox runs there.",
							saved.GetStatus().GetUrl())
					}
					app.Notify(core.Note{Tone: tone, Title: w.T("Camofox"), Text: text, Key: "camofox"})
					return nil
				},
			})
		})
	}

	// The setup verb opens the form once the saved state is known, with the address the argument gives.
	verb, address, _ := strings.Cut(rest, " ")
	m.UseEffect(c, func() m.Cleanup {
		if strings.EqualFold(strings.TrimSpace(verb), "setup") && status.Ready && !opened.Current {
			opened.Current = true
			setup(strings.TrimSpace(address))
		}
		return nil
	}, status.Ready)

	note := ""
	switch {
	case st.GetUrl() == "":
	case st.GetReachable():
		note = w.T("answers")
	default:
		note = w.T("does not answer")
	}
	if profile != "" {
		note = strings.TrimSpace(w.T("profile %s", profile) + "  " + note)
	}
	page := kit.PageProps{
		Title: w.T("Camofox"), Note: note, Close: open.Close, Busy: status.Loading && status.Ready,
		Actions: []kit.Action{
			{Key: "e", Title: w.T("set up"), Main: true, Run: func() { setup("") }},
			{Key: "t", Title: w.T("check"), Run: status.Reload, Off: off(st.GetUrl() == "", w.T("No Camofox server is set up yet."))},
			{Key: "o", Title: w.T("watch"), Run: func() { nav.Link(st.GetVnc()) },
				Off: off(st.GetVnc() == "", w.T("The server does not offer a way to watch its browser."))},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(camofoxSection) }},
		},
	}
	switch {
	case !status.Ready:
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: status.Problem == "", Problem: status.Problem}))
	case st.GetUrl() == "":
		return kit.Page(page, kit.Empty(kit.EmptyProps{Title: w.T("No Camofox server is set up"),
			About: w.T("Camofox is a browser server the agent can browse through, with its own Firefox and its own sign-ins. Start it " +
				"yourself, then give icebath its address."),
			Action: &kit.Action{Title: w.As("verb", "Set up"), Run: func() { setup("") }}}))
	}
	answer, tone := w.T("Yes"), core.ToneGood
	about := w.T("The agent's Camofox tools browse through this server.")
	if !st.GetReachable() {
		answer, tone = w.T("No"), core.ToneError
		about = w.T("The server does not answer, so the agent's Camofox tools cannot browse. Check that Camofox runs at this address.")
	}
	return kit.Page(page, kit.Scroll("camofox",
		kit.Heading(th, st.GetUrl(), about),
		kit.Facts([]kit.Fact{
			{Name: w.T("Answers"), Value: answer, Tone: tone},
			{Name: w.T("Camofox user"), Value: st.GetIdentity()},
			{Name: w.T("Watch at"), Value: st.GetVnc(), Code: true},
		}),
		kit.Part(th, w.T("Good to know"), kit.Items(th, core.ToneInfo,
			w.T("icebath does not install or start Camofox. It saves where the server listens and the key for it."),
			w.T("The settings decide whether sessions share a Camofox user, and set its tab groups, cookies and Docker routing."),
		)),
		kit.Buttons("camofox-act", page.Actions...),
	))
})
