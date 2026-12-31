package settings

import (
	"context"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// general is the first page of Settings: every setting no other page edits, with a search over all of them, the variables settings and
// providers read, the languages icebath speaks, and the files that hold it all.
var general = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, settingsform.ID)
	shell.UseVisit(c, v, func(v shell.Visit) {
		if v.Target == "language" && !settingsform.Asked(v) {
			show("languages")
		} else {
			show(settingsform.ID)
		}
	})
	return ui.Parts("General", state.Bind(at, show),
		ui.Part{ID: settingsform.ID, Label: "Settings", Content: settingsform.Everything("general", v)},
		ui.Part{ID: "variables", Label: "Variables", Content: variables()},
		ui.Part{ID: "languages", Label: "Languages", Content: languages()},
		ui.Part{ID: "files", Label: "Files and checks", Content: files()})
})

// useChecks is a hook that reads the variables settings and providers use, and what is wrong with the settings files.
func useChecks(c *state.Ctx) link.Data[*configv1.CheckResponse] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.CheckResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Check(ctx, &configv1.CheckRequest{})
	})
}
