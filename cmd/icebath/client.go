package main

import (
	"context"

	"github.com/lotekrelay/icebath/v3/internal/tui"
)

// client runs the terminal client until the user quits. It joins the settings folder's server, or starts a server in this process
// when the folder does not have a running server, and shows the conversation with the agent and a view for each part of the server.
func client(ctx context.Context) error {
	return tui.Run(ctx)
}
