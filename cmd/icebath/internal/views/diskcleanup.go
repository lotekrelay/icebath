package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	diskcleanupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/diskcleanup/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/diskcleanup/v1/diskcleanupv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// diskCleanupView lists the temporary files the agent made that disk cleanup tracks, and runs the cleanup.
func diskCleanupView() View {
	return View{
		Target: "disk-cleanup", Title: "Disk cleanup", About: "Temporary files the agent made, and when they are deleted",
		Group: GroupWorkspace, Words: "temporary temp scratch files clean space storage downloads tracked",
		Render: func(open Open) m.Node { return diskCleanupPage(open) },
	}
}

// diskCleanupAsked is the argument the view opens with: the words after /disk-cleanup.
type diskCleanupAsked struct {
	// profile is the profile an "@profile" word chose, empty when the view acts on the window's profile
	profile string
	// verb is the first word, such as "status", "run", "delete" or "track"
	verb string
	// path and category are the words after the verb
	path, category string
}

// diskCleanupRead reads the argument the view was opened with: an optional "@profile", a verb, then a path and a category.
func diskCleanupRead(argument string) diskCleanupAsked {
	words := diskCleanupWords(argument)
	var asked diskCleanupAsked
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) > 0 {
		asked.verb, words = strings.ToLower(words[0]), words[1:]
	}
	if len(words) > 0 {
		asked.path, words = words[0], words[1:]
	}
	if len(words) > 0 {
		asked.category = strings.ToLower(words[0])
	}
	return asked
}

// diskCleanupWords splits text into words at white space, keeping a part in single or double quotes together as one word.
func diskCleanupWords(text string) []string {
	var words []string
	var word strings.Builder
	quote := rune(0)
	started := false
	for _, r := range text {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, started = r, true
		case unicode.IsSpace(r):
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(r)
			started = true
		}
	}
	if started {
		words = append(words, word.String())
	}
	return words
}

// diskCleanupTone returns a tracked path's tone by what the next run does with it.
func diskCleanupTone(due string) core.Tone {
	switch due {
	case "auto", "ask":
		return core.ToneWarn
	case "keep":
		return core.ToneGood
	}
	return core.ToneInfo
}

// diskCleanupFolder returns the base folder for relative paths: the shown session's folder if it is known, or the window's own folder.
func diskCleanupFolder(app *core.App, shown core.Shown) string {
	if shown.T != nil && shown.T.State().GetDirectory() != "" {
		return shown.T.State().GetDirectory()
	}
	return app.Folder
}

