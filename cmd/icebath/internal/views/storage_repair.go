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
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// storageFindings is how many sessions the check of stored prompts names before it counts the rest.
const storageFindings = 12

// storageFix is one way the repair tab looks after the store.
type storageFix struct {
	// key tells it from the others, title is its name and about says what it does
	key, title, about string
	// run starts it with the words after /storage or /repair, which may choose its target
	run func(words []string)
}

// storageRepair lists the ways to look after the store: checks, repairs, compaction, the search index, the journal mode, stored system
// prompts and chat session fixes, and runs the fix the user picks.
var storageRepair = m.Component(func(c *m.Ctx, p storageProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	acted := m.UseRef(c, false)
	profile := p.profile
	held := p.stats.Value
	again := p.stats.Reload
	task := func(request *sessionsv1.MaintainRequest) *sessionsv1.MaintainRequest {
		request.Profile = profile
		return request
	}
	first := func(words []string) string {
		for _, word := range words {
			if !strings.HasPrefix(word, "--") && !strings.EqualFold(word, "apply") && !strings.EqualFold(word, "force") {
				return word
			}
		}
		return ""
	}
	has := func(words []string, word string) bool {
		for _, each := range words {
			if strings.EqualFold(each, word) {
				return true
			}
		}
		return false
	}
	session := func(words []string) kit.Field {
		return kit.Field{Key: "session", Label: w.T("Session"), Value: first(words), Hint: w.T("A session ID or title"),
			Help: w.T("Leave it blank for every session in the profile.")}
	}
	repair := func(words []string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Repair the store"), Action: w.T("Repair"), Close: close,
				About: w.T("Checks the database and its search index and repairs what is damaged."),
				Fields: []kit.Field{{Key: "backup", Label: w.T("Back up the database first"), Kind: kit.FieldToggle,
					Value: strconv.FormatBool(!has(words, "nobackup"))}},
				Submit: func(_ context.Context, values map[string]string) error {
					storageRun(nav, w, storageJob{title: w.T("Repair the store"), done: again,
						request: task(&sessionsv1.MaintainRequest{Task: sessionsv1.Task_TASK_REPAIR, Backup: values["backup"] == "true",
							Force: has(words, "force")})})
					return nil
				},
			})
		})
	}
	rebuild := func(words []string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Rebuild the search index"), Action: w.T("Preview"), Close: close,
				About: w.T("Builds the search index again in less space. You see what it would do before it starts."),
				Fields: []kit.Field{{Key: "compact", Label: w.T("Compact the file afterwards"), Kind: kit.FieldToggle,
					Value: strconv.FormatBool(!has(words, "keep")), Help: w.T("Gives the freed space back to the disk, which takes a while longer.")}},
				Submit: func(_ context.Context, values map[string]string) error {
					storageRun(nav, w, storageJob{title: w.T("Rebuild the search index"), check: true, done: again,
						ask: w.T("Rebuild the search index?"), action: w.T("Rebuild"),
						about: w.T("Search finds fewer messages until the index is built again."),
						request: task(&sessionsv1.MaintainRequest{Task: sessionsv1.Task_TASK_OPTIMIZE_STORAGE, NoVacuum: values["compact"] != "true",
							Force: has(words, "force")})})
					return nil
				},
			})
		})
	}
	rescue := func(words []string) {
		loose := make([]string, 0, 2)
		for _, word := range words {
			if !strings.HasPrefix(word, "--") && !strings.EqualFold(word, "partial") {
				loose = append(loose, word)
			}
		}
		file, output := "", ""
		if len(loose) > 0 {
			file = loose[0]
		}
		if len(loose) > 1 {
			output = loose[1]
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Rescue a damaged store"), Action: w.T("Rescue"), Close: close,
				About: w.T("Copies the sessions that can still be read out of a damaged database file into a new one. The damaged file does not change."),
				Fields: []kit.Field{
					{Key: "path", Label: w.T("Damaged file on the server's computer"), Value: cmp.Or(file, held.GetPath()), Needed: true},
					{Key: "output", Label: w.T("New file"), Value: output, Help: w.T("Leave it blank to write beside the damaged file.")},
					{Key: "report", Label: w.T("Report file"), Help: w.T("Where to write what was saved and what was lost.")},
					{Key: "scratch", Label: w.T("Folder for work files")},
					{Key: "batch", Label: w.T("Rows per write"), Hint: w.T("500")},
					{Key: "partial", Label: w.T("Keep what was saved even when parts are lost"), Kind: kit.FieldToggle,
						Value: strconv.FormatBool(has(words, "partial"))},
					{Key: "check", Label: w.T("Only report, write nothing"), Kind: kit.FieldToggle, Value: "false"},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					batch := 0
					if text := strings.TrimSpace(values["batch"]); text != "" {
						n, err := strconv.Atoi(text)
						if err != nil || n <= 0 {
							return errors.New(w.T("Rows per write takes a whole number above 0."))
						}
						batch = n
					}
					storageRun(nav, w, storageJob{title: w.T("Rescue a damaged store"), done: again,
						request: task(&sessionsv1.MaintainRequest{Task: sessionsv1.Task_TASK_RECOVER, Path: strings.TrimSpace(values["path"]),
							Output: strings.TrimSpace(values["output"]), Report: strings.TrimSpace(values["report"]),
							WorkDir: strings.TrimSpace(values["scratch"]), ChunkSize: int32(batch), AllowPartial: values["partial"] == "true",
							CheckOnly: values["check"] == "true"})})
					return nil
				},
			})
		})
	}
	journal := func(words []string) {
		mode := strings.ToLower(first(words))
		if mode != "wal" && mode != "delete" {
			mode = "wal"
			if strings.EqualFold(held.GetJournalMode(), "wal") {
				mode = "delete"
			}
		}
		file := ""
		for _, word := range words[min(1, len(words)):] {
			if !strings.HasPrefix(word, "--") && !strings.EqualFold(word, "force") {
				file = word
			}
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Switch the journal mode"), Action: w.T("Switch"), Close: close,
				About: w.T("How the database keeps its changes safe while it writes them. The store uses %s now.", cmp.Or(held.GetJournalMode(), w.T("an unknown mode"))),
				Fields: []kit.Field{
					{Key: "mode", Label: w.T("Mode"), Kind: kit.FieldChoice, Value: mode, Options: []kit.Option{
						{Value: "wal", Title: w.T("Write-ahead log"), About: w.T("Faster, and readers do not wait for a writer")},
						{Value: "delete", Title: w.T("Rollback journal"), About: w.T("One file only, for disks that cannot share memory")},
					}},
					{Key: "path", Label: w.T("Database file"), Value: file, Help: w.T("Leave it blank for the store in use.")},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					storageRun(nav, w, storageJob{title: w.T("Switch the journal mode"), done: again,
						request: task(&sessionsv1.MaintainRequest{Task: sessionsv1.Task_TASK_JOURNAL_MODE, Mode: values["mode"],
							Path: strings.TrimSpace(values["path"]), Force: has(words, "force")})})
					return nil
				},
			})
		})
	}
	refresh := func(words []string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Rebuild system prompts"), Action: w.T("Rebuild"), Close: close,
				About:  w.T("Sessions build their system prompt again with their next message, so they pick up changed skills, tools and instructions."),
				Fields: []kit.Field{session(words)},
				Submit: func(ctx context.Context, values map[string]string) error {
					refreshed, err := core.Call(app, func(_ context.Context, conn core.Conn) (*sessionsv1.RefreshPromptsResponse, error) {
						return sessionsv1connect.NewSessionServiceClient(conn).RefreshPrompts(ctx, &sessionsv1.RefreshPromptsRequest{
							SessionId: strings.TrimSpace(values["session"]), Profile: profile, RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Session storage"), Key: "storage",
						Text: w.N(refreshed.GetSessions(), "%d session builds its system prompt again with its next message.",
							"%d sessions build their system prompt again with their next message.", refreshed.GetSessions())})
					return nil
				},
			})
		})
	}
	prompts := func(words []string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Check stored system prompts"), Action: w.T("Check"), Close: close,
				About:  w.T("Finds stored system prompts that were built without every tool's guidance, which the session then builds again."),
				Fields: []kit.Field{session(words)},
				Submit: func(ctx context.Context, values map[string]string) error {
					target := strings.TrimSpace(values["session"])
					call := func(ctx context.Context, apply bool) (*sessionsv1.RepairPromptsResponse, error) {
						return core.Call(app, func(_ context.Context, conn core.Conn) (*sessionsv1.RepairPromptsResponse, error) {
							return sessionsv1connect.NewSessionServiceClient(conn).RepairPrompts(ctx, &sessionsv1.RepairPromptsRequest{
								SessionId: target, Apply: apply, Profile: profile, RequestId: uuid.NewString()})
						})
					}
					checked, err := call(ctx, false)
					if err != nil {
						return err
					}
					if checked.GetEmpty() {
						return errors.New(w.T("This session has no stored system prompt yet."))
					}
					findings := checked.GetFindings()
					if len(findings) == 0 {
						text := w.T("Every stored system prompt includes the guidance for its tools.")
						if n := len(checked.GetUnverifiable()); n > 0 {
							text += " " + w.N(n, "%d session could not be checked.", "%d sessions could not be checked.", n)
						}
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Session storage"), Text: text, Key: "storage"})
						return nil
					}
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{
							Title:  w.N(len(findings), "Clear the stored prompt of %d session?", "Clear the stored prompts of %d sessions?", len(findings)),
							Detail: storageFound(w, findings, checked.GetUnverifiable()), Action: w.T("Clear"), Close: close,
							About: w.T("Each of these sessions builds its system prompt again with its next message."),
							Run: func(ctx context.Context) error {
								applied, err := call(ctx, true)
								if err != nil {
									return err
								}
								said := []string{w.N(len(applied.GetCleared()), "Cleared the stored prompt of %d session.",
									"Cleared the stored prompts of %d sessions.", len(applied.GetCleared()))}
								for _, left := range applied.GetHeld() {
									said = append(said, w.T("%s: %s", left.GetId(), left.GetReason()))
								}
								tone := core.ToneGood
								if len(applied.GetHeld()) > 0 {
									tone = core.ToneWarn
								}
								app.Notify(core.Note{Tone: tone, Title: w.T("Session storage"), Text: strings.Join(said, "\n"), Key: "storage"})
								return nil
							}})
					})
					return nil
				},
			})
		})
	}
	markers := func(words []string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Clear bare tool markers"), Action: w.T("Preview"), Close: close,
				About: w.T("Finds replies that were saved as nothing but a tool call marker, and clears that text. You see them before anything changes."),
				Fields: []kit.Field{{Key: "backup", Label: w.T("Back up the database first"), Kind: kit.FieldToggle,
					Value: strconv.FormatBool(!has(words, "nobackup"))}},
				Submit: func(_ context.Context, values map[string]string) error {
					storageRun(nav, w, storageJob{title: w.T("Clear bare tool markers"), check: true, done: again,
						ask: w.T("Clear these markers?"), action: w.T("Clear"),
						about:   w.T("The text of these replies is cleared. Their tool calls and results stay."),
						request: task(&sessionsv1.MaintainRequest{Task: sessionsv1.Task_TASK_BARE_MARKERS, Backup: values["backup"] == "true"})})
					return nil
				},
			})
		})
	}
	retitle := func([]string) {
		storageRun(nav, w, storageJob{title: w.T("Retitle sessions named after a skill"), check: true, done: again,
			ask: w.T("Retitle these sessions?"), action: w.T("Retitle"),
			about:   w.T("Each takes a title from what you asked in it, replacing the name of the skill that opened it."),
			request: task(&sessionsv1.MaintainRequest{Task: sessionsv1.Task_TASK_RETITLE_SKILLS})})
	}
	routing := func([]string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Restore chat routing"), Action: w.T("Preview"), Close: close,
				About: w.T("Finds the continued parts of chat app sessions that lost their chat, and gives it back. You see them before anything changes."),
				Fields: []kit.Field{{Key: "gap", Label: w.T("Seconds around the start of a session"), Hint: w.T("900"),
					Help: w.T("How far apart a part may start from the chat it belongs to. 0 needs the same moment.")}},
				Submit: func(_ context.Context, values map[string]string) error {
					request := task(&sessionsv1.MaintainRequest{Task: sessionsv1.Task_TASK_ORPHANS})
					if text := strings.TrimSpace(values["gap"]); text != "" {
						n, err := strconv.ParseInt(text, 10, 32)
						if err != nil {
							return errors.New(w.T("Seconds around the start takes a whole number."))
						}
						request.GapSeconds = new(int32(n))
					}
					storageRun(nav, w, storageJob{title: w.T("Restore chat routing"), check: true, done: again, request: request,
						ask: w.T("Restore these sessions' routing?"), action: w.T("Restore"),
						about: w.T("Each takes back the chat, the user and the thread from the session it continues.")})
					return nil
				},
			})
		})
	}
	fixes := []storageFix{
		{key: "check", title: w.T("Check the store"), about: w.T("Checks that the database opens and reads cleanly, and changes nothing."),
			run: func([]string) {
				storageRun(nav, w, storageJob{title: w.T("Check the store"), done: again,
					request: task(&sessionsv1.MaintainRequest{Task: sessionsv1.Task_TASK_REPAIR, CheckOnly: true})})
			}},
		{key: "repair", title: w.T("Repair the store"), about: w.T("Repairs a damaged database and its search index, backing it up first."), run: repair},
		{key: "optimize", title: w.T("Optimize"), about: w.T("Merges the search index and compacts the database file."),
			run: func(words []string) {
				storageRun(nav, w, storageJob{title: w.T("Optimize"), done: again,
					request: task(&sessionsv1.MaintainRequest{Task: sessionsv1.Task_TASK_OPTIMIZE, Force: has(words, "force")})})
			}},
		{key: "rebuild", title: w.T("Rebuild the search index"), about: w.T("Builds the search index again in less space."), run: rebuild},
		{key: "rescue", title: w.T("Rescue a damaged store"), about: w.T("Copies what can still be read out of a damaged database into a new one."),
			run: rescue},
		{key: "journal", title: w.T("Journal mode"), about: w.T("Switches how the database keeps its changes safe while it writes."), run: journal},
		{key: "refresh", title: w.T("Rebuild system prompts"),
			about: w.T("Rebuilds each session's system prompt on its next message."), run: refresh},
		{key: "prompts", title: w.T("Check stored system prompts"),
			about: w.T("Finds stored system prompts built without every tool's guidance, and clears them."), run: prompts},
		{key: "markers", title: w.T("Bare tool markers"), about: w.T("Clears replies saved as nothing but a tool call marker."), run: markers},
		{key: "retitle", title: w.T("Sessions named after a skill"),
			about: w.T("Gives sessions titled after the skill they opened with a title from what you asked."), run: retitle},
		{key: "routing", title: w.T("Chat routing"), about: w.T("Gives continued chat sessions back their chat."), run: routing},
	}
	verb := p.asked.verb
	if verb == "titles" {
		verb = "retitle"
	}
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current {
			return nil
		}
		acted.Current = true
		for _, fix := range fixes {
			if fix.key == verb {
				fix.run(p.asked.words)
			}
		}
		return nil
	}, m.OnMount)
	page := p.page
	page.Busy = p.stats.Loading && p.stats.Ready
	page.Actions = append(page.Actions, kit.Action{Key: "R", Title: w.T("refresh"), Run: again})
	return kit.Browse(kit.BrowseProps[storageFix]{
		Page: page, ID: "storage-repair", Items: fixes, Choose: verb,
		// A fix the store needs now has a colored mark and a badge at the row's end, and every other row goes without a mark.
		Row: func(fix storageFix) kit.Row {
			row := kit.Row{Key: fix.key, Title: fix.title, Plain: true}
			switch fix.key {
			case "journal":
				row.Note = held.GetJournalMode()
			case "check":
				if status := held.GetHealth().GetStatus(); status != "" && status != "ok" {
					row.Badge, row.Plain, row.Tone = status, false, core.ToneError
				}
			case "rebuild":
				if held.GetSearchTeardownPending() || held.GetRebuild().GetPending() {
					row.Badge, row.Plain, row.Tone = w.T("waiting"), false, core.ToneWarn
				}
			}
			return row
		},
		Detail: func(fix storageFix) m.Node {
			facts := []kit.Fact{}
			switch fix.key {
			case "check", "repair", "rescue":
				health := held.GetHealth()
				state, tone := w.T("Healthy"), core.ToneGood
				if status := health.GetStatus(); status != "" && status != "ok" || health.GetState() == "corrupt" {
					state, tone = cmp.Or(health.GetDetail(), status, w.T("Damaged")), core.ToneError
				}
				facts = append(facts, kit.Fact{Name: w.T("Health"), Value: state, Tone: tone},
					kit.Fact{Name: w.T("File"), Value: kit.Tilde(held.GetPath()), Code: true})
			case "optimize", "rebuild":
				facts = append(facts, kit.Fact{Name: w.T("Size of the store"), Value: storageBytes(w, held.GetBytes())},
					kit.Fact{Name: w.T("Write-ahead log"), Value: storageBytes(w, held.GetWalSizeBytes())})
				if index := held.GetIndexing(); index.GetTotal() > 0 {
					facts = append(facts, kit.Fact{Name: w.T("Search index"), Value: w.T("%d%% rebuilt", index.GetPercent())})
				}
				if held.GetSearchTeardownPending() {
					facts = append(facts, kit.Fact{Name: w.T("Old search tables"), Value: w.T("Wait to be cleaned up"), Tone: core.ToneWarn})
				}
			case "journal":
				facts = append(facts, kit.Fact{Name: w.T("Mode now"), Value: held.GetJournalMode(), Code: true})
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, kit.Heading(th, fix.title, fix.about), kit.Facts(facts))
		},
		Actions: func(fix storageFix) []kit.Action {
			return []kit.Action{{Key: "enter", Title: w.T("start"), Main: true, Run: func() { fix.run(nil) }}}
		},
	})
})

