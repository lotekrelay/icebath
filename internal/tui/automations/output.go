package automations

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// spoken names a run whose answer is read.
type spoken struct {
	run, session, source string
	reply                string // The start of the answer, which the list of runs carries.
	started              int64  // When it started, in milliseconds.
	active               bool
}

func spokenOf(r *runnerv1.Run) spoken {
	return spoken{run: r.GetId(), session: r.GetSession(), source: r.GetSource(), reply: r.GetReply(), started: r.GetStarted().AsTime().UnixMilli(), active: active(r.GetState())}
}

func spokenBy(a *runnerv1.Attempt) spoken {
	return spoken{run: a.GetRun(), session: a.GetSession(), source: a.GetSource(), started: started(a).AsTime().UnixMilli(), active: a.GetStatus() == "running" || a.GetStatus() == "claimed"}
}

// answer is what a run said.
type answer struct {
	text  string
	whole bool // It is all of it, and not the start alone.
}

// useAnswer is a hook that reads what a run said in full. The list of runs carries the start alone. The rest is in the run's conversation,
// or in the output a scheduled job saved when it ran no agent.
func useAnswer(c *state.Ctx, s spoken) link.Data[answer] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (answer, error) { return s.read(ctx, conn) }, s)
}

func (s spoken) read(ctx context.Context, conn link.Conn) (answer, error) {
	start := answer{text: s.reply}
	if s.active {
		return start, nil
	}
	if s.session != "" {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Get(ctx, &sessionsv1.GetRequest{Id: s.session})
		if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
			return start, err
		}
		if text := s.among(got.GetMessages()); text != "" {
			return answer{text, true}, nil
		}
	}
	if s.source != "cron" {
		return start, nil
	}
	text, err := s.saved(ctx, conn)
	if err != nil {
		return start, err
	}
	if text != "" {
		return answer{text, true}, nil
	}
	return start, nil
}

// among finds the run's answer in its conversation. Several runs can share one, and then the answer of this run begins like its reply.
func (s spoken) among(all []*sessionsv1.Message) string {
	head := []rune(strings.TrimSpace(s.reply))
	begins := string(head[:min(len(head), 60)])
	for _, m := range slices.Backward(all) {
		if text := m.GetText(); m.GetRole() == sessionsv1.Role_ROLE_ASSISTANT && text != "" && strings.HasPrefix(strings.TrimSpace(text), begins) {
			return text
		}
	}
	return ""
}

// saved returns the output the scheduled job saved for the run, empty when it saved none. The job names its outputs by when they started.
func (s spoken) saved(ctx context.Context, conn link.Conn) (string, error) {
	const near = 2 * time.Minute
	job, err := originOf(ctx, conn, s.run)
	if err != nil || job == "" {
		return "", err
	}
	cron := cronv1connect.NewCronServiceClient(conn)
	listed, err := cron.Outputs(ctx, &cronv1.JobRequest{Id: job})
	if connect.CodeOf(err) == connect.CodeNotFound {
		return "", nil // The job was removed, and its outputs with it.
	}
	if err != nil {
		return "", err
	}
	path, best := "", near
	for _, o := range listed.GetOutputs() {
		if off := o.GetAt().AsTime().Sub(time.UnixMilli(s.started)).Abs(); off < best {
			path, best = o.GetPath(), off
		}
	}
	if path == "" {
		return "", nil
	}
	text, err := cron.Output(ctx, &cronv1.OutputRequest{Id: job, Path: path})
	return text.GetText(), err
}

// originOf returns what a run belongs to: the ID of a scheduled job, the name of a webhook, the conversation of a loop, or a batch with the
// row, such as "greetings/3". It is empty when the record does not hold the run.
func originOf(ctx context.Context, conn link.Conn, run string) (string, error) {
	if run == "" {
		return "", errors.New("The server gave this run no ID.")
	}
	all, err := runnerv1connect.NewRunnerServiceClient(conn).Attempts(ctx, &runnerv1.AttemptsRequest{Run: run, Kind: "run", Limit: 1})
	if err != nil || len(all.GetAttempts()) == 0 {
		return "", err
	}
	return all.GetAttempts()[0].GetOrigin(), nil
}

// said shows what a run said under a heading of its own.
var said = component.New(func(c *state.Ctx, s spoken) element.Node {
	return ui.Show(useAnswer(c, s), func(a answer) element.Node {
		switch {
		case a.text == "" && s.active:
			return ui.Quiet("It has said nothing yet. Its answer shows here once it ended, and the conversation shows it at work.", ui.Prose)
		case a.text == "":
			return ui.Quiet("This run left no output.")
		case !a.whole && !s.active:
			return stack(prose(a.text), ui.Quiet("This is the start of what it said. The server kept no more of it.", ui.Prose))
		}
		return prose(a.text)
	})
})