// diskCleanupPage draws the paths disk cleanup tracks, grouped by what the next run does with each, and a summary of its runs. It
// deletes, forgets and tracks paths, and runs a cleanup.
var diskCleanupPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	sessions := m.UseStore(c, app.Sessions)
	asked := diskCleanupRead(open.Argument)
	profile := asked.profile
	first := "tracked"
	if asked.verb == "status" {
		first = "summary"
	}
	tab, setTab := m.UseState(c, first)
	problem, setProblem := m.UseState(c, "")
	status, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*diskcleanupv1.StatusResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		opts := icebath.FollowOptions{Events: func(event icebath.FollowEvent) {
			switch event.Kind {
			case icebath.FollowOpened, icebath.FollowResumed:
				setProblem("")
			case icebath.FollowBroke, icebath.FollowEnded:
				if event.Err != nil && ctx.Err() == nil {
					setProblem(app.Say(event.Err))
				}
			}
		}}
		return client.FollowDiskCleanup(ctx, &diskcleanupv1.StatusRequest{Profile: profile}, each, opts).Stop
	}, profile)
	items := status.GetItems()

	service := func(conn core.Conn) diskcleanupv1connect.DiskCleanupServiceClient {
		return diskcleanupv1connect.NewDiskCleanupServiceClient(conn)
	}
	cwd := diskCleanupFolder(app, app.Shown.Get())
	cleanUp := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: cmp.Or(status.GetQuestion(), w.T("Clean up now?")), Danger: true, Action: w.T("Clean up"),
				Close: close, About: w.T("Every path due for cleanup is deleted from disk now. Paths that wait for you stay."),
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*diskcleanupv1.RunResponse, error) {
						return service(conn).Run(ctx, &diskcleanupv1.RunRequest{Profile: profile, RequestId: uuid.NewString()})
					})
					if err == nil {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Disk cleanup"), Text: cmp.Or(answer.GetSaid(), answer.GetRun().GetSaid()),
							Key: "disk-cleanup"})
					}
					return err
				}})
		})
	}
	remove := func(item *diskcleanupv1.Item) {
		path := item.GetPath()
		title := w.T("Delete this file?")
		about := w.T("This deletes the file from disk, which frees %s, and disk cleanup stops tracking it.", w.Size(float64(item.GetSize())))
		if item.GetDir() {
			title = w.T("Delete this folder?")
			about = w.T("This deletes the folder and everything in it from disk, which frees %s, and disk cleanup stops tracking it.",
				w.Size(float64(item.GetSize())))
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, Detail: kit.OneLine(cmp.Or(item.GetShown(), path)), Danger: true, Action: w.T("Delete"),
				Close: close, About: about,
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*diskcleanupv1.RunResponse, error) {
						return service(conn).Delete(ctx, &diskcleanupv1.DeleteRequest{Profile: profile, Path: path, Cwd: cwd,
							RequestId: uuid.NewString()})
					})
					if err == nil {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Disk cleanup"), Text: answer.GetSaid(), Key: "disk-cleanup"})
					}
					return err
				}})
		})
	}
	forget := func(path string) {
		run.Do(w.T("Disk cleanup"), func(ctx context.Context, conn core.Conn) error {
			answer, err := service(conn).Forget(ctx, &diskcleanupv1.ForgetRequest{Profile: profile, Path: path, Cwd: cwd,
				RequestId: uuid.NewString()})
			if err == nil {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Disk cleanup"), Text: answer.GetSaid(), Key: "disk-cleanup"})
			}
			return err
		})
	}
	track := func(path, category string) {
		nav.Ask(func(close func()) m.Node {
			return diskCleanupTrack(diskCleanupTrackProps{profile: profile, path: path, category: category, cwd: cwd, close: close})
		})
	}
	find := func(path string) *diskcleanupv1.Item {
		path = strings.TrimSpace(path)
		if path == "" {
			return nil
		}
		for _, item := range items {
			if item.GetPath() == path || item.GetShown() == path || strings.HasSuffix(item.GetPath(), "/"+strings.TrimPrefix(path, "./")) {
				return item
			}
		}
		return nil
	}
	wanted := find(asked.path)

	// untracked tells the user that the argument's path is not one disk cleanup tracks.
	untracked := func() {
		text := w.T("Disk cleanup does not track %s.", asked.path)
		if strings.TrimSpace(asked.path) == "" {
			text = w.T("Put the path after the verb, such as /disk-cleanup %s ~/scratch/out.json.", asked.verb)
		}
		app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Disk cleanup"), Text: text, Key: "disk-cleanup"})
	}
	// The argument's verb runs once, as soon as the first status arrives.
	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !ready {
			return nil
		}
		acted.Current = true
		switch asked.verb {
		case "run", "quick", "deep":
			if status.GetQuestion() == "" {
				app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Disk cleanup"), Text: w.T("Nothing is due for cleanup."), Key: "disk-cleanup"})
				break
			}
			cleanUp()
		case "delete":
			switch {
			case wanted == nil:
				untracked()
			case !wanted.GetDeletable():
				app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Disk cleanup"), Key: "disk-cleanup",
					Text: cmp.Or(wanted.GetNote(), w.T("Disk cleanup never deletes this path."))})
			default:
				remove(wanted)
			}
		case "forget":
			if wanted == nil {
				untracked()
				break
			}
			forget(wanted.GetPath())
		case "track":
			track(asked.path, asked.category)
		}
		return nil
	}, ready)

	running := status.GetRunning()
	actions := []kit.Action{
		{Key: "x", Title: w.T("clean up"), Main: true, Run: cleanUp, Off: cmp.Or(off(running, w.T("A cleanup run is in progress.")),
			off(status.GetQuestion() == "", w.T("Nothing is due for cleanup.")))},
		{Key: "n", Title: w.T("track"), Run: func() { track("", "") }},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("disk_cleanup") }},
	}
	tabs := []kit.Tab{{ID: "tracked", Title: w.T("Tracked"), Count: len(items)}, {ID: "summary", Title: w.T("Summary")}}
	var notes []string
	if profile != "" {
		notes = append(notes, w.T("Profile %s", profile))
	}
	if ready && !status.GetEnabled() {
		notes = append(notes, w.T("Tracking is off"))
	}
	if ready && len(items) > 0 {
		notes = append(notes, w.N(len(items), "%d path, %s", "%d paths, %s", len(items), w.Size(float64(status.GetSize()))))
	}
	note := strings.Join(notes, "  ")
	page := kit.PageProps{Title: w.T("Disk cleanup"), Note: note, Close: open.Close, Busy: run.Busy || running,
		Tabs: tabs, Tab: tab, OnTab: setTab, Actions: actions}

	if tab == "summary" {
		body := m.Node(kit.Empty(kit.EmptyProps{Loading: !ready && problem == "", Problem: problem}))
		if ready {
			body = diskCleanupSummary(th, w, status, actions)
		}
		return m.Box(m.Props{Key: "summary", Style: kit.Fill()}, kit.Page(page, body))
	}

	empty := kit.EmptyProps{Loading: !ready && problem == "", Problem: problem, Title: w.T("Nothing is tracked"),
		About:  w.T("Disk cleanup tracks the temporary files the agent makes, and deletes them once they are due."),
		Action: &kit.Action{Title: w.T("Track a path"), Run: func() { track("", "") }}}
	if ready && !status.GetEnabled() {
		empty.About = w.T("Tracking is off for this profile, so the agent's temporary files are not tracked.")
		empty.Action = &kit.Action{Title: w.T("Turn tracking on"), Run: func() { nav.Setting("disk_cleanup.enabled") }}
	}
	choose := ""
	if wanted != nil {
		choose = wanted.GetPath()
	}
	return m.Box(m.Props{Key: "tracked:" + strconv.FormatBool(ready), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*diskcleanupv1.Item]{
		Page:   page,
		ID:     "disk-cleanup",
		Items:  items,
		Choose: choose,
		Empty:  empty,
		Row: func(item *diskcleanupv1.Item) kit.Row {
			due := item.GetDue()
			// The file name leads, since the list cuts a long path at its edge, and the detail beside the list shows the full path.
			return kit.Row{Key: item.GetPath(), Title: kit.OneLine(workspaceBase(cmp.Or(item.GetShown(), item.GetPath()))),
				Note: kit.OneLine(item.GetAbout()), Badge: item.GetCategory(), Tone: diskCleanupTone(due), Group: item.GetHeading(), Dim: due == "drop" || due == "gone",
				Find: item.GetBy() + " " + item.GetPath() + " " + item.GetShown()}
		},
		Detail: func(item *diskcleanupv1.Item) m.Node {
			kind := w.T("File")
			if item.GetDir() {
				kind = w.T("Folder")
			}
			by := item.GetBy()
			if by == "manual" {
				by = w.T("You, by hand")
			}
			tracked := ""
			if at := item.GetTracked(); at != nil {
				tracked = w.When(kit.At(at)) + "  " + kit.Since(w, kit.At(at))
			}
			session := ""
			if id := item.GetSession(); id != "" {
				session = id
				for _, row := range sessions.Rows {
					if row.GetId() == id {
						session = kit.OneLine(cmp.Or(row.GetTitle(), row.GetPreview(), id))
					}
				}
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(workspaceBase(cmp.Or(item.GetShown(), item.GetPath()))), item.GetNote()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Path"), Value: item.GetPath(), Code: true},
					{Name: w.T("Kind"), Value: kind},
					{Name: w.T("Category"), Value: item.GetCategory()},
					{Name: w.T("Size"), Value: w.Size(float64(item.GetSize()))},
					{Name: w.T("Tracked"), Value: tracked},
					{Name: w.T("Made by"), Value: by},
					{Name: w.T("Session"), Value: session},
					{Name: w.T("Next run"), Value: item.GetHeading(), Tone: diskCleanupTone(item.GetDue())},
					{Name: w.T("Never deleted"), Value: item.GetWhy(), Tone: core.ToneWarn},
				}),
			)
		},
		Actions: func(item *diskcleanupv1.Item) []kit.Action {
			path := item.GetPath()
			return []kit.Action{
				{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { remove(item) },
					Off: off(!item.GetDeletable(), cmp.Or(item.GetNote(), w.T("Disk cleanup never deletes this path.")))},
				{Key: "f", Title: w.T("forget"), Run: func() { forget(path) }},
				{Key: "o", Title: w.T("open session"), Run: func() { nav.Session(item.GetSession()) },
					Off: off(item.GetSession() == "", w.T("This path was tracked by hand, so no session made it."))},
				{Key: "c", Title: w.T("copy path"), Run: func() {
					clip.Copy(path)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: path, Key: "copy"})
				}},
			}
		},
	}))
})

