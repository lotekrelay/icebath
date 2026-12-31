package mcp

import (
	"cmp"
	"context"
	"crypto/rand"
	"net/url"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// standing is how a server stands.
func standing(s *mcpv1.Server) ui.State {
	switch {
	case !s.GetEnabled() || s.GetState() == "disabled":
		return ui.Off
	case s.GetState() == "connected":
		return ui.Good
	case unsigned(s), len(s.GetMissing()) > 0:
		return ui.Attention
	case s.GetState() == "failed":
		return ui.Failed
	case s.GetState() == "connecting":
		return ui.Working
	}
	return ui.Plain
}

// unsigned reports whether a server needs the person to sign in.
func unsigned(s *mcpv1.Server) bool {
	return s.GetNeedsAuth() || s.GetOauth() && !s.GetSignedIn()
}

// sorted puts the servers that need the person first, those that failed next, and the others in the server's order.
func sorted(all []*mcpv1.Server) []*mcpv1.Server {
	rank := func(s *mcpv1.Server) int {
		switch standing(s) {
		case ui.Attention:
			return 0
		case ui.Failed:
			return 1
		case ui.Off:
			return 3
		}
		return 2
	}
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b *mcpv1.Server) int { return cmp.Compare(rank(a), rank(b)) })
	return all
}

// where is what a server is, on one line and without a credential: the host and path of its address, or its program.
func where(s *mcpv1.Server) string {
	if s.GetUrl() == "" {
		return kit.Plain(s.GetCommand())
	}
	at, err := url.Parse(s.GetUrl())
	if err != nil || at.Host == "" {
		return "An address that cannot be read"
	}
	return kit.Plain(at.Host + at.EscapedPath())
}

func row(words *lang.Language, s *mcpv1.Server) ui.Row {
	r := ui.Row{State: standing(s), Name: kit.Plain(s.GetName()), About: where(s), Status: kit.Plain(s.GetShown())}
	switch {
	case r.State == ui.Good:
		r.Status += ", " + words.N(int(s.GetTools()), "%s tool", "%s tools", words.Number(s.GetTools()))
	case r.State == ui.Off:
	case len(s.GetMissing()) > 0:
		r.About = "Needs " + strings.Join(kit.Plains(s.GetMissing()), ", ")
	case s.GetError() != "":
		r.About = kit.Plain(s.GetError())
	}
	return r
}

// The dialogs of the page. Each is about one server, or about none for adding one.
const (
	adds    = "add"
	signsIn = "sign in"
	leaves  = "sign out"
	tools   = "tools"
	filters = "filter"
	values  = "values"
	keys    = "key"
	reaches = "reach"
)

// form is the dialog that is open.
type form struct{ does, server string }

// turning turns a server on or off.
type turning struct {
	name string
	on   bool
}

