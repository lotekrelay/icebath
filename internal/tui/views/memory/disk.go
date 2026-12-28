package memory

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	diskcleanupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1/diskcleanupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Disk cleanup tabs.
const (
	tabFiles   = "files"
	tabSummary = "summary"
)

// diskSettings is the settings section for the disk cleanup.
const diskSettings = "disk_cleanup"

// diskPlace is the part of the view that a /disk-cleanup argument opens.
type diskPlace struct {
	profile string // Profile to show. Empty means the window's profile.
	tab     string
	path    string // Tracked path to select
}

// parseDisk reads the /disk-cleanup argument. The command does its work before the view opens, so the view only selects the path it
// worked on.
func parseDisk(arg string) diskPlace {
	profile, arg := profileOf(arg)
	verb, rest := verbOf(arg)
	at := diskPlace{profile: profile, tab: tabFiles}
	switch verb {
	case "status":
		at.tab = tabSummary
	case "delete", "track", "forget":
		at.path, _ = wordOf(rest)
	}
	return at
}

// pathOf finds the tracked path that matches the user's text. The text can be the full path, a path with ~ for the home folder, or the
// end of a path.
func pathOf(items []*diskcleanupv1.Item, written string) string {
	if written == "" {
		return ""
	}
	for _, item := range items {
		if item.GetPath() == written || item.GetShown() == written {
			return item.GetPath()
		}
	}
	for _, item := range items {
		if strings.HasSuffix(item.GetPath(), "/"+strings.TrimPrefix(written, "./")) {
			return item.GetPath()
		}
	}
	return ""
}

// disk is a profile's disk cleanup.
type disk struct {
	env     *kit.Env
	profile string // Empty means the window's profile
}

// api returns the disk cleanup client.
func (d disk) api() diskcleanupv1connect.DiskCleanupServiceClient {
	return diskcleanupv1connect.NewDiskCleanupServiceClient(d.env.Conn())
}

// asked is a status that the user requested, together with the status that the server had sent before.
type asked struct {
	status, before *diskcleanupv1.StatusResponse
}

// diskView shows the agent's temporary files and when they are deleted.
var diskView = component.New(func(c *state.Ctx, at diskPlace) element.Node {
	env := kit.Use(c)
	d := disk{env: env, profile: at.profile}
	// The server sends the status again whenever a tracked file, a setting or a run changes it.
	status := kit.UseFollow(c, func(ctx context.Context, each func(*diskcleanupv1.StatusResponse)) *icebath.Follower {
		return env.Client.FollowDiskCleanup(ctx, &diskcleanupv1.StatusRequest{Profile: at.profile}, each, icebath.FollowOptions{}).Follower
	}, at.profile)
	fresh, setFresh := state.UseState(c, asked{})
	sent := status.Value
	if fresh.status != nil && fresh.before == sent {
		status.Value = fresh.status
	}
	now := status.Value

	about := kit.T("icebath deletes the agent's temporary files once they are old enough.")
	if at.profile != "" {
		about = kit.T("The agent's temporary files in the profile %s.", at.profile)
	}
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{
		{Label: kit.T("Clean up"), Key: "u", Primary: now.GetAutoCount() > 0, Disabled: now == nil || now.GetRunning() || len(now.GetItems()) == 0,
			Confirm: runQuestion(now), Tone: style.Danger, Run: d.run},
		{Label: kit.T("Track a path"), Key: "a", Do: d.track},
		{Label: kit.T("Refresh"), Key: "r", Run: func(ctx context.Context) error {
			answer, err := d.api().Status(ctx, &diskcleanupv1.StatusRequest{Profile: at.profile})
			if err == nil {
				setFresh(asked{status: answer, before: sent})
			}
			return err
		}},
		{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, atProfile(at.profile, diskSettings)) }},
	}},
		kit.Load(status, func(r *diskcleanupv1.StatusResponse) element.Node {
			return stack(
				standingLine(r),
				kit.Tabs(at.tab,
					kit.Tab{ID: tabFiles, Label: kit.T("Files"), Badge: badge(len(r.GetItems())), Content: filesTab(filesProps{disk: d, status: r, path: at.path})},
					kit.Tab{ID: tabSummary, Label: kit.T("Summary"), Content: summaryTab(r)},
				),
			)
		}),
	)
})