// diskCleanupSummary draws disk cleanup in a profile: whether it tracks, what the next run deletes, what waits for the user, the totals
// by category and the last run.
func diskCleanupSummary(th m.Theme, w *lang.Language, status *diskcleanupv1.StatusResponse, actions []kit.Action) m.Node {
	tracking, tone := w.T("On"), core.ToneGood
	if !status.GetEnabled() {
		tracking, tone = w.T("Off"), core.ToneWarn
	}
	next := ""
	switch {
	case status.GetDueNow():
		next = w.T("Due now")
	case status.GetNext() != nil:
		next = w.When(kit.At(status.GetNext()))
	}
	deletes, waits := "", ""
	if n := status.GetAutoCount(); n > 0 {
		deletes = w.N(n, "%d path, %s", "%d paths, %s", n, w.Size(float64(status.GetAutoSize())))
	}
	if n := status.GetAskCount(); n > 0 {
		waits = w.N(n, "%d path, %s", "%d paths, %s", n, w.Size(float64(status.GetAskSize())))
	}
	freed := ""
	if n := status.GetDeleted(); n > 0 {
		freed = w.N(n, "%s in %d deletion", "%s in %d deletions", w.Size(float64(status.GetFreed())), n)
	}
	running := ""
	if status.GetRunning() {
		running = w.T("A cleanup run is in progress.")
	}
	items := len(status.GetItems())
	var said m.Node
	if text := strings.TrimSpace(status.GetSaid()); text != "" {
		said = m.Text(kit.Clean(text), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord))
	}
	overall := []kit.Fact{
		{Name: w.T("Tracking"), Value: tracking, Tone: tone},
		{Name: w.T("Tracked"), Value: w.N(items, "%d path, %s", "%d paths, %s", items, w.Size(float64(status.GetSize())))},
		{Name: w.T("Next run deletes"), Value: deletes, Tone: core.ToneWarn},
		{Name: w.T("Waits for you"), Value: waits, Tone: core.ToneWarn},
		{Name: w.T("Next scheduled run"), Value: next},
		{Name: w.T("Running"), Value: running},
		{Name: w.T("Freed so far"), Value: freed, Tone: core.ToneGood},
		{Name: w.T("Record file"), Value: status.GetRecord(), Code: true},
		{Name: w.T("Log file"), Value: status.GetLog(), Code: true},
	}
	categories := make([]kit.Fact, 0, len(status.GetCategories()))
	for _, total := range status.GetCategories() {
		categories = append(categories, kit.Fact{Name: total.GetCategory(),
			Value: w.N(total.GetCount(), "%d path, %s", "%d paths, %s", total.GetCount(), w.Size(float64(total.GetSize())))})
	}
	var ran []kit.Fact
	last := status.GetLast()
	if last != nil {
		when := ""
		if at := last.GetAt(); at != nil {
			when = w.When(kit.At(at)) + "  " + kit.Since(w, kit.At(at))
		}
		trigger := last.GetWhy()
		switch trigger {
		case "session_end":
			trigger = w.T("After a reply")
		case "schedule":
			trigger = w.T("On schedule")
		case "person":
			trigger = w.T("On request")
		}
		ran = []kit.Fact{
			{Name: w.T("When"), Value: when},
			{Name: w.T("Started"), Value: trigger},
			{Name: w.T("Deleted"), Value: w.N(last.GetDeleted(), "%d path", "%d paths", last.GetDeleted())},
			{Name: w.T("Emptied folders"), Value: w.N(last.GetFolders(), "%d folder", "%d folders", last.GetFolders())},
			{Name: w.T("Freed"), Value: w.Size(float64(last.GetFreed()))},
		}
	}
	// The three sheets share one name column, so their values line up.
	width := kit.FactsWidth(overall, categories, ran)
	parts := []m.Node{said, kit.FactsWide(overall, width)}
	if len(categories) > 0 {
		parts = append(parts, kit.Part(th, w.T("By category"), kit.FactsWide(categories, width)))
	}
	if last != nil {
		parts = append(parts, kit.Part(th, w.T("Last run"),
			kit.FactsWide(ran, width),
			kit.Quiet(th, last.GetSaid()),
			kit.Items(th, core.ToneInfo, last.GetKept()...),
			kit.Items(th, core.ToneError, last.GetErrors()...),
		))
	}
	parts = append(parts, kit.Buttons("disk-cleanup-summary", actions...))
	return kit.Scroll("disk-cleanup-summary-scroll", parts...)
}

