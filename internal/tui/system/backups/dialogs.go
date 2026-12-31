package backups

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// dialog is a dialog with a form in it, which mounts anew each time it opens.
func dialog(title string, open bool, close func(), content func() element.Node) element.Node {
	if !open {
		return nil
	}
	return ui.Dialog(component.DialogProps{Title: title, Width: style.Clamp(40, style.Full-6, 84), Open: state.Bind(true, func(bool) { close() })}, content())
}

func submit(label string) element.Node {
	return component.Button(component.ButtonProps{Label: label, Submit: true, Material: style.Solid, Tone: style.Primary, AlignSelf: style.Start})
}

func check(label, hint string, value state.Binding[bool]) element.Node {
	return component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: label}, Hint: hint, Value: value}})
}

func options(names []string) []component.Choice[string] {
	all := make([]component.Choice[string], len(names))
	for i, name := range names {
		all[i] = component.Choice[string]{Item: component.Item{Label: name}, Value: name}
	}
	return all
}

type createProps struct {
	open  bool
	close func()
	run   func(archive.Backup)
}

var createDialog = component.New(func(c *state.Ctx, p createProps) element.Node {
	return dialog("Create a backup", p.open, p.close, func() element.Node { return createForm(p) })
})

// draft is a backup before it is made. Its choices are what the person includes, which reads better than what the request leaves out.
type draft struct {
	profiles     []string
	shared, keys bool
	output       string
}

func (d draft) backup(every int) archive.Backup {
	b := archive.Backup{Alone: !d.shared, Bare: !d.keys, Output: strings.TrimSpace(d.output)}
	if len(d.profiles) < every {
		b.Profiles = d.profiles
	}
	return b
}

// createForm asks what goes into a backup and shows what that comes to before anything is written.
var createForm = component.New(func(c *state.Ctx, p createProps) element.Node {
	words := link.Words(c)
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) ([]string, error) {
		all, err := profilev1connect.NewProfileServiceClient(conn).List(ctx, &profilev1.ListRequest{})
		names := make([]string, len(all.GetProfiles()))
		for i, profile := range all.GetProfiles() {
			names[i] = profile.GetName()
		}
		return names, err
	})
	names, has := listed.Value()
	form := state.UseBinding(c, state.Default(draft{shared: true, keys: true}))
	state.UseEffect(c, func() state.Cleanup {
		if has {
			form.Update(func(d draft) draft { d.profiles = names; return d })
		}
		return nil
	}, state.On(has))
	now := form.Get()
	every := len(names)
	contents := link.Load(c, func(ctx context.Context, conn link.Conn) (*backupv1.ContentsResponse, error) {
		b := now.backup(every)
		return backupv1connect.NewBackupServiceClient(conn).Contents(ctx, &backupv1.ContentsRequest{Profiles: b.Profiles, Alone: b.Alone, Bare: b.Bare})
	}, strings.Join(now.profiles, "\n"), now.shared, now.keys, every)
	return component.Form(component.FormProps[draft]{Field: component.Field[draft]{Value: form}, Action: func(_ context.Context, d draft) error {
		if len(d.profiles) == 0 && !d.shared {
			return errors.New("Choose a profile, or what the profiles share. This backup would hold nothing.")
		}
		p.close()
		p.run(d.backup(len(names)))
		return nil
	}, Render: func(d state.Binding[draft]) element.Node {
		var which element.Node
		if len(names) > 1 {
			which = component.MultiSelect(component.MultiSelectProps[string]{Choices: component.Choices[string]{Options: options(names)},
				Field: component.Field[[]string]{Props: component.Props{Label: "Profiles", MaxHeight: 6}, Value: d.Field(func(d *draft) *[]string { return &d.profiles })}})
		}
		return component.Col(component.Props{Gap: 1}, which,
			component.Col(component.Props{}, check("What the profiles share", "", d.Field(func(d *draft) *bool { return &d.shared })),
				check("Keys and passwords", "Whoever has the file can read them.", d.Field(func(d *draft) *bool { return &d.keys }))),
			component.Input(component.InputProps{TextField: component.TextField{Placeholder: "The archive folder", Field: component.Field[string]{Props: component.Props{Label: "File or folder on the server's computer"},
				Value: d.Field(func(d *draft) *string { return &d.output })}}}),
			ui.Show(contents, func(r *backupv1.ContentsResponse) element.Node {
				facts := []ui.Fact{{Label: "It will hold", Value: words.N(int(r.GetFiles()), "One file", "%d files", int(r.GetFiles())) + ", " + words.Size(float64(r.GetBytes()))}}
				for _, part := range r.GetParts() {
					facts[0].Rows = append(facts[0].Rows, ui.Fact{Label: part.GetTitle(), Value: words.Size(float64(part.GetBytes()))})
				}
				if len(r.GetLeft()) > 0 {
					facts = append(facts, ui.Fact{Label: "Left out by the settings", Value: strings.Join(r.GetLeft(), ", ")})
				}
				return component.ScrollView(component.ScrollViewProps{Label: "What the backup holds", Style: style.Style{MaxHeight: 9}}, ui.Sheet(facts...))
			}), submit("Create"))
	}})
})

