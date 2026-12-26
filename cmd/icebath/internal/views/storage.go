package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// The settings of pruning at startup: whether it runs, how long a session stays unused before it goes, how often it runs again
// while the server runs, and when low-disk reminders may reappear.
const (
	storagePrune     = "sessions.auto_prune"
	storageRetention = "sessions.retention_days"
	storageInterval  = "sessions.min_interval_hours"
	storagePruneAsk  = "sessions.auto_prune_ask_after"
)

// storageView shows the session store: its contents, cleaning it up, exporting and importing sessions, repairing it, and discarding
// the turns a crash cut off.
func storageView() View {
	return View{
		Target: "storage", Also: []string{"discard", "repair"}, Title: "Session storage",
		About: "Clean up, export, import and repair the profile's sessions", Group: GroupSystem,
		Words:  "sessions database store prune delete archive export import backup restore repair optimize rebuild index journal discard",
		Render: func(open Open) m.Node { return storagePage(open) },
	}
}

// storageAsked is the request an argument to /storage, /discard or /repair makes to the view.
type storageAsked struct {
	// profile is the profile an "@profile" prefix names
	profile string
	// tab is the tab the view opens on, and verb the /storage verb or the /repair job to start with
	tab, verb string
	// words are the words after the verb
	words []string
}

// storageParse reads the command name and argument to /storage ("[@profile] verb ..."), /repair ("routing|titles [apply]"), or
// /discard ("[id...]").
func storageParse(name, argument string) storageAsked {
	words := strings.Fields(argument)
	asked := storageAsked{tab: "store"}
	switch strings.ToLower(strings.TrimPrefix(name, "/")) {
	case "discard":
		asked.tab = "lost"
	case "repair":
		asked.tab = "repair"
	}
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) == 0 {
		return asked
	}
	if asked.tab == "lost" {
		asked.words = words
		return asked
	}
	verb := strings.ToLower(words[0])
	asked.verb, asked.words = verb, words[1:]
	switch verb {
	case "stats", "help":
	case "delete", "archive", "empty", "prune":
		asked.tab = "clean"
	case "export", "restore":
		asked.tab = "move"
	case "import":
		asked.tab = "import"
	case "optimize", "rebuild", "check", "repair", "rescue", "journal", "refresh", "prompts", "markers", "retitle", "routing", "titles":
		asked.tab = "repair"
	default:
		asked.tab, asked.verb, asked.words = "lost", "", words
	}
	return asked
}

// storageAt returns the time in a timestamp, and the zero time when at is nil.
func storageAt(at *timestamppb.Timestamp) time.Time {
	return kit.At(at)
}

// storageWhen says the date and time in a timestamp, and nothing when at is nil.
func storageWhen(w *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return w.When(kit.At(at))
}

// storageProps are the inputs to each of the view's tabs.
type storageProps struct {
	// page is the frame every tab shares, with the tabs and the view's own actions
	page kit.PageProps
	// asked is the view's parsed argument, and profile is the profile to work on, where empty means the window's profile
	asked   storageAsked
	profile string
	// stats are the store's counts, size and health, as last read
	stats kit.Load[*sessionsv1.StatsResponse]
	// notices are the store's one-time notices to this window
	notices []string
	// onTab switches to another tab
	onTab func(id string)
}

