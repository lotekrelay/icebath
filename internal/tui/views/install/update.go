package install

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1/updatev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// updater returns a client for updating the installation on the server's computer.
func updater(env *kit.Env) updatev1connect.UpdateServiceClient {
	return updatev1connect.NewUpdateServiceClient(env.Conn())
}

// Tab IDs in the update view.
const (
	tabStatus    = "status"
	tabPlan      = "plan"
	tabChannels  = "channels"
	tabHistory   = "history"
	tabProcesses = "processes"
)

// updateStart has the values parsed from the /update argument.
type updateStart struct {
	tab     string
	receipt string            // Update ID to show.
	channel string            // Channel to select.
	options *updatev1.Options // Options for the plan.
}

// parseUpdate parses the /update argument: a verb with a name, or update options.
func parseUpdate(arg string) updateStart {
	start := updateStart{tab: tabStatus, options: &updatev1.Options{}}
	words := strings.Fields(arg)
	if len(words) == 0 {
		return start
	}
	if verb := strings.ToLower(words[0]); !strings.HasPrefix(verb, "-") {
		name := ""
		if len(words) > 1 {
			name = words[1]
		}
		switch verb {
		case "plan":
			start.tab = tabPlan
			words = words[1:]
		case "channel", "channels":
			start.tab, start.channel = tabChannels, name
			return start
		case "history":
			start.tab = tabHistory
			return start
		case "show":
			start.tab, start.receipt = tabHistory, name
			return start
		case "fleet", "restart":
			start.tab = tabProcesses
			return start
		default:
			return start
		}
	}
	start.tab = tabPlan
	o := start.options
	for i := 0; i < len(words); i++ {
		name, value, _ := strings.Cut(words[i], "=")
		if value == "" && (name == "--channel" || name == "--branch") && i+1 < len(words) {
			i++
			value = words[i]
		}
		switch name {
		case "--channel":
			o.Channel = value
		case "--branch":
			o.Branch = value
		case "--backup":
			o.Backup = "full"
		case "--no-backup":
			o.Backup = "off"
		case "--no-restart":
			o.NoRestart = true
		case "--switch-branch":
			o.SwitchBranch = true
		case "--keep-stash":
			o.KeepStash = true
		case "--force":
			o.Force = true
		}
	}
	return start
}

// newsMost is the maximum number of notices that the view keeps.
const newsMost = 20

// news collects the server's messages about updates since the view was opened.
type news struct {
	offer    icebath.UpdateNotice // The available newer version, if offered is set.
	offered  bool
	progress string                 // The running update's current step.
	notices  []icebath.UpdateNotice // Newest first.
	turns    int                    // Goes up when the status or the history may have changed.
}

// useNews follows notices about updates. They come from this server, and from updates that another process runs and reports to this
// server.
func useNews(c *state.Ctx) news {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(news)) error {
		heard := state.NewStore(news{})
		change := func(fn func(n *news)) {
			heard.Update(func(n news) news {
				fn(&n)
				return n
			})
			emit(heard.Get())
		}
		notice := func(u icebath.UpdateNotice) {
			change(func(n *news) {
				n.notices = append([]icebath.UpdateNotice{u}, n.notices...)
				n.notices = n.notices[:min(len(n.notices), newsMost)]
				n.progress = ""
				n.turns++
			})
		}
		progress := func(u icebath.UpdateNotice) { change(func(n *news) { n.progress = u.Text }) }
		own := env.Client.FollowUpdates(ctx, &updatev1.WatchRequest{}, notice, progress, icebath.FollowOptions{})
		others := env.Client.FollowUpdates(ctx, &updatev1.WatchRequest{Mine: true}, notice, progress, icebath.FollowOptions{})
		go func() {
			for {
				// The channel is read before the offer, so that a change between the two calls is not missed.
				next := own.Standing()
				offer, offered := own.Offered()
				change(func(n *news) {
					if n.offered != offered || n.offer.Version != offer.Version {
						n.turns++
					}
					n.offer, n.offered = offer, offered
				})
				select {
				case <-next:
				case <-ctx.Done():
					return
				}
			}
		}()
		err := own.Wait()
		if other := others.Wait(); err == nil {
			err = other
		}
		if ctx.Err() != nil {
			return nil
		}
		return err
	}).Value
}

