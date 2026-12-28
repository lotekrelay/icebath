package sessions

import (
	"context"
	"slices"
	"sync"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// kept has the notices that each window has received. The server sends each notice only once, so they stay here until the user dismisses
// them. The keys are *kit.Env, and the values are *state.Store[[]string].
var kept sync.Map

// notices has the session store's notices for this window.
type notices struct {
	said   []string // The notices, oldest first
	err    error    // The error from the last read, if any
	reload func()   // Checks for new notices
	clear  func()   // Dismisses all notices
}

// useNotices reads the session store's new notices and returns them together with the earlier notices.
func useNotices(c *state.Ctx) notices {
	env := kit.Use(c)
	found, _ := kept.LoadOrStore(env, state.NewStore([]string(nil)))
	store := found.(*state.Store[[]string])
	asked := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.NoticesResponse, error) {
		answer, err := stored(env).Notices(ctx, &sessionsv1.NoticesRequest{RequestId: newRequest()})
		if err != nil {
			return nil, err
		}
		store.Update(func(all []string) []string {
			all = slices.Clone(all)
			for _, one := range answer.GetNotices() {
				if !slices.Contains(all, one) {
					all = append(all, one)
				}
			}
			return all
		})
		return answer, nil
	})
	return notices{said: state.Use(c, store), err: asked.Err, reload: asked.Reload, clear: func() { store.Set(nil) }}
}

// noticeList shows the session store's notices.
var noticeList = component.New(func(c *state.Ctx, all notices) element.Node {
	var content element.Node
	switch {
	case all.err != nil:
		content = kit.Failed(all.err, all.reload)
	case len(all.said) == 0:
		content = kit.Empty(kit.T("There are no notices from the session store."))
	default:
		cards := make([]element.Node, len(all.said))
		for i, one := range all.said {
			cards[i] = kit.Banner(style.Warning, one)
		}
		content = component.Col(component.Props{Gap: 1}, cards...)
	}
	return kit.Body(kit.BodyProps{
		Plain: true, Scroll: true,
		About: kit.T("The session store shows each notice once per window, for example when it has moved a damaged database file out of the way."),
		Actions: []kit.Action{
			{Label: kit.T("Check again"), Key: "r", Do: all.reload},
			{Label: kit.T("Dismiss all"), Key: "x", Disabled: len(all.said) == 0, Do: all.clear},
		},
	}, content)
})
