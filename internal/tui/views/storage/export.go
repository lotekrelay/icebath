package storage

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Which sessions an export includes.
const (
	takeAll  = "all"
	takeOne  = "one"
	takeSome = "some"
)

// Where an export goes.
const (
	placeHere   = "here"
	placeServer = "server"
	placeUpload = "upload"
)

// saveForm has the export form's values.
type saveForm struct {
	take    string // Which sessions to export: all, one, or the filter's matches
	session chosen // Session to export when take is takeOne
	format  string // File format
	place   string // Where the files go
	folder  string // Folder on this computer, or file or folder on the server's computer. Empty means the default folder.
	replace bool   // Replaces existing files
	prompts bool   // Exports only the user's messages
	lineage bool   // Puts continued sessions into the same file
	masked  bool   // Hides keys and passwords
	remove  bool   // Deletes the session after saving it
	to      sending
}

// saving is the export tab's state.
type saving struct {
	profile string
	form    *state.Store[saveForm]
	narrow  *narrowing
}

func newSaving(profile string) *saving {
	return &saving{
		profile: profile,
		form:    state.NewStore(saveForm{take: takeAll, format: "md", place: placeHere, masked: true}),
		narrow:  newNarrowing(profile, sessionsv1.FilterUse_FILTER_USE_EXPORT, nil),
	}
}

// fill sets the form from the /storage export options.
func (s *saving) fill(given asked) {
	s.form.Update(func(f saveForm) saveForm {
		if named := given.word(1); named != "" {
			f.take, f.session = takeOne, chosen{id: named}
		}
		if values := given.conditionsOf(); values != nil {
			s.narrow.values.Set(values)
			if f.take == takeAll {
				f.take = takeSome
			}
		}
		f.format = kit.Or(given.value("format"), f.format)
		if out := given.value("output"); out != "" && out != "-" {
			f.place, f.folder = placeServer, out
		}
		if to := given.value("upload"); to != "" {
			f.place, f.to.name = placeUpload, to
		}
		for _, pair := range given.options["set"] {
			if key, value, ok := strings.Cut(pair, "="); ok {
				if f.to.values == nil {
					f.to.values = map[string]string{}
				}
				f.to.values[key] = value
			}
		}
		f.to.keep = given.has("keep")
		f.prompts, f.lineage, f.masked = given.has("prompts"), given.has("lineage"), !given.has("raw")
		f.replace, f.remove = given.has("force"), given.has("delete")
		return f
	})
}

// formats returns the export formats, with the human-readable formats first.
func formats() []component.Choice[string] {
	choice := func(value, label, about string) component.Choice[string] {
		return component.Choice[string]{Item: component.Item{Label: label, Description: about}, Value: value}
	}
	return []component.Choice[string]{
		choice("md", "Markdown", kit.T("A readable document for each session.")),
		choice("html", "HTML", kit.T("A page to open in a browser.")),
		choice("jsonl", "JSONL", kit.T("A backup of everything, which \"Import\" can restore.")),
		choice("qmd", "QMD", kit.T("Markdown with a header for note collections.")),
		choice("trace", kit.T("Agent trace"), kit.T("The agent's steps, for trace viewers. It can be uploaded.")),
		choice("trajectory", kit.T("Trajectory"), kit.T("A conversation for training a model. It can be uploaded.")),
	}
}

// is reports whether the form's format is one of formats.
func (f saveForm) is(formats ...string) bool {
	for _, format := range formats {
		if f.format == format {
			return true
		}
	}
	return false
}

// filter returns the form's session filter, or nil when the form exports all sessions or a single session.
func (s *saving) filter(ctx context.Context, env *kit.Env) (*sessionsv1.Filter, error) {
	if s.form.Get().take != takeSome {
		return nil, nil
	}
	values, err := s.narrow.started(ctx, env)
	if err != nil {
		return nil, err
	}
	parsed, err := s.narrow.read(ctx, env, s.narrow.use, values)
	if err != nil {
		return nil, err
	}
	var wrong []string
	for _, p := range parsed.GetProblems() {
		wrong = append(wrong, p.GetError())
	}
	if len(wrong) > 0 {
		return nil, errors.New(strings.Join(wrong, " "))
	}
	return parsed.GetFilter(), nil
}

