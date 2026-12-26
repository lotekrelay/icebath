package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	cronv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	runnerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
)

// cronDrillProps are the data for a part of one job that opens instead of the tabs.
type cronDrillProps struct {
	// ID is the job's ID, and Job is the job from the last jobs answer, nil once it is removed
	ID  string
	Job *cronv1.Job
	// Listed is the last answer the jobs stream sent
	Listed *cronv1.ListResponse
	// Close goes back to the tabs
	Close func()
}

// cronOutputs draws one job's saved outputs, newest first, with the chosen output beside the list to read in full.
var cronOutputs = m.Component(func(c *m.Ctx, p cronDrillProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	chosen, setChosen := m.UseState(c, "")
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*cronv1.OutputsResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Outputs(ctx, &cronv1.JobRequest{Id: p.ID})
	}, []string{"cron"}, p.ID, p.Job.GetLastRun().GetSeconds(), p.Job.GetRunning())
	outputs := listed.Value.GetOutputs()
	path := chosen
	if !slices.ContainsFunc(outputs, func(output *cronv1.Output) bool { return output.GetPath() == path }) {
		path = ""
		if len(outputs) > 0 {
			path = outputs[0].GetPath()
		}
	}
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (cronFor[string], error) {
		if path == "" {
			return cronFor[string]{}, nil
		}
		answer, err := cronv1connect.NewCronServiceClient(conn).Output(ctx, &cronv1.OutputRequest{Id: p.ID, Path: path})
		return cronFor[string]{key: path, value: answer.GetText()}, err
	}, nil, p.ID, path)

	page := kit.PageProps{Title: w.T("Outputs"), Note: cmp.Or(p.Job.GetTitle(), p.ID), Close: p.Close, Busy: listed.Loading && listed.Ready}
	return kit.Browse(kit.BrowseProps[*cronv1.Output]{
		Page: page, ID: "cron-outputs", Items: outputs, Choose: path,
		Chosen: func(output *cronv1.Output) { setChosen(output.GetPath()) },
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No outputs yet"),
			About: w.T("Each run saves what the job asked and what came back. The saved runs show here.")},
		Row: func(output *cronv1.Output) kit.Row {
			at := kit.At(output.GetAt())
			return kit.Row{Key: output.GetPath(), Title: w.Clock(at), Note: w.Size(float64(output.GetSize())), Badge: cronFrom(w, output.GetAt()),
				Plain: true, Group: kit.Day(w, at), Find: output.GetPath()}
		},
		Detail: func(output *cronv1.Output) m.Node {
			var body m.Node
			switch {
			case read.Value.key == output.GetPath():
				body = cronNode(kit.Prose(read.Value.value), kit.Quiet(th, w.T("The run saved nothing to read.")))
			case read.Problem != "":
				body = m.Text(read.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
			default:
				body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cronAt(w, output.GetAt()), ""),
				kit.Facts([]kit.Fact{
					{Name: w.T("Size"), Value: w.Size(float64(output.GetSize()))},
					{Name: w.T("File"), Value: kit.Tilde(output.GetPath()), Code: true},
				}),
				body,
			)
		},
		Actions: func(output *cronv1.Output) []kit.Action {
			loaded := read.Value.key == output.GetPath()
			text, when := read.Value.value, cronWhen(w, output.GetAt())
			return []kit.Action{
				{Key: "enter", Title: w.T("read"), Main: true, Off: off(!loaded, w.T("The output is still being read.")), Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Show(kit.ShowProps{Title: w.T("Output from %s", when), Prose: cmp.Or(text, w.T("The run saved nothing to read.")), Close: close})
					})
				}},
				{Key: "c", Title: w.T("copy"), Off: off(!loaded, w.T("The output is still being read.")), Run: func() {
					clip.Copy(text)
					cronSaid(app, w.T("Copied"), w.T("Copied output to clipboard."))
				}},
			}
		},
	})
})

