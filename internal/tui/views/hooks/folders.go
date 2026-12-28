package hooks

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// folderKey identifies a hook folder by its path, because a profile folder and a shared folder can have the same name.
func folderKey(f *hooksv1.Folder) string { return f.GetPath() }

// foldersTab is the hook folder table.
var foldersTab = component.New(func(c *state.Ctx, props listingProps) element.Node {
	r := props.listed
	start := ""
	if props.at.Tab == tabFolders {
		for _, f := range r.GetFolders() {
			if f.GetName() == props.at.Name {
				start = folderKey(f)
				break
			}
		}
	}
	selected, _ := useRow(c, start, r.GetFolders(), folderKey)
	var off element.Node
	if !r.GetFoldersOn() {
		off = kit.Banner(style.Warning, kit.T("Hook folders are turned off in the settings, so they do not run."))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Hook folder settings"), Key: "s", Do: func() { props.settings(settingFolders) }},
		props.again(),
	}},
		off,
		kit.Table(kit.TableProps[*hooksv1.Folder]{
			Label: kit.T("Hook folders"), Items: r.GetFolders(), Key: folderKey, Selected: selected, Filter: len(r.GetFolders()) > 8,
			Empty: kit.T("There are no hook folders. A hook folder has a HOOK.yaml file that says what to run and when. icebath looks for hook folders in %s.",
				strings.Join(r.GetRoots(), ", ")),
			Columns: []kit.Column[*hooksv1.Folder]{
				{Title: kit.T("Approval"), Width: 16, Text: (*hooksv1.Folder).GetState,
					Tone: func(f *hooksv1.Folder) style.Tone { return approvalTone(f.GetApproval()) }},
				{Title: kit.T("Hook folder"), Width: style.Fr(2), Text: (*hooksv1.Folder).GetTitle},
				{Title: kit.T("Events"), Width: style.Fr(3), Text: func(f *hooksv1.Folder) string { return titles(r, f.GetEvents()) }},
				{Title: kit.T("From"), Width: 8, Text: folderFrom, Quiet: true},
				{Title: kit.T("Last run"), Width: 14, Text: func(f *hooksv1.Folder) string { return first(folderHealth(f)) },
					Tone: func(f *hooksv1.Folder) style.Tone { return second(folderHealth(f)) }},
			},
			OnOpen: func(f *hooksv1.Folder) {
				props.env.Push(f.GetTitle(), folderPage(folderPageProps{desk: props.desk, path: f.GetPath()}))
			},
			Actions: func(f *hooksv1.Folder) []kit.Action { return folderActions(props.desk, f) },
		}),
	)
})

// folderFrom says whether a hook folder is shared or belongs to the profile.
func folderFrom(f *hooksv1.Folder) string {
	if f.GetFrom() == "shared" {
		return kit.T("Shared")
	}
	return kit.T("Profile")
}

// folderHealth says whether a hook folder can run and how its last run went.
func folderHealth(f *hooksv1.Folder) (string, style.Tone) {
	switch {
	case f.GetProblem() != "":
		return kit.T("Cannot be read"), style.Danger
	case !f.GetPresent():
		return kit.T("Cannot start"), style.Danger
	}
	return lastRun(f.GetLast())
}

// folderActions returns the actions for a hook folder.
func folderActions(d desk, f *hooksv1.Folder) []kit.Action {
	name := f.GetName()
	allow := kit.T("Allow")
	if f.GetChanged() {
		allow = kit.T("Allow the change")
	}
	turn := kit.T("Turn off")
	if f.GetOff() {
		turn = kit.T("Turn on")
	}
	unread := f.GetProblem() != ""
	return []kit.Action{
		{Label: allow, Key: "w", Primary: f.GetPending(), Hidden: unread || f.GetAllowed() && !f.GetChanged(), Confirm: kit.T(
			"Allow the hook folder %s with its current files? It will run this command on the server's computer: %s",
			f.GetTitle(), f.GetCommand()),
			Run: func(ctx context.Context) error {
				answer, err := d.hooks().AllowFolder(ctx, &hooksv1.FolderRequest{Profile: d.profile, Name: name})
				return d.changed(kit.T("Hook folder allowed"), answer, err)
			}},
		{Label: kit.T("Revoke"), Key: "v", Hidden: !f.GetAllowed() && !f.GetChanged(),
			Confirm: kit.T("Revoke the approval for %s? Its files stay, but it does not run until you allow it again.", f.GetTitle()),
			Run: func(ctx context.Context) error {
				answer, err := d.hooks().RevokeFolder(ctx, &hooksv1.FolderRequest{Profile: d.profile, Name: name})
				return d.changed(kit.T("Approval revoked"), answer, err)
			}},
		{Label: turn, Key: "o", Run: func(ctx context.Context) error {
			answer, err := d.hooks().SwitchFolder(ctx, &hooksv1.SwitchFolderRequest{Profile: d.profile, Name: name, On: f.GetOff()})
			return d.changed(f.GetTitle(), answer, err)
		}},
		{Label: kit.T("Test"), Key: "t", Hidden: unread, Do: func() { testFolder(d, f) }},
	}
}

