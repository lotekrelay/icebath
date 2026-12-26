package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// storageCleanup is one way the clean up tab deletes or archives sessions.
type storageCleanup struct {
	// key tells it from the others, title is its name and about says what it does
	key, title, about string
	// run starts it
	run func()
}

// storagePrefill reads the conditions a /storage delete or archive was given ("--idle 30 --title draft --pinned") into the text of
// each condition, by its key.
func storagePrefill(words []string) map[string]string {
	prefill := map[string]string{}
	for n := 0; n < len(words); n++ {
		key, value, inline := strings.Cut(strings.TrimPrefix(words[n], "--"), "=")
		if !strings.HasPrefix(words[n], "--") {
			continue
		}
		switch {
		case inline:
			prefill[key] = value
		case key == "archived" || key == "pinned" || key == "running":
			prefill[key] = "true"
		case n+1 < len(words) && !strings.HasPrefix(words[n+1], "--"):
			prefill[key] = words[n+1]
			n++
		}
	}
	return prefill
}

// storageClean lists the ways to clean up the store, counts the sessions past the profile's retention, and deletes or archives the
// sessions the user picks, always after showing them which.
var storageClean = m.Component(func(c *m.Ctx, p storageProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	mountCtx := viewMountContext(c)
	profile := p.profile
	estimate := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.PruneResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Prune(ctx, &sessionsv1.PruneRequest{Filter: &sessionsv1.Filter{Profile: profile},
			DryRun: true, Estimate: true})
	}, nil, profile)
	// kept is how long the profile keeps a session nobody uses, which the way that deletes such sessions says.
	kept := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.Setting, error) {
		answer, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: storageRetention, Profile: profile})
		return answer.GetSetting(), err
	}, nil, profile)
	acted := m.UseRef(c, false)

	prune := func(ctx context.Context, request *sessionsv1.PruneRequest) (*sessionsv1.PruneResponse, error) {
		return core.Call(app, func(_ context.Context, conn core.Conn) (*sessionsv1.PruneResponse, error) {
			return sessionsv1connect.NewSessionServiceClient(conn).Prune(ctx, request)
		})
	}
	archive := func(ctx context.Context, request *sessionsv1.ArchiveRequest) (*sessionsv1.ArchiveResponse, error) {
		return core.Call(app, func(_ context.Context, conn core.Conn) (*sessionsv1.ArchiveResponse, error) {
			return sessionsv1connect.NewSessionServiceClient(conn).Archive(ctx, request)
		})
	}
	pruned := func(answer *sessionsv1.PruneResponse) {
		estimate.Reload()
		p.stats.Reload()
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Session storage"), Text: storagePruned(w, answer), Key: "storage"})
	}
	// nothing is what a preview answers when no session matches, which a form shows and a direct preview tells as news.
	nothing := errors.New(w.T("No session matches, so nothing would be deleted."))
	// preview shows the sessions a prune would delete, and deletes them once the user goes ahead.
	preview := func(ctx context.Context, summary string, request *sessionsv1.PruneRequest) error {
		dry, err := prune(ctx, &sessionsv1.PruneRequest{Filter: request.GetFilter(), DryRun: true, Force: request.GetForce(),
			NeverActiveDays: request.NeverActiveDays, Every: request.GetEvery()})
		if err != nil {
			return err
		}
		if len(dry.GetSessions()) == 0 {
			return nothing
		}
		nav.Ask(func(close func()) m.Node {
			return storageMatches(storageMatchesProps{
				title:   w.N(len(dry.GetSessions()), "Delete %d session?", "Delete %d sessions?", len(dry.GetSessions())),
				summary: summary, notes: storageLeft(w, dry.GetOwned(), dry.GetPinned(), len(dry.GetSkipped())), sessions: dry.GetSessions(),
				about:  w.T("They are deleted with their messages, the parts compression continued them in, and their subagents."),
				action: w.T("Delete"), danger: true, close: close,
				run: func(ctx context.Context) error {
					request.RequestId = uuid.NewString()
					answer, err := prune(ctx, request)
					if err != nil {
						return err
					}
					pruned(answer)
					return nil
				},
			})
		})
		return nil
	}
	byConditions := func(use sessionsv1.FilterUse, prefill map[string]string) {
		deleting := use == sessionsv1.FilterUse_FILTER_USE_DELETE
		title, about := w.T("Delete sessions"),
			w.T("Pick what the sessions to delete have in common. You see every session that matches before anything is deleted.")
		every := w.T("With no condition, the sessions unused for longer than the profile keeps them match. This matches every ended session instead.")
		if !deleting {
			title, about = w.T("Archive sessions"),
				w.T("Pick what the sessions to archive have in common. You see every session that matches before anything is archived.")
			every = w.T("An archive needs a condition besides how long a session went unused. This archives every session that went unused that long instead.")
		}
		extra := []kit.Field{{Key: "every", Label: w.T("Match every session"), Kind: kit.FieldToggle, Value: "false", Help: every}}
		if deleting {
			extra = append(extra, kit.Field{Key: "force", Label: w.T("Delete even while other icebath programs use the store"),
				Kind: kit.FieldToggle, Value: "false"})
		}
		nav.Ask(func(close func()) m.Node {
			return storageConditions(storageConditionsProps{profile: profile, use: use, title: title, about: about, action: w.T("Preview"),
				extra: extra, prefill: prefill, close: close,
				submit: func(ctx context.Context, parsed *sessionsv1.ParseFilterResponse, values map[string]string) error {
					all := values["every"] == "true"
					if deleting {
						return preview(ctx, parsed.GetSummary(), &sessionsv1.PruneRequest{Filter: parsed.GetFilter(), Every: all,
							Force: values["force"] == "true"})
					}
					dry, err := archive(ctx, &sessionsv1.ArchiveRequest{Filter: parsed.GetFilter(), DryRun: true, Every: all})
					if err != nil {
						return err
					}
					if len(dry.GetSessions()) == 0 {
						return errors.New(w.T("No session matches, so nothing would be archived."))
					}
					nav.Ask(func(close func()) m.Node {
						return storageMatches(storageMatchesProps{
							title:   w.N(len(dry.GetSessions()), "Archive %d session?", "Archive %d sessions?", len(dry.GetSessions())),
							summary: parsed.GetSummary(), notes: storageLeft(w, dry.GetOwned(), dry.GetPinned(), 0), sessions: dry.GetSessions(),
							about:  w.T("Archived sessions leave the session list. Show archived sessions to find them again."),
							action: w.T("Archive"), close: close,
							run: func(ctx context.Context) error {
								answer, err := archive(ctx, &sessionsv1.ArchiveRequest{Filter: parsed.GetFilter(), Every: all,
									RequestId: uuid.NewString()})
								if err != nil {
									return err
								}
								p.stats.Reload()
								app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Session storage"),
									Text: w.N(answer.GetArchived(), "Archived %d session.", "Archived %d sessions.", answer.GetArchived()), Key: "storage"})
								return nil
							},
						})
					})
					return nil
				},
			})
		})
	}
	retention := func() {
		ctx := mountCtx()
		filter := &sessionsv1.Filter{Profile: profile}
		go func() {
			err := preview(ctx, w.T("Sessions unused for longer than the profile keeps them"), &sessionsv1.PruneRequest{Filter: filter})
			if ctx.Err() != nil {
				return
			}
			switch {
			case errors.Is(err, nothing):
				app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Session storage"), Text: w.T("No session is unused for that long yet."),
					Key: "storage"})
			case err != nil:
				app.Fail(w.T("Session storage"), err)
			}
		}()
	}
	never := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Delete chat sessions that never ran a turn"), Action: w.T("Preview"), Close: close,
				About: w.T("Open chat app sessions that never got a reply, and the chat routes that lead to them. Pinned and archived sessions stay."),
				Fields: []kit.Field{{Key: "days", Label: w.T("Older than this many days"), Hint: w.T("30"), Needed: true,
					Help: w.T("0 takes them at any age.")}},
				Submit: func(ctx context.Context, values map[string]string) error {
					days, err := strconv.ParseFloat(strings.TrimSpace(values["days"]), 64)
					if err != nil || days < 0 {
						return errors.New(w.T("Type a number of days, such as 30."))
					}
					request := &sessionsv1.PruneRequest{NeverActiveDays: new(days)}
					if profile != "" {
						request.Filter = &sessionsv1.Filter{Profile: profile}
					}
					return preview(ctx, w.N(int64(days), "Chat sessions older than %d day that never ran a turn",
						"Chat sessions older than %d days that never ran a turn", int64(days)), request)
				},
			})
		})
	}
	empty := func(task sessionsv1.Task) {
		ask, about := w.T("Delete these sessions without messages?"),
			w.T("Ended sessions without messages are deleted. Pinned and archived sessions stay.")
		title := w.T("Delete sessions without messages")
		if task == sessionsv1.Task_TASK_SWEEP_EMPTY {
			title, ask = w.T("Sweep abandoned sessions"), w.T("Delete these sessions?")
			about = w.T("Ended sessions of client apps with no title and no messages are deleted, and sessions of scheduled jobs, task boards, subagents and tools that stayed open for more than a day without a message.")
		}
		storageRun(nav, w, storageJob{title: title, check: true, ask: ask, about: about, action: w.T("Delete"), danger: true,
			request: &sessionsv1.MaintainRequest{Task: task, Profile: profile},
			done: func() {
				estimate.Reload()
				p.stats.Reload()
			}})
	}
	ways := []storageCleanup{
		{key: "retention", title: w.T("Unused for too long"), run: retention,
			about: w.T("Deletes the sessions unused for longer than the profile keeps them. Pruning at startup does the same each time the server starts.")},
		{key: "delete", title: w.T("Delete by conditions"), run: func() { byConditions(sessionsv1.FilterUse_FILTER_USE_DELETE, nil) },
			about: w.T("Deletes the sessions that match what you pick: how long they went unused, where they came from, their size, model or folder.")},
		{key: "archive", title: w.T("Archive by conditions"), run: func() { byConditions(sessionsv1.FilterUse_FILTER_USE_ARCHIVE, nil) },
			about: w.T("Takes the sessions that match what you pick off the session list, and keeps them.")},
		{key: "empty", title: w.T("Sessions without messages"), run: func() { empty(sessionsv1.Task_TASK_DELETE_EMPTY) },
			about: w.T("Deletes ended sessions without a single message.")},
		{key: "sweep", title: w.T("Abandoned sessions"), run: func() { empty(sessionsv1.Task_TASK_SWEEP_EMPTY) },
			about: w.T("Deletes untitled sessions without messages, and job and tool sessions left open without a message.")},
		{key: "never", title: w.T("Chat sessions that never ran"), run: never,
			about: w.T("Deletes chat app sessions that never got a reply, with their chat routes.")},
		{key: "startup", title: w.T("Pruning at startup"), run: func() { nav.Open("autoprune", "") },
			about: w.T("Deletes the sessions past the retention each time the server starts.")},
	}
	choose := ""
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current {
			return nil
		}
		acted.Current = true
		switch p.asked.verb {
		case "delete":
			if len(p.asked.words) > 0 {
				byConditions(sessionsv1.FilterUse_FILTER_USE_DELETE, storagePrefill(p.asked.words))
			}
		case "archive":
			byConditions(sessionsv1.FilterUse_FILTER_USE_ARCHIVE, storagePrefill(p.asked.words))
		case "empty":
			empty(sessionsv1.Task_TASK_DELETE_EMPTY)
		case "prune":
			retention()
		}
		return nil
	}, m.OnMount)
	switch p.asked.verb {
	case "delete", "archive", "empty":
		choose = p.asked.verb
	case "prune":
		choose = "retention"
	}
	page := p.page
	page.Busy = estimate.Loading && estimate.Ready
	page.Actions = append(page.Actions, kit.Action{Key: "R", Title: w.T("refresh"), Run: estimate.Reload})
	return kit.Browse(kit.BrowseProps[storageCleanup]{
		Page: page, ID: "storage-clean", Items: ways, Choose: choose,
		Row: func(way storageCleanup) kit.Row {
			row := kit.Row{Key: way.key, Title: way.title, Plain: true}
			if way.key == "retention" && estimate.Ready {
				found := estimate.Value.GetEstimate()
				row.Note = w.N(found.GetPrunable(), "%d session", "%d sessions", found.GetPrunable())
			}
			return row
		},
		Detail: func(way storageCleanup) m.Node {
			var facts m.Node
			if way.key == "retention" {
				found := estimate.Value.GetEstimate()
				switch {
				case estimate.Problem != "":
					facts = m.Text(estimate.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
				case estimate.Ready:
					facts = kit.Facts([]kit.Fact{
						{Name: w.T("Unused for longer than"), Value: cmp.Or(kept.Value.GetShown(), kept.Value.GetValue())},
						{Name: w.T("Eligible now"), Value: w.N(found.GetPrunable(), "%d session", "%d sessions", found.GetPrunable())},
						{Name: w.T("Their messages take"), Value: storageBytes(w, found.GetPrunableBytes())},
						{Name: w.T("Sessions in the store"), Value: w.Number(found.GetTotal())},
						{Name: w.T("Messages in the store take"), Value: storageBytes(w, found.GetTotalBytes())},
					})
				default:
					facts = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
				}
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, kit.Heading(th, way.title, way.about), facts)
		},
		Actions: func(way storageCleanup) []kit.Action {
			title, why := w.T("preview"), ""
			switch {
			case way.key == "startup":
				title = w.T("open")
			case way.key == "retention" && estimate.Ready && estimate.Value.GetEstimate().GetPrunable() == 0:
				why = w.T("No session is unused for that long yet.")
			}
			return []kit.Action{{Key: "enter", Title: title, Main: true, Off: why, Run: way.run}}
		},
	})
})

