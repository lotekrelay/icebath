package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	approvalsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	terminalv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// approvalsSection is the settings section of the approval rules, and approvalsModeKey the profile's mode setting.
const (
	approvalsSection = "approvals"
	approvalsModeKey = "approvals.mode"
)

// The approvals view's tabs.
const (
	approvalsTabMode      = "mode"
	approvalsTabAllowed   = "allowed"
	approvalsTabKinds     = "kinds"
	approvalsTabSuggested = "suggested"
)

// approvalsView is the view of when the agent asks before a risky command: the approval mode, what runs without asking, and what
// to allow next.
func approvalsView() View {
	return View{
		Target: "approvals", Title: "Approvals", About: "Choose when the agent asks before risky commands, and what runs without asking",
		Group: GroupSafety, Words: "allowlist permissions mode ask smart manual trust commands check suggest",
		Render: func(open Open) m.Node { return approvalsPage(open) },
	}
}

// approvalsShown is what the approval views read about the session the window shows.
type approvalsShown struct {
	// id is the session's ID, or nothing while the conversation has no session yet
	id string
	// mode is the session's own approval mode, empty when it follows the profile
	mode string
	// yolo says approval prompts are off in the session
	yolo bool
	// folder is the folder the session works in
	folder string
}

// approvalsSelect reads what the approval views need of the session the window shows.
func approvalsSelect(s core.Shown) approvalsShown {
	if s.T == nil {
		return approvalsShown{id: s.ID}
	}
	state := s.T.State()
	return approvalsShown{id: s.ID, mode: state.GetApprovalMode(), yolo: state.GetYolo(), folder: state.GetDirectory()}
}

// approvalsOpening is what the approvals view opens on.
type approvalsOpening struct {
	// tab is the tab that shows first
	tab string
	// choose is the allowlist entry to choose
	choose string
	// command is a command to check at once, and backend the backend to check it for
	command, backend string
}

// approvalsOpen reads what the approvals view is opened with: a mode word, list, kinds, suggest, test with a command, or an entry.
func approvalsOpen(argument string) approvalsOpening {
	argument = strings.TrimSpace(argument)
	word, rest, _ := strings.Cut(argument, " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(word) {
	case "", "mode", "manual", "smart", "off", "default", "--session":
		return approvalsOpening{tab: approvalsTabMode}
	case "list", "allow", "remove", "change":
		return approvalsOpening{tab: approvalsTabAllowed, choose: rest}
	case "kinds":
		return approvalsOpening{tab: approvalsTabKinds}
	case "suggest":
		return approvalsOpening{tab: approvalsTabSuggested}
	case "test":
		opening := approvalsOpening{tab: approvalsTabMode, command: rest}
		if flag, after, _ := strings.Cut(rest, " "); flag == "--backend" {
			opening.backend, opening.command, _ = strings.Cut(strings.TrimSpace(after), " ")
			opening.command = strings.TrimSpace(opening.command)
		}
		return opening
	}
	return approvalsOpening{tab: approvalsTabAllowed, choose: argument}
}

// approvalsSpan is how far back the suggestions look and how many they offer.
type approvalsSpan struct {
	// days is how many days of history to scan, 0 for all of it and -1 for the server's default
	days int32
	// least and most are the fewest approvals a proposal needs and the most proposals that come back, where 0 leaves the server to choose
	least, most int32
}

