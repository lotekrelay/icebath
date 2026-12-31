package link_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	languagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1/languagesv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// speaks has the server answer in another language.
func speaks(r *harness.Rig, language string) {
	r.T.Helper()
	if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(background(r.T), &configv1.SetRequest{Key: "language.use", Value: language, Consented: true}); err != nil {
		r.T.Fatal(err)
	}
	r.Until("the language "+language, func() bool { return r.Link.Here().Language == language })
}

// TestWhatIsReadStays reads the same page in each way there is, from the first drawing on. Nothing that arrived may go when the first
// language arrives or a later one is chosen, so no list on it is unmounted. Another profile starts from nothing, and never shows what
// belongs to the one before.
func TestWhatIsReadStays(t *testing.T) {
	ways := [4]string{"Load", "Live", "LiveOf", "Session"}
	var had, lost, foreign [4]bool
	var mounted, unmounted atomic.Int32
	var bare atomic.Value // The profile that was last drawn without a value.
	watch, follow, drawn := true, func(string) {}, ""
	list := component.View(func(c *state.Ctx) element.Node {
		state.UseEffect(c, func() state.Cleanup {
			mounted.Add(1)
			return func() { unmounted.Add(1) }
		}, state.OnMount)
		return component.List(component.ListProps[string]{Label: "Fruit", Items: []string{"Apple"}})
	})
	view := component.View(func(c *state.Ctx) element.Node {
		here := state.Use(c, state.Use(c, link.Current).Server())
		drawn = here.Profile
		session, set := state.UseState(c, "")
		follow = set
		// Each value is the profile it was read in.
		read := link.Load(c, func(ctx context.Context, _ link.Conn) (string, error) {
			// A call takes longer than a drawing. This one waits until the profile was drawn once without its value.
			for bare.Load() != here.Profile && ctx.Err() == nil {
				time.Sleep(time.Millisecond)
			}
			return here.Profile, ctx.Err()
		})
		live := link.Live(c, func(ctx context.Context, _ *icebath.Client, emit func(string), _ icebath.FollowOptions) error {
			emit(here.Profile)
			<-ctx.Done()
			return ctx.Err()
		})
		of := link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.ProcessesFollower {
			return w.FollowProcesses(ctx, nil, func(*terminalv1.WatchResponse) { changed() }, opts)
		}, func(*icebath.ProcessesFollower) string { return here.Profile })
		talk := link.Session(c, "", session)
		one, a := read.Value()
		two, b := live.Value()
		three, d := of.Value()
		_, e := talk.Value()
		for i, now := range [4]struct {
			has bool
			of  string
		}{{a, one}, {b, two}, {d, three}, {e, here.Profile}} {
			lost[i] = lost[i] || watch && had[i] && !now.has
			foreign[i] = foreign[i] || now.has && now.of != here.Profile
			had[i] = now.has
		}
		if !a {
			bare.Store(here.Profile)
			return component.Text("Nothing yet")
		}
		return list()
	})
	// A client that joins a server can move to another profile.
	r := harness.Start(t, harness.Options{Size: harness.Small, Joins: true, Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t",
		Pages: []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return view() }}}}}})
	made, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Create(background(t), &sessionsv1.CreateRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profilev1connect.NewProfileServiceClient(r.Conn).Create(background(t), &profilev1.CreateRequest{Name: "other"}); err != nil {
		t.Fatal(err)
	}
	r.Act(func() { follow(made.GetSession().GetId()) })
	r.Until("every value in the first language", func() bool { return had == [4]bool{true, true, true, true} && r.Link.Here().Language != "" })
	for _, language := range []string{"de", "en"} {
		speaks(r, language)
		r.Advance(500 * time.Millisecond)
	}
	for i, way := range ways {
		if lost[i] {
			t.Errorf("%s lost its value while the language changed.", way)
		}
	}
	if mounted.Load() != 1 || unmounted.Load() != 0 {
		t.Errorf("The list was mounted %d times and unmounted %d times.", mounted.Load(), unmounted.Load())
	}
	watch = false
	if err := r.Link.Switch(background(t), "other"); err != nil {
		t.Fatal(err)
	}
	// The link is in the other profile a moment before the window draws it, so the page itself has to say it.
	r.Until("the other profile", func() bool { return drawn == "other" && had[0] && had[1] && had[2] })
	for i, way := range ways {
		if foreign[i] {
			t.Errorf("%s showed a value of another profile.", way)
		}
	}
	if unmounted.Load() == 0 {
		t.Error("The list of the other profile is the list of the first one.")
	}
}

