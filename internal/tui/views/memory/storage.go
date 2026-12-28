package memory

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// storageTab shows how much space a profile's checkpoints use and which projects they belong to. An empty profile means the window's
// profile.
var storageTab = component.New(func(c *state.Ctx, profile string) element.Node {
	env := kit.Use(c)
	stored := kit.UseQuery(c, func(ctx context.Context) (*checkpointsv1.StatusResponse, error) {
		return checkpoints(env).Status(ctx, &checkpointsv1.StatusRequest{Profile: profile})
	}, profile)
	return kit.Load(stored, func(r *checkpointsv1.StatusResponse) element.Node {
		points := 0
		for _, p := range r.GetProjects() {
			points += int(p.GetCommits())
		}
		var full element.Node
		if r.GetFootprint() != "" {
			full = kit.Banner(style.Warning, r.GetFootprint())
		}
		empty := len(r.GetProjects()) == 0 && r.GetTotalBytes() == 0
		return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Storage"), Actions: []kit.Action{
			{Label: kit.T("Clean up"), Key: "p", Primary: true, Disabled: empty, Do: func() { askPrune(env, profile, stored.Reload) }},
			{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, atProfile(profile, checkpointSettings)) }},
			{Label: kit.T("Reload"), Key: "r", Do: stored.Reload},
			{Label: kit.T("Delete all"), Key: "x", Tone: style.Danger, Disabled: empty,
				Confirm: kit.T("Delete every checkpoint in the profile %s (%s in %s)? Your files do not change, but you cannot restore earlier versions.",
					r.GetProfile(), kit.N(points, "%d checkpoint", "%d checkpoints", points),
					kit.N(len(r.GetProjects()), "%d project", "%d projects", len(r.GetProjects()))),
				Run: func(ctx context.Context) error {
					answer, err := checkpoints(env).Clear(ctx, &checkpointsv1.ClearRequest{Profile: profile, RequestId: uuid.NewString()})
					if err == nil {
						told(env, kit.T("The checkpoints were deleted"), kit.T("This freed %s.", kit.Size(float64(answer.GetFreed()))))
						stored.Reload()
					}
					return err
				}},
		}},
			full,
			kit.Facts(
				kit.Fact{Label: kit.T("Profile"), Value: r.GetProfile()},
				kit.Fact{Label: kit.T("Space"), Value: space(r)},
				kit.Fact{Label: kit.T("Folder"), Value: r.GetBase()},
			),
			kit.Table(kit.TableProps[*checkpointsv1.Project]{
				Label: kit.T("Projects"), Items: r.GetProjects(), Key: (*checkpointsv1.Project).GetHash,
				Empty: kit.T("No checkpoints are stored for this profile."),
				Columns: []kit.Column[*checkpointsv1.Project]{
					{Title: kit.T("Project"), Width: style.Fr(1), Text: folderOf},
					{Title: kit.T("Folder"), Width: 9, Text: func(p *checkpointsv1.Project) string {
						if p.GetExists() {
							return kit.T("Found")
						}
						return kit.T("Missing")
					}, Tone: func(p *checkpointsv1.Project) style.Tone {
						if p.GetExists() {
							return style.Neutral
						}
						return style.Warning
					}},
					{Title: kit.T("Saved"), Width: 8, Align: style.End, Text: func(p *checkpointsv1.Project) string { return kit.Number(p.GetCommits()) }},
					{Title: kit.T("First"), Width: 17, Quiet: true, Text: func(p *checkpointsv1.Project) string { return short(p.GetCreated()) }},
					{Title: kit.T("Last"), Width: 17, Quiet: true, Text: func(p *checkpointsv1.Project) string { return short(p.GetTouched()) }},
				},
				Actions: func(p *checkpointsv1.Project) []kit.Action {
					return []kit.Action{{Label: kit.T("Delete checkpoints"), Key: "d", Tone: style.Danger, Hidden: p.GetExists(),
						Confirm: kit.T("Delete the checkpoints for %s? Its folder is missing, but it may only be on a disconnected drive or network share.",
							folderOf(p)),
						Run: func(ctx context.Context) error {
							return forget(ctx, env, profile, p, stored.Reload)
						}}}
				},
			}),
		)
	})
})

// atProfile returns the argument that opens a view for a profile. If the profile is empty, it returns arg unchanged.
func atProfile(profile, arg string) string {
	if profile == "" {
		return arg
	}
	return "@" + profile + " " + arg
}

// space describes how much space the checkpoints use.
func space(r *checkpointsv1.StatusResponse) string {
	if !r.GetExists() {
		return kit.T("Nothing is stored yet")
	}
	total, store := kit.Size(float64(r.GetTotalBytes())), kit.Size(float64(r.GetStoreBytes()))
	if total == store {
		return total
	}
	return kit.T("%s, including %s for the checkpoints in use", total, store)
}

