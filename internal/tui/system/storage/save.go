package storage

import (
	"path/filepath"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// saving is what the form for saving conversations holds.
type saving struct {
	which     string // Every one, those that fit a filter, or one.
	session   string // The one: an ID, the start of one, or a title.
	format    string
	there     bool   // Into the exports folder of the server's computer, not onto this one.
	to        string // A folder of this computer. Empty is the usual one.
	overwrite bool
	prompts   bool
	secrets   bool // Keys, tokens and passwords stay readable.
	lineage   bool
}

const (
	everyOne = "every"
	some     = "some"
	single   = "single"
)

// format is a way to write conversations down, with what can be chosen for it. The server takes these and offers no list of them.
type format struct {
	name, label, about string
	prompts, lineage   bool
}

var formats = []format{
	{name: "jsonl", label: "Export to restore (jsonl)", about: "The only one that Restore brings back", prompts: true},
	{name: "md", label: "Markdown (md)", about: "One readable file for each", prompts: true, lineage: true},
	{name: "html", label: "Web page (html)", about: "One page for a browser"},
	{name: "qmd", label: "Quarto (qmd)", about: "Markdown for Quarto", lineage: true},
	{name: "trace", label: "Trace", about: "Each step of the agent"},
	{name: "trajectory", label: "Trajectory", about: "Training data", lineage: true},
}

func (s saving) kind() format {
	return formats[max(0, slices.IndexFunc(formats, func(f format) bool { return f.name == s.format }))]
}

// here returns what saves the conversations on this computer.
func (s saving) here(filter *sessionsv1.Filter) archive.Sessions {
	r := archive.Sessions{Format: s.format, To: strings.TrimSpace(s.to), Overwrite: s.overwrite, Redact: !s.secrets, Raw: s.secrets,
		Prompts: s.prompts && s.kind().prompts, Lineage: s.lineage && s.kind().lineage}
	switch s.which {
	case single:
		r.Session = strings.TrimSpace(s.session)
	case some:
		r.Filter = filter
	}
	return r
}

// request returns the same for the server: a list of what would be saved, or the export into its own folder.
func (s saving) request(filter *sessionsv1.Filter, look bool) *sessionsv1.SaveRequest {
	r := s.here(filter)
	return &sessionsv1.SaveRequest{Session: r.Session, Filter: r.Filter, Format: r.Format, Prompts: r.Prompts, Redact: r.Redact, Raw: r.Raw, Lineage: r.Lineage,
		Force: s.overwrite, DryRun: look}
}

// savePart saves conversations as files, and brings the conversations of an export back.
var savePart = component.View(func(c *state.Ctx) element.Node {
	from, setFrom := state.UseState(c, archive.Export{})
	kept := func(path string) { setFrom(archive.Export{Path: path}) }
	return component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node {
		save, restore := saveForm(kept), restoreForm(state.Bind(from, setFrom))
		if size.W < 110 {
			return scroll("Save and restore", save, restore)
		}
		return component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}), scroll("Save", save), scroll("Restore", restore))
	})
})

