package hooks

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Actions for a webhook's events, in the editor.
const (
	doAgent = "agent" // The agent runs
	doSend  = "send"  // A message is sent without the agent
	doJob   = "job"   // A scheduled job runs
)

// signedKind is the default webhook kind.
const signedKind = "signed"

// routeDraft is the editor's draft for an incoming webhook. It keeps most lists and all numbers as editable text.
type routeDraft struct {
	Name, About, Kind     string
	Off                   bool
	Events                string // One per line
	Unsigned              bool
	Scheme, Secret        string // The secret is only for a new webhook
	Resources             string // One per line
	Changes               []string
	Content               bool
	Does                  string // doAgent, doSend or doJob
	Prompt, Skills        string // The skills are written one per line
	Deliver               string
	Mirror                bool
	Job                   string
	Script, Filters       string
	GroupKey, Quiet, Most string
	Restricted            bool
	Toolsets, WritesTo    string // One per line
}

// draftOfRoute returns a draft with a webhook's current values.
func draftOfRoute(h *webhooksv1.Hook) routeDraft {
	d := routeDraft{
		Name: h.GetName(), About: h.GetDescription(), Kind: kit.Or(h.GetKind(), signedKind), Off: h.GetDisabled(),
		Events: strings.Join(h.GetEvents(), "\n"), Unsigned: h.GetUnsigned(), Scheme: h.GetScheme(),
		Resources: strings.Join(h.GetResources(), "\n"), Changes: slices.Clone(h.GetChanges()), Content: h.GetResourceData(),
		Does: doAgent, Prompt: h.GetPrompt(), Skills: strings.Join(h.GetSkills(), "\n"), Deliver: h.GetDeliver(), Mirror: h.GetMirror(),
		Job: h.GetCronJob(), Script: h.GetScript(), Filters: h.GetFilters(), GroupKey: h.GetCoalesceKey(),
		Quiet: numberText(h.GetCoalesceWindow()), Most: numberText(h.GetCoalesceMaxWait()), Restricted: h.GetRestricted(),
		Toolsets: strings.Join(h.GetToolsets(), "\n"), WritesTo: strings.Join(h.GetWritable(), "\n"),
	}
	switch {
	case h.GetCronJob() != "":
		d.Does = doJob
	case h.GetDeliverOnly():
		d.Does = doSend
	}
	return d
}

// hook builds the webhook from the draft. It starts from was, the server's version, which is nil when the webhook is new. It leaves out
// settings that do not apply to the webhook's kind or action, because the server would refuse them.
func (d routeDraft) hook(was *webhooksv1.Hook, kind *webhooksv1.Kind) (*webhooksv1.Hook, error) {
	out := &webhooksv1.Hook{}
	if was != nil {
		out = proto.CloneOf(was)
	}
	quiet, err := whole(kit.T("Quiet time"), d.Quiet)
	if err != nil {
		return nil, err
	}
	most, err := whole(kit.T("Longest wait"), d.Most)
	if err != nil {
		return nil, err
	}
	out.Name, out.Description, out.Kind, out.Disabled = strings.TrimSpace(d.Name), d.About, d.Kind, d.Off
	out.Events, out.Prompt, out.Mirror, out.Script, out.Filters = lines(d.Events), d.Prompt, d.Mirror, d.Script, d.Filters
	out.Unsigned = d.Unsigned && kind.GetPosted()
	out.Scheme = d.Scheme
	if out.Unsigned || !kind.GetPosted() {
		out.Scheme = ""
	}
	out.Resources, out.Changes, out.ResourceData = nil, nil, false
	if len(kind.GetChanges()) > 0 {
		out.Resources, out.Changes, out.ResourceData = lines(d.Resources), d.Changes, d.Content
	}
	out.Skills, out.CronJob, out.DeliverOnly, out.Deliver = nil, "", false, d.Deliver
	out.CoalesceKey, out.CoalesceWindow, out.CoalesceMaxWait = "", 0, 0
	out.Restricted, out.Toolsets, out.Writable = false, nil, nil
	switch d.Does {
	case doJob:
		if d.Job == "" {
			return nil, errors.New(kit.T("Choose the scheduled job to run."))
		}
		out.CronJob, out.Deliver, out.Mirror = d.Job, "", false
	case doSend:
		out.DeliverOnly = true
	default:
		out.Skills, out.Writable = lines(d.Skills), lines(d.WritesTo)
		if d.GroupKey != "" {
			out.CoalesceKey, out.CoalesceWindow, out.CoalesceMaxWait = d.GroupKey, quiet, most
		}
		if d.Restricted {
			out.Restricted, out.Toolsets = true, lines(d.Toolsets)
		}
	}
	return out, nil
}