// cronNode returns the first node that is drawn, for a part that may have nothing to draw.
func cronNode(nodes ...m.Node) m.Node {
	for _, node := range nodes {
		if node != nil {
			if element, ok := node.(*m.Element); !ok || element != nil {
				return node
			}
		}
	}
	return nil
}

// cronNote is one note on a job's notepad.
type cronNote struct {
	// key is the note's key and value what it says
	key, value string
	// updated is when the note was last set
	updated *timestamppb.Timestamp
}

// cronNotes draws one job's notepad: the notes its runs read and write between runs, which the user also sets, renames and
// deletes.
var cronNotes = m.Component(func(c *m.Ctx, p cronDrillProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*cronv1.NotesResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Notes(ctx, &cronv1.JobRequest{Id: p.ID})
	}, []string{"cron"}, p.ID, p.Job.GetLastRun().GetSeconds())
	notes := make([]cronNote, 0, len(listed.Value.GetNotes()))
	for key, value := range listed.Value.GetNotes() {
		notes = append(notes, cronNote{key: key, value: value, updated: listed.Value.GetUpdated()[key]})
	}
	slices.SortFunc(notes, func(a, b cronNote) int { return strings.Compare(a.key, b.key) })
	write := func(ctx context.Context, request *cronv1.NoteRequest) error {
		request.Id, request.RequestId = p.ID, uuid.NewString()
		_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*cronv1.NotesResponse, error) {
			return cronv1connect.NewCronServiceClient(conn).Note(ctx, request)
		})
		if err == nil {
			listed.Reload()
		}
		return err
	}
	create := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("New note"), Action: w.T("Save"), Close: close,
				About: w.T("The job's runs read the note and may change it."),
				Fields: []kit.Field{
					{Key: "key", Label: w.As("identifier", "Key"), Hint: "last-seen", Needed: true},
					{Key: "value", Label: w.T("Value"), Kind: kit.FieldLong, Needed: true},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					return write(ctx, &cronv1.NoteRequest{Key: strings.TrimSpace(values["key"]), Value: values["value"]})
				}})
		})
	}

	page := kit.PageProps{Title: w.T("Notepad"), Note: cmp.Or(p.Job.GetTitle(), p.ID), Close: p.Close, Busy: listed.Loading && listed.Ready,
		Actions: []kit.Action{{Key: "n", Title: w.T("new note"), Run: create}}}
	return kit.Browse(kit.BrowseProps[cronNote]{
		Page: page, ID: "cron-notes", Items: notes,
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No notes"),
			About:  w.T("A job's notepad keeps what its runs need to remember between runs, such as the last item they saw."),
			Action: &kit.Action{Title: w.T("New note"), Run: create}},
		Row: func(note cronNote) kit.Row {
			return kit.Row{Key: note.key, Title: note.key, Note: kit.OneLine(note.value), Badge: cronFrom(w, note.updated), Plain: true}
		},
		Detail: func(note cronNote) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, note.key, ""),
				kit.Facts([]kit.Fact{{Name: w.As("time", "Set"), Value: cronAt(w, note.updated)}}),
				kit.Block(th, note.value),
			)
		},
		Actions: func(note cronNote) []kit.Action {
			key, value := note.key, note.value
			edit := func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Form(kit.FormProps{Title: w.T("Edit %s", key), Action: w.T("Save"), Close: close,
						Fields: []kit.Field{{Key: "value", Label: w.T("Value"), Kind: kit.FieldLong, Value: value, Needed: true}},
						Submit: func(ctx context.Context, values map[string]string) error {
							return write(ctx, &cronv1.NoteRequest{Key: key, Value: values["value"]})
						}})
				})
			}
			return []kit.Action{
				{Key: "enter", Also: []string{"e"}, Title: w.T("edit"), Main: true, Run: edit},
				{Key: "r", Title: w.T("rename"), Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", key), Value: key, Action: w.T("Rename"), Close: close,
							Submit: func(ctx context.Context, to string) error {
								to = strings.TrimSpace(to)
								if to == "" {
									return errors.New(w.T("Give the note a key."))
								}
								return write(ctx, &cronv1.NoteRequest{Key: to, From: key})
							}})
					})
				}},
				{Key: "d", Title: w.T("delete"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete the note %s?", key), Danger: true, Action: w.T("Delete"), Close: close,
							About: w.T("The job's runs no longer see what it says."),
							Run:   func(ctx context.Context) error { return write(ctx, &cronv1.NoteRequest{Key: key}) }})
					})
				}},
				{Key: "c", Title: w.T("copy"), Quiet: true, Run: func() {
					clip.Copy(value)
					cronSaid(app, w.T("Copied"), w.T("Copied note to clipboard."))
				}},
			}
		},
	})
})

