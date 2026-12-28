package backup

import (
	"slices"
	"time"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// upload is an archive that this window sent to the server. The server keeps it for a limited time.
type upload struct {
	server  string // The server's address
	id      string // Upload ID for Verify and Restore
	name    string // File name on this computer
	expires time.Time
	archive *backupv1.Archive
}

// checked is the result of the last database check.
type checked struct {
	server string // The checked server's address
	at     time.Time
	mended bool // The check was allowed to make repairs
	damage []*backupv1.Damage
}

// shelf is the state that the views keep while the program runs, even when they are closed. The server does not list this data.
type shelf struct {
	uploads *state.Store[[]upload]
	check   *state.Store[checked]
	changes *state.Store[int] // Number of changes the views have made on the server. Every visible list reloads when it increases.
}

func newShelf() *shelf {
	return &shelf{uploads: state.NewStore([]upload(nil)), check: state.NewStore(checked{}), changes: state.NewStore(0)}
}

// changed reloads every list in the views.
func (s *shelf) changed() {
	s.changes.Update(func(n int) int { return n + 1 })
}

// useChanges returns a number that increases with every change, for use as a query dependency.
func (s *shelf) useChanges(c *state.Ctx) int {
	return state.Use(c, s.changes)
}

// useUploads returns the archives that the server still keeps for this window, newest first.
func (s *shelf) useUploads(c *state.Ctx) []upload {
	server := kit.Use(c).Client.Reach().Server
	return slices.DeleteFunc(slices.Clone(state.Use(c, s.uploads)), func(u upload) bool {
		return u.server != server || time.Now().After(u.expires)
	})
}

// add records an uploaded archive.
func (s *shelf) add(u upload) {
	s.uploads.Update(func(all []upload) []upload { return append([]upload{u}, all...) })
}

// drop removes an uploaded archive that the server has deleted.
func (s *shelf) drop(id string) {
	s.uploads.Update(func(all []upload) []upload {
		return slices.DeleteFunc(slices.Clone(all), func(u upload) bool { return u.id == id })
	})
}

// useCheck returns the result of this server's last database check. The time is zero if the databases have not been checked.
func (s *shelf) useCheck(c *state.Ctx) checked {
	last := state.Use(c, s.check)
	if last.server != kit.Use(c).Client.Reach().Server {
		return checked{}
	}
	return last
}
