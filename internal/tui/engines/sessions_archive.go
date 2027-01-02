package engines

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// sessionArchiveShort is how many conditions show before "More conditions".
const sessionArchiveShort = 4

type sessionArchiveState struct {
	Rev        uint64
	Loaded     bool
	Busy       bool
	Err        string
	Conditions []*sessionsv1.Condition
	Values     map[string]string
	Problems   map[string]string

	Filter  *sessionsv1.Filter
	Every   bool
	Summary string
	Matches *sessionsv1.ArchiveResponse
}

// SessionArchiveDialogProps configures the bulk archive dialog.
type SessionArchiveDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnNotice func(string)
}

// SessionArchiveDialog archives every session matching a set of conditions after listing the matches.
var SessionArchiveDialog = component.New(func(c *state.Ctx, p SessionArchiveDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(sessionArchiveState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	showAll, setShowAll := state.UseState(c, false)

	update := func(fn func(*sessionArchiveState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	run := func(call func(ctx context.Context, svcs *rt.Services) error) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Sessions == nil {
			update(func(s *sessionArchiveState) { s.Loaded, s.Err = true, "Disconnected from server" })
			return
		}
		update(func(s *sessionArchiveState) { s.Busy, s.Err = true, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			err := call(bg, svcs)
			update(func(s *sessionArchiveState) {
				s.Loaded, s.Busy = true, false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				}
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		update(func(s *sessionArchiveState) { *s = sessionArchiveState{Rev: s.Rev} })
		run(func(ctx context.Context, svcs *rt.Services) error {
			resp, err := svcs.Sessions.Conditions(ctx, &sessionsv1.ConditionsRequest{Use: sessionsv1.FilterUse_FILTER_USE_ARCHIVE})
			if err != nil {
				return err
			}
			update(func(s *sessionArchiveState) {
				s.Conditions = resp.GetConditions()
				s.Values = map[string]string{}
				for _, cond := range s.Conditions {
					s.Values[cond.GetKey()] = cond.GetValue()
				}
			})
			return nil
		})
		return nil
	}, state.On(p.Runtime, shell.Profile))

	setValue := func(key, v string) {
		update(func(s *sessionArchiveState) {
			next := make(map[string]string, len(s.Values)+1)
			for k, old := range s.Values {
				next[k] = old
			}
			next[key] = v
			s.Values = next
			problems := map[string]string{}
			for k, old := range s.Problems {
				if k != key {
					problems[k] = old
				}
			}
			s.Problems = problems
		})
	}
	findMatches := func() {
		if snap.Busy {
			return
		}
		values := map[string]string{}
		for k, v := range snap.Values {
			if v = strings.TrimSpace(v); v != "" && v != "false" {
				values[k] = v
			}
		}
		use := sessionsv1.FilterUse_FILTER_USE_ARCHIVE
		// The archive use refuses a filter with only an idle time. The matches are listed first, so allow it here.
		_, idle := values["idle"]
		every := idle && len(values) == 1
		if every {
			use = sessionsv1.FilterUse_FILTER_USE_UNSPECIFIED
		}
		zone := time.Local.String()
		if zone == "Local" {
			zone = ""
		}
		run(func(ctx context.Context, svcs *rt.Services) error {
			parsed, err := svcs.Sessions.ParseFilter(ctx, &sessionsv1.ParseFilterRequest{Values: values, Use: use, Base: p.Runtime.CWD(), Zone: zone})
			if err != nil {
				return err
			}
			problems := map[string]string{}
			var general []string
			for _, pr := range parsed.GetProblems() {
				if pr.GetKey() == "" {
					general = append(general, pr.GetError())
				} else {
					problems[pr.GetKey()] = pr.GetError()
				}
			}
			update(func(s *sessionArchiveState) { s.Problems = problems })
			if len(general) > 0 {
				return errors.New(strings.Join(general, "\n"))
			}
			if len(problems) > 0 || parsed.GetFilter() == nil {
				return nil
			}
			matches, err := svcs.Sessions.Archive(ctx, &sessionsv1.ArchiveRequest{Filter: parsed.GetFilter(), Every: every, DryRun: true})
			if err != nil {
				return err
			}
			update(func(s *sessionArchiveState) {
				s.Filter, s.Every, s.Summary, s.Matches = parsed.GetFilter(), every, parsed.GetSummary(), matches
			})
			return nil
		})
	}
	archive := func() {
		filter, every := snap.Filter, snap.Every
		if snap.Busy || filter == nil {
			return
		}
		run(func(ctx context.Context, svcs *rt.Services) error {
			resp, err := svcs.Sessions.Archive(ctx, &sessionsv1.ArchiveRequest{Filter: filter, Every: every, RequestId: rand.Text()})
			if err != nil {
				return err
			}
			msg := "Archived " + countSessions(int(resp.GetArchived()))
			if left := sessionsLeftOut(resp); left != "" {
				msg += ". " + left
			}
			if p.OnNotice != nil {
				p.OnNotice(msg)
			}
			if p.OnClose != nil {
				p.OnClose()
			}
			p.Runtime.RefreshSessions()
			return nil
		})
	}

	var body []element.Node
	var actions []element.Node
	if snap.Err != "" {
		body = append(body, sessionError(t, snap.Err))
	}
	switch {
	case !snap.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading conditions..."))
		actions = append(actions, kit.SecondaryBtn("sess-archive-cancel", "Cancel", style.ToneAuto, p.OnClose))

	case snap.Matches != nil:
		matches := snap.Matches.GetSessions()
		head := countSessions(len(matches))
		if len(matches) == 0 {
			head = "No matching sessions"
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(head, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			kit.TextOrNil(snap.Summary, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			kit.TextOrNil(sessionsLeftOut(snap.Matches), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		))
		var rows []element.Node
		for i, s := range matches {
			if i > 0 {
				rows = append(rows, kit.Hairline(t, 1))
			}
			when := ""
			if s.GetUpdated() != nil {
				when = sessionTime(s.GetUpdated().AsTime())
			}
			rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Text(sessionName(s), style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate}),
				component.Text(when, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			))
		}
		if len(rows) > 0 {
			body = append(body,
				kit.Hairline(t, 1),
				component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...),
			)
		}
		actions = append(actions, kit.SecondaryBtn("sess-archive-back", "Back", style.ToneAuto, func() {
			update(func(s *sessionArchiveState) { s.Matches, s.Filter, s.Err = nil, nil, "" })
		}))
		if len(matches) > 0 {
			actions = append(actions, kit.PrimaryBtn("sess-archive-run", "Archive "+countSessions(len(matches)), style.Primary, archive))
		}

	default:
		var condRows []element.Node
		for i, cond := range snap.Conditions {
			// A condition with a value or a problem stays visible.
			if !showAll && i >= sessionArchiveShort && snap.Values[cond.GetKey()] == cond.GetValue() && snap.Problems[cond.GetKey()] == "" {
				continue
			}
			if len(condRows) > 0 {
				condRows = append(condRows, kit.Hairline(t, 1))
			}
			condRows = append(condRows, renderSessionCondition(t, cond, snap.Values[cond.GetKey()], snap.Problems[cond.GetKey()], i == 0, snap.Busy, setValue, findMatches))
		}
		if len(condRows) > 0 {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, condRows...))
		}
		if !showAll && len(snap.Conditions) > sessionArchiveShort {
			body = append(body, kit.PlainBtn("sess-archive-more", "More conditions", t.Primary, true, func() { setShowAll(true) }))
		}
		actions = append(actions,
			kit.SecondaryBtn("sess-archive-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("sess-archive-find", "Find sessions", style.Primary, findMatches),
		)
	}

	var height style.Dimension
	var content element.Node = component.Col(component.Props{Width: style.Full, Gap: 1}, body...)
	if showAll || snap.Matches != nil || vp.H < kit.RoomyFrom {
		height = sessionDialogHeight(vp)
		viewKey := "form"
		if snap.Matches != nil {
			viewKey = "matches"
		}
		content = kit.KeyedScrollBody("sess-archive-"+viewKey, false, body...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "sess-archive-dialog",
		Title:    "Archive sessions",
		MaxWidth: 72,
		Height:   height,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, content)
})

func countSessions(n int) string {
	if n == 1 {
		return "1 session"
	}
	return fmt.Sprintf("%d sessions", n)
}

func sessionsLeftOut(r *sessionsv1.ArchiveResponse) string {
	var parts []string
	if n := r.GetPinned(); n > 0 {
		parts = append(parts, fmt.Sprintf("%d pinned", n))
	}
	if n := r.GetOwned(); n > 0 {
		parts = append(parts, fmt.Sprintf("%d in use", n))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Skipped: " + strings.Join(parts, ", ")
}

func renderSessionCondition(t style.Theme, cond *sessionsv1.Condition, value, problem string, first, disabled bool, set func(key, v string), onSubmit func()) element.Node {
	key := cond.GetKey()
	id := "sess-archive-cond-" + key

	var control element.Node
	switch cond.GetKind() {
	case sessionsv1.ConditionKind_CONDITION_KIND_SWITCH:
		control = component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: id, Disabled: disabled},
				Value: state.Bind(value == "true", func(on bool) {
					if on {
						set(key, "true")
					} else {
						set(key, "false")
					}
				}),
			},
		})
	case sessionsv1.ConditionKind_CONDITION_KIND_CHOICE:
		opts := []component.Choice[string]{{Item: component.Item{Label: "Any"}, Value: ""}}
		for _, ch := range cond.GetChoices() {
			opts = append(opts, component.Choice[string]{Item: component.Item{Label: ch.GetTitle(), Description: ch.GetHelp()}, Value: ch.GetValue()})
		}
		control = component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat, Disabled: disabled},
				Value: state.Bind(value, func(v string) { set(key, v) }),
			},
			Choices: component.Choices[string]{Options: opts},
		})
	default:
		control = component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: first, Disabled: disabled},
					Value: state.Bind(value, func(v string) { set(key, v) }),
				},
				OnSubmit: func(string) { onSubmit() },
			},
			Suffix: cond.GetUnit(),
		})
	}

	help, helpFG := cond.GetHelp(), t.FGSecondary
	if problem != "" {
		help, helpFG = problem, t.Danger
	}
	return component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
		component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0},
			component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord},
				text.Span{Text: cond.GetTitle(), Ink: style.Ink{FG: t.FG, Attrs: style.Bold}},
			),
			component.Text(help, style.Style{FG: helpFG, TextWrap: style.WrapWord}),
		),
		component.Box(component.Props{Width: style.Cells(24), FlexShrink: style.Off}, control),
	)
}
