# Writing a place

`internal/tui2` is the terminal client: a thin layer over the server's Go SDK and matrix. A place is a package that registers pages.
`system` is the one to copy from. The package comments of `link`, `ui` and `shell` say the rest.

| Package | What it is |
| --- | --- |
| `link` | The connection, and the only ways a screen reads or changes anything: `Load`, `Live`, `Do`, `Task` |
| `ui` | Theme, page shapes (`Page`, `Browse`, `Sheet`, `Board`), `Parts` (tabs), `Mark`, `Show`, `Empty`, commands |
| `shell` | The root window, the registry of pages, navigation, and everything that waits for the person |
| `internal/harness` | Starts an isolated server with the client on it. Only `_test.go` files import it |

## Read something once: Load

```go
dumps := link.Load(c, func(ctx context.Context, conn link.Conn) (*diagnosticsv1.DumpsResponse, error) {
	return diagnosticsv1connect.NewDiagnosticsServiceClient(conn).Dumps(ctx, &diagnosticsv1.DumpsRequest{})
}, key)
return ui.Show(dumps, func(d *diagnosticsv1.DumpsResponse) element.Node { ... })
```

It reads again when a key changes, on another server, profile or language, after a lost server answers again, and when the page comes
back. Keys are plain values, never messages. `.On(c, "skills")` reads again when the server says the topic changed (the topics of
`AgentService.Changes`, and `link.TopicSessions`), so a page needs no Refresh button. `ui.Show` draws loading, broken and ended. Use it,
or read `Err()` yourself. `Value()` alone hides a failure.

## Follow something: Live

```go
overview := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*monitoringv1.OverviewResponse), opts icebath.FollowOptions) error {
	return w.FollowMonitoring(ctx, nil, emit, opts).Wait()
})
```

Always pass `opts` on: it is how a broken stream shows. When the SDK's follower holds the state, use `LiveOf`, which reads it after each
change:

```go
log := link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.LogFollower {
	return w.FollowLog(ctx, request, func(icebath.LogChange) { changed() }, icebath.LogOptions{FollowOptions: opts})
}, func(f *icebath.LogFollower) tape { return tape{f.Read(), f.Records()} }, wanted)
```

`link.Session(c, profile, id)` follows a session's transcript and tells the server that the window shows it. `Talk.Session` is the session
it follows now, which a compaction or `/new` changes.

Everything in one drawing works in the same place: `state.Use(c, l.Server())` gives every component of it the same server and profile, also
when the window moves meanwhile. A component outside the root panics there. `Link.Here()` can be ahead of what is on screen.

## Change something: Do

```go
dump := link.Do(c, link.Act[struct{}]{Name: "Write a memory profile", Inline: true,
	Done: func(struct{}, link.Outcome) { dumps.Reload() },
	Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := diagnosticsv1connect.NewDiagnosticsServiceClient(conn).HeapDump(ctx, &diagnosticsv1.HeapDumpRequest{})
		return link.Outcome{Said: "The server wrote a memory profile.", Detail: done.GetDump().GetProfile()}, err
	}})
write := ui.Do("Write a memory profile", "m", dump, struct{}{}) // the command: a key, a button, a line in help
```

- Build the `Outcome` from the response. The server reports failures inside successful answers (`ok`, `error`, `went`, `failure`), and
  writes its own sentences (`said`, `note`, `next_step`). `link.Judge(ok, said, next)` does the common case. An `Outcome` without words
  says nothing, for a change the page shows by itself.
- `Ask` returns the question to confirm first. Put the server's description of the consequence in `Text`. When the response carries the
  question, return `Outcome{Ask: ...}`: the call runs again with `link.Consented(ctx)` true. A setting that needs consent does this by
  itself, so pass `Consented: link.Consented(ctx)` in the request.
- What the action works on (`P`) is a string or a small struct that `==` compares, never a message, so `ui.Do` can tell which button is busy.
- The outcome is a notice, unless `Inline` is set and the page shows `ui.Outcome(dump)`. A failure stays until it is dismissed.
- The call works in the profile that was on screen when the person started it, also when the window moves to another one before it leaves. When
  the window reached another server, nothing is sent and the outcome says so. Inside a call, `Link.At(ctx)` tells the place it works in.
- A form uses `Action: act.Submit`. It stays open and shows the outcome when the server refuses.

## Run long work: Task

```go
doctor := link.Task(c, link.Job[run, report]{Name: "Checks", Inline: true, Run: link.Drain(
	func(ctx context.Context, conn link.Conn, r run) (icebath.Stream[doctorv1.RunResponse], error) {
		return doctorv1connect.NewDoctorServiceClient(conn).Run(ctx, r.request())
	},
	func(r run, progress report, message *doctorv1.RunResponse) (report, *link.Outcome) {
		// Fold the message into the progress. Return an outcome with the message that ends the work, else nil.
	})})
```

`doctor.State()` is the progress, `doctor.Cancel()` stops it, and it goes on while the page is out of view. A stream that ends without an
outcome fails by itself. For an SDK helper that runs a whole task (`Client.SaveBackup`, `Client.SignIn`), write `Run` directly and call
`tell` with the progress.