// request builds the form's request. It omits options that the format does not support.
func (s *saving) request(ctx context.Context, env *kit.Env) (*sessionsv1.SaveRequest, error) {
	f := s.form.Get()
	if f.take == takeOne && f.session.id == "" {
		return nil, errors.New(kit.T("Choose the session to export first."))
	}
	filter, err := s.filter(ctx, env)
	if err != nil {
		return nil, err
	}
	r := &sessionsv1.SaveRequest{
		Format: f.format, Filter: filter, Profile: s.profile, Redact: f.masked, Raw: !f.masked,
		Prompts: f.prompts && f.is("md", "jsonl"), Lineage: f.lineage && f.is("md", "qmd", "trajectory"),
	}
	if f.take == takeOne {
		r.Session = f.session.id
	}
	if f.place == placeServer {
		r.Force = f.replace && f.is("md", "qmd")
		r.Output, r.Base = strings.TrimSpace(f.folder), serverFolder(env)
		r.DeleteAfter = f.remove && f.take == takeOne && f.is("md", "qmd")
	}
	return r, nil
}

// exporting is the export form. It sets which sessions to export, the format and the destination.
var exporting = component.New(func(c *state.Ctx, s *saving) element.Node {
	env := kit.Use(c)
	f := state.Use(c, s.form)
	values := state.Use(c, s.narrow.values)
	places := useDestinations(c, s.profile)
	chat := kit.UseSession(c)
	set := func(change func(f *saveForm)) {
		s.form.Update(func(f saveForm) saveForm {
			change(&f)
			return f
		})
	}
	filtered := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.ParseFilterResponse, error) {
		values, err := s.narrow.started(ctx, env)
		if err != nil {
			return nil, err
		}
		return s.narrow.read(ctx, env, s.narrow.use, values)
	}, values)
	save := func(ctx context.Context) error {
		request, err := s.request(ctx, env)
		if err != nil {
			return err
		}
		if f.place == placeUpload {
			to := f.to.to(taking(places.Value.GetDestinations(), f.format))
			if to == nil {
				return errors.New(kit.T("Only a trace or a trajectory can be uploaded. Choose one of these formats."))
			}
			if err := f.to.missing(to); err != nil {
				return err
			}
			request.Destination = to.GetName()
			request.Values, request.Keep = f.to.filled(to)
			saveThere(env, kit.T("Upload to %s", to.GetTitle()), request)
			return nil
		}
		if f.place == placeServer {
			saveThere(env, kit.T("Export on the server's computer"), request)
			return nil
		}
		saveHere(env, request, f.folder, f.replace)
		return nil
	}
	confirm := ""
	switch {
	case f.place == placeUpload && !f.masked:
		confirm = kit.T("Upload the session with the keys and passwords in it? Everyone with access to the destination can read them.")
	case f.place == placeServer && f.remove && f.take == takeOne && f.is("md", "qmd"):
		confirm = kit.T("Delete the session after its file is written and checked? The file cannot be restored as a session.")
	}
	return kit.Body(kit.BodyProps{Plain: true, Scroll: true, Actions: []kit.Action{
		{Label: kit.T("Export"), Key: "g", Primary: true, Confirm: confirm, Run: save},
		{Label: kit.T("Preview"), Key: "l", Run: func(ctx context.Context) error {
			request, err := s.request(ctx, env)
			if err != nil {
				return err
			}
			return previewSave(ctx, env, s.profile, request)
		}},
		{Label: kit.T("View full transcripts"), Key: "t", Do: func() { askTranscripts(env, s) }},
	}},
		component.RadioGroup(component.RadioGroupProps[string]{
			Field: component.Field[string]{
				Props: component.Props{Key: "take", Label: kit.T("Sessions")},
				Value: state.Bind(f.take, func(next string) {
					set(func(f *saveForm) {
						f.take = next
						if next == takeOne && f.session.id == "" && chat.ID != "" {
							f.session = chosen{id: chat.ID, title: chat.Title}
						}
					})
				}),
			},
			Choices: component.Choices[string]{Options: []component.Choice[string]{
				{Label: kit.T("All sessions"), Value: takeAll},
				{Label: kit.T("One session"), Value: takeOne},
				{Label: kit.T("Filtered sessions"), Value: takeSome},
			}},
		}),
		takenRow(env, s, f, filtered),
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{Key: "format", Label: kit.T("Format")},
				Value: state.Bind(f.format, func(next string) { set(func(f *saveForm) { f.format = next }) }),
			},
			Choices: component.Choices[string]{Options: formats()},
		}),
		component.RadioGroup(component.RadioGroupProps[string]{
			Field: component.Field[string]{
				Props: component.Props{Key: "place", Label: kit.T("Destination")},
				Value: state.Bind(f.place, func(next string) {
					set(func(f *saveForm) {
						f.place, f.folder = next, ""
						if next == placeUpload && !f.is("trace", "trajectory") {
							f.format = "trace"
						}
					})
				}),
			},
			Choices: component.Choices[string]{Options: []component.Choice[string]{
				{Label: kit.T("This computer"), Value: placeHere},
				{Label: kit.T("The server's computer"), Value: placeServer},
				{Label: kit.T("An upload destination, for the newest session only"), Value: placeUpload},
			}},
		}),
		whereFields(env, f, places, set),
		saveOptions(f, set),
	)
})