// cronRunsPage is how many runs one read asks for.
const cronRunsPage = 100

// cronRuns draws one job's runs, newest first, each with its session, and opens the session behind the run the user picks.
var cronRuns = m.Component(func(c *m.Ctx, p cronDrillProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	pages, setPages := m.UseState(c, 1)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*runnerv1.RunSession, error) {
		service := runnerv1connect.NewRunnerServiceClient(conn)
		var all []*runnerv1.RunSession
		for page := range pages {
			answer, err := service.Runs(ctx, &runnerv1.RunsRequest{Source: "cron", Origin: p.ID, Limit: cronRunsPage, Offset: int32(page * cronRunsPage)})
			if err != nil {
				return nil, err
			}
			all = append(all, answer.GetRuns()...)
			if len(answer.GetRuns()) < cronRunsPage {
				break
			}
		}
		return all, nil
	}, nil, p.ID, pages, p.Job.GetLastRun().GetSeconds(), p.Job.GetRunning())
	runs := listed.Value
	more := len(runs) >= pages*cronRunsPage

	page := kit.PageProps{Title: w.As("noun", "Runs"), Note: cronJoin(cmp.Or(p.Job.GetTitle(), p.ID), w.N(len(runs), "%d run", "%d runs", len(runs))),
		Close: p.Close, Busy: listed.Loading && listed.Ready,
		Actions: []kit.Action{
			{Key: "m", Title: w.T("older runs"), Off: off(!more, w.T("Every run is listed.")), Run: func() { setPages(pages + 1) }},
			{Key: "R", Title: w.T("refresh"), Run: listed.Reload},
		}}
	return kit.Browse(kit.BrowseProps[*runnerv1.RunSession]{
		Page: page, ID: "cron-runs", Items: runs,
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No runs yet"),
			About: w.T("Each time the job runs, its run shows here with the session it ran in.")},
		Row: func(run *runnerv1.RunSession) kit.Row {
			attempt := run.GetAttempt()
			state, tone := runsAttemptState(w, attempt.GetStatus())
			at := attempt.GetStarted()
			if at == nil {
				at = attempt.GetClaimed()
			}
			return kit.Row{Key: attempt.GetId(), Title: w.Clock(kit.At(at)), Note: cronJoin(state, runsOutcome(w, attempt.GetOutcome())),
				Badge: runsTook(attempt.GetStarted(), attempt.GetFinished()), Tone: tone, Busy: attempt.GetStatus() == "running",
				Group: kit.Day(w, kit.At(at)), Find: run.GetSession().GetTitle() + " " + attempt.GetError()}
		},
		Detail: func(run *runnerv1.RunSession) m.Node {
			attempt := run.GetAttempt()
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(run.GetSession().GetTitle(), attempt.GetTitle(), attempt.GetId())), cronAt(w, attempt.GetStarted())),
				kit.Facts(runsAttemptFacts(w, attempt)),
			)
		},
		Actions: func(run *runnerv1.RunSession) []kit.Action {
			session := cmp.Or(run.GetSession().GetId(), run.GetAttempt().GetSession())
			return []kit.Action{{Key: "enter", Title: w.T("open its session"), Main: true, Off: off(session == "", w.T("This run has no session.")),
				Run: func() { nav.Session(session) }}}
		},
	})
})
