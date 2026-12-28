package network

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// peersList is the setting that contains the peers.
const peersList = "peers.list"

// The peers view's tabs.
const (
	tabPeers = "peers"
	tabRuns  = "runs"
)

// peersPlace is the parsed view argument.
type peersPlace struct {
	tab    string
	target string // The peer, or peer/profile
	open   string // The dialog or page to open: "add", "edit", "peer", "prompt" or "run"
	text   string // A new peer's address, a run's prompt or a run's ID
	flags  map[string]string
}

// parsePeers parses the /peers argument: a verb with a peer and the verb's operands, or a peer name.
func parsePeers(arg string) peersPlace {
	verb, rest := split(arg)
	rest, flags := options(rest)
	p := peersPlace{tab: tabPeers, target: word(rest, 0), flags: flags}
	named := func(open string) {
		if p.target != "" {
			p.open = open
		}
	}
	switch verb {
	case "", "list", "ls", "help":
		p.target = ""
	case "add":
		p.open, p.text = "add", word(rest, 1)
	case "set":
		named("edit")
	case "check", "remove", "rm":
		named("peer")
	case "run":
		p.open = "prompt"
		if len(rest) > 1 {
			p.text = strings.Join(rest[1:], " ")
		}
	case "runs":
		p.tab = tabRuns
	case "status", "stop", "forget":
		p.tab, p.text = tabRuns, word(rest, 1)
		if p.text != "" {
			p.open = "run"
		}
	default:
		p.target = word(strings.Fields(arg), 0)
	}
	return p
}

// options separates the options with a value, such as --profile coder, from the other words.
func options(words []string) (rest []string, flags map[string]string) {
	flags = map[string]string{}
	for i := 0; i < len(words); i++ {
		name, isOption := strings.CutPrefix(words[i], "--")
		switch {
		case !isOption:
			rest = append(rest, words[i])
		case strings.Contains(name, "="):
			key, value, _ := strings.Cut(name, "=")
			flags[key] = value
		case i+1 < len(words):
			i++
			flags[name] = word(words, i)
		}
	}
	return rest, flags
}

// peerService returns the client for the server's peers service.
func peerService(env *kit.Env) peersv1connect.PeersServiceClient {
	return peersv1connect.NewPeersServiceClient(env.Conn())
}

// usePeers lists the profile's peers, and lists them again whenever the peers setting changes.
func usePeers(c *state.Ctx) kit.Query[*peersv1.ListResponse] {
	env := kit.Use(c)
	changes := kit.UseStream(c, func(ctx context.Context, emit func(int)) error {
		n := 0
		err := env.Client.FollowSettings(ctx, "", []string{peersList}, func([]icebath.Change) {
			n++
			emit(n)
		})
		if ctx.Err() != nil {
			return nil
		}
		return err
	})
	return kit.UseQuery(c, func(ctx context.Context) (*peersv1.ListResponse, error) {
		return peerService(env).List(ctx, &peersv1.ListRequest{})
	}, changes.Value)
}

// peerNamed returns the peer for a target, or nil if there is no such peer. The target is a peer name with or without a profile.
func peerNamed(peers []*peersv1.Peer, target string) *peersv1.Peer {
	name, _, _ := strings.Cut(target, "/")
	for _, p := range peers {
		if strings.EqualFold(p.GetName(), name) {
			return p
		}
	}
	return nil
}