// routeEditorProps are the props for routeEditor.
type routeEditorProps struct {
	desk
	listed *webhooksv1.ListResponse
	hook   *webhooksv1.Hook  // Webhook to change. Nil creates a new webhook.
	name   string            // Initial name for a new webhook
	done   func(name string) // Called with the webhook's name after a save
	cancel func()            // Called to leave without saving
}

// routeEditor creates or changes an incoming webhook.
var routeEditor = component.New(func(c *state.Ctx, props routeEditorProps) element.Node {
	creating := props.hook == nil
	// A save sends the edited version's revision, so the server refuses it if someone else has changed the webhook in the meantime.
	opened := state.UseMemo(c, func() *webhooksv1.Hook { return props.hook }, state.OnMount)
	was := state.UseMemo(c, func() routeDraft { return draftOfRoute(opened) }, state.OnMount)
	start := was
	if creating {
		start.Name = props.name
	}
	draft := state.UseBinding(c, state.Default(start))
	saves := useSaving(c)
	name := state.UseMemo(c, func() *string { return new(string) }, state.OnMount)
	r, d := props.listed, draft.Get()
	kind := kindOf(r, d.Kind)
	save := func() {
		saves.run(func(ctx context.Context) error {
			next, err := d.hook(opened, kind)
			if err != nil {
				return err
			}
			request := &webhooksv1.SaveRequest{Profile: props.profile, Original: opened.GetName(), Hook: next, Revision: opened.GetRevision(),
				RequestId: uuid.NewString()}
			if creating && kind.GetPosted() && !d.Unsigned {
				request.Secret = d.Secret
			}
			answer, err := props.webhooks().Save(ctx, request)
			if err != nil {
				return err
			}
			*name = answer.GetHook().GetName()
			if answer.GetSecret() != "" {
				showSecret(props.env, answer)
			} else {
				props.env.Done(kit.T("%s is saved", answer.GetHook().GetName()))
			}
			return nil
		}, func() { props.done(*name) })
	}
	e := routeForm{form: form[routeDraft]{desk: props.desk, draft: draft}, listed: r, kind: kind, creating: creating}
	return kit.Body(kit.BodyProps{Group: kit.T("Webhook editor"),
		Actions: saves.actions(kit.T("Save"), !reflect.DeepEqual(d, was), save, props.cancel)},
		saves.status(),
		// The key keeps the current tab open when an error appears above the tabs.
		component.Col(component.Props{Key: "fields", Style: kit.Fill}, kit.Tabs("",
			kit.Tab{ID: "source", Label: kit.T("Events"), Content: scroll(e.source()...)},
			kit.Tab{ID: "action", Label: kit.T("Action"), Content: actionTab(e)},
			kit.Tab{ID: "filter", Label: kit.T("Filter"), Content: scroll(e.filter()...)},
			kit.Tab{ID: "access", Label: kit.T("Access"), Content: routeAccess(e)},
		)),
	)
})

// routeForm builds the controls for the incoming webhook editor.
type routeForm struct {
	form[routeDraft]
	listed   *webhooksv1.ListResponse
	kind     *webhooksv1.Kind
	creating bool
}

