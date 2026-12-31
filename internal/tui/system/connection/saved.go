package connection

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	remotev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1/remotev1connect"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// saving is the server a profile of this computer saved, without its password.
type saving struct {
	profile   string
	shown     string // Its address. Empty when the profile uses this computer's own server.
	password  bool
	cleartext bool // Its traffic crosses a network unencrypted.
	problem   string
}

// useSaved follows the server that this computer's profile saved. RemoteService answers for the computer its server runs on, so a window
// that works on a saved server reads this computer's own file through the SDK.
func useSaved(c *state.Ctx) link.Data[saving] {
	l := state.Use(c, link.Current)
	return link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(saving), opts icebath.FollowOptions) error {
		if here := l.Here(); here.Remote() {
			_, profile, address, err := own(here)
			s := saving{profile: profile, shown: shown(address), password: secret(address) != "", cleartext: cleartext(address)}
			if err != nil {
				s.problem = err.Error()
			}
			emit(s)
			<-ctx.Done()
			return ctx.Err()
		}
		return w.FollowSavedServer(ctx, &remotev1.GetRequest{}, func(got *remotev1.GetResponse) {
			emit(saving{got.GetProfile(), got.GetShown(), got.GetHasPassword(), got.GetCleartext(), got.GetProblem()})
		}, opts).Wait()
	})
}

// own finds the profile of this computer's settings folder whose saved server the window works on, with the folder and the address. The
// window's profile there may be another one than the profile here, when the saved server has none of that name.
func own(here link.Server) (dir, profile, address string, err error) {
	if dir, err = icebath.Home(); err != nil {
		return "", "", "", err
	}
	if address, err = icebath.Saved(dir, here.Profile); err == nil && shown(address) == here.Reach.Server {
		return dir, here.Profile, address, nil
	}
	found, _ := os.ReadDir(filepath.Join(dir, "profiles"))
	var names []string
	for _, entry := range found {
		at, err := icebath.Saved(dir, entry.Name())
		if err == nil && at != "" && shown(at) == here.Reach.Server {
			names, address = append(names, entry.Name()), at
		}
	}
	switch len(names) {
	case 1:
		return dir, names[0], address, nil
	case 0:
		return dir, here.Profile, "", nil
	}
	return dir, here.Profile, "", errors.New("The profiles " + strings.Join(names, ", ") + " of this computer all use this server, and this window cannot tell which of them it belongs to. Change the saved server from a window on this computer's own server.")
}

func shown(address string) string {
	if address == "" {
		return ""
	}
	return icebath.Redacted(address)
}

// secret returns the password an address carries.
func secret(address string) string {
	if u, err := url.Parse(address); err == nil && u.User != nil {
		password, _ := u.User.Password()
		return password
	}
	return ""
}

// cleartext reports whether a client reaches the server at address over a network without encryption.
func cleartext(address string) bool {
	return strings.HasPrefix(address, "http://") && !icebath.SameComputer(address)
}

const unencrypted = "The connection to it is not encrypted, so its password and everything you send can be read on the network in between."

// savedSheet describes the saved server.
func savedSheet(s saving, here link.Server) element.Node {
	switch {
	case s.problem != "":
		return ui.Status(ui.Failed, s.problem)
	case s.shown == "":
		return ui.Quiet("None. Profile "+s.profile+" uses the icebath server of this computer. Save the address of another one to work there from every icebath client of this profile.", ui.Prose)
	}
	address := ui.Fact{Label: "Address", Value: s.shown, State: ui.Good, Notes: []string{"This window works there."}}
	switch {
	case !here.Remote():
		address.State, address.Notes = ui.Attention, []string{"This window does not work there now."}
	case !here.Connected:
		address.State, address.Notes = ui.Failed, []string{"This window works there, and it does not answer now."}
	}
	password := ui.Fact{Label: "Password", Value: "Saved"}
	if !s.password {
		password = ui.Fact{Label: "Password", Value: "None", State: ui.Attention}
	}
	facts := []ui.Fact{address, password, {Label: "Used by", Value: "Every icebath client of profile " + s.profile + " on this computer"}}
	if s.cleartext {
		facts = append(facts, ui.Fact{Label: "Encryption", Value: "None", State: ui.Attention, Notes: []string{unencrypted}})
	}
	return ui.Sheet(facts...)
}