// storagePage reads the store's statistics and its one-time notices, and draws the tab the user is on.
var storagePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	link := kit.UseLink(c)
	parsed := m.UseMemo(c, func() storageAsked { return storageParse(open.Name, open.Argument) }, open.Name, open.Argument)
	tab, setTab := m.UseState(c, parsed.tab)
	// first says the user has not switched tabs yet, so the tab the argument opened still acts on what the argument asks for.
	first, setFirst := m.UseState(c, true)
	asked := parsed
	if !first {
		asked = storageAsked{profile: parsed.profile, tab: tab}
	}
	onTab := func(id string) {
		setFirst(false)
		setTab(id)
	}
	stats := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.StatsResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Stats(ctx, &sessionsv1.StatsRequest{Profile: asked.profile})
	}, nil, asked.profile)
	notices, setNotices := m.UseState(c, []string(nil))
	m.UseEffect(c, func() m.Cleanup {
		if link.Phase != core.Connected {
			setNotices(nil)
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			conn, err := app.Conn()
			var told *sessionsv1.NoticesResponse
			if err == nil {
				told, err = sessionsv1connect.NewSessionServiceClient(conn).Notices(ctx, &sessionsv1.NoticesRequest{Profile: asked.profile,
					RequestId: uuid.NewString()})
			}
			if err == nil && ctx.Err() == nil {
				setNotices(told.GetNotices())
			}
		}()
		return cancel
	}, link.Phase, link.Epoch, asked.profile)

	title := w.T("Session storage")
	note := ""
	if asked.profile != "" {
		note = w.T("Profile %s", asked.profile)
	}
	props := storageProps{asked: asked, profile: asked.profile, stats: stats, notices: notices, onTab: onTab,
		page: kit.PageProps{
			Title: title, Close: open.Close, Tab: tab, OnTab: onTab, Note: note,
			Tabs: []kit.Tab{
				{ID: "store", Title: w.T("Overview")},
				{ID: "clean", Title: w.As("noun", "Clean up")},
				{ID: "move", Title: w.As("noun", "Export")},
				{ID: "import", Title: w.As("noun", "Import")},
				{ID: "repair", Title: w.As("noun", "Repair")},
				{ID: "lost", Title: w.T("Interrupted")},
			},
			Actions: []kit.Action{
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("sessions") }},
			},
		}}
	switch tab {
	case "clean":
		return storageClean(props)
	case "move":
		return storageMove(props)
	case "import":
		return storageImport(props)
	case "repair":
		return storageRepair(props)
	case "lost":
		return storageLost(props)
	}
	return storageStore(props)
})

