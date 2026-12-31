package skills

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1/curatorv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// upkeepEvery is how often the upkeep is read again, so a run another window or the schedule started shows.
const upkeepEvery = 10 * time.Second

// tended is a row of the upkeep: a run, or a skill it could look after.
type tended struct {
	run   *curatorv1.Run
	skill *curatorv1.Skill
}

func (t tended) key() string {
	if t.run != nil {
		return "run: " + t.run.GetId()
	}
	return t.skill.GetName()
}

func (t tended) group() string {
	switch {
	case t.run != nil:
		return "Runs"
	case t.skill.GetState() == archived:
		return "Archived"
	case t.skill.GetTended():
		return "Looked after"
	}
	return "Left alone"
}

// The states of a skill the server names.
const (
	archived = "archived"
	stale    = "stale"
)

// caring is a change of how upkeep treats a skill.
type caring struct{ verb, name string }

func (k caring) question() *link.Question {
	name := kit.Plain(k.name)
	switch k.verb {
	case "archive":
		return &link.Question{Title: "Archive " + name + "?", Text: "The agent no longer sees the skill. It stays in the archive, and you can restore it here.", Yes: "Archive"}
	case "adopt":
		return &link.Question{Title: "Hand " + name + " to the agent?", Text: "The skill counts as the agent's own from then on, so upkeep can merge it with others and archive it when it goes unused.", Yes: "Hand it over"}
	case "unlock":
		return &link.Question{Title: "Unlock " + name + "?", Text: "The agent can change the skill again.", Yes: "Unlock", Danger: true}
	}
	return nil
}

func (k caring) send(ctx context.Context, conn link.Conn) (link.Outcome, error) {
	var done *curatorv1.ChangeResponse
	var err error
	curator := curatorv1connect.NewCuratorServiceClient(conn)
	switch k.verb {
	case "pin", "unpin":
		done, err = curator.Pin(ctx, &curatorv1.PinRequest{Name: k.name, Pinned: k.verb == "pin"})
	case "lock", "unlock":
		done, err = curator.Lock(ctx, &curatorv1.LockRequest{Name: k.name, Locked: k.verb == "lock"})
	case "adopt":
		done, err = curator.Adopt(ctx, &curatorv1.SkillRequest{Name: k.name})
	case "archive":
		done, err = curator.Archive(ctx, &curatorv1.SkillRequest{Name: k.name})
	case "restore":
		done, err = curator.Restore(ctx, &curatorv1.SkillRequest{Name: k.name})
	}
	return link.Did(kit.Plain(done.GetMessage())), err
}

// pass is a run of the upkeep. A preview changes nothing.
type pass struct{ preview bool }

// passing is how far a run is.
type passing struct {
	now string
	log []kit.Said
}

