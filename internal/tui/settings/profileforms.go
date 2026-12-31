package settings

import (
	"context"
	"crypto/rand"
	"os"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// aboutProps is what a dialog about a profile gets.
type aboutProps struct {
	profile string
	close   func()
	done    func() // Reads the profiles again.
}

// tell ends a dialog whose action worked, and says how it went.
func (p aboutProps) tell(l *link.Link, title string, out link.Outcome) {
	if out.Text() != "" {
		l.Tell(link.Notice{ID: "profile", Tone: out.Tone, Title: title, Body: out.Text()})
	}
	p.done()
	p.close()
}

var renameProfile = component.New(func(c *state.Ctx, p aboutProps) element.Node {
	l := state.Use(c, link.Current)
	rename := link.Do(c, link.Act[string]{Name: "Rename the profile", Inline: true, Done: func(_ string, out link.Outcome) { p.tell(l, "Rename the profile", out) },
		Call: func(ctx context.Context, conn link.Conn, to string) (link.Outcome, error) {
			done, err := profilev1connect.NewProfileServiceClient(conn).Rename(ctx, &profilev1.RenameRequest{Old: p.profile, New: strings.TrimSpace(to), Others: link.Consented(ctx), RequestId: rand.Text()})
			if n := done.GetWindows(); n > 0 && !link.Consented(ctx) {
				return link.Outcome{Ask: &link.Question{Title: "Rename " + p.profile + " anyway?", Text: count(n, "other window holds the profile and moves", "other windows hold the profile and move") + " to the new name.", Yes: "Rename"}}, nil
			}
			if err != nil {
				return link.Outcome{}, err
			}
			return follow(ctx, conn, l, p.profile, done.GetName(), ended("Renamed "+p.profile+" to "+done.GetName()+".", done.GetDone(), done.GetFailed(), "")), nil
		}})
	return ask(entry{title: "Rename " + p.profile, label: "New name", yes: "Rename", start: p.profile, hint: "The default profile keeps its name and gets a name to show.", send: rename.Submit, close: p.close})
})

var describing = component.New(func(c *state.Ctx, p aboutProps) element.Node {
	l := state.Use(c, link.Current)
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*profilev1.DescribeResponse, error) {
		return profilev1connect.NewProfileServiceClient(conn).Describe(ctx, &profilev1.DescribeRequest{Name: p.profile})
	}, p.profile)
	save := link.Do(c, link.Act[string]{Name: "Save the description", Inline: true, Done: func(_ string, out link.Outcome) { p.tell(l, "Description", out) },
		Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
			text = strings.TrimSpace(text)
			_, err := profilev1connect.NewProfileServiceClient(conn).Describe(ctx, &profilev1.DescribeRequest{Name: p.profile, Text: text, Clear: text == "", RequestId: rand.Text()})
			return link.Outcome{}, err
		}})
	return loaded(now, p.close, func(d *profilev1.DescribeResponse) element.Node {
		start := ""
		if len(d.GetProfiles()) > 0 {
			start = d.GetProfiles()[0].GetDescription()
		}
		return ask(entry{title: "Description of " + p.profile, about: "What the profile is good at. An agent that hands out work reads it to pick a profile.", label: "Description", yes: "Save", start: start,
			hint: "An empty text removes it.", blank: true, send: save.Submit, close: p.close})
	})
})

var persona = component.New(func(c *state.Ctx, p aboutProps) element.Node {
	l := state.Use(c, link.Current)
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*profilev1.PersonaResponse, error) {
		return profilev1connect.NewProfileServiceClient(conn).Persona(ctx, &profilev1.PersonaRequest{Name: p.profile})
	}, p.profile)
	save := link.Do(c, link.Act[string]{Name: "Save the persona", Inline: true, Done: func(_ string, out link.Outcome) { p.tell(l, "Persona", out) },
		Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
			done, err := profilev1connect.NewProfileServiceClient(conn).Persona(ctx, &profilev1.PersonaRequest{Name: p.profile, Text: &text})
			return link.Outcome{Said: "Saved the persona of " + p.profile + ".", Detail: done.GetPath()}, err
		}})
	return loaded(now, p.close, func(r *profilev1.PersonaResponse) element.Node {
		return ask(entry{title: "Persona of " + p.profile, label: "Who the agent is in this profile", yes: "Save", start: r.GetText(), long: true, blank: true, send: save.Submit, close: p.close})
	})
})