// storageFound says which sessions the check of stored prompts found, and why, and how many it could not check.
func storageFound(w *lang.Language, findings, unverifiable []*sessionsv1.PromptFinding) string {
	lines := make([]string, 0, storageFindings+2)
	for n, finding := range findings {
		if n == storageFindings {
			lines = append(lines, w.N(len(findings)-n, "%d more session.", "%d more sessions.", len(findings)-n))
			break
		}
		lines = append(lines, w.T("%s: %s", finding.GetId(), finding.GetReason()))
	}
	if n := len(unverifiable); n > 0 {
		lines = append(lines, w.N(n, "%d session could not be checked.", "%d sessions could not be checked.", n))
	}
	return strings.Join(lines, "\n")
}

// storageLost lists the turns a server crash or stop cut off in one session, which hold the session back, and discards them.
var storageLost = m.Component(func(c *m.Ctx, p storageProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	sessions := m.UseStore(c, app.Sessions)
	session, setSession := m.UseState(c, shown)
	profile := p.profile
	lost := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.LostResponse, error) {
		if session == "" {
			return nil, nil
		}
		return sessionsv1connect.NewSessionServiceClient(conn).Lost(ctx, &sessionsv1.LostRequest{Session: session, Profile: profile})
	}, nil, session, profile)

	named := ""
	for _, row := range sessions.Rows {
		if row.GetId() == session {
			named = kit.OneLine(cmp.Or(row.GetTitle(), row.GetPreview()))
		}
	}
	pick := func() {
		nav.Ask(func(close func()) m.Node {
			options := make([]kit.Option, 0, len(sessions.Rows))
			for _, row := range sessions.Rows {
				options = append(options, kit.Option{Value: row.GetId(), Title: kit.OneLine(cmp.Or(row.GetTitle(), row.GetPreview(), w.T("Untitled"))),
					Badge: kit.Since(w, storageAt(row.GetUpdated())), Group: kit.Day(w, storageAt(row.GetUpdated()))})
			}
			return kit.Pick(kit.PickProps{Title: w.T("Which session"), Options: options, Current: session, Custom: true, Close: close,
				Loading: !sessions.Loaded, Problem: sessions.Problem,
				Submit: func(_ context.Context, value string) error {
					setSession(strings.TrimSpace(value))
					return nil
				}})
		})
	}
	discard := func(ids []string, title, detail string) {
		target := cmp.Or(lost.Value.GetSessionId(), session)
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, Detail: detail, Danger: true, Action: w.T("Discard"), Close: close,
				About: w.T("The cut off turn is not run again, and the session takes new messages again."),
				Run: func(ctx context.Context) error {
					discarded, err := core.Call(app, func(_ context.Context, conn core.Conn) (*sessionsv1.DiscardResponse, error) {
						return sessionsv1connect.NewSessionServiceClient(conn).Discard(ctx, &sessionsv1.DiscardRequest{Session: target,
							Admissions: ids, Profile: profile, RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					lost.Reload()
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Session storage"), Key: "storage",
						Text: w.N(len(discarded.GetDiscarded()), "Discarded %d turn. The session takes new messages again.",
							"Discarded %d turns. The session takes new messages again.", len(discarded.GetDiscarded()))})
					return nil
				}})
		})
	}
	admissions := lost.Value.GetAdmissions()
	page := p.page
	page.Busy = lost.Loading && lost.Ready
	page.Note = named
	page.Actions = append(page.Actions,
		kit.Action{Key: "p", Title: w.T("session"), Run: pick},
		kit.Action{Key: "D", Title: w.T("discard all"), Danger: true, Off: off(len(admissions) == 0, w.T("The session has no cut off turn.")),
			Run: func() {
				discard(nil, w.N(len(admissions), "Discard %d cut off turn?", "Discard %d cut off turns?", len(admissions)), named)
			}},
		kit.Action{Key: "R", Title: w.T("refresh"), Run: lost.Reload},
	)
	if session == "" {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Title: w.T("No session picked"),
			About: w.T("A turn that a server crash or stop cut off keeps its session from taking new messages until it is discarded. " +
				"Pick the session to check."),
			Action: &kit.Action{Title: w.T("Pick a session"), Run: pick}}))
	}
	if !lost.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: lost.Problem == "", Problem: lost.Problem}))
	}
	choose := ""
	if len(p.asked.words) > 0 && p.asked.tab == "lost" {
		choose = p.asked.words[0]
	}
	return kit.Browse(kit.BrowseProps[*sessionsv1.Admission]{
		Page: page, ID: "storage-lost", Items: admissions, Choose: choose,
		Empty: kit.EmptyProps{Title: w.T("No cut off turns"),
			About:  w.T("A turn that a server crash or stop cut off shows here. It keeps its session from taking new messages until it is discarded."),
			Action: &kit.Action{Title: w.T("Another session"), Run: pick}},
		Row: func(admission *sessionsv1.Admission) kit.Row {
			return kit.Row{Key: admission.GetId(), Title: kit.OneLine(cmp.Or(admission.GetText(), admission.GetId())), Note: admission.GetStatus(),
				Badge: kit.Since(w, storageAt(admission.GetCreated())), Tone: core.ToneWarn, Find: admission.GetId()}
		},
		Detail: func(admission *sessionsv1.Admission) m.Node {
			tries := ""
			if n := admission.GetAttempts(); n > 0 {
				tries = w.Number(n)
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(admission.GetText(), admission.GetId())), admission.GetStatus()),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: admission.GetStatus(), Tone: core.ToneWarn},
					{Name: w.T("Outcome"), Value: admission.GetOutcome()},
					{Name: w.T("Sent to"), Value: admission.GetIntent()},
					{Name: w.T("Tries"), Value: tries},
					{Name: w.T("Sent by"), Value: admission.GetPrincipalId(), Code: true},
					{Name: w.T("Sent"), Value: storageWhen(w, admission.GetCreated())},
					{Name: w.T("Started"), Value: storageWhen(w, admission.GetStarted())},
					{Name: w.T("Turn"), Value: admission.GetId(), Code: true},
				}),
				kit.Part(th, w.T("Message"), kit.Block(th, admission.GetText())),
			)
		},
		Actions: func(admission *sessionsv1.Admission) []kit.Action {
			id := admission.GetId()
			return []kit.Action{{Key: "d", Title: w.T("discard"), Danger: true, Main: true, Run: func() {
				discard([]string{id}, w.T("Discard this cut off turn?"), kit.OneLine(admission.GetText()))
			}}}
		},
	})
})