var serverList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	at, open := state.UseState(c, form{})
	all := link.Load(c, func(ctx context.Context, conn link.Conn) (*mcpv1.ListResponse, error) {
		return mcpv1connect.NewMcpServiceClient(conn).List(ctx, &mcpv1.ListRequest{})
	})
	state.UseInterval(c, readEvery, all.Reload)
	turn := link.Do(c, link.Act[turning]{Name: "Turn the server on or off", Done: func(turning, link.Outcome) { all.Reload() },
		Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
			_, err := mcpv1connect.NewMcpServiceClient(conn).Enable(ctx, &mcpv1.EnableRequest{Name: t.name, Enabled: t.on})
			return link.Outcome{}, err
		}})
	test := link.Do(c, link.Act[string]{Name: "Test the server", Inline: true, Done: func(string, link.Outcome) { all.Reload() },
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			tried, err := mcpv1connect.NewMcpServiceClient(conn).Probe(ctx, &mcpv1.ProbeRequest{Name: name})
			return probed(words, name, tried), err
		}})
	reconnect := link.Do(c, link.Act[struct{}]{Name: "Connect all servers again", Done: func(struct{}, link.Outcome) { all.Reload() }, Call: reload(words)})
	remove := link.Do(c, link.Act[removing]{Name: "Remove the server", Done: func(removing, link.Outcome) { all.Reload() },
		Ask: removing.question,
		Call: func(ctx context.Context, conn link.Conn, r removing) (link.Outcome, error) {
			done, err := mcpv1connect.NewMcpServiceClient(conn).Remove(ctx, &mcpv1.RemoveRequest{Name: r.name, Purge: r.extension == ""})
			switch {
			case r.extension != "":
				return link.Did(kit.Plain(r.name) + " has the settings of its extension again."), err
			case err == nil && !done.GetRemoved():
				return link.Outcome{Tone: link.Broke, Said: "The server had no " + kit.Plain(r.name) + " to remove."}, nil
			}
			return link.Did("Removed " + kit.Plain(r.name) + "."), err
		}})
	renew := signin.UseRenew(c, "", all.Reload)
	browser := ui.UseInBrowser(c, "Catalog and more", "w", "mcp", at.server)

	now, ready := all.Value()
	find := func(words string) (string, string) {
		fields := strings.Fields(words)
		for _, s := range now.GetServers() {
			if slices.Contains(fields, s.GetName()) {
				return s.GetName(), kit.Plain(s.GetName())
			}
		}
		return "", ""
	}
	aim := kit.UseAim(c, v, ready, find)
	add := ui.Can("Add a server", "a", func() { open(form{does: adds}) })
	page := []ui.Command{add}
	if len(now.GetServers()) > 0 {
		page = append(page, ui.Do("Connect all again", "r", reconnect, struct{}{}))
	}
	page = append(page, browser)

	var dialog element.Node
	about := &mcpv1.Server{}
	if i := slices.IndexFunc(now.GetServers(), func(s *mcpv1.Server) bool { return s.GetName() == at.server }); i >= 0 {
		about = now.GetServers()[i]
	}
	shut := func() { open(form{}) }
	p := formProps{server: about, kept: now.GetKept(), all: now.GetServers(), shut: shut, done: all.Reload}
	switch title := kit.Plain(at.server); {
	case at.does == adds:
		p.made = func(name string) { all.Reload(); aim(name) }
		dialog = adder(p)
	case about.GetName() == "": // The server went away meanwhile.
	case at.does == signsIn:
		dialog = signin.Dialog(signin.DialogProps{Title: "Sign in to " + title, Close: shut, Props: signin.Props{Subject: subject(at.server), Done: func(*icebath.SignedIn) { all.Reload() }}})
	case at.does == leaves:
		dialog = leaving(p)
	case at.does == tools:
		dialog = kit.Reading("Tools of "+title, shut, toolsOf(toolsProps{name: at.server, done: all.Reload, filter: func() { open(form{filters, at.server}) }}))
	case at.does == filters:
		dialog = filterForm(p)
	case at.does == values:
		dialog = valuesForm(p)
	case at.does == keys:
		dialog = keyForm(p)
	case at.does == reaches:
		dialog = reachForm(p)
	}
	var bar []element.Node
	if len(now.GetServers()) > 0 { // An empty list offers to add one by itself.
		bar = []element.Node{ui.Buttons(false, page...)}
	}
	return ui.Page(bar, waits(), tested(test), ui.Show(all, func(all *mcpv1.ListResponse) element.Node {
		return ui.Browse(ui.Browser[*mcpv1.Server]{Label: "MCP servers", Items: sorted(all.GetServers()), Key: (*mcpv1.Server).GetName,
			Row:  func(s *mcpv1.Server) ui.Row { return row(words, s) },
			Text: func(s *mcpv1.Server) string { return s.GetExtension() + " " + where(s) },
			Page: page,
			Commands: func(s *mcpv1.Server) []ui.Command {
				does := func(what string) func() { return func() { open(form{what, s.GetName()}) } }
				var first, rest []ui.Command
				put := func(urgent bool, k ui.Command) {
					if urgent {
						first = append(first, k)
					} else {
						rest = append(rest, k)
					}
				}
				off := !s.GetEnabled()
				if off {
					put(true, ui.Do("Turn on", "o", turn, turning{s.GetName(), true}))
				}
				if unsigned(s) {
					put(!off, ui.Can("Sign in", "s", does(signsIn)))
				}
				if len(s.GetValues()) > 0 {
					put(len(s.GetMissing()) > 0 && !off, ui.Can("Values", "v", does(values)))
				}
				put(standing(s) == ui.Failed, ui.Do("Test", "p", test, s.GetName()))
				put(standing(s) == ui.Good, ui.Can("Choose tools", "t", does(tools)))
				if !off {
					put(false, ui.Do("Turn off", "o", turn, turning{s.GetName(), false}))
				}
				if s.GetSignedIn() {
					put(false, ui.Do("Renew the sign-in", "n", renew, subject(s.GetName())))
					put(false, ui.Can("Sign out", "shift+s", does(leaves)))
				}
				keyless := standing(s) == ui.Good && s.GetAuth() == ""
				if !keyless {
					put(false, ui.Can("Key or token", "b", does(keys)))
				}
				if s.GetExtension() == "" {
					put(false, ui.Can("Change how it is reached", "e", does(reaches)))
					put(false, ui.Do("Remove", "d", remove, removing{name: s.GetName()}))
				} else {
					put(false, ui.Do("Back to the extension's settings", "d", remove, removing{s.GetName(), s.GetExtension()}))
					if _, ok := nav.Registry().Target("extensions"); ok {
						put(false, ui.Can("Open the extension", "x", func() { nav.Open("extensions", s.GetExtension()) }))
					}
				}
				if keyless { // It works without one, so this comes last.
					put(false, ui.Can("Key or token", "b", does(keys)))
				}
				return append(first, rest...)
			},
			Detail: func(s *mcpv1.Server) element.Node { return serverDetail(s) },
			Empty:  ui.Empty("No MCP servers", "An MCP server gives the agent more tools, such as those of an issue tracker. Add one by its command or its address.", add)})
	}), dialog)
})