A task holds to the profile on screen only as far as it says so. Take the connection from `link.ConnOf(ctx, w)`, not from `w.Conn()`, and name the
profile in what goes to the SDK's own methods: `Profile: link.In(ctx, profile)` fills an empty one. A task does not start once the window
moved to another profile.

## Register a page

```go
func Place() shell.Place {
	return shell.Place{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{{
		ID: "logs", Title: "Logs", Aliases: []string{"errors"},
		Targets: []string{"monitoring"},         // OPEN_VIEW targets and slash commands. The ID counts as one.
		Areas:   []string{"logs", "monitoring"}, // settings sections this page edits
		View:    func(v shell.Visit) element.Node { return logs(v) },
	}}}
}
```

Add the place to `Places()` in `tui.go`, and use the page IDs of the table in `coverage_test.go`. A page reads what it was opened for
with `shell.UseVisit(c, v, func(v shell.Visit) { ... })`. It moves the window with `nav := state.Use(c, shell.Current)` and `nav.Open`,
`nav.Act`, `nav.Chat`, `nav.Setting` or `nav.Say`. `Page.Count` puts a live number on the rail. `Place.Commands` adds commands that work
everywhere. `Place.Sheets` is what shows when an action needs a sign-in or a model. `nav.Behind()` names what Esc goes back to.
`shell.UseTitle(c, title)` shows the title of what the page holds in the header while the page shows.

A page in tabs uses `ui.Parts`, whose tabs open with 1, 2 and 3. A page whose main thing is not a `Browse` calls `ui.UseArrival` with the
handle of its list or field, so the keyboard is there when the person comes.

## Put something over the page

A dialog holds back everything behind it: while it is open only its own commands work, whether or not it has the focus. That holds for what
`ui` opens, so nothing else may open it:

| In place of | Write |
| --- | --- |
| `component.Dialog(p, body...)` | `ui.Dialog(p, body...)` |
| `component.Select(p)` | `ui.Select(p)` |
| `component.Popover(p, trigger)` | `ui.Popover(p, trigger)` |
| `component.CommandPalette(p)` | `ui.Palette(p)` |
| `component.UseCommands(c, commands...)` | `ui.UseCommands(c, commands...)` |
| `state.Use(c, component.Commands)` | `ui.Commands(c)`, and `r.Commands()` in a test |

The properties stay as they are. Register the commands of a dialog in a component of its body, since those of the component that draws the
dialog belong to the page. The key of a command that is off does nothing. It reaches neither the page behind nor anything else, unless
another component in the same dialog or on the same page has a command for it that is on. A key that is held down as a dialog closes does
nothing to the page until it was let go. A `ui.Popover` with `NonModal` set holds nothing back. `ui.UseLayer` tells of something that matrix
opens by itself. `TestLayersAreKnown` fails the calls on the left outside `ui`.

An `app.UseEvents` listener of a place hears keys behind a dialog too. One that acts on a key asks `here, _ := ui.UseTop(c)` first.

## Ask for a decision

What the server asks the person comes as a `link.Request`, and `shell.Request(r)` draws it. A decision of a service of its own, such as an approval
in a room, goes through the same card:

```go
shell.Judge(shell.Judged{About: key + "\x00" + command, Body: []element.Node{shell.CommandWhole(command)},
	Commands: []ui.Command{ui.Can("Allow once", "y", allow), ui.Can("Deny", "n", deny)}, Grants: map[string]bool{"y": true}})
```

What `Grants` names does nothing before all of `Body` was on screen. `About` holds the key and every text of `Body`, so a card that shows something
new starts over; without it `Judge` panics. `shell.CommandWhole` writes hidden characters as escapes. Text of any other kind that a decision rests
on goes through `safetext.Reveal` first.


## Leave something to the browser

icebath-web is the complete client, and it has the pages of this one under the same IDs. Alt+K, the `↗` in the header and "Open in browser"
in the search open it from anywhere, also while the person types.

- **What the browser opens on.** The page, with the item open or chosen on it (`ui.Browse` says which), or else what the page was opened
  for. A page that shows more says so. The function runs when the person opens the browser, so a draft costs nothing while it is typed:

  ```go
  shell.UseCarry(c, func() shell.Carry {
  	return shell.Carry{Session: talk.Session, Draft: draft, More: map[string]string{"panel": panel}}
  })
  ```

  All of it travels in the link's fragment, which a browser sends to no server: `to`, `arg`, `session`, `profile`, `draft`, `terminal` and
  the names in `More`. A draft too long for a link stays behind, and the person is told.
- **Where this client stops.** A page that leaves work to the browser shows a row that leads there. It reads like "All settings ↗":

  ```go
  ui.InBrowser("All settings", "w", "general", key)                       // a row with its key
  more := ui.UseInBrowser(c, "Edit and install skills", "w", "skills", "") // the command, for Browser.Page or ui.Buttons
  ```

