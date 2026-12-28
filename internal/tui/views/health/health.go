// Package health has the views that show the installation's condition: the status report, the doctor with its repairs, the
// diagnostic report for support with memory dumps and CPU profiles, and the logs.
package health

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	group := kit.T("System")
	return []kit.View{
		{
			ID: "system", Title: kit.T("Status report"), Group: group,
			About:    kit.T("See what is installed, set up and running"),
			Keywords: []string{"status", "health", "version", "memory", "disk", "dump"},
			Render:   func(arg string) element.Node { return systemView(arg) },
		},
		{
			ID: "doctor", Title: kit.T("Doctor"), Group: group,
			About:    kit.T("Find and repair problems with the installation"),
			Keywords: []string{"diagnose", "repair", "fix", "check", "problem"},
			Render:   func(arg string) element.Node { return doctorView(arg) },
		},
		{
			ID: "debug", Title: kit.T("Diagnostic report"), Group: group,
			About:    kit.T("Share a report with support, and record memory and CPU use"),
			Keywords: []string{"support", "paste", "share", "heap", "heapdump", "cpuprofile", "profile", "memory"},
			Render:   func(arg string) element.Node { return debugView(arg) },
		},
		{
			ID: "logs", Title: kit.T("Logs"), Group: group,
			About:    kit.T("Read and follow the server's logs"),
			Keywords: []string{"log", "errors", "tail", "crash"},
			Render:   func(arg string) element.Node { return logsView(arg) },
		},
	}
}

// splitProfile splits a view's argument into the profile from a leading @name and the rest. The server's slash commands accept a
// profile the same way.
func splitProfile(arg string) (profile, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	profile, rest, _ = strings.Cut(arg[1:], " ")
	return profile, strings.TrimSpace(rest)
}

// aboutProfile shows a banner with the view's profile. It returns nil when profile is empty, which means the window's profile.
func aboutProfile(profile string) element.Node {
	if profile == "" {
		return nil
	}
	return kit.Banner(style.Primary, kit.T("This view shows the profile %s.", profile))
}

// column stacks nodes in a column that fills the remaining space.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll stacks nodes in a scrolling column that fills the remaining space.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Focusable: true}},
		component.Col(component.Props{Gap: 1}, children...))
}

// tabs shows a view's parts as tabs. The view can also change the selected tab itself.
func tabs(selected state.Binding[string], all ...kit.Tab) element.Node {
	return tabbed(tabbedProps{selected: selected, all: all})
}

type tabbedProps struct {
	selected state.Binding[string]
	all      []kit.Tab
}

// onTabs is true when the user opened the current tab from the tab bar. The focus can then still be on the bar.
var onTabs = state.NewContext(false)

var tabbed = component.New(func(c *state.Ctx, props tabbedProps) element.Node {
	chosen, setChosen := state.UseState(c, "")
	panels := make([]component.Panel, len(props.all))
	for i, t := range props.all {
		panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label, Badge: t.Badge}, Content: t.Content}
	}
	now := props.selected.Get()
	return element.Provide(onTabs, chosen == now, component.Tabs(component.TabsProps{
		Props: component.Props{Style: kit.Fill}, Panels: panels,
		Selected: state.Bind(now, func(next string) {
			setChosen(next)
			props.selected.Set(next)
		}),
	}))
})

// lead focuses its content, which is a list, a table or a log, when the content first shows, so that its keys work right away. The
// focus stays on the tab bar while the user moves through the tabs with the keyboard.
func lead(content element.Node) element.Node {
	return leading(content)
}

var leading = component.New(func(c *state.Ctx, content element.Node) element.Node {
	program, byBar := state.Use(c, app.Current), state.Use(c, onTabs)
	inside := state.UseRef(c, element.FragmentHandle{})
	state.UseEffect(c, func() state.Cleanup {
		if program == nil {
			return nil
		}
		if on := program.Read(app.ActiveElement); !byBar || on == nil || on.Role() != "tab" {
			inside.Current.Focus()
		}
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, content)
})

// first returns a table's initial selection: its first row, so that Enter and the row's keys work right away.
func first[R any](rows []R, key func(R) string) state.Prop[string] {
	if len(rows) == 0 {
		return state.Default("")
	}
	return state.Default(key(rows[0]))
}

// once runs fn when the component first shows, but not when it shows again after another page closes.
func once(c *state.Ctx, fn func()) {
	ran := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if !ran.Current {
			ran.Current = true
			fn()
		}
		return nil
	}, state.OnMount)
}