// takenRow shows which sessions are exported, with a button to change the selection.
func takenRow(env *kit.Env, s *saving, f saveForm, filtered kit.Query[*sessionsv1.ParseFilterResponse]) element.Node {
	row := func(text string, tone style.Tone, label string, do func()) element.Node {
		return component.Row(component.Props{Key: "taken", Gap: 1},
			component.Button(component.ButtonProps{Label: label, Height: 1, OnClick: kit.Clicked(do)}), kit.Toned(text, tone))
	}
	switch f.take {
	case takeOne:
		return row(kit.Or(f.session.title, f.session.id, kit.T("No session is chosen.")), style.ToneAuto, kit.T("Choose a session"), func() {
			pickSession(env, kit.T("Session to export"), s.profile, func(_ context.Context, picked *sessionsv1.Session) error {
				s.form.Update(func(f saveForm) saveForm {
					f.session = chosenOf(picked)
					return f
				})
				return nil
			})
		})
	case takeSome:
		text, tone := kit.Or(filtered.Value.GetSummary(), kit.T("No condition is set.")), style.ToneAuto
		if problems := filtered.Value.GetProblems(); len(problems) > 0 {
			text, tone = problems[0].GetError(), style.Danger
		} else if filtered.Err != nil {
			text, tone = kit.Said(filtered.Err), style.Danger
		}
		return row(text, tone, kit.T("Set the conditions"), func() { s.narrow.ask(env, kit.T("Sessions to export")) })
	}
	return component.Box(component.Props{Key: "taken"}, kit.Quiet(kit.T("Every session in the profile is exported.")))
}

// whereFields returns the controls for the export's destination.
func whereFields(env *kit.Env, f saveForm, places kit.Query[*sessionsv1.DestinationsResponse], set func(func(*saveForm))) element.Node {
	replace := component.Switch(component.ToggleProps{Field: component.Field[bool]{
		Props: component.Props{Key: "replace", Label: kit.T("Replace existing files")},
		Value: state.Bind(f.replace, func(on bool) { set(func(f *saveForm) { f.replace = on }) }),
	}})
	folder := func(label, hint, usual string) element.Node {
		return component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Key: "folder:" + f.place, Label: label}, Hint: hint,
				Value: state.Bind(f.folder, func(next string) { set(func(f *saveForm) { f.folder = next }) }),
			},
			Placeholder: usual,
		}})
	}
	var all []element.Node
	switch f.place {
	case placeHere:
		all = append(all, folder(kit.T("Folder on this computer"), kit.T("A path that starts with ~ is in your home folder. A missing folder is created."),
			usualFolder(env)), replace)
	case placeServer:
		if here(env) {
			all = append(all, folder(kit.T("File or folder on the server's computer"), kit.T("If you leave it empty, the files go to the profile's exports folder."),
				kit.T("The exports folder")))
		} else {
			all = append(all, kit.Quiet(kit.T("The files go to the profile's exports folder because the server runs on another computer.")))
		}
		if f.is("md", "qmd") {
			all = append(all, replace)
			if f.take == takeOne {
				all = append(all, component.Switch(component.ToggleProps{Field: component.Field[bool]{
					Props: component.Props{Key: "remove", Label: kit.T("Delete the session afterwards")},
					Value: state.Bind(f.remove, func(on bool) { set(func(f *saveForm) { f.remove = on }) }),
				}}))
			}
		}
	case placeUpload:
		if places.Err != nil {
			return kit.Banner(style.Danger, kit.Said(places.Err))
		}
		if !f.is("trace", "trajectory") {
			return kit.Banner(style.Warning, kit.T("Only a trace or a trajectory can be uploaded. Choose one of these formats."))
		}
		all = destinationFields(taking(places.Value.GetDestinations(), f.format), f.to, func(next sending) { set(func(f *saveForm) { f.to = next }) })
	}
	return component.Col(component.Props{Gap: 1}, all...)
}

// usualFolder returns the default folder for downloads.
func usualFolder(env *kit.Env) string {
	folders, err := icebath.Folders(icebath.DownloadSessions, "")
	if err != nil || len(folders) == 0 {
		return env.Folder
	}
	return folders[0]
}