// storageStore draws the store's contents and how it is doing: its counts, size, place, health, search index and abilities, and the
// notices it has for this window.
var storageStore = m.Component(func(c *m.Ctx, p storageProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	stats := p.stats
	page := p.page
	page.Busy = stats.Loading && stats.Ready
	page.Actions = append(page.Actions, kit.Action{Key: "R", Title: w.T("refresh"), Run: stats.Reload},
		kit.Action{Title: w.T("pruning at startup"), Run: func() { nav.Open("autoprune", "") }})
	if !stats.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: stats.Problem == "", Problem: stats.Problem}))
	}
	held := stats.Value
	health := held.GetHealth()
	state, tone := w.T("Healthy"), core.ToneGood
	if health.GetStatus() != "" && health.GetStatus() != "ok" {
		state, tone = cmp.Or(health.GetDetail(), health.GetStatus()), core.ToneError
	}
	if health.GetState() == "corrupt" {
		state, tone = cmp.Or(health.GetDetail(), w.T("Damaged")), core.ToneError
	}
	var indexing m.Node
	if index := held.GetIndexing(); index.GetTotal() > 0 {
		indexing = m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)},
			m.Text(w.T("Search index"), kit.Line().W(sizeName).FGColor(th.FG)),
			sizeShare(th, float64(index.GetIndexed())/float64(index.GetTotal()), sizeWidth),
			m.Text(w.T("%d%% rebuilt", index.GetPercent()), kit.Line().Flex(1).MinW(0).FGColor(th.FGSecondary)))
	}
	warnings := make([]string, 0, 3)
	if held.GetRebuild().GetPending() {
		warnings = append(warnings, w.T("The search index rebuild has not finished. It resumes once no other program has the store open."))
	}
	if held.GetSearchTeardownPending() {
		warnings = append(warnings, w.T("Old search tables wait to be cleaned up. Rebuild the search index to finish."))
	}
	if held.GetSearchTablesUnknown() {
		warnings = append(warnings, w.T("The search index tables could not be read."))
	}
	total := int64(0)
	for _, source := range held.GetSources() {
		total += source.GetSessions()
	}
	sources := make([]m.Node, 0, len(held.GetSources()))
	for _, source := range held.GetSources() {
		sources = append(sources, sizeBar(th, "source:"+source.GetSource(), cmp.Or(source.GetSource(), w.T("Unknown")),
			float64(source.GetSessions())/float64(max(total, 1)), w.N(source.GetSessions(), "%d session", "%d sessions", source.GetSessions())))
	}
	free := ""
	if pages, size := held.GetFreelistCount(), held.GetPageSize(); pages > 0 && size > 0 {
		free = w.Size(float64(pages * size))
	}
	file := []kit.Fact{
		{Name: w.T("Blocks"), Value: storageNumber(w, held.GetPageCount())},
		{Name: w.T("Block size"), Value: storageBytes(w, held.GetPageSize())},
		{Name: w.T("Free inside the file"), Value: free},
		{Name: w.T("Data"), Value: storageBytes(w, held.GetLogicalSizeBytes())},
		{Name: w.T("Write-ahead log"), Value: storageBytes(w, held.GetWalSizeBytes())},
	}
	able := held.GetCapabilities()
	abilities := make([]string, 0, 10)
	for _, ability := range []struct {
		has  bool
		said string
	}{
		{able.GetFullText(), w.T("Searches whole words")},
		{able.GetSubstring(), w.T("Searches any part of a word")},
		{able.GetCrossProcess(), w.T("Several programs on this computer use it at once")},
		{able.GetRemote(), w.T("It lives on another computer")},
		{able.GetReopen(), w.T("Keeps its writes when it opens again")},
		{able.GetClaims(), w.T("Gives each piece of work to one program at a time")},
		{able.GetFences(), w.T("Refuses writes from a turn that is out of date")},
		{able.GetAdmissions(), w.T("Keeps every message in order until its turn ran")},
		{able.GetReceipts(), w.T("Does a change sent twice only once")},
		{able.GetAdmin(), w.T("Can be checked, repaired, compacted and backed up")},
	} {
		if ability.has {
			abilities = append(abilities, ability.said)
		}
	}
	return kit.Page(page, kit.Scroll("storage",
		kit.Items(th, core.ToneWarn, p.notices...),
		kit.FactsWide([]kit.Fact{
			{Name: w.T("Profile"), Value: held.GetProfile()},
			{Name: w.T("Sessions"), Value: w.Number(held.GetSessions())},
			{Name: w.T("Messages"), Value: w.Number(held.GetMessages())},
			{Name: w.T("Size of the store"), Value: w.Size(float64(held.GetBytes()))},
			{Name: w.T("Health"), Value: state, Tone: tone},
			{Name: w.T("Journal mode"), Value: held.GetJournalMode(), Code: true},
			{Name: w.T("File"), Value: kit.Tilde(held.GetPath()), Code: true},
			{Name: w.T("Exports go to"), Value: kit.Tilde(held.GetExports()), Code: true},
		}, sizeName),
		indexing,
		kit.Items(th, core.ToneWarn, warnings...),
		kit.Part(th, w.T("Sessions by source"), sizeRows(sources)),
		kit.Part(th, w.T("Database file"), storageFacts(file, sizeName)),
		kit.Part(th, w.T("Store capabilities"), kit.Items(th, core.ToneGood, abilities...)),
		kit.Buttons("storage-go",
			kit.Action{Title: w.T("Clean up"), Main: true, Run: func() { p.onTab("clean") }},
			kit.Action{Title: w.T("Export and restore"), Run: func() { p.onTab("move") }},
			kit.Action{Title: w.T("Import from other agents"), Run: func() { p.onTab("import") }},
			kit.Action{Title: w.T("Repair"), Run: func() { p.onTab("repair") }},
			kit.Action{Title: w.T("Pruning at startup"), Run: func() { nav.Open("autoprune", "") }},
		),
	))
})

