package chats

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// format is one of the formats of SaveRequest.format, with the options of the request that go with it.
type format struct {
	name, title, about string
	prompts            bool // It can hold the person's messages alone.
	lineage            bool // It can hold the parts of a conversation that a summary replaced.
	remove             bool // The server can delete the conversation once the file checks out.
	uploads            bool // It goes to the destinations too, and masks secrets unless it is asked to leave them.
}

var formats = []format{
	{name: "md", title: "Markdown", about: "To read, and to keep as notes.", prompts: true, lineage: true, remove: true},
	{name: "jsonl", title: "JSON lines", about: "Everything, for another icebath to import.", prompts: true},
	{name: "html", title: "Web page", about: "One page to open in a browser."},
	{name: "qmd", title: "Markdown for qmd", about: "Notes with the header the qmd search reads.", lineage: true, remove: true},
	{name: "trace", title: "Agent trace", about: "For programs that show agent traces.", uploads: true},
	{name: "trajectory", title: "Training trajectory", about: "One line of training data.", lineage: true, uploads: true},
}

// wanted is what the person chose to export.
type wanted struct {
	Format  string
	Place   string // The name of a destination, empty for a file on this computer.
	Folder  string
	Prompts bool
	Lineage bool
	Mask    bool
	Force   bool
	Remove  bool
	Keep    bool
	Values  map[string]string // The fields of the destination.
}

func (w wanted) format() format {
	at := max(slices.IndexFunc(formats, func(f format) bool { return f.name == w.Format }), 0)
	return formats[at]
}

// request returns what the server is asked for. Options the format does not have stay out.
func (w wanted) request(s *sessionsv1.Session) *sessionsv1.SaveRequest {
	f := w.format()
	r := &sessionsv1.SaveRequest{Format: f.name, Session: s.GetId(), Profile: s.GetProfile(), Prompts: f.prompts && w.Prompts, Lineage: f.lineage && w.Lineage,
		Redact: w.Mask, Raw: f.uploads && !w.Mask, DeleteAfter: f.remove && w.Remove}
	if f.uploads && w.Place != "" {
		r.Destination, r.Values, r.Keep = w.Place, map[string]string{}, w.Keep
		for key, value := range w.Values {
			if value != "" {
				r.Values[key] = value
			}
		}
		r.Keep = w.Keep && len(r.Values) > 0
	}
	return r
}

type exportProps struct {
	session *sessionsv1.Session
	leave   func()
	change  func()
}

