package safety

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	logsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1/logsv1connect"
	egressv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/egress/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/egress/v1/egressv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The key proxy among the server's services, by the names the egress service gives it.
const (
	proxyService = "key-proxy"
	proxyUnit    = "proxy"
)

// readEvery is how often the record is read again, which no stream sends for a log that may not be there yet.
const readEvery = 5 * time.Second

// egress is the page of the key proxy, which puts the real API keys on what sandboxes send, so nothing in a sandbox ever has them.
var egress = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "state")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if asked(v) {
			show(settings)
		} else {
			show("state")
		}
	})
	return frame(ui.Parts("Key proxy", state.Bind(at, show),
		ui.Part{ID: "state", Label: "Proxy and keys", Content: proxy()},
		ui.Part{ID: "record", Label: "Record", Content: passed()},
		settingsPart("egress", v)))
})

// turning is a change to whether keys are hidden, and how the proxy is set up.
type turning struct {
	on, again, rotate, stopped bool
	source                     string // Where the real keys are read, empty for what the settings say.
	port                       float64
	warning                    string // What the server says of a rotation.
}

// turned is what a turn did so far.
type turned struct{ lines []*egressv1.TurnLine }

// key is a line of the page: the proxy itself, a key it puts in, or one it cannot hide.
type key struct {
	mapping *egressv1.Mapping
	bare    string
}

func (k key) key() string {
	switch {
	case k.mapping != nil:
		return "key " + k.mapping.GetEnv()
	case k.bare != "":
		return "bare " + k.bare
	}
	return "proxy"
}

// verb is a control of the proxy's process.
type verb struct {
	name, profile string
	pid           int32 // The icebath process that runs it, 0 for the one that answers.
	enforce       bool
}

// controls are what the verbs of a unit are called.
var controls = []struct{ verb, label, key string }{{"up", "Start it", "u"}, {"down", "Stop it", "d"}, {"restart", "Restart it", "e"}}