// approvalsPage draws the session's and the profile's approval mode, the allowlist, the kinds of risky action and the suggestions,
// and changes each.
var approvalsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	link := kit.UseLink(c)
	opening := approvalsOpen(open.Argument)
	tab, setTab := m.UseState(c, opening.tab)
	wanted, setWanted := m.UseState(c, opening.tab == approvalsTabSuggested)
	span, setSpan := m.UseState(c, approvalsSpan{days: -1})
	shown := m.UseStoreSelect(c, app.Shown, approvalsSelect)
	starts := m.UseStore(c, app.Yolo)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*approvalsv1.ListResponse, error) {
		return approvalsv1connect.NewApprovalsServiceClient(conn).List(ctx, &approvalsv1.ListRequest{Session: shown.id})
	}, nil, shown.id, shown.mode, shown.yolo)
	modes := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Key: approvalsModeKey})
	}, nil)
	suggested := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*approvalsv1.SuggestResponse, error) {
		if !wanted {
			return nil, nil
		}
		request := &approvalsv1.SuggestRequest{MinCount: span.least, Limit: span.most}
		if span.days >= 0 {
			days := span.days
			request.Days = &days
		}
		return approvalsv1connect.NewApprovalsServiceClient(conn).Suggest(ctx, request)
	}, nil, wanted, span)

	changed := func() {
		listed.Reload()
		modes.Reload()
		if wanted {
			suggested.Reload()
		}
	}
	check := func(command, backend string) {
		folder := shown.folder
		if folder == "" && (link.Reach.Local || link.Reach.Server == "") {
			folder = app.Folder
		}
		nav.Ask(func(close func()) m.Node {
			return approvalsCheck(approvalsCheckProps{session: shown.id, folder: folder, command: command,
				backend: backend, close: close})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if opening.command != "" {
			check(opening.command, opening.backend)
		}
		return nil
	}, m.OnMount)

	allow := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Allow without asking"), Action: w.T("Allow"), Close: close,
				About: w.T("The agent runs what you list here without asking you first. Commands your rules always refuse stay refused."),
				Fields: []kit.Field{{Key: "entries", Label: w.T("Commands, patterns or kinds of action"), Kind: kit.FieldLong, Needed: true,
					Hint: "git status",
					Help: w.T("Write one entry on each line. A * in a pattern matches any text, and a kind allows all its actions.")}},
				Submit: func(_ context.Context, values map[string]string) error {
					return approvalsAllow(app, w, approvalsLines(values["entries"]), changed)
				},
			})
		})
	}
	pickMode := func() {
		nav.Ask(func(close func()) m.Node {
			return approvalsModes(approvalsModesProps{session: shown.id, listed: listed.Value, profile: modes.Value, done: changed, close: close})
		})
	}
	setRange := func() {
		days := ""
		if span.days >= 0 {
			days = strconv.Itoa(int(span.days))
		}
		hint := func(n int32) string {
			if suggested.Value == nil {
				return ""
			}
			return w.Number(n)
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Suggestions"), Action: w.T("Refresh"), Close: close,
				About: w.T("Suggestions come from the risky commands you approved in earlier sessions."),
				Fields: []kit.Field{
					{Key: "days", Label: w.T("Days to look back"), Value: days, Hint: hint(suggested.Value.GetDays()),
						Help: w.T("0 looks through every session.")},
					{Key: "least", Label: w.T("Approved at least"), Value: approvalsCount(span.least), Hint: hint(suggested.Value.GetMinCount()),
						Help: w.T("How many times you approved what a suggestion covers.")},
					{Key: "most", Label: w.T("Suggestions at most"), Value: approvalsCount(span.most), Hint: hint(suggested.Value.GetLimit())},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					next := approvalsSpan{days: -1}
					for key, into := range map[string]*int32{"days": &next.days, "least": &next.least, "most": &next.most} {
						typed := strings.TrimSpace(values[key])
						if typed == "" {
							continue
						}
						n, err := strconv.ParseInt(typed, 10, 32)
						if err != nil || n < 0 {
							return errors.New(w.T("%s is not a whole number. Write 0 or a larger whole number.", typed))
						}
						*into = int32(n)
					}
					setSpan(next)
					return nil
				},
			})
		})
	}

	entries := listed.Value.GetEntries()
	proposals := suggested.Value.GetProposals()
	tabs := []kit.Tab{
		{ID: approvalsTabMode, Title: w.T("Mode")},
		{ID: approvalsTabAllowed, Title: w.T("Allowed"), Count: len(entries)},
		{ID: approvalsTabKinds, Title: w.T("Risky actions")},
		{ID: approvalsTabSuggested, Title: w.T("Suggested"), Count: len(proposals)},
	}
	actions := []kit.Action{
		{Key: "m", Title: w.T("mode"), Run: pickMode, Main: tab == approvalsTabMode,
			Off: off(!listed.Ready, w.T("The approval rules are still loading."))},
		{Key: "n", Title: w.T("allow a command"), Run: allow},
		{Key: "t", Title: w.T("check a command"), Run: func() { check("", "") }},
		{Key: "y", Title: w.T("approvals off"), Run: func() { nav.Open("yolo", "") }},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(approvalsSection) }},
	}
	if tab == approvalsTabSuggested {
		actions = append(actions, kit.Action{Key: "p", Title: w.T("look back"), Run: setRange})
	}
	effective := approvalsTitle(listed.Value, modes.Value, listed.Value.GetEffectiveMode())
	note := effective
	if listed.Value.GetSkipped() {
		note = w.T("%s, off in this session", effective)
	}
	if listed.Value.GetLaunched() {
		note = w.T("Off for every session")
	}
	if tab == approvalsTabMode {
		// The mode tab's heading says the mode in force, so the header leaves it out.
		note = ""
	}
	page := kit.PageProps{
		Title: w.T("Approvals"), Note: note, Tabs: tabs, Tab: tab, Actions: actions, Close: open.Close,
		Busy: run.Busy || (listed.Loading && listed.Ready),
		OnTab: func(id string) {
			if id == approvalsTabSuggested {
				setWanted(true)
			}
			setTab(id)
		},
	}
	if !listed.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listed.Problem == "", Problem: listed.Problem}))
	}

	switch tab {
	case approvalsTabAllowed:
		return m.Fragment(kit.Browse(kit.BrowseProps[*approvalsv1.Entry]{
			Page: page, ID: "approvals-allowed", Items: entries, Choose: opening.choose,
			Empty: kit.EmptyProps{Title: w.T("Nothing runs without asking"),
				About:  w.T("Allow a command, a command pattern or a whole kind of risky action, and the agent runs it without asking you first."),
				Action: &kit.Action{Title: w.T("Allow a command"), Run: allow}},
			Row: func(entry *approvalsv1.Entry) kit.Row {
				row := kit.Row{Key: entry.GetValue(), Title: kit.OneLine(cmp.Or(entry.GetTitle(), entry.GetValue())), Note: kit.OneLine(entry.GetThrough()),
					Group: approvalsEntryGroup(w, entry.GetKind()), Tone: core.ToneGood, Find: entry.GetValue()}
				if entry.GetUnset() != "" {
					row.Tone, row.Badge = core.ToneWarn, w.T("unresolved")
				}
				return row
			},
			Detail: func(entry *approvalsv1.Entry) m.Node {
				references := ""
				if entry.GetReferencing() {
					references = w.T("Uses ${NAME} references, which resolve when a command runs")
				}
				// An entry that is its own title shows once, as the heading.
				written := entry.GetValue()
				if kit.OneLine(cmp.Or(entry.GetTitle(), written)) == kit.OneLine(written) {
					written = ""
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(cmp.Or(entry.GetTitle(), entry.GetValue())), entry.GetAbout()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Entry"), Value: written, Code: true},
						{Name: w.T("Allows"), Value: entry.GetThrough()},
						{Name: w.T("References"), Value: references},
						{Name: w.T("Unresolved"), Value: entry.GetUnset(), Tone: core.ToneWarn},
					}),
				)
			},
			Actions: func(entry *approvalsv1.Entry) []kit.Action {
				value := entry.GetValue()
				title := cmp.Or(entry.GetTitle(), value)
				change := func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: w.T("Change %s", title), Value: value, Action: w.As("verb", "Change"), Close: close,
							About: w.T("The new command, pattern or kind of action takes this entry's place."),
							Submit: func(_ context.Context, typed string) error {
								_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*approvalsv1.ChangeResponse, error) {
									return approvalsv1connect.NewApprovalsServiceClient(conn).Change(ctx, &approvalsv1.ChangeRequest{Old: value,
										New: strings.TrimSpace(typed), RequestId: uuid.NewString()})
								})
								if err == nil {
									changed()
								}
								return err
							}})
					})
				}
				return []kit.Action{
					{Key: "enter", Also: []string{"e"}, Title: w.T("change"), Main: true, Run: change},
					{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop allowing %s?", title), Detail: value, Danger: true,
								Action: w.T("Remove"), Close: close,
								About: w.T("The agent asks you again before it runs what this entry allows."),
								Run: func(context.Context) error {
									return approvalsDisallow(app, value, changed)
								}})
						})
					}},
					{Key: "c", Title: w.T("copy"), Run: func() { clip.Copy(value) }},
				}
			},
		})).Key(approvalsTabAllowed)
	case approvalsTabKinds:
		kinds := listed.Value.GetKinds()
		// Notes that many kinds share, such as the tool that asks for them, become group headings. Notes that differ from kind to kind
		// stay beside each kind.
		first := map[string]int{}
		for _, kind := range kinds {
			if _, seen := first[kind.GetAbout()]; !seen {
				first[kind.GetAbout()] = len(first)
			}
		}
		grouped := len(kinds) > 1 && len(first)*2 <= len(kinds)
		if grouped {
			kinds = slices.Clone(kinds)
			slices.SortStableFunc(kinds, func(a, b *approvalsv1.Kind) int { return first[a.GetAbout()] - first[b.GetAbout()] })
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[*approvalsv1.Kind]{
			Page: page, ID: "approvals-kinds", Items: kinds,
			Empty: kit.EmptyProps{Title: w.T("No kinds of risky action"),
				About: w.T("There are no kinds of risky action to allow as a whole.")},
			Row: func(kind *approvalsv1.Kind) kit.Row {
				row := kit.Row{Key: kind.GetValue(), Title: kit.OneLine(cmp.Or(kind.GetTitle(), kind.GetValue())), Plain: true,
					Find: kind.GetValue() + " " + kind.GetAbout()}
				if grouped {
					row.Group = kit.OneLine(kind.GetAbout())
				} else {
					row.Note = kit.OneLine(kind.GetAbout())
				}
				if kind.GetAllowed() {
					row.Badge = w.T("allowed")
				}
				return row
			},
			Detail: func(kind *approvalsv1.Kind) m.Node {
				state := w.T("Asks you first")
				if kind.GetAllowed() {
					state = w.T("Runs without asking")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(cmp.Or(kind.GetTitle(), kind.GetValue())), kind.GetAbout()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Entry"), Value: kind.GetValue(), Code: true},
						{Name: w.T("State"), Value: state},
					}),
				)
			},
			Actions: func(kind *approvalsv1.Kind) []kit.Action {
				value := kind.GetValue()
				title := cmp.Or(kind.GetTitle(), value)
				verb, flip := w.T("allow"), func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Allow %s without asking?", title), Detail: kind.GetAbout(), Danger: true,
							Action: w.T("Allow"), Close: close,
							About: w.T("The agent runs all such actions without asking you first."),
							Run: func(context.Context) error {
								return approvalsAllow(app, w, []string{value}, changed)
							}})
					})
				}
				if kind.GetAllowed() {
					verb, flip = w.T("ask first"), func() {
						run.Do(w.T("Approvals"), func(context.Context, core.Conn) error { return approvalsDisallow(app, value, changed) })
					}
				}
				return []kit.Action{{Key: "enter", Also: []string{"space"}, Title: verb, Main: true, Run: flip},
					{Key: "c", Title: w.T("copy"), Quiet: true, Run: func() { clip.Copy(value) }}}
			},
		})).Key(approvalsTabKinds)
	case approvalsTabSuggested:
		looked := ""
		if suggested.Value != nil {
			looked = w.N(suggested.Value.GetDays(), "From the last day", "From the last %d days", suggested.Value.GetDays())
			if suggested.Value.GetDays() == 0 {
				looked = w.T("From every session")
			}
			looked += ", " + w.N(suggested.Value.GetMinCount(), "approved at least once", "approved at least %d times",
				suggested.Value.GetMinCount())
		}
		page.Note = cmp.Or(looked, page.Note)
		page.Busy = page.Busy || suggested.Loading
		return m.Fragment(kit.Browse(kit.BrowseProps[*approvalsv1.Proposal]{
			Page: page, ID: "approvals-suggested", Items: proposals,
			Empty: kit.EmptyProps{Loading: suggested.Value == nil && suggested.Problem == "", Problem: suggested.Problem,
				Title:  w.T("No suggestions"),
				About:  w.T("Commands you approve often show up here, ready to allow without asking."),
				Action: &kit.Action{Title: w.T("Look further back"), Run: setRange}},
			Row: func(proposal *approvalsv1.Proposal) kit.Row {
				return kit.Row{Key: proposal.GetPattern(), Title: kit.OneLine(proposal.GetPattern()), Plain: true,
					Note:  w.N(proposal.GetCount(), "approved once", "approved %d times", proposal.GetCount()),
					Badge: approvalsProposalKind(w, proposal.GetKind()), Find: strings.Join(proposal.GetExamples(), " ")}
			},
			Detail: func(proposal *approvalsv1.Proposal) m.Node {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(proposal.GetPattern()), approvalsProposalKind(w, proposal.GetKind())),
					kit.Facts([]kit.Fact{
						{Name: w.T("Approved"), Value: w.N(proposal.GetCount(), "Once", "%d times", proposal.GetCount())},
						{Name: w.T("Kinds of action"), Value: strings.Join(proposal.GetClasses(), ", ")},
					}),
					kit.Part(th, w.T("Commands it covers"), kit.Items(th, core.ToneInfo, proposal.GetExamples()...)),
				)
			},
			Actions: func(proposal *approvalsv1.Proposal) []kit.Action {
				pattern := proposal.GetPattern()
				return []kit.Action{
					{Key: "enter", Title: w.T("allow"), Main: true, Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Allow %s without asking?", pattern), Danger: true,
								Action: w.T("Allow"), Close: close,
								Detail: w.N(proposal.GetCount(), "You approved what it covers once.", "You approved what it covers %d times.",
									proposal.GetCount()),
								About: w.T("The agent runs what this entry covers without asking you first."),
								Run: func(context.Context) error {
									return approvalsAllow(app, w, []string{pattern}, changed)
								}})
						})
					}},
					{Key: "t", Title: w.T("check"), Quiet: true, Run: func() {
						example := pattern
						if examples := proposal.GetExamples(); len(examples) > 0 {
							example = examples[0]
						}
						check(example, "")
					}},
					{Key: "c", Title: w.T("copy"), Run: func() { clip.Copy(pattern) }},
				}
			},
		})).Key(approvalsTabSuggested)
	}
	return m.Fragment(kit.Page(page, approvalsReport(w, th, listed.Value, modes.Value, shown.id, starts, actions))).Key(approvalsTabMode)
})