// peersView shows the peers and their runs.
var peersView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	place := state.UseMemo(c, func() peersPlace { return parsePeers(arg) }, state.OnMount)
	listed := usePeers(c)
	runs, refresh := useRuns(c, "")
	peers := listed.Value.GetPeers()
	once(c, listed.Value != nil, func() {
		found := peerNamed(peers, place.target)
		switch place.open {
		case "add":
			askPeer(env, &peersv1.Peer{Name: place.target, Url: place.text, Profile: place.flags["profile"], Note: place.flags["note"]},
				true, listed.Reload)
		case "edit":
			if found != nil {
				askPeer(env, found, false, listed.Reload)
			}
		case "peer":
			if found != nil {
				openPeer(env, found.GetName(), place.target)
			}
		case "prompt":
			askRun(env, peers, &peersv1.RunRequest{Target: place.target, Text: place.text, Session: place.flags["session"], Key: place.flags["key"]})
		case "run":
			openRun(env, place.target, place.text)
		}
	})
	filter := ""
	if place.tab == tabRuns && place.open == "" {
		filter = place.target
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Other icebath servers. Their agents can work on prompts you send from here."),
		Actions: []kit.Action{
			{Label: kit.T("Run a prompt"), Key: "p", Primary: len(peers) > 0, Disabled: len(peers) == 0,
				Do: func() { askRun(env, peers, &peersv1.RunRequest{}) }},
			{Label: kit.T("Reload"), Key: "r", Run: func(ctx context.Context) error {
				listed.Reload()
				return refresh(ctx)
			}},
		},
	}, kit.Load(listed, func(r *peersv1.ListResponse) element.Node {
		return kit.Tabs(place.tab,
			kit.Tab{ID: tabPeers, Label: kit.T("Peers"), Badge: count(len(peers)),
				Content: peersTab(peersTabProps{listed: r, start: place.target, reload: listed.Reload})},
			kit.Tab{ID: tabRuns, Label: kit.T("Runs"), Badge: count(going(runs.Value)), Content: runsTab(runsTabProps{peers: peers, target: filter})},
		)
	}))
})

// peersTabProps are the props of peersTab.
type peersTabProps struct {
	listed *peersv1.ListResponse
	start  string // Peer to select first
	reload func()
}

// peersTab is the table of peers. It also shows this icebath's address for the peers.
var peersTab = component.New(func(c *state.Ctx, props peersTabProps) element.Node {
	env := kit.Use(c)
	peers := props.listed.GetPeers()
	start, _, _ := strings.Cut(props.start, "/")
	reached := kit.Quiet(kit.T("Peers reach this icebath at %s.", props.listed.GetReachedAt()))
	if props.listed.GetReachedAt() == "" {
		reached = kit.Quiet(kit.T("This icebath has no public address, so peers cannot add its profiles to rooms. You can set the address in the server settings."))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Add a peer"), Key: "a", Primary: len(peers) == 0, Do: func() { askPeer(env, &peersv1.Peer{}, true, props.reload) }},
		{Label: kit.T("Server settings"), Key: "g", Do: func() { env.Open(kit.SettingsView, "server") }},
	}},
		reached,
		lead(kit.Table(kit.TableProps[*peersv1.Peer]{
			Label: kit.T("Peers"), Items: peers, Key: (*peersv1.Peer).GetName, Filter: len(peers) > 8,
			Selected: useRow(c, peers, (*peersv1.Peer).GetName, start),
			Empty:    kit.T("There are no peers yet. Add a peer with its address and an API key for the remote profile."),
			Columns: []kit.Column[*peersv1.Peer]{
				{Title: kit.T("Peer"), Width: style.Fr(2), Text: (*peersv1.Peer).GetName},
				{Title: kit.T("Address"), Width: style.Fr(3), Text: (*peersv1.Peer).GetUrl},
				{Title: kit.T("Profile"), Width: 12, Quiet: true, Text: func(p *peersv1.Peer) string { return kit.Or(p.GetProfile(), "-") }},
				{Title: kit.T("Key"), Width: 8, Text: keyed, Tone: func(p *peersv1.Peer) style.Tone {
					if p.GetKeyed() {
						return style.Success
					}
					return style.Warning
				}},
				{Title: kit.T("Note"), Width: style.Fr(2), Quiet: true, Text: (*peersv1.Peer).GetNote},
			},
			OnOpen: func(p *peersv1.Peer) { openPeer(env, p.GetName(), p.GetName()) },
			Actions: func(p *peersv1.Peer) []kit.Action {
				check := kit.Action{Label: kit.T("Check"), Key: "c", Do: func() { openPeer(env, p.GetName(), p.GetName()) }}
				return append([]kit.Action{check}, peerActions(env, p, props.reload, nil)...)
			},
		})),
	)
})

// keyed says whether a peer's key is saved.
func keyed(p *peersv1.Peer) string {
	if p.GetKeyed() {
		return kit.T("Saved")
	}
	return kit.T("Missing")
}

// peerActions returns the actions for a peer. After removing the peer, they call leave.
func peerActions(env *kit.Env, p *peersv1.Peer, reload, leave func()) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Edit"), Key: "e", Do: func() { askPeer(env, p, false, reload) }},
		{Label: kit.T("Show runs"), Key: "u", Do: func() { env.Push(kit.T("Runs on %s", p.GetName()), peerRuns(p)) }},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove %s? Its address and key are deleted here. Nothing changes on the peer itself.", p.GetName()),
			Run: func(ctx context.Context) error {
				_, err := peerService(env).Remove(ctx, &peersv1.RemoveRequest{Name: p.GetName(), RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				reload()
				env.Done(kit.T("%s is removed", p.GetName()))
				if leave != nil {
					leave()
				}
				return nil
			}},
	}
}

