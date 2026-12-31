package chats

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// row is a line of the list: a conversation, with where it stands and how it is doing.
type row struct {
	*sessionsv1.Session
	key   string
	group string
	depth int
	below int  // The subagents under it that the list leaves out until the person asks for them.
	open  bool // Its subagents show.
	state ui.State
	word  string // The word for state.
	doing string // What it does now, or the last thing it said.
	dated bool   // The heading names its day.

	hit  *sessionsv1.Hit // What a search found in it.
	more int             // How many more messages of it the search found.
}

const (
	needsYou = "Needs you"
	working  = "Working"
	unread   = "Unread"
	pinned   = "Pinned"
	archived = "Archived"
	said     = "Said in a conversation"
	titled   = "Conversations"
)

// roll is everything the list is made of.
type roll struct {
	listed  []*sessionsv1.Session // In the order of the server's tree.
	live    []*agentv1.LiveSession
	roster  []*agentv1.RosterSession
	waiting []link.Request
	open    []string // The conversations whose subagents show.
}

// listing is a page of the stored conversations.
type listing struct {
	sessions []*sessionsv1.Session
	more     bool // There are more than the page holds.
	archived bool // Archived ones were left out.
}

// useRoster is a hook that reads which conversations have subagents or commands running, again whenever a session starts, stops or
// changes.
func useRoster(c *state.Ctx) link.Data[[]*agentv1.RosterSession] {
	live := state.Use(c, state.Use(c, link.Current).Ongoing())
	var stands strings.Builder
	for _, s := range live {
		stands.WriteString(s.GetSessionId() + s.GetActivity())
		if s.GetBusy() {
			stands.WriteString("+")
		}
	}
	roster := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*agentv1.RosterSession, error) {
		all, err := agentv1connect.NewAgentServiceClient(conn).Roster(ctx, &agentv1.RosterRequest{})
		return all.GetSessions(), err
	}).On(c, link.TopicSessions)
	now := stands.String()
	was := state.UseRef(c, now)
	state.UseEffect(c, func() state.Cleanup {
		if was.Current != now {
			was.Current = now
			roster.Reload()
		}
		return nil
	}, state.On(now))
	return roster
}

// list reads the stored conversations that match a filter as a tree, with what a list shows of each.
func list(ctx context.Context, conn link.Conn, filter *sessionsv1.Filter) (listing, error) {
	filter.Tree, filter.Picker, filter.Status = true, true, true
	got, err := sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: filter})
	return listing{got.GetSessions(), got.GetMore(), got.GetArchived()}, err
}

// waits says what a request waits for.
func waits(r link.Request) string {
	switch {
	case r.Approval != nil, r.Device != nil:
		return "Needs approval"
	case r.Questions != nil:
		return "Asks you"
	case r.Account != nil:
		return "Account ran out"
	case r.Sudo != nil:
		return "Needs a password"
	case r.Secret != nil:
		return "Needs a secret"
	case r.Code != nil:
		return "Needs a code"
	case r.Connection != nil:
		return "Wants to connect"
	}
	return needsYou
}

// kinds are the words for the values of LiveSession.waiting_on.
var kinds = map[string]string{"approval": "Needs approval", "questions": "Asks you", "account": "Account ran out"}

// facts are how each conversation is doing, by session ID.
type facts struct {
	live   map[string]*agentv1.LiveSession
	roster map[string]*agentv1.RosterSession
	waits  map[string]string
}

func (r roll) facts() facts {
	f := facts{map[string]*agentv1.LiveSession{}, map[string]*agentv1.RosterSession{}, map[string]string{}}
	for _, s := range r.live {
		f.live[s.GetSessionId()] = s
		if s.GetWaiting() {
			f.waits[s.GetSessionId()] = cmp.Or(kinds[s.GetWaitingOn()], needsYou)
		}
	}
	for _, s := range r.roster {
		f.roster[s.GetSessionId()] = s
	}
	for _, w := range r.waiting {
		if w.Session != "" && f.waits[w.Session] == "" {
			f.waits[w.Session] = waits(w)
		}
	}
	return f
}

