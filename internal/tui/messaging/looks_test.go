package messaging_test

import (
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// TestLight looks at each page on a light background, with something on it.
func TestLight(t *testing.T) {
	n := newIRC(t)
	r := start(t, harness.Options{Light: true, Prepare: func(_ string, conn link.Conn) { n.connect(t, conn); profiles(t, conn, "reviewer") }})
	r.See("Connected")
	r.Shot("apps-light")
	n.Write("alice", "Hello?")
	r.Go("People")
	r.See("If you let them in")
	r.Shot("people-light")
	r.Go("Bots")
	r.See("@")
	r.Shot("bots-light")
	r.Go("Rooms")
	r.See("No room yet")
	r.Shot("rooms-light")
	r.Go("Other icebaths")
	r.See("No other icebath yet")
	r.Shot("peers-light")
}

// TestSettingsStandWithTheirPages opens the Settings tab of each page and finds a setting of its own there.
func TestSettingsStandWithTheirPages(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	all := ask(t, configv1connect.NewConfigServiceClient(r.Conn).List, &configv1.ListRequest{}).GetSettings()
	for _, page := range []struct{ title, tab, section string }{{"Rooms", "3", "rooms"}, {"People", "5", "gateway.access"}, {"Bots", "3", "bots"}, {"Other icebaths", "2", "peers"}, {"Chat apps", "2", "gateway"}} {
		title := ""
		for _, x := range all {
			if x.GetSection() == page.section && !x.GetAdvanced() && !x.GetInternal() && !x.GetCustom() && title == "" {
				title = x.GetTitle()
			}
		}
		r.Go(page.title)
		r.Advance(200e6)
		r.Keys(page.tab)
		r.Until("the settings of "+page.title, func() bool { return title != "" && r.Shows(title) })
		r.Shot("settings-" + page.title)
	}
}

// TestGoingToThePageThatShows keeps the keyboard on the page.
func TestGoingToThePageThatShows(t *testing.T) {
	r := start(t, harness.Options{})
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Chat apps" })
	r.Go("Chat apps")
	r.Until("the list to have the keyboard again", func() bool { return r.Focus() == "listbox Chat apps" })
}
