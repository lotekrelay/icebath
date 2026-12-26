package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	curatorv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/curator/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/curator/v1/curatorv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// curatorView shows the skills the agent wrote under the curator's care, the curator's runs, the changes to skills and the snapshots
// taken before runs.
func curatorView() View {
	return View{
		Target: "curator", Title: "Skill curator", About: "Skills the agent wrote, and the curator that keeps them tidy: its runs, changes and snapshots",
		Group: GroupExtend, Words: "stale archive prune purge merge snapshot rollback undo revert pin lock adopt",
		Render: func(open Open) m.Node { return curatorPage(open) },
	}
}

// The curator view's tabs, by their IDs.
const (
	curatorTabSkills    = "skills"
	curatorTabRuns      = "runs"
	curatorTabChanges   = "changes"
	curatorTabSnapshots = "snapshots"
)

// curatorAsked is what the argument the curator view opens with asks for.
type curatorAsked struct {
	// profile is the profile to act in, and the window's profile when it is empty
	profile string
	// tab is the tab to show, choose is the key to choose in it, and skill keeps the changes tab to one skill
	tab, choose, skill string
}

// curatorParse reads what /curator was given: an optional @profile, then one of its verbs with the words after it.
func curatorParse(argument string) curatorAsked {
	var asked curatorAsked
	words := strings.Fields(argument)
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) == 0 {
		return asked
	}
	verb, rest := strings.ToLower(words[0]), words[1:]
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	switch verb {
	case curatorTabRuns, "undo":
		asked.tab, asked.choose = curatorTabRuns, first
	case curatorTabChanges:
		asked.tab, asked.skill = curatorTabChanges, first
	case "revert":
		asked.tab, asked.choose = curatorTabChanges, first
	case curatorTabSnapshots, "compare", "drop", "rollback", "backup":
		asked.tab = curatorTabSnapshots
		if verb != "backup" {
			asked.choose = first
		}
	case "pin", "unpin", "lock", "unlock", "adopt", "archive", "restore":
		asked.tab, asked.choose = curatorTabSkills, first
	default:
		asked.tab = curatorTabSkills
	}
	return asked
}

// curatorJump is the tab the curator view shows, the item it chooses there, the skill its changes tab keeps to, and how often the user
// was sent somewhere, which opens the tab again.
type curatorJump struct {
	tab, choose, skill string
	n                  int
	// from is where the user was before an action sent them here, and where the way back goes. A switch of tab leaves it nil
	from *curatorJump
}

// curatorFrame is what the curator view gives each of its tabs.
type curatorFrame struct {
	// profile is the profile the view acts in, and the window's profile when it is empty
	profile string
	// page is the frame around the tab, with the actions every tab offers, and status the curator's state in a few words
	page   kit.PageProps
	status string
	// choose is the key to choose when the tab opens, and skill is the skill the changes tab keeps to
	choose, skill string
	// state is the curator's state: its settings, its runs and the skills it manages
	state kit.Load[*curatorv1.StateResponse]
	// show switches to a tab, with an item chosen there and the changes kept to a skill. here is the item chosen in the tab the user
	// leaves, which the way back chooses again
	show func(tab, choose, skill, here string)
	// preview shows what a curator run would change, without changing anything
	preview func()
}