// storageFacts draws facts as a sheet with its name column at least width cells wide, and nothing when not one of them has a value,
// so the part with them is left out.
func storageFacts(facts []kit.Fact, width int) m.Node {
	for _, fact := range facts {
		if strings.TrimSpace(fact.Value) != "" {
			return kit.FactsWide(facts, width)
		}
	}
	return nil
}

// storageNumber says a count, and nothing when n is zero or less.
func storageNumber(w *lang.Language, n int64) string {
	if n <= 0 {
		return ""
	}
	return w.Number(n)
}

// storageBytes says a size, and nothing when n is zero or less.
func storageBytes(w *lang.Language, n int64) string {
	if n <= 0 {
		return ""
	}
	return w.Size(float64(n))
}

// storageMaintain runs a store task and passes each line it tells to tell. It returns the message that ended the task, and ErrCut when
// the stream ended before it.
func storageMaintain(ctx context.Context, conn core.Conn, request *sessionsv1.MaintainRequest, tell func(string)) (*sessionsv1.MaintainResponse,
	error) {
	stream, err := sessionsv1connect.NewSessionServiceClient(conn).Maintain(ctx, request)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	for {
		answer, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return nil, icebath.ErrCut
		}
		if err != nil {
			return nil, err
		}
		if answer.GetDone() {
			return answer, nil
		}
		if line := answer.GetLine(); line != "" {
			tell(line)
		}
	}
}

// storageJob is one store task the view runs: what it is called, what it asks the store for, and how it is checked first.
type storageJob struct {
	// title says what the task does
	title string
	// request is the task as it runs for real
	request *sessionsv1.MaintainRequest
	// check runs the task as a dry run first, and then asks whether to make the changes it found, with ask as the question, about
	// saying what the changes do and action labelling the button that makes them
	check              bool
	ask, about, action string
	// danger marks changes that delete something
	danger bool
	// done hears that the task ended well
	done func()
}

// storageRun runs a store task in a dialog that shows what it tells. A task with a check runs as a dry run first and, when it found
// something to change, asks once the user closes it whether to make the changes. A task other programs hold back asks whether to run
// it anyway.
func storageRun(nav kit.Nav, w *lang.Language, job storageJob) {
	request := job.request
	if job.check {
		dry := proto.CloneOf(request)
		dry.DryRun = true
		storageTask(nav, w, job.title, dry, func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: job.ask, About: job.about, Action: job.action, Danger: job.danger, Close: close,
					Run: func(context.Context) error {
						storageTask(nav, w, job.title, request, nil, job.done)
						return nil
					}})
			})
		}, nil)
		return
	}
	storageTask(nav, w, job.title, request, nil, job.done)
}

// storageTask runs a store task in a dialog. found hears, once the user closes the dialog, that a dry run found something to change,
// and done hears that the task ended well.
func storageTask(nav kit.Nav, w *lang.Language, title string, request *sessionsv1.MaintainRequest, found, done func()) {
	var changes atomic.Bool
	nav.Ask(func(close func()) m.Node {
		return kit.Task(kit.TaskProps{Title: title, Done: done,
			Close: func() {
				close()
				if changes.Load() && found != nil {
					found()
				}
			},
			Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
				final, err := storageMaintain(ctx, conn, request, tell)
				if err != nil {
					return "", err
				}
				if final.GetHeld() && !request.GetForce() {
					forced := proto.CloneOf(request)
					forced.Force = true
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Run it anyway?"), Detail: final.GetLine(), Action: w.T("Run anyway"),
							Danger: true, Close: close,
							About: w.T("Other icebath programs have the session store open. Running the task anyway may make them fail until they open it again."),
							Run: func(context.Context) error {
								storageTask(nav, w, title, forced, found, done)
								return nil
							}})
					})
				}
				if final.GetFailed() {
					return "", errors.New(cmp.Or(final.GetLine(), w.T("The task failed.")))
				}
				changes.Store(request.GetDryRun() && !final.GetUnneeded())
				return final.GetLine(), nil
			},
		})
	})
}

