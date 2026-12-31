package kit

import (
	"context"
	"regexp"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// dotted finds what can be the key of a setting in a sentence of any language.
var dotted = regexp.MustCompile(`[a-z][a-z0-9_]*(?:\.[a-z0-9_-]+)+`)

type namedProps struct{ sentence, key string }

// Named is the button, with its key, that opens the setting a sentence of the server names, such as "Turn on webhook_listener.enabled."
// It shows once the server confirmed that there is such a setting, and nothing otherwise. It changes no setting.
func Named(sentence, key string) element.Node { return named(namedProps{sentence, key}) }

var named = component.New(func(c *state.Ctx, p namedProps) element.Node {
	nav := state.Use(c, shell.Current)
	key := dotted.FindString(p.sentence)
	found, _ := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.Setting, error) {
		if key == "" {
			return nil, nil
		}
		got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: key})
		return got.GetSetting(), err
	}, key).Value()
	if found == nil {
		return nil // A sentence that names no setting leads nowhere, and so does one whose setting cannot be read.
	}
	return opens(opensProps{ui.Can("Open the setting", p.key, func() { nav.Setting(found.GetKey()) })})
})

type opensProps struct{ command ui.Command }

var opens = component.New(func(c *state.Ctx, p opensProps) element.Node {
	ui.UseCommands(c, p.command)
	return ui.Buttons(false, p.command)
})
