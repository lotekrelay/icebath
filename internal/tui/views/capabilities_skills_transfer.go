package views

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

func skillSnapshotPath(path string) string {
	home, _ := os.UserHomeDir()
	path = strings.TrimSpace(path)
	if path == "" {
		return filepath.Join(home, "icebath-skills.json")
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok && home != "" {
		return filepath.Join(home, rest)
	}
	return path
}

func writeSkillSnapshot(path, snapshot string, overwrite bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(snapshot)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// skillTransferDialog exports the installed hub skills and repositories to a file on this computer, or imports them from one.
var skillTransferDialog = component.New(func(c *state.Ctx, p skillDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	run, start, stop := useSkillRun(c, p.Runtime)
	path, setPath := state.UseState(c, skillSnapshotPath(""))
	overwrite, setOverwrite := state.UseState(c, false)
	yes, setYes := state.UseState(c, false)
	force, setForce := state.UseState(c, false)
	summary, setSummary := state.UseState(c, "")
	failed, setFailed := state.UseState(c, false)
	pending, setPending := state.UseState[[]*skillsv1.Pending](c, nil)
	names, setNames := state.UseState(c, map[string]string{})
	heldRef := state.UseRef[[]string](c, nil)
	importing := p.Dlg.Kind == skillDialogImport

	hold := func(list []*skillsv1.Pending) {
		var ids []string
		for _, pd := range list {
			if pd.GetId() != "" {
				ids = append(ids, pd.GetId())
			}
		}
		heldRef.Current = ids
		setPending(list)
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() {
			for _, id := range heldRef.Current {
				discardStagedSkill(p.skillsPanelProps, id)
			}
		}
	}, state.OnMount)

	transfer := func() {
		if run.Busy {
			return
		}
		file := skillSnapshotPath(path)
		setSummary("")
		setFailed(false)
		start(func(ctx context.Context, svcs *rt.Services, onLine func(*skillsv1.Line)) error {
			if !importing {
				resp, err := svcs.Skills.Export(ctx, &skillsv1.ExportRequest{Scope: p.scope()})
				if err != nil {
					return err
				}
				if err := writeSkillSnapshot(file, resp.GetSnapshot(), overwrite); err != nil {
					return err
				}
				setSummary(fmt.Sprintf("Exported %s and %s to %s", skillCount(int(resp.GetSkills()), "skill"), skillRepoCount(int(resp.GetTaps())), file))
				return nil
			}
			snapshot, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			stream, err := svcs.Skills.Import(ctx, &skillsv1.ImportRequest{Scope: p.scope(), Snapshot: string(snapshot), Force: force, Yes: yes})
			if err != nil {
				return err
			}
			resp, err := readSkillStream(stream, onLine)
			p.changed()
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				for _, pd := range resp.GetPending() {
					discardStagedSkill(p.skillsPanelProps, pd.GetId())
				}
				return ctx.Err()
			}
			hold(resp.GetPending())
			msg := fmt.Sprintf("Installed %s · added %s", skillCount(int(resp.GetInstalled()), "skill"), skillRepoCount(int(resp.GetTaps())))
			if n := len(resp.GetPending()); n > 0 {
				msg += fmt.Sprintf(" · %d to review", n)
			}
			if len(resp.GetFailed()) > 0 {
				msg += " · failed: " + strings.Join(resp.GetFailed(), ", ")
			}
			setFailed(!resp.GetOk())
			setSummary(msg)
			return nil
		})
	}

	begin := func() {
		if !importing || !force {
			transfer()
			return
		}
		p.OnConfirm(&capConfirmAction{
			ID:      "skill-transfer-force-confirm",
			Title:   "Ignore scan warnings?",
			Message: "Skills with risky patterns are installed without review. The agent follows their instructions and can run their scripts.",
			Label:   "Import",
			Run:     transfer,
		})
	}

	commit := func(pd *skillsv1.Pending) {
		if run.Busy {
			return
		}
		rest := slices.DeleteFunc(slices.Clone(pending), func(o *skillsv1.Pending) bool { return o == pd })
		setSummary("")
		setFailed(false)
		if pd.GetId() == "" {
			name := strings.TrimSpace(names[pd.GetUrl()])
			if name == "" {
				return
			}
			start(func(ctx context.Context, svcs *rt.Services, onLine func(*skillsv1.Line)) error {
				stream, err := svcs.Skills.Stage(ctx, &skillsv1.StageRequest{Scope: p.scope(), Identifier: pd.GetUrl(), Name: name})
				if err != nil {
					return err
				}
				resp, err := readSkillStream(stream, onLine)
				if err != nil {
					return err
				}
				if ctx.Err() != nil {
					discardStagedSkill(p.skillsPanelProps, resp.GetPending().GetId())
					return ctx.Err()
				}
				switch resp.GetOutcome() {
				case skillsv1.Outcome_OUTCOME_STAGED:
					hold(append(rest, resp.GetPending()))
				case skillsv1.Outcome_OUTCOME_INSTALLED:
					hold(rest)
					p.changed()
				default:
					setFailed(true)
					setSummary(name + " was not installed")
				}
				return nil
			})
			return
		}
		hold(rest)
		start(func(ctx context.Context, svcs *rt.Services, onLine func(*skillsv1.Line)) error {
			stream, err := svcs.Skills.Commit(ctx, &skillsv1.CommitRequest{Scope: p.scope(), Id: pd.GetId(), Category: pd.GetCategory()})
			if err != nil {
				return err
			}
			resp, err := readSkillStream(stream, onLine)
			if err != nil {
				return err
			}
			p.changed()
			if resp.GetOutcome() != skillsv1.Outcome_OUTCOME_INSTALLED {
				setFailed(true)
				setSummary(pd.GetName() + " was not installed")
				return nil
			}
			setSummary("Installed " + pd.GetName())
			return nil
		})
	}

	title, prompt, action, busy := "Export skills", "Save to", "Export", "Exporting..."
	if importing {
		title, prompt, action, busy = "Import skills", "Local file path", "Import", "Installing skills..."
	}
	done := run.Done && run.Err == ""
	var body []element.Node
	if !done && len(pending) == 0 {
		body = append(body, skillField(t, "skill-transfer-path", prompt, skillSnapshotPath(""), path, true, run.Busy, setPath, begin))
		if importing {
			body = append(body,
				skillSwitchRow(t, "skill-transfer-yes", "Install without review", yes, run.Busy, setYes),
				skillSwitchRow(t, "skill-transfer-force", "Ignore scan warnings", force, run.Busy, setForce),
			)
		} else {
			body = append(body, skillSwitchRow(t, "skill-transfer-overwrite", "Overwrite existing file", overwrite, run.Busy, setOverwrite))
		}
	}
	body = append(body, renderSkillLog(t, run, busy)...)
	if done && summary != "" {
		tone := style.Success
		if failed {
			tone = style.Danger
		}
		body = append(body, renderSkillBanner(t, tone, summary))
	}
	if !run.Busy {
		for i, pd := range pending {
			item := pd
			install := kit.SecondaryBtn(fmt.Sprintf("skill-transfer-install-%d", i), "Install", style.Primary, func() { commit(item) })
			if item.GetId() == "" {
				body = append(body, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						skillField(t, fmt.Sprintf("skill-transfer-name-%d", i), "Name for "+item.GetUrl(), "my-skill", names[item.GetUrl()], false, false, func(v string) {
							next := map[string]string{item.GetUrl(): v}
							for k, old := range names {
								if k != item.GetUrl() {
									next[k] = old
								}
							}
							setNames(next)
						}, func() { commit(item) }),
					),
					install,
				))
				continue
			}
			var descParts []string
			if item.GetCategory() != "" {
				descParts = append(descParts, "Category: "+item.GetCategory())
			}
			if item.GetUrl() != "" {
				descParts = append(descParts, item.GetUrl())
			}
			if !item.GetOfficial() {
				descParts = append(descParts, "Third-party skill — review log before installing")
			}
			body = append(body, kit.ListRow(t, item.GetName(), item.GetSource(), strings.Join(descParts, " · "),
				kit.SecondaryBtn(fmt.Sprintf("skill-transfer-discard-%d", i), "Discard", style.ToneAuto, func() {
					discardStagedSkill(p.skillsPanelProps, item.GetId())
					hold(slices.DeleteFunc(slices.Clone(pending), func(o *skillsv1.Pending) bool { return o == item }))
				}),
				install,
			))
		}
	}

	var actions []element.Node
	switch {
	case run.Busy:
		actions = append(actions, kit.SecondaryBtn("skill-transfer-stop", "Stop", style.Danger, stop))
	case len(pending) > 0:
		actions = append(actions, kit.SecondaryBtn("skill-transfer-done", "Discard remaining", style.ToneAuto, p.close))
	case done:
		actions = append(actions, kit.PrimaryBtn("skill-transfer-done", "Done", style.Primary, p.close))
	default:
		actions = append(actions,
			kit.SecondaryBtn("skill-transfer-close", "Cancel", style.ToneAuto, p.close),
			kit.PrimaryBtn("skill-transfer-start", action, style.Primary, begin),
		)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "skill-transfer-dialog",
		Title:    title,
		MaxWidth: 76,
		OnClose:  p.close,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

func skillRepoCount(n int) string {
	if n == 1 {
		return "1 repository"
	}
	return fmt.Sprintf("%d repositories", n)
}