// folderOf returns a project's folder.
func folderOf(p *checkpointsv1.Project) string {
	return kit.Or(p.GetWorkdir(), kit.T("An unknown folder"))
}

// prune cleans up the checkpoints and shows the result in a toast.
func prune(ctx context.Context, env *kit.Env, request *checkpointsv1.PruneRequest, done func()) error {
	request.RequestId = uuid.NewString()
	r, err := checkpoints(env).Prune(ctx, request)
	if err != nil {
		return err
	}
	done()
	n := len(r.GetDeleted())
	said := kit.T("Deleted the checkpoints for %s out of %s checked, which freed %s.", kit.N(n, "%d project", "%d projects", n),
		kit.Number(r.GetScanned()), kit.Size(float64(r.GetFreed())))
	tone := style.Success
	if r.GetErrors() > 0 {
		tone = style.Warning
		said += " " + kit.N(r.GetErrors(), "%d could not be deleted. See the server log for the reason.",
			"%d could not be deleted. See the server log for the reason.", r.GetErrors())
	}
	env.Notify(tone, kit.T("The checkpoints were cleaned up"), said)
	return nil
}

// forget deletes the checkpoints for a single project with a missing folder. Without an age and a size limit, a cleanup only deletes the
// confirmed projects. The server keeps the checkpoints if the folder may be on a disconnected drive.
func forget(ctx context.Context, env *kit.Env, profile string, p *checkpointsv1.Project, done func()) error {
	none := int32(0)
	r, err := checkpoints(env).Prune(ctx, &checkpointsv1.PruneRequest{
		Profile: profile, Confirmed: []string{p.GetHash()}, RetentionDays: &none, MaxSizeMb: &none, RequestId: uuid.NewString(),
	})
	if err != nil {
		return err
	}
	done()
	if len(r.GetDeleted()) == 0 {
		env.Notify(style.Warning, kit.T("The checkpoints were kept"),
			kit.T("%s may be on a disconnected drive, so the server keeps its checkpoints. \"Clean up\" deletes them once they are old enough.", folderOf(p)))
		return nil
	}
	told(env, kit.T("The checkpoints were deleted"), kit.T("This freed %s.", kit.Size(float64(r.GetFreed()))))
	return nil
}

// askPrune opens a dialog that asks for the cleanup rules.
func askPrune(env *kit.Env, profile string, done func()) {
	env.Dialog(kit.Dialog{Title: kit.T("Clean up the checkpoints"), Width: 84, Body: func(shut func()) element.Node {
		return pruneForm(pruneProps{profile: profile, shut: shut, done: done})
	}})
}

// pruneProps are the props of pruneForm.
type pruneProps struct {
	profile string
	shut    func()
	done    func()
}

// pruning is the user's input for a cleanup.
type pruning struct {
	days, size string
	confirmed  []string // Hashes for the selected projects with missing folders
}

// request returns the cleanup request for the server. An empty field means the profile's setting.
func (p pruning) request(profile string) (*checkpointsv1.PruneRequest, error) {
	request := &checkpointsv1.PruneRequest{Profile: profile, Confirmed: p.confirmed}
	for _, field := range []struct {
		text string
		into **int32
	}{{p.days, &request.RetentionDays}, {p.size, &request.MaxSizeMb}} {
		text := strings.TrimSpace(field.text)
		if text == "" {
			continue
		}
		n, err := strconv.ParseInt(text, 10, 32)
		if err != nil || n < 0 {
			return nil, errors.New(kit.T("Enter a whole number, or leave the field empty to use the settings."))
		}
		value := int32(n)
		*field.into = &value
	}
	return request, nil
}