// tested shows how a test went until the person closes it, since what to do about a failure is too long for a notice.
func tested(test link.Doing[string, struct{}]) element.Node {
	if _, over := test.Outcome(); !over {
		return nil
	}
	return component.Row(component.Props{Gap: 2, FlexShrink: style.Off, AlignItems: style.Start}, ui.Outcome(test), ui.Button(ui.Can("Close", "", test.Clear), false))
}

func subject(name string) icebath.SignInSubject {
	return icebath.SignInSubject{Kind: icebath.SignInMCP, Name: name}
}

// probed is what a test connection found.
func probed(words *lang.Language, name string, tried *mcpv1.ProbeResponse) link.Outcome {
	if !tried.GetOk() {
		return unreached(name, tried)
	}
	offers := []string{words.N(len(tried.GetTools()), "%s tool", "%s tools", words.Number(len(tried.GetTools())))}
	if tried.GetPrompts() > 0 {
		offers = append(offers, words.Number(tried.GetPrompts())+" prompts")
	}
	if tried.GetResources() > 0 {
		offers = append(offers, words.Number(tried.GetResources())+" resources")
	}
	return link.Did(kit.Plain(name) + " answers. It offers " + strings.Join(offers, ", ") + ".")
}

// unreached is why a server did not connect, with what to do about it in the server's words.
func unreached(name string, tried *mcpv1.ProbeResponse) link.Outcome {
	return link.Outcome{Tone: link.Broke, Said: strings.TrimSpace(kit.Plain(name) + " did not connect. " + kit.Plain(tried.GetError())), Next: kit.Plain(tried.GetNextStep())}
}

// reload connects every server again, after the server's own question about it when the profile asks first.
func reload(words *lang.Language) func(context.Context, link.Conn, struct{}) (link.Outcome, error) {
	return func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := mcpv1connect.NewMcpServiceClient(conn).Reload(ctx, &mcpv1.ReloadRequest{Ask: !link.Consented(ctx), RequestId: rand.Text()})
		if err != nil {
			return link.Outcome{}, err
		}
		if done.GetConfirmRequired() {
			return link.Outcome{Ask: &link.Question{Title: "Connect all servers again?", Text: done.GetMessage(), Yes: "Connect again"}}, nil
		}
		out := link.Did(words.N(int(done.GetServers()), "%s server is connected.", "%s servers are connected.", words.Number(done.GetServers())))
		if done.GetServers() > 0 {
			out.Said += " " + words.N(int(done.GetTools()), "The agent has %s tool of them.", "The agent has %s tools of them.", words.Number(done.GetTools()))
		}
		if len(done.GetFailed()) > 0 {
			out.Tone, out.Detail = link.Broke, "These did not connect: "+strings.Join(kit.Plains(done.GetFailed()), ", ")+"."
			out.Next = "Open each of them to see why."
		}
		return out, nil
	}
}

// removing removes a server, or for one an extension brings, what the person changed about it.
type removing struct{ name, extension string }

