package views

import (
	"context"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
)

// workspaceFindProps configure the workspace search.
type workspaceFindProps struct {
	// base is the session's folder, and the server's matches are relative to it
	base string
	// pick goes to the path the user picked, a folder when folder is set
	pick func(path string, folder bool)
	// close closes the search
	close func()
}

// workspaceFind searches the session's workspace for files and folders by name while the user types, best match first. The server
// matches them the way it completes an "@" reference in a message.
var workspaceFind = m.Component(func(c *m.Ctx, p workspaceFindProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	query, setQuery := m.UseState(c, "")
	asked := m.UseDebounce(c, strings.TrimSpace(query), 200*time.Millisecond)
	found := kit.UseLoad(c, func(ctx context.Context, _ core.Conn) ([]kit.Option, error) {
		if len([]rune(asked)) < 2 {
			return nil, nil
		}
		answer, err := app.Refer(ctx, "@"+asked)
		if err != nil {
			return nil, err
		}
		var options []kit.Option
		for _, offer := range answer.GetOffers() {
			text := offer.GetText()
			folder := strings.HasPrefix(text, "@folder:")
			if !folder && !strings.HasPrefix(text, "@file:") || strings.HasSuffix(text, ":") {
				continue
			}
			name := strings.TrimSuffix(offer.GetDisplay(), "/")
			if name == "" {
				continue
			}
			relative := name
			if where := offer.GetMeta(); where != "" {
				relative = strings.TrimSuffix(where, "/") + "/" + name
			}
			kind, badge := "file", ""
			if folder {
				kind, badge = "folder", w.T("folder")
			}
			options = append(options, kit.Option{Value: kind + ":" + workspaceJoin(p.base, relative), Title: name, About: offer.GetMeta(),
				Badge: badge})
		}
		return options, nil
	}, nil, asked)
	return kit.Pick(kit.PickProps{
		Title: w.T("Find a file"), Options: found.Value, Loading: found.Loading, Problem: found.Problem, Find: setQuery, Close: p.close,
		Submit: func(_ context.Context, value string) error {
			kind, path, _ := strings.Cut(value, ":")
			p.pick(path, kind == "folder")
			return nil
		},
	})
})
