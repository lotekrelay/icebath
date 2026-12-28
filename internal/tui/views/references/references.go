// Package references has the view for message references: the @ prefixes for attaching something, and the links that the server can
// preview, such as a pull request or an issue. The chat shows the same preview card for a pasted link.
package references

import (
	"context"
	"strconv"
	"strings"

	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{{
		ID: "references", Title: kit.T("References and link previews"), Group: kit.T("Agent"),
		About:    kit.T("The @ references for attaching something to a message, and the links that have a preview"),
		Keywords: []string{"@", "prefix", "link", "preview", "pull request", "issue", "github", "linear"},
		Render:   func(arg string) element.Node { return root(strings.TrimSpace(arg)) },
	}}
}

func client(env *kit.Env) referencesv1connect.ReferencesServiceClient {
	return referencesv1connect.NewReferencesServiceClient(env.Conn())
}

// root shows the prefixes and the previewers in two tabs. The argument is a link to preview immediately.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	state.UseEffect(c, func() state.Cleanup {
		if arg != "" {
			look(env, arg)
		}
		return nil
	}, state.OnMount)
	return kit.Body(kit.BodyProps{
		About: kit.T("A word that starts with @ attaches something to a message. A link that a supported service recognizes shows as a card."),
		Actions: []kit.Action{
			{Label: kit.T("Preview a link"), Key: "p", Primary: true, Do: func() { ask(env) }},
			{Label: kit.T("Look up a pull request"), Key: "g", Do: func() { askPull(env) }},
			{Label: kit.T("Look up an issue"), Key: "i", Do: func() { askIssue(env) }},
			{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, "references") }},
		},
	},
		kit.Tabs("prefixes",
			kit.Tab{ID: "prefixes", Label: kit.T("@ references"), Content: prefixes()},
			kit.Tab{ID: "previews", Label: kit.T("Link previews"), Content: previewers()},
		),
	)
})

// prefixes lists the reference types that can follow an @.
var prefixes = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*referencesv1.PrefixesResponse, error) {
		return client(env).Prefixes(ctx, &referencesv1.PrefixesRequest{})
	})
	return kit.Load(listed, func(r *referencesv1.PrefixesResponse) element.Node {
		var off element.Node
		if !r.GetEnabled() {
			off = kit.Banner(style.Warning, kit.T("References are turned off in this profile's settings, so an @ stays plain text."))
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			off,
			kit.Table(kit.TableProps[*referencesv1.Prefix]{
				Label: kit.T("Prefixes"), Items: r.GetPrefixes(), Filter: len(r.GetPrefixes()) > 10, Focus: true,
				Key:   func(p *referencesv1.Prefix) string { return p.GetName() },
				Empty: kit.T("This profile has no references."),
				Columns: []kit.Column[*referencesv1.Prefix]{
					{Title: kit.T("Reference"), Width: 26, Text: func(p *referencesv1.Prefix) string {
						return kit.Or(p.GetWritten(), "@"+p.GetName())
					}},
					{Title: kit.T("Attaches"), Width: style.Fr(3), Text: func(p *referencesv1.Prefix) string { return p.GetAbout() }},
					{Title: kit.T("Value"), Width: 12, Quiet: true, Text: func(p *referencesv1.Prefix) string {
						if p.GetBare() {
							return kit.T("None")
						}
						return kit.T("After a colon")
					}},
					{Title: kit.T("From"), Width: 16, Quiet: true, Text: func(p *referencesv1.Prefix) string { return p.GetFrom() }},
				},
				Actions: func(p *referencesv1.Prefix) []kit.Action {
					written := "@" + p.GetName()
					if !p.GetBare() {
						written += ":"
					}
					return []kit.Action{
						{Label: kit.T("Write in the chat"), Key: "w", Do: func() {
							env.Home()
							env.Draft(written)
						}},
						{Label: kit.T("Copy"), Key: "y", Do: func() { env.Copy(written) }},
					}
				},
			}),
		)
	})
})

// previewers lists the services that provide link previews.
var previewers = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*referencesv1.PreviewersResponse, error) {
		return client(env).Previewers(ctx, &referencesv1.PreviewersRequest{})
	})
	return kit.Load(listed, func(r *referencesv1.PreviewersResponse) element.Node {
		return kit.Table(kit.TableProps[*referencesv1.Previewer]{
			Label: kit.T("Services"), Items: r.GetPreviewers(),
			Key:   func(p *referencesv1.Previewer) string { return p.GetName() },
			Empty: kit.T("No link previews are available."),
			Columns: []kit.Column[*referencesv1.Previewer]{
				{Title: kit.T("Service"), Width: 14, Text: func(p *referencesv1.Previewer) string { return kit.Or(p.GetTitle(), p.GetName()) }},
				{Title: kit.T("Previews"), Width: style.Fr(2), Text: func(p *referencesv1.Previewer) string { return p.GetAbout() }},
				{Title: kit.T("Example"), Width: style.Fr(3), Quiet: true, Text: func(p *referencesv1.Previewer) string { return p.GetExample() }},
				{Title: kit.T("Still needs"), Width: style.Fr(2), Text: func(p *referencesv1.Previewer) string {
					return kit.Or(p.GetLacks(), kit.T("Nothing"))
				}, Tone: func(p *referencesv1.Previewer) style.Tone {
					if p.GetLacks() != "" {
						return style.Warning
					}
					return style.Success
				}},
			},
			OnOpen: func(p *referencesv1.Previewer) {
				env.Show(kit.Or(p.GetTitle(), p.GetName()), kit.Facts(
					kit.Fact{Label: kit.T("Previews"), Value: p.GetAbout()},
					kit.Fact{Label: kit.T("Example"), Value: p.GetExample()},
					kit.Fact{Label: kit.T("Hosts"), Value: strings.Join(p.GetHosts(), ", ")},
					kit.Fact{Label: kit.T("Still needs"), Value: kit.Or(p.GetLacks(), kit.T("Nothing"))},
				))
			},
			Actions: func(p *referencesv1.Previewer) []kit.Action {
				return []kit.Action{{Label: kit.T("Try the example"), Key: "t", Disabled: p.GetExample() == "", Do: func() {
					look(env, p.GetExample())
				}}}
			},
		})
	})
})

