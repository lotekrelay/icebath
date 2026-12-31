package storage

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	diskcleanupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1/diskcleanupv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// followFiles follows what disk cleanup tracks in the window's profile.
func followFiles(ctx context.Context, w *icebath.Client, emit func(*diskcleanupv1.StatusResponse), opts icebath.FollowOptions) error {
	return w.FollowDiskCleanup(ctx, nil, emit, opts).Wait()
}

// filed is a question about files, which the person answers before anything goes. A file has a path. A cleanup has the list of what is due.
type filed struct{ path, question, due string }

// switchKey is the setting that turns tracking and cleanup on.
const switchKey = "disk_cleanup.enabled"

// file is a row of the tab: a file that cleanup tracks, or cleanup as a whole when it holds none.
type file struct{ *diskcleanupv1.Item }

// filesPart lists the files the agent made, says which of them are due, and deletes them once the person agreed to the server's question.
var filesPart = component.View(func(c *state.Ctx) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	adding, add := state.UseState(c, false)
	followed := link.Live(c, followFiles)
	// A question can wait while what is due changes, so a cleanup compares what the person agreed to with the newest status.
	newest := state.UseMemo(c, func() *state.Store[*diskcleanupv1.StatusResponse] {
		return state.NewStore[*diskcleanupv1.StatusResponse](nil)
	}, state.OnMount)
	now, _ := followed.Value()
	state.UseLayoutEffect(c, func() state.Cleanup { newest.Set(now); return nil }, state.On(now))

	sweep := link.Do(c, link.Act[filed]{Name: "Clean up", Inline: true,
		Ask: func(p filed) *link.Question {
			return &link.Question{Title: p.question, Text: p.due, Yes: "Delete", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, p filed) (link.Outcome, error) {
			if s := newest.Get(); due(s) != p.due || clean(s.GetQuestion()) != p.question {
				return link.Judge(false, "Nothing was deleted, because other files are due now than when you were asked.", "Look at the list and clean up again."), nil
			}
			done, err := diskcleanupv1connect.NewDiskCleanupServiceClient(conn).Run(ctx, &diskcleanupv1.RunRequest{RequestId: rand.Text()})
			return ended(done), err
		}})
	remove := link.Do(c, link.Act[filed]{Name: "Delete the file", Inline: true,
		Ask: func(p filed) *link.Question {
			_, name := split(p.path)
			return &link.Question{Title: "Delete " + archive.Clean(name) + "?", Text: p.question + "\nIt goes from the server's computer.", Yes: "Delete", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, p filed) (link.Outcome, error) {
			done, err := diskcleanupv1connect.NewDiskCleanupServiceClient(conn).Delete(ctx, &diskcleanupv1.DeleteRequest{Path: p.path, RequestId: rand.Text()})
			return ended(done), err
		}})
	forget := link.Do(c, link.Act[string]{Name: "Stop tracking", Inline: true, Call: func(ctx context.Context, conn link.Conn, path string) (link.Outcome, error) {
		done, err := diskcleanupv1connect.NewDiskCleanupServiceClient(conn).Forget(ctx, &diskcleanupv1.ForgetRequest{Path: path, RequestId: rand.Text()})
		out := link.Did(clean(done.GetSaid()))
		if done.GetRemoved() == 0 {
			out.Tone = link.Warned
		}
		return out, err
	}})
	turn := link.Do(c, link.Act[bool]{Name: "Turn cleanup on or off", Inline: true, Call: func(ctx context.Context, conn link.Conn, on bool) (link.Outcome, error) {
		saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: switchKey, Value: map[bool]string{true: "true", false: "false"}[on], Consented: link.Consented(ctx)})
		return link.Did(saved.GetNote()), err
	}})
	// What the actions said stands in one place, so the list keeps its own as something is said.
	var told []element.Node
	for _, said := range []element.Node{ui.Outcome(sweep), ui.Outcome(remove), ui.Outcome(forget), ui.Outcome(turn)} {
		if said != nil {
			told = append(told, said)
		}
	}
	var said element.Node
	if len(told) > 0 {
		said = component.Col(component.Props{FlexShrink: style.Off}, told...)
	}

	shown := ui.Show(followed, func(s *diskcleanupv1.StatusResponse) element.Node {
		items := []file{{}}
		for _, item := range s.GetItems() {
			items = append(items, file{item})
		}
		whole := []ui.Command{ui.Do("Turn on", "o", turn, true)}
		if s.GetEnabled() {
			whole[0] = ui.Do("Turn off", "o", turn, false)
		}
		if s.GetQuestion() != "" {
			sweeping := ui.Do("Clean up "+counted(words, s.GetAutoCount(), "one file", "%d files"), "u", sweep, filed{question: clean(s.GetQuestion()), due: due(s)})
			sweeping.Disabled = sweeping.Disabled || s.GetRunning()
			whole = append([]ui.Command{sweeping}, whole...)
		}
		page := []ui.Command{ui.Can("Track a file", "a", func() { add(true) })}
		if _, ok := nav.Registry().Area("disk_cleanup"); ok {
			page = append(page, ui.Can("Settings", "i", func() { nav.Setting("disk_cleanup") }))
		}
		list := ui.Browse(ui.Browser[file]{Label: "Temporary files", Items: items, Page: page,
			Key: func(f file) string { return cmp.Or(f.GetPath(), "cleanup") },
			Row: func(f file) ui.Row {
				if f.Item != nil {
					folder, name := split(archive.Clean(f.GetShown()))
					return ui.Row{State: map[string]ui.State{"ask": ui.Attention, "gone": ui.Off}[f.GetDue()], Name: name, About: folder, Status: words.Size(float64(f.GetSize()))}
				}
				switch {
				case s.GetRunning():
					return ui.Row{State: ui.Working, Name: "Cleanup", Status: "cleaning up"}
				case s.GetEnabled():
					return ui.Row{State: ui.Good, Name: "Cleanup", Status: "on"}
				}
				return ui.Row{State: ui.Off, Name: "Cleanup", Status: "off"}
			},
			Text:  func(f file) string { return f.GetCategory() + " " + f.GetBy() },
			Group: func(f file) string { return f.GetHeading() },
			Commands: func(f file) []ui.Command {
				if f.Item == nil {
					return whole
				}
				stop := ui.Do("Stop tracking it", "f", forget, f.GetPath())
				if !f.GetDeletable() {
					return []ui.Command{stop}
				}
				return []ui.Command{ui.Do("Delete it", "d", remove, filed{path: f.GetPath(), question: clean(f.GetQuestion())}), stop}
			},
			Detail: func(f file) element.Node {
				if f.Item == nil {
					return cleanupDetail(words, s)
				}
				return fileDetail(words, f.Item)
			}})
		return ui.Page([]element.Node{measure(words, s), ui.Buttons(false, page...)}, said, list)
	})
	return component.Col(component.Props{Style: ui.Fill}, shown, dialog("Track a file", 76, adding, func() { add(false) }, trackForm(func() { add(false) })))
})

