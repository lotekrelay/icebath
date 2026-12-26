package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	terminalv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
)

// sandboxSection is the settings section of where commands run.
const sandboxSection = "terminal"

// sandboxView is the view of where the agent's commands run: every place the profile can choose, whether each can run commands, and
// the one in use.
func sandboxView() View {
	return View{
		Target: "sandbox", Also: []string{"backends"}, Title: "Where commands run",
		About: "Choose the place the agent's commands run in, and get it ready", Group: GroupSafety,
		Words:  "sandbox backend container environment isolation execution remote image",
		Render: func(open Open) m.Node { return sandboxPage(open) },
	}
}

// sandboxNarrow splits what the sandbox view is opened with into the profile an "@profile" word gives and the words after it.
func sandboxNarrow(argument string) (profile, rest string) {
	argument = strings.TrimSpace(argument)
	if !strings.HasPrefix(argument, "@") {
		return "", argument
	}
	word, rest, _ := strings.Cut(argument, " ")
	return strings.TrimPrefix(word, "@"), strings.TrimSpace(rest)
}

// sandboxOpen reads what the sandbox view is opened with: an "@profile", then status, list, or use with a place, or the place to choose.
// It returns the profile and the place.
func sandboxOpen(argument string) (profile, place string) {
	profile, rest := sandboxNarrow(argument)
	word, after, _ := strings.Cut(rest, " ")
	switch strings.ToLower(word) {
	case "", "status", "list":
		return profile, ""
	case "use":
		return profile, strings.TrimSpace(after)
	}
	return profile, rest
}