func (r removing) question() *link.Question {
	name := kit.Plain(r.name)
	if r.extension != "" {
		return &link.Question{Title: "Forget your changes to " + name + "?", Text: "The server belongs to the extension " + kit.Plain(r.extension) + " and stays, with the settings the extension gives it.", Yes: "Forget them", Danger: true}
	}
	return &link.Question{Title: "Remove " + name + "?", Text: "This removes the server, its sign-in and its event subscriptions, and the folder it was downloaded to when it came from the catalog. The agent loses its tools.", Yes: "Remove", Danger: true}
}

// serverDetail shows a server as the server tells it, with the credentials in what it runs or contacts masked.
var serverDetail = component.New(func(c *state.Ctx, s *mcpv1.Server) element.Node {
	words, name := link.Words(c), s.GetName()
	masked := link.Load(c, func(ctx context.Context, conn link.Conn) (*mcpv1.Server, error) {
		got, err := mcpv1connect.NewMcpServiceClient(conn).Get(ctx, &mcpv1.GetRequest{Name: name})
		return got.GetServer(), err
	}, name, s.GetSettings())
	stood := signin.Load(c, "", subject(name), false)
	state.UseEffect(c, func() state.Cleanup { stood.Reload(); return nil }, state.On(s.GetSignedIn(), s.GetNeedsAuth()))

	var trouble element.Node
	if s.GetError() != "" && standing(s) != ui.Off && standing(s) != ui.Good && !unsigned(s) { // Its sign-in says that by itself.
		trouble = ui.Status(ui.Failed, kit.Plain(s.GetError()))
	}
	var facts kit.Facts
	facts.Mark(ui.Attention, "Values it needs", strings.Join(kit.Plains(s.GetMissing()), ", "), "It starts once they are set.")
	if standing(s) == ui.Good {
		facts.Add("Tools for the agent", words.Number(s.GetTools()))
	}
	if s.GetIncluded() {
		facts.Add("Only these tools", cmp.Or(strings.Join(kit.Plains(s.GetInclude()), ", "), "None"))
	}
	facts.Add("Without these tools", strings.Join(kit.Plains(s.GetExclude()), ", "))
	facts.Add("Brought by", kit.Plain(s.GetExtension()))
	facts.Add("It asked the model", tally(words, s.GetSampling()))
	facts.Add("It asked you", tally(words, s.GetElicitation()))
	reached := ui.Show(masked, func(m *mcpv1.Server) element.Node {
		var how kit.Facts
		how.Add("Address", kit.Plain(m.GetUrl()))
		if m.GetCommand() != "" {
			how.Add("Command", kit.Plain(strs.Quote(append([]string{m.GetCommand()}, m.GetArgs()...)...)), "It runs on the server's computer.")
		}
		how.Add("Variables", strings.Join(kit.Plains(m.GetEnv()), ", "))
		how.Add("Transport", m.GetTransport())
		how.Add("Signs in with", map[string]string{"oauth": "A sign-in in the browser", "header": "A key or token"}[m.GetAuth()])
		return ui.Sheet(how...)
	})
	var sign element.Node
	if s.GetOauth() || s.GetNeedsAuth() {
		sign = kit.Section("Sign-in", ui.Show(stood, func(s *signinv1.SignIn) element.Node { return ui.Sheet(signin.Facts(words, s)...) }))
	}
	var about element.Node
	if len(facts) > 0 {
		about = ui.Sheet(facts...)
	}
	return kit.Stack(trouble, about, kit.Section("How it is reached", reached), sign)
})

// tally writes how often something went each way.
func tally(words *lang.Language, by map[string]int32) string {
	var said []string
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for name := range by {
			if !yield(name) {
				return
			}
		}
	}) {
		if by[name] == 0 {
			continue
		}
		said = append(said, words.Number(by[name])+" "+strings.ReplaceAll(kit.Plain(name), "_", " "))
	}
	return strings.Join(said, ", ")
}

// leaving signs out of a server. It only runs the action, whose question and outcome the window shows.
var leaving = component.New(func(c *state.Ctx, p formProps) element.Node {
	out := signin.UseSignOut(c, "", kit.Plain(p.server.GetName()), p.done)
	state.UseEffect(c, func() state.Cleanup {
		out.Run(subject(p.server.GetName()))
		p.shut()
		return nil
	}, state.OnMount)
	return nil
})
