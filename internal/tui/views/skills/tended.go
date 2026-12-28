package skills

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"

	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// tendedProps are the props of tendedTab.
type tendedProps struct {
	state *curatorv1.StateResponse
	ref   string // Skill to select first
}

// tendedTab lists the skills with their curator status.
var tendedTab = component.New(func(c *state.Ctx, props tendedProps) element.Node {
	env := kit.Use(c)
	r := props.state
	selected, _ := useRow(c, r.GetSkills(), (*curatorv1.Skill).GetName, props.ref)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Archive unused"), Key: "n", Do: func() { prune(env, r.GetArchiveAfter()) }},
		{Label: kit.T("Delete old archived"), Key: "o", Tone: style.Danger, Do: func() { purge(env, r.GetArchiveTtl()) }},
		{Label: kit.T("About locks"), Key: "h", Hidden: r.GetLockHold() == nil, Do: func() { env.Show(kit.T("About locks"), lockHold(r.GetLockHold())) }},
	}},
		component.Responsive(component.Props{Key: "tended", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*curatorv1.Skill]{
				{Title: kit.T("State"), Width: 9, Text: func(s *curatorv1.Skill) string { return first(stateWords(s.GetState())) },
					Tone: func(s *curatorv1.Skill) style.Tone { return second(stateWords(s.GetState())) }},
				{Title: kit.T("Skill"), Width: style.Fr(2), Text: (*curatorv1.Skill).GetName},
				{Title: kit.T("Made by"), Width: 13, Quiet: true, Text: func(s *curatorv1.Skill) string { return makerWords(s.GetProvenance()) }},
				{Title: kit.T("Used"), Width: 7, Align: style.End, Text: func(s *curatorv1.Skill) string { return kit.Number(s.GetUses()) }},
				{Title: kit.T("Marks"), Width: style.Fr(1), Text: tendedMarks},
			}
			if size.W >= 90 {
				columns = append(columns, kit.Column[*curatorv1.Skill]{Title: kit.T("Last used"), Width: 18, Quiet: true,
					Text: func(s *curatorv1.Skill) string { return kit.Short(local(s.GetLastActive())) }})
			}
			return kit.Table(kit.TableProps[*curatorv1.Skill]{
				Label: kit.T("Skills in the curator"), Items: r.GetSkills(), Key: (*curatorv1.Skill).GetName, Selected: selected, Filter: true,
				Empty: kit.T("This profile has no skills."), Columns: columns,
				OnOpen:  func(s *curatorv1.Skill) { env.Push(s.GetName(), tendedPage(s.GetName())) },
				Actions: func(s *curatorv1.Skill) []kit.Action { return tendedActions(env, s) },
			})
		}))
})

// tendedActions returns the curator's actions for a skill.
func tendedActions(env *kit.Env, s *curatorv1.Skill) []kit.Action {
	name, archived := s.GetName(), s.GetState() == "archived"
	request := func() *curatorv1.SkillRequest {
		return &curatorv1.SkillRequest{Name: name, RequestId: uuid.NewString()}
	}
	pin, lock := kit.T("Pin"), kit.T("Lock")
	if s.GetPinned() {
		pin = kit.T("Unpin")
	}
	if s.GetLocked() {
		lock = kit.T("Unlock")
	}
	return []kit.Action{
		{Label: pin, Key: "i", Hidden: !s.GetEligible(), Run: func(ctx context.Context) error { return pinned(ctx, env, name, !s.GetPinned()) }},
		{Label: lock, Key: "l", Run: func(ctx context.Context) error { return locked(ctx, env, name, !s.GetLocked()) }},
		{Label: kit.T("Let the curator manage it"), Key: "a", Hidden: s.GetTended() || !s.GetEligible() || archived,
			Confirm: kit.T("Let the curator manage %s? It then counts as an agent skill and is archived when it goes unused.", name),
			Run:     func(ctx context.Context) error { return done(env, name)(curating(env).Adopt(ctx, request())) }},
		{Label: kit.T("Archive"), Key: "d", Tone: style.Danger, Hidden: !s.GetEligible() || archived,
			Confirm: kit.T("Archive %s? The agent can no longer load it until you restore it.", name),
			Run:     func(ctx context.Context) error { return done(env, name)(curating(env).Archive(ctx, request())) }},
		{Label: kit.T("Restore"), Key: "u", Primary: true, Hidden: !archived,
			Run: func(ctx context.Context) error { return done(env, name)(curating(env).Restore(ctx, request())) }},
	}
}

