package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// storagePreviewed is how many messages from another agent's conversation the reader shows at once.
const storagePreviewed = 40

// storageImported is one conversation another coding agent keeps on the server's computer.
type storageImported struct {
	// importer is the agent, and session the conversation
	importer *sessionsv1.Importer
	session  *sessionsv1.Importable
}

// storageAgents is what the view reads about other agents' conversations.
type storageAgents struct {
	// items are the conversations, agent by agent and newest first within one
	items []storageImported
	// unreadable counts the files that could not be read, host is the name of the computer that stores the files, and problems say
	// which agent could not be listed and why
	unreadable int
	host       string
	problems   []string
}

// storageImport lists the conversations other coding agents keep on the server's computer, previews them, and imports the
// conversation the user picks into the profile.
var storageImport = m.Component(func(c *m.Ctx, p storageProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	profile := p.profile
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (storageAgents, error) {
		service := sessionsv1connect.NewSessionServiceClient(conn)
		importers, err := service.Importers(ctx, &sessionsv1.ImportersRequest{Profile: profile})
		if err != nil {
			return storageAgents{}, err
		}
		var read storageAgents
		for _, importer := range importers.GetImporters() {
			page, err := service.Importable(ctx, &sessionsv1.ImportableRequest{Importer: importer.GetName(), Profile: profile})
			if err != nil {
				read.problems = append(read.problems, w.T("%s: %s", cmp.Or(importer.GetTitle(), importer.GetName()), app.Say(err)))
				continue
			}
			read.unreadable += int(page.GetUnreadable())
			read.host = cmp.Or(read.host, page.GetHost())
			for _, session := range page.GetSessions() {
				read.items = append(read.items, storageImported{importer: importer, session: session})
			}
		}
		return read, nil
	}, nil, profile)
	chosen, setChosen := m.UseState(c, storageImported{})
	previewed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (storagePeek, error) {
		if chosen.session == nil {
			return storagePeek{}, nil
		}
		handle := chosen.session.GetHandle()
		preview, err := sessionsv1connect.NewSessionServiceClient(conn).Preview(ctx, &sessionsv1.PreviewRequest{Handle: handle,
			Importer: chosen.importer.GetName(), Profile: profile, Limit: 6})
		return storagePeek{handle: handle, preview: preview}, err
	}, nil, chosen.session.GetHandle(), profile)

	adopt := func(item storageImported) {
		handle, importer := item.session.GetHandle(), item.importer.GetName()
		agent := cmp.Or(item.importer.GetTitle(), item.importer.GetName())
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Import this session?"), Action: w.As("verb", "Import"), Close: close,
				Detail: kit.OneLine(cmp.Or(item.session.GetTitle(), item.session.GetExcerpt(), handle)),
				About:  w.T("It becomes a session in this profile that you continue like any other. The original file from %s does not change.", agent),
				Run: func(ctx context.Context) error {
					adopted, err := core.Call(app, func(_ context.Context, conn core.Conn) (*sessionsv1.AdoptResponse, error) {
						return sessionsv1connect.NewSessionServiceClient(conn).Adopt(ctx, &sessionsv1.AdoptRequest{Handle: handle, Importer: importer,
							Profile: profile})
					})
					if err != nil {
						return err
					}
					if adopted.GetSessionId() == "" {
						return errors.New(w.T("The server could not find out which agent wrote the file, so nothing was imported."))
					}
					text := w.T("Imported session: %s.", cmp.Or(adopted.GetTitle(), agent))
					if adopted.GetBefore() {
						text = w.T("This session was already imported.")
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.As("noun", "Import"), Text: text, Key: "import"})
					previewed.Reload()
					p.stats.Reload()
					if profile == "" {
						nav.Session(adopted.GetSessionId())
					}
					return nil
				}})
		})
	}
	read := func(item storageImported) {
		nav.Ask(func(close func()) m.Node {
			return storageReading(storageReadingProps{item: item, profile: profile, close: close})
		})
	}
	page := p.page
	page.Busy = listed.Loading && listed.Ready
	page.Actions = append(page.Actions, kit.Action{Key: "R", Title: w.T("refresh"), Run: listed.Reload})
	if listed.Value.host != "" {
		page.Note = w.T("Found on %s", listed.Value.host)
	}
	if !listed.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listed.Problem == "", Problem: listed.Problem}))
	}
	choose := ""
	if p.asked.verb == "import" && len(p.asked.words) > 0 {
		agent, place := p.asked.words[0], 1
		if len(p.asked.words) > 1 {
			if n, err := strconv.Atoi(p.asked.words[1]); err == nil && n > 0 {
				place = n
			}
		}
		seen := 0
		for _, item := range listed.Value.items {
			if strings.EqualFold(item.importer.GetName(), agent) || strings.EqualFold(item.importer.GetTitle(), agent) {
				seen++
				if seen == place {
					choose = item.session.GetHandle()
				}
			}
		}
	}
	about := w.T("Conversations other coding agents keep on the server's computer show here, so you can continue them in icebath.")
	if n := listed.Value.unreadable; n > 0 {
		about += " " + w.N(n, "%d file could not be read.", "%d files could not be read.", n)
	}
	var problems m.Node
	if len(listed.Value.problems) > 0 {
		problems = kit.Items(th, core.ToneError, listed.Value.problems...)
	}
	return kit.Browse(kit.BrowseProps[storageImported]{
		Page: page, ID: "storage-import", Items: listed.Value.items, Choose: choose, Chosen: setChosen,
		Empty: kit.EmptyProps{Title: w.T("No conversations from other agents"), About: about, Problem: strings.Join(listed.Value.problems, " ")},
		Row: func(item storageImported) kit.Row {
			session := item.session
			return kit.Row{Key: session.GetHandle(), Title: kit.OneLine(cmp.Or(session.GetTitle(), session.GetExcerpt(), session.GetHandle())),
				Note: kit.Tilde(session.GetDirectory()), Badge: kit.Since(w, storageAt(session.GetModified())), Plain: true,
				Group: cmp.Or(item.importer.GetTitle(), item.importer.GetName()), Find: session.GetExcerpt()}
		},
		Detail: func(item storageImported) m.Node {
			session := item.session
			preview := previewed.Value.preview
			fresh := previewed.Value.handle == session.GetHandle()
			var start m.Node
			switch {
			case previewed.Problem != "" && !previewed.Loading:
				start = m.Text(previewed.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
			case !fresh || previewed.Loading:
				start = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
			default:
				nodes := make([]m.Node, 0, len(preview.GetMessages()))
				for n, message := range preview.GetMessages() {
					nodes = append(nodes, historyMessage(historyMessageProps{message: message}).Key("preview:"+strconv.Itoa(n)))
				}
				start = sizeRows(nodes)
			}
			imported := ""
			if fresh && preview.GetImported() != "" {
				imported = w.T("Already imported in this profile")
			}
			// A conversation often goes by the start of its first message, and then the line under the heading would repeat it.
			title, about := kit.OneLine(cmp.Or(session.GetTitle(), session.GetExcerpt(), session.GetHandle())), kit.OneLine(session.GetExcerpt())
			if strings.HasPrefix(about, historyCut(title, 40)) || strings.HasPrefix(title, historyCut(about, 40)) {
				about = ""
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, title, about),
				kit.Facts([]kit.Fact{
					{Name: w.T("Agent"), Value: cmp.Or(item.importer.GetTitle(), item.importer.GetName())},
					{Name: w.T("Folder"), Value: kit.Tilde(session.GetDirectory()), Code: true},
					{Name: w.T("Messages"), Value: w.Number(session.GetMessages())},
					{Name: w.T("Last changed"), Value: storageWhen(w, session.GetModified())},
					{Name: w.T("File"), Value: kit.Tilde(session.GetPath()), Code: true},
					{Name: w.T("Imported"), Value: imported, Tone: core.ToneGood},
				}),
				kit.Part(th, w.T("How it starts"), start),
				problems,
			)
		},
		Actions: func(item storageImported) []kit.Action {
			path := item.session.GetPath()
			acts := []kit.Action{}
			if imported := previewed.Value.preview.GetImported(); imported != "" && previewed.Value.handle == item.session.GetHandle() {
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("open"), Main: true, Run: func() { nav.Session(imported) }})
			} else {
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("import"), Main: true, Run: func() { adopt(item) }})
			}
			return append(acts,
				kit.Action{Key: "o", Title: w.T("read"), Run: func() { read(item) }},
				kit.Action{Key: "c", Title: w.T("copy path"), Quiet: true, Off: off(path == "", w.T("The server did not say where the file is.")),
					Run: func() { clip.Copy(path) }},
			)
		},
	})
})