// saveOptions returns the switches for the options that the format supports.
func saveOptions(f saveForm, set func(func(*saveForm))) element.Node {
	toggle := func(key, label, hint string, on bool, put func(f *saveForm, on bool)) element.Node {
		return component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Key: key, Label: label}, Hint: hint,
			Value: state.Bind(on, func(on bool) { set(func(f *saveForm) { put(f, on) }) }),
		}})
	}
	all := []element.Node{toggle("masked", kit.T("Hide keys and passwords"), kit.T("The server masks the secrets it recognizes."), f.masked,
		func(f *saveForm, on bool) { f.masked = on })}
	if f.is("md", "qmd", "trajectory") {
		all = append(all, toggle("lineage", kit.T("Whole conversation"),
			kit.T("A session that continues after a summary goes into the same file as its earlier sessions."), f.lineage,
			func(f *saveForm, on bool) { f.lineage = on }))
	}
	if f.is("md", "jsonl") {
		all = append(all, toggle("prompts", kit.T("Your messages only"), "", f.prompts, func(f *saveForm, on bool) { f.prompts = on }))
	}
	return component.Col(component.Props{Gap: 1}, all...)
}

// saveHere downloads an export's files to this computer.
func saveHere(env *kit.Env, request *sessionsv1.SaveRequest, folder string, replace bool) {
	env.Task(kit.Task{Title: kit.T("Export to this computer"), Run: func(ctx context.Context, log *kit.Log) error {
		saved, err := env.Client.SaveSessions(ctx, request, icebath.SaveOptions{
			Path: env.ExpandPath(folder), Overwrite: replace,
			Said: func(text string, tone sessionsv1.Tone) { log.Say(toneOf(tone), text) },
			Progress: func(t icebath.Transfer) {
				log.Progress(kit.T("%s, %s so far", t.File, kit.Size(float64(t.Bytes))), 0, 0)
			},
		})
		for _, file := range saved {
			log.Say(style.Success, kit.T("Saved %s (%s)", file.Path, kit.Size(float64(file.Size))))
		}
		if err == nil && len(saved) > 1 {
			log.Line(kit.T("All files are in %s.", filepath.Dir(saved[0].Path)))
		}
		return err
	}})
}

// saveThere makes the server write an export's files on its own computer or upload a file to a destination.
func saveThere(env *kit.Env, title string, request *sessionsv1.SaveRequest) {
	env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("The server is exporting"), 0, 0)
		return streamSave(ctx, env, request, func(r *sessionsv1.SaveResponse) {
			if r.GetLine() != "" {
				log.Say(toneOf(r.GetTone()), r.GetLine())
			}
		})
	}})
}

// streamSave runs an export and passes its messages to each. A failed export returns its last line as the error.
func streamSave(ctx context.Context, env *kit.Env, request *sessionsv1.SaveRequest, each func(*sessionsv1.SaveResponse)) error {
	stream, err := stored(env).Save(ctx, request)
	if err != nil {
		return err
	}
	done, failed := false, ""
	err = kit.Each(stream, func(r *sessionsv1.SaveResponse) {
		done = done || r.GetDone()
		if r.GetFailed() {
			failed = kit.Or(r.GetLine(), kit.T("The export failed."))
			return
		}
		each(r)
	})
	switch {
	case err != nil:
		return err
	case failed != "":
		return errors.New(failed)
	case !done:
		return icebath.ErrCut
	}
	return nil
}

// previewSave shows the sessions that an export would include.
func previewSave(ctx context.Context, env *kit.Env, profile string, request *sessionsv1.SaveRequest) error {
	request.DryRun, request.Output, request.DeleteAfter = true, "", false
	var matches []*sessionsv1.Session
	var lines []string
	err := streamSave(ctx, env, request, func(r *sessionsv1.SaveResponse) {
		matches = append(matches, r.GetMatches()...)
		if r.GetLine() != "" {
			lines = append(lines, r.GetLine())
		}
	})
	if err != nil {
		return err
	}
	env.Push(kit.T("Sessions to export"), foundPage(foundProps{
		profile: profile, sessions: matches, note: strings.Join(lines, " "), selected: state.NewStore(""),
	}))
	return nil
}

// foundProps are the props of foundPage.
type foundProps struct {
	profile  string
	sessions []*sessionsv1.Session
	note     string
	selected *state.Store[string]
}

// foundPage lists the sessions that an operation would affect.
var foundPage = component.New(func(c *state.Ctx, props foundProps) element.Node {
	env := kit.Use(c)
	selected := rowsOf(c, props.selected, props.sessions, (*sessionsv1.Session).GetId)
	n := len(props.sessions)
	return kit.Body(kit.BodyProps{About: kit.N(n, "%d session. Nothing was changed.", "%d sessions. Nothing was changed.", n)},
		kit.Quiet(props.note),
		component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
			return focused(kit.Table(kit.TableProps[*sessionsv1.Session]{
				Label: kit.T("Sessions"), Items: props.sessions, Key: (*sessionsv1.Session).GetId, Selected: selected, Filter: n > 10,
				Empty: kit.T("No session matches."), Columns: sessionColumns(size.W >= 100),
				OnOpen: func(s *sessionsv1.Session) { env.Push(titleOf(s), recapPage(s.GetId(), props.profile)) },
			}))
		}),
	)
})