// tending is the upkeep of skills: how it stands, its runs, and the skills it looks after.
var tending = component.View(func(c *state.Ctx) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	dialog, show := state.UseState(c, "")
	shut := func() { show("") }
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*curatorv1.StateResponse, error) {
		return curatorv1connect.NewCuratorServiceClient(conn).State(ctx, &curatorv1.StateRequest{})
	}).On(c, "skills")
	state.UseInterval(c, upkeepEvery, now.Reload)
	settled := func(link.Outcome) { now.Reload() }

	run := link.Task(c, link.Job[pass, passing]{Name: "Skill upkeep", Inline: true, Done: func(_ pass, out link.Outcome) { settled(out) },
		Run: link.Drain(func(ctx context.Context, conn link.Conn, p pass) (icebath.Stream[curatorv1.RunEvent], error) {
			return curatorv1connect.NewCuratorServiceClient(conn).Run(ctx, &curatorv1.RunRequest{Preview: p.preview, RequestId: rand.Text()})
		}, func(p pass, at passing, e *curatorv1.RunEvent) (passing, *link.Outcome) {
			switch kind := e.GetKind().(type) {
			case *curatorv1.RunEvent_Status:
				at.now = kit.Plain(kind.Status)
			case *curatorv1.RunEvent_Line:
				mark := map[curatorv1.Tone]ui.State{curatorv1.Tone_TONE_GOOD: ui.Good, curatorv1.Tone_TONE_WARN: ui.Attention, curatorv1.Tone_TONE_BAD: ui.Failed}[kind.Line.GetTone()]
				at.log = append(slices.Clip(at.log), kit.Said{Text: kind.Line.GetText(), State: mark})
			case *curatorv1.RunEvent_Done:
				at.now = ""
				return at, runOutcome(kind.Done)
			}
			return at, nil
		})})
	stop := link.Do(c, link.Act[struct{}]{Name: "Stop the upkeep", Done: func(_ struct{}, out link.Outcome) { settled(out) },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := curatorv1connect.NewCuratorServiceClient(conn).Stop(ctx, &curatorv1.StopRequest{})
			return link.Did(kit.Plain(done.GetMessage())), err
		}})
	pause := link.Do(c, link.Act[bool]{Name: "Skill upkeep", Done: func(_ bool, out link.Outcome) { settled(out) },
		Call: func(ctx context.Context, conn link.Conn, on bool) (link.Outcome, error) {
			done, err := curatorv1connect.NewCuratorServiceClient(conn).Pause(ctx, &curatorv1.PauseRequest{Paused: on})
			return link.Did(kit.Plain(done.GetMessage())), err
		}})
	care := link.Do(c, link.Act[caring]{Name: "Skill upkeep", Ask: caring.question, Done: func(_ caring, out link.Outcome) { settled(out) },
		Call: func(ctx context.Context, conn link.Conn, k caring) (link.Outcome, error) { return k.send(ctx, conn) }})
	undo := link.Do(c, link.Act[string]{Name: "Undo a run", Done: func(_ string, out link.Outcome) { settled(out) },
		Ask: func(string) *link.Question {
			return &link.Question{Title: "Undo this run?", Text: "Every file the run changed goes back to how it was before. What was changed after it can be lost.", Yes: "Undo it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			done, err := curatorv1connect.NewCuratorServiceClient(conn).Undo(ctx, &curatorv1.UndoRequest{Id: id})
			return link.Did(kit.Plain(done.GetMessage())), err
		}})
	snapshots := ui.UseInBrowser(c, "Snapshots", "w", "skills", "curator")

	at, _ := now.Value()
	going := at.GetRunning() || run.Pending()
	page := []ui.Command{ui.Do("Run now", "r", run, pass{}), ui.Do("Preview", "v", run, pass{true})}
	if going {
		page = []ui.Command{ui.Do("Stop", "s", stop, struct{}{})}
	}
	hold := ui.Do("Pause", "z", pause, true)
	if at.GetPaused() {
		hold = ui.Do("Resume", "z", pause, false)
	}
	if now.Phase() != link.Loading && !at.GetEnabled() {
		hold = ui.Can("Turn on", "z", func() { nav.Setting("curator.enabled") })
	}
	page = append(page, hold, ui.Can("What changed", "c", func() { show("changes") }), snapshots)
	if len(run.State().log) > 0 {
		page = append(page, ui.Can("What it says", "o", func() { show("log") }))
	}

	ui.UseCommands(c, page...) // The buttons on top show before the list arrived, so their keys work then too.
	var busy element.Node
	if run.Pending() {
		busy = ui.Status(ui.Working, cmp.Or(run.State().now, "The upkeep runs"))
	}
	list := ui.Show(now, func(at *curatorv1.StateResponse) element.Node {
		return ui.Browse(ui.Browser[tended]{Label: "Upkeep", Items: rows(at), Key: tended.key, Group: tended.group,
			Row:    func(t tended) ui.Row { return tendedRow(words, t) },
			Detail: func(t tended) element.Node { return tendedDetail(words, at, t) },
			Commands: func(t tended) []ui.Command {
				if t.run != nil {
					return runCommands(t.run, undo)
				}
				return careCommands(t.skill, care)
			},
			Empty: ui.Empty("Nothing to look after", "Upkeep looks after the skills the agent writes. There is none yet.", page[0])})
	})
	var shown element.Node
	switch dialog {
	case "changes":
		shown = kit.Reading("What changed in the skills", shut, ledger(ledgerProps{logged: at.GetLogged(), done: now.Reload}))
	case "log":
		shown = kit.Reading("What the run says", shut, telling(tellingProps{label: "What the run says", doing: cmp.Or(run.State().now, "It runs"),
			work: work{log: run.State().log, says: ui.Outcome(run), stop: func() { stop.Run(struct{}{}) }, still: run.Pending()}, commands: []ui.Command{ui.Can("Close", "x", shut)}}))
	}
	return element.Fragment(ui.Page([]element.Node{ui.Buttons(false, page...), cared(words, at)}, busy, ui.Outcome(run), list), shown)
})