// approvalsReport draws the mode tab: the mode in force, the session's and the profile's modes, what pins or overrides them, and
// what each mode does.
func approvalsReport(w *lang.Language, th m.Theme, listed *approvalsv1.ListResponse, modes *configv1.OptionsResponse, session string,
	starts bool, actions []kit.Action) m.Node {
	effective := listed.GetEffectiveMode()
	about := ""
	for _, choice := range listed.GetSessionChoices() {
		if choice.GetValue() == effective {
			about = choice.GetAbout()
		}
	}
	profile := ""
	for _, option := range modes.GetOptions() {
		if option.GetCurrent() {
			profile = cmp.Or(option.GetTitle(), option.GetValue())
		}
	}
	var facts []kit.Fact
	if session != "" {
		own := w.T("Follows the profile")
		if listed.GetSessionMode() != "" {
			own = approvalsTitle(listed, modes, listed.GetSessionMode())
		}
		facts = append(facts, kit.Fact{Name: w.T("This session"), Value: own})
		if listed.GetSkipped() {
			facts = append(facts, kit.Fact{Name: w.T("Prompts"), Value: w.T("Off in this session"), Tone: core.ToneWarn})
		}
	}
	facts = append(facts,
		kit.Fact{Name: w.T("This profile"), Value: profile},
		kit.Fact{Name: w.T("Pinned by policy"), Value: approvalsTitle(listed, modes, listed.GetPinnedMode())},
		kit.Fact{Name: w.T("Override"), Value: listed.GetWinning(), Tone: core.ToneWarn},
		kit.Fact{Name: w.T("Runs without asking"), Value: approvalsAllowed(w, len(listed.GetEntries()))},
	)
	if starts {
		facts = append(facts, kit.Fact{Name: w.T("New sessions here"), Value: w.T("Start with approvals off"), Tone: core.ToneWarn})
	}
	if listed.GetLaunched() {
		facts = append(facts, kit.Fact{Name: w.T("Server"), Value: w.T("Started with ICEBATH_YOLO_MODE set, so no session asks"),
			Tone: core.ToneError})
	}
	var choices []string
	for _, choice := range listed.GetSessionChoices() {
		if choice.GetValue() != "" {
			choices = append(choices, cmp.Or(choice.GetTitle(), choice.GetValue())+": "+choice.GetAbout())
		}
	}
	return kit.Scroll("approvals-mode",
		kit.Heading(th, kit.OneLine(approvalsTitle(listed, modes, effective)), about),
		kit.Facts(facts),
		kit.Buttons("approvals-mode-act", actions[:4]...),
		kit.Part(th, w.T("Modes"), kit.Items(th, core.ToneInfo, choices...)),
	)
}