// judge fills in how a conversation is doing.
func (f facts) judge(words *lang.Language, s *sessionsv1.Session) row {
	r := row{Session: s, key: s.GetId(), doing: oneLine(s.GetLastReply())}
	live, crew := f.live[s.GetId()], f.roster[s.GetId()]
	if r.doing == "" && oneLine(s.GetPreview()) != named(s) {
		r.doing = oneLine(s.GetPreview())
	}
	switch {
	case f.waits[s.GetId()] != "":
		r.state, r.word = ui.Attention, f.waits[s.GetId()]
	case live.GetBusy(), s.GetTurnRunning():
		r.state, r.word = ui.Working, "Working"
		if doing := oneLine(cmp.Or(live.GetActivity(), s.GetLive().GetActivity(), s.GetActivity())); doing != "" {
			r.doing = doing
		}
	case crew != nil:
		r.state, r.word = ui.Working, "Working"
		var parts []string
		if n := int(crew.GetSubagents()); n > 0 {
			parts = append(parts, count(words, n, "subagent", "subagents"))
		}
		if n := int(crew.GetBackground()); n > 0 {
			parts = append(parts, count(words, n, "command", "commands"))
		}
		r.doing = strings.Join(parts, " and ") + " running"
	case live.GetFailed(), s.GetStatus() == "error":
		r.state, r.word = ui.Failed, "Failed"
	case s.GetStatus() == "interrupted":
		r.word = "Stopped"
	}
	if s.GetUnread() && r.word == "" {
		r.word = "New"
	}
	return r
}

// rank orders the groups of the list. A day has the rank of the days.
func rank(r row) int {
	switch {
	case r.state == ui.Attention:
		return 0
	case r.state == ui.Working:
		return 1
	case r.GetArchived():
		return 5
	case r.GetUnread():
		return 2
	case r.GetPinned():
		return 3
	}
	return 4
}

// rows returns the list: families of conversations in the groups Needs you, Working, Unread, Pinned, each day, and Archived. A family is
// a conversation with its branches and subagents, and stands where the one of it that needs the person most does.
func (r roll) rows(words *lang.Language, now time.Time) []row {
	f := r.facts()
	held := map[string]bool{}
	all := make([]row, 0, len(r.listed)+len(r.live))
	for _, s := range r.listed {
		held[s.GetId()] = true
		one := f.judge(words, s)
		one.depth = int(s.GetDepth())
		all = append(all, one)
	}
	// What runs is in the list even when the store has nothing of it yet, or it is older than the page.
	for _, s := range r.live {
		if !held[s.GetSessionId()] && s.GetSubagentId() == "" && (s.GetBusy() || s.GetWaiting()) {
			all = append(all, f.judge(words, stored(s)))
		}
	}

	type family struct {
		rows   []row
		rank   int
		active time.Time
	}
	var families []family
	for i := 0; i < len(all); {
		end := i + 1
		for end < len(all) && all[end].depth > 0 {
			end++
		}
		members := all[i:end]
		i = end
		fam := family{rank: rank(members[0])}
		folded := map[int]int{} // The subagents left out, by the index in fam.rows of the conversation they belong to.
		hiding := -1            // The depth below which everything belongs to a subagent that is left out.
		for _, m := range members {
			if m.GetUpdated().AsTime().After(fam.active) {
				fam.active = m.GetUpdated().AsTime()
			}
			calm := m.state != ui.Attention && m.state != ui.Working
			if !calm {
				fam.rank = min(fam.rank, rank(m))
			}
			if hiding >= 0 && m.depth > hiding {
				if calm {
					continue
				}
			} else {
				hiding = -1
			}
			if m.GetRelation() == "subagent" && calm {
				at := parentOf(fam.rows, m.GetParentId())
				if at < 0 {
					hiding = m.depth
					continue // Its conversation is not in the list, and a finished subagent says nothing by itself.
				}
				folded[at]++
				if !slices.Contains(r.open, fam.rows[at].key) {
					hiding = m.depth
					continue
				}
			}
			if m.GetRelation() != "subagent" {
				fam.rank = min(fam.rank, rank(m))
			}
			fam.rows = append(fam.rows, m)
		}
		for at, n := range folded {
			fam.rows[at].below, fam.rows[at].open = n, slices.Contains(r.open, fam.rows[at].key)
		}
		if len(fam.rows) > 0 {
			families = append(families, fam)
		}
	}
	slices.SortStableFunc(families, func(a, b family) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), b.active.Compare(a.active))
	})
	out := make([]row, 0, len(all))
	for _, fam := range families {
		group := []string{needsYou, working, unread, pinned, "", archived}[fam.rank]
		dated := group == ""
		if dated {
			group = day(words, fam.active, now)
		}
		for _, m := range fam.rows {
			m.group, m.dated = group, dated && sameDay(m.GetUpdated().AsTime().Local(), fam.active.Local())
			out = append(out, m)
		}
	}
	return out
}

