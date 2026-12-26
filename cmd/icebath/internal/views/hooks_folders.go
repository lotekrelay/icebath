package views

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	hooksv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// hooksFolders draws the hook folders tab: every folder with a HOOK.yaml the profile finds, with its approval and its last runs, and
// approves, turns on and off, and tests them.
var hooksFolders = m.Component(func(c *m.Ctx, p hooksTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	list := p.held.list
	actions := append([]kit.Action{{Key: "F", Title: hooksFoldersWord(w, list.GetFoldersOn()), Run: func() {
		hooksSet(run, app, w, p.profile, hooksFoldersOn, !list.GetFoldersOn())
	}}}, hooksCommon(w, nav, app, p)...)
	about := w.T("A hook folder has a HOOK.yaml that lists its events and its command.")
	if roots := list.GetRoots(); len(roots) > 0 {
		about = w.T("A hook folder has a HOOK.yaml that lists its events and its command. Put one in %s.", w.Either(hooksTildes(roots)...))
	}
	if !list.GetFoldersOn() && p.ready {
		about = w.T("Hook folders are disabled for this profile.")
	}
	return kit.Browse(kit.BrowseProps[*hooksv1.Folder]{
		Page:   hooksFrame(w, p, run.Busy, actions),
		ID:     "hooks-folders",
		Items:  list.GetFolders(),
		Choose: p.item,
		Empty: kit.EmptyProps{Loading: !p.ready, Problem: off(list == nil, p.held.gone), Title: w.T("No hook folders"),
			About: about},
		Row: func(folder *hooksv1.Folder) kit.Row {
			group := w.T("Shared")
			if folder.GetFrom() == "profile" {
				group = w.T("This profile")
			}
			// The badge says the approval, so the note says the events the folder runs on.
			return kit.Row{Key: folder.GetName(), Title: cmp.Or(folder.GetTitle(), folder.GetName()),
				Note:  strings.Join(hooksEventTitles(list, folder.GetEvents()), ", "),
				Badge: hooksApprovalBadge(w, folder.GetApproval()), Tone: hooksApprovalTone(folder.GetApproval(), folder.GetFailing() || folder.GetProblem() != ""),
				Group: group, Dim: !folder.GetRuns(), Find: folder.GetName() + " " + folder.GetDescription()}
		},
		Detail: func(folder *hooksv1.Folder) m.Node { return hooksFolderDetail(th, w, list, folder) },
		Actions: func(folder *hooksv1.Folder) []kit.Action {
			name := folder.GetName()
			waits := folder.GetPending() || folder.GetApproval() == hooksv1.Approval_APPROVAL_CHANGED
			unreadable := folder.GetApproval() == hooksv1.Approval_APPROVAL_UNREADABLE
			change := func(fn func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.ChangeResponse, error)) {
				hooksChange(run, app, w, fn)
			}
			allow := func() {
				change(func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.ChangeResponse, error) {
					return service.AllowFolder(ctx, &hooksv1.FolderRequest{Profile: p.profile, Name: name})
				})
			}
			test := func() {
				events := folder.GetEvents()
				start := func(event string) {
					hooksTest(nav, w, hooksTestProps{title: w.T("Testing the hook folder %s", cmp.Or(folder.GetTitle(), name)),
						run: func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.TestResponse, error) {
							return service.TestFolder(ctx, &hooksv1.TestFolderRequest{Profile: p.profile, Name: name, Event: event, RequestId: uuid.NewString()})
						}})
				}
				if len(events) < 2 {
					start("")
					return
				}
				options := make([]kit.Option, 0, len(events))
				for _, event := range events {
					options = append(options, kit.Option{Value: event, Title: hooksEventTitle(list, event), About: event})
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Pick(kit.PickProps{Title: w.T("Test on which event?"), Options: options, Close: close,
						Submit: func(_ context.Context, event string) error {
							start(event)
							return nil
						}})
				})
			}
			approval := kit.Action{Key: "a", Title: w.T("approve"), Main: waits, Off: off(unreadable, w.T("Its HOOK.yaml cannot be read.")), Run: allow}
			if folder.GetAllowed() && !waits {
				approval = kit.Action{Key: "a", Title: w.T("take back approval"), Run: func() {
					change(func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.ChangeResponse, error) {
						return service.RevokeFolder(ctx, &hooksv1.FolderRequest{Profile: p.profile, Name: name})
					})
				}}
			}
			// Enter runs the main action: approving a folder that waits, and testing it otherwise.
			return []kit.Action{
				approval,
				{Key: "space", Title: mcpSwitchWord(w, !folder.GetOff()), Off: off(unreadable, w.T("Its HOOK.yaml cannot be read.")), Run: func() {
					change(func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.ChangeResponse, error) {
						return service.SwitchFolder(ctx, &hooksv1.SwitchFolderRequest{Profile: p.profile, Name: name, On: folder.GetOff()})
					})
				}},
				{Key: "t", Title: w.T("test"), Main: !waits, Off: off(unreadable, w.T("Its HOOK.yaml cannot be read.")), Run: test},
				{Key: "c", Title: w.T("copy the folder"), Run: func() {
					mcpCopy(app, clip, folder.GetPath(), w.T("Copied folder path to clipboard."))
				}},
			}
		},
	})
})

