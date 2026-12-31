package link

import (
	"context"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
	"github.com/lotekrelay/matrix/state"
)

// Webapp is a hook that follows the web client of the server: whether it is on, where a browser opens it, why it cannot be used, and the
// browsers signed in.
func Webapp(c *state.Ctx) Data[*webappv1.GetResponse] {
	return Live(c, func(ctx context.Context, w *icebath.Client, emit func(*webappv1.GetResponse), opts icebath.FollowOptions) error {
		return icebath.Follow(ctx, icebath.Course[webappv1.GetRequest, webappv1.GetResponse]{
			Open:    icebath.Opens[webappv1.GetRequest, webappv1.GetResponse](webappv1connect.NewWebappServiceClient(w.Conn()).Watch),
			Request: func(icebath.Opening) *webappv1.GetRequest { return &webappv1.GetRequest{} },
			Take:    func(now *webappv1.GetResponse) bool { emit(now); return true },
		}, opts).Wait()
	})
}

// WebappTurn returns the action that turns the web client on until it is turned off, or off. It asks before it turns it on, in the words of
// the server's setting, and before it turns it off while a browser is signed in.
func WebappTurn() Act[bool] {
	return Act[bool]{Name: "Change the web client", Call: func(ctx context.Context, conn Conn, on bool) (Outcome, error) {
		web := webappv1connect.NewWebappServiceClient(conn)
		if !Consented(ctx) {
			now, err := web.Get(ctx, &webappv1.GetRequest{})
			switch n := len(now.GetBrowsers()); {
			case err != nil:
				return Outcome{}, err
			case on && now.GetProblem() != "":
				return Judge(false, now.GetProblem(), ""), nil
			case on:
				told, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: "webapp.enabled"})
				return Outcome{Ask: &Question{Title: "Turn the web client on?", Yes: "Turn on", Danger: true,
					Text: strings.TrimSpace(told.GetSetting().GetDescription() + " " + told.GetSetting().GetHelp())}}, err
			case n > 0:
				return Outcome{Ask: &Question{Title: "Turn the web client off?", Yes: "Turn off", Danger: true,
					Text: "Turning it off signs every browser out at once. " + signedInNow(n) + " " + unsent}}, nil
			}
		}
		done, err := web.Turn(ctx, &webappv1.TurnRequest{On: on})
		return Did(done.GetNote()), err
	}}
}

// unsent is what a browser that is signed out loses.
const unsent = "What runs there ends at once, and what was typed there and not sent can be lost."

func signedInNow(n int) string {
	if n == 1 {
		return "1 browser is signed in."
	}
	return strconv.Itoa(n) + " browsers are signed in."
}

// WebappSignOut returns the action that signs out the browser with an ID, or every browser for an empty one. It asks first and names the
// browser, unless there is none to sign out.
func WebappSignOut() Act[string] {
	return Act[string]{Name: "Sign out", Call: func(ctx context.Context, conn Conn, id string) (Outcome, error) {
		web := webappv1connect.NewWebappServiceClient(conn)
		if !Consented(ctx) {
			now, err := web.Get(ctx, &webappv1.GetRequest{})
			if err != nil {
				return Outcome{}, err
			}
			ask := Question{Yes: "Sign out", Danger: true}
			for _, b := range now.GetBrowsers() {
				switch {
				case b.GetId() == id:
					ask.Title, ask.Text = "Sign out "+BrowserName(b.GetUserAgent())+"?", unsent+" It needs a new link or the server password to come back."
				case id == "":
					ask.Title, ask.Yes = "Sign every browser out?", "Sign all out"
					ask.Text = signedInNow(len(now.GetBrowsers())) + " " + unsent + " Each needs a new link or the server password to come back."
				}
			}
			if ask.Title != "" {
				return Outcome{Ask: &ask}, nil
			}
		}
		done, err := web.SignOut(ctx, &webappv1.SignOutRequest{Id: id, All: id == ""})
		switch n := done.GetSignedOut(); n {
		case 0:
			return Outcome{Tone: Note, Said: "No browser was signed in any more."}, err
		case 1:
			return Did("1 browser is signed out."), err
		default:
			return Did(strconv.Itoa(int(n)) + " browsers are signed out."), err
		}
	}}
}

// BrowserName returns a short name for a browser from its User-Agent, such as "Firefox on Linux". It leaves the system out when it does not
// know it, and returns "Browser" for a program it does not know, whatever the system. A list with more than one of those shows the
// User-Agent too.
func BrowserName(userAgent string) string {
	find := func(names [][2]string) string {
		for _, name := range names {
			if strings.Contains(userAgent, name[0]) {
				return name[1]
			}
		}
		return ""
	}
	// Later browsers name the ones they descend from too, so the order matters.
	program := find([][2]string{{"Edg", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}})
	system := find([][2]string{{"Android", "Android"}, {"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Windows", "Windows"}, {"Mac OS X", "macOS"}, {"Linux", "Linux"}})
	switch {
	case program == "":
		return "Browser"
	case system == "":
		return program
	}
	return program + " on " + system
}