// loaded shows a dialog once what it starts with arrived, and until then a dialog that says how the reading goes.
func loaded[T any](d link.Data[T], close func(), view func(T) element.Node) element.Node {
	if value, has := d.Value(); has {
		return view(value)
	}
	return ui.Dialog(component.DialogProps{Label: "Reading", Width: 50, Open: state.Bind(true, func(bool) { close() })}, ui.Show(d, view))
}

// making is what a new profile gets.
type making struct {
	name, about string
	from        string // The profile to copy, empty for a fresh one.
	all         bool   // Copies every file but the sessions, not the settings alone.
	channels    bool   // Copies the chat apps too.
	bare        bool   // Gets no keys, sign-ins and model settings.
	own         bool   // Gets a copy of the sign-ins, which it borrows otherwise.
	noSkills    bool
	sync        bool // Keeps the agent settings it imports in step with where they came from.
}

func (m making) request() *profilev1.CreateRequest {
	copies := m.from != ""
	return &profilev1.CreateRequest{Name: strings.TrimSpace(m.name), Description: strings.TrimSpace(m.about), From: m.from, Clone: copies, All: copies && m.all, Channels: copies && m.channels,
		NoCredentials: m.bare, Isolated: m.own && !m.bare, NoSkills: m.noSkills, SyncImports: m.sync, RequestId: rand.Text()}
}

type newProfileProps struct {
	aboutProps
	known link.Data[known]
}

// newProfile makes a profile, fresh or as a copy of another one.
var newProfile = component.New(func(c *state.Ctx, p newProfileProps) element.Node {
	l := state.Use(c, link.Current)
	create := link.Do(c, link.Act[making]{Name: "Create the profile", Inline: true, Done: func(_ making, out link.Outcome) { p.tell(l, "New profile", out) },
		Call: func(ctx context.Context, conn link.Conn, m making) (link.Outcome, error) {
			done, err := profilev1connect.NewProfileServiceClient(conn).Create(ctx, m.request())
			out := link.Outcome{Said: "The profile " + done.GetProfile().GetName() + " is there. Enter on its row switches to it.", Detail: strings.Join(done.GetNotes(), "\n")}
			if len(done.GetWarnings()) > 0 {
				out.Tone, out.Next = link.Warned, strings.Join(done.GetWarnings(), "\n")
			}
			return out, err
		}})
	all, _ := p.known.Value()
	sources := []component.Choice[string]{{Item: component.Item{ID: "none", Label: "Nothing, start fresh"}}}
	for _, one := range all.GetProfiles() {
		sources = append(sources, component.Choice[string]{Item: component.Item{ID: "from " + one.GetName(), Label: one.GetName(), Description: one.GetDescription()}, Value: one.GetName()})
	}
	start, title := making{from: p.profile}, "New profile"
	if p.profile != "" {
		start.name, title = p.profile+"-copy", "Copy "+p.profile
	}
	return ui.Dialog(component.DialogProps{Title: title, Width: style.Clamp(40, style.Full-6, 72), Open: state.Bind(true, func(bool) { p.close() })},
		component.Form(component.FormProps[making]{Action: create.Submit, Field: component.Field[making]{Value: state.Default(start)}, Render: func(m state.Binding[making]) element.Node {
			check := func(label, why string, at func(*making) *bool) element.Node {
				return component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Key: label, Label: label, Tooltip: why}, Value: m.Field(at)}})
			}
			text := func(label string, first bool, at func(*making) *string) element.Node {
				return component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: label, AutoFocus: first}, Required: first, Value: m.Field(at)}}})
			}
			var boxes []element.Node
			if m.Get().from != "" {
				boxes = append(boxes, check("Every file, not the settings alone", "The sessions stay out.", func(m *making) *bool { return &m.all }),
					check("Its chat apps too", "A bot can belong to one profile only.", func(m *making) *bool { return &m.channels }))
			}
			boxes = append(boxes, check("Without keys, sign-ins and model settings", "The new profile starts without a provider.", func(m *making) *bool { return &m.bare }))
			if !m.Get().bare {
				boxes = append(boxes, check("With its own copy of the sign-ins", "It borrows those of the default profile otherwise.", func(m *making) *bool { return &m.own }))
			}
			boxes = append(boxes, check("Without the bundled skills", "", func(m *making) *bool { return &m.noSkills }),
				check("Keep imported agent settings in sync", "", func(m *making) *bool { return &m.sync }))
			return component.Col(component.Props{Gap: 1},
				text("Name", true, func(m *making) *string { return &m.name }), text("What it is good at", false, func(m *making) *string { return &m.about }),
				ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: sources},
					Field: component.Field[string]{Props: component.Props{Label: "Copy the settings of"}, Value: m.Field(func(m *making) *string { return &m.from })}}),
				component.Col(component.Props{}, boxes...),
				component.Row(component.Props{}, component.Button(component.ButtonProps{Label: "Create", Submit: true})))
		}}))
})