// source returns the controls for the event source.
func (f routeForm) source() []element.Node {
	d := f.draft.Get()
	kinds := make([]kit.Choice, len(f.listed.GetKinds()))
	for i, k := range f.listed.GetKinds() {
		kinds[i] = kit.Choice{Value: k.GetName(), Label: k.GetTitle(), About: k.GetAbout()}
	}
	all := []element.Node{
		f.text(kit.T("Name"), kit.T("Part of its address: lowercase letters, digits, hyphens and underscores."), "github-issues",
			func(d *routeDraft) *string { return &d.Name }),
		f.text(kit.T("About"), kit.T("A description for anyone who sees this webhook later."), "", func(d *routeDraft) *string { return &d.About }),
		f.choose(kit.T("Kind"), f.kind.GetAbout(), func(d *routeDraft) *string { return &d.Kind }, kinds...),
		f.toggle(kit.T("Turned off"), kit.T("It refuses every event."), func(d *routeDraft) *bool { return &d.Off }),
		f.list(kit.T("Event types"), kit.T("Use the service's own event names, such as push. Leave it empty to accept every event."),
			func(d *routeDraft) *string { return &d.Events }, nil),
	}
	if len(f.kind.GetChanges()) > 0 {
		changes := make([]kit.Choice, len(f.kind.GetChanges()))
		for i, name := range f.kind.GetChanges() {
			changes[i] = kit.Choice{Value: name, Label: kit.Humanize(name)}
		}
		all = append(all,
			f.list(kit.T("Resources"), kit.T("The resources to subscribe to, such as users/<id>/messages."), func(d *routeDraft) *string { return &d.Resources }, nil),
			f.several(kit.T("Changes"), kit.T("Leave it empty for all changes."), func(d *routeDraft) *[]string { return &d.Changes }, changes...),
			f.toggle(kit.T("Include the content"), kit.T("Each event includes the changed content."), func(d *routeDraft) *bool { return &d.Content }))
	}
	if !f.kind.GetPosted() {
		return all
	}
	all = append(all, f.toggle(kit.T("Without a signature"), kit.T("Accept unsigned events, but only from this computer."),
		func(d *routeDraft) *bool { return &d.Unsigned }))
	if d.Unsigned {
		return all
	}
	var schemes []kit.Choice
	if d.Scheme == "" {
		schemes = append(schemes, kit.Choice{Label: kit.T("Safest option"), About: kit.T("The signature includes the time")})
	}
	for _, s := range f.listed.GetSchemes() {
		schemes = append(schemes, kit.Choice{Value: s.GetName(), Label: s.GetTitle(), About: s.GetAbout()})
	}
	all = append(all, f.choose(kit.T("Signature"), kit.T("How the service signs its events."),
		func(d *routeDraft) *string { return &d.Scheme }, schemes...))
	if f.creating {
		all = append(all, f.secret(kit.T("Secret"), kit.T("If the service already has a secret, enter it here. Otherwise icebath creates a secret and shows it once."),
			func(d *routeDraft) *string { return &d.Secret }))
	}
	return all
}

// actionTab shows the controls for the webhook's action.
var actionTab = component.New(func(c *state.Ctx, f routeForm) element.Node {
	skills := kit.UseQuery(c, func(ctx context.Context) (*skillsv1.ListResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(f.env.Conn()).List(ctx, &skillsv1.ListRequest{Scope: &skillsv1.Scope{Profile: f.profile}})
	}, f.profile)
	known := make([]kit.Choice, 0, len(skills.Value.GetSkills()))
	for _, s := range skills.Value.GetSkills() {
		known = append(known, kit.Choice{Value: s.GetName(), About: s.GetDescription()})
	}
	does := f.choose(kit.T("Each event"), "", func(d *routeDraft) *string { return &d.Does },
		kit.Choice{Value: doAgent, Label: kit.T("Starts the agent")},
		kit.Choice{Value: doSend, Label: kit.T("Sends a message, without the agent")},
		kit.Choice{Value: doJob, Label: kit.T("Runs a scheduled job")})
	fields := kit.T("Put event fields in braces, such as {repository.full_name}. {event_type} is the event's type and {__raw__} is the whole event.")
	deliver := f.pick(kit.T("Deliver to"), kit.T("Places separated by commas. They can include event fields."), "deliver",
		func(d *routeDraft) *string { return &d.Deliver }, func(now, picked string) string { return addTo(now, ",", " ", picked) })
	mirror := f.toggle(kit.T("Join the chat"), kit.T("The message becomes part of the chat that receives it, so a reply can refer to it."),
		func(d *routeDraft) *bool { return &d.Mirror })
	prompt := func(d *routeDraft) *string { return &d.Prompt }
	switch f.draft.Get().Does {
	case doSend:
		return scroll(does, f.lines(kit.T("Message"), fields, 4, prompt), deliver, mirror)
	case doJob:
		jobs := make([]kit.Choice, len(f.listed.GetJobs()))
		for i, j := range f.listed.GetJobs() {
			jobs[i] = kit.Choice{Value: j.GetId(), Label: j.GetName(), About: j.GetSchedule()}
		}
		var job element.Node = kit.Quiet(kit.T("There are no scheduled jobs yet. Create a job in the scheduled jobs view first."))
		if len(jobs) > 0 {
			job = f.choose(kit.T("Job"), kit.T("The result is delivered to the job's usual destination."), func(d *routeDraft) *string { return &d.Job }, jobs...)
		}
		return scroll(does, job, f.lines(kit.T("Message for the job"), fields, 4, prompt))
	}
	return scroll(does,
		f.lines(kit.T("Prompt"), kit.T("Instructions for handling an event. If you leave it empty, the agent receives only the event.")+" "+fields, 4, prompt),
		deliver, mirror,
		f.list(kit.T("Skills"), kit.T("Each run loads these skills."), func(d *routeDraft) *string { return &d.Skills },
			f.offer(kit.T("Skills"), known)))
})