// testFolder runs a hook folder on a sample event and shows the result.
func testFolder(d desk, f *hooksv1.Folder) {
	title := kit.T("Test %s", f.GetTitle())
	test := func(ctx context.Context, event string) error {
		answer, err := d.hooks().TestFolder(ctx, &hooksv1.TestFolderRequest{
			Profile: d.profile, Name: f.GetName(), Event: event, RequestId: uuid.NewString(),
		})
		if err == nil {
			d.env.Show(title, testedView(answer))
		}
		return err
	}
	if len(f.GetEvents()) < 2 {
		d.env.Go(title, func(ctx context.Context) error { return test(ctx, "") })
		return
	}
	events := make([]kit.Choice, len(f.GetEvents()))
	for i, e := range f.GetEvents() {
		events[i] = kit.Choice{Value: e}
	}
	d.env.Choose(kit.Choosing{Title: kit.T("Which event should the test use?"), Options: events, Pick: test})
}

// folderPageProps are the props for folderPage.
type folderPageProps struct {
	desk
	path string
}

// folderPage is a hook folder's page. It follows the folder and updates when it changes.
var folderPage = component.New(func(c *state.Ctx, props folderPageProps) element.Node {
	return kit.Load(useHooks(c, props.desk), func(r *hooksv1.ListResponse) element.Node {
		i := slices.IndexFunc(r.GetFolders(), func(f *hooksv1.Folder) bool { return f.GetPath() == props.path })
		if i < 0 {
			return kit.Empty(kit.T("This hook folder does not exist."), kit.Action{Label: kit.T("Back"), Do: func() { props.env.Back() }})
		}
		f := r.GetFolders()[i]
		facts := []kit.Fact{
			{Label: kit.T("Problem"), Value: f.GetProblem(), Tone: style.Danger},
			{Label: kit.T("Folder"), Value: f.GetPath()},
			{Label: kit.T("Events"), Value: titles(r, f.GetEvents())},
			{Label: kit.T("Never happen"), Value: strings.Join(f.GetUnfired(), ", "), Tone: style.Warning,
				Hint: kit.T("Nothing in this version of icebath causes these events.")},
			{Label: kit.T("Time limit"), Value: seconds(f.GetTimeout())},
			{Label: kit.T("Allowed"), Value: when(f.GetApprovedAt())},
			{Label: kit.T("Notes"), Value: strings.Join(f.GetNotes(), "\n"), Tone: style.Warning},
		}
		if f.GetProblem() == "" && !f.GetPresent() {
			facts = append(facts, kit.Fact{Label: kit.T("Cannot start"), Tone: style.Danger,
				Value: kit.T("Its command is missing or cannot run. Install the program or correct the command in HOOK.yaml.")})
		}
		return kit.Body(kit.BodyProps{Group: kit.T("This hook folder"), Actions: folderActions(props.desk, f)}, scroll(
			component.Row(component.Props{Gap: 1}, kit.Strong(f.GetTitle()), kit.Badge(f.GetState(), approvalTone(f.GetApproval()))),
			kit.Quiet(f.GetDescription()),
			code("bash", f.GetCommand()),
			kit.Facts(append(facts, lastFacts(f.GetLast())...)...),
		))
	})
})
