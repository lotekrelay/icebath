package ground

import (
	"context"
	"slices"
	"strings"
	"time"

	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1/checkpointsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// pruning is a clearing out the person asked for.
type pruning struct {
	confirmed string // The hashes of the projects whose folder is gone that may go, one per line.
	text      string // What goes.
}

// storePage shows how much room the checkpoints of the profile take, clears out old ones after a dry run, and deletes them all.
var storePage = component.View(func(c *state.Ctx) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	ticked := state.UseMemo(c, func() *state.Store[string] { return state.NewStore("") }, state.OnMount)
	confirmed := state.Use(c, ticked)
	status := link.Load(c, func(ctx context.Context, conn link.Conn) (*checkpointsv1.StatusResponse, error) {
		return checkpointsv1connect.NewCheckpointServiceClient(conn).Status(ctx, &checkpointsv1.StatusRequest{Profile: chat.Profile})
	}, chat.Profile)
	trial := useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) (*checkpointsv1.PruneResponse, error) {
		return checkpointsv1connect.NewCheckpointServiceClient(conn).Prune(ctx, &checkpointsv1.PruneRequest{Profile: chat.Profile, Confirmed: strings.Fields(ticked.Get()), DryRun: true})
	}, chat.Profile), confirmed)
	again := func() { ticked.Set(""); status.Reload(); trial.Reload() }
	prune := link.Do(c, link.Act[pruning]{Name: "Clear out checkpoints", Inline: true, Done: func(pruning, link.Outcome) { again() },
		Ask: func(p pruning) *link.Question {
			return &link.Question{Title: "Clear out old checkpoints?", Text: p.text, Yes: "Clear out", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, p pruning) (link.Outcome, error) {
			done, err := checkpointsv1connect.NewCheckpointServiceClient(conn).Prune(ctx, &checkpointsv1.PruneRequest{Profile: chat.Profile, Confirmed: strings.Fields(p.confirmed), RequestId: request()})
			out := link.Did("Freed " + words.Size(float64(done.GetFreed())) + ". " + count(words, int64(len(done.GetDeleted())), "project", "projects") + " cleared out.")
			out.Detail = folders(done.GetDeleted())
			if done.GetErrors() > 0 {
				out.Tone, out.Next = link.Warned, count(words, int64(done.GetErrors()), "deletion", "deletions")+" failed. The log of the server says why."
			}
			return out, err
		}})
	clear := link.Do(c, link.Act[string]{Name: "Delete every checkpoint", Inline: true, Done: func(string, link.Outcome) { again() },
		Ask: func(size string) *link.Question {
			return &link.Question{Title: "Delete every checkpoint?", Text: "All " + size + " of checkpoints of this profile go, for every project. No file can be restored from them afterwards, and this cannot be undone.", Yes: "Delete all", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, _ string) (link.Outcome, error) {
			done, err := checkpointsv1connect.NewCheckpointServiceClient(conn).Clear(ctx, &checkpointsv1.ClearRequest{Profile: chat.Profile, RequestId: request()})
			return link.Did("Freed " + words.Size(float64(done.GetFreed())) + "."), err
		}})
	now, _ := status.Value()
	goes, known := trial.Value()
	out := ui.Do("Clear out old ones", "o", prune, pruning{confirmed, goesText(words, goes)})
	out.Disabled = out.Disabled || !known || trial.Phase() != link.Ready || len(goes.GetDeleted()) == 0 && goes.GetOver() == 0
	all := ui.Do("Delete all", "x", clear, words.Size(float64(now.GetTotalBytes())))
	all.Disabled = all.Disabled || !now.GetExists()
	ui.UseCommands(c, out, all)
	return ui.Page(nil, component.Col(component.Props{FlexShrink: style.Off}, ui.Title("Checkpoint storage"), ui.Quiet("Every project of the profile "+now.GetProfile(), ui.Line)),
		ui.Outcome(prune), ui.Outcome(clear),
		sheet("Checkpoint storage",
			ui.Show(status, func(s *checkpointsv1.StatusResponse) element.Node { return facts(storeFacts(words, s)) }),
			ui.Show(trial, func(p *checkpointsv1.PruneResponse) element.Node { return facts(trialView(words, p, ticked)) })),
		foot(out, all))
})