// pruneForm asks for the cleanup rules and previews what they would delete. It also asks which projects with missing folders to delete.
var pruneForm = component.New(func(c *state.Ctx, props pruneProps) element.Node {
	env := kit.Use(c)
	draft := state.UseMemo(c, func() *state.Store[pruning] { return state.NewStore(pruning{}) }, state.OnMount)
	now := state.Use(c, draft)
	sent := useSending(c)
	preview := kit.UseQuery(c, func(ctx context.Context) (*checkpointsv1.PruneResponse, error) {
		request, err := draft.Get().request(props.profile)
		if err != nil {
			return nil, err
		}
		request.DryRun = true
		return checkpoints(env).Prune(ctx, request)
	})
	useReload(c, preview.Reload, state.UseDebounce(c, now.days, typing), state.UseDebounce(c, now.size, typing), strings.Join(now.confirmed, " "))
	field := func(label, hint, unit, value string, first bool, set func(p *pruning, next string)) element.Node {
		return component.Input(component.InputProps{Suffix: unit, TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: label, AutoFocus: first, Style: style.Style{FlexGrow: 1, FlexBasis: style.Zero}}, Hint: hint,
				Value: state.Bind(value, func(next string) {
					draft.Update(func(p pruning) pruning { set(&p, next); return p })
				}),
			},
			Placeholder: kit.T("From the settings"),
		}})
	}

	r := preview.Value
	// The server moves selected projects with missing folders to the deleted list. They stay in this list so that the user can deselect them.
	var missing []element.Node
	for _, p := range slices.Concat(r.GetMissing(), r.GetDeleted()) {
		hash := p.GetHash()
		on := slices.Contains(now.confirmed, hash)
		if p.GetExists() || !on && !slices.Contains(r.GetMissing(), p) {
			continue
		}
		missing = append(missing, component.Checkbox(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Key: hash, Label: kit.T("%s, %s", folderOf(p), kit.N(p.GetCommits(), "%d checkpoint", "%d checkpoints", p.GetCommits()))},
			Value: state.Bind(on, func(next bool) {
				draft.Update(func(d pruning) pruning {
					d.confirmed = slices.DeleteFunc(slices.Clone(d.confirmed), func(h string) bool { return h == hash })
					if next {
						d.confirmed = append(d.confirmed, hash)
					}
					return d
				})
			}),
		}}))
	}
	var said, ask element.Node
	switch {
	case preview.Err != nil:
		said = kit.Banner(style.Danger, kit.Said(preview.Err))
	case r == nil:
		said = kit.Loading(kit.T("Looking at the checkpoints"))
	default:
		said = pruneText(r)
	}
	if len(missing) > 0 {
		ask = kit.Section(kit.T("Projects with missing folders"),
			kit.Quiet(kit.T("A folder can also be missing because a drive or a network share is disconnected. Select the projects to delete checkpoints for.")),
			component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: 6}}},
				component.Col(component.Props{}, missing...)))
	}
	return component.Col(component.Props{Gap: 1},
		component.Row(component.Props{Gap: 2},
			field(kit.T("Delete projects unused for"), kit.T("Enter 0 for no age limit."), kit.T("days"), now.days, true,
				func(p *pruning, next string) { p.days = next }),
			field(kit.T("Keep at most"), kit.T("Enter 0 for no limit."), "MB", now.size, false, func(p *pruning, next string) { p.size = next }),
		),
		component.Col(component.Props{Key: "said"}, said),
		component.Col(component.Props{Key: "missing"}, ask),
		sent.footer(
			kit.Action{Label: kit.T("Cancel"), Do: props.shut},
			kit.Action{Label: kit.T("Clean up"), Tone: style.Danger, Primary: true, Disabled: preview.Err != nil || r == nil, Do: func() {
				sent.run(func(ctx context.Context) error {
					request, err := draft.Get().request(props.profile)
					if err == nil {
						err = prune(ctx, env, request, props.done)
					}
					if err == nil {
						props.shut()
					}
					return err
				})
			}},
		),
	)
})

// pruneText describes what a cleanup would delete.
func pruneText(r *checkpointsv1.PruneResponse) element.Node {
	age, limit := kit.T("projects are kept regardless of age"), kit.T("there is no size limit")
	if days := r.GetRetentionDays(); days > 0 {
		age = kit.N(days, "projects unused for %d day are deleted", "projects unused for %d days are deleted", days)
	}
	if size := r.GetMaxSizeMb(); size > 0 {
		limit = kit.T("the checkpoints can use up to %s MB", kit.Number(size))
	}
	lines := []element.Node{kit.Quiet(kit.T("With these rules, %s, and %s. Every remaining project keeps its newest checkpoint.", age, limit))}
	n := len(r.GetDeleted())
	if n == 0 && r.GetOver() == 0 {
		return component.Col(component.Props{}, append(lines, kit.Toned(kit.T("Nothing would be deleted."), style.Success))...)
	}
	if n > 0 {
		names := make([]string, n)
		for i, p := range r.GetDeleted() {
			names[i] = folderOf(p)
		}
		lines = append(lines, kit.Toned(kit.N(n, "Checkpoints for %d project will be deleted: %s", "Checkpoints for %d projects will be deleted: %s", n,
			strings.Join(names, ", ")), style.Danger))
	}
	if r.GetOver() > 0 {
		lines = append(lines, kit.Toned(kit.T("This deletes the oldest checkpoints to free %s.", kit.Size(float64(r.GetOver()))), style.Danger))
	}
	return component.Col(component.Props{}, lines...)
}