// proxy shows the state of the key proxy with its controls, the keys it puts in, and the ones it cannot hide.
var proxy = component.View(func(c *state.Ctx) element.Node {
	here := state.Use(c, state.Use(c, link.Current).Server())
	setting, set := state.UseState(c, "")
	status := link.Load(c, func(ctx context.Context, conn link.Conn) (*egressv1.StatusResponse, error) {
		return egressv1connect.NewEgressServiceClient(conn).Status(ctx, &egressv1.StatusRequest{})
	})
	useChanges(c, status.Reload, "proxy.enabled", "proxy.enforce_on_docker", "proxy.credential_source")
	services := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*runnerv1.ServicesResponse), opts icebath.FollowOptions) error {
		return w.FollowBackgroundServices(ctx, nil, emit, opts).Wait()
	})
	all, _ := services.Value()
	unit, pid := unitOf(all, here.Profile)
	// The proxy starts, ends and fails by itself too. The stream says so, and the rest is read again.
	last := state.UseRef(c, "")
	stands := unit.GetState() + " " + strconv.Itoa(int(unit.GetPid()))
	state.UseEffect(c, func() state.Cleanup {
		if last.Current != "" && last.Current != stands {
			status.Reload()
		}
		last.Current = stands
		return nil
	}, state.On(stands))

	turn := link.Task(c, link.Job[turning, turned]{Name: "Change the key proxy", Inline: true,
		Ask: func(t turning) *link.Question {
			switch {
			case t.rotate:
				return &link.Question{Title: "Make new stand-in tokens?", Text: t.warning, Yes: "Make new ones", Danger: true}
			case !t.on:
				return &link.Question{Title: "Stop hiding your keys?", Text: "Sandboxes started from then on get your real API keys, and what they send no longer passes the rules of the proxy.", Yes: "Turn it off", Danger: true}
			}
			return nil
		},
		Run: link.Drain(func(ctx context.Context, conn link.Conn, t turning) (icebath.Stream[egressv1.TurnEvent], error) {
			return egressv1connect.NewEgressServiceClient(conn).Turn(ctx, &egressv1.TurnRequest{On: t.on, Again: t.again, Rotate: t.rotate, Stopped: t.stopped, CredentialSource: t.source, TunnelPort: int32(t.port)})
		}, func(_ turning, now turned, event *egressv1.TurnEvent) (turned, *link.Outcome) {
			switch {
			case event.GetLine() != nil:
				now.lines = append(slices.Clone(now.lines), event.GetLine())
			case event.GetDone() != nil:
				status.Reload()
				out := link.Judge(event.GetDone().GetOk(), event.GetDone().GetNote(), "")
				return now, &out
			}
			return now, nil
		})})
	control := link.Do(c, link.Act[verb]{Name: "Change the key proxy", Inline: true, Done: func(verb, link.Outcome) { status.Reload() },
		Ask: func(v verb) *link.Question {
			switch v.name {
			case "up":
				return &link.Question{Title: "Start the key proxy?", Text: "Docker sandboxes send their requests through it.", Yes: "Start it"}
			case "restart":
				return &link.Question{Title: "Restart the key proxy?", Text: "Docker sandboxes reach no provider while it restarts.", Yes: "Restart it", Danger: true}
			}
			text := "Docker sandboxes reach no provider until it runs again."
			if v.enforce {
				text += " New ones refuse to start without it."
			}
			return &link.Question{Title: "Stop the key proxy?", Text: text, Yes: "Stop it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, v verb) (link.Outcome, error) {
			done, err := runnerv1connect.NewRunnerServiceClient(conn).Control(ctx, &runnerv1.ControlRequest{Name: proxyService, Unit: proxyUnit, Verb: v.name, Profile: v.profile, Pid: v.pid, RequestId: rand.Text()})
			if done.GetRefusal() != "" {
				return link.Outcome{Tone: link.Broke, Said: joined(done.GetDone(), done.GetRefusal()), Detail: strings.Join(done.GetNotes(), "\n"), Next: done.GetHint()}, err
			}
			return link.Outcome{Said: done.GetDone(), Detail: strings.Join(done.GetNotes(), "\n")}, err
		}})
	reload := link.Do(c, link.Act[struct{}]{Name: "Read the rules again", Inline: true,
		Ask: func(struct{}) *link.Question {
			return &link.Question{Title: "Have the proxy read its rules again?", Text: "It uses the rules file as it is now, for every sandbox at once. New or changed API keys need a restart instead.", Yes: "Read them again"}
		},
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			_, err := egressv1connect.NewEgressServiceClient(conn).Reload(ctx, &egressv1.ReloadRequest{})
			return link.Did("The proxy uses the rules as they are now."), err
		}})

	var dialog element.Node
	if now, has := status.Value(); has && setting != "" {
		dialog = setProxy(setProps{now: now, again: setting == "again", close: func() { set("") }, run: turn.Run})
	}
	return element.Fragment(ui.Show(status, func(now *egressv1.StatusResponse) element.Node {
		items := []key{{}}
		for _, m := range now.GetMappings() {
			items = append(items, key{mapping: m})
		}
		for _, name := range now.GetUncovered() {
			items = append(items, key{bare: name})
		}
		own := func() []ui.Command {
			on := ui.Can("Hide the keys", "o", func() { set("on") })
			if now.GetEnabled() {
				on = ui.Do("Stop hiding the keys", "o", turn, turning{})
			}
			on.Busy = on.Busy || turn.Pending()
			commands := []ui.Command{on}
			for _, k := range controls {
				if slices.Contains(unit.GetVerbs(), k.verb) {
					commands = append(commands, ui.Do(k.label, k.key, control, verb{k.verb, here.Profile, pid, now.GetEnforce()}))
				}
			}
			if now.GetConfig() != "" {
				again := ui.Can("Set it up again", "s", func() { set("again") })
				again.Busy = turn.Pending()
				commands = append(commands, ui.Do("Read the rules again", "r", reload, struct{}{}), again)
			}
			if now.GetRotateWarning() != "" {
				commands = append(commands, ui.Do("Make new stand-in tokens", "t", turn, turning{on: true, again: true, rotate: true, warning: now.GetRotateWarning()}))
			}
			return commands
		}
		var page []ui.Command
		if turn.Pending() {
			page = append(page, ui.Can("Stop the work", "x", turn.Cancel))
		}
		head := ui.Status(ui.Good, "Your keys are hidden from Docker sandboxes")
		if !now.GetEnabled() {
			head = ui.Status(ui.Attention, "Docker sandboxes get your real API keys")
		}
		var unknown element.Node
		if services.Err() != nil {
			unknown = ui.Status(ui.Failed, "It is not known whether the proxy runs. "+link.Sentence(services.Err()))
		}
		return ui.Page([]element.Node{head, ui.Buttons(false, page...)}, told(unknown, ui.Outcome(turn), ui.Outcome(control), ui.Outcome(reload)), ui.Browse(ui.Browser[key]{
			Label: "Proxy and keys", Items: items, Page: page, Key: key.key,
			Group: func(k key) string {
				switch {
				case k.mapping != nil:
					return "Keys it puts in"
				case k.bare != "":
					return "Keys sandboxes still get"
				}
				return "Proxy"
			},
			Row: func(k key) ui.Row {
				switch {
				case k.mapping != nil:
					return ui.Row{State: ui.Good, Name: k.mapping.GetEnv(), About: strings.Join(k.mapping.GetHosts(), ", "), Status: "hidden"}
				case k.bare != "":
					return ui.Row{State: ui.Attention, Name: k.bare, Status: "not hidden"}
				}
				s, word := proxyState(unit, now)
				return ui.Row{State: s, Name: "Key proxy", Status: word}
			},
			Commands: func(k key) []ui.Command {
				if k.key() == "proxy" {
					return own()
				}
				return nil
			},
			Detail: func(k key) element.Node {
				switch {
				case k.mapping != nil:
					facts := []ui.Fact{{Label: "Goes to", Value: strings.Join(k.mapping.GetHosts(), ", ")}, {Label: "In the headers", Value: strings.Join(k.mapping.GetHeaders(), ", ")}, {Label: "Sandboxes have", Value: "A stand-in token"}}
					if len(k.mapping.GetAliases()) > 0 {
						facts = append(facts, ui.Fact{Label: "Also as", Value: strings.Join(k.mapping.GetAliases(), ", ")})
					}
					return ui.Sheet(facts...)
				case k.bare != "":
					return ui.Status(ui.Attention, now.GetUncoveredNote())
				}
				return proxyDetail(now, unit, turn.State().lines)
			},
		}))
	}), dialog)
})

