package safety

import (
	"cmp"
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// sample is a command the server is asked about, to hear what a place means for what the agent may do. It never runs.
const sample = "rm -rf build"

// sandbox is the page of where the agent's commands run: every place the server offers, and what each profile uses.
var sandbox = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "places")
	of, choose := state.UseState(c, "")
	trail := state.Use(c, ui.Here)
	shell.UseVisit(c, v, func(v shell.Visit) {
		if asked(v) {
			show(settings)
			return
		}
		show("places")
		if name, isProfile := strings.CutPrefix(strings.TrimSpace(v.Argument), "@"); isProfile {
			name, _, _ = strings.Cut(name, " ")
			choose(name)
		}
		if name := named(v.Argument, "status", "list", "use"); name != "" {
			trail.Open(name, name)
		}
	})
	here := state.Use(c, state.Use(c, link.Current).Server())
	profile := cmp.Or(of, here.Profile)
	return frame(ui.Parts("Where commands run", state.Bind(at, show),
		ui.Part{ID: "places", Label: "Places", Content: places(placesProps{profile: profile, own: here.Profile, back: func() { choose("") }})},
		ui.Part{ID: "profiles", Label: "Profiles", Content: uses(func(name string) { choose(name); show("places") })},
		settingsPart("sandbox", v)))
})

type placesProps struct {
	profile string // The profile the page is about.
	own     string // The profile of the window.
	back    func() // Turns to the profile of the window again.
}

// place is a place of a profile, as an action names it.
type place struct {
	profile, name, title, about string
	ready                       bool // It can run commands now.
}

// preparing is how the preparation of a place goes.
type preparing struct{ lines []string }

// places lists where the commands of a profile can run, with what each place lacks.
var places = component.New(func(c *state.Ctx, p placesProps) element.Node {
	nav := state.Use(c, shell.Current)
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (*terminalv1.BackendsResponse, error) {
		return terminalv1connect.NewBackendServiceClient(conn).Backends(ctx, &terminalv1.BackendsRequest{Profile: p.profile})
	}, p.profile)
	useChanges(c, list.Reload, "terminal.backend")
	use := link.Do(c, link.Act[place]{Name: "Change where commands run", Done: func(place, link.Outcome) { list.Reload() },
		Call: func(ctx context.Context, conn link.Conn, to place) (link.Outcome, error) {
			if !link.Consented(ctx) {
				return moving(ctx, conn, to)
			}
			done, err := terminalv1connect.NewBackendServiceClient(conn).Use(ctx, &terminalv1.UseRequest{Backend: to.name, Profile: to.profile})
			out := link.Did(done.GetNote())
			if !to.ready {
				out.Tone = link.Warned
			}
			if done.GetHeld() {
				out.Tone, out.Next = link.Warned, "Nothing changed for the commands that run now."
			}
			return out, err
		}})
	prepare := link.Task(c, link.Job[place, preparing]{Name: "Prepare a place", Inline: true, Done: func(place, link.Outcome) { list.Reload() },
		Ask: func(to place) *link.Question {
			return &link.Question{Title: "Prepare " + to.title + "?", Text: cmp.Or(sentence(to.about), "The server gets it ready to run commands."), Yes: "Prepare it"}
		},
		Run: link.Drain(func(ctx context.Context, conn link.Conn, to place) (icebath.Stream[terminalv1.PrepareResponse], error) {
			return terminalv1connect.NewBackendServiceClient(conn).Prepare(ctx, &terminalv1.PrepareRequest{Backend: to.name, Profile: to.profile})
		}, func(to place, now preparing, message *terminalv1.PrepareResponse) (preparing, *link.Outcome) {
			if message.GetLine() != "" {
				now.lines = append(slices.Clone(now.lines[max(0, len(now.lines)-199):]), message.GetLine())
			}
			if !message.GetDone() {
				return now, nil
			}
			out := link.Judge(message.GetError() == "", cmp.Or(message.GetError(), to.title+" is prepared."), "")
			return now, &out
		})})

	page := []ui.Command{ui.Can("Check again", "r", list.Reload)}
	if p.profile != p.own {
		page = append(page, ui.Can("Back to the profile "+p.own, "b", p.back))
	}
	if prepare.Pending() {
		page = append(page, ui.Can("Stop preparing", "x", prepare.Cancel))
	}
	return ui.Show(list, func(all *terminalv1.BackendsResponse) element.Node {
		var held element.Node
		if all.GetVariable() != "" {
			held = ui.Status(ui.Attention, "The environment variable "+all.GetVariable()+" decides, whatever is chosen here.")
		}
		now := "Nothing is chosen"
		if at := slices.IndexFunc(all.GetBackends(), (*terminalv1.Backend).GetSelected); at >= 0 {
			now = "Its commands run on " + all.GetBackends()[at].GetTitle()
		}
		return ui.Page([]element.Node{component.Text("Profile " + all.GetProfile() + ". " + now + "."), ui.Buttons(false, page...)}, held, told(ui.Outcome(prepare)), ui.Browse(ui.Browser[*terminalv1.Backend]{
			Label: "Places", Items: all.GetBackends(), Page: page, Key: (*terminalv1.Backend).GetName,
			Row: func(b *terminalv1.Backend) ui.Row {
				row := ui.Row{State: placeState(b), Name: b.GetTitle(), About: b.GetAbout(), Status: b.GetState()}
				if b.GetSelected() {
					row.Status = "in use, " + b.GetState()
				}
				return row
			},
			Commands: func(b *terminalv1.Backend) []ui.Command {
				to := place{all.GetProfile(), b.GetName(), b.GetTitle(), b.GetAbout(), b.GetReady()}
				var commands []ui.Command
				if !b.GetSelected() {
					commands = append(commands, ui.Do("Run commands here", "u", use, to))
				}
				if b.GetSection() != "" && p.profile == p.own {
					commands = append(commands, ui.Can("Set it up", "s", func() { nav.Setting(b.GetSection()) }))
				}
				if b.GetPrepares() {
					to.about = b.GetReadies()
					commands = append(commands, ui.Do("Prepare it", "p", prepare, to))
				}
				return commands
			},
			Detail: func(b *terminalv1.Backend) element.Node {
				var work element.Node
				if on, going := prepare.On(); going && on.name == b.GetName() {
					work = part("Preparing it", component.Spinner(component.SpinnerProps{Label: "The server prepares it"}), component.Text(plain(strings.Join(prepare.State().lines, "\n"))))
				}
				var elsewhere element.Node
				if b.GetSection() != "" && p.profile != p.own {
					elsewhere = ui.Quiet("Its settings are changed from a window in the profile "+p.profile+".", ui.Prose)
				}
				return detail(work, placeDetail(placeProps{backend: b, profile: all.GetProfile()}).Key(b.GetName()), elsewhere)
			},
			Empty: ui.Empty("No place to run commands", "The server offers none.", page[0]),
		}))
	})
})

