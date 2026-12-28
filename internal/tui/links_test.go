package tui

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"testing"

	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1/slashv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
	"github.com/lotekrelay/icebath/v3/internal/tui/views"
)

// TestViewsAreSound checks the list of views: every view has everything the palette shows, and each name belongs to a single view.
func TestViewsAreSound(t *testing.T) {
	names := map[string]string{}
	for _, v := range views.All() {
		if v.ID == "" || v.Title == "" || v.Group == "" || v.About == "" || v.Render == nil {
			t.Errorf("the view %q lacks an ID, a title, a group, a description or a Render function", kit.Or(v.ID, v.Title))
		}
		for _, name := range append([]string{v.ID}, v.Aliases...) {
			if other, taken := names[name]; taken {
				t.Errorf("the views %q and %q both answer to %q", other, v.ID, name)
			}
			names[name] = v.ID
		}
	}
}

// TestLinksLead checks that every view ID or alias in the client's calls to Open exists.
func TestLinksLead(t *testing.T) {
	names := map[string]bool{}
	for _, v := range views.All() {
		names[v.ID] = true
		for _, alias := range v.Aliases {
			names[alias] = true
		}
	}
	opens := regexp.MustCompile(`\.Open\("([^"]+)"`)
	var missing []string
	for _, s := range sources(t) {
		for _, match := range opens.FindAllStringSubmatch(s.text, -1) {
			if !names[match[1]] {
				missing = append(missing, s.path+" opens "+match[1])
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d links lead to a view that does not exist:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
}

// TestCommandsLead checks that the client has a view for every slash command that asks a client to open a view.
func TestCommandsLead(t *testing.T) {
	env := kittest.Start(t, views.All()...)
	listed, err := slashv1connect.NewSlashServiceClient(env.Conn()).List(context.Background(), &slashv1.ListRequest{
		Surface: kit.Surface, Folder: env.Folder,
	})
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	asked := 0
	for _, command := range listed.GetCommands() {
		action := command.GetUiAction()
		target := ""
		switch action.GetKind() {
		case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW:
			target = action.GetTarget()
		case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_AREA, slashv1.UiActionKind_UI_ACTION_KIND_OPEN_SETTING:
			target = kit.SettingsView
		case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_WIDGET:
			target = kit.WidgetView
		default:
			continue
		}
		asked++
		if _, _, ok := env.Find(target, action.GetArgument()); !ok {
			missing = append(missing, "/"+command.GetName()+" asks for the view "+target)
		}
	}
	t.Logf("%d of %d commands ask for a view", asked, len(listed.GetCommands()))
	if asked == 0 {
		t.Error("none of the server commands asks for a view, so the test did not check anything")
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d commands ask for a view that does not exist:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
}