// runOutcome says how a run ended. A run that failed or was stopped says so and never that it finished.
func runOutcome(r *curatorv1.Run) *link.Outcome {
	switch {
	case r.GetFailure() != "":
		return &link.Outcome{Tone: link.Broke, Said: kit.Plain(r.GetFailure()), Detail: kit.Plain(r.GetSummary())}
	case r.GetPreview():
		return &link.Outcome{Tone: link.Note, Said: "A preview, so nothing changed. " + kit.Plain(r.GetSummary())}
	}
	return &link.Outcome{Said: kit.Plain(cmp.Or(r.GetSummary(), "There was nothing to do."))}
}

// cared says how the upkeep stands.
func cared(words *lang.Language, at *curatorv1.StateResponse) element.Node {
	switch {
	case at == nil:
		return nil
	case !at.GetEnabled():
		return ui.Status(ui.Off, "Off. It runs only when you start it.")
	case at.GetRunning():
		return ui.Status(ui.Working, "Running")
	case at.GetPaused():
		return ui.Status(ui.Off, "Paused")
	case at.GetNextRun() != nil:
		return ui.Status(ui.Good, "Next run "+kit.Away(words, at.GetNextRun()))
	}
	return ui.Status(ui.Good, "On")
}

// rows are the newest runs, then the skills: those that need a look first, the archive last.
func rows(at *curatorv1.StateResponse) []tended {
	const newest = 10
	var all []tended
	for _, run := range at.GetHistory()[:min(len(at.GetHistory()), newest)] {
		all = append(all, tended{run: run})
	}
	rank := func(s *curatorv1.Skill) int {
		order := 0
		if s.GetState() == archived {
			order += 4
		}
		if !s.GetTended() && s.GetState() != archived {
			order += 2
		}
		if s.GetState() != stale {
			order++
		}
		return order
	}
	for _, s := range slices.SortedStableFunc(slices.Values(at.GetSkills()), func(a, b *curatorv1.Skill) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a.GetName(), b.GetName()))
	}) {
		all = append(all, tended{skill: s})
	}
	return all
}

func tendedRow(words *lang.Language, t tended) ui.Row {
	if r := t.run; r != nil {
		row := ui.Row{State: ui.Good, Name: words.Day(r.GetStarted().AsTime().Local()) + ", " + words.When(r.GetStarted().AsTime().Local()), About: kit.Plain(r.GetSummary()), Status: "Done"}
		switch {
		case r.GetFailure() != "":
			row.State, row.Status, row.About = ui.Failed, "Failed", kit.Plain(r.GetFailure())
		case r.GetUndone():
			row.State, row.Status = ui.Off, "Undone"
		case r.GetPreview():
			row.State, row.Status = ui.Plain, "Preview"
		}
		return row
	}
	s := t.skill
	row := ui.Row{State: ui.Good, Name: kit.Plain(s.GetName()), About: kit.Plain(s.GetDescription()), Status: s.GetState()}
	switch s.GetState() {
	case stale:
		row.State = ui.Attention
	case archived:
		row.State = ui.Off
	}
	switch {
	case s.GetLocked():
		row.Status += ", locked"
	case s.GetPinned():
		row.Status += ", pinned"
	}
	return row
}

