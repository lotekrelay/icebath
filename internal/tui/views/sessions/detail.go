package sessions

import (
	"context"
	"slices"
	"strconv"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs on a session's page.
const (
	partAbout  = "about"
	partSent   = "sent"
	partRead   = "read"
	partStored = "stored"
)

// This page's components are functions instead of variables because a session's page can open other sessions' pages.

// details opens a session's page on its About tab.
func details(env *kit.Env, id, profile, title string) {
	env.Push(title, parts(partsProps{id: id, profile: profile, at: newPlace(partAbout, 0)}))
}

// place is the user's position on a session's page. It outlives the components, so the page looks the same when the user comes back
// from a page above it.
type place struct {
	tab        *state.Store[string]   // The visible tab's ID
	number     int                    // Number of the sent message to select first, or 0 to select the newest
	sent       *state.Store[string]   // Selected sent message
	transcript *readPlace[readShape]  // Position in the transcript
	stored     *readPlace[storeShape] // Position in the stored messages
}

// newPlace returns the place for a page that starts on the given tab.
func newPlace(tab string, number int) *place {
	return &place{
		tab: state.NewStore(tab), number: number, sent: state.NewStore(""),
		transcript: newReadPlace(readShape{view: viewShown, chain: true}), stored: newReadPlace(storeShape{}),
	}
}

// chatPlaces has the user's place on each session's page, by session ID. It covers the sessions that the chat has shown while the view
// is open.
type chatPlaces struct {
	number int // Message number from the view's argument
	of     map[string]*place
}

// historyProps are the props for history.
type historyProps struct {
	places *chatPlaces
}

// history is the view for the chat's session, starting with the user's messages.
var history = component.New(func(c *state.Ctx, props historyProps) element.Node {
	env := kit.Use(c)
	chat := kit.UseSession(c)
	if chat.ID == "" {
		return kit.Body(kit.BodyProps{}, kit.Empty(
			kit.T("The chat has no session yet. Send a message to start a session, or open an earlier session to see its history."),
			kit.Action{Label: kit.T("Sessions"), Key: "o", Primary: true, Do: func() { env.Open("resume", "") }},
		))
	}
	at := props.places.of[chat.ID]
	if at == nil {
		at = newPlace(partSent, props.places.number)
		props.places.of[chat.ID] = at
	}
	return parts(partsProps{id: chat.ID, profile: chat.Profile, at: at}).Key(chat.ID)
})

// partsProps are the props for parts.
type partsProps struct {
	id, profile string
	at          *place
}

// parts shows a session in tabs: the user's messages, the transcript, the stored messages, and the session's details.
func parts(props partsProps) *element.Element {
	return element.New(renderParts, props)
}

func renderParts(_ *state.Ctx, props partsProps) element.Node {
	of := sessionProps{id: props.id, profile: props.profile}
	return tabs(tabsProps{at: props.at.tab, all: []kit.Tab{
		{ID: partSent, Label: kit.T("Your messages"), Content: sent(sentProps{sessionProps: of, at: props.at})},
		{ID: partRead, Label: kit.T("Transcript"), Content: transcript(transcriptProps{sessionProps: of, at: props.at.transcript})},
		{ID: partStored, Label: kit.T("Stored messages"), Content: storedMessages(storedProps{sessionProps: of, at: props.at.stored})},
		{ID: partAbout, Label: kit.T("About"), Content: about(of)},
	}})

}

// sessionProps identify a session.
type sessionProps struct {
	id, profile string
}

// useChanged calls reload whenever the server signals that the session has changed.
func useChanged(c *state.Ctx, id string, reload func()) {
	changed := useChanges(c)
	useReload(c, func() {
		if ids := changed.Value.GetIds(); len(ids) == 0 || slices.Contains(ids, id) {
			reload()
		}
	}, changed.Value)
}

// known is a session with its message count and its conversation's session IDs.
type known struct {
	session  *sessionsv1.Session
	messages int
	lineage  []string
}

// about shows a session's details and the actions for it.
func about(props sessionProps) *element.Element {
	return element.New(renderAbout, props)
}

func renderAbout(c *state.Ctx, props sessionProps) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*known, error) {
		got, err := stored(env).Get(ctx, &sessionsv1.GetRequest{Id: props.id, Profile: props.profile})
		if err != nil {
			return nil, err
		}
		found, err := stored(env).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: props.id, Profile: props.profile, Lineage: true})
		if err != nil {
			return nil, err
		}
		return &known{session: got.GetSession(), messages: len(got.GetMessages()), lineage: found.GetLineage()}, nil
	}, props.id, props.profile)
	useChanged(c, props.id, read.Reload)

	var actions []kit.Action
	if read.Loaded {
		s := read.Value.session
		actions = append([]kit.Action{{Label: kit.T("Open in the chat"), Key: "o", Primary: true, Do: openSession(env, s.GetId(), s.GetProfile())}},
			changes(env, s, func() {
				// The page closes if the session was deleted.
				if _, err := stored(env).Resolve(env.Life(), &sessionsv1.ResolveRequest{Ref: s.GetId(), Profile: s.GetProfile()}); err != nil {
					env.Back()
					return
				}
				read.Reload()
			})...)
	}
	return kit.Body(kit.BodyProps{Actions: actions, Plain: true, Scroll: true, Group: kit.T("This session")},
		kit.Load(read, func(k *known) element.Node {
			return component.Col(component.Props{Gap: 1},
				facts(k.session),
				lineage(lineageProps{ids: k.lineage, at: props.id, profile: k.session.GetProfile()}),
				usage(k.session.GetUsage()),
				kit.Section(kit.T("Everything the server knows"), kit.Detail(kit.DetailProps{
					Message: k.session,
					Skip: []string{
						"id", "title", "directory", "created", "updated", "ended", "profile", "messages", "tool_calls", "model", "usage", "git_branch",
						"model_config", "worktree", "owner",
					},
				})),
			)
		}))
}