// split takes the path of a file on the server's computer, whatever system that runs, into its folder and its name.
func split(path string) (folder, name string) {
	const separators = "/\\"
	at := strings.LastIndexAny(strings.TrimRight(path, separators), separators)
	return path[:max(at, 0)], path[at+1:]
}

// measure is the tab's one line. What is due and what is only tracked are never one number.
func measure(words *lang.Language, s *diskcleanupv1.StatusResponse) element.Node {
	dueNow := ui.Status(ui.Good, "Nothing is due")
	if s.GetAutoCount() > 0 {
		dueNow = ui.Status(ui.Attention, words.Size(float64(s.GetAutoSize()))+" due in "+counted(words, s.GetAutoCount(), "one file", "%d files"))
	}
	var asks element.Node
	if s.GetAskCount() > 0 {
		asks = ui.Status(ui.Attention, counted(words, s.GetAskCount(), "One waits for your word", "%d wait for your word")+", "+words.Size(float64(s.GetAskSize())))
	}
	return component.Row(component.Props{ColumnGap: 3, MinWidth: style.Zero, FlexWrap: style.On}, dueNow, asks,
		ui.Quiet(words.Size(float64(s.GetSize()))+" tracked in "+counted(words, len(s.GetItems()), "one file", "%d files")))
}

// due names what a cleanup deletes, for the question before it.
func due(s *diskcleanupv1.StatusResponse) string {
	const most = 8
	var lines []string
	for _, item := range s.GetItems() {
		if item.GetDue() == "auto" {
			lines = append(lines, archive.Clean(item.GetShown())+", "+item.GetAbout())
		}
	}
	if more := len(lines) - most; more > 0 {
		lines = append(lines[:most], "And "+strconv.Itoa(more)+" more in the list.")
	}
	return strings.Join(lines, "\n")
}

// ended says how a run went, with what it kept and what it could not delete.
func ended(done *diskcleanupv1.RunResponse) link.Outcome {
	run := done.GetRun()
	out := link.Outcome{Said: clean(cmp.Or(done.GetSaid(), run.GetSaid())), Detail: clean(strings.Join(slices.Concat(run.GetErrors(), run.GetKept()), "\n"))}
	switch {
	case len(run.GetErrors()) > 0 && run.GetDeleted() == 0:
		out.Tone = link.Broke
	case len(run.GetErrors()) > 0:
		out.Tone = link.Warned
	}
	return out
}