// hooksFolderDetail draws one hook folder in full: where it is, the events it runs on, its command, its approval and its last runs.
func hooksFolderDetail(th m.Theme, w *lang.Language, list *hooksv1.ListResponse, folder *hooksv1.Folder) m.Node {
	var events []string
	for _, event := range folder.GetEvents() {
		events = append(events, hooksEventTitle(list, event)+"  "+event)
	}
	approved := ""
	if at := mcpWhen(folder.GetApprovedAt()); !at.IsZero() {
		approved = w.When(at)
	}
	from := w.T("Shared by every profile")
	if folder.GetFrom() == "profile" {
		from = w.T("This profile")
	}
	state := folder.GetState()
	switch {
	case folder.GetPending():
		state = w.T("%s. It does not run until you approve it.", state)
	case folder.GetApproval() == hooksv1.Approval_APPROVAL_CHANGED:
		state = w.T("%s. It does not run until you approve it again.", state)
	}
	facts := []kit.Fact{
		{Name: w.T("Approval"), Value: state, Tone: hooksApprovalTone(folder.GetApproval(), false)},
		{Name: w.T("Approved"), Value: approved},
		{Name: w.T("Cannot load"), Value: folder.GetProblem(), Tone: core.ToneError},
		{Name: w.T("Name"), Value: folder.GetName(), Code: true},
		{Name: w.T("Folder"), Value: kit.Tilde(folder.GetPath()), Code: true},
		{Name: w.T("From"), Value: from},
		{Name: w.T("Command"), Value: folder.GetCommand(), Code: true},
		{Name: w.T("Command found"), Value: off(!folder.GetPresent() && folder.GetCommand() != "", w.T("No. It is missing or cannot run.")),
			Tone: core.ToneError},
		{Name: w.T("Times out after"), Value: off(folder.GetTimeout() > 0, kit.Took(time.Duration(folder.GetTimeout())*time.Second))},
		{Name: w.T("Never runs on"), Value: w.List(folder.GetUnfired()...), Tone: core.ToneWarn},
	}
	facts = append(facts, hooksLastFacts(w, folder.GetLast())...)
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, cmp.Or(folder.GetTitle(), folder.GetName()), folder.GetDescription()),
		kit.Facts(facts),
		kit.Part(th, w.As("event", "Runs on"), kit.Items(th, core.ToneInfo, events...)),
		kit.Part(th, w.T("Notes from loading it"), kit.Items(th, core.ToneWarn, folder.GetNotes()...)),
	)
}

// hooksTildes returns folders with the home folder written as "~".
func hooksTildes(folders []string) []string {
	out := make([]string, 0, len(folders))
	for _, folder := range folders {
		out = append(out, kit.Tilde(folder))
	}
	return out
}