// curatorPage draws the curator view: the tab the user chose, under one frame with the tabs and the curator's controls.
var curatorPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	asked := curatorParse(open.Argument)
	jump, setJump := m.UseState(c, curatorJump{tab: cmp.Or(asked.tab, curatorTabSkills), choose: asked.choose, skill: asked.skill})
	state := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*curatorv1.StateResponse, error) {
		return curatorv1connect.NewCuratorServiceClient(conn).State(ctx, &curatorv1.StateRequest{Profile: asked.profile})
	}, []string{"skills"}, asked.profile)
	held := state.Value

	status := ""
	switch {
	case !state.Ready:
	case held.GetRunning():
		status = w.T("Running now")
	case held.GetPaused():
		status = w.T("Paused")
	case !held.GetEnabled():
		status = w.T("Automatic runs are off")
	case curatorAt(held.GetNextRun()).After(time.Now()):
		status = w.T("Next run %s", w.When(curatorAt(held.GetNextRun())))
	default:
		status = w.T("Runs when you are idle")
	}
	toggle := kit.Action{Key: "x", Title: w.T("run"), Run: func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Run the curator now?"), Action: w.As("verb", "Run"), Close: close,
				About: curatorRunAbout(w, held.GetArchiveAfter()),
				Run: func(context.Context) error {
					curatorRun(app, nav, w, asked.profile, false, state.Reload)
					return nil
				}})
		})
	}}
	if held.GetRunning() {
		toggle = kit.Action{Key: "x", Title: w.T("stop"), Run: func() {
			run.Do(w.T("Curator"), func(ctx context.Context, conn core.Conn) error {
				answer, err := curatorv1connect.NewCuratorServiceClient(conn).Stop(ctx, &curatorv1.StopRequest{Profile: asked.profile,
					RequestId: uuid.NewString()})
				if err == nil {
					curatorTell(app, answer.GetMessage())
				}
				return err
			}, state.Reload)
		}}
	}
	pause := kit.Action{Key: "space", Title: w.T("pause"), Run: func() {
		paused := !held.GetPaused()
		run.Do(w.T("Curator"), func(ctx context.Context, conn core.Conn) error {
			answer, err := curatorv1connect.NewCuratorServiceClient(conn).Pause(ctx, &curatorv1.PauseRequest{Profile: asked.profile, Paused: paused})
			if err == nil {
				curatorTell(app, answer.GetMessage())
			}
			return err
		}, state.Reload)
	}}
	if held.GetPaused() {
		pause.Title = w.T("resume")
	}
	// Each tab adds the key that reads its own data again, since the frame's state is only part of what a tab shows.
	actions := []kit.Action{
		toggle,
		{Key: "t", Title: w.T("preview"), Off: off(held.GetRunning(), w.T("The curator is running already.")),
			Run: func() { curatorRun(app, nav, w, asked.profile, true, state.Reload) }},
		pause,
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("curator") }},
	}
	tabs := []kit.Tab{
		{ID: curatorTabSkills, Title: w.T("Skills"), Count: len(held.GetSkills())},
		{ID: curatorTabRuns, Title: w.As("noun", "Runs"), Count: len(held.GetHistory())},
		{ID: curatorTabChanges, Title: w.T("Changes")},
		{ID: curatorTabSnapshots, Title: w.T("Snapshots")},
	}
	title := w.T("Skill curator")
	if asked.profile != "" {
		title = w.T("Skill curator in %s", asked.profile)
	}
	// The way back leaves a tab an action sent the user to for the tab they came from, and leaves the view from anywhere else.
	back := open.Close
	if jump.from != nil {
		back = func() {
			before := *jump.from
			before.n = jump.n + 1
			setJump(before)
		}
	}
	frame := curatorFrame{
		profile: asked.profile, status: status, choose: jump.choose, skill: jump.skill, state: state,
		page: kit.PageProps{Title: title, Tabs: tabs, Tab: jump.tab, Actions: actions, Close: back, Busy: run.Busy || state.Loading && state.Ready,
			OnTab: func(id string) { setJump(curatorJump{tab: id, n: jump.n + 1}) }},
		show: func(tab, choose, skill, here string) {
			setJump(curatorJump{tab: tab, choose: choose, skill: skill, n: jump.n + 1,
				from: &curatorJump{tab: jump.tab, choose: here, skill: jump.skill, from: jump.from}})
		},
		preview: func() { curatorRun(app, nav, w, asked.profile, true, state.Reload) },
	}
	var body m.Node
	switch jump.tab {
	case curatorTabRuns:
		body = curatorRunsTab(frame)
	case curatorTabChanges:
		body = curatorChangesTab(frame)
	case curatorTabSnapshots:
		body = curatorSnapshotsTab(frame)
	default:
		body = curatorSkillsTab(frame)
	}
	return m.Fragment(body).Key(jump.tab + ":" + strconv.Itoa(jump.n))
})

// curatorAt returns the time a timestamp gives, and the zero time for a timestamp that was never set.
func curatorAt(stamp *timestamppb.Timestamp) time.Time {
	if stamp.GetSeconds() == 0 && stamp.GetNanos() == 0 {
		return time.Time{}
	}
	return kit.At(stamp)
}

// curatorWhen returns the date and the time a timestamp gives, and nothing when the timestamp was never set.
func curatorWhen(w *lang.Language, stamp *timestamppb.Timestamp) string {
	at := curatorAt(stamp)
	if at.IsZero() {
		return ""
	}
	return w.When(at)
}

// curatorRunAbout says what a curator run does, with the days a skill may go unused before the curator archives it when that is set.
func curatorRunAbout(w *lang.Language, days int32) string {
	if days > 0 {
		return w.T("The curator marks unused skills stale, archives skills unused for %d days and, when merging is on, merges skills that overlap. Undo takes a run back.", days)
	}
	return w.T("The curator marks unused skills stale, archives skills that stay unused and, when merging is on, merges skills that overlap. Undo takes a run back.")
}

// curatorDay returns the day a timestamp falls on, as a list groups its rows, and nothing when the timestamp was never set.
func curatorDay(w *lang.Language, stamp *timestamppb.Timestamp) string {
	at := curatorAt(stamp)
	if at.IsZero() {
		return ""
	}
	return kit.Day(w, at)
}

// curatorTell tells the user what the curator said about a change it made.
func curatorTell(app *core.App, text string) {
	if strings.TrimSpace(text) != "" {
		app.Notify(core.Note{Tone: core.ToneGood, Title: app.Words.Get().T("Curator"), Text: text})
	}
}

// curatorNote joins the curator's state and what a tab adds to it into the line beside the view's title.
func curatorNote(f curatorFrame, more ...string) string {
	var parts []string
	for _, part := range append([]string{f.status}, more...) {
		if strings.TrimSpace(part) != "" {
			parts = append(parts, strings.TrimSpace(part))
		}
	}
	return strings.Join(parts, ", ")
}

// curatorActions returns what a tab offers: its own actions first, then the curator's controls the frame has, then the key that reads
// the tab's data again with reload.
func curatorActions(w *lang.Language, f curatorFrame, reload func(), own ...kit.Action) []kit.Action {
	return append(append(own, f.page.Actions...), kit.Action{Key: "R", Title: w.T("refresh"), Run: reload})
}