// peerFormProps are the props of peerForm.
type peerFormProps struct {
	peer  *peersv1.Peer // The peer to edit, or the initial values for a new peer
	add   bool
	saved func()
	shut  func()
}

// askPeer asks for a new peer's address and key, or for changes to an existing peer.
func askPeer(env *kit.Env, p *peersv1.Peer, add bool, saved func()) {
	title := kit.T("Add a peer")
	if !add {
		title = kit.T("Edit %s", p.GetName())
	}
	env.Dialog(kit.Dialog{Title: title, Width: 76, Body: func(shut func()) element.Node {
		return peerForm(peerFormProps{peer: p, add: add, saved: saved, shut: shut})
	}})
}

// peerForm edits a peer's address, profile, key and note.
var peerForm = component.New(func(c *state.Ctx, props peerFormProps) element.Node {
	env := kit.Use(c)
	sends := useSending(c, props.shut)
	name, setName := state.UseState(c, props.peer.GetName())
	address, setAddress := state.UseState(c, props.peer.GetUrl())
	profile, setProfile := state.UseState(c, props.peer.GetProfile())
	note, setNote := state.UseState(c, props.peer.GetNote())
	key, setKey := state.UseState(c, "")
	save := func() {
		sends.run(func(ctx context.Context) error {
			answer, err := peerService(env).Save(ctx, &peersv1.SaveRequest{
				Peer: &peersv1.Peer{Name: name, Url: address, Profile: profile, Note: note}, Key: key, RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			props.saved()
			title := kit.T("%s is saved", answer.GetPeer().GetName())
			if answer.GetAdded() {
				title = kit.T("%s is added", answer.GetPeer().GetName())
			}
			if !answer.GetPeer().GetKeyed() {
				env.Notify(style.Warning, title, kit.T("It has no key yet, so it cannot run prompts."))
				return nil
			}
			env.Done(title)
			return nil
		})
	}
	input := func(label, hint, value string, set func(next string), look component.Props) component.InputProps {
		look.Label = label
		return component.InputProps{TextField: component.TextField{
			Field:    component.Field[string]{Props: look, Hint: hint, Value: state.Bind(value, set)},
			OnSubmit: func(string) { save() },
		}}
	}
	var named element.Node
	yes, keyHint := kit.T("Save"), kit.T("A key is saved. Leave this empty to keep it.")
	if props.add {
		yes = kit.T("Add")
		named = component.Input(input(kit.T("Name"), kit.T("For example, spark."), name, setName, component.Props{AutoFocus: true, Style: kit.Fill}))
	}
	if !props.peer.GetKeyed() {
		keyHint = kit.T("An API key for the remote profile. The peer refuses every request without a key.")
	}
	where := input(kit.T("Address"), "", address, setAddress, component.Props{AutoFocus: !props.add})
	where.Placeholder = "http://spark.lan:7433"
	secret := input(kit.T("API key"), keyHint, key, setKey, component.Props{})
	secret.Mask = '•'
	return fenced(
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off},
			named,
			component.Input(input(kit.T("Remote profile"), kit.T("Empty means the peer decides."), profile, setProfile, component.Props{Style: kit.Fill})),
		),
		component.Input(where),
		component.Input(secret),
		component.Input(input(kit.T("Note"), "", note, setNote, component.Props{})),
		sends.footer(yes, save),
	)
})

// openPeer opens a peer's page. The target is the peer to check, with or without a remote profile.
func openPeer(env *kit.Env, name, target string) {
	env.Push(name, peerPage(peerPageProps{name: name, target: target}))
}

// peerPageProps are the props of peerPage.
type peerPageProps struct {
	name   string
	target string
}

