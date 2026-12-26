package slash

import (
	"context"
	"slices"
	"strings"

	"github.com/lotekrelay/icebath/v2/internal/config"
	"github.com/lotekrelay/icebath/v2/internal/extensions"
	extensionsserver "github.com/lotekrelay/icebath/v2/internal/extensions/server"
	"github.com/lotekrelay/icebath/v2/internal/profile"
	"github.com/lotekrelay/icebath/v2/internal/slash"
	"github.com/lotekrelay/icebath/v2/internal/slash/views"
	extensionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/strs"
)

type commands struct {
	verbs *extensionsserver.Verbs
}

func Register(registry *slash.Slash, verbs *extensionsserver.Verbs) {
	registry.Register(commands{verbs: verbs})
}

func (c commands) Commands(cfg *config.Config) []slash.Command {
	out := []slash.Command{{Name: "extensions", Aliases: []string{"extension", "plugins"}, Usage: extensionsserver.Usage,
		Help: "Find, install, and manage extensions, extension packs, and project extensions", Run: c.extensions,
		UiAction: slash.OpenView("extensions"), Shows: shows, ShowsNot: showsNot}}
	if cfg == nil {
		return out
	}
	// Each widget is opened by a command of its own name. The widgets are those of the extensions already running, because the commands
	// are resolved for every command sent and every completion (Verbs.Widgets).
	for _, widget := range c.verbs.Widgets(cfg) {
		out = append(out, c.widget(widget))
	}
	return out
}

// widget returns the slash command that opens widget. It asks the caller's client to open the widget with the whole argument, and a
// client that declared it shows widgets gets nothing more. Any other client gets the widget rendered once as text, so a chat app or a
// client with no widgets still sees what the widget shows.
func (c commands) widget(widget *extensionsv1.Widget) slash.Command {
	spec, extension, key := widget.GetSpec(), widget.GetExtension(), widget.GetKey()
	help := strs.Filled(spec.GetHelp(), "Widget of "+extension)
	return slash.Command{Name: spec.GetId(), Usage: spec.GetUsage(), Help: help, Extra: extension != extensions.Itself, Sessionless: true,
		ReadOnly: true, UiAction: slash.OpenWidget(extension, key),
		Run: func(ctx context.Context, call *slash.Call) (string, error) {
			argument := strings.TrimSpace(call.Argument)
			call.Open(slash.OpenWidget(extension, key).WithArgument(argument))
			if call.Caller().Has(extensionsserver.WidgetsFeature) {
				return "", nil
			}
			return c.verbs.Glance(ctx, call.Config, widget, argument)
		}}
}

// Subcommands that only display data held by the extensions view: installed extensions, catalog, updates (including bare install or
// update), idle tasks, sign-ins, presence, validation, read-only doctor checks, installed packs, and project extensions. Install,
// update, and pack previews fetch and stage remote sources, so they are excluded.
var (
	shows = []string{"list", "show", "catalog", "updates", "install", "update", "idle", "signins", "presence", "validate", "doctor",
		"pack list", "packs list", "project", "project show", "projects", "projects show"}
	showsNot = []string{"install * ...", "update * ...", "idle * pause ...", "idle * resume ...", "doctor ... fix ...",
		"doctor ... repair ...", "doctor ... --fix ...", "doctor ... --repair ...", "doctor ... dismiss ...", "doctor ... restore ..."}
)

// extensions dispatches /extensions commands against the session profile and working directory.
func (c commands) extensions(ctx context.Context, call *slash.Call) (string, error) {
	said, err := slash.Answered(c.verbs.Run(extensionsserver.Calling(extensionsserver.FromSurface(ctx, call.Platform, call.Commands != nil),
		call), call.Config, call.Cwd, call.Argument))
	if err == nil && call.UiAction == nil && c.named(ctx, call) {
		// An installed extension's name alone shows that extension.
		call.Open(slash.OpenView("extensions").WithArgument(strings.TrimSpace(call.Argument)))
	}
	return said, err
}

// named reports whether the argument, after an "@profile" prefix, is a single installed extension name rather than a subcommand.
func (c commands) named(ctx context.Context, call *slash.Call) bool {
	cfg, rest := call.Config, strings.TrimSpace(call.Argument)
	if named, after := profile.Split(rest); named != "" {
		reached, err := views.Profile(ctx, cfg, named)
		if err != nil {
			return false
		}
		cfg, rest = reached, after
	}
	words := strings.Fields(rest)
	return len(words) == 1 && !slices.Contains(own, strings.ToLower(words[0])) && c.verbs.Names(cfg, words[0])
}

// own lists the words /extensions reads as its own subcommands before it looks for an extension of that name.
var own = []string{"list", "help", "pack", "packs", "validate", "doctor", "project", "projects", "catalog", "install", "add", "updates",
	"update", "idle", "signins", "signin", "signout", "refresh", "presence", "show", "on", "off", "remove", "verify", "restart"}