// storageConditionsProps are the inputs to the form that builds a session filter from its conditions.
type storageConditionsProps struct {
	// profile is the profile the filter is for, and use what it is for
	profile string
	use     sessionsv1.FilterUse
	// title, about and action are what the form says
	title, about, action string
	// extra are fields the form asks for after the conditions, and prefill is the starting text of each condition by key, instead of
	// the server's value
	extra   []kit.Field
	prefill map[string]string
	// submit takes the filter the conditions make and the values of the extra fields
	submit func(ctx context.Context, filter *sessionsv1.ParseFilterResponse, values map[string]string) error
	// close closes the form
	close func()
}

// storageConditions asks for the conditions the server lists for one use of a session filter, reads what the user wrote into a
// filter, and says every problem with it at once.
var storageConditions = m.Component(func(c *m.Ctx, p storageConditionsProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.ConditionsResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Conditions(ctx, &sessionsv1.ConditionsRequest{Profile: p.profile, Use: p.use})
	}, nil, p.profile, p.use)
	if !listed.Ready {
		var body m.Node = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
		if listed.Problem != "" {
			body = m.Text(listed.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
		}
		return m.Dialog(m.DialogProps{Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 64), OnClose: p.close}, body)
	}
	conditions := listed.Value.GetConditions()
	fields := make([]kit.Field, 0, len(conditions)+len(p.extra))
	for _, condition := range conditions {
		field := storageField(w, condition)
		if value, ok := p.prefill[condition.GetKey()]; ok {
			field.Value = value
			if field.Kind == kit.FieldToggle {
				field.Value = strconv.FormatBool(storageTruthy(value))
			}
		}
		fields = append(fields, field)
	}
	fields = append(fields, p.extra...)
	return kit.Form(kit.FormProps{
		Title: p.title, About: p.about, Action: p.action, Fields: fields, Close: p.close,
		Submit: func(ctx context.Context, values map[string]string) error {
			wanted := map[string]string{}
			for _, condition := range conditions {
				if value, ok := storageValue(condition, values["condition:"+condition.GetKey()]); ok {
					wanted[condition.GetKey()] = value
				}
			}
			zone := time.Now().Location().String()
			if zone == "Local" {
				zone = ""
			}
			parsed, err := core.Call(app, func(_ context.Context, conn core.Conn) (*sessionsv1.ParseFilterResponse, error) {
				return sessionsv1connect.NewSessionServiceClient(conn).ParseFilter(ctx, &sessionsv1.ParseFilterRequest{Profile: p.profile,
					Values: wanted, Use: p.use, Base: app.Folder, Zone: zone})
			})
			if err != nil {
				return err
			}
			if problems := parsed.GetProblems(); len(problems) > 0 {
				titles := map[string]string{}
				for _, condition := range conditions {
					titles[condition.GetKey()] = cmp.Or(condition.GetTitle(), condition.GetKey())
				}
				lines := make([]string, 0, len(problems))
				for _, problem := range problems {
					if title := titles[problem.GetKey()]; title != "" {
						lines = append(lines, w.T("%s: %s", title, problem.GetError()))
						continue
					}
					lines = append(lines, problem.GetError())
				}
				return errors.New(strings.Join(lines, "\n"))
			}
			return p.submit(ctx, parsed, values)
		},
	})
})

