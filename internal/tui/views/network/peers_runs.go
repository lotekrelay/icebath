package network

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// useRuns follows the runs on all peers or on one target, newest first. It also returns a function that fetches the list right away.
func useRuns(c *state.Ctx, target string) (kit.Query[*peersv1.RunsResponse], func(ctx context.Context) error) {
	env := kit.Use(c)
	live := kit.UseFollow(c, func(ctx context.Context, each func(*peersv1.RunsResponse)) *icebath.Follower {
		// The follower may report the first list before FollowPeerRuns returns, so the callback waits until runs is set.
		started := make(chan struct{})
		var runs *icebath.Listing[peersv1.StartedRun]
		runs = env.Client.FollowPeerRuns(ctx, &peersv1.WatchRunsRequest{Target: target}, func(icebath.ListChange[peersv1.StartedRun]) {
			<-started
			each(&peersv1.RunsResponse{Runs: slices.Clone(runs.Items())})
		}, icebath.FollowOptions{})
		close(started)
		return runs.Follower
	}, target)
	return useAsked(c, live, func(ctx context.Context) (*peersv1.RunsResponse, error) {
		return peerService(env).Runs(ctx, &peersv1.RunsRequest{Target: target})
	})
}

// going returns the number of runs that have not ended.
func going(r *peersv1.RunsResponse) int {
	n := 0
	for _, run := range r.GetRuns() {
		if !run.GetFinished() {
			n++
		}
	}
	return n
}

// runKey returns a run's unique key. A run ID is unique only on its own peer, so the key includes the target.
func runKey(run *peersv1.StartedRun) string {
	return run.GetTarget() + "\x00" + run.GetRun()
}

// runNamed returns the run with an ID on the target's peer, or nil. It ignores the target's profile, because the server omits the
// profile from a run's target when it is the peer's saved profile.
func runNamed(runs []*peersv1.StartedRun, target, id string) *peersv1.StartedRun {
	peer, _, _ := strings.Cut(target, "/")
	for _, run := range runs {
		on, _, _ := strings.Cut(run.GetTarget(), "/")
		if run.GetRun() == id && strings.EqualFold(on, peer) {
			return run
		}
	}
	return nil
}

// runStatus returns a run status as text, with its tone.
func runStatus(status string) (string, style.Tone) {
	switch status {
	case "":
		return kit.T("Not loaded yet"), style.Neutral
	case "queued":
		return kit.T("Waiting"), style.Neutral
	case "started", "running":
		return kit.T("Running"), style.Primary
	case "waiting_for_approval":
		return kit.T("Needs approval"), style.Warning
	case "stopping":
		return kit.T("Stopping"), style.Warning
	case "completed":
		return kit.T("Completed"), style.Success
	case "failed":
		return kit.T("Failed"), style.Danger
	case "cancelled":
		return kit.T("Stopped"), style.Neutral
	}
	return kit.Humanize(status), style.Neutral
}

// peerRuns is the page that shows one peer's runs.
var peerRuns = component.New(func(_ *state.Ctx, p *peersv1.Peer) element.Node {
	return kit.Body(kit.BodyProps{}, runsTab(runsTabProps{peers: []*peersv1.Peer{p}, target: p.GetName()}))
})

// runsTabProps are the props of runsTab.
type runsTabProps struct {
	peers  []*peersv1.Peer
	target string // The peer, or peer/profile, to show at first. Empty shows all runs.
}