// updateView is the update view.
var updateView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	start := state.UseMemo(c, func() updateStart { return parseUpdate(arg) }, state.On(arg))
	tab, setTab := state.UseState(c, start.tab)
	options, setOptions := state.UseState(c, start.options)
	heard := useNews(c)
	status := kit.UseQuery(c, func(ctx context.Context) (*updatev1.StatusResponse, error) {
		return updater(env).Status(ctx, &updatev1.StatusRequest{})
	}, heard.turns)
	once(c, func() {
		if start.receipt != "" {
			env.Push(kit.T("Update %s", start.receipt), receiptPage(start.receipt))
		}
	})
	plan := func(o *updatev1.Options) {
		setOptions(o)
		setTab(tabPlan)
	}
	panels := []component.Panel{
		{Item: component.Item{ID: tabStatus, Label: kit.T("Status")},
			Content: statusTab(statusProps{status: status, heard: heard, plan: plan})},
		{Item: component.Item{ID: tabPlan, Label: kit.T("Install")},
			Content: planTab(planProps{options: options, setOptions: setOptions, reload: status.Reload})},
		{Item: component.Item{ID: tabChannels, Label: kit.T("Channels")},
			Content: channelsTab(channelsProps{selected: start.channel, now: status.Value.GetChannel(), changed: status.Reload, plan: plan})},
		{Item: component.Item{ID: tabHistory, Label: kit.T("History")}, Content: historyTab(heard.turns)},
		{Item: component.Item{ID: tabProcesses, Label: kit.T("Processes"), Badge: count(len(status.Value.GetStale()))},
			Content: fleetTab(status.Reload)},
	}
	return kit.Body(kit.BodyProps{}, component.Tabs(component.TabsProps{
		Props: component.Props{Style: kit.Fill}, Panels: panels, Selected: state.Bind(tab, setTab),
	}))
})

type statusProps struct {
	status kit.Query[*updatev1.StatusResponse]
	heard  news
	plan   func(*updatev1.Options) // Shows the plan for an update with these options.
}

// statusTab shows the installed build, the last check's result, and the remaining work from earlier updates.
var statusTab = component.New(func(c *state.Ctx, props statusProps) element.Node {
	env := kit.Use(c)
	doing, setDoing := state.UseState(c, "")
	restart, setRestart := state.UseState(c, (*updatev1.RestartServerResponse)(nil))
	r, heard := props.status.Value, props.heard
	offer := r.GetOffer()
	owes := len(r.GetOwed()) > 0 || r.GetInterrupted() != ""
	during := func(words string, run func(ctx context.Context) error) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			setDoing(words)
			defer setDoing("")
			return run(ctx)
		}
	}
	return kit.Body(kit.BodyProps{Plain: true},
		toolbar([]kit.Action{
			{Label: kit.T("Check for updates"), Key: "c", Primary: !offer.GetNewer(), Disabled: doing != "",
				Run: during(kit.T("Checking for updates"), func(ctx context.Context) error {
					answer, err := updater(env).Check(ctx, &updatev1.CheckRequest{})
					if err != nil {
						return err
					}
					props.status.Reload()
					found := answer.GetOffer()
					if found.GetFailure() != "" {
						return serverSaid(found.GetFailure())
					}
					env.Notify(style.Success, kit.T("Checked for updates"), found.GetSaid())
					return nil
				})},
			{Label: kit.T("Update"), Key: "u", Primary: offer.GetNewer(), Do: func() { props.plan(&updatev1.Options{}) }},
			{Label: kit.T("Release notes"), Key: "n", Hidden: offer.GetPage() == "", Do: func() { env.OpenLink(offer.GetPage()) }},
			{Label: kit.T("Finish the last update"), Key: "f", Primary: owes, Disabled: doing != "",
				Confirm: kit.T("Finish the remaining work from an earlier update? This can restart servers."),
				Run: during(kit.T("Finishing the last update"), func(ctx context.Context) error {
					answer, err := updater(env).Settle(ctx, &updatev1.SettleRequest{RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					props.status.Reload()
					tell(env, kit.T("The last update"), answer.GetSaid()...)
					return nil
				})},
			{Label: kit.T("Restart the server"), Key: "t", Tone: style.Warning, Do: func() { chooseRestart(env, setRestart) }},
			{Label: kit.T("Cancel the restart"), Key: "k", Hidden: !restart.GetWaiting(), Run: func(ctx context.Context) error {
				return restartServer(ctx, env, updatev1.ServerRestart_SERVER_RESTART_CANCEL, setRestart)
			}},
			{Label: kit.T("Reload"), Key: "r", Do: props.status.Reload},
		}),
		working(doing),
		working(heard.progress),
		waitingRestart(restart),
		kit.Load(props.status, func(r *updatev1.StatusResponse) element.Node {
			return scroll(
				offerBanner(r, heard),
				banner(style.Primary, r.GetGoing()),
				banner(style.Danger, r.GetInterrupted()),
				kit.Facts(statusFacts(r)...),
				section(kit.T("Left to do"), kit.Facts(owedFacts(r)...)),
				section(kit.T("Servers that still run an older build"), bullets(r.GetStale())),
				section(kit.T("Last update"), lastUpdate(env, r.GetLast())),
				section(kit.T("News"), kit.Facts(noticeFacts(heard.notices)...)),
			)
		}),
	)
})

