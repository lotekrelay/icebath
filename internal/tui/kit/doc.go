// Package kit is the toolkit for building every part of the terminal client. It has the client's connection and the user's place
// in the program, server calls and followed streams as state, the pages, tables, forms and dialogs for building views, and the
// client's own text.
//
// # A view
//
// A view is a package under internal/tui/views. Its Views function returns the package's kit.View values. Each view has an ID,
// a title, a group and a Render function that returns the content for an argument. The ID is the target that the server's slash
// commands send in their OPEN_VIEW action, and the argument is the rest of the command line. The content is a component that reads
// the Env and calls the server through the generated clients:
//
//	var view = component.View(func(c *state.Ctx) element.Node {
//		env := kit.Use(c)
//		client := cronv1connect.NewCronServiceClient(env.Conn())
//		listed := kit.UseQuery(c, func(ctx context.Context) (*cronv1.ListResponse, error) {
//			return client.List(ctx, &cronv1.ListRequest{})
//		})
//		return kit.Body(kit.BodyProps{About: kit.T("..."), Actions: []kit.Action{...}},
//			kit.Load(listed, func(r *cronv1.ListResponse) element.Node { return kit.Table(...) }))
//	})
//
// The package internal/tui/views/pause is a complete small view with its test.
//
// # Calling the server
//
// UseQuery makes a call and keeps the answer as state. UseFollow runs a client library follower, which every Watch stream has, such
// as Client.FollowCron. UseStream runs any other stream. All three restart when the window switches profiles or joins another server.
// UseQuery also fetches again when the server signals a change (Env.Changed) and when Reload is called, and it keeps showing the
// previous answer until the next one arrives. Load renders a query: the answer, a loading line, or the error with a retry button.
// A request with an empty profile field targets the window's profile. UseSession returns the session open in the chat.
//
// An Action is something the user can do. It has a label, a key, a button, an entry in the command list and an optional confirmation
// question. Its work runs in the background, and a failure shows in a toast. Body takes the view's actions, and Table takes the
// selected row's actions. After a change, call Reload on the query that shows the changed data, unless a follower already updates it.
// While a dialog is open, only the dialog's own actions respond to keys.
//
// # Asking the user
//
// Env.Confirm asks a yes or no question. Env.Prompt asks for text. Env.Choose offers a list of options, and Env.PickOption offers
// a server picker's choices, such as models, providers or chats. Typing filters both lists right away. Env.PickFile picks a file on
// this computer. Env.Ask shows a Form, which builds an input for each request message field and uses the protocol's comments as
// help text, so a call with self-explanatory fields does not need a hand-written form. Env.SignIn runs a sign-in. Env.Task runs a
// stream that does work and shows its log, and Each reads such a stream. Env.Show displays read-only content, and Env.RunCommand
// runs a slash command and shows its answer.
//
// # Showing answers
//
// Detail shows any message as labels and values, and Facts shows a hand-picked list of them. Table shows rows in columns, Tabs and
// TabsOf split a view into parts, and Split puts two parts side by side. Section, Panel, Banner, Badge, Quiet, Strong and Toned
// cover the rest. Enum, FieldText, Ago, When, Short, Span, Size and Number format values in the window's language. Matrix has
// components for everything else, such as component.Markdown, component.CodeBlock, component.DiffView, component.Stream,
// component.List and component.Tree.
//
// # The program around the views
//
// Env.Open opens another view by ID, Env.Push opens a page, and Env.Back and Env.Home close pages. Env.OpenSession and Env.NewSession
// change the chat's session, Env.Send submits a message, and Env.Draft writes text into the message field. Env.SwitchProfile moves
// the window to another profile, Env.SpeakIn changes the window's language, and Env.SetYolo sets whether new sessions start with
// approvals off.
//
// # Text
//
// All client text goes through T or N. They translate it into the window's language and register it with the server for translators.
// Write whole sentences in plain English and end a sentence with a period. Text that the server sends, such as titles, notes and
// errors, is already in the window's language and is shown unchanged.
//
// # Tests
//
// kittest.Start starts a private server in a temporary folder and returns an Env for it. The test gets its own empty home folder,
// and keys and tokens are removed from its environment. kittest.Mount renders a node, and kittest.MountView opens a view the way the
// program does, with its pages. kittest.Model gives the server a model provider that answers with the replies the test chooses.
//
// # Matrix rules that are easy to break
//
// A component's props embed its style and its listeners. A literal sets either the embedded struct (Style: ..., Props: ...) or its
// promoted fields (Gap: 1, Width: 20), never both: component.Props{Gap: 1, Style: kit.Fill} does not compile, and
// component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})} does. A length of zero cells is style.Zero, because 0 means
// "not set", and a length that is not a constant is style.Cells(n). An element that should fill the remaining room in a row or a
// column takes kit.Fill, and so does every box between it and the root: a table or a list inside a box without a height does not
// show any rows. Call hooks such as state.UseState and kit.UseQuery at the top of a component, in the same order on every render,
// never in a condition or a loop. A child keeps its state only while it keeps its position among its siblings, so pass nil when a
// child is hidden instead of omitting it, or give the children keys. A handler runs between two frames and must not block: put work into an
// Action or Env.Go. State can be set from any goroutine. A generic function with a type parameter named T cannot call kit.T.
package kit