// standingLine shows the disk cleanup's status in the server's words.
func standingLine(r *diskcleanupv1.StatusResponse) element.Node {
	tone := style.Neutral
	switch {
	case r.GetRunning():
		tone = style.Primary
	case !r.GetEnabled(), r.GetAskCount() > 0:
		tone = style.Warning
	}
	return kit.Banner(tone, r.GetSaid())
}

// runQuestion returns the question to ask before a cleanup. The server sends the question when files are due.
func runQuestion(r *diskcleanupv1.StatusResponse) string {
	if r.GetQuestion() != "" {
		return r.GetQuestion() + " " + kit.T("The files are permanently deleted unless a checkpoint has them.")
	}
	return kit.T("No files are due for deletion. Run a cleanup anyway? It stops tracking files that are missing or never deleted.")
}

// run deletes the files that are due and shows any that it kept or could not delete.
func (d disk) run(ctx context.Context) error {
	answer, err := d.api().Run(ctx, &diskcleanupv1.RunRequest{Profile: d.profile, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	run := answer.GetRun()
	if len(run.GetErrors()) == 0 && len(run.GetKept()) == 0 {
		told(d.env, kit.T("Disk cleanup"), answer.GetSaid())
		return nil
	}
	d.env.Show(kit.T("Disk cleanup"), component.Col(component.Props{Gap: 1}, component.Text(answer.GetSaid()), runLists(run)))
	return nil
}

// runLists shows the paths that a run kept and the paths that it could not delete.
func runLists(run *diskcleanupv1.Run) element.Node {
	return component.Col(component.Props{Gap: 1},
		paths(kit.T("Could not be deleted"), run.GetErrors()),
		paths(kit.T("Kept but not tracked anymore"), run.GetKept()))
}

// categories lists the kinds of tracked files in the server's order.
var categories = []string{"temp", "test", "research", "download", "chrome-profile", "cron-output", "other"}

// categoryText returns a category's label.
func categoryText(category string) string {
	switch category {
	case "temp":
		return kit.T("Temporary")
	case "test":
		return kit.T("Test script")
	case "research":
		return kit.T("Research")
	case "download":
		return kit.T("Download")
	case "chrome-profile":
		return kit.T("Browser profile")
	case "cron-output":
		return kit.T("Job output")
	case "other":
		return kit.T("Other")
	}
	return kit.Humanize(category)
}

// track asks for a path to track.
func (d disk) track() {
	kinds := make([]kit.Choice, len(categories))
	for i, category := range categories {
		kinds[i] = kit.Choice{Value: category, Label: categoryText(category)}
	}
	// A relative path starts at the session's folder, or at this program's folder if the server runs on the same computer.
	folder := d.env.Session().Folder
	if folder == "" && icebath.SameComputer(d.env.Client.Reach().Server) {
		folder = d.env.Folder
	}
	d.env.Ask(kit.T("Track a path"), kit.FormProps{
		Message: &diskcleanupv1.TrackRequest{Profile: d.profile, Cwd: folder}, Only: []string{"path", "category", "cwd"}, Yes: kit.T("Track"),
		Labels:  map[string]string{"path": kit.T("File or folder"), "category": kit.T("Kind"), "cwd": kit.T("Relative to")},
		Choices: map[string][]kit.Choice{"category": kinds},
		Hints: map[string]string{
			"path":     kit.T("A path on the server's computer. It must be in the profile's folder or in a folder listed in the settings."),
			"category": kit.T("This decides how long the file is kept. If you leave it empty, icebath chooses a kind based on the path."),
			"cwd":      kit.T("The starting folder for a relative path."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.api().Track(ctx, m.(*diskcleanupv1.TrackRequest))
			if err != nil {
				return err
			}
			tone := style.Success
			if !answer.GetTracked() && !answer.GetAlready() {
				tone = style.Warning
			}
			d.env.Notify(tone, kit.T("Track a path"), answer.GetSaid())
			return nil
		},
	})
}

// filesProps are the props of filesTab.
type filesProps struct {
	disk
	status *diskcleanupv1.StatusResponse
	path   string // Path to select, exactly as typed
}

// filesTab shows the tracked paths in a table.
var filesTab = component.New(func(c *state.Ctx, props filesProps) element.Node {
	d := props.disk
	return fitting(func(wide bool) element.Node {
		return kit.Table(kit.TableProps[*diskcleanupv1.Item]{
			Label: kit.T("Tracked files"), Items: props.status.GetItems(), Key: (*diskcleanupv1.Item).GetPath,
			Selected: state.Default(pathOf(props.status.GetItems(), props.path)), Filter: len(props.status.GetItems()) > 8,
			Empty: kit.T("Nothing is tracked. While tracking is on, the agent's temporary files show here. Use \"Track a path\" to add a file yourself."),
			Columns: columns(wide, []kit.Column[*diskcleanupv1.Item]{
				{Title: kit.T("File or folder"), Width: style.Fr(2), Text: func(i *diskcleanupv1.Item) string { _, name := apart(i.GetShown()); return name }},
				{Title: kit.T("In"), Width: style.Fr(2), Quiet: true, Text: func(i *diskcleanupv1.Item) string { in, _ := apart(i.GetShown()); return in }},
				{Title: kit.T("Kind"), Width: 16, Text: func(i *diskcleanupv1.Item) string { return categoryText(i.GetCategory()) }},
				{Title: kit.T("Size"), Width: 10, Align: style.End, Text: func(i *diskcleanupv1.Item) string { return kit.Size(float64(i.GetSize())) }},
				{Title: kit.T("Age"), Width: 9, Align: style.End, Text: func(i *diskcleanupv1.Item) string {
					return kit.N(i.GetDays(), "%d day", "%d days", i.GetDays())
				}},
				{Title: kit.T("Next step"), Width: 21, Text: dueText, Tone: dueTone},
			}, kit.T("In"), kit.T("Age")),
			OnOpen: func(i *diskcleanupv1.Item) {
				d.env.Push(i.GetShown(), itemPage(itemProps{disk: d, item: i}))
			},
			Actions: func(i *diskcleanupv1.Item) []kit.Action { return d.actions(i, nil) },
		})
	})
})

// apart splits a path on the server's computer into its folder and its name. Windows paths have backslashes.
func apart(path string) (folder, name string) {
	at := strings.LastIndexAny(path, `/\`)
	return path[:max(at, 0)], path[at+1:]
}

// dueText describes what happens to a tracked path.
func dueText(i *diskcleanupv1.Item) string {
	switch i.GetDue() {
	case "auto":
		return kit.T("Deleted next time")
	case "ask":
		return kit.T("Needs your approval")
	case "keep":
		return kit.T("Kept until it is old")
	case "drop":
		return kit.T("Never deleted")
	case "gone":
		return kit.T("Missing")
	}
	return i.GetHeading()
}

// dueTone returns the color for what happens to a tracked path.
func dueTone(i *diskcleanupv1.Item) style.Tone {
	switch i.GetDue() {
	case "auto":
		return style.Danger
	case "ask":
		return style.Warning
	}
	return style.Neutral
}

// actions returns a tracked path's actions. They call done after the path stops being tracked.
func (d disk) actions(i *diskcleanupv1.Item, done func()) []kit.Action {
	ended := func(said string) {
		told(d.env, kit.T("Disk cleanup"), said)
		if done != nil {
			done()
		}
	}
	return []kit.Action{
		{Label: kit.T("Delete"), Key: "d", Tone: style.Danger, Hidden: !i.GetDeletable(), Confirm: i.GetQuestion(), Run: func(ctx context.Context) error {
			answer, err := d.api().Delete(ctx, &diskcleanupv1.DeleteRequest{Profile: d.profile, Path: i.GetPath(), RequestId: uuid.NewString()})
			if err == nil {
				ended(answer.GetSaid())
			}
			return err
		}},
		{Label: kit.T("Stop tracking"), Key: "f", Run: func(ctx context.Context) error {
			answer, err := d.api().Forget(ctx, &diskcleanupv1.ForgetRequest{Profile: d.profile, Path: i.GetPath(), RequestId: uuid.NewString()})
			if err == nil {
				ended(answer.GetSaid())
			}
			return err
		}},
		{Label: kit.T("Open session"), Key: "o", Hidden: i.GetSession() == "", Do: func() { d.env.OpenSession(i.GetSession(), d.profile) }},
	}
}

// itemProps are the props of itemPage.
type itemProps struct {
	disk
	item *diskcleanupv1.Item
}

// itemPage shows a tracked path's details.
var itemPage = component.New(func(c *state.Ctx, props itemProps) element.Node {
	i := props.item
	kind := kit.T("File")
	if i.GetDir() {
		kind = kit.T("Folder")
	}
	by := i.GetBy()
	if by == "manual" {
		by = kit.T("You")
	}
	why := i.GetNote()
	if why == "" {
		why = i.GetWhy()
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Tracked file"), Actions: props.actions(i, func() { props.env.Back() }), Scroll: true},
		kit.Facts(
			kit.Fact{Label: kind, Value: i.GetPath()},
			kit.Fact{Label: kit.T("Next step"), Value: dueText(i), Tone: dueTone(i)},
			kit.Fact{Label: kit.T("Why"), Value: why},
			kit.Fact{Label: kit.T("Kind"), Value: categoryText(i.GetCategory())},
			kit.Fact{Label: kit.T("Size and age"), Value: i.GetAbout()},
			kit.Fact{Label: kit.T("Tracked since"), Value: when(i.GetTracked())},
			kit.Fact{Label: kit.T("Made by"), Value: by},
			kit.Fact{Label: kit.T("Session"), Value: i.GetSession()},
		),
	)
})

// summaryTab shows the tracked size for each kind of file, the last run and the next run.
var summaryTab = component.New(func(c *state.Ctx, r *diskcleanupv1.StatusResponse) element.Node {
	next := ""
	switch {
	case r.GetDueNow():
		next = kit.T("Within a minute")
	case r.GetNext() != nil:
		next = kit.When(r.GetNext().AsTime())
	default:
		next = kit.T("Only when you ask, or after a reply")
	}
	var last element.Node
	if run := r.GetLast(); run != nil {
		last = kit.Section(kit.T("Last run"), kit.Facts(
			kit.Fact{Label: kit.T("When"), Value: when(run.GetAt())},
			kit.Fact{Label: kit.T("Started"), Value: triggerText(run.GetWhy())},
			kit.Fact{Label: kit.T("Result"), Value: run.GetSaid()},
		), runLists(run))
	}
	totals := slices.Clone(r.GetCategories())
	return scroll(
		kit.Facts(
			kit.Fact{Label: kit.T("Tracked"), Value: kit.T("%s in %s", kit.Size(float64(r.GetSize())),
				kit.N(len(r.GetItems()), "%d path", "%d paths", len(r.GetItems())))},
			kit.Fact{Label: kit.T("Next run deletes"), Value: kit.T("%s in %s", kit.Size(float64(r.GetAutoSize())),
				kit.N(r.GetAutoCount(), "%d path", "%d paths", r.GetAutoCount()))},
			kit.Fact{Label: kit.T("Needs your approval"), Value: kit.T("%s in %s", kit.Size(float64(r.GetAskSize())),
				kit.N(r.GetAskCount(), "%d path", "%d paths", r.GetAskCount()))},
			kit.Fact{Label: kit.T("Next run"), Value: next},
			kit.Fact{Label: kit.T("Deleted so far"), Value: kit.T("%s in %s", kit.Size(float64(r.GetFreed())),
				kit.N(r.GetDeleted(), "%d path", "%d paths", r.GetDeleted()))},
			kit.Fact{Label: kit.T("Tracking record"), Value: r.GetRecord()},
			kit.Fact{Label: kit.T("Log"), Value: r.GetLog()},
		),
		kit.Section(kit.T("By kind"), kit.Table(kit.TableProps[*diskcleanupv1.Total]{
			Label: kit.T("By kind"), Items: totals, Key: (*diskcleanupv1.Total).GetCategory, Rows: 7, Empty: kit.T("Nothing is tracked."),
			Columns: []kit.Column[*diskcleanupv1.Total]{
				{Title: kit.T("Kind"), Width: style.Fr(1), Text: func(t *diskcleanupv1.Total) string { return categoryText(t.GetCategory()) }},
				{Title: kit.T("Paths"), Width: 8, Align: style.End, Text: func(t *diskcleanupv1.Total) string { return kit.Number(t.GetCount()) }},
				{Title: kit.T("Size"), Width: 12, Align: style.End, Text: func(t *diskcleanupv1.Total) string { return kit.Size(float64(t.GetSize())) }},
			},
		})),
		last,
	)
})

// triggerText describes what started a run.
func triggerText(why string) string {
	switch why {
	case "session_end":
		return kit.T("After a reply")
	case "schedule":
		return kit.T("On schedule")
	case "person":
		return kit.T("When you asked")
	}
	return kit.Humanize(why)
}
