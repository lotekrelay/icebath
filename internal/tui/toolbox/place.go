// Package toolbox is the Toolbox place: everything the agent can use, whether it works, and turning it on or off. Each page is a package of
// its own under this one, and kit holds what they share.
package toolbox

import (
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/browser"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/desktop"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/extensions"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/hooks"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/images"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/lsp"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/mcp"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/meetings"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/memory"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/skills"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/spotify"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/tools"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/web"
)

// Place returns the Toolbox place with its pages in the order of the rail.
func Place() shell.Place {
	return shell.Place{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{
		tools.Page(), mcp.Page(), skills.Page(), memory.Page(), hooks.Page(), extensions.Page(), lsp.Page(),
		browser.Page(), desktop.Page(), web.Page(), images.Page(), meetings.Page(), spotify.Page(),
	}}
}