func placeState(b *terminalv1.Backend) ui.State {
	switch {
	case b.GetReady():
		return ui.Good
	case b.GetSelected():
		return ui.Attention
	case b.GetMissing():
		return ui.Failed
	}
	return ui.Off
}

// moving returns the question before the commands of a profile run somewhere else: what the server says of the place, and what happens to
// risky commands there.
func moving(ctx context.Context, conn link.Conn, to place) (link.Outcome, error) {
	gate := approvalsv1connect.NewApprovalsServiceClient(conn)
	there, err := gate.Test(ctx, &approvalsv1.TestRequest{Command: sample, Backend: to.name, Profile: to.profile})
	if err != nil {
		return link.Outcome{}, err
	}
	now, err := gate.Test(ctx, &approvalsv1.TestRequest{Command: sample, Profile: to.profile})
	if err != nil {
		return link.Outcome{}, err
	}
	leaves := ""
	if now.GetIsolated() && !there.GetIsolated() {
		leaves = "The commands leave the sandbox and can reach what " + to.title + " can reach."
	}
	return link.Outcome{Ask: &link.Question{Title: "Run the commands of the profile " + to.profile + " on " + to.title + "?",
		Text: lined(sentence(to.about), leaves, "Of a risky command there the server says: "+plain(there.GetDetail()), "It counts from the next command."), Yes: "Run them there", Danger: true}}, nil
}

type placeProps struct {
	backend *terminalv1.Backend
	profile string
}

