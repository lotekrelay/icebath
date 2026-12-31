package compose

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// previewAfter is how long a link stands in the draft before the server looks it up, which can go out to the service.
const previewAfter = 400 * time.Millisecond

var linked = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// linkIn returns the last link of a text.
func linkIn(text string) string {
	all := linked.FindAllString(text, -1)
	if len(all) == 0 {
		return ""
	}
	return strings.TrimRight(all[len(all)-1], ".,;:!?)]}")
}

// card is what a link points to, with what its own service says beyond the card every service has.
type card struct {
	*referencesv1.PreviewResponse
	more []string
	link string
}

type previewProps struct {
	writing
	link string
	low  bool
}

// preview shows what the last link in the draft points to. A link that has no preview shows nothing.
var preview = component.New(func(c *state.Ctx, p previewProps) element.Node {
	asked := state.UseDebounce(c, p.link, previewAfter)
	profile := p.chat.Profile
	got := link.Load(c, func(ctx context.Context, conn link.Conn) (card, error) {
		if asked == "" {
			return card{}, nil
		}
		service := referencesv1connect.NewReferencesServiceClient(conn)
		found, err := service.Preview(ctx, &referencesv1.PreviewRequest{Profile: profile, Link: asked})
		switch {
		case connect.CodeOf(err) == connect.CodeInvalidArgument:
			return card{link: asked}, nil
		case err != nil:
			return card{link: asked}, err
		}
		one := card{found, nil, asked}
		// Both answer from the lookup the card came from. The card stands without them.
		switch found.GetKind() {
		case "pull_request":
			if pull, err := service.PullRequest(ctx, &referencesv1.PullRequestRequest{Profile: profile, Link: found.GetUrl()}); err == nil {
				one.more = pullFacts(pull)
			}
		case "issue":
			if issue, err := service.Issue(ctx, &referencesv1.IssueRequest{Profile: profile, Link: found.GetUrl()}); err == nil {
				one.more = issueFacts(issue)
			}
		}
		return one, nil
	}, asked, profile)
	shown, _ := got.Value()
	ready := p.link != "" && shown.link == p.link && shown.PreviewResponse != nil
	var commands []ui.Command
	if ready && shown.GetReference() != "" {
		commands = append(commands, ui.Can("Attach "+shown.GetName(), "", func() {
			p.swap(p.link, shown.GetReference())
			p.chat.Field.Current.Focus()
		}))
	}
	ui.UseCommands(c, commands...)
	switch {
	case p.link == "" || p.link != asked:
		return nil
	case got.Phase() == link.Broken:
		return ui.Quiet("No preview of the link. "+link.Sentence(got.Err()), style.Style{TextWrap: style.WrapWord, FlexShrink: style.Off, Padding: style.Edges{Left: 2}})
	case !ready:
		return nil
	}
	more := shown.more
	if len(more) == 0 {
		for _, f := range shown.GetFacts() {
			more = append(more, f.GetTitle()+" "+f.GetValue())
		}
	}
	if shown.GetStale() {
		more = append(more, "as it was earlier, since "+shown.GetSourceTitle()+" limits requests")
	}
	head := component.Row(component.Props{Gap: 2, FlexShrink: style.Off, MinWidth: style.Zero, AlignItems: style.Center},
		ui.Status(stages[shown.GetStage()], shown.GetName()+" "+strings.ToLower(shown.GetState())),
		component.Text(shown.GetTitle(), ui.Line, style.Style{Attrs: style.Bold, FlexGrow: 1, FlexBasis: style.Zero}),
		element.Each(commands, func(k ui.Command) string { return k.Label }, func(_ int, k ui.Command) element.Node {
			k.Label = "Attach it" // Its name stands at the start of the line.
			return ui.Button(k, false)
		}))
	var rest []element.Node
	under := style.Style{Padding: style.Edges{Left: 2}} // In line with the name behind the mark.
	if !p.low {
		about := append([]string{shown.GetSourceTitle() + " " + strings.ToLower(shown.GetKindTitle())}, more...)
		rest = append(rest, ui.Quiet(strings.Join(about, ", "), ui.Line, under))
		if shown.GetExcerpt() != "" {
			rest = append(rest, ui.Quiet(strings.Join(strings.Fields(shown.GetExcerpt()), " "), ui.Line, under))
		}
	}
	return component.Col(component.Props{Label: "Preview of the link", Role: "group", FlexShrink: style.Off}, slices.Concat([]element.Node{head}, rest)...)
})

// stages are the marks for how far along an item is.
var stages = map[referencesv1.Stage]ui.State{referencesv1.Stage_STAGE_DRAFT: ui.Off, referencesv1.Stage_STAGE_WAITING: ui.Off, referencesv1.Stage_STAGE_ACTIVE: ui.Plain,
	referencesv1.Stage_STAGE_DONE: ui.Good, referencesv1.Stage_STAGE_DROPPED: ui.Failed}

func pullFacts(p *referencesv1.PullRequestResponse) []string {
	var all []string
	if p.GetAuthor() != "" {
		all = append(all, "by "+p.GetAuthor())
	}
	if p.GetHeadRef() != "" {
		all = append(all, p.GetHeadRef()+" into "+p.GetBaseRef())
	}
	if p.Additions != nil && p.Deletions != nil {
		change := fmt.Sprintf("+%d -%d", p.GetAdditions(), p.GetDeletions())
		if p.ChangedFiles != nil {
			change += fmt.Sprintf(" in %d files", p.GetChangedFiles())
		}
		all = append(all, change)
	}
	if p.GetPrivate() {
		all = append(all, "private")
	}
	return all
}

func issueFacts(i *referencesv1.IssueResponse) []string {
	var all []string
	for _, f := range [][2]string{{"", i.GetPriorityLabel()}, {"team ", i.GetTeamName()}, {"project ", i.GetProjectName()}, {"assigned to ", i.GetAssignee()}} {
		if f[1] != "" {
			all = append(all, f[0]+f[1])
		}
	}
	for _, l := range i.GetLabels() {
		all = append(all, l.GetName())
	}
	return all
}