// TestADrawingIsOfOneProfile moves the window to another profile in the middle of a drawing, between the page's own look at where it works and
// what it reads there. Everything on screen belongs to the profile the page says it is in, then and after.
func TestADrawingIsOfOneProfile(t *testing.T) {
	ways := [3]string{"Load", "Live", "LiveOf"}
	var had [3]bool
	var foreign [3]string
	var move, redraw func()
	view := component.View(func(c *state.Ctx) element.Node {
		here := state.Use(c, state.Use(c, link.Current).Server())
		times, draw := state.UseState(c, 0)
		redraw = func() { draw(times + 1) }
		if move != nil {
			now := move
			move = nil
			now()
		}
		read := link.Load(c, func(context.Context, link.Conn) (string, error) { return here.Profile, nil })
		live := link.Live(c, func(ctx context.Context, _ *icebath.Client, emit func(string), _ icebath.FollowOptions) error {
			emit(here.Profile)
			<-ctx.Done()
			return ctx.Err()
		})
		of := link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.ProcessesFollower {
			return w.FollowProcesses(ctx, nil, func(*terminalv1.WatchResponse) { changed() }, opts)
		}, func(*icebath.ProcessesFollower) string { return here.Profile })
		for i, data := range [3]link.Data[string]{read, live, of} {
			value, has := data.Value()
			if had[i] = has; has && value != here.Profile {
				foreign[i] = value + " in " + here.Profile
			}
		}
		return component.Text("In " + here.Profile)
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Joins: true, Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t",
		Pages: []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return view() }}}}}})
	if _, err := profilev1connect.NewProfileServiceClient(r.Conn).Create(background(t), &profilev1.CreateRequest{Name: "other"}); err != nil {
		t.Fatal(err)
	}
	r.Until("every value of the first profile", func() bool { return had == [3]bool{true, true, true} && r.Link.Here().Language != "" })
	// The drawing in which this runs waits for the move, which happens on another goroutine as it does in the program.
	moved := make(chan error, 1)
	r.Act(func() {
		move = func() {
			go func() { moved <- r.Link.Switch(background(t), "other") }()
			for end := time.Now().Add(time.Minute); r.Link.Here().Profile != "other" && time.Now().Before(end); {
				time.Sleep(time.Millisecond)
			}
		}
		redraw()
	})
	r.Until("the move", func() bool { return move == nil && r.Link.Here().Profile == "other" })
	if err := <-moved; err != nil {
		t.Fatal(err)
	}
	r.See("In other")
	r.Until("every value of the other profile", func() bool { return had == [3]bool{true, true, true} })
	r.Advance(500 * time.Millisecond)
	for i, way := range ways {
		if foreign[i] != "" {
			t.Errorf("%s showed a value of another profile: %s.", way, foreign[i])
		}
	}
}