func parentOf(rows []row, id string) int {
	return slices.IndexFunc(rows, func(r row) bool { return r.key == id })
}

// stored returns a running session as the list shows a stored one.
func stored(s *agentv1.LiveSession) *sessionsv1.Session {
	at := s.GetLastActive()
	if at == nil {
		at = s.GetStarted()
	}
	return &sessionsv1.Session{Id: s.GetSessionId(), Title: s.GetTitle(), Directory: s.GetDirectory(), Profile: s.GetProfile(), Created: s.GetStarted(), Updated: at,
		Preview: s.GetPreview(), LastReply: s.GetLastReply(), Pinned: s.GetPinned(), Workspace: s.GetWorkspace(), ConversationId: s.GetConversationId(),
		ParentId: s.GetParentId(), Relation: s.GetRelation(), Model: s.GetModel()}
}

// holds reports whether a conversation's name, folder or ID has every word.
func (r row) holds(words []string) bool {
	text := strings.ToLower(named(r.Session) + " " + r.GetPreview() + " " + r.GetDirectory() + " " + r.GetGitBranch() + " " + r.GetId())
	return !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
}

// found returns the list for a search: the conversations whose name, folder or ID holds the words, then those where the words were said,
// each with the best message and how many more there are.
func (r roll) found(words *lang.Language, now time.Time, query string, titles []*sessionsv1.Session, hits []*sessionsv1.Hit) []row {
	f, asked := r.facts(), strings.Fields(strings.ToLower(query))
	var out []row
	known := map[string]*sessionsv1.Session{}
	r.open = nil
	for _, one := range r.rows(words, now) {
		known[one.key] = one.Session
		if one.holds(asked) {
			one.group, one.depth, one.below, one.dated = titled, 0, 0, false
			out = append(out, one)
		}
	}
	for _, s := range titles {
		known[s.GetId()] = s
		if parentOf(out, s.GetId()) < 0 {
			one := f.judge(words, s)
			one.group = titled
			out = append(out, one)
		}
	}
	at := map[string]int{}
	for _, hit := range hits {
		if i, has := at[hit.GetSessionId()]; has {
			out[i].more++
			continue
		}
		s := known[hit.GetSessionId()]
		if s == nil {
			s = &sessionsv1.Session{Id: hit.GetSessionId(), Title: hit.GetTitle(), Source: hit.GetSource(), Created: hit.GetSessionStarted(), Updated: hit.GetTime()}
		}
		one := f.judge(words, s)
		one.key, one.group, one.hit = "said:"+s.GetId(), said, hit
		at[hit.GetSessionId()] = len(out)
		out = append(out, one)
	}
	return out
}