// runsTab is the table of runs on all peers or on one peer.
var runsTab = component.New(func(c *state.Ctx, props runsTabProps) element.Node {
	env := kit.Use(c)
	target, setTarget := state.UseState(c, props.target)
	runs, _ := useRuns(c, target)
	about := kit.T("The runs that were started from here. The server follows each run until it ends.")
	if target != "" {
		about = kit.T("The runs on %s that were started from here.", target)
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		{Label: kit.T("Choose a peer"), Key: "t", Do: func() {
			options := []kit.Choice{{Value: "", Label: kit.T("All peers")}}
			for _, p := range props.peers {
				options = append(options, kit.Choice{Value: p.GetName(), About: p.GetUrl()})
			}
			env.Choose(kit.Choosing{Title: kit.T("Show runs on"), Options: options, Custom: true,
				Pick: func(_ context.Context, value string) error {
					setTarget(value)
					return nil
				}})
		}},
		{Label: kit.T("Look up a run"), Key: "l", Do: func() { askLookup(env, props.peers, target) }},
	}}, kit.Load(runs, func(r *peersv1.RunsResponse) element.Node {
		return lead(runTable(runTableProps{runs: r.GetRuns(), peers: props.peers}))
	}))
})

// runTableProps are the props of runTable.
type runTableProps struct {
	runs  []*peersv1.StartedRun
	peers []*peersv1.Peer
}

// runTable shows runs on peers in a table.
var runTable = component.New(func(c *state.Ctx, props runTableProps) element.Node {
	env := kit.Use(c)
	return kit.Table(kit.TableProps[*peersv1.StartedRun]{
		Label: kit.T("Runs"), Items: props.runs, Key: runKey, Filter: len(props.runs) > 8, Selected: useRow(c, props.runs, runKey, ""),
		Empty: kit.T("There are no runs yet. Choose \"Run a prompt\" to start a run on a peer."),
		Columns: []kit.Column[*peersv1.StartedRun]{
			{Title: kit.T("State"), Width: 15, Text: func(run *peersv1.StartedRun) string {
				said, _ := runStatus(run.GetStanding().GetStatus())
				return said
			}, Tone: func(run *peersv1.StartedRun) style.Tone {
				_, tone := runStatus(run.GetStanding().GetStatus())
				return tone
			}},
			{Title: kit.T("Peer"), Width: style.Fr(1), Text: (*peersv1.StartedRun).GetTarget},
			{Title: kit.T("Prompt"), Width: style.Fr(3), Text: (*peersv1.StartedRun).GetText},
			{Title: kit.T("Started"), Width: 16, Text: func(run *peersv1.StartedRun) string { return kit.Short(at(run.GetStarted())) }},
		},
		OnOpen: func(run *peersv1.StartedRun) { openRun(env, run.GetTarget(), run.GetRun()) },
		Actions: func(run *peersv1.StartedRun) []kit.Action {
			return runActions(env, props.peers, run.GetTarget(), run.GetRun(), run, run.GetStanding(), nil)
		},
	})
})