// curatorRun shows a curator run, or a preview that changes nothing, with each line it tells and what it did or would do. Stopping
// the dialog while the run goes stops the run on the server too.
func curatorRun(app *core.App, nav kit.Nav, w *lang.Language, profile string, preview bool, done func()) {
	title := w.T("Run the curator")
	if preview {
		title = w.T("Preview a curator run")
	}
	id := uuid.NewString()
	nav.Ask(func(close func()) m.Node {
		return kit.Task(kit.TaskProps{Title: title, Close: close, Done: done,
			Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
				stream, err := curatorv1connect.NewCuratorServiceClient(conn).Run(ctx, &curatorv1.RunRequest{Profile: profile, Preview: preview,
					RequestId: id})
				if err != nil {
					return "", err
				}
				defer stream.Close()
				for {
					event, err := stream.Receive()
					if ctx.Err() != nil {
						go curatorHalt(app, profile)
						return "", ctx.Err()
					}
					if errors.Is(err, io.EOF) {
						return "", errors.New(w.T("The curator stopped before it said how the run went."))
					}
					if err != nil {
						return "", err
					}
					switch {
					case event.GetLine() != nil:
						tell(event.GetLine().GetText())
					case event.GetStatus() != "":
						tell(event.GetStatus())
					case event.GetDone() != nil:
						finished := event.GetDone()
						for _, line := range curatorDid(w, finished) {
							tell(line)
						}
						if words := strings.TrimSpace(finished.GetWords()); words != "" {
							tell("")
							tell(words)
						}
						if failure := finished.GetFailure(); failure != "" {
							return "", errors.New(failure)
						}
						return cmp.Or(finished.GetSummary(), w.T("The run is done.")), nil
					}
				}
			}})
	})
}

// curatorHalt stops a profile's curator run, for a user who stopped watching it.
func curatorHalt(app *core.App, profile string) {
	_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
		return curatorv1connect.NewCuratorServiceClient(conn).Stop(ctx, &curatorv1.StopRequest{Profile: profile, RequestId: uuid.NewString()})
	})
	if err != nil {
		app.Fail(app.Words.Get().T("Curator"), err)
	}
}

// curatorDid words what a curator run did, or what a preview would do, one line for each kind of change.
func curatorDid(w *lang.Language, run *curatorv1.Run) []string {
	var merges []string
	for _, merge := range run.GetMerges() {
		merges = append(merges, w.T("%s into %s", merge.GetFrom(), merge.GetInto()))
	}
	parts := []struct {
		did, plan string
		names     []string
	}{
		{w.T("Marked stale"), w.T("To mark stale"), run.GetStale()},
		{w.T("Back in use"), w.T("Back in use"), run.GetRevived()},
		{w.T("Archived"), w.T("To archive"), run.GetArchived()},
		{w.T("Deleted from the archive"), w.T("To delete from the archive"), run.GetDeleted()},
		{w.T("Merged"), w.T("To merge"), merges},
		{w.T("Created"), w.T("To create"), run.GetCreated()},
		{w.T("Changed"), w.T("To change"), run.GetChanged()},
	}
	var lines []string
	for _, part := range parts {
		if len(part.names) == 0 {
			continue
		}
		title := part.did
		if run.GetPreview() {
			title = part.plan
		}
		lines = append(lines, title+": "+w.List(part.names...))
	}
	return lines
}

// curatorStates are a skill's lifecycle states, in the order the skills tab lists them.
var curatorStates = []string{"active", "stale", "archived"}

// curatorState returns a lifecycle state's heading, and where the state comes in the list.
func curatorState(w *lang.Language, state string) (string, int) {
	switch state {
	case "", "active":
		return w.T("Active"), 0
	case "stale":
		return w.T("Stale"), 1
	case "archived":
		return w.T("Archived"), 2
	}
	return state, len(curatorStates)
}

// curatorGroup returns the heading the skills tab lists a skill under, and where that heading comes: its lifecycle state for a skill
// the curator may touch, and one heading after every state for the skills it leaves alone.
func curatorGroup(w *lang.Language, skill *curatorv1.Skill) (string, int) {
	if !skill.GetEligible() {
		return w.T("Left alone by the curator"), len(curatorStates) + 1
	}
	return curatorState(w, skill.GetState())
}

// curatorProvenance words where a skill came from, by the origin the server names.
func curatorProvenance(w *lang.Language, provenance string) string {
	switch provenance {
	case "agent":
		return w.T("Written by the agent")
	case "learn":
		return w.T("Learned with /learn")
	case "local":
		return w.T("Made in this profile")
	case "bundled":
		return w.T("Built into icebath")
	case "hub":
		return w.T("Installed from the skills hub")
	case "external":
		return w.T("A folder the external skill folders setting lists")
	}
	return provenance
}