// saveForm chooses conversations and a format, says what would be saved, and saves it. kept gets the path of an export that can be
// restored.
var saveForm = component.New(func(c *state.Ctx, kept func(path string)) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	server := state.Use(c, state.Use(c, link.Current).Server())
	form := state.UseBinding(c, state.Default(saving{which: everyOne, format: formats[0].name}))
	choosing, choose := state.UseState(c, false)
	f := useFilter(c, sessionsv1.FilterUse_FILTER_USE_EXPORT)
	first := state.UseRef[*element.Host](c, nil)
	ui.UseArrival(c, func() ui.Target { return first.Current })

	save, send := archive.SaveSessions(c, nil), archive.SendSessions(c, nil)
	saved := save.State().Saved
	state.UseEffect(c, func() state.Cleanup {
		if now := form.Get(); !save.Pending() && len(saved) == 1 && now.kind().name == "jsonl" && !now.prompts {
			kept(saved[0].Path)
		}
		return nil
	}, state.On(len(saved), save.Pending()))

	now := form.Get()
	filter, ready := f.filter()
	missing := now.which == some && !ready || now.which == single && strings.TrimSpace(now.session) == ""
	busy := save.Pending() || send.Pending()
	look := ui.Can("See what it would save", "", func() { save.Clear(); send.Run(now.request(filter, true)) })
	run := ui.Can("Save", "", func() { send.Clear(); save.Run(now.here(filter)) })
	if now.there {
		run = ui.Can("Save on the server's computer", "", func() { save.Clear(); send.Run(now.request(filter, false)) })
	}
	look.Disabled, run.Disabled = missing || busy, missing || busy

	options := make([]component.Choice[string], len(formats))
	for i, f := range formats {
		options[i] = component.Choice[string]{Label: f.label, Description: f.about, Value: f.name}
	}
	box := func(label string, shown bool, value state.Prop[bool]) element.Node {
		if !shown {
			return nil
		}
		return component.Checkbox(component.ToggleProps{Label: label, Value: value})
	}
	var which element.Node
	switch now.which {
	case some:
		which = component.Col(component.Props{Gap: 1}, f.words(), ui.Buttons(false, ui.Can("Conditions", "", func() { choose(true) })))
	case single:
		which = component.Input(component.InputProps{Label: "Conversation", Hint: "Its title, its ID, or the start of its ID.", Value: form.Field(func(s *saving) *string { return &s.session })})
	}
	var place element.Node
	if !now.there {
		place = component.Input(component.InputProps{Label: "Folder on this computer", Placeholder: "The usual folder for exports", Value: form.Field(func(s *saving) *string { return &s.to })})
	}
	var listed element.Node
	if _, over := send.Outcome(); over && !send.Pending() {
		if all := send.State().Matches; len(all) > 0 {
			listed = component.Col(component.Props{Height: 12, FlexShrink: style.Off}, ui.Title(counted(words, len(all), "One conversation would be saved", "%d conversations would be saved")),
				sessionTable(words, "Conversations that would be saved", nil, all, func(s *sessionsv1.Session) { nav.Chat(s.GetProfile(), s.GetId()) }))
		}
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, ui.Title("Save conversations"),
		ui.Select(component.SelectProps[string]{Label: "Which", Ref: first, Value: form.Field(func(s *saving) *string { return &s.which }), Options: []component.Choice[string]{
			{Label: "Every conversation of this profile", Value: everyOne}, {Label: "Those that fit conditions", Value: some}, {Label: "One", Value: single}}}),
		which,
		ui.Select(component.SelectProps[string]{Label: "Format", Value: form.Field(func(s *saving) *string { return &s.format }), Options: options}),
		component.Col(component.Props{},
			box("Only what I wrote", now.kind().prompts, form.Field(func(s *saving) *bool { return &s.prompts })),
			box("With the earlier parts of each conversation", now.kind().lineage, form.Field(func(s *saving) *bool { return &s.lineage })),
			box("Leave keys, tokens and passwords readable", true, form.Field(func(s *saving) *bool { return &s.secrets })),
			box("Replace files that are there", true, form.Field(func(s *saving) *bool { return &s.overwrite })),
			box("Keep the file on the server's computer", server.Remote(), form.Field(func(s *saving) *bool { return &s.there }))),
		place, ui.Buttons(false, run, look), reveal(revealed{standing(save) + standing(send), element.Fragment(archive.Show(words, save), archive.Show(words, send), listed)}),
		conditionsDialog(f, choosing && now.which == some, func() { choose(false) }))
})

// restoreForm brings back the conversations of an export that the profile lacks.
var restoreForm = component.New(func(c *state.Ctx, from state.Binding[archive.Export]) element.Node {
	words := link.Words(c)
	server := state.Use(c, state.Use(c, link.Current).Server())
	picking, pick := state.UseState(c, false)
	restore := archive.RestoreSessions(c, nil)
	now := from.Get()
	now.Path = strings.TrimSpace(now.Path)
	run := ui.Do("Restore", "", restore, now)
	run.Disabled = run.Disabled || now.Path == ""
	browse := ui.Can("Choose a file", "", func() { pick(true) })
	browse.Disabled = now.OnServer
	label := "File on this computer"
	if now.OnServer {
		label = "File on the server's computer"
	}
	var there, picker element.Node
	if server.Remote() || now.OnServer {
		there = component.Checkbox(component.ToggleProps{Label: "The file is on the server's computer", Value: from.Field(func(e *archive.Export) *bool { return &e.OnServer })})
	}
	if picking {
		picker = dialog("Choose an export", 90, true, func() { pick(false) }, component.FilePicker(component.FilePickerProps{Label: "Exports", Height: style.Clamp(8, style.Full, 20),
			AutoFocus: true, Extensions: []string{".jsonl"}, ShowSize: true, Dir: state.Default(startFolder(now.Path)), Value: state.Bind("", func(path string) {
				next := from.Get()
				next.Path = path
				from.Set(next)
				pick(false)
			})}))
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, ui.Title("Restore an export"),
		ui.Quiet("Brings back the conversations of an export (jsonl). Those the profile still has stay as they are.", ui.Prose),
		component.Input(component.InputProps{Label: label, Placeholder: "icebath_sessions.jsonl", Value: from.Field(func(e *archive.Export) *string { return &e.Path })}),
		there, ui.Buttons(false, run, browse), reveal(revealed{standing(restore), archive.Show(words, restore)}), picker)
})

// startFolder is where a person starts to look for an export: beside the file they named, or where exports go.
func startFolder(path string) string {
	if path != "" {
		return filepath.Dir(path)
	}
	folders, err := icebath.Folders(icebath.DownloadSessions, "")
	if err != nil || len(folders) == 0 {
		return ""
	}
	return folders[0]
}