// TestAnActionStaysInTheProfileOnScreen presses a button in the drawing before the window moved. What it asks for happens in the profile the
// person saw, also when the action was asked again afterwards, and work that cannot be held to a profile is refused.
func TestAnActionStaysInTheProfileOnScreen(t *testing.T) {
	var set link.Doing[string, struct{}]
	var whole link.Doing[struct{}, struct{}]
	var needs link.Doing[struct{}, struct{}]
	var asked []string
	var ran atomic.Bool
	var tries atomic.Int32
	view := component.View(func(c *state.Ctx) element.Node {
		here := state.Use(c, state.Use(c, link.Current).Server())
		set = link.Do(c, link.Act[string]{Name: "Set the zone", Inline: true, Call: func(ctx context.Context, conn link.Conn, zone string) (link.Outcome, error) {
			value, err := icebath.EncodeValue(zone)
			if err == nil {
				_, err = configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: "general.timezone", Value: value})
			}
			return link.Outcome{}, err
		}})
		whole = link.Task(c, link.Job[struct{}, struct{}]{Name: "Work", Inline: true,
			Run: func(context.Context, *icebath.Client, struct{}, func(struct{})) (link.Outcome, error) {
				ran.Store(true)
				return link.Outcome{}, nil
			}})
		l := state.Use(c, link.Current)
		needs = link.Do(c, link.Act[struct{}]{Name: "Needs a sign-in", Inline: true, Call: func(ctx context.Context, _ link.Conn, _ struct{}) (link.Outcome, error) {
			asked = append(asked, l.At(ctx).Profile)
			if tries.Add(1) == 1 {
				return link.Outcome{Tone: link.Broke, Said: "Sign in again.", Need: link.NeedSignIn}, nil
			}
			return link.Outcome{}, nil
		}})
		return component.Text("In " + here.Profile)
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Joins: true, Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t",
		Sheets: map[link.Need]shell.Sheet{link.NeedSignIn: func(wanted link.Wanted, done func(bool)) element.Node {
			return component.Col(component.Props{Gap: 1}, component.Text("Sheet for "+wanted.Profile), ui.Button(ui.Can("I signed in", "", func() { done(true) }), true))
		}},
		Pages: []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return view() }}}}}})
	if _, err := profilev1connect.NewProfileServiceClient(r.Conn).Create(background(t), &profilev1.CreateRequest{Name: "other"}); err != nil {
		t.Fatal(err)
	}
	r.See("In " + r.Link.Here().Profile)
	first := r.Link.Here().Profile
	// The window draws on this goroutine, so nothing is drawn between the move and the buttons.
	moved := make(chan error, 1)
	r.Act(func() {
		go func() { moved <- r.Link.Switch(background(t), "other") }()
		for end := time.Now().Add(time.Minute); r.Link.Here().Profile != "other" && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		set.Run("Europe/Zurich")
		whole.Run(struct{}{})
		needs.Run(struct{}{})
	})
	if err := <-moved; err != nil {
		t.Fatal(err)
	}
	zone := func(profile string) string {
		got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Profile: profile, Key: "general.timezone"})
		if err != nil {
			t.Fatal(err)
		}
		return got.GetSetting().GetValue()
	}
	r.Until("the zone in the first profile", func() bool { return strings.Contains(zone(first), "Europe/Zurich") })
	if a, b := zone(first), zone("other"); !strings.Contains(a, "Europe/Zurich") || strings.Contains(b, "Europe/Zurich") {
		t.Errorf("The zone went to the wrong profile. %s has %s, and other has %s.", first, a, b)
	}
	// The sign-in is for the profile it is missing in, and so is the second try.
	r.See("Sheet for " + first)
	r.TabTo("button", "I signed in")
	r.Keys("enter")
	r.Until("the second try", func() bool { return tries.Load() == 2 })
	if !slices.Equal(asked, []string{first, first}) {
		t.Errorf("The action ran in %q, and was started in %s.", asked, first)
	}
	r.See("In other")
	// The page the actions were started on is gone, so what they came to is a notice.
	r.Until("the notice", func() bool {
		return strings.Contains(strings.Join(strings.Fields(r.Text()), " "), "moved to another profile before this ran")
	})
	if ran.Load() {
		t.Error("Work of the whole client ran in another profile than the one on screen.")
	}
	// What is pressed now is for the profile that shows now.
	r.Act(func() { set.Run("Asia/Tokyo") })
	r.Until("the second", func() bool { return strings.Contains(zone("other"), "Asia/Tokyo") })
	if strings.Contains(zone(first), "Asia/Tokyo") {
		t.Error("The second one went to the first profile.")
	}
}

// TestWhereTheWindowWorks reads the server in a dialog, which is drawn outside the page, and without a root, which has no answer.
func TestWhereTheWindowWorks(t *testing.T) {
	in := component.View(func(c *state.Ctx) element.Node {
		return component.Text("The dialog is in " + state.Use(c, state.Use(c, link.Current).Server()).Profile)
	})
	r := window(t, component.View(func(c *state.Ctx) element.Node {
		return ui.Dialog(component.DialogProps{Title: "Where", Open: state.Bind(true, func(bool) {})}, in())
	}))
	r.See("The dialog is in " + r.Link.Here().Profile)

	var said any
	alone := component.View(func(c *state.Ctx) element.Node {
		defer func() {
			said = recover()
		}()
		state.Use(c, r.Link.Server())
		return nil
	})
	utility.Render(t, element.Provide(link.Current, r.Link, alone()), &utility.Options{})
	if said == nil {
		t.Error("A component without a root got a server.")
	}
}