// curatorSkillsTab lists the profile's skills by lifecycle state, showing what the curator may do with each, and pins, locks, adopts,
// archives and restores them.
var curatorSkillsTab = m.Component(func(c *m.Ctx, f curatorFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	held := f.state.Value
	skills := slices.Clone(held.GetSkills())
	slices.SortStableFunc(skills, func(a, b *curatorv1.Skill) int {
		_, first := curatorGroup(w, a)
		_, second := curatorGroup(w, b)
		return cmp.Or(cmp.Compare(first, second), cmp.Compare(a.GetName(), b.GetName()))
	})
	tended := 0
	for _, skill := range skills {
		if skill.GetTended() {
			tended++
		}
	}
	client := func(conn core.Conn) curatorv1connect.CuratorServiceClient {
		return curatorv1connect.NewCuratorServiceClient(conn)
	}
	change := func(fn func(ctx context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error)) {
		run.Do(w.T("Curator"), func(ctx context.Context, conn core.Conn) error {
			answer, err := fn(ctx, conn)
			if err == nil {
				curatorTell(app, answer.GetMessage())
			}
			return err
		}, f.state.Reload)
	}
	clean := func(purge bool) {
		days := held.GetArchiveAfter()
		title, about := w.T("Archive unused skills"), w.T("Skills nobody used for this many days go to the archive, where restore brings them back.")
		if purge {
			days = held.GetArchiveTtl()
			title, about = w.T("Delete old archived skills"), w.T("Skills archived for at least this many days are deleted for good.")
		}
		value := ""
		if days > 0 {
			value = strconv.Itoa(int(days))
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: title, About: about, Value: value, Hint: "30", Action: w.T("Next"), Close: close,
				Submit: func(ctx context.Context, typed string) error {
					count, err := strconv.Atoi(strings.TrimSpace(typed))
					if err != nil || count < 1 {
						return errors.New(w.T("Type a number of days, such as 30."))
					}
					return curatorClean(ctx, app, nav, w, f, purge, int32(count))
				}})
		})
	}

	page := f.page
	page.Note = curatorNote(f, w.N(tended, "%d skill managed by the curator", "%d skills managed by the curator", tended))
	page.Actions = curatorActions(w, f, f.state.Reload,
		kit.Action{Key: "A", Title: w.T("archive unused"), Run: func() { clean(false) }},
		kit.Action{Key: "D", Title: w.T("delete old archived"), Danger: true, Run: func() { clean(true) }})
	return kit.Browse(kit.BrowseProps[*curatorv1.Skill]{
		Page: page, ID: "curator-skills", Items: skills, Choose: f.choose,
		Empty: kit.EmptyProps{Loading: !f.state.Ready && f.state.Problem == "", Problem: f.state.Problem, Title: w.T("No skills yet"),
			About:  w.T("The skills the agent writes show here. The curator marks skills nobody uses as stale, archives them later, and merges skills that overlap."),
			Action: &kit.Action{Title: w.T("Open the skills"), Run: func() { nav.Open("skills", "") }}},
		Row: func(skill *curatorv1.Skill) kit.Row {
			group, _ := curatorGroup(w, skill)
			row := kit.Row{Key: skill.GetName(), Title: skill.GetName(), Note: kit.OneLine(skill.GetDescription()), Tone: core.ToneGood, Group: group,
				Find: skill.GetProvenance() + " " + curatorProvenance(w, skill.GetProvenance())}
			switch {
			case !skill.GetEligible(), skill.GetState() == "archived":
				row.Plain, row.Dim = true, true
			case skill.GetState() == "stale":
				row.Tone = core.ToneWarn
			}
			switch {
			case skill.GetPinned():
				row.Badge = w.T("pinned")
			case skill.GetLocked():
				row.Badge = w.T("locked")
			case skill.GetTended():
				row.Badge = w.T("managed")
			}
			return row
		},
		Detail: func(skill *curatorv1.Skill) m.Node {
			state, _ := curatorState(w, skill.GetState())
			var kept []string
			if skill.GetPinned() {
				kept = append(kept, w.T("pinned, so the curator leaves it alone"))
			}
			if skill.GetLocked() {
				kept = append(kept, w.T("locked, so the agent cannot change it"))
			}
			if skill.GetNeeded() {
				kept = append(kept, w.T("loaded by name by a scheduled job, a bundle or a setting, so the curator keeps it"))
			}
			use := cmp.Or(skillsActivity(w, skill.GetUses(), skill.GetViews(), skill.GetPatches()), w.T("The agent never used it"))
			care := w.T("The curator manages it")
			switch {
			case !skill.GetEligible():
				care = w.T("The curator leaves it alone")
			case !skill.GetTended():
				care = w.T("The curator may manage it once adopted")
			}
			nodes := []m.Node{
				kit.Heading(th, skill.GetName(), skill.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: state},
					{Name: w.T("Care"), Value: care},
					{Name: w.T("From"), Value: curatorProvenance(w, skill.GetProvenance())},
					{Name: w.T("Activity"), Value: use},
					{Name: w.T("Last active"), Value: kit.Since(w, curatorAt(skill.GetLastActive()))},
				}),
				kit.Part(th, w.T("Kept"), kit.Items(th, core.ToneInfo, kept...)),
			}
			if hold := held.GetLockHold(); skill.GetLocked() && hold != nil {
				tone := core.ToneGood
				if !hold.GetEnforced() {
					tone = core.ToneWarn
				}
				nodes = append(nodes, kit.Part(th, w.T("Lock"), kit.Items(th, tone, hold.GetText()), kit.Items(th, core.ToneInfo, hold.GetLimits()...),
					kit.Quiet(th, hold.GetWhy())))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(skill *curatorv1.Skill) []kit.Action {
			name := skill.GetName()
			archived := skill.GetState() == "archived"
			leave := off(!skill.GetEligible(), w.T("The curator leaves this skill alone."))
			history := kit.Action{Key: "h", Title: w.T("history"), Run: func() { f.show(curatorTabChanges, "", name, name) }}
			acts := []kit.Action{}
			if archived {
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("restore"), Main: true, Off: leave, Run: func() {
					change(func(ctx context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
						return client(conn).Restore(ctx, &curatorv1.SkillRequest{Profile: f.profile, Name: name, RequestId: uuid.NewString()})
					})
				}}, history)
			} else {
				history.Key, history.Main = "enter", true
				acts = append(acts, history)
			}
			pin := kit.Action{Key: "p", Title: w.T("pin"), Off: leave}
			if skill.GetPinned() {
				pin.Title = w.T("unpin")
			}
			pin.Run = func() {
				pinned := !skill.GetPinned()
				change(func(ctx context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
					return client(conn).Pin(ctx, &curatorv1.PinRequest{Profile: f.profile, Name: name, Pinned: pinned})
				})
			}
			lock := kit.Action{Key: "l", Title: w.T("lock")}
			if skill.GetLocked() {
				lock.Title = w.T("unlock")
			}
			lock.Run = func() {
				locked := !skill.GetLocked()
				change(func(ctx context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
					return client(conn).Lock(ctx, &curatorv1.LockRequest{Profile: f.profile, Name: name, Locked: locked})
				})
			}
			acts = append(acts, pin, lock)
			if !skill.GetTended() {
				acts = append(acts, kit.Action{Key: "a", Title: w.T("adopt"), Off: leave, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Let the curator manage %s?", name), Action: w.T("Adopt"), Close: close,
							About: w.T("The skill counts as one the agent wrote, so the curator marks it stale when nobody uses it and archives it later."),
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
									return client(conn).Adopt(ctx, &curatorv1.SkillRequest{Profile: f.profile, Name: name, RequestId: uuid.NewString()})
								})
								if err == nil {
									curatorTell(app, answer.GetMessage())
									f.state.Reload()
								}
								return err
							}})
					})
				}})
			}
			if !archived {
				acts = append(acts, kit.Action{Key: "d", Title: w.T("archive"), Danger: true,
					Off: cmp.Or(leave, off(skill.GetNeeded(), w.T("A scheduled job, a bundle or a setting loads this skill by name, so it stays."))),
					Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Archive %s?", name), Danger: true, Action: w.T("Archive"), Close: close,
								About: w.T("The agent stops loading the skill. Restore brings it back from the archive."),
								Run: func(ctx context.Context) error {
									answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
										return client(conn).Archive(ctx, &curatorv1.SkillRequest{Profile: f.profile, Name: name, RequestId: uuid.NewString()})
									})
									if err == nil {
										curatorTell(app, answer.GetMessage())
										f.state.Reload()
									}
									return err
								}})
						})
					}})
			}
			return append(acts, kit.Action{Key: "o", Title: w.T("open in skills"), Run: func() { nav.Open("skills", name) }})
		},
	})
})

