// The icebath program. Started in a terminal, with its standard input and its standard output both one, it is the terminal client.
// Started without a terminal it is the icebath server. It takes no arguments.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/web"
)

func main() {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		webapp, err := web.Files()
		if err != nil {
			fmt.Fprintf(os.Stderr, "icebath: %v\n", err)
			os.Exit(1)
		}
		icebath.MainWith(icebath.MainOptions{Webapp: webapp})
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := tui.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "icebath: %v\n", err)
		os.Exit(1)
	}
}