type restoreProps struct {
	open  bool
	about choice
	close func()
	run   func(archive.Restoring)
}

var restoreDialog = component.New(func(c *state.Ctx, p restoreProps) element.Node {
	return dialog("Restore "+archive.Clean(p.about.name), p.open, p.close, func() element.Node { return restoreForm(p) })
})

// pick is what of a backup comes back.
type pick struct {
	profiles []string
	shared   bool
	as       string
}

// restoreForm asks what of a backup comes back. The restore itself then asks with what it replaces.
var restoreForm = component.New(func(c *state.Ctx, p restoreProps) element.Node {
	return component.Form(component.FormProps[pick]{Field: component.Field[pick]{Value: state.Default(pick{profiles: p.about.profiles, shared: p.about.shared})},
		Action: func(_ context.Context, v pick) error {
			r := archive.Restoring{Source: p.about.source, Name: p.about.name, Alone: !v.shared, Common: v.shared && len(v.profiles) == 0}
			switch {
			case len(v.profiles) == 0 && !v.shared:
				return errors.New("Choose what to restore.")
			case strings.TrimSpace(v.as) != "" && len(v.profiles) != 1:
				return errors.New("Only a single profile can come back under another name. Choose one profile.")
			case len(v.profiles) < len(p.about.profiles) && len(v.profiles) > 0:
				r.Profiles = v.profiles
			}
			if r.As = strings.TrimSpace(v.as); r.As != "" {
				r.Profiles, r.Alone = v.profiles, true
			}
			p.close()
			p.run(r)
			return nil
		}, Render: func(v state.Binding[pick]) element.Node {
			var shared, as element.Node
			if p.about.shared {
				shared = check("What the profiles share", "", v.Field(func(v *pick) *bool { return &v.shared }))
			}
			if len(v.Get().profiles) == 1 {
				as = component.Input(component.InputProps{TextField: component.TextField{Placeholder: v.Get().profiles[0], Field: component.Field[string]{Props: component.Props{Label: "Under another name"},
					Hint: "A new name leaves the profile you have as it is, and restores nothing that profiles share.", Value: v.Field(func(v *pick) *string { return &v.as })}}})
			}
			return component.Col(component.Props{Gap: 1},
				component.MultiSelect(component.MultiSelectProps[string]{Choices: component.Choices[string]{Options: options(p.about.profiles)},
					Field: component.Field[[]string]{Props: component.Props{Label: "Profiles", MaxHeight: 8, AutoFocus: true}, Value: v.Field(func(v *pick) *[]string { return &v.profiles })}}),
				shared, as, submit("Restore"))
		}})
})

type saveProps struct {
	open   bool
	about  choice
	server string
	close  func()
	run    func(archive.Saving)
}

var saveDialog = component.New(func(c *state.Ctx, p saveProps) element.Node {
	return dialog("Save on this computer", p.open, p.close, func() element.Node {
		return component.Form(component.FormProps[archive.Saving]{Field: component.Field[archive.Saving]{Value: state.Default(archive.Saving{Archive: p.about.source.Path, Size: p.about.size})},
			Action: func(_ context.Context, s archive.Saving) error {
				p.close()
				p.run(s)
				return nil
			}, Render: func(s state.Binding[archive.Saving]) element.Node {
				return component.Col(component.Props{Gap: 1}, ui.Quiet(archive.Clean(p.about.name)+" comes here from the server "+p.server+".", ui.Prose),
					component.Input(component.InputProps{TextField: component.TextField{Placeholder: "The folder icebath keeps for backups", Field: component.Field[string]{Props: component.Props{Label: "File or folder on this computer", AutoFocus: true},
						Value: s.Field(func(s *archive.Saving) *string { return &s.To })}}}),
					check("Replace a file that is there", "", s.Field(func(s *archive.Saving) *bool { return &s.Overwrite })), submit("Save"))
			}})
	})
})