// unitOf returns the proxy of a profile among the server's services, with the process that runs it when that is another icebath.
func unitOf(all *runnerv1.ServicesResponse, profile string) (*runnerv1.Unit, int32) {
	var found *runnerv1.Unit
	var pid int32
	for _, service := range all.GetServices() {
		if service.GetName() != proxyService {
			continue
		}
		for _, unit := range service.GetUnits() {
			if unit.GetName() != proxyUnit || unit.GetProfile() != profile && unit.GetProfile() != "" {
				continue
			}
			if !service.GetElsewhere() {
				return unit, 0
			}
			if found == nil {
				found, pid = unit, service.GetPid()
			}
		}
	}
	return found, pid
}

// unitStates are the states of a unit, as the runner names them.
var unitStates = map[string]ui.State{"running": ui.Good, "starting": ui.Working, "waiting": ui.Attention, "failed": ui.Failed, "stopped": ui.Off}

func proxyState(unit *runnerv1.Unit, now *egressv1.StatusResponse) (ui.State, string) {
	switch {
	case unit != nil:
		return unitStates[unit.GetState()], unit.GetState()
	case now.GetPid() == 0:
		return ui.Off, "stopped"
	case now.GetListening():
		return ui.Good, "running"
	}
	return ui.Attention, "not listening"
}