// storagePeek is the start of one conversation from another agent, and its source file.
type storagePeek struct {
	// handle identifies the file, and preview is what the server read from it
	handle  string
	preview *sessionsv1.PreviewResponse
}

// storageReadingProps are the inputs for drawing the reader that shows another agent's conversation.
type storageReadingProps struct {
	// item is the conversation, profile the profile it would be imported into
	item    storageImported
	profile string
	// close closes the reader
	close func()
}

// storageReading reads another agent's conversation without importing it, a part at a time, from its start or from its end.
var storageReading = m.Component(func(c *m.Ctx, p storageReadingProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	offset, setOffset := m.UseState(c, 0)
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.PreviewResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Preview(ctx, &sessionsv1.PreviewRequest{Handle: p.item.session.GetHandle(),
			Importer: p.item.importer.GetName(), Profile: p.profile, Offset: int32(offset), Limit: storagePreviewed})
	}, nil, offset)
	answer := read.Value
	rows := make([]m.Node, 0, len(answer.GetMessages())+2)
	switch {
	case !read.Ready && read.Problem == "":
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	case read.Problem != "":
		rows = append(rows, m.Text(read.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	for n, message := range answer.GetMessages() {
		rows = append(rows, historyMessage(historyMessageProps{message: message}).Key("read:"+strconv.Itoa(int(answer.GetOffset()))+":"+strconv.Itoa(n)))
	}
	if answer.GetTruncated() {
		rows = append(rows, kit.Quiet(th, w.T("Long messages are cut here. The whole conversation is imported.")))
	}
	at, total := int(answer.GetOffset()), int(answer.GetTotal())
	buttons := []m.Node{}
	if at > 0 {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "reading-first", Label: w.As("beginning", "Start"), Variant: m.ButtonFlat, Compact: true,
			OnClick: func() { setOffset(0) }}),
			m.Button(m.ButtonProps{ID: "reading-older", Label: w.T("Earlier messages"), Variant: m.ButtonFlat, Compact: true,
				Loading: read.Loading, OnClick: func() { setOffset(max(0, at-storagePreviewed)) }}))
	}
	if at+len(answer.GetMessages()) < total {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "reading-newer", Label: w.T("Later messages"), Variant: m.ButtonFlat, Compact: true,
			Loading: read.Loading, OnClick: func() { setOffset(at + len(answer.GetMessages())) }}),
			m.Button(m.ButtonProps{ID: "reading-last", Label: w.T("End"), Variant: m.ButtonFlat, Compact: true,
				OnClick: func() { setOffset(-storagePreviewed) }}))
	}
	place := ""
	if total > 0 && len(answer.GetMessages()) > 0 {
		place = w.T("%s to %s out of %s", w.Number(at+1), w.Number(at+len(answer.GetMessages())), w.Number(total))
	}
	buttons = append(buttons, m.Spacer(), m.Text(place, kit.Line().FGColor(th.FGSecondary)),
		m.Button(m.ButtonProps{ID: "reading-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, OnClick: p.close}))
	title := kit.OneLine(cmp.Or(answer.GetTitle(), p.item.session.GetTitle(), p.item.session.GetExcerpt()))
	return m.Dialog(m.DialogProps{Open: true, Title: title, Subtitle: kit.Tilde(cmp.Or(answer.GetDirectory(), p.item.session.GetDirectory())),
		Width: kit.DialogWidth(win.W, 120), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)}, buttons...)},
		m.ScrollView(m.ScrollViewProps{ID: "reading", Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).PadTRBL(0, 1, 0, 0)}, rows...)))
})