// source is where a profile comes from, and the name it gets.
type source struct{ at, name string }

type sourceProps struct {
	title, about, label, hint, yes string
	submit                         func(context.Context, source) error
	progress                       element.Node
	close                          func()
}

// fromWhere asks for a place and an optional name.
var fromWhere = component.New(func(c *state.Ctx, p sourceProps) element.Node {
	return ui.Dialog(component.DialogProps{Title: p.title, Width: style.Clamp(40, style.Full-6, 76), Open: state.Bind(true, func(bool) { p.close() })},
		component.Form(component.FormProps[source]{Action: p.submit, Field: component.Field[source]{Value: state.Default(source{})}, Render: func(s state.Binding[source]) element.Node {
			text := func(label, hint string, first bool, at func(*source) *string) element.Node {
				return component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: label, AutoFocus: first}, Hint: hint, Required: first, Value: s.Field(at)}}})
			}
			return component.Col(component.Props{Gap: 1}, component.Text(p.about, ui.Prose), text(p.label, p.hint, true, func(s *source) *string { return &s.at }),
				text("Name of the profile", "Leave it empty to keep the name it comes with.", false, func(s *source) *string { return &s.name }),
				p.progress, component.Row(component.Props{}, component.Button(component.ButtonProps{Label: p.yes, Submit: true})))
		}}))
})

// sent says how far an upload is.
func sent(words *lang.Language, d link.Doing[source, icebath.Transfer]) element.Node {
	if !d.Pending() || d.State().Bytes == 0 {
		return nil
	}
	return ui.Quiet("Sent " + words.Size(float64(d.State().Bytes)))
}

// importing makes a profile from an archive on this computer.
var importing = component.New(func(c *state.Ctx, p aboutProps) element.Node {
	l, words := state.Use(c, link.Current), link.Words(c)
	bring := link.Task(c, link.Job[source, icebath.Transfer]{Name: "Import the profile", Inline: true, Done: func(_ source, out link.Outcome) { p.tell(l, "Import a profile", out) },
		Run: func(ctx context.Context, w *icebath.Client, s source, tell func(icebath.Transfer)) (link.Outcome, error) {
			archive, err := os.Open(onDisk(s.at))
			if err != nil {
				return link.Outcome{Tone: link.Broke, Said: "The archive cannot be read on this computer.", Detail: err.Error()}, nil
			}
			defer archive.Close()
			stored, err := w.UploadProfile(ctx, archive, tell)
			if err != nil {
				return link.Outcome{}, err
			}
			done, err := profilev1connect.NewProfileServiceClient(link.ConnOf(ctx, w)).Import(ctx, &profilev1.ImportRequest{Upload: stored.ID, Name: strings.TrimSpace(s.name), RequestId: rand.Text()})
			return link.Outcome{Said: "The profile " + done.GetName() + " is there.", Detail: done.GetPath()}, err
		}})
	return fromWhere(sourceProps{title: "Import an archive", about: "Makes a new profile from an archive that Export wrote. It holds no keys and no sign-ins, so the profile needs its own.", label: "Archive on this computer",
		hint: "A .tar.gz file", yes: "Import", submit: bring.Submit, progress: sent(words, bring), close: p.close})
})