func runCommands(r *curatorv1.Run, undo link.Doing[string, struct{}]) []ui.Command {
	if r.GetPreview() || r.GetUndone() || r.GetSnapshot() == "" && !changedAnything(r) {
		return nil
	}
	return []ui.Command{ui.Do("Undo this run", "u", undo, r.GetId())}
}

func changedAnything(r *curatorv1.Run) bool {
	return len(r.GetStale())+len(r.GetRevived())+len(r.GetArchived())+len(r.GetDeleted())+len(r.GetMerges())+len(r.GetCreated())+len(r.GetChanged()) > 0
}

// careCommands is what can be done with a skill, what helps it most first.
func careCommands(s *curatorv1.Skill, care link.Doing[caring, struct{}]) []ui.Command {
	do := func(label, key, verb string) ui.Command { return ui.Do(label, key, care, caring{verb, s.GetName()}) }
	lock := do("Lock", "l", "lock")
	if s.GetLocked() {
		lock = do("Unlock", "l", "unlock")
	}
	if s.GetState() == archived {
		return []ui.Command{do("Restore", "e", "restore"), lock}
	}
	if !s.GetEligible() {
		return []ui.Command{lock}
	}
	pin := do("Pin", "n", "pin")
	if s.GetPinned() {
		pin = do("Unpin", "n", "unpin")
	}
	all := []ui.Command{pin, lock, do("Archive", "x", "archive")}
	if !s.GetTended() {
		all = append([]ui.Command{do("Hand to the agent", "a", "adopt")}, all...)
	}
	return all
}

func tendedDetail(words *lang.Language, at *curatorv1.StateResponse, t tended) element.Node {
	var facts kit.Facts
	if r := t.run; r != nil {
		facts.Mark(ui.Failed, "Why it failed", r.GetFailure())
		facts.Add("Started", kit.At(words, r.GetStarted()))
		if r.GetEnded() != nil && r.GetStarted() != nil {
			facts.Add("Took", words.Span(r.GetEnded().AsTime().Sub(r.GetStarted().AsTime()).Round(time.Millisecond)))
		}
		facts.Add("In short", r.GetSummary())
		for _, m := range r.GetMerges() {
			facts.Add("Merged", m.GetFrom()+" into "+m.GetInto())
		}
		for _, part := range []struct {
			label string
			names []string
		}{{"Created", r.GetCreated()}, {"Changed", r.GetChanged()}, {"Marked stale", r.GetStale()}, {"In use again", r.GetRevived()}, {"Archived", r.GetArchived()}, {"Deleted", r.GetDeleted()}} {
			facts.Add(part.label, strings.Join(part.names, ", "))
		}
		var says element.Node
		if r.GetWords() != "" {
			says = kit.Section("What the model wrote", component.Text(kit.Plain(r.GetWords()), ui.Prose))
		}
		return kit.Stack(ui.Sheet(facts...), says)
	}
	s := t.skill
	facts.Add("Comes from", cmp.Or(provenances[s.GetProvenance()], s.GetProvenance()))
	facts.Add("The agent", usage(words, s.GetUses(), s.GetViews(), s.GetPatches()), kit.At(words, s.GetLastActive()))
	switch {
	case s.GetNeeded():
		facts.Add("Kept", "A scheduled job, a bundle or a session needs it, so upkeep neither archives nor merges it.")
	case s.GetPinned():
		facts.Add("Kept", "It is pinned, so upkeep leaves it alone.")
	case s.GetTended() && at.GetArchiveAfter() > 0 && s.GetState() != archived:
		facts.Add("Archived after", words.N(int(at.GetArchiveAfter()), "%s day without use", "%s days without use", words.Number(at.GetArchiveAfter())))
	case s.GetState() == archived && at.GetArchiveTtl() > 0:
		facts.Mark(ui.Attention, "Deleted after", words.N(int(at.GetArchiveTtl()), "%s day in the archive", "%s days in the archive", words.Number(at.GetArchiveTtl())))
	}
	if hold := at.GetLockHold(); s.GetLocked() && hold != nil {
		mark := ui.Attention
		if hold.GetEnforced() {
			mark = ui.Good
		}
		facts.Mark(mark, "What the lock does", hold.GetText(), append(slices.Clone(hold.GetLimits()), hold.GetWhy())...)
	}
	return kit.Stack(component.Text(kit.Plain(s.GetDescription()), ui.Prose), ui.Sheet(facts...))
}