// toolbar shows actions as buttons and makes their keys work. A view with many actions uses it instead of the Actions in kit.BodyProps,
// because it does not leave empty lines between rows of buttons.
var toolbar = component.New(func(c *state.Ctx, actions []kit.Action) element.Node {
	env := kit.Use(c)
	kit.UseActions(c, kit.T("This view"), actions...)
	buttons := make([]element.Node, 0, len(actions))
	for _, a := range actions {
		if a.Hidden {
			continue
		}
		look := style.Style{Height: 1, Surface: style.Surface{Material: style.Tint, Tone: a.Tone}}
		if a.Primary {
			look.Surface.Material = style.Solid
		}
		buttons = append(buttons, component.Button(component.ButtonProps{Props: component.Props{
			Label: a.Label, Tooltip: a.Key, Disabled: a.Disabled, Style: look, Listeners: kit.OnClick(func() { env.Run(a) }),
		}}))
	}
	return component.Row(component.Props{ColumnGap: 1, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off}, buttons...)
})

// reader shows a long text line by line, with scrolling, search, selection and copying.
func reader(label, content string) element.Node {
	return component.Stream(component.StreamProps{
		Props:   component.Props{Label: label, Style: style.Merge(kit.Fill, style.Style{TextWrap: style.WrapWord})},
		Content: strings.Split(strings.TrimRight(content, "\n"), "\n"), Search: component.Filter{Show: true},
	})
}

// saveText asks for a file on this computer and writes text to it. It does not overwrite an existing file.
func saveText(env *kit.Env, title, name, text string) {
	env.Prompt(kit.Prompt{
		Title: title, Label: kit.T("File on this computer"), Yes: kit.T("Save"),
		Hint:  kit.T("A path that starts with ~ is in your home folder."),
		Value: filepath.Join(env.Folder, name),
		Submit: func(_ context.Context, value string) error {
			path := env.ExpandPath(value)
			if err := writeNew(path, text); err != nil {
				return err
			}
			env.Notify(style.Success, kit.T("Saved"), path)
			return nil
		},
	})
}

// writeNew writes text to a new file that only the current user can read.
func writeNew(path, text string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return errors.New(kit.T("There is already a file at %s. Choose another name.", path))
	}
	if err == nil {
		_, err = file.WriteString(text)
		err = errors.Join(err, file.Close())
	}
	if err != nil {
		if failed, ok := errors.AsType[*fs.PathError](err); ok {
			err = failed.Err
		}
		return errors.New(kit.T("The file %s could not be written: %s.", path, err.Error()))
	}
	return nil
}

// stamped returns a file name with the current time in it, such as icebath-status-2026-03-01-143005.txt.
func stamped(what, extension string) string {
	return "icebath-" + what + "-" + time.Now().Format("2006-01-02-150405") + extension
}

// at converts a server timestamp to local time. It returns the zero time when t is nil.
func at(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime().Local()
}

// moment formats a time as a date followed by its age. It returns an empty string when t is nil.
func moment(t *timestamppb.Timestamp) string {
	if t == nil {
		return ""
	}
	return kit.T("%s (%s)", kit.When(at(t)), kit.Ago(at(t)))
}

// yesNo returns the word for yes or no.
func yesNo(yes bool) string {
	if yes {
		return kit.T("Yes")
	}
	return kit.T("No")
}

// cut removes word from an argument's words and reports whether the words included it.
func cut(words []string, word string) (rest []string, had bool) {
	rest = slices.DeleteFunc(slices.Clone(words), func(w string) bool { return strings.EqualFold(w, word) })
	return rest, len(rest) < len(words)
}