// approvalsAllowed says how many allowlist entries run without asking, or that there are none.
func approvalsAllowed(w *lang.Language, entries int) string {
	if entries == 0 {
		return w.T("No entries")
	}
	return w.N(entries, "%d entry", "%d entries", entries)
}

// approvalsTitle returns the title the server gives the approval mode, and the mode itself when the server gives it no title.
func approvalsTitle(listed *approvalsv1.ListResponse, modes *configv1.OptionsResponse, mode string) string {
	if mode == "" {
		return ""
	}
	for _, choice := range listed.GetSessionChoices() {
		if choice.GetValue() == mode && choice.GetTitle() != "" {
			return choice.GetTitle()
		}
	}
	for _, option := range modes.GetOptions() {
		if option.GetValue() == mode && option.GetTitle() != "" {
			return option.GetTitle()
		}
	}
	return mode
}

// approvalsEntryGroup returns the heading for allowlist entries by type: kinds, patterns or commands.
func approvalsEntryGroup(w *lang.Language, kind string) string {
	switch kind {
	case "kind":
		return w.T("Kinds of action")
	case "pattern":
		return w.T("Patterns")
	case "command":
		return w.T("Commands")
	}
	return kind
}

// approvalsProposalKind says what type a proposed entry is: a command pattern or a kind of risky action.
func approvalsProposalKind(w *lang.Language, kind string) string {
	switch kind {
	case "glob":
		return w.T("pattern")
	case "class":
		return w.T("kind of action")
	}
	return kind
}