// export saves a conversation to this computer in any format, or has the server send it to one of its destinations.
var export = component.New(func(c *state.Ctx, p exportProps) element.Node {
	l, words := state.Use(c, link.Current), link.Words(c)
	places := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Destination, error) {
		all, err := sessionsv1connect.NewSessionServiceClient(conn).Destinations(ctx, &sessionsv1.DestinationsRequest{Profile: p.session.GetProfile()})
		return all.GetDestinations(), err
	}, p.session.GetProfile())
	finish := func(title string) func(wanted, link.Outcome) {
		return func(w wanted, out link.Outcome) {
			l.Tell(link.Notice{Tone: out.Tone, Title: title, Body: out.Text()})
			if w.Remove {
				p.change()
			}
			p.leave()
		}
	}
	save := link.Task(c, link.Job[wanted, icebath.Transfer]{Name: "Export the conversation", Inline: true, Done: finish("Exported " + named(p.session)),
		Run: func(ctx context.Context, w *icebath.Client, want wanted, tell func(icebath.Transfer)) (link.Outcome, error) {
			var lines []string
			tone := link.Good
			files, err := w.SaveSessions(ctx, want.request(p.session), icebath.SaveOptions{Path: strings.TrimSpace(want.Folder), Overwrite: want.Force, Progress: tell,
				Said: func(line string, t sessionsv1.Tone) { lines, tone = append(lines, line), max(tone, toned(t)) }})
			saved := make([]string, len(files))
			for i, file := range files {
				saved[i] = tilde(file.Path) + ", " + words.Size(float64(file.Size))
			}
			if err != nil {
				return link.Outcome{Detail: strings.Join(saved, "\n")}, err
			}
			if len(files) == 0 {
				return link.Judge(false, cmp.Or(strings.Join(lines, "\n"), "The server made no file."), ""), nil
			}
			return link.Outcome{Tone: tone, Said: strings.Join(saved, "\n"), Detail: strings.Join(lines, "\n")}, nil
		}})
	send := link.Task(c, link.Job[wanted, []string]{Name: "Send the conversation", Inline: true, Done: finish("Sent " + named(p.session)), Run: link.Drain(
		func(ctx context.Context, conn link.Conn, want wanted) (icebath.Stream[sessionsv1.SaveResponse], error) {
			return sessionsv1connect.NewSessionServiceClient(conn).Save(ctx, want.request(p.session))
		},
		func(_ wanted, lines []string, m *sessionsv1.SaveResponse) ([]string, *link.Outcome) {
			if m.GetLine() != "" {
				lines = append(slices.Clip(lines), m.GetLine())
			}
			if !m.GetDone() {
				return lines, nil
			}
			out := link.Judge(!m.GetFailed(), strings.Join(lines, "\n"), "")
			if out.OK() && m.GetTone() != sessionsv1.Tone_TONE_UNSPECIFIED {
				out.Tone = toned(m.GetTone())
			}
			return lines, &out
		})})
	folder := ""
	if all, err := icebath.Folders(icebath.DownloadSessions, ""); err == nil && len(all) > 0 {
		folder = tilde(all[0])
	}
	return component.Form(component.FormProps[wanted]{Value: state.Default(wanted{Format: formats[0].name, Mask: true}),
		Action: func(ctx context.Context, w wanted) error {
			if w.format().uploads && w.Place != "" {
				return send.Submit(ctx, w)
			}
			return save.Submit(ctx, w)
		},
		Render: func(w state.Binding[wanted]) element.Node {
			return exportForm(formProps{form: w, folder: folder, places: places, busy: save.Pending() || send.Pending(), stop: func() { save.Cancel(); send.Cancel() }, leave: p.leave,
				got: words.Size(float64(save.State().Bytes))})
		}})
})

type formProps struct {
	form   state.Binding[wanted]
	folder string // Where a file goes when the person names no folder.
	places link.Data[[]*sessionsv1.Destination]
	busy   bool
	got    string
	stop   func()
	leave  func()
}

