package log

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// address is a web address, which can name a host by its number in brackets.
var address = regexp.MustCompile("https?://(?:\\[[0-9a-fA-F:.]+\\][^\\s<>\"'`|\\\\\\x1b\\[\\]]*|[^\\s<>\"'`|\\\\\\x1b\\[\\]]+)")

// linksIn returns the web addresses in a text, each once, in order.
func linksIn(text string) []string {
	var all []string
	for _, found := range address.FindAllString(text, -1) {
		for { // What closes the sentence or the Markdown around an address is no part of it.
			short := strings.TrimRight(found, ".,;:!?*_~")
			for _, pair := range []string{"()", "{}"} {
				if strings.HasSuffix(short, pair[1:]) && strings.Count(short, pair[1:]) > strings.Count(short, pair[:1]) {
					short = short[:len(short)-1]
				}
			}
			if short == found {
				break
			}
			found = short
		}
		if !slices.Contains(all, found) {
			all = append(all, found)
		}
	}
	return all
}

// follows opens a web address in the browser of this computer.
func follows(l *link.Link) link.Act[string] {
	return link.Act[string]{Name: "Open the link", Call: func(ctx context.Context, _ link.Conn, address string) (link.Outcome, error) {
		if err := l.Browse(ctx, address); err != nil {
			return link.Outcome{Tone: link.Broke, Said: link.Sentence(err), Next: "Open it yourself: " + address, Err: err}, nil
		}
		return link.Outcome{}, nil
	}}
}

// useLinks is a hook that opens the links of a text: the only one at once, and one of several from a list. The command is there when the text has a
// link, and the node is the list.
func useLinks(c *state.Ctx, text string) (open []ui.Command, chooser element.Node) {
	l := state.Use(c, link.Current)
	all := state.UseMemo(c, func() []string { return linksIn(text) }, state.On(text))
	choosing, choose := state.UseState(c, false)
	follow := link.Do(c, follows(l))
	if len(all) > 0 {
		label := "Open the link"
		if len(all) > 1 {
			label = "Open a link"
		}
		open = []ui.Command{ui.Can(label, "w", func() {
			if len(all) == 1 {
				follow.Run(all[0])
				return
			}
			choose(true)
		})}
	}
	if !choosing {
		return open, nil
	}
	return open, linkList(linksProps{all, func(address string) {
		choose(false)
		if address != "" {
			follow.Run(address)
		}
	}})
}

type linksProps struct {
	all  []string
	done func(address string) // Runs with the chosen address, and with none when the person closes the list.
}

// linkList has the person choose one of several links.
var linkList = component.New(func(c *state.Ctx, p linksProps) element.Node {
	at := state.UseBinding(c, state.Default(p.all[0]))
	list := component.ListProps[string]{}
	list.Label, list.Items, list.Selected, list.AutoFocus = "Links", p.all, at, true
	list.ItemKey = func(address string) string { return address }
	list.ItemText = list.ItemKey
	list.MaxHeight = style.Cells(12)
	list.OnActivate = func(e component.Entry[string]) { p.done(e.Item) }
	return ui.Dialog(component.DialogProps{Parts: component.Parts{Title: "Open a link"}, Open: state.Bind(true, func(open bool) {
		if !open {
			p.done("")
		}
	})}, component.List(list))
})
