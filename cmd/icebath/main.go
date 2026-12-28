// The icebath program. Started in a terminal, with its standard input and its standard output both one, it is the terminal client.
// Started without a terminal it is the icebath server. It takes no arguments.
package main

import (
	"context"
	"fmt"
	"os"

	"golang.org/x/term"

	icebath "github.com/lotekrelay/icebath-server/v2"
)

func main() {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		icebath.Main()
		return
	}
	if err := client(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
