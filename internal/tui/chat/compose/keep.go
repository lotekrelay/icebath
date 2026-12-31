package compose

import (
	"context"
	"crypto/rand"
	"unicode/utf8"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// When a paste is large for a message: it would take this share of the room the context has left, or this many characters where that room
// is not known. A token is about four characters.
const (
	largeShare   = 0.25
	largeRunes   = 100_000
	runesInToken = 4
)

// keepKey keeps the folded paste at the caret in a file.
const keepKey = "ctrl+s"

// filing is a folded paste to keep in a file on the server, and once it is there the text that stands for the file.
type filing struct {
	talk string // The conversation whose draft holds the paste.
	thread.Fold
	placeholder string
}

type keeping = link.Doing[filing, filing]

// useKeep gives the composer the way to keep a paste in a file. The message then names the file, which the agent reads as far as it
// needs, where a folded paste goes along whole. The draft changes only once the file is there.
func useKeep(c *state.Ctx, w writing) keeping {
	keep := link.Task(c, link.Job[filing, filing]{Name: "Keep the paste in a file", Inline: true,
		Run: func(ctx context.Context, client *icebath.Client, f filing, tell func(filing)) (link.Outcome, error) {
			saved, err := profilev1connect.NewProfileServiceClient(link.ConnOf(ctx, client)).CollapsePaste(ctx, &profilev1.CollapsePasteRequest{Profile: w.chat.Profile, Text: f.Text, RequestId: rand.Text()})
			if err == nil {
				f.placeholder = saved.GetPlaceholder()
				tell(f)
			}
			return link.Outcome{}, err
		}})
	apply := state.UseEffectEvent(c, func() {
		if f := keep.State(); f.placeholder != "" && f.talk == talk(w.chat) {
			w.swap(f.Label, f.placeholder)
		}
	})
	state.UseEffect(c, func() state.Cleanup { apply(); return nil }, state.On(keep.State().placeholder))
	return keep
}

// room returns the tokens the context has left, 0 when the server does not know.
func room(s *agentv1.State) int64 {
	if s.GetContextMax() == 0 {
		return 0
	}
	return max(s.GetContextMax()-s.GetContextUsed(), 1)
}

// large reports whether a paste would take much of the context.
func large(s *agentv1.State, text string) bool {
	n := utf8.RuneCountInString(text)
	if left := room(s); left > 0 {
		return float64(n)/runesInToken > largeShare*float64(left)
	}
	return n > largeRunes
}

// keepable returns the paste that [keepKey] is about: the one at the caret, or else the first large one.
func keepable(s *agentv1.State, d thread.Draft, caret int) (l labelled, big, has bool) {
	if l, at := under(d, caret); at {
		return l, large(s, l.Text), true
	}
	for _, l := range labels(d.Text, d.Folds) {
		if large(s, l.Text) {
			return l, true, true
		}
	}
	return labelled{}, false, false
}

// keepView offers to keep a paste in a file, and says what that means.
func keepView(keep keeping, run func()) element.Node {
	k := ui.Can("Keep it in a file", keepKey, run)
	k.Busy = keep.Pending()
	return component.Row(component.Props{Label: "Folded paste", Role: "group", Gap: 2, FlexShrink: style.Off, MinWidth: style.Zero}, ui.Button(k, false),
		ui.Quiet("The agent then reads the file, not the text.", ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}))
}