// useReturn goes back to the server the window fell back from.
func useReturn(c *state.Ctx, l *link.Link) link.Doing[struct{}, struct{}] {
	return link.Do(c, link.Act[struct{}]{Name: "Go back to the saved server", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		if !link.Consented(ctx) {
			to := l.Here().Reach.Fell
			return link.Outcome{Ask: &link.Question{Title: "Go back to " + to + "?", Text: leaving(ctx, conn, l.Here()), Yes: "Go back"}}, nil
		}
		return link.Outcome{}, l.Return(ctx)
	}})
}

// leaving says what happens to the work on the server the window is about to leave.
func leaving(ctx context.Context, conn link.Conn, here link.Server) string {
	busy, err := serverv1connect.NewServerServiceClient(conn).Busy(ctx, &serverv1.BusyRequest{})
	inside := here.Reach.Server == ""
	switch {
	case err != nil:
		return "The server this window leaves did not say what it is running: " + link.Sentence(err)
	case busy.GetSummary() == "" && inside:
		return "The server inside this program stops when the window leaves it. Nothing is running there now."
	case busy.GetSummary() == "":
		return "Nothing is running now on the server this window leaves."
	case inside:
		return "The server inside this program stops when the window leaves it, so the window stays until its work ends. " + busy.GetSummary()
	}
	return "This keeps running on the server this window leaves. " + busy.GetSummary()
}

// target is a server the person typed.
type target struct{ address, password string }

// reaches checks whether the server of t answers and accepts its password, from this computer.
func reaches(ctx context.Context, conn link.Conn, here link.Server, t target) (*remotev1.CheckResponse, error) {
	if !here.Remote() {
		return remotev1connect.NewRemoteServiceClient(conn).Check(ctx, &remotev1.CheckRequest{Address: t.address, Password: t.password})
	}
	// The server the window works on is on another computer and would check from there.
	full, err := t.whole(here)
	if err != nil {
		return nil, err
	}
	answer := &remotev1.CheckResponse{Address: shown(full)}
	there, err := icebath.Remote(ctx, full, icebath.ClientOptions{Label: icebath.Label{Name: "icebath", Kind: icebath.KindTUI}})
	if unreached, ok := errors.AsType[*icebath.UnreachedError](err); ok {
		answer.Rejected, answer.Problem = unreached.Rejected, unreached.Error()
		return answer, nil
	}
	if err != nil {
		return nil, err
	}
	answer.Answers = true
	return answer, there.Close()
}

// whole returns the address a client dials for t, with the saved password when t has none and names the host of the saved server. An
// empty address is the saved server.
func (t target) whole(here link.Server) (string, error) {
	_, _, saved, err := own(here)
	if err != nil {
		return "", err
	}
	full, err := icebath.Normalize(cmp.Or(t.address, saved), t.password)
	if err != nil || secret(full) != "" {
		return full, err
	}
	to, err := url.Parse(full)
	if err != nil {
		return "", err
	}
	if was, err := url.Parse(saved); err == nil && strings.EqualFold(was.Hostname(), to.Hostname()) {
		return icebath.Normalize(full, secret(saved))
	}
	return "", errors.New("Give the password for the server at " + shown(full) + ", or paste the connection link shown on that computer.")
}

// checked puts the answer of a check into words.
func checked(got *remotev1.CheckResponse) link.Outcome {
	if !got.GetAnswers() {
		return link.Judge(false, got.GetProblem(), "")
	}
	return link.Outcome{Said: "The server at " + got.GetAddress() + " answers and accepts the password.", Detail: got.GetProblem()}
}

// useCheck checks the server the profile saved.
func useCheck(c *state.Ctx) link.Doing[string, struct{}] {
	l := state.Use(c, link.Current)
	return link.Do(c, link.Act[string]{Name: "Check the saved server", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ string) (link.Outcome, error) {
		got, err := reaches(ctx, conn, l.Here(), target{})
		if err != nil {
			return link.Outcome{}, err
		}
		return checked(got), nil
	}})
}

// useClear has the profile use this computer's own server again. The window moves there by itself.
func useClear(c *state.Ctx) link.Doing[string, struct{}] {
	l := state.Use(c, link.Current)
	return link.Do(c, link.Act[string]{Name: "Stop using the saved server", Inline: true, Call: func(ctx context.Context, conn link.Conn, profile string) (link.Outcome, error) {
		here := l.Here()
		if !link.Consented(ctx) {
			text := "Every icebath client of profile " + profile + " on this computer uses this computer's own server from now on. The address and the password are forgotten."
			if here.Remote() {
				text = paragraphs(text, leaving(ctx, conn, here))
			}
			return link.Outcome{Ask: &link.Question{Title: "Stop using the saved server?", Text: text, Yes: "Stop using it"}}, nil
		}
		if !here.Remote() {
			done, err := remotev1connect.NewRemoteServiceClient(conn).Set(ctx, &remotev1.SetRequest{Clear: true})
			return link.Did(done.GetNote()), moved(err)
		}
		dir, name, _, err := own(here)
		if err != nil {
			return link.Outcome{}, err
		}
		return link.Outcome{}, icebath.Save(dir, name, "")
	}})
}