// approvalsCount writes a count the user set, and leaves it blank when the server picks the count.
func approvalsCount(n int32) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(int(n))
}

// approvalsLines returns the entries the user typed, one on each line.
func approvalsLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// approvalsAllow adds entries to the allowlist, tells the user what was added, and calls done.
func approvalsAllow(app *core.App, w *lang.Language, entries []string, done func()) error {
	answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*approvalsv1.AllowResponse, error) {
		return approvalsv1connect.NewApprovalsServiceClient(conn).Allow(ctx, &approvalsv1.AllowRequest{Patterns: entries,
			RequestId: uuid.NewString()})
	})
	if err != nil {
		return err
	}
	said := w.T("Every entry was on the allowlist already.")
	if added := len(answer.GetAdded()); added > 0 {
		said = w.N(added, "Allowed %d entry without asking.", "Allowed %d entries without asking.", added)
	}
	app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Approvals"), Text: said, Key: "approvals-allow"})
	done()
	return nil
}

// approvalsDisallow removes an entry from the allowlist and calls done.
func approvalsDisallow(app *core.App, entry string, done func()) error {
	_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*approvalsv1.DisallowResponse, error) {
		return approvalsv1connect.NewApprovalsServiceClient(conn).Disallow(ctx, &approvalsv1.DisallowRequest{Patterns: []string{entry},
			RequestId: uuid.NewString()})
	})
	if err == nil {
		done()
	}
	return err
}