// ask asks for a link and shows its preview.
func ask(env *kit.Env) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Preview a link"), Label: kit.T("Link"), Yes: kit.T("Preview"),
		Hint: kit.T("A link to a pull request or an issue, a short form such as owner/repo#12, or an @ reference."),
		Submit: func(ctx context.Context, link string) error {
			answer, err := client(env).Preview(ctx, &referencesv1.PreviewRequest{Link: strings.TrimSpace(link)})
			if err != nil {
				return err
			}
			show(env, answer)
			return nil
		},
	})
}

// look shows the preview of a link.
func look(env *kit.Env, link string) {
	env.Go(kit.T("Preview the link"), func(ctx context.Context) error {
		answer, err := client(env).Preview(ctx, &referencesv1.PreviewRequest{Link: link})
		if err != nil {
			return err
		}
		show(env, answer)
		return nil
	})
}

// show opens a preview with the available actions for its item.
func show(env *kit.Env, p *referencesv1.PreviewResponse) {
	env.Dialog(kit.Dialog{Title: kit.Or(p.GetName(), p.GetTitle()), Width: 84, Body: func(shut func()) element.Node {
		return component.Col(component.Props{Gap: 1},
			Card(p),
			kit.Buttons(
				kit.Action{Label: kit.T("Attach in the chat"), Primary: true, Disabled: p.GetReference() == "", Do: func() {
					shut()
					env.Home()
					env.Draft(p.GetReference() + " ")
				}},
				kit.Action{Label: kit.T("Open"), Disabled: p.GetUrl() == "", Do: func() { env.OpenLink(p.GetUrl()) }},
				kit.Action{Label: kit.T("Copy the reference"), Disabled: p.GetReference() == "", Do: func() { env.Copy(p.GetReference()) }},
				kit.Action{Label: kit.T("Close"), Do: shut},
			),
		)
	}})
}

// askPull asks for a pull request, either by its parts or by its link, and shows the details from GitHub.
func askPull(env *kit.Env) {
	env.Ask(kit.T("Look up a pull request"), kit.FormProps{
		Message: &referencesv1.PullRequestRequest{}, Yes: kit.T("Look up"),
		Labels: map[string]string{"owner": kit.T("Owner"), "repo": kit.T("Repository"), "number": kit.T("Number"), "link": kit.T("Or a link")},
		OnSubmit: func(ctx context.Context, filled proto.Message) error {
			answer, err := client(env).PullRequest(ctx, filled.(*referencesv1.PullRequestRequest))
			if err != nil {
				return err
			}
			name := answer.GetOwner() + "/" + answer.GetRepo() + "#" + strconv.Itoa(int(answer.GetNumber()))
			result(env, name, answer.GetUrl(), "@pr:"+name, answer)
			return nil
		},
	})
}

// askIssue asks for an issue, either by its parts or by its link, and shows the details from Linear.
func askIssue(env *kit.Env) {
	env.Ask(kit.T("Look up an issue"), kit.FormProps{
		Message: &referencesv1.IssueRequest{}, Yes: kit.T("Look up"),
		Labels: map[string]string{"workspace": kit.T("Workspace"), "identifier": kit.T("Issue"), "link": kit.T("Or a link")},
		OnSubmit: func(ctx context.Context, filled proto.Message) error {
			answer, err := client(env).Issue(ctx, filled.(*referencesv1.IssueRequest))
			if err != nil {
				return err
			}
			result(env, answer.GetIdentifier(), answer.GetUrl(), "", answer)
			return nil
		},
	})
}

// result shows a lookup's full answer with the available actions.
func result(env *kit.Env, name, link, reference string, answer proto.Message) {
	env.Dialog(kit.Dialog{Title: name, Width: 84, Body: func(shut func()) element.Node {
		return component.Col(component.Props{Gap: 1},
			kit.Detail(kit.DetailProps{Message: answer}),
			kit.Buttons(
				kit.Action{Label: kit.T("Attach in the chat"), Primary: true, Do: func() {
					shut()
					env.Home()
					env.Draft(kit.Or(reference, link) + " ")
				}},
				kit.Action{Label: kit.T("Open"), Disabled: link == "", Do: func() { env.OpenLink(link) }},
				kit.Action{Label: kit.T("Close"), Do: shut},
			),
		)
	}})
}