// runActions returns the actions for a run. The kept argument is the run's record on the server, or nil if there is no record.
// After forgetting the run, they call leave.
func runActions(env *kit.Env, peers []*peersv1.Peer, target, id string, kept *peersv1.StartedRun, now *peersv1.Standing, leave func()) []kit.Action {
	ended := kept.GetFinished() || slices.Contains([]string{"completed", "failed", "cancelled"}, now.GetStatus())
	return []kit.Action{
		{Label: kit.T("Stop the run"), Key: "x", Tone: style.Danger, Hidden: ended,
			Confirm: kit.T("Stop the run on %s? The agent's work so far is kept.", target),
			Run: func(ctx context.Context) error {
				answer, err := peerService(env).Stop(ctx, &peersv1.StopRequest{Target: target, Run: id, RequestId: uuid.NewString()})
				if err == nil {
					said, tone := runStatus(answer.GetStanding().GetStatus())
					env.Notify(tone, kit.T("Run on %s", target), said)
				}
				return err
			}},
		{Label: kit.T("Continue its session"), Key: "n", Hidden: !ended || now.GetSession() == "", Do: func() {
			askRun(env, peers, &peersv1.RunRequest{Target: target, Session: now.GetSession()})
		}},
		{Label: kit.T("Copy the answer"), Key: "y", Hidden: now.GetOutput() == "", Do: func() { env.Copy(now.GetOutput()) }},
		{Label: kit.T("Forget"), Key: "f", Tone: style.Danger, Hidden: kept == nil,
			Confirm: kit.T("Forget this run? Its prompt and answer are removed from this list. The run itself continues on the peer."),
			Run: func(ctx context.Context) error {
				answer, err := peerService(env).Forget(ctx, &peersv1.ForgetRequest{Target: target, Run: id, RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				if answer.GetForgot() {
					env.Done(kit.T("The run is forgotten"))
				} else {
					env.Notify(style.Neutral, kit.T("The run was already forgotten"), "")
				}
				if leave != nil {
					leave()
				}
				return nil
			}},
	}
}

// targetChoices returns the peers as options for a run's target.
func targetChoices(peers []*peersv1.Peer) []kit.Choice {
	options := make([]kit.Choice, len(peers))
	for i, p := range peers {
		options[i] = kit.Choice{Value: p.GetName(), About: p.GetUrl()}
		if !p.GetKeyed() {
			options[i].Badge = kit.T("no key")
		}
	}
	return options
}

// askRun asks for a prompt and runs it on a peer. The run's page then shows the progress.
func askRun(env *kit.Env, peers []*peersv1.Peer, request *peersv1.RunRequest) {
	if request.GetTarget() == "" && len(peers) > 0 {
		request.Target = peers[0].GetName()
	}
	target := kit.T("Where the prompt runs.")
	options := targetChoices(peers)
	if request.GetTarget() != "" && !slices.ContainsFunc(options, func(o kit.Choice) bool { return o.Value == request.GetTarget() }) {
		options = append(options, kit.Choice{Value: request.GetTarget()})
	}
	env.Ask(kit.T("Run a prompt on a peer"), kit.FormProps{
		Message: request, Yes: kit.T("Run"), Tone: style.Primary, Choices: map[string][]kit.Choice{"target": options}, Lines: []string{"text"},
		Labels: map[string]string{
			"target": kit.T("Peer"), "text": kit.T("Prompt"), "key": kit.T("Key to prevent duplicate runs"), "session": kit.T("Session on the peer"),
		},
		Hints: map[string]string{
			"target":  target,
			"text":    kit.T("The task for the peer's agent."),
			"key":     kit.T("A second run with the same key returns the first run. If you leave it empty, the server creates a key."),
			"session": kit.T("An existing session's ID. The run continues that session. If you leave it empty, the run gets a new session."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			sent := m.(*peersv1.RunRequest)
			answer, err := peerService(env).Run(ctx, sent)
			if err != nil {
				return err
			}
			title := kit.T("Run on %s", sent.GetTarget())
			switch {
			case answer.GetReplayed():
				env.Notify(style.Warning, title, kit.T("A run with the key %s already exists, so that run is shown.", answer.GetKey()))
			case !answer.GetDurable():
				env.Notify(style.Success, title, kit.T("Started. The peer forgets the key when it restarts, so do not send the prompt again with the same key."))
			default:
				env.Notify(style.Success, title, kit.T("Started."))
			}
			openRun(env, sent.GetTarget(), answer.GetRun())
			return nil
		},
	})
}

// askLookup asks for a run ID on a peer and shows that run's status. The run can also be started from somewhere else.
func askLookup(env *kit.Env, peers []*peersv1.Peer, target string) {
	if target == "" && len(peers) > 0 {
		target = peers[0].GetName()
	}
	env.Ask(kit.T("Look up a run"), kit.FormProps{
		Message: &peersv1.StatusRequest{Target: target}, Yes: kit.T("Look up"), Tone: style.Primary,
		Labels: map[string]string{"target": kit.T("Peer"), "run": kit.T("Run")},
		Hints: map[string]string{
			"target": kit.T("The name of a peer. To use a profile other than the peer's saved profile, add a slash and the profile's name."),
			"run":    kit.T("The run's ID on the peer."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			asked := m.(*peersv1.StatusRequest)
			answer, err := peerService(env).Status(ctx, asked)
			if err == nil {
				openRun(env, asked.GetTarget(), kit.Or(answer.GetStanding().GetRun(), asked.GetRun()))
			}
			return err
		},
	})
}

// openRun opens a run's page.
func openRun(env *kit.Env, target, id string) {
	env.Push(kit.T("Run on %s", target), runPage(runPageProps{target: target, id: id}))
}

// runPageProps are the props of runPage.
type runPageProps struct {
	target string
	id     string
}

// runPage shows a run's prompt, status and answer, and updates while the run is in progress. It is set in init because the page can
// start another run, which opens this kind of page again.
var runPage func(props runPageProps, children ...element.Node) *element.Element

func init() {
	runPage = component.New(renderRun)
}

// renderRun renders a run's page. It asks the peer for the run's status when the page opens.
func renderRun(c *state.Ctx, props runPageProps) element.Node {
	env := kit.Use(c)
	runs, _ := useRuns(c, "")
	listed := usePeers(c)
	asked := kit.UseQuery(c, func(ctx context.Context) (*peersv1.StatusResponse, error) {
		return peerService(env).Status(ctx, &peersv1.StatusRequest{Target: props.target, Run: props.id})
	}, props)
	kept := runNamed(runs.Value.GetRuns(), props.target, props.id)
	now := asked.Value.GetStanding()
	if kept != nil {
		now = kept.GetStanding()
	}
	target := kit.Or(kept.GetTarget(), props.target)
	actions := append([]kit.Action{{Label: kit.T("Ask the peer again"), Key: "r", Do: asked.Reload}},
		runActions(env, listed.Value.GetPeers(), target, props.id, kept, now, func() { env.Back() })...)
	return kit.Body(kit.BodyProps{Actions: actions}, runContent(runs.Loaded, target, props.id, kept, now, asked))
}

// runContent shows a run's known details. Before the first status arrives, it shows a loading line or the error.
func runContent(listed bool, target, id string, kept *peersv1.StartedRun, now *peersv1.Standing, asked kit.Query[*peersv1.StatusResponse]) element.Node {
	if now == nil {
		if asked.Err != nil && listed {
			return kit.Failed(asked.Err, asked.Reload)
		}
		return kit.Loading("")
	}
	said, tone := runStatus(now.GetStatus())
	var trouble, waiting, prompt, answer element.Node
	switch {
	case asked.Err != nil:
		trouble = kit.Banner(style.Warning, kit.Said(asked.Err))
	case kept.GetProblem() != "":
		trouble = kit.Banner(style.Warning, kept.GetProblem())
	}
	if n := now.GetWaiting(); n > 0 {
		waiting = kit.Banner(style.Warning, kit.N(n, "The run is waiting for %d approval. Someone has to approve it on the peer.",
			"The run is waiting for %d approvals. Someone has to approve them on the peer.", n))
	}
	if kept.GetText() != "" {
		prompt = kit.Section(kit.T("Prompt"), component.Text(kept.GetText()))
	}
	switch {
	case now.GetError() != "":
		answer = kit.Section(kit.T("Error"), kit.Toned(now.GetError(), style.Danger))
	case now.GetOutput() != "":
		answer = kit.Section(kit.T("Answer"), component.Markdown(component.MarkdownProps{Content: now.GetOutput(), WrapCode: true}))
	}
	followed := ""
	if kept.GetFollowed() {
		followed = kit.T("Yes, until the run ends")
	}
	return scroll(
		stack(trouble, waiting),
		kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
			kit.Fact{Label: kit.T("Peer"), Value: target},
			kit.Fact{Label: kit.T("Started"), Value: when(kept.GetStarted())},
			kit.Fact{Label: kit.T("Last updated"), Value: when(kept.GetRead())},
			kit.Fact{Label: kit.T("Followed"), Value: followed},
			kit.Fact{Label: kit.T("Run"), Value: id},
			kit.Fact{Label: kit.T("Session on the peer"), Value: kit.Or(now.GetSession(), kept.GetSession())},
			kit.Fact{Label: kit.T("Key"), Value: kept.GetKey(), Hint: kit.T("A second run with this key returns this run.")},
		),
		prompt,
		answer,
	)
}