// storageField returns the form field for one filter condition: a switch, a choice, or text with a hint about what the condition takes.
func storageField(w *lang.Language, condition *sessionsv1.Condition) kit.Field {
	help := condition.GetHelp()
	if unit := condition.GetUnit(); unit != "" {
		help = strings.TrimSpace(help + " " + w.T("In %s.", unit))
	}
	field := kit.Field{Key: "condition:" + condition.GetKey(), Label: cmp.Or(condition.GetTitle(), condition.GetKey()), Help: help,
		Value: condition.GetValue()}
	switch condition.GetKind() {
	case sessionsv1.ConditionKind_CONDITION_KIND_SWITCH:
		field.Kind = kit.FieldToggle
		field.Value = strconv.FormatBool(storageTruthy(condition.GetValue()))
	case sessionsv1.ConditionKind_CONDITION_KIND_CHOICE:
		field.Kind = kit.FieldChoice
		field.Options = []kit.Option{{Value: "", Title: w.T("Any")}}
		for _, choice := range condition.GetChoices() {
			field.Options = append(field.Options, kit.Option{Value: choice.GetValue(), Title: cmp.Or(choice.GetTitle(), choice.GetValue()),
				About: choice.GetHelp()})
		}
	case sessionsv1.ConditionKind_CONDITION_KIND_TIME:
		field.Hint = w.T("30, 5h, 2w or 2026-05-01")
	case sessionsv1.ConditionKind_CONDITION_KIND_RANGE:
		field.Hint = w.T("10, 10-200, 10+ or -200")
	case sessionsv1.ConditionKind_CONDITION_KIND_AMOUNT:
		field.Hint = w.T("0.50, 0.50-2, 1+ or -2")
	case sessionsv1.ConditionKind_CONDITION_KIND_FOLDER:
		field.Hint = "~/code/site"
	}
	return field
}

// storageValue returns the text a condition takes from its field's value, and whether the condition is set at all. A switch that is
// off is left out, unless it started on: then it is set to off, which turns it off for good.
func storageValue(condition *sessionsv1.Condition, value string) (string, bool) {
	if condition.GetKind() == sessionsv1.ConditionKind_CONDITION_KIND_SWITCH {
		switch {
		case value == "true":
			return "true", true
		case storageTruthy(condition.GetValue()):
			return "false", true
		}
		return "", false
	}
	value = strings.TrimSpace(value)
	return value, value != ""
}

// storageTruthy reports whether the text of a switch says on, by the same rules ParseFilter uses.
func storageTruthy(text string) bool {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

// storageMatchesProps are the inputs to the preview of the sessions a change affects.
type storageMatchesProps struct {
	// title asks whether to go ahead, summary says which sessions the filter matched, and notes say what was left out and why
	title, summary string
	notes          []string
	// sessions are the sessions the change applies to
	sessions []*sessionsv1.Session
	// about says what the change does, action labels the button that makes it, and danger marks a change that deletes
	about, action string
	danger        bool
	// run makes the change, and close closes the dialog
	run   func(ctx context.Context) error
	close func()
}

// storageMatches shows the sessions a change applies to before it is made, and makes it once the user goes ahead.
var storageMatches = m.Component(func(c *m.Ctx, p storageMatchesProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	mountCtx := viewMountContext(c)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	proceed := func() {
		if busy {
			return
		}
		ctx := mountCtx()
		setBusy(true)
		setProblem("")
		go func() {
			err := p.run(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			p.close()
		}()
	}
	rows := make([]m.Node, 0, len(p.sessions)+1)
	for n, session := range p.sessions {
		rows = append(rows, m.Row(m.Props{Key: "match:" + strconv.Itoa(n) + session.GetId(), Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)},
			m.Text(kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview(), w.T("Untitled"))), kit.Line().Flex(1).MinW(8).FGColor(th.FG)),
			m.Text(w.N(session.GetMessages(), "%d message", "%d messages", session.GetMessages()), kit.Line().FGColor(th.FGSecondary)),
			m.Text(kit.Since(w, storageAt(session.GetUpdated())), kit.Line().W(16).FGColor(th.FGSecondary)),
		))
	}
	role := m.RolePrimary
	if p.danger {
		role = m.RoleDanger
	}
	body := []m.Node{kit.Quiet(th, p.summary), kit.Items(th, core.ToneInfo, p.notes...)}
	if len(rows) > 0 {
		body = append(body, m.ScrollView(m.ScrollViewProps{ID: "matches", Focusable: true, Style: m.NewStyle().WPct(100).MaxH(max(4, win.H-20))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)))
	}
	body = append(body, kit.Quiet(th, p.about))
	if problem != "" {
		body = append(body, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 96), Role: role, OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "matches-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, AutoFocus: p.danger, OnClick: p.close}),
			m.Button(m.ButtonProps{ID: "matches-yes", Label: p.action, Variant: m.ButtonSolid, Role: role, Compact: true, AutoFocus: !p.danger,
				Loading: busy, OnClick: proceed}),
		),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, body...))
})

