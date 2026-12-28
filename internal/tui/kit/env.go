package kit

import (
	"context"
	"slices"
	"strconv"
	"sync/atomic"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// Env is the state that every part of the client shares: the connection, the user's place in the program, and the ways to notify
// the user and ask questions. It is safe to use from any goroutine.
type Env struct {
	Client *icebath.Client // The window's connection
	Folder string          // The program's starting folder, which new sessions use as their working folder

	life    context.Context
	views   []View
	profile *state.Store[string]
	session *state.Store[Session]
	pages   *state.Store[[]Page]
	dialogs *state.Store[[]Dialog]
	runs    *state.Store[[]*Running]
	epoch   *state.Store[int]
	news    *state.Store[int]
	yolo    *state.Store[bool]
	toasts  atomic.Pointer[component.ToastHandle]
	program atomic.Pointer[app.App]
	seq     atomic.Int64
	hooks   hooks
}

// Session is the session open in the chat, which is also the subject for views about a session.
type Session struct {
	ID      string // Session ID, empty while the chat does not have a session yet
	Profile string // The session's profile
	Folder  string // The session's working folder
	Title   string // The session's title
	Busy    bool   // A reply is running
}

// View is a part of the server that the client shows. Slash commands can ask a client to open some of the views, and the others
// exist only in this client.
type View struct {
	ID       string                        // Name that opens it. If a server action opens the view, this is the action's target.
	Title    string                        // The view's title
	Group    string                        // Heading in the list
	About    string                        // The view's purpose in a few words
	Aliases  []string                      // Other targets that open it
	Keywords []string                      // Other words that find it in a search
	Render   func(arg string) element.Node // Returns the content. The argument comes from the server's action and narrows the content.
}

// Page is content that fills the space above the chat.
type Page struct {
	Key   string       // Identity among the open pages
	Title string       // Title in the trail at the top
	View  string       // The page's view ID. A page opened with Push has the ID from the page below it.
	Node  element.Node // The content
}

// Context provides the Env to all components.
var Context = state.NewContext[*Env](nil)

// NewEnv returns an Env for a program that runs until ctx ends.
func NewEnv(ctx context.Context, client *icebath.Client, folder string, views []View) *Env {
	return &Env{
		Client: client, Folder: folder, life: ctx, views: views,
		profile: state.NewStore(client.Reach().Profile),
		session: state.NewStore(Session{}),
		pages:   state.NewStore([]Page(nil)),
		dialogs: state.NewStore([]Dialog(nil)),
		runs:    state.NewStore([]*Running(nil)),
		epoch:   state.NewStore(0),
		news:    state.NewStore(0),
		yolo:    state.NewStore(false),
	}
}

// Use returns the program's Env.
func Use(c *state.Ctx) *Env {
	return state.Use(c, Context)
}

// Conn returns the connection for the generated clients.
func (e *Env) Conn() *connect.Client {
	return e.Client.Conn()
}

// Life returns a context that ends with the program, for work that outlives the component that started it.
func (e *Env) Life() context.Context {
	return e.life
}

// Profile returns the window's profile.
func (e *Env) Profile() string {
	return e.profile.Get()
}

// SetProfile records that the window has switched to another profile, and reloads every query.
func (e *Env) SetProfile(name string) {
	e.profile.Set(name)
	e.Refresh()
}

// UseProfile returns the window's profile, and renders the component again when it changes.
func UseProfile(c *state.Ctx) string {
	return state.Use(c, Use(c).profile)
}

// Session returns the session open in the chat.
func (e *Env) Session() Session {
	return e.session.Get()
}

// SetSession records the session open in the chat.
func (e *Env) SetSession(s Session) {
	e.session.Set(s)
}

// UseSession returns the session open in the chat, and renders the component again when it changes.
func UseSession(c *state.Ctx) Session {
	return state.Use(c, Use(c).session)
}

// Refresh reloads every query, for example after the client has connected to another server.
func (e *Env) Refresh() {
	e.epoch.Update(func(n int) int { return n + 1 })
}

// Views returns all views.
func (e *Env) Views() []View {
	return e.views
}

// Find returns the view that a server action's target opens, and the argument to open it with.
func (e *Env) Find(target, arg string) (View, string, bool) {
	for _, v := range e.views {
		if v.ID == target || slices.Contains(v.Aliases, target) {
			if v.ID != target && arg == "" {
				arg = target
			}
			return v, arg, true
		}
	}
	return View{}, arg, false
}

// Open shows a view by its target, narrowed by arg. It reports whether the view exists.
func (e *Env) Open(target, arg string) bool {
	v, arg, ok := e.Find(target, arg)
	if !ok {
		return false
	}
	page := Page{Key: v.ID + "\x00" + arg, Title: v.Title, View: v.ID, Node: v.Render(arg)}
	e.pages.Update(func(open []Page) []Page {
		// A view that is already open moves to the front instead of opening twice.
		open = slices.DeleteFunc(slices.Clone(open), func(p Page) bool { return p.View == v.ID })
		return append(open, page)
	})
	return true
}

// Push shows a page on top of the current page, for example the details for a table row.
func (e *Env) Push(title string, node element.Node) {
	e.pages.Update(func(open []Page) []Page {
		view := ""
		if len(open) > 0 {
			view = open[len(open)-1].View
		}
		key := "page:" + strconv.FormatInt(e.seq.Add(1), 10)
		return append(slices.Clone(open), Page{Key: key, Title: title, View: view, Node: node})
	})
}

// Back closes the current page, and reports whether a page was open.
func (e *Env) Back() bool {
	closed := false
	e.pages.Update(func(open []Page) []Page {
		if len(open) == 0 {
			return open
		}
		closed = true
		return slices.Clone(open[:len(open)-1])
	})
	return closed
}

// Home closes every page and returns to the chat.
func (e *Env) Home() {
	e.pages.Set(nil)
}

// UsePages returns the open pages. The last page is the visible page.
func UsePages(c *state.Ctx) []Page {
	return state.Use(c, Use(c).pages)
}

// Mount gives the Env the parts of a running program that are only available to a component.
func (e *Env) Mount(program *app.App, toasts component.ToastHandle) {
	e.program.Store(program)
	e.toasts.Store(&toasts)
}

// Program returns the running program, or nil before it starts.
func (e *Env) Program() *app.App {
	return e.program.Load()
}

// Notify shows a toast.
func (e *Env) Notify(tone style.Tone, title, body string) {
	if t := e.toasts.Load(); t != nil {
		t.Push(component.Toast{Notification: app.Notification{Title: title, Body: body, Tone: tone}})
	}
}

// Done shows a toast for something that succeeded.
func (e *Env) Done(title string) {
	e.Notify(style.Success, title, "")
}

// Fail shows a toast with the error's own text. It does nothing when err is nil or when the program is shutting down.
func (e *Env) Fail(title string, err error) {
	if err == nil || e.life.Err() != nil {
		return
	}
	e.Notify(style.Danger, title, Said(err))
}

// Go runs work in the background, and shows a toast if it fails. The title describes the work, as in "Pause the job".
func (e *Env) Go(title string, run func(ctx context.Context) error) {
	go func() {
		e.Fail(title, run(e.life))
	}()
}

// Action wraps work for a button's Action property. The button is busy until the work ends, and a failure shows in a toast.
func (e *Env) Action(title string, run func(ctx context.Context) error) state.Action {
	return func(ctx context.Context) error {
		e.Fail(title, run(ctx))
		return nil
	}
}

// OpenLink opens a link in this computer's browser, and shows a toast if that fails.
func (e *Env) OpenLink(url string) {
	if p := e.program.Load(); p != nil {
		if err := p.Open(url); err != nil {
			e.Notify(style.Warning, T("Could not open the link"), url)
		}
	}
}

// Copy puts text on the clipboard and confirms it with a toast.
func (e *Env) Copy(text string) {
	p := e.program.Load()
	if p == nil {
		return
	}
	if err := p.Clipboard().Write(text); err != nil {
		e.Notify(style.Warning, T("Could not copy"), Said(err))
		return
	}
	e.Notify(style.Success, T("Copied"), "")
}

// Changed signals that something in a list has changed on the server, so that every UseQuery call fetches again. The current
// answers stay until the new answers arrive. Streams and followers keep running.
func (e *Env) Changed() {
	e.news.Update(func(n int) int { return n + 1 })
}

// SetYolo sets whether new sessions in this window start with approvals off.
func (e *Env) SetYolo(on bool) {
	e.Client.SetYolo(on)
	e.yolo.Set(on)
}

// UseYolo returns whether new sessions in this window start with approvals off, and renders the component again when that changes.
func UseYolo(c *state.Ctx) bool {
	return state.Use(c, Use(c).yolo)
}