// sandboxPage draws every place the profile's commands can run in with the checks of whether it can, switches the place in use, and
// prepares a place before its first use.
var sandboxPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	link := kit.UseLink(c)
	profile, place := sandboxOpen(open.Argument)
	folder := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return approvalsSelect(s).folder })
	where := folder
	if where == "" && (link.Reach.Local || link.Reach.Server == "") {
		where = app.Folder
	}
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*terminalv1.BackendsResponse, error) {
		return terminalv1connect.NewBackendServiceClient(conn).Backends(ctx, &terminalv1.BackendsRequest{Profile: profile, Folder: where})
	}, nil, profile, where)

	backends := listed.Value.GetBackends()
	choose := place
	if choose == "" {
		for _, backend := range backends {
			if backend.GetSelected() {
				choose = backend.GetName()
			}
		}
	}
	note := ""
	for _, backend := range backends {
		if backend.GetSelected() {
			note = w.T("In use: %s", cmp.Or(backend.GetTitle(), backend.GetName()))
		}
	}
	if variable := listed.Value.GetVariable(); variable != "" {
		note = w.T("%s picks the place", variable)
	}
	if profile != "" {
		note = strings.TrimSpace("@" + profile + "  " + note)
	}
	page := kit.PageProps{Title: w.T("Where commands run"), Note: note, Close: open.Close, Busy: run.Busy || (listed.Loading && listed.Ready),
		Actions: []kit.Action{{Key: "R", Title: w.T("refresh"), Run: listed.Reload}}}
	if len(backends) == 0 {
		page.Actions = append(page.Actions, kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(sandboxSection) }})
	}
	if !listed.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listed.Problem == "", Problem: listed.Problem}))
	}

	return kit.Browse(kit.BrowseProps[*terminalv1.Backend]{
		Page: page, ID: "sandbox", Items: backends, Choose: choose,
		Empty: kit.EmptyProps{Title: w.T("No place to run commands"),
			About:  w.T("There is no place where the agent's commands can run for this profile."),
			Action: &kit.Action{Title: w.T("Open the settings"), Run: func() { nav.Setting(sandboxSection) }}},
		Row: func(backend *terminalv1.Backend) kit.Row {
			row := kit.Row{Key: backend.GetName(), Title: kit.OneLine(cmp.Or(backend.GetTitle(), backend.GetName())),
				Note: kit.OneLine(cmp.Or(backend.GetWhy(), backend.GetState())), Tone: sandboxTone(backend), Find: backend.GetName()}
			if backend.GetSelected() {
				row.Badge = w.T("in use")
			}
			return row
		},
		Detail: func(backend *terminalv1.Backend) m.Node {
			override := ""
			if variable := listed.Value.GetVariable(); variable != "" && backend.GetSelected() {
				override = w.T("%s picks this place instead of the setting", variable)
			}
			// The check names share a column, so the states beside them line up.
			column := 0
			for _, check := range backend.GetChecks() {
				column = max(column, m.StringWidth(kit.OneLine(check.GetLabel())))
			}
			column = min(column, 24)
			checks := make([]m.Node, 0, len(backend.GetChecks()))
			for n, check := range backend.GetChecks() {
				tone := core.ToneGood
				if !check.GetOk() {
					tone = core.ToneError
				}
				parts := []m.Node{
					m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
						kit.Dot(th, tone),
						m.Text(kit.OneLine(check.GetLabel()), kit.Line().FGColor(th.FG).W(column+1).Fixed()),
						m.Text(kit.OneLine(check.GetState()), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
					),
					kit.Quiet(th, check.GetDetail()),
				}
				if fix := check.GetFix(); fix != "" && !check.GetOk() {
					parts = append(parts, m.Text(kit.Clean(fix), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
				}
				if key := check.GetSetting(); key != "" && !check.GetOk() {
					parts = append(parts, kit.Buttons("sandbox-check-"+strconv.Itoa(n),
						kit.Action{Title: w.T("open setting"), Run: func() { nav.Setting(key) }}))
				}
				checks = append(checks, m.Col(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100)}, parts...))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(backend.GetTitle(), backend.GetName())), backend.GetAbout()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Name"), Value: backend.GetName(), Code: true},
					{Name: w.T("State"), Value: backend.GetState(), Tone: sandboxTone(backend)},
					{Name: w.T("Why"), Value: backend.GetWhy(), Tone: core.ToneWarn},
					{Name: w.T("Preparing"), Value: backend.GetReadies()},
					{Name: w.T("Override"), Value: override, Tone: core.ToneWarn},
				}),
				kit.Part(th, w.T("Checks"), m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, checks...)),
			)
		},
		Actions: func(backend *terminalv1.Backend) []kit.Action {
			name := backend.GetName()
			title := cmp.Or(backend.GetTitle(), name)
			failed := ""
			for _, check := range backend.GetChecks() {
				if !check.GetOk() && check.GetSetting() != "" && failed == "" {
					failed = check.GetSetting()
				}
			}
			acts := []kit.Action{
				{Key: "enter", Title: w.T("use"), Main: true, Off: off(backend.GetSelected(), w.T("Commands run here already.")), Run: func() {
					run.Do(w.T("Where commands run"), func(ctx context.Context, conn core.Conn) error {
						answer, err := terminalv1connect.NewBackendServiceClient(conn).Use(ctx, &terminalv1.UseRequest{Backend: name, Profile: profile,
							Folder: where})
						if err != nil {
							return err
						}
						tone := core.ToneGood
						said := answer.GetNote()
						if answer.GetHeld() {
							tone = core.ToneWarn
							if variable := listed.Value.GetVariable(); variable != "" {
								said = strings.TrimSpace(said + " " + w.T("%s still picks another place.", variable))
							}
						}
						app.Notify(core.Note{Tone: tone, Title: w.T("Where commands run"), Text: said, Key: "sandbox"})
						return nil
					}, listed.Reload)
				}},
			}
			if backend.GetPrepares() {
				// Preparing can build or download a large image, so it says what it does and waits for the user's word.
				acts = append(acts, kit.Action{Key: "i", Title: w.T("prepare"), Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Prepare %s?", title), Action: w.T("Prepare"), Close: close,
							Detail: backend.GetReadies(), About: w.T("This can take several minutes and download a large image. You see each step as it runs."),
							Run: func(context.Context) error {
								nav.Ask(func(close func()) m.Node {
									return kit.Task(kit.TaskProps{Title: w.T("Prepare %s", title), Close: close, Done: listed.Reload,
										Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
											return sandboxPrepare(ctx, conn, &terminalv1.PrepareRequest{Backend: name, Profile: profile, Folder: where},
												tell, w.T("%s is ready.", title))
										}})
								})
								return nil
							}})
					})
				}})
			}
			if failed != "" {
				acts = append(acts, kit.Action{Key: "e", Title: w.T("fix setting"), Run: func() { nav.Setting(failed) }})
			}
			return append(acts,
				kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(cmp.Or(backend.GetSection(), sandboxSection)) }},
				kit.Action{Key: "c", Title: w.T("copy name"), Run: func() { clip.Copy(name) }},
			)
		},
	})
})

// sandboxTone returns the tone a place is drawn in: good when commands run there at once, an error when what it needs is missing, and
// a warning when it needs setting up.
func sandboxTone(backend *terminalv1.Backend) core.Tone {
	switch {
	case backend.GetReady():
		return core.ToneGood
	case backend.GetMissing():
		return core.ToneError
	}
	return core.ToneWarn
}

// sandboxPrepare prepares a place, telling each line of output, and returns ready when it ends well.
func sandboxPrepare(ctx context.Context, conn core.Conn, request *terminalv1.PrepareRequest, tell func(string), ready string) (string, error) {
	stream, err := terminalv1connect.NewBackendServiceClient(conn).Prepare(ctx, request)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	for {
		answer, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return ready, nil
		}
		if err != nil {
			return "", err
		}
		if line := answer.GetLine(); line != "" {
			tell(line)
		}
		if answer.GetDone() {
			if failure := answer.GetError(); failure != "" {
				return "", errors.New(failure)
			}
			return ready, nil
		}
	}
}