// provenances say who a skill is from, by the server's word for it.
var provenances = map[string]string{"agent": "The agent", "learn": "The agent, from /learn", "local": "You", "bundled": "icebath, built in", "hub": "Installed", "external": "A shared folder"}

type ledgerProps struct {
	logged bool // The server records changes so they can be undone.
	done   func()
}

// ledger lists every change to a skill, whoever made it, and takes one back.
var ledger = component.New(func(c *state.Ctx, p ledgerProps) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	all := link.Load(c, func(ctx context.Context, conn link.Conn) (*curatorv1.ChangesResponse, error) {
		return curatorv1connect.NewCuratorServiceClient(conn).Changes(ctx, &curatorv1.ChangesRequest{})
	}).On(c, "skills")
	revert := link.Do(c, link.Act[string]{Name: "Take a change back", Inline: true, Done: func(string, link.Outcome) { all.Reload(); p.done() },
		Ask: func(string) *link.Question {
			return &link.Question{Title: "Take this change back?", Text: "The files it touched go back to how they were before it. That is recorded as a change too, so it can be taken back again.", Yes: "Take it back"}
		},
		Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			done, err := curatorv1connect.NewCuratorServiceClient(conn).Revert(ctx, &curatorv1.RevertRequest{Id: id})
			return link.Did(kit.Plain(done.GetMessage())), err
		}})
	why, fill := "No change to a skill was recorded yet.", ui.Can("Recording changes", "", func() { nav.Setting("skills.ledger") })
	if !p.logged {
		why, fill.Label = "The server does not record changes to skills.", "Turn recording on"
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}), ui.Outcome(revert), ui.Show(all, func(r *curatorv1.ChangesResponse) element.Node {
		return ui.Browse(ui.Browser[*curatorv1.Change]{Label: "Changes", Items: r.GetChanges(), Key: (*curatorv1.Change).GetId,
			Row: func(x *curatorv1.Change) ui.Row {
				about := x.GetAction()
				if x.GetInto() != "" {
					about += " into " + x.GetInto()
				}
				return ui.Row{Name: kit.Plain(x.GetSkill()), About: kit.Plain(about) + " by " + actor(x), Status: kit.Away(words, x.GetWhen())}
			},
			Detail: func(x *curatorv1.Change) element.Node {
				var facts kit.Facts
				facts.Add("What", x.GetAction())
				facts.Add("Into", x.GetInto())
				facts.Add("By", actor(x))
				if at := kit.At(words, x.GetWhen()); at != kit.Away(words, x.GetWhen()) {
					facts.Add("When", at)
				}
				if x.GetBefore()+x.GetAfter() > 0 {
					facts.Add("Files", words.Number(x.GetBefore())+" before, "+words.Number(x.GetAfter())+" after")
				}
				return ui.Sheet(facts...)
			},
			Commands: func(x *curatorv1.Change) []ui.Command {
				return []ui.Command{ui.Do("Take it back", "u", revert, x.GetId())}
			},
			Empty: ui.Empty("No changes", why, fill)})
	}))
})

func actor(x *curatorv1.Change) string {
	return cmp.Or(map[string]string{"agent": "the agent", "curator": "upkeep", "user": "you"}[x.GetActor()], x.GetActor())
}