// waitingRestart shows the reason why a restart is waiting. It returns nil if no restart is waiting.
func waitingRestart(r *updatev1.RestartServerResponse) element.Node {
	if !r.GetWaiting() {
		return nil
	}
	return kit.Banner(style.Warning, strings.TrimSpace(kit.T("The server will restart when its work is done. %s", r.GetWaitsFor())))
}

// offerBanner shows in one line whether a newer version is available.
func offerBanner(r *updatev1.StatusResponse, heard news) element.Node {
	offer := r.GetOffer()
	switch {
	case heard.offered && heard.offer.Text != "":
		return kit.Banner(style.Success, heard.offer.Text)
	case offer == nil:
		return kit.Banner(style.Neutral, kit.T("No one has checked for updates yet."))
	case offer.GetFailure() != "":
		return kit.Banner(style.Danger, kit.T("The last check failed. %s", offer.GetFailure()))
	case offer.GetNewer():
		return kit.Banner(style.Success, offer.GetSaid())
	}
	return banner(style.Neutral, offer.GetSaid())
}

// statusFacts lists details about the installation and its updates.
func statusFacts(r *updatev1.StatusResponse) []kit.Fact {
	build, in, offer := r.GetBuild(), r.GetInstall(), r.GetOffer()
	automatic := kit.T("The server does not check for updates automatically")
	if r.GetLooking() {
		automatic = kit.T("The server checks for updates automatically")
	}
	checked := r.GetChecked()
	if checked == "" && !r.GetKeyed() {
		checked = kit.T("This build does not have a key for verifying releases")
	}
	return []kit.Fact{
		{Label: kit.T("This build"), Value: kit.Or(build.GetLine(), build.GetShown())},
		{Label: kit.T("Built"), Value: when(build.GetTime())},
		{Label: kit.T("Modified source"), Value: yes(build.GetModified()), Tone: style.Warning},
		{Label: kit.T("Installed"), Value: method(in.GetMethod())},
		{Label: kit.T("Managed by"), Value: in.GetSteward()},
		{Label: kit.T("Program"), Value: in.GetProgram()},
		{Label: kit.T("Source folder"), Value: in.GetCheckout()},
		{Label: kit.T("Install folder"), Value: in.GetTree()},
		{Label: kit.T("ID"), Value: in.GetId(), Hint: kit.T("This ID identifies the installation.")},
		{Label: kit.T("Channel"), Value: channelSaid(r)},
		{Label: kit.T("Update method"), Value: kit.Or(r.GetRefusal(), route(r.GetRoute()))},
		{Label: kit.T("Verified by"), Value: checked},
		{Label: kit.T("Automatic checks"), Value: automatic},
		{Label: kit.T("Last check"), Value: when(offer.GetChecked())},
		{Label: kit.T("Found"), Value: kit.Or(offer.GetVersion(), offer.GetTag())},
		{Label: kit.T("Published"), Value: when(offer.GetPublished())},
		{Label: kit.T("Held back"), Value: offer.GetWaits(), Tone: style.Warning},
		{Label: kit.T("How to update"), Value: offer.GetUpdating()},
	}
}

// channelSaid returns the channel's name and its origin.
func channelSaid(r *updatev1.StatusResponse) string {
	name := r.GetChannel()
	if name == "" {
		return ""
	}
	switch r.GetFrom() {
	case "record":
		return kit.T("%s, chosen here", name)
	case "stamp":
		return kit.T("%s, set by the installer", name)
	}
	return kit.T("%s, the default", name)
}

// method describes how icebath was installed.
func method(name string) string {
	switch name {
	case "":
		return kit.T("Manually")
	case "script":
		return kit.T("With the install script")
	case "image":
		return kit.T("In a container image")
	case "checkout":
		return kit.T("Built from a source folder")
	case "pinned":
		return kit.T("A developer build of one commit")
	case "dpkg", "rpm", "pacman", "apk", "pip":
		return kit.T("With %s", name)
	}
	return kit.T("With %s", kit.Humanize(name))
}

// route describes how an update gets the new program.
func route(name string) string {
	switch name {
	case "":
		return ""
	case "release":
		return kit.T("From a release")
	case "checkout":
		return kit.T("By building the source folder")
	}
	return kit.Humanize(name)
}

