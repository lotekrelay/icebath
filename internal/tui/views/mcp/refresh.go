package mcp

import (
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// changes counts the changes made through the views, so that every open view reloads its data right away. Env.Refresh would restart all
// views and lose the user's current tab, row and text.
var changes = state.NewStore(0)

// changed tells the views that something about the servers has changed.
func changed() {
	changes.Update(func(n int) int { return n + 1 })
}

// refreshed identifies the state that a query last loaded.
type refreshed struct {
	changes int
	seen    string
}

// asked returns a query that reloads after a change through the views and when seen changes. The previous answer stays until the new
// answer arrives.
func asked[A any](c *state.Ctx, q kit.Query[A], seen string) kit.Query[A] {
	now := refreshed{changes: state.Use(c, changes), seen: seen}
	first := state.UseMemo(c, func() refreshed { return now }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		if now != first {
			q.Reload()
		}
		return nil
	}, state.On(now))
	return q
}