// tendedPage shows a skill's curator status and its change history.
var tendedPage = component.New(func(c *state.Ctx, name string) element.Node {
	env := kit.Use(c)
	now := useAsk(c, func(ctx context.Context) (*curatorv1.StateResponse, error) {
		return curating(env).State(ctx, &curatorv1.StateRequest{})
	})
	return kit.Load(now, func(r *curatorv1.StateResponse) element.Node {
		var s *curatorv1.Skill
		for _, k := range r.GetSkills() {
			if k.GetName() == name {
				s = k
			}
		}
		if s == nil {
			return kit.Empty(kit.T("The skill %s no longer exists.", name))
		}
		words, tone := stateWords(s.GetState())
		tended := kit.T("The curator does not manage this skill.")
		if s.GetTended() {
			tended = kit.T("The curator manages this skill.")
		}
		actions := append(tendedActions(env, s), kit.Action{Label: kit.T("Read"), Key: "v", Hidden: s.GetState() == "archived",
			Do: func() { env.Push(name, pushedSkill(name)) }})
		return kit.Body(kit.BodyProps{Group: kit.T("This skill"), Actions: actions},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(name), kit.Badge(words, tone), kit.Badge(tendedMarks(s), style.Warning)),
			kit.Facts(
				kit.Fact{Label: kit.T("Description"), Value: s.GetDescription()},
				kit.Fact{Label: kit.T("Curator"), Value: tended},
				kit.Fact{Label: kit.T("Made by"), Value: makerWords(s.GetProvenance())},
				kit.Fact{Label: kit.T("Needed"), Value: neededWords(s)},
				kit.Fact{Label: kit.T("Used"), Value: kit.T("%s times, read %s times, changed %s times", kit.Number(s.GetUses()),
					kit.Number(s.GetViews()), kit.Number(s.GetPatches()))},
				kit.Fact{Label: kit.T("Last used"), Value: when(s.GetLastActive())},
			),
			component.Col(component.Props{Key: "ledger", Style: kit.Fill}, ledgerTab(ledgerProps{logged: r.GetLogged(), skill: name})),
		)
	})
})

// neededWords explains why a skill is needed, or returns an empty string if it is not.
func neededWords(s *curatorv1.Skill) string {
	if s.GetNeeded() {
		return kit.T("A scheduled job, a bundle or a setting uses it, so it is not archived.")
	}
	return ""
}

// stateWords returns a skill's state, and its tone.
func stateWords(s string) (string, style.Tone) {
	switch s {
	case "", "active":
		return kit.T("In use"), style.Success
	case "stale":
		return kit.T("Unused"), style.Warning
	case "archived":
		return kit.T("Archived"), style.Neutral
	}
	return kit.Humanize(s), style.Neutral
}

// makerWords returns who made a skill or where it comes from.
func makerWords(provenance string) string {
	switch provenance {
	case "agent":
		return kit.T("The agent")
	case "learn":
		return kit.T("Learning")
	case "local":
		return kit.T("You")
	case "bundled":
		return "icebath"
	case "hub":
		return kit.T("The hub")
	case "external":
		return kit.T("Other folder")
	}
	return kit.Humanize(provenance)
}