// storageLeft says which matched sessions a change leaves out: sessions in use by a running program, pinned sessions, and busy
// conversations.
func storageLeft(w *lang.Language, owned, pinned int32, busy int) []string {
	notes := make([]string, 0, 3)
	if owned > 0 {
		notes = append(notes, w.N(owned, "%d open session was skipped.",
			"%d open sessions were skipped.", owned))
	}
	if pinned > 0 {
		notes = append(notes, w.N(pinned, "%d pinned session was skipped.", "%d pinned sessions were skipped.", pinned))
	}
	if busy > 0 {
		notes = append(notes, w.N(busy, "%d busy session was skipped.", "%d busy sessions were skipped.", busy))
	}
	return notes
}

// storagePruned says what a prune did: the sessions it deleted, the chat routes that went with them, and whether it stopped early or
// compacted the file.
func storagePruned(w *lang.Language, answer *sessionsv1.PruneResponse) string {
	said := []string{w.N(answer.GetDeleted(), "Deleted %d session.", "Deleted %d sessions.", answer.GetDeleted())}
	if routes := answer.GetRoutes(); routes > 0 {
		said = append(said, w.N(routes, "%d chat route went with them.", "%d chat routes went with them.", routes))
	}
	if answer.GetVacuumed() {
		said = append(said, w.T("The file was compacted."))
	}
	if answer.GetStoppedEarly() {
		said = append(said, w.T("Another icebath program wrote to the store, so the cleanup stopped early. Run it again to finish."))
	}
	return strings.Join(said, " ")
}