// TestAFollowerThatIsAheadShowsNothing has the client work in another profile already while the window still draws the one before. What a follower
// hands over then is of the new profile, so the old drawing does not take it.
func TestAFollowerThatIsAheadShowsNothing(t *testing.T) {
	var emits atomic.Pointer[func(string)]
	send := func(text string) { (*emits.Load())(text) }
	r := window(t, component.View(func(c *state.Ctx) element.Node {
		here := state.Use(c, state.Use(c, link.Current).Server())
		value, _ := link.Live(c, func(ctx context.Context, _ *icebath.Client, emit func(string), _ icebath.FollowOptions) error {
			emits.Store(&emit)
			emit("the first")
			<-ctx.Done()
			return ctx.Err()
		}).Value()
		return component.Text(value + " in " + here.Profile)
	}))
	first := r.Link.Here().Profile
	r.See("the first in " + first)
	r.Until("the language", func() bool { return r.Link.Here().Language != "" })
	r.See("the first in " + first)
	if _, err := profilev1connect.NewProfileServiceClient(r.Conn).Create(background(t), &profilev1.CreateRequest{Name: "other"}); err != nil {
		t.Fatal(err)
	}
	// The client moves without a word to the window, which hears of a move a moment after the client made it.
	r.Link.Client().Use("other")
	// The client asks for the language of the profile it is in, which starts the follow over, so the value comes from each follow there is.
	for range 30 {
		send("the late one")
		r.Advance(10 * time.Millisecond)
		if !r.Shows("the first in " + first) {
			t.Fatalf("The old drawing shows a value of the new profile:\n%s", r.Text())
		}
	}
	r.Link.Client().Use(first)
	// Another language starts the follow over, and the client asks for its language again with each move.
	r.Until("the next value", func() bool { send("the next"); return r.Shows("the next in " + first) })
}

// TestALateLookAtAConversationHasAllOfIt follows a conversation in a second place once its reply is over and nothing more is said. It has the
// whole transcript, like the first.
func TestALateLookAtAConversationHasAllOfIt(t *testing.T) {
	model := harness.NewModel(t)
	model.On("glacier", harness.Say{Text: "As thick as a hill is tall."})
	id := ""
	var late func(bool)
	look := component.New(func(c *state.Ctx, name string) element.Node {
		talk, has := link.Session(c, "", id).Value()
		if !has {
			return nil
		}
		return component.Text(fmt.Sprintf("%s has %d entries, settled %v", name, len(talk.Entries()), talk.Settled()))
	})
	view := component.View(func(c *state.Ctx) element.Node {
		both, set := state.UseState(c, false)
		late = set
		var second element.Node
		if both {
			second = look("Second").Key("second")
		}
		return component.Col(component.Props{}, look("First").Key("first"), second)
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t",
		Pages: []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return view() }}}}}, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		done, err := agentv1connect.NewAgentServiceClient(conn).Send(background(t), &agentv1.SendRequest{Text: "How thick is a glacier?"})
		if err != nil {
			t.Fatal(err)
		}
		id = done.GetSessionId()
		for {
			live, err := agentv1connect.NewAgentServiceClient(conn).Live(background(t), &agentv1.LiveRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if len(live.GetSessions()) == 0 || !slices.ContainsFunc(live.GetSessions(), func(s *agentv1.LiveSession) bool { return s.GetBusy() }) {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}})
	r.See("First has ")
	r.Act(func() { late(true) })
	r.See("Second has ")
	line := func(name string) string {
		_, rest, _ := strings.Cut(r.Text(), name+" has ")
		rest, _, _ = strings.Cut(rest, "\n")
		return strings.TrimSpace(rest)
	}
	r.Until("both to have the same", func() bool { return line("First") == line("Second") && !strings.HasPrefix(line("Second"), "0") })
}

// TestDialogOutlivesTheFirstSecond opens a dialog as soon as the window draws and types while the first language arrives and while another
// one does. The dialog, the focus and every letter stay.
func TestDialogOutlivesTheFirstSecond(t *testing.T) {
	text := ""
	var arrived atomic.Int32
	r := window(t, component.View(func(c *state.Ctx) element.Node {
		value, set := state.UseState(c, "")
		text = value
		read := link.Load(c, func(ctx context.Context, conn link.Conn) (bool, error) {
			_, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: "general.timezone"})
			arrived.Add(1)
			return true, err
		})
		if _, has := read.Value(); !has {
			return component.Text("Nothing yet")
		}
		return ui.Dialog(component.DialogProps{Title: "Name it", Open: state.Bind(true, func(bool) {})},
			component.Input(component.InputProps{Label: "Name", AutoFocus: true, Value: state.Bind(value, set)}))
	}))
	r.Until("the dialog", func() bool { return r.Focus() == "textbox Name" })
	want := ""
	write := func() {
		r.Type("x")
		want += "x"
		r.Advance(20 * time.Millisecond)
		if r.Focus() != "textbox Name" || text != want {
			t.Fatalf("After %d letters the field holds %q and the focus is on %s.", len(want), text, r.Focus())
		}
	}
	for r.Link.Here().Language == "" || len(want) < 10 {
		write()
	}
	before := arrived.Load()
	if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(background(t), &configv1.SetRequest{Key: "language.use", Value: "de", Consented: true}); err != nil {
		t.Fatal(err)
	}
	for r.Link.Here().Language != "de" || arrived.Load() == before {
		write()
		time.Sleep(5 * time.Millisecond)
	}
	for range 5 {
		write()
	}
}