func proxyDetail(now *egressv1.StatusResponse, unit *runnerv1.Unit, lines []*egressv1.TurnLine) element.Node {
	s, word := proxyState(unit, now)
	runs := ui.Fact{Label: "Proxy", Value: cmp.Or(unit.GetSaid(), word), State: s}
	if unit.GetUnwell() != "" {
		runs.Notes = []string{unit.GetUnwell()}
	}
	without := ui.Fact{Label: "Without the proxy", Value: "Docker sandboxes refuse to start"}
	if !now.GetEnforce() {
		without.Value, without.State = "Docker sandboxes start all the same, with the real keys", ui.Attention
	}
	facts := []ui.Fact{runs, {Label: "Reads the keys from", Value: now.GetCredentialSource()}, without, {Label: "Port", Value: strconv.Itoa(int(now.GetPort()))},
		{Label: "Program", Value: cmp.Or(now.GetBinary(), "Not installed. Hiding the keys installs it.")}}
	for _, f := range []ui.Fact{{Label: "Version", Value: now.GetVersion()}, {Label: "Rules file", Value: now.GetConfig()}, {Label: "Certificate", Value: now.GetAuthority()}} {
		if f.Value != "" {
			facts = append(facts, f)
		}
	}
	var did element.Node
	if len(lines) > 0 {
		tones := map[egressv1.Tone]ui.State{egressv1.Tone_TONE_GOOD: ui.Good, egressv1.Tone_TONE_WARN: ui.Attention, egressv1.Tone_TONE_BAD: ui.Failed}
		all := make([]element.Node, len(lines))
		for i, l := range lines {
			all[i] = ui.Status(tones[l.GetTone()], l.GetText())
		}
		did = part("What the server did", all...)
	}
	return detail(component.Text("A Docker sandbox sends a stand-in token, and the proxy puts the real key in its place on the way to the provider.", ui.Prose), did, ui.Sheet(facts...))
}

type setProps struct {
	now   *egressv1.StatusResponse
	again bool
	close func()
	run   func(turning)
}

// setProxy asks how to hide the keys. What the server does shows on the page, so the dialog makes way for it.
var setProxy = component.New(func(c *state.Ctx, p setProps) element.Node {
	known := link.Load(c, func(ctx context.Context, conn link.Conn) (*secretsv1.SourcesResponse, error) {
		return secretsv1connect.NewSecretServiceClient(conn).Sources(ctx, &secretsv1.SourcesRequest{Bare: true})
	})
	title, yes := "Hide your keys from sandboxes", "Hide the keys"
	if p.again {
		title, yes = "Set the key proxy up again", "Set it up"
	}
	return sheet(title, yes, false, turning{on: true, again: p.again, port: float64(p.now.GetPort())}, func(_ context.Context, t turning) error {
		if int32(t.port) == p.now.GetPort() {
			t.port = 0 // The setting stays as it is.
		}
		p.close()
		p.run(t)
		return nil
	}, p.close, func(t state.Binding[turning]) []element.Node {
		sources := []component.Choice[string]{option("same", "As the settings say: "+cmp.Or(p.now.GetCredentialSource(), "env"), "", ""), option("env", "The environment", "", "env")}
		found, _ := known.Value()
		for _, store := range found.GetSources() {
			sources = append(sources, option(store.GetName(), store.GetLabel(), "", store.GetName()))
		}
		var trouble element.Node
		if known.Err() != nil {
			trouble = ui.Status(ui.Failed, "The secret stores could not be read. "+link.Sentence(known.Err()))
		}
		return []element.Node{
			component.Text("icebath looks for your provider keys, installs the proxy when it is missing, and makes a certificate and a stand-in token for each key.", ui.Prose),
			ui.Select(component.SelectProps[string]{Field: component.Field[string]{Label: "Read the real keys from", AutoFocus: true, Value: t.Field(func(t *turning) *string { return &t.source })}, Choices: component.Choices[string]{Options: sources}}), trouble,
			component.NumberInput(component.NumberInputProps{Label: "Port", Hint: "The proxy takes the two ports after it too.", Min: 1, Max: 65533, Width: 14, Value: t.Field(func(t *turning) *float64 { return &t.port })}),
			component.Checkbox(component.ToggleProps{Label: "Set it up without starting it", Value: t.Field(func(t *turning) *bool { return &t.stopped })}),
		}
	})
})

