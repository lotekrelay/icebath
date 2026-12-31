package web

import (
	"context"
	"strings"
	"testing"

	webv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1/webv1connect"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) { harness.Main(m) }

// looks are the three ways a page is looked at.
var looks = map[string]struct {
	size  style.Size
	light bool
}{"wide": {harness.Wide, false}, "light": {harness.Wide, true}, "small": {harness.Small, false}}

func read(r *harness.Rig) *webv1.ListResponse {
	r.T.Helper()
	all, err := webv1connect.NewWebServiceClient(r.Conn).List(context.Background(), &webv1.ListRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	return all
}

func pick(r *harness.Rig, words string) {
	r.T.Helper()
	r.Keys("/", "end", "ctrl+u")
	r.Type(words)
	r.Keys("enter")
	r.Until("the list to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
	if r.Screen().W < 100 {
		r.Keys("enter")
	}
}

// What serves shows first in the server's words. One service is chosen for searching and another for reading, and both are set back.
func TestChoose(t *testing.T) {
	for name, look := range looks {
		t.Run(name, func(t *testing.T) {
			size := look.size
			r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{Page()}}}, Size: size, Light: look.light})
			all := read(r)
			r.See(strings.Join(strings.Fields(all.GetServing())[:3], " "))
			if r.Shows("Back to automatic") {
				t.Fatal("The way back to automatic is offered while it is automatic.")
			}
			r.Shot("web-" + name)
			var search, page *webv1.Backend
			for _, b := range all.GetBackends() {
				if b.GetUsable() && b.GetSearch() && !b.GetSearching() && !b.GetExtract() && search == nil {
					search = b
				}
			}
			for _, b := range all.GetBackends() {
				if b.GetUsable() && b.GetExtract() && b.GetName() != search.GetName() && page == nil {
					page = b
				}
			}
			if search == nil || page == nil {
				t.Fatalf("The server offers no two services that work without an account: %v", all)
			}
			pick(r, search.GetTitle())
			r.TabTo("button", "Use for searching")
			r.Keys("enter")
			r.Until("the server to search with "+search.GetName(), func() bool { return read(r).GetSearchBackend() == search.GetName() })
			r.See("Back to automatic")
			if size == harness.Small {
				r.Keys("esc")
			}
			pick(r, page.GetTitle())
			r.TabTo("button", "Use for reading pages")
			r.Keys("enter")
			r.Until("the server to read with "+page.GetName(), func() bool { return read(r).GetExtractBackend() == page.GetName() })
			r.Shot("web-chosen-" + name)
			if size == harness.Small {
				r.Keys("esc")
			}
			r.Keys("a")
			r.Until("the server to choose by itself", func() bool { return !chosen(read(r)) })
			r.Gone("Back to automatic")
		})
	}
}

// A service without its key leads to the setting that takes it, and offers no use before.
func TestNeeds(t *testing.T) {
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{Page()}}}, Light: true})
	r.See("Needs something first")
	pick(r, "Brave")
	r.See("Set its API key")
	if r.Shows("Use for both") {
		t.Fatal("A service without a key can be chosen.")
	}
	r.Shot("web-needs-light")
	r.Keys("o")
	r.Until("the address of the keys to open", func() bool { return len(harness.Opened(t)) == 1 })
	r.Keys("y")
	r.See("BRAVE")
	r.Shot("web-key-light")
}
