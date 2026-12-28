package main

import (
	"context"
	"errors"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"

	icebath "github.com/lotekrelay/icebath-server/v2"
)

// client is the terminal client. It joins the settings folder's server, or starts a server in this process when nothing serves the
// folder, and draws with matrix until it is quit.
func client(ctx context.Context) error {
	c, err := icebath.Connect(ctx, icebath.ConnectOptions{Client: icebath.ClientOptions{Label: icebath.Label{Kind: icebath.KindTUI}}})
	if err != nil {
		return err
	}
	defer c.Close()
	err = app.Run(ctx, joined(c.Reach()), &app.Options{WindowProps: app.WindowProps{Title: "icebath"}})
	if errors.Is(err, app.ErrInterrupted) {
		return nil
	}
	return err
}

// joined shows where the client reached a server.
func joined(reach icebath.Reach) element.Node {
	server := reach.Server
	if server == "" {
		server = "in this program"
	}
	return component.Col(component.Props{},
		component.Text("icebath"),
		component.Text("Profile: "+reach.Profile),
		component.Text("Server: "+server),
	)
}