// placeDetail shows what a place is, what it needs, and what happens to risky commands there.
var placeDetail = component.New(func(c *state.Ctx, p placeProps) element.Node {
	b := p.backend
	risk := link.Load(c, func(ctx context.Context, conn link.Conn) (*approvalsv1.TestResponse, error) {
		return approvalsv1connect.NewApprovalsServiceClient(conn).Test(ctx, &approvalsv1.TestRequest{Command: sample, Backend: b.GetName(), Profile: p.profile})
	}, b.GetName(), p.profile)
	var why element.Node
	if b.GetWhy() != "" {
		why = ui.Status(ui.Attention, b.GetWhy())
	}
	var needs []ui.Fact
	for _, check := range b.GetChecks() {
		f := ui.Fact{Label: check.GetLabel(), Value: check.GetState(), State: ui.Good}
		if check.GetDetail() != "" {
			f.Notes = append(f.Notes, check.GetDetail())
		}
		if !check.GetOk() {
			f.State = ui.Failed
			if check.GetFix() != "" {
				f.Notes = append(f.Notes, check.GetFix())
			}
		}
		needs = append(needs, f)
	}
	var checks element.Node
	if len(needs) > 0 {
		checks = part("What it needs", ui.Sheet(needs...))
	}
	return detail(component.Text(sentence(b.GetAbout()), ui.Prose), why,
		part("Risky commands there", ui.Show(risk, func(v *approvalsv1.TestResponse) element.Node {
			alone := ui.Fact{Label: "A sandbox of its own", Value: "No"}
			if v.GetIsolated() {
				alone.Value, alone.State = "Yes", ui.Good
			}
			return component.Col(component.Props{FlexShrink: style.Off}, ui.Sheet(alone), component.Text(plain(v.GetDetail()), ui.Prose), ui.Quiet("What the server says about "+sample+".", ui.Prose))
		})), checks)
})

// usage is what a profile uses.
type usage struct {
	profile  *profilev1.Profile
	now      *terminalv1.Backend
	variable string
	trouble  string // Why it is not known.
}

// uses lists where the commands of each profile run.
var uses = component.New(func(c *state.Ctx, open func(profile string)) element.Node {
	here := state.Use(c, state.Use(c, link.Current).Server())
	list := link.Load(c, func(ctx context.Context, conn link.Conn) ([]usage, error) {
		profiles, err := profilev1connect.NewProfileServiceClient(conn).List(ctx, &profilev1.ListRequest{})
		if err != nil {
			return nil, err
		}
		var all []usage
		for _, profile := range profiles.GetProfiles() {
			u := usage{profile: profile, trouble: profile.GetUnusable()}
			if u.trouble == "" {
				// A profile that cannot say it does not hide what the others use.
				got, err := terminalv1connect.NewBackendServiceClient(conn).Backends(ctx, &terminalv1.BackendsRequest{Profile: profile.GetName()})
				if err != nil {
					u.trouble = link.Sentence(err)
				}
				u.variable = got.GetVariable()
				if at := slices.IndexFunc(got.GetBackends(), (*terminalv1.Backend).GetSelected); at >= 0 {
					u.now = got.GetBackends()[at]
				}
			}
			all = append(all, u)
		}
		return all, nil
	})
	return ui.Show(list, func(all []usage) element.Node {
		return ui.Browse(ui.Browser[usage]{Label: "Profiles", Items: all, Key: func(u usage) string { return u.profile.GetName() },
			Row: func(u usage) ui.Row {
				row := ui.Row{Name: u.profile.GetName(), About: u.now.GetTitle(), State: placeState(u.now), Status: u.now.GetState()}
				switch {
				case u.trouble != "":
					row.State, row.About, row.Status = ui.Failed, "", "not known"
				case u.now == nil:
					row.State, row.About, row.Status = ui.Off, "Nothing is chosen", ""
				}
				return row
			},
			Page: []ui.Command{ui.Can("Read it again", "r", list.Reload)},
			Commands: func(u usage) []ui.Command {
				return []ui.Command{ui.Can("See and change its place", "u", func() { open(u.profile.GetName()) })}
			},
			Detail: func(u usage) element.Node {
				if u.trouble != "" {
					return ui.Status(ui.Failed, "It is not known where its commands run. "+u.trouble)
				}
				facts := []ui.Fact{{Label: "Commands run on", Value: cmp.Or(u.now.GetTitle(), "Nothing"), State: placeState(u.now), Notes: []string{joined(sentence(u.now.GetAbout()), u.now.GetWhy())}}}
				if u.variable != "" {
					facts = append(facts, ui.Fact{Label: "Decided by", Value: "The environment variable " + u.variable, State: ui.Attention})
				}
				if u.profile.GetName() == here.Profile {
					facts = append(facts, ui.Fact{Label: "This window", Value: "Works in this profile"})
				}
				return ui.Sheet(facts...)
			},
			Empty: ui.Empty("No profile", "The server lists none.", ui.Can("Read it again", "r", list.Reload))})
	})
})