// tape is what the proxy wrote, the newest first.
type tape struct {
	file    *logsv1.File // Nil while the proxy has written nothing.
	records []*logsv1.Record
	cut     bool
}

// passed lists what the proxy wrote about the requests that passed it.
var passed = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (tape, error) {
		// The log of the proxy lies in the proxy's own folder, beside its rules.
		status, err := egressv1connect.NewEgressServiceClient(conn).Status(ctx, &egressv1.StatusRequest{})
		if err != nil || status.GetConfig() == "" {
			return tape{}, err
		}
		logs := logsv1connect.NewLogsServiceClient(conn)
		files, err := logs.Files(ctx, &logsv1.FilesRequest{})
		if err != nil {
			return tape{}, err
		}
		folder := path.Dir(strings.ReplaceAll(status.GetConfig(), `\`, "/")) + "/"
		at := slices.IndexFunc(files.GetFiles(), func(f *logsv1.File) bool {
			return slices.ContainsFunc(f.GetPaths(), func(p string) bool { return strings.HasPrefix(strings.ReplaceAll(p, `\`, "/"), folder) })
		})
		if at < 0 {
			return tape{}, nil
		}
		got, err := logs.Read(ctx, &logsv1.ReadRequest{File: files.GetFiles()[at].GetName(), Count: 500})
		records := slices.Clone(got.GetRecords())
		slices.Reverse(records)
		return tape{files.GetFiles()[at], records, got.GetCut()}, err
	})
	state.UseInterval(c, readEvery, read.Reload)
	return ui.Show(read, func(now tape) element.Node {
		type entry struct {
			*logsv1.Record
			key string
		}
		items := make([]entry, len(now.records))
		for i, r := range now.records {
			items[i] = entry{r, fmt.Sprintf("%d %s", len(now.records)-i, r.GetText())}
		}
		var top []element.Node
		if now.file != nil {
			said := now.file.GetTitle() + ", " + words.Size(float64(now.file.GetSize()))
			if now.cut {
				said += ", the newest 500 lines"
			}
			top = []element.Node{ui.Quiet(said, ui.Line)}
		}
		return ui.Page(top, ui.Browse(ui.Browser[entry]{
			Label: "Requests", Items: items, Key: func(e entry) string { return e.key },
			Row: func(e entry) ui.Row {
				return ui.Row{State: map[string]ui.State{"warn": ui.Attention, "error": ui.Failed}[e.GetLevel()], Name: line(cmp.Or(e.GetMessage(), e.GetText())), Status: ago(words.Ago, e.Record)}
			},
			Detail: func(e entry) element.Node {
				facts := []ui.Fact{}
				for _, f := range e.GetFields() {
					facts = append(facts, ui.Fact{Label: f.GetName(), Value: plain(f.GetValue())})
				}
				return detail(component.Text(plain(cmp.Or(e.GetMessage(), e.GetText())), style.Style{TextWrap: style.WrapChar}), ui.Sheet(facts...))
			},
			Empty: vacant("The proxy has written nothing", "Once it runs, what passes it is listed here.", ui.Can("Read it again", "r", read.Reload)),
		}))
	})
})

func ago(words func(time.Duration) string, r *logsv1.Record) string {
	if r.GetTime() == nil {
		return ""
	}
	return words(time.Since(r.GetTime().AsTime()))
}
