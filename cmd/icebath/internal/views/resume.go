package views

import (
	"cmp"
	"context"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// resumeView is the picker for resuming an earlier session.
func resumeView() View {
	return View{
		Target: "resume", Also: []string{"sessions", "search"}, Title: "Sessions", About: "Resume a previous session by title or message content",
		Group: GroupSession, Words: "resume continue history open search find", Dialog: true,
		Render: func(open Open) m.Node { return resumePicker(open) },
	}
}

// resumePicker lists the profile's sessions, newest first, and the sessions with messages that match what the user typed.
var resumePicker = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	sessions := m.UseStore(c, app.Sessions)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	query, setQuery := m.UseState(c, strings.TrimSpace(open.Argument))
	asked := m.UseDebounce(c, strings.TrimSpace(query), 250*time.Millisecond)
	hits := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*sessionsv1.Hit, error) {
		if len(asked) < 3 {
			return nil, nil
		}
		answer, err := sessionsv1connect.NewSessionServiceClient(conn).Search(ctx, &sessionsv1.SearchRequest{Query: asked, Limit: 20})
		return answer.GetHits(), err
	}, nil, asked)

	needle := strings.ToLower(strings.TrimSpace(query))
	options := make([]kit.Option, 0, len(sessions.Rows)+len(hits.Value))
	seen := map[string]bool{}
	for _, session := range sessions.Rows {
		title := kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview(), w.T("Untitled")))
		where := kit.Tilde(cmp.Or(session.GetWorkspace(), session.GetDirectory()))
		if needle != "" && !strings.Contains(strings.ToLower(title+" "+where+" "+session.GetGitBranch()), needle) {
			continue
		}
		seen[session.GetId()] = true
		group := kit.Day(w, kit.At(session.GetUpdated()))
		if session.GetPinned() {
			group = w.T("Pinned")
		}
		options = append(options, kit.Option{Value: session.GetId(), Title: title, About: where, Badge: kit.Since(w, kit.At(session.GetUpdated())), Group: group})
	}
	for _, hit := range hits.Value {
		if seen[hit.GetSessionId()] {
			continue
		}
		seen[hit.GetSessionId()] = true
		options = append(options, kit.Option{Value: hit.GetSessionId(), Title: kit.OneLine(cmp.Or(hit.GetTitle(), w.T("Untitled"))),
			About: kit.OneLine(hit.GetSnippet()), Badge: kit.Since(w, kit.At(hit.GetTime())), Group: w.T("Matching messages")})
	}
	return kit.Pick(kit.PickProps{
		Title: w.T("Sessions"), Options: options, Current: shown, Loading: !sessions.Loaded || hits.Loading, Problem: sessions.Problem,
		Find: setQuery, Close: open.Close,
		Submit: func(_ context.Context, id string) error {
			nav.Session(id)
			return nil
		},
	})
})