type bringProps struct {
	open  bool
	close func()
	run   func(string)
}

// bringDialog asks for a backup on this computer. The server gets a copy and says what it holds before anything is restored.
var bringDialog = component.New(func(c *state.Ctx, p bringProps) element.Node {
	return dialog("Restore from a file on this computer", p.open, p.close, func() element.Node {
		return component.Form(component.FormProps[string]{Action: func(_ context.Context, path string) error {
			p.close()
			p.run(path)
			return nil
		}, Render: func(path state.Binding[string]) element.Node {
			return component.Col(component.Props{Gap: 1}, ui.Quiet("The server gets a copy, keeps it for an hour and says what is in it. Nothing is restored before you choose what.", ui.Prose),
				component.Input(component.InputProps{TextField: component.TextField{Placeholder: "~/icebath-backup.zip", Field: component.Field[string]{Props: component.Props{Label: "Backup file", AutoFocus: true}, Required: true,
					Value: path, Validate: exists}}}), submit("Send it"))
		}})
	})
})

// exists says why a path names no file of this computer.
func exists(path string) error {
	path = strings.TrimSpace(path)
	if rest, found := strings.CutPrefix(path, "~/"); found {
		if home, err := os.UserHomeDir(); err == nil {
			path = home + string(os.PathSeparator) + rest
		}
	}
	if info, err := os.Stat(path); err != nil {
		return errors.New("There is no such file on this computer.")
	} else if info.IsDir() {
		return errors.New("That is a folder. Name the file in it.")
	}
	return nil
}

type labelProps struct {
	open  bool
	close func()
	take  link.Doing[string, struct{}]
}

var labelDialog = component.New(func(c *state.Ctx, p labelProps) element.Node {
	return dialog("Take a snapshot", p.open, p.close, func() element.Node {
		return component.Form(component.FormProps[string]{Action: func(_ context.Context, label string) error {
			p.close()
			p.take.Run(strings.TrimSpace(label))
			return nil
		}, Render: func(label state.Binding[string]) element.Node {
			return component.Col(component.Props{Gap: 1}, component.Input(component.InputProps{TextField: component.TextField{Placeholder: "Before I change the hooks", Field: component.Field[string]{
				Props: component.Props{Label: "Label", AutoFocus: true}, Hint: "Leave it empty to go by the time.", Value: label}}}), submit("Take it"))
		}})
	})
})

type keepProps struct {
	open      bool
	one, many string
	note      string
	names     func(n int) []string // What goes when n stay.
	close     func()
	keep      link.Doing[int, struct{}]
}

// keepDialog asks how many of the newest stay and names what goes before it goes. The form stays open when the server refuses.
var keepDialog = component.New(func(c *state.Ctx, p keepProps) element.Node {
	words := link.Words(c)
	return dialog("Delete old "+p.many, p.open, p.close, func() element.Node {
		return component.Form(component.FormProps[float64]{Field: component.Field[float64]{Value: state.Default(5.0)}, Action: func(ctx context.Context, n float64) error {
			if len(p.names(int(n))) == 0 {
				return errors.New("Nothing goes with that number. Keep fewer, or close this.")
			}
			if err := p.keep.Submit(ctx, int(n)); err != nil {
				return err
			}
			p.close()
			return nil
		}, Render: func(n state.Binding[float64]) element.Node {
			gone := p.names(int(n.Get()))
			head := ui.Status(ui.Attention, words.N(len(gone), "One "+p.one+" is deleted for good:", "%d "+p.many+" are deleted for good:", len(gone)))
			if len(gone) == 0 {
				head = ui.Quiet("Nothing goes with that number.")
			}
			var note element.Node
			if p.note != "" {
				note = ui.Quiet(p.note, ui.Prose)
			}
			return component.Col(component.Props{Gap: 1}, note, component.NumberInput(component.NumberInputProps{Number: component.Number{Min: 1, Max: 999, Field: component.Field[float64]{
				Props: component.Props{Label: "Keep the newest", AutoFocus: true, Style: style.Style{Width: 18}}, Value: n}}}), head,
				component.ScrollView(component.ScrollViewProps{Label: "What goes", Style: style.Style{MaxHeight: 8}}, ui.Quiet(strings.Join(slices.Clone(gone), "\n"))),
				component.Button(component.ButtonProps{Label: "Delete them", Submit: true, Tone: style.Danger, AlignSelf: style.Start, Disabled: len(gone) == 0}))
		}})
	})
})
