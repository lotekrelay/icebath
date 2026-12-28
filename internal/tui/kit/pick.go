package kit

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// FilePick asks the user for a file or a folder on this computer.
type FilePick struct {
	Title      string                                       // Heading, which says why the file is needed
	Folder     bool                                         // Picks a folder instead of a file
	Start      string                                       // Folder to start in. Empty means the program's folder.
	Extensions []string                                     // Allowed file extensions, such as ".zip". If it is empty, any file can be picked.
	Pick       func(ctx context.Context, path string) error // Receives the path. If it fails, the dialog stays open and shows the error.
}

// PickFile asks the user for a file or a folder on this computer and passes its path to Pick.
func (e *Env) PickFile(p FilePick) {
	e.Dialog(Dialog{Title: p.Title, Width: style.Pct(80), Body: func(shut func()) element.Node {
		return filePick(filePickProps{FilePick: p, shut: shut, start: or(p.Start, e.Folder)})
	}})
}

type filePickProps struct {
	FilePick
	shut  func()
	start string
}

var filePick = component.New(func(c *state.Ctx, props filePickProps) element.Node {
	path, setPath := state.UseState(c, "")
	sending := useSubmit(c, props.shut)
	pick := component.PickFiles
	if props.Folder {
		pick = component.PickDirs
	}
	take := func() {
		if path == "" {
			return
		}
		sending.run(func(ctx context.Context) error { return props.Pick(ctx, path) })
	}
	return component.Col(component.Props{Gap: 1},
		component.FilePicker(component.FilePickerProps{
			Field: component.Field[string]{
				Props: component.Props{Label: props.Title, AutoFocus: true, Style: style.Style{Height: 16}},
				Value: state.Bind(path, setPath),
			},
			Dir: state.Default(props.start), Pick: pick, Extensions: props.Extensions, ShowSize: true,
		}),
		Quiet(path),
		sending.footer(T("Choose"), style.Primary, take),
	)
})

// ExpandPath returns a typed path as an absolute path. A leading ~ means the home folder, and a relative path starts at the
// program's folder.
func (e *Env) ExpandPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[1:])
		}
	}
	if path != "" && !filepath.IsAbs(path) {
		path = filepath.Join(e.Folder, path)
	}
	return path
}

// OptionPick asks the user for one of a server picker's choices, such as a model or a chat.
type OptionPick struct {
	Title string                                                   // Heading, which says what to choose
	Picks string                                                   // The picker's kind, such as "model", "provider", "chat:telegram" or "deliver"
	Key   string                                                   // Setting that the choice is for, if any
	Of    string                                                   // Profile to list choices for. Empty means the window's profile.
	Pick  func(ctx context.Context, option *configv1.Option) error // Receives the choice. A typed value only has its value and title set.
}

// PickOption asks the user for one of a server picker's choices and passes it to Pick.
func (e *Env) PickOption(p OptionPick) {
	e.Dialog(Dialog{Title: p.Title, Width: 84, Body: func(shut func()) element.Node {
		return optionPick(optionPickProps{OptionPick: p, shut: shut})
	}})
}

type optionPickProps struct {
	OptionPick
	shut func()
}

var optionPick = component.New(func(c *state.Ctx, props optionPickProps) element.Node {
	env := Use(c)
	query, setQuery := state.UseState(c, "")
	sending := useSubmit(c, props.shut)
	listed := UseQuery(c, func(ctx context.Context) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(env.Conn()).Options(ctx, &configv1.OptionsRequest{
			Key: props.Key, Picks: props.Picks, Profile: props.Of,
		})
	}, props.Key, props.Picks, props.Of)
	pick := func(o *configv1.Option) {
		sending.run(func(ctx context.Context) error { return props.Pick(ctx, o) })
	}
	// The list is there from the start, and is empty while the choices load, so that it has the focus and accepts typing right
	// away.
	r := listed.Value
	var above, custom element.Node
	switch {
	case listed.Err != nil:
		above = Banner(style.Danger, Said(listed.Err))
	case !listed.Loaded:
		above = Loading("")
	default:
		above = Quiet(r.GetNote())
	}
	if (r.GetAllowCustom() || !listed.Loaded) && query != "" {
		custom = component.Button(component.ButtonProps{Props: component.Props{
			Label: T("Use \"%s\"", query), Style: style.Style{Height: 1},
			Listeners: listen(func() { pick(&configv1.Option{Value: query, Title: query}) }),
		}})
	}
	return component.Col(component.Props{Gap: 1, MinHeight: 6, Listeners: typed(query, setQuery)},
		above,
		component.List(component.ListProps[*configv1.Option]{
			Collection: component.Collection[*configv1.Option]{
				Props:    component.Props{Label: props.Title, AutoFocus: true, Style: style.Style{MaxHeight: 18, MinHeight: 3}},
				Items:    r.GetOptions(),
				ItemKey:  func(o *configv1.Option) string { return o.GetValue() },
				ItemText: func(o *configv1.Option) string { return o.GetTitle() + " " + o.GetValue() + " " + o.GetDescription() },
				Filter:   component.Filter{Show: true, Query: state.Bind(query, setQuery), Loading: !listed.Loaded && listed.Err == nil},
				OnActivate: func(e component.Entry[*configv1.Option]) {
					if !e.Item.GetUnavailable() {
						pick(e.Item)
					}
				},
			},
			Group: func(o *configv1.Option) string { return o.GetGroup() },
			Render: func(e component.Entry[*configv1.Option]) element.Node {
				tone := style.Neutral
				if e.Item.GetCurrent() {
					tone = style.Primary
				}
				return component.Row(component.Props{Gap: 1},
					component.Text(or(e.Item.GetTitle(), e.Item.GetValue()), style.Style{FlexShrink: style.Off}),
					Badge(e.Item.GetBadge(), tone),
					Quiet(oneLine(e.Item.GetDescription())),
				)
			},
		}),
		custom,
		sending.status(),
	)
})