// tendedMarks lists the properties that matter to the curator, in a few words.
func tendedMarks(s *curatorv1.Skill) string {
	var all []string
	for _, m := range []struct {
		on   bool
		word string
	}{
		{s.GetTended(), kit.T("Managed")}, {s.GetPinned(), kit.T("Pinned")}, {s.GetLocked(), kit.T("Locked")},
		{s.GetNeeded(), kit.T("Needed")},
	} {
		if m.on {
			all = append(all, m.word)
		}
	}
	return names(all)
}

// lockHold explains how locked skills are protected from the agent's commands.
func lockHold(h *curatorv1.LockHold) element.Node {
	tone := style.Warning
	if h.GetEnforced() {
		tone = style.Success
	}
	return component.Col(component.Props{Gap: 1},
		component.Text(kit.T("The agent's own tools never change a locked skill. The following applies to the commands it runs.")),
		kit.Banner(tone, h.GetText()),
		kit.Facts(
			kit.Fact{Label: kit.T("Limits"), Value: strings.Join(h.GetLimits(), "\n")},
			kit.Fact{Label: kit.T("Why"), Value: h.GetWhy()},
		))
}

// cleaning is a way to clear out skills by age: archiving unused skills, or deleting archived skills for good.
type cleaning struct {
	title string
	label string // Label for the age field
	hint  string
	days  int32  // Initial age
	about string // Text above the list of skills
	what  string // Planned change for each skill
	ask   string // Confirmation question
	call  func(context.Context, *curatorv1.PruneRequest) (*curatorv1.PruneResponse, error)
}

// clean asks for an age, shows the older skills, and clears them out after a confirmation.
func clean(env *kit.Env, way cleaning) {
	value := ""
	if way.days > 0 {
		value = strconv.Itoa(int(way.days))
	}
	env.Prompt(kit.Prompt{
		Title: way.title, Label: way.label, Hint: way.hint, Value: value, Yes: kit.T("Show skills"),
		Submit: func(ctx context.Context, typed string) error {
			days, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 32)
			if err != nil || days < 1 {
				return errors.New(kit.T("Enter a number of days, such as 30."))
			}
			dry, err := way.call(ctx, &curatorv1.PruneRequest{Days: int32(days), DryRun: true, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			if len(dry.GetNames()) == 0 {
				env.Notify(style.Success, way.title, dry.GetMessage())
				return nil
			}
			fates := make([]fate, len(dry.GetNames()))
			for i, name := range dry.GetNames() {
				fates[i] = fate{name: name, what: way.what, tone: style.Danger}
			}
			env.Push(way.title, fatesPage(fatesProps{about: way.about, fates: fates, action: kit.Action{
				Label: way.title, Key: "d", Tone: style.Danger, Primary: true, Confirm: way.ask,
				Run: func(ctx context.Context) error {
					r, err := way.call(ctx, &curatorv1.PruneRequest{Days: int32(days), RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					touch()
					env.Back()
					env.Notify(style.Success, way.title, r.GetMessage())
					return nil
				},
			}}))
			return nil
		},
	})
}

// prune archives the skills that have been unused for a number of days.
func prune(env *kit.Env, days int32) {
	clean(env, cleaning{
		title: kit.T("Archive unused skills"), label: kit.T("Days without use"), days: days,
		hint:  kit.T("Applies only to skills the curator manages. You see the list before anything changes."),
		about: kit.T("These skills have been unused for that long. Nothing has changed yet."), what: kit.T("Archived"),
		ask:  kit.T("Archive the listed skills? The agent can no longer load them until you restore them."),
		call: curating(env).Prune,
	})
}

// purge deletes the skills that were archived a number of days ago.
func purge(env *kit.Env, days int32) {
	clean(env, cleaning{
		title: kit.T("Delete archived skills"), label: kit.T("Days since archived"), days: days,
		hint:  kit.T("Archived skills are deleted for good. You see the list before anything changes."),
		about: kit.T("These skills were archived that long ago. Nothing has changed yet."), what: kit.T("Deleted"),
		ask:  kit.T("Delete the listed skills for good?"),
		call: curating(env).Purge,
	})
}