// peerPage shows a peer. It checks whether the peer answers, and shows the peer's version and capabilities.
var peerPage = component.New(func(c *state.Ctx, props peerPageProps) element.Node {
	env := kit.Use(c)
	target, setTarget := state.UseState(c, props.target)
	listed := usePeers(c)
	peer := peerNamed(listed.Value.GetPeers(), props.name)
	checked := kit.UseQuery(c, func(ctx context.Context) (*peersv1.CheckResponse, error) {
		return peerService(env).Check(ctx, &peersv1.CheckRequest{Target: target})
	}, target, peer.GetUrl(), peer.GetProfile())
	reload := func() {
		listed.Reload()
		checked.Reload()
	}
	var actions []kit.Action
	if peer != nil {
		actions = append([]kit.Action{
			{Label: kit.T("Check again"), Key: "c", Primary: true, Do: checked.Reload},
			{Label: kit.T("Check another profile"), Key: "t", Do: func() {
				env.Prompt(kit.Prompt{
					Title: kit.T("Check another profile"), Label: kit.T("Remote profile"), Optional: true, Yes: kit.T("Check"),
					Hint: kit.T("The name of a profile on %s. If you leave it empty, the peer's saved profile is checked.", props.name),
					Submit: func(_ context.Context, profile string) error {
						setTarget(targetOf(props.name, profile))
						return nil
					},
				})
			}},
			{Label: kit.T("Run a prompt"), Key: "p", Do: func() {
				askRun(env, listed.Value.GetPeers(), &peersv1.RunRequest{Target: target})
			}},
		}, peerActions(env, peer, reload, func() { env.Back() })...)
	}
	return kit.Body(kit.BodyProps{Actions: actions}, kit.Load(listed, func(*peersv1.ListResponse) element.Node {
		if peer == nil {
			return kit.Empty(kit.T("There is no peer named %s.", props.name))
		}
		var result element.Node
		switch {
		case checked.Pending:
			result = kit.Loading(kit.T("Checking %s", target))
		case checked.Err != nil:
			result = kit.Banner(style.Danger, kit.Said(checked.Err))
		default:
			result = checkResult(checked.Value)
		}
		return scroll(
			kit.Facts(
				kit.Fact{Label: kit.T("Address"), Value: peer.GetUrl()},
				kit.Fact{Label: kit.T("Remote profile"), Value: kit.Or(peer.GetProfile(), kit.T("The peer decides"))},
				kit.Fact{Label: kit.T("Key"), Value: kit.T("%s, as %s in this profile's .env file", keyed(peer), peer.GetVariable())},
				kit.Fact{Label: kit.T("Note"), Value: peer.GetNote()},
				kit.Fact{Label: kit.T("Used by"), Value: strings.Join(peer.GetNeeds(), "\n"), Tone: style.Warning,
					Hint: kit.T("The peer cannot be removed while something uses it.")},
			),
			kit.Section(kit.T("Check result for %s", target), result),
		)
	}))
})

// targetOf joins a peer and a remote profile into a target in the server's format, such as spark/coder.
func targetOf(peer, profile string) string {
	if profile = strings.TrimSpace(profile); profile != "" {
		return peer + "/" + profile
	}
	return peer
}

// checkResult shows the result of checking a peer.
func checkResult(r *peersv1.CheckResponse) element.Node {
	answer := func(ok bool) (string, style.Tone) {
		if ok {
			return kit.T("Yes"), style.Success
		}
		return kit.T("No"), style.Danger
	}
	reached, reachedTone := answer(r.GetReached())
	accepted, acceptedTone := answer(r.GetKeyed())
	if !r.GetReached() {
		accepted, acceptedTone = "", style.ToneAuto
	}
	var problem element.Node
	if r.GetProblem() != "" {
		problem = kit.Banner(style.Danger, r.GetProblem())
	}
	return component.Col(component.Props{Gap: 1},
		problem,
		kit.Facts(
			kit.Fact{Label: kit.T("Answers"), Value: reached, Tone: reachedTone},
			kit.Fact{Label: kit.T("Accepts the key"), Value: accepted, Tone: acceptedTone},
			kit.Fact{Label: kit.T("Version"), Value: r.GetVersion()},
			kit.Fact{Label: kit.T("Profile"), Value: r.GetProfile()},
			kit.Fact{Label: kit.T("Answered in"), Value: kit.Span(time.Duration(r.GetTook()) * time.Millisecond)},
			kit.Fact{Label: kit.T("Supported"), Value: strings.Join(r.GetServes(), "\n")},
			kit.Fact{Label: kit.T("Not supported"), Value: strings.Join(r.GetLacks(), "\n"), Tone: style.Warning},
		),
	)
}