// facts lists a session's most important details.
func facts(s *sessionsv1.Session) element.Node {
	said, tone := standing(s)
	ended := ""
	if s.GetEnded() != nil {
		ended = sum(when(s.GetEnded()), line(kit.Humanize(s.GetEndReason())))
	}
	owner := ""
	if o := s.GetOwner(); o.GetProcess() != "" && !o.GetHere() {
		owner = kit.T("Another icebath process on %s is running it, process %d. Branch the session to continue it here.", kit.Or(o.GetHost(), "-"), o.GetPid())
	}
	tree := ""
	if w := s.GetWorktree(); w != nil {
		tree = sum(w.GetPath(), w.GetBranch(), w.GetOutcome(), w.GetReason())
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Title"), Value: titleOf(s)},
		kit.Fact{Label: kit.T("ID"), Value: s.GetId()},
		kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
		kit.Fact{Label: kit.T("Profile"), Value: s.GetProfile()},
		kit.Fact{Label: kit.T("Folder"), Value: sum(s.GetDirectory(), s.GetGitBranch())},
		kit.Fact{Label: kit.T("Worktree"), Value: tree},
		kit.Fact{Label: kit.T("Started"), Value: sum(when(s.GetCreated()), sourceOf(s.GetSource()))},
		kit.Fact{Label: kit.T("Last used"), Value: ago(s.GetUpdated())},
		kit.Fact{Label: kit.T("Ended"), Value: ended},
		kit.Fact{Label: kit.T("Came from"), Value: line(s.GetRelationTitle())},
		kit.Fact{Label: kit.T("Model"), Value: sum(s.GetModel(), s.GetProvider())},
		kit.Fact{Label: kit.T("Messages"), Value: sum(
			kit.N(s.GetMessages(), "%d message", "%d messages", s.GetMessages()),
			kit.N(s.GetToolCalls(), "%d tool call", "%d tool calls", s.GetToolCalls()))},
		kit.Fact{Label: kit.T("Running elsewhere"), Value: owner, Tone: style.Warning},
	)
}

// usage lists a session's tokens and cost, or returns nil if the session has not used any tokens.
func usage(u *sessionsv1.Usage) element.Node {
	if u.GetApiCalls() == 0 && u.GetInput() == 0 && u.GetOutput() == 0 {
		return nil
	}
	cost := "$" + strconv.FormatFloat(u.GetEstimatedCost(), 'f', 4, 64)
	if u.GetBilled() {
		cost = "$" + strconv.FormatFloat(u.GetActualCost(), 'f', 4, 64)
	}
	return kit.Section(kit.T("Usage"), kit.Facts(
		kit.Fact{Label: kit.T("Model calls"), Value: kit.Number(u.GetApiCalls())},
		kit.Fact{Label: kit.T("Tokens read"), Value: kit.T("%s, and %s from the cache", kit.Number(u.GetInput()), kit.Number(u.GetCacheRead()))},
		kit.Fact{Label: kit.T("Tokens written"), Value: kit.Number(u.GetOutput())},
		kit.Fact{Label: kit.T("Cost"), Value: cost},
	))
}