// diskCleanupTrackProps configure the form that tracks a path by hand.
type diskCleanupTrackProps struct {
	// profile is the profile acted on, empty when the form acts on the window's profile
	profile string
	// path and category are the form's starting values
	path, category string
	// cwd is the base folder for a relative path
	cwd string
	// close closes the form
	close func()
}

// diskCleanupTrack asks for a path and its category and tracks the path. The server's own completion of /disk-cleanup track supplies
// the categories, each with a short description.
var diskCleanupTrack = m.Component(func(c *m.Ctx, p diskCleanupTrackProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	offered := kit.UseLoad(c, func(ctx context.Context, _ core.Conn) ([]kit.Option, error) {
		line := "/disk-cleanup track x "
		if p.profile != "" {
			line = "/disk-cleanup @" + p.profile + " track x "
		}
		answer, err := app.Complete(ctx, line)
		if err != nil {
			return nil, err
		}
		var options []kit.Option
		for _, offer := range answer.GetOffers() {
			value := strings.TrimSpace(offer.GetText())
			if value == "" || strings.ContainsAny(value, " /~") {
				continue
			}
			options = append(options, kit.Option{Value: value, Title: cmp.Or(offer.GetShown(), value), About: offer.GetAbout()})
		}
		return options, nil
	}, nil)
	options := append([]kit.Option{{Value: "", Title: w.T("From the path"),
		About: w.T("The server picks the category by the path's place and name.")}}, offered.Value...)
	return kit.Form(kit.FormProps{
		Title: w.T("Track a path"), Action: w.As("verb", "Track"), Close: p.close,
		About: w.T("Disk cleanup deletes a tracked path once its category's age limit passes."),
		Fields: []kit.Field{
			{Key: "path", Label: w.T("Path"), Hint: w.T("A file or folder on the host"), Value: p.path, Needed: true,
				Help: w.T("Disk cleanup tracks paths in the profile folder, icebath- entries in the temporary folder, and the additional " +
					"folders in its settings. A relative path starts in the session's folder.")},
			{Key: "category", Label: w.T("Category"), Kind: kit.FieldChoice, Value: p.category, Options: options},
		},
		Submit: func(ctx context.Context, values map[string]string) error {
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*diskcleanupv1.TrackResponse, error) {
				return diskcleanupv1connect.NewDiskCleanupServiceClient(conn).Track(ctx, &diskcleanupv1.TrackRequest{Profile: p.profile,
					Path: strings.TrimSpace(values["path"]), Category: values["category"], Cwd: p.cwd, RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			if !answer.GetTracked() && !answer.GetAlready() {
				return errors.New(cmp.Or(answer.GetSaid(), answer.GetWhy()))
			}
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Disk cleanup"), Text: answer.GetSaid(), Key: "disk-cleanup"})
			return nil
		},
	})
})