// TestAnotherLanguageShowsItsWords reads words of the server, chooses another language, and sees the new words take the place of the old
// ones with nothing in between. A read that fails in the new language says so.
func TestAnotherLanguageShowsItsWords(t *testing.T) {
	var broken atomic.Bool
	var shown []string
	var last link.Data[string]
	r := window(t, component.View(func(c *state.Ctx) element.Node {
		last = link.Load(c, func(ctx context.Context, conn link.Conn) (string, error) {
			if broken.Load() {
				return "", errors.New("The words are out of reach.")
			}
			got, err := languagesv1connect.NewLanguageServiceClient(conn).List(ctx, &languagesv1.ListRequest{})
			for _, language := range got.GetLanguages() {
				if language.GetId() == "de" {
					return strings.Join(language.GetSources(), ", "), err
				}
			}
			return "", err
		})
		words, _ := last.Value()
		if len(shown) == 0 && words != "" || len(shown) > 0 && shown[len(shown)-1] != words {
			shown = append(shown, words)
		}
		return ui.Show(last, func(words string) element.Node { return component.Text("From: " + words) })
	}))
	r.See("From: bundled icebath catalogs")
	speaks(r, "de")
	r.Until("the German words", func() bool { return len(shown) == 2 })
	if shown[1] != "mitgelieferte icebath-Kataloge" || r.Shows("Loading") {
		t.Fatalf("The words shown were %q.\n%s", shown, r.Text())
	}
	r.See("From: " + shown[1])
	broken.Store(true)
	speaks(r, "en")
	r.See("This may be out of date. The words are out of reach.")
	if last.Phase() != link.Broken || last.Err() == nil {
		t.Fatalf("A read that failed is in phase %d with %v.", last.Phase(), last.Err())
	}
}

// TestAPageThatComesBackShowsWhatItReads leaves a page and comes back to it, with the first language arrived and another one chosen in between.
// What it reads then is on screen, and a read that fails says so beside the value that was there. A server that answers again is read again.
func TestAPageThatComesBackShowsWhatItReads(t *testing.T) {
	var reads atomic.Int32
	var broken atomic.Bool
	reader := component.View(func(c *state.Ctx) element.Node {
		n := link.Load(c, func(context.Context, link.Conn) (int32, error) {
			if broken.Load() {
				return 0, errors.New("The tide is out.")
			}
			return reads.Add(1), nil
		})
		return ui.Show(n, func(n int32) element.Node { return component.Text(fmt.Sprintf("Read %d times", n)) })
	})
	pages := []shell.Page{{ID: "one", Title: "Reader", View: func(shell.Visit) element.Node { return reader() }},
		{ID: "two", Title: "Other", View: func(shell.Visit) element.Node { return component.Text("The other page") }}}
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t", Pages: pages}}})
	newest := func() string { return fmt.Sprintf("Read %d times", reads.Load()) }
	r.Until("the first language", func() bool { return r.Link.Here().Language != "" })
	speaks(r, "de")
	speaks(r, "en")
	r.Until("the newest read on screen", func() bool { return reads.Load() > 2 && r.Shows(newest()) })
	away := func() {
		r.Go("Other")
		r.See("The other page")
	}
	for range 2 {
		before := reads.Load()
		away()
		r.Keys("esc")
		r.Until("what was read on the way back", func() bool { return reads.Load() > before && r.Shows(newest()) })
	}

	was := newest()
	away()
	broken.Store(true)
	r.Keys("esc")
	r.See("This may be out of date. The tide is out.")
	if !r.Shows(was) {
		t.Fatalf("The value that was there is gone:\n%s", r.Text())
	}
	broken.Store(false)
	away()
	r.Keys("esc")
	r.Until("the newest read, without the words", func() bool { return !r.Shows("This may be out of date.") && r.Shows(newest()) })

	away()
	if err := r.Link.Client().Close(); err != nil {
		t.Fatal(err)
	}
	broken.Store(true)
	r.Keys("esc")
	r.See("This may be out of date.")
}