// storeFacts shows the room the store takes and its projects.
func storeFacts(words *lang.Language, s *checkpointsv1.StatusResponse) element.Node {
	if !s.GetExists() {
		return ui.Quiet("Nothing is stored yet.", ui.Prose)
	}
	size := ui.Fact{Label: "Takes", Value: words.Size(float64(s.GetTotalBytes()))}
	if s.GetFootprint() != "" {
		size.State, size.Notes = ui.Attention, []string{s.GetFootprint()}
	}
	rows := make([]element.Node, len(s.GetProjects()))
	for i, p := range s.GetProjects() {
		mark, note := ui.Plain, ""
		if !p.GetExists() {
			mark, note = ui.Attention, ", its folder is gone"
		}
		rows[i] = component.Row(component.Props{Key: p.GetHash(), Gap: 1, FlexShrink: style.Off}, ui.Mark(mark), component.Col(component.Props{Style: ui.Fill}, component.Text(p.GetWorkdir(), ui.Prose),
			ui.Quiet(count(words, int64(p.GetCommits()), "checkpoint", "checkpoints")+", the last "+words.Ago(time.Since(p.GetTouched().AsTime()))+note, ui.Prose)))
	}
	return element.Fragment(ui.Sheet(size, ui.Fact{Label: "Folder", Value: s.GetBase()}), group("Projects", rows...))
}

// trialView shows what clearing out would delete, and asks about each project whose folder is gone.
func trialView(words *lang.Language, p *checkpointsv1.PruneResponse, ticked *state.Store[string]) element.Node {
	rule := "Clearing out deletes the checkpoints of projects with none saved for " + count(words, int64(p.GetRetentionDays()), "day", "days")
	if p.GetRetentionDays() == 0 {
		rule = "Clearing out keeps projects whatever their age"
	}
	if p.GetMaxSizeMb() > 0 {
		rule += ", and the oldest of the rest until all take at most " + words.Size(float64(p.GetMaxSizeMb())*(1<<20))
	}
	what := goesText(words, p)
	if what == "" {
		what = "Nothing goes right now."
	}
	var asked element.Node
	missing := slices.Clone(p.GetMissing())
	for _, d := range p.GetDeleted() { // A project that is ticked is among those that go, and stays here so it can be unticked.
		if slices.Contains(strings.Fields(ticked.Get()), d.GetHash()) {
			missing = append(missing, d)
		}
	}
	slices.SortFunc(missing, func(a, b *checkpointsv1.Project) int { return strings.Compare(a.GetWorkdir(), b.GetWorkdir()) })
	if len(missing) > 0 {
		boxes := []element.Node{ui.Quiet("A folder also looks gone while its drive, network share or VPN is disconnected. Tick only those that are gone for good.", ui.Prose)}
		for _, m := range missing {
			hash := m.GetHash()
			on := slices.Contains(strings.Fields(ticked.Get()), hash)
			boxes = append(boxes, component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Key: hash, Label: base(m.GetWorkdir()) + ", " + count(words, int64(m.GetCommits()), "checkpoint", "checkpoints")}, Hint: m.GetWorkdir(),
				Value: state.Bind(on, func(on bool) {
					ticked.Update(func(all string) string {
						left := slices.DeleteFunc(strings.Fields(all), func(h string) bool { return h == hash })
						if on {
							left = append(left, hash)
						}
						return strings.Join(left, "\n")
					})
				})}}))
		}
		asked = group("Projects whose folder is gone", boxes...)
	}
	return element.Fragment(group("What clearing out would do", ui.Quiet(rule+". The newest checkpoint of each project left stays.", ui.Prose), component.Text(what, ui.Prose)), asked)
}

// goesText names what a clearing out deletes, empty when nothing goes.
func goesText(words *lang.Language, p *checkpointsv1.PruneResponse) string {
	var lines []string
	if all := p.GetDeleted(); len(all) > 0 {
		lines = append(lines, "Every checkpoint of these goes:", folders(all))
	}
	if p.GetOver() > 0 {
		lines = append(lines, "The store is "+words.Size(float64(p.GetOver()))+" over its limit, so the oldest checkpoints of the other projects go until it fits.")
	}
	return strings.Join(lines, "\n")
}

func folders(all []*checkpointsv1.Project) string {
	names := make([]string, len(all))
	for i, p := range all {
		names[i] = p.GetWorkdir()
	}
	return strings.Join(names, "\n")
}
