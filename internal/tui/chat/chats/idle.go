package chats

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type idleProps struct {
	leave  func()
	change func()
}

// trial is what an archive would take: the filter, in the server's words too, and the conversations that match.
type trial struct {
	filter  *sessionsv1.Filter
	summary string
	problem string // What is wrong with the time the person wrote.
	would   *sessionsv1.ArchiveResponse
}

const idleKey = "idle"

// idle archives the conversations nobody used for a while. It shows which ones before it does anything.
var idle = component.New(func(c *state.Ctx, p idleProps) element.Node {
	l, words := state.Use(c, link.Current), link.Words(c)
	typed, write := state.UseState(c, "")
	asked := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.Condition, error) {
		all, err := sessionsv1connect.NewSessionServiceClient(conn).Conditions(ctx, &sessionsv1.ConditionsRequest{Use: sessionsv1.FilterUse_FILTER_USE_ARCHIVE})
		if i := slices.IndexFunc(all.GetConditions(), func(one *sessionsv1.Condition) bool { return one.GetKey() == idleKey }); i >= 0 {
			return all.GetConditions()[i], err
		}
		return &sessionsv1.Condition{Key: idleKey, Title: "Idle"}, err
	})
	condition, _ := asked.Value()
	idle := state.UseDebounce(c, strings.TrimSpace(typed), 300*time.Millisecond)
	if idle == "" {
		idle = condition.GetValue()
	}
	tried := link.Load(c, func(ctx context.Context, conn link.Conn) (trial, error) {
		if idle == "" {
			return trial{}, nil
		}
		sessions := sessionsv1connect.NewSessionServiceClient(conn)
		read, err := sessions.ParseFilter(ctx, &sessionsv1.ParseFilterRequest{Use: sessionsv1.FilterUse_FILTER_USE_UNSPECIFIED, Values: map[string]string{idleKey: idle}, Zone: zone()})
		if err != nil {
			return trial{}, err
		}
		if problems := read.GetProblems(); len(problems) > 0 {
			return trial{problem: problems[0].GetError()}, nil
		}
		would, err := sessions.Archive(ctx, &sessionsv1.ArchiveRequest{Filter: read.GetFilter(), DryRun: true, Every: true})
		return trial{filter: read.GetFilter(), summary: read.GetSummary(), would: would}, err
	}, idle)
	now, has := tried.Value()
	run := link.Do(c, link.Act[*sessionsv1.Filter]{Name: "Archive the idle conversations", Inline: true,
		Done: func(_ *sessionsv1.Filter, out link.Outcome) {
			l.Tell(link.Notice{Tone: out.Tone, Title: out.Said, Body: out.Detail})
			p.change()
			p.leave()
		},
		Call: func(ctx context.Context, conn link.Conn, filter *sessionsv1.Filter) (link.Outcome, error) {
			done, err := sessionsv1connect.NewSessionServiceClient(conn).Archive(ctx, &sessionsv1.ArchiveRequest{Filter: filter, Every: true, RequestId: rand.Text()})
			return link.Outcome{Said: "Archived " + count(words, int(done.GetArchived()), "conversation", "conversations") + ".", Detail: left(done, count(words, int(done.GetOwned()), "conversation", "conversations"), count(words, int(done.GetPinned()), "conversation", "conversations"))}, err
		}})
	matches := now.would.GetSessions()
	does := "Archive"
	if len(matches) > 0 {
		does += " " + count(words, len(matches), "conversation", "conversations")
	}
	archive := ui.Do(does, "", run, now.filter)
	archive.Disabled = archive.Disabled || !has || len(matches) == 0 || idle != cmp.Or(strings.TrimSpace(typed), condition.GetValue())
	var problem error
	if now.problem != "" {
		problem = sentence(now.problem)
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
		component.Input(component.InputProps{Label: cmp.Or(condition.GetTitle(), "Idle"), AutoFocus: true, Value: state.Bind(typed, write), Placeholder: condition.GetValue(), Hint: condition.GetHelp(), Err: problem}),
		ui.Show(tried, func(t trial) element.Node {
			switch {
			case t.problem != "" || t.filter == nil:
				return nil
			case len(t.would.GetSessions()) == 0:
				return ui.Quiet("Nothing to archive: no conversation was "+t.summary+".", ui.Prose)
			}
			list := component.ListProps[*sessionsv1.Session]{Label: "Conversations to archive", Items: t.would.GetSessions(), MaxHeight: 12, MinHeight: style.Cells(min(3, len(t.would.GetSessions()))),
				ItemKey: (*sessionsv1.Session).GetId, ItemText: named,
				Render: func(e component.Entry[*sessionsv1.Session]) element.Node {
					return component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero}, component.Text(named(e.Item), ui.Line, ui.Fill), ui.Quiet(folderOf(e.Item), ui.Line, style.Style{MaxWidth: style.Full / 3}),
						ui.Quiet(moment(words, e.Item.GetUpdated(), time.Now(), false), style.Style{FlexShrink: style.Off}))
				}}
			return component.Col(component.Props{MinHeight: style.Zero}, ui.Heading(count(words, len(t.would.GetSessions()), "conversation", "conversations")+", "+t.summary), component.List(list),
				stays(left(t.would, count(words, int(t.would.GetOwned()), "conversation", "conversations"), count(words, int(t.would.GetPinned()), "conversation", "conversations"))))
		}),
		ui.Show(asked, func(*sessionsv1.Condition) element.Node { return nil }),
		ui.Quiet("An archived conversation is out of the list and can be taken back at any time.", ui.Prose),
		ui.Outcome(run), ui.Buttons(true, archive, ui.Can("Cancel", "", p.leave)))
})

// stays shows what left says, and takes no line for nothing.
func stays(said string) element.Node {
	if said == "" {
		return nil
	}
	return ui.Quiet(said, ui.Prose)
}

// left says which conversations an archive leaves alone.
func left(r *sessionsv1.ArchiveResponse, owned, pinned string) string {
	var parts []string
	if r.GetPinned() > 0 {
		parts = append(parts, pinned+" stay because they are pinned.")
	}
	if r.GetOwned() > 0 {
		parts = append(parts, owned+" stay because they are in use.")
	}
	return strings.Join(parts, " ")
}

// sentence is a sentence of the server as the error of a field.
type sentence string

func (s sentence) Error() string { return string(s) }

// zone returns the name of this computer's time zone when it has one the server can read.
func zone() string {
	if name := time.Local.String(); name != "Local" {
		return name
	}
	return ""
}