// cleanupDetail says how cleanup stands as a whole.
func cleanupDetail(words *lang.Language, s *diskcleanupv1.StatusResponse) element.Node {
	next := "Only after replies, and when you ask"
	switch {
	case !s.GetEnabled():
		next = "Not while it is off"
	case s.GetDueNow():
		next = "Within a minute"
	case s.GetNext() != nil:
		next = words.When(s.GetNext().AsTime().Local())
	}
	facts := []ui.Fact{{Label: "Next run", Value: next}, {Label: "Deleted so far", Value: counted(words, s.GetDeleted(), "One file", "%d files") + ", " + words.Size(float64(s.GetFreed()))}}
	if last := s.GetLast(); last != nil {
		why := map[string]string{"session_end": "after a reply", "schedule": "on schedule", "person": "because you asked"}[last.GetWhy()]
		f := ui.Fact{Label: "Last run", Value: strings.TrimSpace(words.Ago(time.Since(last.GetAt().AsTime())) + " " + why), Notes: []string{clean(last.GetSaid())}}
		if len(last.GetErrors()) > 0 {
			f.State = ui.Attention
		}
		for _, line := range slices.Concat(last.GetErrors(), last.GetKept()) {
			f.Notes = append(f.Notes, archive.Clean(line))
		}
		facts = append(facts, f)
	}
	facts = append(facts, ui.Fact{Label: "List of what is tracked", Value: archive.Clean(s.GetRecord())}, ui.Fact{Label: "Log", Value: archive.Clean(s.GetLog())})
	kinds := make([]part, len(s.GetCategories()))
	for i, k := range s.GetCategories() {
		kinds[i] = part{name: k.GetCategory(), size: float64(k.GetSize()), shown: words.Size(float64(k.GetSize())), about: counted(words, k.GetCount(), "1 file", "%d files")}
	}
	var tracked element.Node
	if len(kinds) > 0 {
		tracked = group("What is tracked", shares(kinds...))
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, component.Text(clean(s.GetSaid()), ui.Prose), tracked, ui.Sheet(facts...))
}

func fileDetail(words *lang.Language, i *diskcleanupv1.Item) element.Node {
	kind, by := i.GetCategory(), i.GetBy()
	if i.GetDir() {
		kind += ", a folder"
	}
	if by == "manual" {
		by = "You"
	}
	facts := []ui.Fact{{Label: "Path", Value: archive.Clean(i.GetPath())}, {Label: "Kind", Value: kind}, {Label: "Size and age", Value: i.GetAbout()}, {Label: "Tracked by", Value: archive.Clean(by)},
		{Label: "Since", Value: words.When(i.GetTracked().AsTime().Local())}}
	if i.GetSession() != "" {
		facts = append(facts, ui.Fact{Label: "Made in", Value: i.GetSession()})
	}
	var note element.Node
	if text := cmp.Or(i.GetNote(), i.GetWhy()); text != "" {
		note = component.Text(clean(text), ui.Prose)
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, note, ui.Sheet(facts...))
}

// tracking is a file to track by hand.
type tracking struct{ path, category string }

// categories are the kinds of files cleanup knows, as Item.category lists them. The server offers no list of them.
var categories = []string{"temp", "test", "research", "download", "chrome-profile", "cron-output", "other"}

// trackForm has cleanup track a file. It stays open with the server's reason when cleanup does not take it.
var trackForm = component.New(func(c *state.Ctx, done func()) element.Node {
	l := state.Use(c, link.Current)
	track := link.Do(c, link.Act[tracking]{Name: "Track a file", Done: func(_ tracking, out link.Outcome) {
		l.Tell(link.Notice{ID: "track", Tone: out.Tone, Title: "Track a file", Body: out.Text()})
		done()
	}, Call: func(ctx context.Context, conn link.Conn, p tracking) (link.Outcome, error) {
		got, err := diskcleanupv1connect.NewDiskCleanupServiceClient(conn).Track(ctx, &diskcleanupv1.TrackRequest{Path: strings.TrimSpace(p.path), Category: p.category, RequestId: rand.Text()})
		if err != nil {
			return link.Outcome{}, err
		}
		return link.Judge(got.GetTracked() || got.GetAlready(), clean(got.GetSaid()), ""), nil
	}})
	options := []component.Choice[string]{{Label: "Tell by the path"}}
	for _, kind := range categories {
		options = append(options, component.Choice[string]{Label: kind, Value: kind})
	}
	return component.Form(component.FormProps[tracking]{Action: track.Submit, Render: func(t state.Binding[tracking]) element.Node {
		return component.Col(component.Props{Gap: 1},
			component.Input(component.InputProps{Label: "File or folder on the server's computer", Required: true, AutoFocus: true, Hint: "An absolute path, or one that starts with ~.",
				Value: t.Field(func(t *tracking) *string { return &t.path })}),
			ui.Select(component.SelectProps[string]{Label: "Kind", Options: options, Value: t.Field(func(t *tracking) *string { return &t.category }), Hint: "The kind decides when the file is due."}),
			component.Row(component.Props{}, component.Button(component.ButtonProps{Label: "Track it", Submit: true})))
	}})
})