// curatorClean shows which skills an archive of unused skills, or a delete of old archived skills, would take, and goes ahead once the
// user agrees.
func curatorClean(ctx context.Context, app *core.App, nav kit.Nav, w *lang.Language, f curatorFrame, purge bool, days int32) error {
	clean := func(ctx context.Context, dry bool) (*curatorv1.PruneResponse, error) {
		return core.Call(app, func(_ context.Context, conn core.Conn) (*curatorv1.PruneResponse, error) {
			client := curatorv1connect.NewCuratorServiceClient(conn)
			request := &curatorv1.PruneRequest{Profile: f.profile, Days: days, DryRun: dry, RequestId: uuid.NewString()}
			if purge {
				return client.Purge(ctx, request)
			}
			return client.Prune(ctx, request)
		})
	}
	preview, err := clean(ctx, true)
	if err != nil {
		return err
	}
	if len(preview.GetNames()) == 0 {
		curatorTell(app, cmp.Or(preview.GetMessage(), w.T("No skill matches.")))
		return nil
	}
	title := w.N(len(preview.GetNames()), "Archive %d unused skill?", "Archive %d unused skills?", len(preview.GetNames()))
	about, action := w.T("The agent stops loading them. Restore brings each one back from the archive."), w.T("Archive")
	if purge {
		title = w.N(len(preview.GetNames()), "Delete %d archived skill for good?", "Delete %d archived skills for good?", len(preview.GetNames()))
		about, action = w.T("Their files are deleted, and nothing brings them back."), w.T("Delete")
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: title, Detail: w.List(preview.GetNames()...), About: about, Action: action, Danger: true,
			Close: close,
			Run: func(ctx context.Context) error {
				answer, err := clean(ctx, false)
				if err == nil {
					curatorTell(app, answer.GetMessage())
					f.state.Reload()
				}
				return err
			}})
	})
	return nil
}