// installing makes a profile from a distribution, once the person read what the server says it would do.
var installing = component.New(func(c *state.Ctx, p aboutProps) element.Node {
	l, words := state.Use(c, link.Current), link.Words(c)
	bring := link.Task(c, link.Job[source, icebath.Transfer]{Name: "Install the distribution", Inline: true, Done: func(_ source, out link.Outcome) { p.tell(l, "Install a distribution", out) },
		Run: func(ctx context.Context, w *icebath.Client, s source, tell func(icebath.Transfer)) (link.Outcome, error) {
			service := profilev1connect.NewProfileServiceClient(link.ConnOf(ctx, w))
			at, name, upload := strings.TrimSpace(s.at), strings.TrimSpace(s.name), ""
			// A folder of this computer means nothing to a server on another one, so it is packed and sent.
			if info, err := os.Stat(onDisk(at)); err == nil && info.IsDir() {
				at = onDisk(at)
				if l.At(ctx).Remote() {
					stored, err := w.UploadDistribution(ctx, at, tell)
					if err != nil {
						return link.Outcome{}, err
					}
					at, upload = "", stored.ID
				}
			}
			planned, err := service.Plan(ctx, &profilev1.PlanRequest{Source: at, Upload: upload, Name: name})
			if err != nil {
				return link.Outcome{}, err
			}
			plan := planned.GetPlan()
			if !link.Consented(ctx) {
				return link.Outcome{Ask: &link.Question{Title: "Install " + strings.TrimSpace(plan.GetManifest().GetName()+" "+plan.GetManifest().GetVersion()) + "?", Text: planText(plan), Yes: "Install", Danger: plan.GetExisting()}}, nil
			}
			done, err := service.Install(ctx, &profilev1.InstallRequest{Source: at, Upload: upload, Name: name, Force: plan.GetExisting(), RequestId: rand.Text()})
			return link.Outcome{Said: "The profile " + done.GetPlan().GetManifest().GetName() + " is there.", Detail: done.GetPlan().GetTarget()}, err
		}})
	return fromWhere(sourceProps{title: "Install a distribution", about: "A distribution is a profile somebody shares: its settings, skills and persona. You see what it does before anything is installed.", label: "Where it is",
		hint: "A git address, owner/name on GitHub, or a folder", yes: "Look at it", submit: bring.Submit, progress: sent(words, bring), close: p.close})
})

// planText says what installing a distribution does, from the server's plan.
func planText(plan *profilev1.Plan) string {
	m := plan.GetManifest()
	lines := []string{m.GetDescription(), "It comes from " + plan.GetProvenance() + " and goes to " + plan.GetTarget() + "."}
	if plan.GetExisting() {
		kept := "Its settings are replaced."
		if plan.GetPreservesConfig() {
			kept = "Its settings are kept."
		}
		lines = append(lines, "A profile with this name is there already, and the files of the distribution replace those it has. "+kept)
	}
	if plan.GetHasCron() {
		lines = append(lines, "It brings scheduled jobs.")
	}
	for _, need := range m.GetEnv() {
		if need.GetRequired() && !need.GetSet() {
			lines = append(lines, "It needs "+need.GetName()+": "+need.GetDescription())
		}
	}
	return strings.Join(slices.DeleteFunc(lines, func(line string) bool { return line == "" }), "\n")
}