// owedFacts lists the unfinished steps from earlier updates, each with the reason for its last failure.
func owedFacts(r *updatev1.StatusResponse) []kit.Fact {
	var facts []kit.Fact
	for _, step := range r.GetOwed() {
		facts = append(facts, kit.Fact{Label: kit.Humanize(step), Tone: style.Warning,
			Value: kit.Or(r.GetFailures()[step], kit.T("It waits for the new version to run."))})
	}
	var others []string
	for step := range r.GetFailures() {
		if !slices.Contains(r.GetOwed(), step) {
			others = append(others, step)
		}
	}
	slices.Sort(others)
	for _, step := range others {
		facts = append(facts, kit.Fact{Label: kit.Humanize(step), Value: r.GetFailures()[step], Tone: style.Danger})
	}
	return facts
}

// lastUpdate shows the last update's outcome, with a button that opens the details.
func lastUpdate(env *kit.Env, last *updatev1.Receipt) element.Node {
	if last == nil {
		return nil
	}
	words, tone := outcome(last.GetOutcome())
	return component.Col(component.Props{},
		kit.Facts(
			kit.Fact{Label: kit.T("Outcome"), Value: words, Tone: tone},
			kit.Fact{Label: kit.T("Started"), Value: when(last.GetStarted())},
			kit.Fact{Label: kit.T("Versions"), Value: moved(last)},
			kit.Fact{Label: kit.T("Reason"), Value: last.GetReason()},
		),
		kit.Buttons(kit.Action{Label: kit.T("Show the last update"), Do: func() { openReceipt(env, last) }}),
	)
}

// noticeFacts lists notices about updates with their arrival times.
func noticeFacts(notices []icebath.UpdateNotice) []kit.Fact {
	facts := make([]kit.Fact, 0, len(notices))
	for _, n := range notices {
		label := kit.T("Just now")
		if !n.At.IsZero() {
			label = kit.Short(n.At)
		}
		said := kit.Or(n.Text, kit.Humanize(string(n.Kind)))
		if !n.Until.IsZero() {
			said = kit.T("%s The deadline is %s.", said, kit.Short(n.Until))
		}
		tone := style.Neutral
		switch n.Kind {
		case icebath.UpdateFailed:
			tone = style.Danger
		case icebath.UpdateHeard:
			tone = style.Warning
		case icebath.UpdateDone, icebath.UpdateCompleted:
			tone = style.Success
		}
		facts = append(facts, kit.Fact{Label: label, Value: said, Tone: tone})
	}
	return facts
}

// chooseRestart asks how to restart the window's server.
func chooseRestart(env *kit.Env, set func(*updatev1.RestartServerResponse)) {
	const idle, now, stay = "idle", "now", "cancel"
	env.Choose(kit.Choosing{
		Title: kit.T("Restart the server"),
		Options: []kit.Choice{
			{Value: idle, Label: kit.T("When it is idle"), About: kit.T("Work in progress finishes first")},
			{Value: now, Label: kit.T("Now"), About: kit.T("Work in progress is stopped")},
			{Value: stay, Label: kit.T("Do not restart"), About: kit.T("Cancels a waiting restart")},
		},
		Pick: func(ctx context.Context, how string) error {
			switch how {
			case stay:
				return restartServer(ctx, env, updatev1.ServerRestart_SERVER_RESTART_CANCEL, set)
			case now:
				env.Confirm(kit.Confirmation{
					Title: kit.T("Restart now"), Tone: style.Danger, Yes: kit.T("Restart now"), No: kit.T("Cancel"),
					Body: kit.T("Restart the server now? Replies, runs and background work in progress are stopped."),
					Run: func(ctx context.Context) error {
						return restartServer(ctx, env, updatev1.ServerRestart_SERVER_RESTART_NOW, set)
					},
				})
				return nil
			}
			env.Confirm(kit.Confirmation{
				Title: kit.T("Restart when idle"), Tone: style.Warning, Yes: kit.T("Restart"), No: kit.T("Cancel"),
				Body: kit.T("Restart the server once its work is done? Every client loses its connection until the server is back."),
				Run: func(ctx context.Context) error {
					return restartServer(ctx, env, updatev1.ServerRestart_SERVER_RESTART_WHEN_IDLE, set)
				},
			})
			return nil
		},
	})
}

// restartServer restarts the window's server or cancels a waiting restart, and passes the restart's state to set.
func restartServer(ctx context.Context, env *kit.Env, how updatev1.ServerRestart, set func(*updatev1.RestartServerResponse)) error {
	answer, err := updater(env).RestartServer(ctx, &updatev1.RestartServerRequest{How: how, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	set(answer)
	tell(env, kit.T("Server restart"), answer.GetSaid())
	return nil
}