// approvalsModesProps configure the approval mode picker.
type approvalsModesProps struct {
	// session is the session the window shows, empty while the window shows a new conversation
	session string
	// listed is what the approval rules say about the profile and the session
	listed *approvalsv1.ListResponse
	// profile lists the modes the profile may take, from its setting
	profile *configv1.OptionsResponse
	// done hears that a mode changed
	done func()
	// close closes the picker
	close func()
}

// approvalsModes lets the user pick the shown session's or the profile's approval mode, and asks first before a mode that turns approval
// prompts off.
var approvalsModes = m.Component(func(c *m.Ctx, p approvalsModesProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	options := make([]kit.Option, 0, len(p.listed.GetSessionChoices())+len(p.profile.GetOptions())+1)
	current := ""
	if p.session != "" && len(p.listed.GetSessionChoices()) > 0 {
		group := w.T("This session")
		for _, choice := range p.listed.GetSessionChoices() {
			options = append(options, kit.Option{Value: "session:" + choice.GetValue(), Title: cmp.Or(choice.GetTitle(), w.T("Follow the profile")),
				About: choice.GetAbout(), Group: group})
		}
		current = "session:" + p.listed.GetSessionMode()
	}
	group := w.T("This profile and its new sessions")
	for _, option := range p.profile.GetOptions() {
		value := "profile:" + option.GetValue()
		badge := ""
		if option.GetCurrent() {
			badge = w.T("profile mode")
			if current == "" {
				current = value
			}
		}
		options = append(options, kit.Option{Value: value, Title: cmp.Or(option.GetTitle(), option.GetValue()), About: option.GetDescription(),
			Badge: badge, Off: option.GetUnavailable(), Group: group})
	}
	options = append(options, kit.Option{Value: "profile:default", Title: w.T("Default"), About: w.T("Go back to the mode a profile starts with"),
		Group: group})
	problem := ""
	if p.listed.GetLaunched() {
		problem = w.T("icebath was started with ICEBATH_YOLO_MODE set, so no session asks before risky commands until it starts without it.")
	}
	return kit.Pick(kit.PickProps{Title: w.T("Approval mode"), Options: options, Current: current, Problem: problem, Close: p.close,
		Submit: func(ctx context.Context, value string) error {
			where, mode, _ := strings.Cut(value, ":")
			apply := func(ctx context.Context) error {
				note := ""
				if where == "session" {
					answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*approvalsv1.SkipResponse, error) {
						return approvalsv1connect.NewApprovalsServiceClient(conn).Skip(ctx, &approvalsv1.SkipRequest{Session: p.session, Mode: mode})
					})
					if err != nil {
						return err
					}
					note = answer.GetNote()
				} else {
					answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*approvalsv1.ModeResponse, error) {
						return approvalsv1connect.NewApprovalsServiceClient(conn).Mode(ctx, &approvalsv1.ModeRequest{Mode: mode})
					})
					if err != nil {
						return err
					}
					note = answer.GetNote()
				}
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Approvals"), Text: note, Key: "approvals-mode"})
				p.done()
				return nil
			}
			if mode != "off" {
				return apply(ctx)
			}
			scope := w.T("Turn approvals off for this profile?")
			about := w.T("Each profile session that follows the profile's mode runs risky commands without asking you first. " +
				"Commands your rules always refuse stay refused.")
			if where == "session" {
				scope = w.T("Turn approvals off for this session?")
				about = w.T("The agent runs risky commands in this session without asking you first. Commands your rules always refuse stay refused.")
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: scope, About: about, Danger: true, Action: w.T("Turn approvals off"), Run: apply,
					Close: close})
			})
			return nil
		}})
})

