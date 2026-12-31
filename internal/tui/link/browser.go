package link

import (
	"context"
	"errors"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath-server/v2/pkg/browser"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
)

// ThisBrowser opens an address in the web browser of this computer. The program hands it over in [Options.Browser], and nothing else names
// it, so no test opens a browser. A browser started any other way than through the SDK counts as an agent's process, which the server
// refuses.
func ThisBrowser(ctx context.Context, address string) error { return browser.Open(ctx, address) }

// Browse opens a web address in the browser of the person at this computer. It refuses anything but an http or https address, and fits
// icebath.SignInOptions.Open.
func (l *Link) Browse(ctx context.Context, address string) error {
	open := l.browser
	if open == nil {
		open = func(context.Context, string) error { return errors.New("This window has no browser to open links in.") }
	}
	_, err := icebath.OpenAction(ctx, &slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_CLIENT_ACTION, Target: icebath.ActionOpen, Argument: address}, open)
	return err
}

// Follow opens a web address the person followed. One that does not open is told with the address, to open it by hand.
func (l *Link) Follow(address string) {
	Once(l, Act[string]{Name: "Open the link", Call: func(ctx context.Context, _ Conn, address string) (Outcome, error) {
		if err := l.Browse(ctx, address); err != nil {
			return Outcome{Tone: Broke, Said: Sentence(err), Next: "Open it yourself: " + address, Err: err}, nil
		}
		return Outcome{}, nil
	}}, address)
}
