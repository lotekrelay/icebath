package install

import (
	"context"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type planProps struct {
	options    *updatev1.Options
	setOptions func(*updatev1.Options)
	reload     func() // Reloads the status.
}

// planTab shows what an update would do and runs the update.
var planTab = component.New(func(c *state.Ctx, props planProps) element.Node {
	env := kit.Use(c)
	plan := kit.UseQuery(c, func(ctx context.Context) (*updatev1.PlanResponse, error) {
		return updater(env).Plan(ctx, &updatev1.PlanRequest{Options: props.options})
	}, props.options)
	p := plan.Value
	done := func() {
		plan.Reload()
		props.reload()
	}
	question := kit.T("Install the update? icebath replaces its program and restarts the servers that run it.")
	switch {
	case p.GetBack():
		question = kit.T("Install %s, which is older than the installed version? icebath replaces its program and restarts the servers "+
			"that run it.", p.GetVersion())
	case p.GetVersion() != "":
		question = kit.T("Install %s? icebath replaces its program and restarts the servers that run it.", p.GetVersion())
	}
	if props.options.GetNoRestart() {
		question = kit.T("Install the update? icebath replaces its program and leaves the servers running on the old version.")
	}
	if props.options.GetForce() {
		question += " " + kit.T("Work in progress is stopped.")
	}
	return kit.Body(kit.BodyProps{Plain: true},
		toolbar([]kit.Action{
			{Label: kit.T("Install now"), Key: "u", Primary: true, Disabled: !plan.Loaded || p.GetRefusal() != "", Confirm: question,
				Do: func() { applyUpdate(env, props.options, done) }},
			{Label: kit.T("Options"), Key: "o", Do: func() { askOptions(env, props.options, props.setOptions) }},
			{Label: kit.T("Release notes"), Key: "n", Hidden: p.GetPage() == "", Do: func() { env.OpenLink(p.GetPage()) }},
			{Label: kit.T("Reload"), Key: "r", Do: plan.Reload},
		}),
		kit.Load(plan, func(p *updatev1.PlanResponse) element.Node {
			ahead := ""
			if p.GetAhead() > 0 {
				ahead = kit.N(p.GetAhead(), "%d commit", "%d commits", p.GetAhead())
			}
			nothing := ""
			if !p.GetMoves() && p.GetRefusal() == "" {
				nothing = kit.T("An update would change nothing.")
			}
			older := ""
			if p.GetBack() {
				older = kit.T("This goes back to an older version.")
			}
			// If an update is refused, its steps include the refusal, which the banner already shows.
			does := slices.DeleteFunc(slices.Clone(p.GetSaid()), func(line string) bool { return line == p.GetRefusal() })
			return scroll(
				banner(style.Warning, p.GetRefusal()),
				banner(style.Success, nothing),
				banner(style.Warning, older),
				banner(style.Warning, p.GetWaits()),
				section(kit.T("Planned steps"), bullets(does)),
				kit.Facts(
					kit.Fact{Label: kit.T("Version"), Value: p.GetVersion()},
					kit.Fact{Label: kit.T("Channel"), Value: p.GetChannel()},
					kit.Fact{Label: kit.T("New commits"), Value: ahead},
					kit.Fact{Label: kit.T("Verified by"), Value: p.GetChecked()},
					kit.Fact{Label: kit.T("Release notes"), Value: p.GetPage()},
				),
				section(kit.T("Options"), kit.Facts(optionFacts(props.options)...)),
			)
		}),
	)
})

// optionFacts lists the update options that are set.
func optionFacts(o *updatev1.Options) []kit.Fact {
	return []kit.Fact{
		{Label: kit.T("Channel, only this time"), Value: o.GetChannel()},
		{Label: kit.T("Branch, only this time"), Value: o.GetBranch()},
		{Label: kit.T("Backup"), Value: backupMode(o.GetBackup())},
		{Label: kit.T("Leave the servers running"), Value: yes(o.GetNoRestart())},
		{Label: kit.T("Switch the branch"), Value: yes(o.GetSwitchBranch())},
		{Label: kit.T("Keep the stash"), Value: yes(o.GetKeepStash())},
		{Label: kit.T("Stop work right away"), Value: yes(o.GetForce())},
	}
}

// backupMode describes the backup that is made before an update.
func backupMode(mode string) string {
	switch mode {
	case "off":
		return kit.T("None")
	case "snapshot":
		return kit.T("A snapshot of the settings")
	case "full":
		return kit.T("A full backup")
	}
	return kit.Humanize(mode)
}

// askOptions asks how to update and passes the chosen options to set.
func askOptions(env *kit.Env, now *updatev1.Options, set func(*updatev1.Options)) {
	env.Ask(kit.T("Update options"), kit.FormProps{
		Message: now, Yes: kit.T("Apply"), Hide: []string{"by", "yes"},
		Labels: map[string]string{
			"channel": kit.T("Channel, only this time"), "branch": kit.T("Branch, only this time"), "backup": kit.T("Backup first"),
			"no_restart": kit.T("Leave the servers running"), "switch_branch": kit.T("Switch the source folder to the branch"),
			"keep_stash": kit.T("Keep the stash"), "force": kit.T("Stop work right away"),
		},
		Hints: map[string]string{
			"channel":       kit.T("For example, stable or main. Leave it empty to use this installation's channel."),
			"backup":        kit.T("Leave it empty to follow the settings."),
			"no_restart":    kit.T("They run the old version until they restart."),
			"switch_branch": kit.T("Only for an icebath built from a source folder."),
			"keep_stash":    kit.T("Only for an icebath built from a source folder."),
			"force":         kit.T("The servers that restart do not wait for their work to finish."),
		},
		Choices: map[string][]kit.Choice{"backup": {
			{Value: "off", Label: backupMode("off")}, {Value: "snapshot", Label: backupMode("snapshot")},
			{Value: "full", Label: backupMode("full")},
		}},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			set(m.(*updatev1.Options))
			return nil
		},
	})
}