// curatorRunsTab lists the curator's runs, newest first, showing what each changed, and undoes the run the user picks.
var curatorRunsTab = m.Component(func(c *m.Ctx, f curatorFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	held := f.state.Value
	page := f.page
	page.Note = curatorNote(f, w.N(held.GetRuns(), "%d run in all", "%d runs in all", held.GetRuns()))
	page.Actions = curatorActions(w, f, f.state.Reload)
	kind := func(run *curatorv1.Run) string {
		switch {
		case run.GetPreview():
			return w.As("noun", "Preview")
		case run.GetUndone():
			return w.T("Undone run")
		}
		return w.As("noun", "Run")
	}
	return kit.Browse(kit.BrowseProps[*curatorv1.Run]{
		Page: page, ID: "curator-runs", Items: held.GetHistory(), Choose: f.choose,
		Empty: kit.EmptyProps{Loading: !f.state.Ready && f.state.Problem == "", Problem: f.state.Problem, Title: w.T("No runs yet"),
			About:  w.T("A run tidies the skills the agent wrote. Preview one first to see what it would change."),
			Action: &kit.Action{Title: w.T("Preview a run"), Run: f.preview, Off: off(held.GetRunning(), w.T("The curator is running already."))}},
		Row: func(run *curatorv1.Run) kit.Row {
			row := kit.Row{Key: run.GetId(), Title: kit.OneLine(cmp.Or(run.GetSummary(), kind(run))), Note: kit.Since(w, curatorAt(run.GetStarted())),
				Tone: core.ToneGood, Group: curatorDay(w, run.GetStarted()), Find: run.GetId()}
			switch {
			case run.GetFailure() != "":
				row.Tone, row.Badge = core.ToneError, w.T("failed")
			case run.GetUndone():
				row.Plain, row.Dim, row.Badge = true, true, w.T("undone")
			case run.GetPreview():
				row.Tone, row.Badge = core.ToneInfo, w.As("noun", "preview")
			}
			return row
		},
		Detail: func(run *curatorv1.Run) m.Node {
			took := ""
			if started, ended := curatorAt(run.GetStarted()), curatorAt(run.GetEnded()); !started.IsZero() && !ended.IsZero() {
				took = kit.Took(ended.Sub(started))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kind(run), run.GetSummary()),
				kit.Facts([]kit.Fact{
					{Name: w.As("noun", "Run"), Value: run.GetId(), Code: true},
					{Name: w.T("Started"), Value: curatorWhen(w, run.GetStarted())},
					{Name: w.T("Took"), Value: took},
					{Name: w.T("Snapshot"), Value: run.GetSnapshot(), Code: true},
					{Name: w.T("Undone"), Value: skillsYes(w, run.GetUndone())},
					{Name: w.T("Failed"), Value: run.GetFailure(), Tone: core.ToneError},
				}),
				kit.Part(th, w.T("What changed"), kit.Items(th, core.ToneInfo, curatorDid(w, run)...)),
				kit.Part(th, w.T("Merge pass"), kit.Prose(run.GetWords())),
			)
		},
		Actions: func(run *curatorv1.Run) []kit.Action {
			id, snapshot := run.GetId(), run.GetSnapshot()
			acts := []kit.Action{{Key: "u", Title: w.T("undo"), Danger: true,
				Off: off(run.GetPreview() || run.GetUndone(), w.T("A preview changes nothing, and an undone run has nothing left to undo.")),
				Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Undo this run?"), Detail: kit.OneLine(run.GetSummary()), Danger: true,
							Action: w.T("Undo"), Close: close, About: w.T("Every file change the run made is reverted."),
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
									return curatorv1connect.NewCuratorServiceClient(conn).Undo(ctx, &curatorv1.UndoRequest{Profile: f.profile, Id: id,
										RequestId: uuid.NewString()})
								})
								if err == nil {
									curatorTell(app, answer.GetMessage())
									f.state.Reload()
								}
								return err
							}})
					})
				}}}
			if snapshot != "" {
				acts = append(acts, kit.Action{Key: "o", Title: w.T("show the snapshot"), Main: true, Run: func() { f.show(curatorTabSnapshots, snapshot, "", id) }})
			}
			return append(acts, kit.Action{Key: "c", Title: w.T("copy ID"), Run: func() {
				clip.Copy(id)
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Curator"), Text: w.T("Copied %s.", id), Key: "curator-copy"})
			}})
		},
	})
})

// curatorActor words who made a change to a skill.
func curatorActor(w *lang.Language, actor string) string {
	switch actor {
	case "agent":
		return w.T("The agent")
	case "curator":
		return w.T("The curator")
	case "user":
		return w.T("You")
	}
	return actor
}