// moved forgives a call that ended because the window moved, which a change of the saved server makes it do once it is saved.
func moved(err error) error {
	if errors.Is(err, icebath.ErrMoved) {
		return nil
	}
	return err
}

// useSave saves the server a person typed, once they saw where their work goes and what keeps running on the server the window leaves.
func useSave(c *state.Ctx, done func()) link.Doing[target, struct{}] {
	l := state.Use(c, link.Current)
	return link.Do(c, link.Act[target]{Name: "Use another server", Done: func(_ target, out link.Outcome) {
		done()
		if out.Said != "" {
			l.Tell(link.Notice{Tone: link.Good, Title: "Server saved", Body: out.Said})
		}
	}, Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
		here := l.Here()
		if !link.Consented(ctx) {
			got, err := reaches(ctx, conn, here, t)
			if err != nil {
				return link.Outcome{}, err
			}
			if got.GetRejected() {
				return checked(got), nil
			}
			text := "Every icebath client of this profile on this computer sends its work and its credentials to " + got.GetAddress() + " from now on."
			if !got.GetAnswers() {
				text = paragraphs(text, got.GetProblem()+" The window stays where it is until that server answers.")
			}
			if cleartext(got.GetAddress()) {
				text = paragraphs(text, unencrypted)
			}
			return link.Outcome{Ask: &link.Question{Title: "Use the server at " + got.GetAddress() + "?", Text: paragraphs(text, leaving(ctx, conn, here)), Yes: "Use it", Danger: true}}, nil
		}
		if !here.Remote() {
			saved, err := remotev1connect.NewRemoteServiceClient(conn).Set(ctx, &remotev1.SetRequest{Address: t.address, Password: t.password})
			return link.Did(saved.GetNote()), moved(err)
		}
		full, err := t.whole(here)
		if err != nil {
			return link.Outcome{}, err
		}
		dir, name, _, err := own(here)
		if err != nil {
			return link.Outcome{}, err
		}
		return link.Outcome{}, icebath.Save(dir, name, full)
	}})
}

type useServerProps struct {
	open bool
	set  func(bool)
}

// useServer is the dialog that takes the address of another server. It stays open with what the person typed until the server is saved.
var useServer = component.New(func(c *state.Ctx, p useServerProps) element.Node {
	return ui.Dialog(component.DialogProps{Title: "Use another server", Width: style.Clamp(40, style.Full-6, 76), Open: state.Bind(p.open, p.set)}, serverForm(p))
})

var serverForm = component.New(func(c *state.Ctx, p useServerProps) element.Node {
	l := state.Use(c, link.Current)
	save := useSave(c, func() { p.set(false) })
	check := link.Do(c, link.Act[target]{Name: "Check the server", Inline: true, Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
		got, err := reaches(ctx, conn, l.Here(), t)
		if err != nil {
			return link.Outcome{}, err
		}
		return checked(got), nil
	}})
	return component.Form(component.FormProps[target]{Action: save.Submit, Render: func(t state.Binding[target]) element.Node {
		now := t.Get()
		try := ui.Do("Check it first", "", check, now)
		try.Disabled = try.Disabled || strings.TrimSpace(now.address) == ""
		return component.Col(component.Props{Gap: 1},
			component.Input(component.InputProps{Label: "Address or connection link", Placeholder: "icebath.example.com", Required: true, AutoFocus: true,
				Hint: "The link from the Sharing tab of the other computer carries its password.", Value: t.Field(func(t *target) *string { return &t.address })}),
			component.Input(component.InputProps{Label: "Password", Mask: '•', Hint: "Leave it empty when the link has it, or to keep the saved one.",
				Value: t.Field(func(t *target) *string { return &t.password })}),
			ui.Outcome(check),
			component.Row(component.Props{Gap: 1}, component.Button(component.ButtonProps{Label: "Use this server", Submit: true}), ui.Button(try, false)))
	}})
})