- **The rule.** A method left to the browser has a line in `testdata/exclusions.txt` whose reason starts with `web:`. `TestCoverage` fails a
  registered page with such a line when its place has no call of the two with the ID of that page. Write the ID into the call, since the
  scan reads the source. `TestRowsLeadToPages` fails an ID no page has.
- **The web client itself.** `link.Webapp(c)` follows its state and the browsers signed in, `link.WebappTurn()` turns it on or off and
  `link.WebappSignOut()` signs out. The last two are actions for `link.Do`, and they ask by themselves. `link.BrowserName` names a browser. The window owns `Get`, `Watch`, `Launch` and `SignOut`, the row
  `window` in `owners`. A method that stays with a page of such a service counts only when the page's own place calls it, directly or
  through `link`.
- **What the client holds until the server says it.** Which browsers this window opened: the window matches a browser to its links by the
  time it signed in (`signedIn` in `shell/browser.go`), so two windows that open one in the same minute can take each other's. What the way
  a browser signed in lets it do: the sentence is written into the client (`standing` in `shell/doorway.go`).
- **In a test.** `harness.Options{Webapp: true}` gives the server a web client, and the server of `harness.Other` always brings one. Both
  start with it off. `r.Move(harness.Other(t))` in a window started with `Joins` goes to the second one. `r.Opens(n)` waits for the nth link, and `harness.Arrive(t, link)` signs a browser in with it and returns what the
  link brought. `harness.Enter(t, address)` signs one in with the password of the second server, once its web client is on:

  ```go
  r.Keys("alt+k")
  came := harness.Arrive(t, r.Opens(1)) // came.Brought.Get("to"), came.Browser
  ```

## Build a Browser page

```go
ui.Browse(ui.Browser[*monitoringv1.Export]{
	Label: "Exports", Items: all, Key: (*monitoringv1.Export).GetName,
	Row:   func(e *monitoringv1.Export) ui.Row { return ui.Row{State: ui.Good, Name: e.GetTitle(), Status: e.GetHeadline()} },
	Detail:   func(e *monitoringv1.Export) element.Node { return ui.Sheet(ui.Fact{Label: "Kind", Value: "metrics"}) },
	Commands: func(e *monitoringv1.Export) []ui.Command { return []ui.Command{ui.Do("Send a test", "e", test, e.GetName())} },
	Empty:    ui.Empty("No exports", "Why, in a sentence.", ui.Can("Add one", "a", add)),
})
```

Every command is a button in the detail, a key and a line in help. The first also runs for Enter on the row. Below 96 columns the detail
opens as a page, and Esc comes back. Lists use `j`, `k` and `/`, and tabs use digits, so commands take other keys.

## Write a harness test

```go
func TestMain(m *testing.M) { harness.Main(m) }

func TestExport(t *testing.T) {
	r := harness.Start(t, harness.Options{Places: []shell.Place{system.Place()}, Size: harness.Small})
	r.Go("Logs")                 // Ctrl+K, the title, Enter
	r.Keys("2", "enter")
	r.See("What leaves this computer")
	r.TabTo("button", "Turn on") // fails when Tab never reaches it
	r.Keys("enter")
	// Read the server back through r.Conn to prove that it happened.
	r.Shot("exports-small")
}
```

`Options.Prepare` fills the server before the window opens. `harness.NewModel(t)` is a scripted model on loopback: `model.On("words",
harness.Say{...})`, then `model.Connect(t, conn)` in `Prepare`. `Options.Joins` with `harness.Other(t)` and `r.Save` moves the window to a
second server. `ICEBATH_SHOTS=<folder>` saves the pictures. Look at them at 144x44 dark, 144x44 light (`Light: true`) and 80x24.

**Isolation is mandatory.** No test may touch the settings folder of the person at this computer. `harness.Main` points `ICEBATH_HOME`,
`HOME` and the XDG and Windows folders at a scratch folder before any test runs, and ends the run when one still resolves outside it.
`harness.Start` does the same again for each test with a folder of its own, and fails a test in a package without that `TestMain`.
`TestIsolation` fails for a test that calls `icebath.Start`, `Connect`, `Local` or `Remote`, `link.Open` or `Run` itself. No browser opens in a test: what the window, the server or a program the test
started would open is in `harness.Opened(t)`, and a client file that reaches the real browser another way than `link.Link.Browse` fails
`TestIsolation` or `TestOneWayToTheBrowser`. A sign-in sets `Open: l.Browse` in `icebath.SignInOptions`. Outside tests,
never run the program without `ICEBATH_HOME` set to scratch in the same command. Tests set the environment, so none runs in parallel.

## Rules the tests hold you to

- `go test -tags goolm -run TestCoverage/<place> ./internal/tui2/` fails for each method of a registered page's services that has neither
  a control nor a line in `testdata/exclusions.txt`. Call generated clients at the place of use, as above, so the scan sees them.
- `TestStreamsAreRead`: a server stream is opened inside `link.Drain` or through a follower of the SDK.
- `TestPlacesAreThin`: no goroutine, timeout, lock, viewport read or color in a place.

And by review: no package state, nothing hard-coded that the server can say, the server's words before your own, and hooks before any
early `return` of a component.