// curatorChangesTab lists the recorded changes to skills, newest first, and reverts the change the user picks.
var curatorChangesTab = m.Component(func(c *m.Ctx, f curatorFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	changes := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*curatorv1.ChangesResponse, error) {
		return curatorv1connect.NewCuratorServiceClient(conn).Changes(ctx, &curatorv1.ChangesRequest{Profile: f.profile, Skill: f.skill})
	}, []string{"skills"}, f.profile, f.skill)
	page := f.page
	kept := ""
	if f.skill != "" {
		kept = w.T("changes to %s", f.skill)
	}
	page.Note = curatorNote(f, kept)
	every := func() { f.show(curatorTabChanges, "", "", "") }
	var own []kit.Action
	if f.skill != "" {
		own = append(own, kit.Action{Key: "a", Title: w.T("all skills"), Run: every})
	}
	page.Actions = curatorActions(w, f, func() {
		changes.Reload()
		f.state.Reload()
	}, own...)
	empty := kit.EmptyProps{Loading: !changes.Ready && changes.Problem == "", Problem: changes.Problem, Title: w.T("No changes yet"),
		About: w.T("Each change the agent, the curator or you make to a skill shows here, and each can be reverted.")}
	switch {
	case !f.state.Value.GetLogged() && f.state.Ready:
		empty.About = w.T("The history of skill changes is off, so no change is kept. Turn it on to see each change here and revert it.")
		empty.Action = &kit.Action{Title: w.T("Keep a history of skill changes"), Run: func() { nav.Setting("skills.ledger") }}
	case f.skill != "":
		empty.Action = &kit.Action{Title: w.T("Show the changes to every skill"), Run: every}
	}
	if f.skill != "" {
		empty.Title = w.T("No changes to %s yet", f.skill)
	}
	return kit.Browse(kit.BrowseProps[*curatorv1.Change]{
		Page: page, ID: "curator-changes", Items: changes.Value.GetChanges(), Choose: f.choose, Empty: empty,
		Row: func(entry *curatorv1.Change) kit.Row {
			title := entry.GetSkill()
			if entry.GetInto() != "" {
				title = w.T("%s into %s", entry.GetSkill(), entry.GetInto())
			}
			return kit.Row{Key: entry.GetId(), Title: title, Note: curatorActor(w, entry.GetActor()) + " · " + entry.GetAction(),
				Badge: kit.Since(w, curatorAt(entry.GetWhen())), Plain: true, Group: curatorDay(w, entry.GetWhen()), Find: entry.GetId()}
		},
		Detail: func(entry *curatorv1.Change) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, entry.GetSkill(), curatorActor(w, entry.GetActor())+" · "+entry.GetAction()),
				kit.Facts([]kit.Fact{
					{Name: w.As("noun", "Change"), Value: entry.GetId(), Code: true},
					{Name: w.T("When"), Value: curatorWhen(w, entry.GetWhen())},
					{Name: w.T("Who"), Value: curatorActor(w, entry.GetActor())},
					{Name: w.T("What"), Value: entry.GetAction()},
					{Name: w.T("Into"), Value: entry.GetInto()},
					{Name: w.T("Files"), Value: w.T("%d before, %d after", entry.GetBefore(), entry.GetAfter())},
				}),
			)
		},
		Actions: func(entry *curatorv1.Change) []kit.Action {
			id, skill := entry.GetId(), entry.GetSkill()
			return []kit.Action{
				{Key: "u", Title: w.T("revert"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Revert this change to %s?", skill), Danger: true, Action: w.T("Revert"), Close: close,
							About: w.T("The skill's files go back to how they were before the change."),
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
									return curatorv1connect.NewCuratorServiceClient(conn).Revert(ctx, &curatorv1.RevertRequest{Profile: f.profile, Id: id,
										RequestId: uuid.NewString()})
								})
								if err == nil {
									curatorTell(app, answer.GetMessage())
									changes.Reload()
									f.state.Reload()
								}
								return err
							}})
					})
				}},
				{Key: "o", Title: w.T("open in skills"), Run: func() { nav.Open("skills", skill) }},
				{Key: "c", Title: w.T("copy ID"), Run: func() {
					clip.Copy(id)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Curator"), Text: w.T("Copied %s.", id), Key: "curator-copy"})
				}},
			}
		},
	})
})

// curatorCompared is how a snapshot differs from the snapshot after it, or from the current skills.
type curatorCompared struct {
	id   string
	diff *curatorv1.SnapshotDiffResponse
}