// comesBack is how long an update waits for the new server after a restart.
const comesBack = 7 * time.Minute

// applyUpdate runs an update as a task and passes the update's question, if any, to the user.
func applyUpdate(env *kit.Env, options *updatev1.Options, done func()) {
	title := kit.T("Update icebath")
	env.Task(kit.Task{Title: title, Done: func(error) { done() }, Run: func(ctx context.Context, log *kit.Log) error {
		question, err := readUpdate(ctx, env, options, log)
		if err != nil || question == "" {
			return err
		}
		log.Say(style.Warning, question)
		answer := make(chan bool, 1)
		asked(env, questionOf(title, question), func(yes bool) { answer <- yes })
		select {
		case yes := <-answer:
			if !yes {
				log.Line(kit.T("Nothing was changed."))
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		sure := proto.CloneOf(options)
		sure.Yes = true
		_, err = readUpdate(ctx, env, sure, log)
		return err
	}})
}

// questionOf returns the question that an update asks before it continues.
func questionOf(title, body string) question {
	return question{title: title, body: body, yes: kit.T("Continue"), tone: style.Warning}
}

// readUpdate runs an update and writes its progress to the log. If the update stopped to ask a question, readUpdate returns the
// question. An update can restart the server that runs it. The new server then reports the outcome to a request with the same ID.
func readUpdate(ctx context.Context, env *kit.Env, options *updatev1.Options, log *kit.Log) (question string, err error) {
	request := &updatev1.ApplyRequest{Options: options, RequestId: uuid.NewString()}
	seen, pause := 0, time.Second
	var lost time.Time
	for {
		at, ended := 0, false
		stream, err := updater(env).Apply(ctx, request)
		if err == nil {
			err = kit.Each(stream, func(e *updatev1.ApplyResponse) {
				at++
				// A reopened stream starts from the first event again, so events that are already in the log are skipped.
				if at <= seen && e.GetQuestion() == "" && e.GetReceipt() == nil {
					return
				}
				seen, lost, pause = max(seen, at), time.Time{}, time.Second
				switch {
				case e.GetLine() != "":
					log.Line(e.GetLine())
				case e.GetStatus() != "":
					log.Progress(e.GetStatus(), 0, 0)
				case e.GetQuestion() != "":
					question, ended = e.GetQuestion(), true
				case e.GetReceipt() != nil:
					ended = true
					logReceipt(log, e.GetReceipt())
				}
			})
		}
		if err == nil || ended && connect.CodeOf(err) == connect.CodeUnavailable {
			return question, nil
		}
		if ctx.Err() != nil || connect.CodeOf(err) != connect.CodeUnavailable {
			return "", err
		}
		if lost.IsZero() {
			lost = time.Now()
		}
		if time.Since(lost) > comesBack {
			return "", err
		}
		log.Progress(kit.T("Waiting for the server to come back"), 0, 0)
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return "", ctx.Err()
		}
		pause = min(pause*2, 10*time.Second)
	}
}

// logReceipt writes an update's outcome and the remaining work to the log.
func logReceipt(log *kit.Log, r *updatev1.Receipt) {
	words, tone := outcome(r.GetOutcome())
	log.Say(tone, words+". "+moved(r))
	if r.GetReason() != "" {
		log.Line(r.GetReason())
	}
	for _, f := range r.GetFollowups() {
		log.Say(style.Warning, kit.T("Left to do: %s", followup(f)))
	}
	for _, f := range r.GetActions() {
		log.Say(style.Warning, kit.T("Your next step: %s", followup(f)))
	}
}