// filter returns the controls for choosing which events count and for grouping events.
func (f routeForm) filter() []element.Node {
	all := []element.Node{
		f.lines(kit.T("Filters"), kit.T("JSON rules that an event has to meet. Leave it empty to accept every event."), 4,
			func(d *routeDraft) *string { return &d.Filters }),
		f.text(kit.T("Script"), kit.T("A file in the profile's scripts folder that drops or changes events."), "",
			func(d *routeDraft) *string { return &d.Script }),
	}
	d := f.draft.Get()
	if d.Does != doAgent {
		return all
	}
	all = append(all, f.text(kit.T("Group by"), kit.T("An event field. Events with the same value become one run. Leave it empty to give each event its own run."),
		"pull_request.number", func(d *routeDraft) *string { return &d.GroupKey }))
	if d.GroupKey != "" {
		all = append(all,
			f.text(kit.T("Quiet time"), kit.T("The number of seconds to wait after a group's last event before the run starts. Leave it empty for the default."), "30",
				func(d *routeDraft) *string { return &d.Quiet }),
			f.text(kit.T("Longest wait"), kit.T("The maximum number of seconds between a group's first event and the start of the run. Leave it empty for the default."), "300",
				func(d *routeDraft) *string { return &d.Most }))
	}
	return all
}

// routeAccess shows the controls for the tools and folders that a run can use.
var routeAccess = component.New(func(c *state.Ctx, f routeForm) element.Node {
	sets := kit.UseQuery(c, func(ctx context.Context) (*toolsv1.ListResponse, error) {
		return toolsv1connect.NewToolServiceClient(f.env.Conn()).List(ctx, &toolsv1.ListRequest{Profile: f.profile})
	}, f.profile)
	if f.draft.Get().Does != doAgent {
		return scroll(kit.Quiet(kit.T("Only a webhook that starts the agent has its own tools and folders.")))
	}
	known := make([]kit.Choice, 0, len(sets.Value.GetSets()))
	for _, s := range sets.Value.GetSets() {
		known = append(known, kit.Choice{Value: s.GetName(), Label: s.GetTitle(), About: s.GetAbout()})
	}
	var tools element.Node
	if f.draft.Get().Restricted {
		tools = f.list(kit.T("Toolsets"), "", func(d *routeDraft) *string { return &d.Toolsets }, f.offer(kit.T("Toolsets"), known))
	}
	return scroll(
		f.toggle(kit.T("Limit the tools"), kit.T("Runs can use only the toolsets below. If the list is empty, runs cannot use any tools."),
			func(d *routeDraft) *bool { return &d.Restricted }),
		tools,
		f.folders(kit.T("May write to"), kit.T("Folders that runs can write to without asking, in addition to their own folders. Anyone who can post an event can use this access."),
			func(d *routeDraft) *string { return &d.WritesTo }),
	)
})