// curatorSnapshotsTab lists the snapshots of the skills folder, newest first, shows what changed since each, and restores, takes and
// deletes them.
var curatorSnapshotsTab = m.Component(func(c *m.Ctx, f curatorFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	snapshots := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*curatorv1.SnapshotsResponse, error) {
		return curatorv1connect.NewCuratorServiceClient(conn).Snapshots(ctx, &curatorv1.SnapshotsRequest{Profile: f.profile})
	}, []string{"skills"}, f.profile)
	chosen, setChosen := m.UseState(c, f.choose)
	asked := m.UseDebounce(c, chosen, 200*time.Millisecond)
	compared := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (curatorCompared, error) {
		if asked == "" {
			return curatorCompared{}, nil
		}
		answer, err := curatorv1connect.NewCuratorServiceClient(conn).SnapshotDiff(ctx, &curatorv1.SnapshotRequest{Profile: f.profile, Id: asked})
		return curatorCompared{id: asked, diff: answer}, err
	}, []string{"skills"}, f.profile, asked)
	reload := func() {
		snapshots.Reload()
		compared.Reload()
		f.state.Reload()
	}
	take := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Take a snapshot"), Hint: w.T("Before I reorganize my skills"), Action: w.T("Take"), Close: close,
				About: w.T("A snapshot keeps a copy of the skills folder, so you can restore every skill or one skill from it later. A note helps you find it again."),
				Submit: func(ctx context.Context, reason string) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
						return curatorv1connect.NewCuratorServiceClient(conn).TakeSnapshot(ctx, &curatorv1.TakeSnapshotRequest{Profile: f.profile,
							Reason: strings.TrimSpace(reason), RequestId: uuid.NewString()})
					})
					if err == nil {
						curatorTell(app, answer.GetMessage())
						reload()
					}
					return err
				}})
		})
	}
	listed := snapshots.Value
	kept := w.T("snapshots before runs are off")
	if listed.GetEnabled() {
		kept = w.N(listed.GetKeep(), "keeps %d snapshot from before runs", "keeps %d snapshots from before runs", listed.GetKeep())
	}
	page := f.page
	page.Note = curatorNote(f, kept)
	page.Actions = curatorActions(w, f, reload, kit.Action{Key: "n", Title: w.T("take a snapshot"), Run: take})
	return kit.Browse(kit.BrowseProps[*curatorv1.Snapshot]{
		Page: page, ID: "curator-snapshots", Items: listed.GetSnapshots(), Choose: f.choose,
		Chosen: func(snapshot *curatorv1.Snapshot) { setChosen(snapshot.GetId()) },
		Empty: kit.EmptyProps{Loading: !snapshots.Ready && snapshots.Problem == "", Problem: snapshots.Problem, Title: w.T("No snapshots yet"),
			About:  w.T("A snapshot keeps a copy of the skills folder, so every skill or one skill can go back to it."),
			Action: &kit.Action{Title: w.T("Take a snapshot"), Run: take}},
		Row: func(snapshot *curatorv1.Snapshot) kit.Row {
			return kit.Row{Key: snapshot.GetId(), Title: kit.OneLine(cmp.Or(snapshot.GetReason(), w.T("Snapshot"))),
				Note:  w.N(snapshot.GetSkillFiles(), "%d skill", "%d skills", snapshot.GetSkillFiles()) + ", " + w.Size(float64(snapshot.GetBytes())),
				Badge: kit.Since(w, curatorAt(snapshot.GetCreated())), Plain: true, Find: snapshot.GetId() + " " + snapshot.GetRun()}
		},
		Detail: func(snapshot *curatorv1.Snapshot) m.Node {
			nodes := []m.Node{
				kit.Heading(th, kit.OneLine(cmp.Or(snapshot.GetReason(), w.T("Snapshot"))), curatorWhen(w, snapshot.GetCreated())),
				kit.Facts([]kit.Fact{
					{Name: w.T("Snapshot"), Value: snapshot.GetId(), Code: true},
					{Name: w.T("Skills"), Value: w.Number(snapshot.GetSkillFiles())},
					{Name: w.T("Size"), Value: w.Size(float64(snapshot.GetBytes()))},
					{Name: w.T("Taken before run"), Value: snapshot.GetRun(), Code: true},
				}),
			}
			found := compared.Value
			switch {
			case found.id != snapshot.GetId() && compared.Problem != "" && !compared.Loading:
				nodes = append(nodes, m.Text(compared.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
			case found.id != snapshot.GetId():
				nodes = append(nodes, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Comparing")}))
			default:
				against := w.T("Compared with the current skills.")
				if other := found.diff.GetAgainst(); other != "" {
					against = w.T("Compared with the next snapshot, %s.", other)
				}
				var files []m.Node
				for _, file := range found.diff.GetChanges() {
					files = append(files, m.Text(file.GetPath()+"  "+file.GetKind(), kit.Line().FGColor(th.FGSecondary)).Key("path:"+file.GetPath()))
					if file.GetDiff() != "" {
						files = append(files, m.DiffView(m.DiffViewProps{Unified: file.GetDiff(), FileName: file.GetPath(), WordDiff: true,
							Style: m.NewStyle().WPct(100)}).Key("diff:"+file.GetPath()))
					}
				}
				// A snapshot that still matches the skills gets one line that says that. Any other snapshot lists the skills and files that changed.
				if len(files) == 0 && len(found.diff.GetSkills()) == 0 {
					nodes = append(nodes, kit.Part(th, w.T("Changes since"), kit.Quiet(th, against+" "+w.T("Nothing changed since."))))
					break
				}
				nodes = append(nodes,
					kit.Part(th, w.T("Changed skills"), kit.Quiet(th, against), kit.Items(th, core.ToneInfo, found.diff.GetSkills()...)),
					kit.Part(th, w.T("Changed files"), files...))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(snapshot *curatorv1.Snapshot) []kit.Action {
			id := snapshot.GetId()
			var folders []string
			if compared.Value.id == id {
				folders = compared.Value.diff.GetSkills()
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("restore"), Main: true, Run: func() { curatorRestore(app, nav, w, f, id, folders, reload) }},
				{Key: "d", Title: w.T("delete"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete this snapshot?"), Detail: kit.OneLine(cmp.Or(snapshot.GetReason(), id)), Danger: true, Action: w.T("Delete"), Close: close,
							About: w.T("The skills it kept can no longer be restored from it."),
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
									return curatorv1connect.NewCuratorServiceClient(conn).RemoveSnapshot(ctx, &curatorv1.RemoveSnapshotRequest{Profile: f.profile,
										Id: id, RequestId: uuid.NewString()})
								})
								if err == nil {
									curatorTell(app, answer.GetMessage())
									reload()
								}
								return err
							}})
					})
				}},
			}
		},
	})
})

// curatorRestore asks whether to restore every skill or one skill folder from a snapshot, and restores it once the user agrees.
func curatorRestore(app *core.App, nav kit.Nav, w *lang.Language, f curatorFrame, id string, folders []string, done func()) {
	confirm := func(folder string) {
		title, about := w.T("Restore every skill from this snapshot?"), w.T("Every skill goes back to how the snapshot kept it, and changes made since are lost.")
		if folder != "" {
			title, about = w.T("Restore %s from this snapshot?", folder), w.T("The skill goes back to how the snapshot kept it, and changes made to it since are lost.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, Detail: id, About: about, Danger: true, Action: w.T("Restore"), Close: close,
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*curatorv1.ChangeResponse, error) {
						return curatorv1connect.NewCuratorServiceClient(conn).RestoreSnapshot(ctx, &curatorv1.RestoreSnapshotRequest{Profile: f.profile,
							Id: id, Folder: folder, RequestId: uuid.NewString()})
					})
					if err == nil {
						curatorTell(app, answer.GetMessage())
						done()
					}
					return err
				}})
		})
	}
	if len(folders) == 0 {
		confirm("")
		return
	}
	const every = "\x00every"
	options := []kit.Option{{Value: every, Title: w.T("Every skill")}}
	for _, folder := range folders {
		options = append(options, kit.Option{Value: folder, Title: folder, Group: w.T("One skill that changed since")})
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("What to restore"), Options: options, Current: every, Close: close,
			Submit: func(_ context.Context, folder string) error {
				confirm(strings.TrimPrefix(folder, every))
				return nil
			}})
	})
}