// approvalsCheckProps configure the dialog that checks a command against the approval rules.
type approvalsCheckProps struct {
	// session is the session with the mode to apply, or blank to apply the profile's mode
	session string
	// folder is the folder the backends read project settings from
	folder string
	// command and backend are what the dialog starts with
	command, backend string
	// close closes the dialog
	close func()
}

// approvalsCheck asks for a command and says, each time the user sends a command, whether it runs, asks first or is refused, without
// running it.
var approvalsCheck = m.Component(func(c *m.Ctx, p approvalsCheckProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	command, setCommand := m.UseState(c, p.command)
	backend, setBackend := m.UseState(c, p.backend)
	answer, setAnswer := m.UseState[*approvalsv1.TestResponse](c, nil)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	life := m.UseRef[context.Context](c, nil)
	cancelRun := m.UseRef[context.CancelFunc](c, nil)
	seq := m.UseMemo(c, func() *atomic.Uint64 { return &atomic.Uint64{} }, m.OnMount)
	places := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*terminalv1.BackendsResponse, error) {
		return terminalv1connect.NewBackendServiceClient(conn).Backends(ctx, &terminalv1.BackendsRequest{Folder: p.folder})
	}, nil)
	test := func(typed, place string) {
		typed = strings.TrimSpace(typed)
		if typed == "" {
			return
		}
		if cancelRun.Current != nil {
			cancelRun.Current()
		}
		base := life.Current
		if base == nil {
			base = app.Context()
		}
		ctx, cancel := context.WithCancel(base)
		cancelRun.Current = cancel
		id := seq.Add(1)
		setBusy(true)
		setProblem("")
		go func() {
			defer cancel()
			conn, err := app.Conn()
			var got *approvalsv1.TestResponse
			if err == nil {
				got, err = approvalsv1connect.NewApprovalsServiceClient(conn).Test(ctx, &approvalsv1.TestRequest{Command: typed, Backend: place,
					Session: p.session})
			}
			if ctx.Err() != nil || seq.Load() != id {
				return
			}
			setBusy(false)
			if err != nil {
				setProblem(app.Say(err))
				return
			}
			setAnswer(got)
		}()
	}
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		test(p.command, p.backend)
		return func() {
			if cancelRun.Current != nil {
				cancelRun.Current()
			}
			cancel()
		}
	}, m.OnMount)

	choices := []m.Choice[string]{{Label: w.T("Where the profile runs commands"), Value: ""}}
	for _, place := range places.Value.GetBackends() {
		badge := ""
		if place.GetSelected() {
			badge = w.T("in use")
		}
		choices = append(choices, m.Choice[string]{Label: cmp.Or(place.GetTitle(), place.GetName()), Value: place.GetName(),
			Description: place.GetState(), Badge: badge})
	}
	rows := []m.Node{
		m.Text(w.T("See whether a command runs, asks you first or is refused, without running it."),
			m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
		m.Col(m.Props{Style: m.NewStyle().WPct(100)},
			m.Text(w.T("Command"), kit.Line().FGColor(th.FG)),
			m.Input(m.InputProps{ID: "approvals-check-command", AutoFocus: true, Value: &command, Placeholder: "git push origin main",
				OnChange: func(next string) { setCommand(next); setProblem("") }, OnSubmit: func(typed string) { test(typed, backend) },
				Style: m.NewStyle().WPct(100)})),
		m.Col(m.Props{Style: m.NewStyle().WPct(100)},
			m.Text(w.T("Where it runs"), kit.Line().FGColor(th.FG)),
			m.Select(m.SelectProps[string]{ID: "approvals-check-backend", Options: choices, Value: &backend, Compact: true,
				OnChange: func(next string) { setBackend(next); test(command, next) }, Style: m.NewStyle().WPct(100)})),
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	if answer != nil {
		label, tone := approvalsVerdict(w, answer.GetVerdict())
		isolated := ""
		if answer.GetIsolated() {
			isolated = w.T("An isolated sandbox, where only the blocked rules and the self-protection guard apply")
		}
		// The rules read the command in other forms too, which are worth showing only where they differ from the command itself.
		variants := make([]m.Node, 0, len(answer.GetVariants()))
		for n, variant := range answer.GetVariants() {
			if strings.TrimSpace(variant) != strings.TrimSpace(answer.GetCommand()) {
				variants = append(variants, m.Box(m.Props{Key: strconv.Itoa(n)}, kit.Block(th, variant)))
			}
		}
		read := answer.GetCommand()
		if strings.TrimSpace(read) == strings.TrimSpace(command) {
			read = ""
		}
		rows = append(rows,
			m.Text(label, kit.Line().Bold().FGColor(kit.Tone(th, tone))),
			m.Text(kit.Clean(answer.GetDetail()), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)),
			kit.Facts([]kit.Fact{
				{Name: w.T("Checked as"), Value: read, Code: true},
				{Name: w.T("Rule"), Value: answer.GetRule(), Code: true},
				{Name: w.T("Runs in"), Value: cmp.Or(answer.GetBackendTitle(), answer.GetBackend())},
				{Name: w.T("Sandbox"), Value: isolated},
			}),
			kit.Part(th, w.T("Read as"), variants...),
		)
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: w.T("Check a command"), Width: kit.DialogWidth(win.W, 88), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "approvals-check-close", Label: w.T("Close"), Variant: m.ButtonFlat, Compact: true, OnClick: p.close}),
			m.Button(m.ButtonProps{ID: "approvals-check-run", Label: w.T("Check"), Variant: m.ButtonSolid, Compact: true, Loading: busy,
				OnClick: func() { test(command, backend) }}),
		),
	}, m.ScrollView(m.ScrollViewProps{Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})

// approvalsVerdict says in the window's language what the approval rules decided for a command, and its tone.
func approvalsVerdict(w *lang.Language, verdict string) (string, core.Tone) {
	switch verdict {
	case "allow":
		return w.T("Runs without asking"), core.ToneGood
	case "ask-approval":
		return w.T("Asks you first"), core.ToneWarn
	case "hardline-deny":
		return w.T("Always refused"), core.ToneError
	case "user-deny":
		return w.T("Refused by your rules"), core.ToneError
	}
	return verdict, core.ToneInfo
}