// autopruneView is the view of pruning at startup: whether the server deletes sessions unused for a while each time it starts.
func autopruneView() View {
	return View{
		Target: "autoprune", Title: "Pruning at startup", About: "Delete sessions unused for a while each time the server starts",
		Group: GroupSystem, Words: "auto prune cleanup retention old sessions disk space startup",
		Render: func(open Open) m.Node { return autoprunePage(open) },
	}
}

// autoprunePage says whether the server prunes old sessions at startup, after how long a session goes, and how many would qualify
// now, and turns it on or off or snoozes low-disk reminders.
var autoprunePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	changed := aliasSettings(c, storagePrune, storageRetention, storageInterval, storagePruneAsk)
	settings := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (map[string]*configv1.Setting, error) {
		service := configv1connect.NewConfigServiceClient(conn)
		read := map[string]*configv1.Setting{}
		for _, key := range []string{storagePrune, storageRetention, storageInterval, storagePruneAsk} {
			answer, err := service.Get(ctx, &configv1.GetRequest{Key: key})
			if err != nil {
				return nil, err
			}
			read[key] = answer.GetSetting()
		}
		return read, nil
	}, nil, changed)
	estimate := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.PruneResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Prune(ctx, &sessionsv1.PruneRequest{Filter: &sessionsv1.Filter{}, DryRun: true,
			Estimate: true})
	}, nil, changed)
	stats := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.StatsResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Stats(ctx, &sessionsv1.StatsRequest{})
	}, nil, changed)
	acted := m.UseRef(c, false)

	prune := settings.Value[storagePrune]
	on := storageTruthy(prune.GetValue())
	reread := func() {
		settings.Reload()
		estimate.Reload()
		stats.Reload()
	}
	setEnabled := func(next bool) {
		run.Do(w.T("Pruning at startup"), func(ctx context.Context, conn core.Conn) error {
			answer, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{
				Key:   storagePrune,
				Value: strconv.FormatBool(next),
			})
			if err != nil {
				return err
			}
			fallback := w.T("Automatic cleanup is off. Takes effect after restart.")
			if next {
				fallback = w.T("Automatic cleanup is on. Takes effect after restart.")
			}
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Pruning at startup"), Text: cmp.Or(strings.TrimSpace(answer.GetNote()), fallback), Key: "autoprune"})
			reread()
			return nil
		})
	}
	snooze := func() {
		run.Do(w.T("Pruning at startup"), func(ctx context.Context, conn core.Conn) error {
			encoded, err := icebath.EncodeValue(time.Now().Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339))
			if err != nil {
				return err
			}
			if _, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{
				Key:   storagePruneAsk,
				Value: encoded,
			}); err != nil {
				return err
			}
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Pruning at startup"), Text: w.T("Low-disk reminders snoozed for one week."), Key: "autoprune"})
			reread()
			return nil
		})
	}
	turn := func(next bool) {
		if !next {
			setEnabled(false)
			return
		}
		retention := settings.Value[storageRetention]
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete old sessions at startup?"), Danger: true, Action: w.T("Turn on"), Close: close,
				Detail: w.T("Sessions unused for %s", cmp.Or(retention.GetShown(), retention.GetValue())),
				About:  w.T("Each time the server starts it deletes sessions unused for that long, along with their messages. Pinned and archived sessions stay."),
				Run: func(context.Context) error {
					setEnabled(true)
					return nil
				}})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !settings.Ready {
			return nil
		}
		acted.Current = true
		switch strings.ToLower(strings.TrimSpace(open.Argument)) {
		case "on":
			if !on {
				turn(true)
			}
		case "off":
			if on {
				turn(false)
			}
		case "later":
			snooze()
		}
		return nil
	}, settings.Ready)

	locked := prune.GetLocked()
	page := kit.PageProps{
		Title: w.T("Pruning at startup"), Close: open.Close, Busy: run.Busy || settings.Loading && settings.Ready, Note: w.OnOff(on),
		Actions: []kit.Action{
			{Key: "space", Title: storageSwitch(w, on), Off: cmp.Or(off(!settings.Ready, w.T("Settings are still loading.")), locked),
				Run: func() { turn(!on) }},
			{Key: "l", Title: w.T("snooze disk reminders"), Off: locked, Run: snooze},
			{Key: "o", Title: w.T("sessions that qualify"), Run: func() { nav.Open("storage", "prune") }},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(storagePrune) }},
			{Key: "R", Title: w.T("refresh"), Run: reread},
		},
	}
	if !settings.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: settings.Problem == "", Problem: settings.Problem}))
	}
	tone := core.ToneWarn
	if on {
		tone = core.ToneGood
	}
	source := ""
	switch prune.GetSource() {
	case configv1.Source_SOURCE_DEFAULT:
		source = w.T("The default")
	case configv1.Source_SOURCE_FILE:
		source = w.T("The profile's settings")
	case configv1.Source_SOURCE_ENVIRONMENT:
		source = w.T("The variable %s", prune.GetVariable())
	case configv1.Source_SOURCE_MANAGED:
		source = w.T("An administrator")
	}
	qualify := ""
	if found := estimate.Value.GetEstimate(); estimate.Ready {
		qualify = w.N(found.GetPrunable(), "%d session", "%d sessions", found.GetPrunable())
		if found.GetPrunableBytes() > 0 {
			qualify = w.T("%s, about %s", qualify, w.Size(float64(found.GetPrunableBytes())))
		}
	}
	retention, interval := settings.Value[storageRetention], settings.Value[storageInterval]
	every := cmp.Or(interval.GetShown(), interval.GetValue())
	snoozedUntil := ""
	if raw := icebath.ValueText(settings.Value[storagePruneAsk].GetValue()); raw != "" {
		if until, err := time.Parse(time.RFC3339, raw); err == nil && time.Now().Before(until) {
			snoozedUntil = w.When(until)
		}
	}
	storeSize := ""
	if stats.Ready && stats.Value.GetBytes() > 0 {
		storeSize = w.Size(float64(stats.Value.GetBytes()))
	}
	var problem m.Node
	if text := cmp.Or(estimate.Problem, stats.Problem); text != "" {
		problem = m.Text(text, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	}
	var about m.Node
	if text := strings.TrimSpace(prune.GetDescription()); text != "" {
		about = m.Text(kit.Clean(text), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord))
	}
	return kit.Page(page, kit.Scroll("autoprune",
		about,
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: w.OnOff(on), Tone: tone},
			{Name: w.T("Set by"), Value: source},
			{Name: w.T("Cannot be changed here"), Value: locked, Tone: core.ToneWarn},
			{Name: cmp.Or(retention.GetTitle(), w.T("Unused for")), Value: cmp.Or(retention.GetShown(), retention.GetValue())},
			{Name: cmp.Or(interval.GetTitle(), w.T("Runs again every")), Value: every},
			{Name: w.T("Eligible now"), Value: qualify},
			{Name: w.T("Store size"), Value: storeSize},
			{Name: w.T("Reminders snoozed until"), Value: snoozedUntil},
		}),
		problem,
		kit.Buttons("autoprune-act",
			kit.Action{Title: storageSwitchButton(w, on), Main: !on, Off: locked, Run: func() { turn(!on) }},
			kit.Action{Title: w.T("See the sessions that qualify"), Run: func() { nav.Open("storage", "prune") }},
		),
	))
})

// storageSwitch returns the title of the action that turns pruning at startup on or off.
func storageSwitch(w *lang.Language, on bool) string {
	if on {
		return w.T("turn off")
	}
	return w.T("turn on")
}

// storageSwitchButton labels the button that turns pruning at startup on or off.
func storageSwitchButton(w *lang.Language, on bool) string {
	if on {
		return w.T("Turn off")
	}
	return w.T("Turn on")
}