var exportForm = component.New(func(c *state.Ctx, p formProps) element.Node {
	form := state.Use(c, component.FormStatus)
	w := p.form.Get()
	f := w.format()
	choices := make([]component.Choice[string], len(formats))
	for i, one := range formats {
		choices[i] = component.Choice[string]{Label: one.title, Description: one.about, Value: one.name}
	}
	fields := []element.Node{component.RadioGroup(component.RadioGroupProps[string]{Label: "Format", AutoFocus: true, Value: p.form.Field(func(w *wanted) *string { return &w.Format }), Options: choices})}
	all, _ := p.places.Value()
	all = slices.DeleteFunc(slices.Clone(all), func(d *sessionsv1.Destination) bool { return !slices.Contains(d.GetFormats(), f.name) })
	var place *sessionsv1.Destination
	if f.uploads {
		where := []component.Choice[string]{{Label: "This computer", Value: ""}}
		for _, d := range all {
			where = append(where, component.Choice[string]{Label: d.GetTitle(), Description: d.GetAbout(), Value: d.GetName()})
			if d.GetName() == w.Place {
				place = d
			}
		}
		fields = append(fields, component.RadioGroup(component.RadioGroupProps[string]{Label: "Where to", Value: p.form.Field(func(w *wanted) *string { return &w.Place }), Options: where}))
		if err := p.places.Err(); err != nil {
			fields = append(fields, ui.Status(ui.Failed, "The other places could not be read. "+link.Sentence(err)))
		}
	}
	var toggles []element.Node
	toggle := func(label string, at func(*wanted) *bool) {
		toggles = append(toggles, component.Checkbox(component.ToggleProps{Label: label, Value: p.form.Field(at)}))
	}
	if place == nil { // It stands under the folder, where a small window still shows it with the refusal that asks for it.
		toggle("Replace a file that is there", func(w *wanted) *bool { return &w.Force })
	}
	toggle("Mask keys, tokens and passwords", func(w *wanted) *bool { return &w.Mask })
	if f.prompts {
		toggle("Only what you wrote", func(w *wanted) *bool { return &w.Prompts })
	}
	if f.lineage {
		toggle("With the earlier parts a summary replaced", func(w *wanted) *bool { return &w.Lineage })
	}
	if place != nil {
		keeps := false
		for _, field := range place.GetFields() {
			keeps = keeps || field.GetKeeps()
			fields = append(fields, uploadField(uploadProps{p.form, field}).Key(place.GetName()+"/"+field.GetKey()))
		}
		if keeps {
			toggle("Keep these values for the next time", func(w *wanted) *bool { return &w.Keep })
		}
	} else {
		fields = append(fields, component.Input(component.InputProps{Label: "Folder", Placeholder: p.folder, Value: p.form.Field(func(w *wanted) *string { return &w.Folder })}))
		if f.remove {
			toggle("Delete the conversation once the file is safe", func(w *wanted) *bool { return &w.Remove })
		}
	}
	fields = append(fields, component.Col(component.Props{FlexShrink: style.Off}, toggles...))
	does := "Export"
	if place != nil {
		does = "Send"
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
		component.ScrollView(component.ScrollViewProps{Label: "Options", Style: style.Merge(ui.Fill, style.Style{FlexBasis: style.Auto})}, component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, fields...)),
		buttons(does, form.Pending, p.got, p.stop, p.leave))
})

type uploadProps struct {
	form  state.Binding[wanted]
	field *sessionsv1.UploadField
}

// uploadField is the control for one thing a destination asks for.
var uploadField = component.New(func(c *state.Ctx, p uploadProps) element.Node {
	key := p.field.GetKey()
	value := state.Bind(p.form.Get().Values[key], func(next string) {
		p.form.Update(func(w wanted) wanted {
			w.Values = maps.Clone(w.Values)
			if w.Values == nil {
				w.Values = map[string]string{}
			}
			w.Values[key] = next
			return w
		})
	})
	if p.field.GetToggle() {
		return component.Checkbox(component.ToggleProps{Label: p.field.GetTitle(), Hint: p.field.GetAbout(), Value: state.Bind(value.Get() == "true", func(on bool) {
			if on {
				value.Set("true")
			} else {
				value.Set("")
			}
		})})
	}
	input := component.InputProps{Label: p.field.GetTitle(), Hint: p.field.GetAbout(), Value: value, Required: p.field.GetNeeded() && !p.field.GetSaved()}
	if p.field.GetSaved() {
		input.Placeholder = "Saved. Leave it empty to use what is saved."
	}
	if p.field.GetSecret() {
		input.Mask = '•'
	}
	return component.Input(input)
})

// buttons ends a form: what it does, and a way out, which stops the work while it runs.
func buttons(does string, busy bool, progress string, stop, leave func()) element.Node {
	out := ui.Can("Cancel", "", leave)
	var far element.Node
	if busy {
		out = ui.Can("Stop", "", stop)
		if progress != "" {
			far = ui.Quiet(progress)
		}
	}
	submit := component.ButtonProps{Label: does, Submit: true, State: style.Busy.If(busy)}
	submit.Material, submit.Tone = style.Solid, style.Primary
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off, AlignItems: style.Center}, component.Button(submit), ui.Button(out, false), far)
}
