// Package tui is the icebath terminal client: a thin layer over the server's Go SDK and matrix.
//
//   - link holds the connection and gives screens four ways to use it.
//   - ui holds the theme and the page shapes screens share.
//   - shell is the root window: the rail, the header, the history, the palette and everything that waits for the person.
//   - Each place is a package of its own, which [Places] lists.
//
// README.md beside this file is the guide for writing a place.
package tui

import (
	"context"
	"errors"
	"runtime/debug"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/automations"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/messaging"
	"github.com/lotekrelay/icebath/v3/internal/tui/models"
	"github.com/lotekrelay/icebath/v3/internal/tui/safety"
	"github.com/lotekrelay/icebath/v3/internal/tui/settings"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/system"
	"github.com/lotekrelay/icebath/v3/internal/tui/tasks"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
	"github.com/lotekrelay/icebath/v3/internal/web"
)

// Places returns the places of the window in the order of the rail. The first page of the first one shows as the window opens. sound is
// what voice hears and plays with.
func Places(sound speak.Sound) []shell.Place {
	return []shell.Place{
		chat.Place(sound),
		tasks.Place(),
		automations.Place(),
		messaging.Place(),
		toolbox.Place(),
		models.Place(),
		safety.Place(),
		system.Place(),
		settings.Place(),
	}
}

// Run connects to the server the settings folder names, or starts one inside this process, and shows the client until the person quits.
func Run(ctx context.Context) error { return run(ctx, speak.Computer()) }

func run(ctx context.Context, sound speak.Sound) error {
	registry, err := shell.New(Places(sound)...)
	if err != nil {
		return err
	}
	file, err := link.File()
	if err != nil {
		return err
	}
	webapp, err := web.Files()
	if err != nil {
		return err
	}
	options := link.Options{Version: version(), File: file, Browser: link.ThisBrowser, Connect: func(ctx context.Context, client icebath.ClientOptions) (*icebath.Client, error) {
		return icebath.Connect(ctx, icebath.ConnectOptions{Client: client, Server: icebath.ServerOptions{Webapp: webapp}, StartService: true})
	}}
	opened := make(chan *link.Link, 1)
	open := func(ctx context.Context) (*link.Link, error) {
		l, err := link.Open(ctx, options)
		if err == nil {
			opened <- l
		}
		return l, err
	}
	err = app.Run(ctx, shell.Start(open, registry), &app.Options{Theme: ui.Seed(ui.System, style.SchemeAuto)})
	if errors.Is(err, app.ErrInterrupted) || ctx.Err() != nil {
		err = nil
	}
	select {
	case l := <-opened:
		return errors.Join(err, l.Close())
	default:
		return err
	}
}

// version returns the release this program was built from, empty for a development build.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "(devel)" {
		return ""
	}
	return info.Main.Version
}
