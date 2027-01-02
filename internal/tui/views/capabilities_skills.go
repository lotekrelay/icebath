package views

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const skillsHubPageSize = 20

// skillsPanelProps configures the tabs and dialogs of the Skills section.
type skillsPanelProps struct {
	Runtime   *rt.Runtime
	List      *skillsv1.ListResponse
	Writes    []*skillsv1.Waiting
	Checks    map[string]string
	OnChecks  func(map[string]string)
	OnOpen    func(skillDialog)
	OnConfirm func(*capConfirmAction)
	OnReload  func()
	OnNotice  func(string)
}

func (p skillsPanelProps) scope() *skillsv1.Scope {
	return &skillsv1.Scope{Directory: p.Runtime.CWD()}
}

func (p skillsPanelProps) notice(msg string) {
	if msg = strings.TrimSpace(msg); msg != "" && p.OnNotice != nil {
		p.OnNotice(msg)
	}
}

// run calls fn in the background and shows the message it returns, or its error.
func (p skillsPanelProps) run(timeout time.Duration, fn func(context.Context, *rt.Services) (string, error)) {
	svcs := p.Runtime.Services()
	if svcs == nil || svcs.Skills == nil {
		p.notice("Disconnected from server")
		return
	}
	go func() {
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), timeout)
		defer cancel()
		msg, err := fn(bg, svcs)
		if err != nil {
			p.notice(rt.DescribeError(err).Message)
			return
		}
		p.notice(msg)
	}()
}

// changed reloads the skill list and the slash commands that come from skills and bundles.
func (p skillsPanelProps) changed() {
	p.OnReload()
	p.Runtime.RefreshSlashCommands()
}

func skillCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// readSkillStream reads a skill operation stream to its final message, passing each log line to onLine.
func readSkillStream[M interface {
	GetLine() *skillsv1.Line
	GetDone() bool
}](s interface {
	Receive() (M, error)
	Close() error
}, onLine func(*skillsv1.Line)) (M, error) {
	defer s.Close()
	for {
		msg, err := s.Receive()
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			return msg, err
		}
		if l := msg.GetLine(); l != nil {
			onLine(l)
		}
		if msg.GetDone() {
			return msg, nil
		}
	}
}

func skillRowMeta(sk *skillsv1.Skill, checks map[string]string) string {
	var parts []string
	if sk.GetModified() {
		parts = append(parts, "modified")
	}
	switch checks[sk.GetName()] {
	case "update_available":
		parts = append(parts, "update available")
	case "unavailable":
		parts = append(parts, "source unavailable")
	case "orphaned":
		parts = append(parts, "folder missing")
	case "invalid_install":
		parts = append(parts, "invalid install")
	}
	return strings.Join(parts, " · ")
}

func renderSkillsHeadActions(p skillsPanelProps, tab string) []element.Node {
	switch tab {
	case "bundles":
		return []element.Node{kit.PrimaryBtn("skills-bundle-new", "New bundle", style.Primary, func() {
			p.OnOpen(skillDialog{Kind: skillDialogBundle})
		})}
	case "sources":
		return []element.Node{
			kit.SecondaryBtn("skills-import", "Import", style.ToneAuto, func() { p.OnOpen(skillDialog{Kind: skillDialogImport}) }),
			kit.SecondaryBtn("skills-export", "Export", style.ToneAuto, func() { p.OnOpen(skillDialog{Kind: skillDialogExport}) }),
		}
	}

	check := func() {
		p.notice("Checking for skill updates...")
		p.run(2*time.Minute, func(bg context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Skills.Check(bg, &skillsv1.CheckRequest{Scope: p.scope()})
			if err != nil {
				return "", err
			}
			checks := map[string]string{}
			updates, failed := 0, 0
			for _, s := range resp.GetSkills() {
				checks[s.GetName()] = s.GetStatus()
				if s.GetStatus() == "update_available" {
					updates++
				} else if s.GetStatus() != "up_to_date" {
					failed++
				}
			}
			p.OnChecks(checks)
			if len(checks) == 0 {
				return "No hub skills installed", nil
			}
			msg := "All hub skills are up to date"
			if updates > 0 {
				msg = skillCount(updates, "skill update") + " available"
			} else if failed > 0 {
				msg = "No skill updates found"
			}
			if failed > 0 {
				msg += " · " + skillCount(failed, "skill") + " could not be checked"
			}
			return msg, nil
		})
	}
	rescan := func() {
		p.run(30*time.Second, func(bg context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Skills.Reload(bg, &skillsv1.ReloadRequest{Scope: p.scope()})
			if err != nil {
				return "", err
			}
			p.changed()
			msg := skillCount(int(resp.GetTotal()), "skill command")
			for _, cmd := range resp.GetAdded() {
				msg += " · added /" + cmd.GetName()
			}
			for _, cmd := range resp.GetRemoved() {
				msg += " · removed /" + cmd.GetName()
			}
			return msg, nil
		})
	}
	return []element.Node{
		kit.SplitButton(kit.SplitButtonProps{
			ID:        "skills-check",
			Label:     "Check updates",
			OnDefault: check,
			Options: []kit.SplitOption{
				{ID: "skills-update-all", Label: "Update all", Run: func() { p.OnOpen(skillDialog{Kind: skillDialogUpdate}) }},
				{ID: "skills-audit-all", Label: "Audit all", Run: func() { p.OnOpen(skillDialog{Kind: skillDialogAudit}) }},
				{ID: "skills-rescan", Label: "Rescan folders", Run: rescan},
			},
		}),
		kit.PrimaryBtn("skills-install", "Install", style.Primary, func() { p.OnOpen(skillDialog{Kind: skillDialogInstall}) }),
	}
}

// renderSkillNotices renders pending skill changes, available updates and an untrusted project above the installed list.
func renderSkillNotices(t style.Theme, p skillsPanelProps) []element.Node {
	var rows []element.Node
	if len(p.Writes) > 0 {
		var writeRows []element.Node
		for _, w := range p.Writes {
			write := w
			writeRows = append(writeRows, kit.DotListRow(t, t.Warning, skillWriteTitle(write), skillWriteMeta(write), write.GetSummary(),
				kit.SecondaryBtn("skill-review-"+write.GetId(), "Review", style.Primary, func() {
					p.OnOpen(skillDialog{Kind: skillDialogReview, Write: write})
				}),
			))
		}
		rows = append(rows, kit.GroupCard(t, "Pending changes", skillCount(len(p.Writes), "change"), nil, writeRows...))
	}
	updates := 0
	for _, s := range p.List.GetSkills() {
		if p.Checks[s.GetName()] == "update_available" {
			updates++
		}
	}
	notice := func(tone style.Tone, msg string, act element.Node) {
		rows = append(rows, kit.TintBar(t, tone, 2,
			component.Text(msg, style.Style{FG: t.FGHighlight, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			act,
		))
	}
	if updates > 0 {
		notice(style.Primary, skillCount(updates, "skill update")+" available",
			kit.PlainBtn("skills-update-available", "Update all", t.Primary, true, func() { p.OnOpen(skillDialog{Kind: skillDialogUpdate}) }))
	}
	if n := int(p.List.GetProjectSkills()); n > 0 && !p.List.GetProjectTrusted() {
		project := p.List.GetProject()
		notice(style.Warning, skillCount(n, "project skill")+" not loaded · "+project+" is not trusted",
			kit.PlainBtn("skills-trust-project", "Trust", t.Warning, true, func() { trustSkillFolder(p, project, false) }))
	}
	return rows
}

func skillWriteTitle(w *skillsv1.Waiting) string {
	if len(w.GetSkills()) == 0 {
		return w.GetAction()
	}
	return strings.Join(w.GetSkills(), ", ")
}

func skillWriteMeta(w *skillsv1.Waiting) string {
	var parts []string
	for _, s := range []string{w.GetAction(), strings.ReplaceAll(w.GetOrigin(), "_", " "), w.GetSource()} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if w.GetRevised() {
		parts = append(parts, "edited")
	}
	return strings.Join(parts, " · ")
}

func trustSkillFolder(p skillsPanelProps, path string, untrust bool) {
	p.run(20*time.Second, func(bg context.Context, svcs *rt.Services) (string, error) {
		resp, err := svcs.Skills.Trust(bg, &skillsv1.TrustRequest{Scope: p.scope(), Path: path, Untrust: untrust})
		if err != nil {
			return "", err
		}
		p.changed()
		return resp.GetSaid(), nil
	})
}

func renderSkillsTab(p skillsPanelProps, tab string) element.Node {
	switch tab {
	case "hub":
		return skillsHubPanel(p)
	case "bundles":
		return skillsBundlesPanel(p)
	default:
		return skillsSourcesPanel(p)
	}
}

type skillsHubData struct {
	Loading  bool
	Answered []string
	Skills   []*skillsv1.HubSkill
	Page     *skillsv1.BrowsePage
	Sources  []string
	Err      string
}

// skillsHubPanel browses and searches the skill registries.
var skillsHubPanel = component.New(func(c *state.Ctx, p skillsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	data, setData := state.UseState(c, skillsHubData{Loading: true})
	query, setQuery := state.UseState(c, "")
	searched, setSearched := state.UseState(c, "")
	source, setSource := state.UseState(c, "all")
	page, setPage := state.UseState(c, 1)
	refresh, setRefresh := state.UseState(c, 0)

	installed := 0
	for _, s := range p.List.GetSkills() {
		if s.GetSource() == "hub" {
			installed++
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Skills == nil {
			setData(skillsHubData{Err: "Disconnected from server"})
			return nil
		}
		next := skillsHubData{Loading: true, Sources: data.Sources}
		setData(next)
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
		finish := func(err error) {
			if bg.Err() == context.Canceled {
				return
			}
			next.Loading = false
			next.Err = rt.DescribeError(err).Message
			setData(next)
		}
		go func() {
			defer cancel()
			if searched != "" {
				resp, err := svcs.Skills.Search(bg, &skillsv1.SearchRequest{Scope: p.scope(), Query: searched, Source: source, Limit: 50})
				next.Skills = resp.GetSkills()
				finish(err)
				return
			}
			stream, err := svcs.Skills.Browse(bg, &skillsv1.BrowseRequest{Scope: p.scope(), Page: int32(page), Size: skillsHubPageSize, Source: source})
			if err != nil {
				finish(err)
				return
			}
			defer stream.Close()
			var answered []string
			for next.Page == nil {
				msg, rerr := stream.Receive()
				if rerr != nil {
					finish(rerr)
					return
				}
				if a := msg.GetAnswered(); a != nil && bg.Err() == nil {
					answered = append(answered, fmt.Sprintf("%s %d", a.GetSource(), a.GetCount()))
					next.Answered = append([]string(nil), answered...)
					setData(next)
				}
				next.Page = msg.GetPage()
			}
			next.Skills = next.Page.GetSkills()
			if source == "all" {
				next.Sources = nil
				for _, sc := range next.Page.GetCounts() {
					next.Sources = append(next.Sources, sc.GetSource())
				}
			}
			finish(nil)
		}()
		return cancel
	}, state.On(p.Runtime, searched, source, page, refresh, installed))

	search := func(q string) {
		setPage(1)
		setSearched(strings.TrimSpace(q))
	}
	choices := []component.Choice[string]{{Item: component.Item{Label: "All sources"}, Value: "all"}}
	for _, src := range data.Sources {
		choices = append(choices, component.Choice[string]{Item: component.Item{Label: src}, Value: src})
	}
	rows := []element.Node{
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "skills-hub-query", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						Value: state.Bind(query, func(v string) {
							setQuery(v)
							if strings.TrimSpace(v) == "" {
								search("")
							}
						}),
					},
					Placeholder: "Search skill registries...",
					OnSubmit:    search,
				},
				Prefix: "⌕ ",
			}),
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "skills-hub-source", Width: style.Cells(20), FlexShrink: style.Off},
					Value: state.Bind(source, func(v string) {
						setPage(1)
						setSource(v)
					}),
				},
				Choices: component.Choices[string]{Options: choices},
			}),
			kit.SecondaryBtn("skills-hub-search", "Search", style.ToneAuto, func() { search(query) }),
		),
	}

	retry := func() { setRefresh(refresh + 1) }
	if late := data.Page.GetTimedOut(); len(late) > 0 {
		rows = append(rows, kit.TintBar(t, style.Warning, 2,
			component.Text("Timed out: "+strings.Join(late, ", "), style.Style{FG: t.FGHighlight, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.PlainBtn("skills-hub-retry", "Retry", t.Warning, true, retry),
		))
	}
	switch {
	case data.Loading:
		rows = append(rows, kit.LoadingRow(t, "Loading registry skills..."))
		if len(data.Answered) > 0 {
			rows = append(rows, component.Text(strings.Join(data.Answered, " · "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
	case data.Err != "":
		rows = append(rows, kit.TintBar(t, style.Danger, 2,
			component.Text(data.Err, style.Style{FG: t.Danger, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.PlainBtn("skills-hub-retry", "Retry", t.Danger, true, retry),
		))
	case len(data.Skills) == 0 && searched != "":
		rows = append(rows, kit.EmptyState(t, "No skills match \""+searched+"\"", "", nil))
	case len(data.Skills) == 0:
		rows = append(rows, kit.EmptyState(t, "No registry skills found", "", nil))
	default:
		var skRows []element.Node
		for _, s := range data.Skills {
			sk := s
			key := sk.GetSource() + ":" + sk.GetIdentifier()
			right := []element.Node{kit.PlainBtn("skills-hub-show-"+key, "Details", t.FGSecondary, false, func() {
				p.OnOpen(skillDialog{Kind: skillDialogHub, Hub: sk})
			})}
			if sk.GetInstalled() {
				right = append(right, component.Text("Installed", style.Style{FG: t.Success, TextWrap: style.WrapNone, FlexShrink: style.Off}))
			} else {
				right = append(right, kit.SecondaryBtn("skills-hub-install-"+key, "Install", style.Primary, func() {
					p.OnOpen(skillDialog{Kind: skillDialogInstall, Name: sk.GetName(), Identifier: sk.GetIdentifier(), Source: sk.GetSource()})
				}))
			}
			skRows = append(skRows, kit.ListRow(t, sk.GetName(), hubSkillMeta(sk), sk.GetDescription(), right...))
		}
		rows = append(rows, kit.GroupCard(t, "", "", nil, skRows...))
		if pg := data.Page; pg.GetPages() > 1 {
			var pager []element.Node
			if pg.GetPage() > 1 {
				pager = append(pager, kit.SecondaryBtn("skills-hub-prev", "Previous", style.ToneAuto, func() { setPage(page - 1) }))
			}
			if pg.GetPage() < pg.GetPages() {
				pager = append(pager, kit.SecondaryBtn("skills-hub-next", "Next", style.ToneAuto, func() { setPage(page + 1) }))
			}
			rows = append(rows, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
				component.Text(fmt.Sprintf("%d–%d of %d", pg.GetStart(), int(pg.GetStart())+len(pg.GetSkills())-1, pg.GetTotal()), style.Style{FG: t.FGSecondary}),
				component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, pager...),
			))
		}
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})

func hubSkillMeta(sk *skillsv1.HubSkill) string {
	src := sk.GetLabel()
	if src == "" {
		src = sk.GetSource()
	}
	parts := []string{src}
	if sk.GetTrust() != "" && sk.GetTrust() != "builtin" {
		parts = append(parts, sk.GetTrust())
	}
	return strings.Join(parts, " · ")
}

type skillsBundlesData struct {
	Loaded bool
	Resp   *skillsv1.BundlesResponse
	Err    string
}

// skillsBundlesPanel lists the skill bundles and their slash commands.
var skillsBundlesPanel = component.New(func(c *state.Ctx, p skillsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	data, setData := state.UseState(c, skillsBundlesData{})

	// Saving or deleting a bundle reloads the skill list, which reloads the bundles.
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Skills == nil {
			setData(skillsBundlesData{Loaded: true, Err: "Disconnected from server"})
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Skills.Bundles(bg, &skillsv1.BundlesRequest{Scope: p.scope()})
			if bg.Err() != context.Canceled {
				setData(skillsBundlesData{Loaded: true, Resp: resp, Err: rt.DescribeError(err).Message})
			}
		}()
		return cancel
	}, state.On(p.Runtime, p.List))

	switch {
	case !data.Loaded:
		return kit.LoadingRow(t, "Loading skill bundles...")
	case data.Err != "":
		return kit.TintPanel(t, style.Danger, 2, 0, component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
	case len(data.Resp.GetBundles()) == 0:
		return kit.EmptyState(t, "No skill bundles", "A bundle loads several skills with one slash command.", nil)
	}
	var rows []element.Node
	for _, b := range data.Resp.GetBundles() {
		bundle := b
		notes := []element.Node{component.Text(strings.Join(bundle.GetSkills(), ", "), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord})}
		if bundle.GetCommandNote() != "" {
			notes = append(notes, component.Text(bundle.GetCommandNote(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
		}
		rows = append(rows, kit.AlignedListRow(t, bundle.GetName(), "/"+bundle.GetSlug(), bundle.GetDescription(), notes, 0,
			kit.SecondaryBtn("skills-bundle-edit-"+bundle.GetSlug(), "Edit", style.ToneAuto, func() {
				p.OnOpen(skillDialog{Kind: skillDialogBundle, Bundle: bundle})
			}),
			kit.SecondaryBtn("skills-bundle-rm-"+bundle.GetSlug(), "Delete", style.Danger, func() {
				p.OnConfirm(&capConfirmAction{
					ID:      "skills-bundle-rm-confirm",
					Title:   "Delete bundle " + bundle.GetName() + "?",
					Message: "Removes the /" + bundle.GetSlug() + " command. Its skills remain installed.",
					Label:   "Delete",
					Run: func() {
						p.run(10*time.Second, func(bg context.Context, svcs *rt.Services) (string, error) {
							resp, err := svcs.Skills.DeleteBundle(bg, &skillsv1.DeleteBundleRequest{Scope: p.scope(), Name: bundle.GetName()})
							if err != nil {
								return "", err
							}
							p.changed()
							return "Deleted " + resp.GetPath(), nil
						})
					},
				})
			}),
		))
	}
	return kit.GroupCard(t, "", "", nil, rows...)
})

type skillsTapsData struct {
	Loaded bool
	Taps   []*skillsv1.SkillTap
	Err    string
}

// skillsSourcesPanel manages GitHub skill repositories, trusted project folders and the built-in skills.
var skillsSourcesPanel = component.New(func(c *state.Ctx, p skillsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	data, setData := state.UseState(c, skillsTapsData{})
	repo, setRepo := state.UseState(c, "")
	repoPath, setRepoPath := state.UseState(c, "")
	folder, setFolder := state.UseState(c, "")
	official, setOfficial := state.UseState(c, "")

	tapsCancelRef := state.UseRef[context.CancelFunc](c, nil)
	loadTaps := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Skills == nil {
			setData(skillsTapsData{Loaded: true, Err: "Disconnected from server"})
			return
		}
		if prev := tapsCancelRef.Current; prev != nil {
			prev()
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		tapsCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Skills.Taps(bg, &skillsv1.TapsRequest{Scope: p.scope()})
			if bg.Err() == context.Canceled {
				return
			}
			setData(skillsTapsData{Loaded: true, Taps: resp.GetTaps(), Err: rt.DescribeError(err).Message})
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		loadTaps()
		return func() {
			if cancel := tapsCancelRef.Current; cancel != nil {
				cancel()
				tapsCancelRef.Current = nil
			}
		}
	}, state.On(p.Runtime, p.List))

	addTap := func() {
		name := strings.TrimSpace(repo)
		if name == "" {
			return
		}
		p.run(time.Minute, func(bg context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Skills.Tap(bg, &skillsv1.TapRequest{Scope: p.scope(), Repo: name, Path: strings.TrimSpace(repoPath)})
			if err != nil {
				return "", err
			}
			setRepo("")
			setRepoPath("")
			loadTaps()
			if !resp.GetChanged() {
				return name + " is already added", nil
			}
			return "Added " + name, nil
		})
	}
	var tapRows []element.Node
	switch {
	case !data.Loaded:
		tapRows = append(tapRows, kit.LoadingRow(t, "Loading repositories..."))
	case data.Err != "":
		tapRows = append(tapRows, component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
	}
	for _, tp := range data.Taps {
		tap := tp
		tapRows = append(tapRows, kit.ListRow(t, tap.GetRepo(), tap.GetPath(), "",
			kit.SecondaryBtn("skills-tap-rm-"+tap.GetRepo(), "Remove", style.Danger, func() {
				p.OnConfirm(&capConfirmAction{
					ID:      "skills-tap-rm-confirm",
					Title:   "Remove " + tap.GetRepo() + "?",
					Message: "Skills from this repository will no longer appear in the hub. Installed skills remain.",
					Label:   "Remove",
					Run: func() {
						p.run(time.Minute, func(bg context.Context, svcs *rt.Services) (string, error) {
							resp, err := svcs.Skills.Tap(bg, &skillsv1.TapRequest{Scope: p.scope(), Repo: tap.GetRepo(), Remove: true})
							if err != nil {
								return "", err
							}
							loadTaps()
							if !resp.GetChanged() {
								return tap.GetRepo() + " was already removed", nil
							}
							return "Removed " + tap.GetRepo(), nil
						})
					},
				})
			}),
		))
	}
	tapRows = append(tapRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
		skillInlineInput("skills-tap-repo", "owner/repo", repo, setRepo, addTap),
		skillInlineInput("skills-tap-path", "Folder (skills/)", repoPath, setRepoPath, addTap),
		kit.SecondaryBtn("skills-tap-add", "Add", style.ToneAuto, addTap),
	))

	addFolder := func() {
		if path := strings.TrimSpace(folder); path != "" {
			setFolder("")
			trustSkillFolder(p, path, false)
		}
	}
	var trustRows []element.Node
	if project := p.List.GetProject(); project != "" && !p.List.GetProjectTrusted() {
		trustRows = append(trustRows, kit.DotListRow(t, t.FGDisabled, project, "current project", skillCount(int(p.List.GetProjectSkills()), "project skill"),
			kit.SecondaryBtn("skills-trust-current", "Trust", style.Primary, func() { trustSkillFolder(p, project, false) }),
		))
	}
	for i, tr := range p.List.GetTrusted() {
		path := tr
		trustRows = append(trustRows, kit.DotListRow(t, t.Success, path, "", "",
			kit.SecondaryBtn(fmt.Sprintf("skills-untrust-%d", i), "Revoke", style.ToneAuto, func() { trustSkillFolder(p, path, true) }),
		))
	}
	trustRows = append(trustRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
		skillInlineInput("skills-trust-path", "Project folder on the server", folder, setFolder, addFolder),
		kit.SecondaryBtn("skills-trust-add", "Trust", style.ToneAuto, addFolder),
	))

	repair := func(restore bool) {
		name := strings.TrimSpace(official)
		if name == "" {
			name = "all"
		}
		p.run(time.Minute, func(bg context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Skills.Repair(bg, &skillsv1.RepairRequest{Scope: p.scope(), Name: name, Restore: restore})
			if err != nil {
				return "", err
			}
			p.changed()
			var parts []string
			if len(resp.GetRestored()) > 0 {
				parts = append(parts, "Restored "+strings.Join(resp.GetRestored(), ", "))
			}
			if len(resp.GetBackfilled()) > 0 {
				parts = append(parts, "Repaired "+strings.Join(resp.GetBackfilled(), ", "))
			}
			if n := len(resp.GetBackedUp()); n > 0 {
				parts = append(parts, skillCount(n, "backup")+" in "+resp.GetBackupDir())
			}
			if len(parts) == 0 {
				return "No official skills to repair", nil
			}
			return strings.Join(parts, " · "), nil
		})
	}
	builtinRow := kit.ListRow(t, "Built-in skills", "", "Add and update the skills that ship with icebath",
		component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "skills-builtin-toggle", Disabled: p.List == nil},
				Value: state.Bind(!p.List.GetOptedOut(), func(on bool) {
					if !on {
						p.OnOpen(skillDialog{Kind: skillDialogOptOut})
						return
					}
					p.run(time.Minute, func(bg context.Context, svcs *rt.Services) (string, error) {
						resp, err := svcs.Skills.OptOut(bg, &skillsv1.OptOutRequest{Scope: p.scope(), Sync: true})
						if err != nil {
							return "", err
						}
						p.changed()
						return strings.Join(append([]string{resp.GetMessage()}, resp.GetSynced().GetProblems()...), " "), nil
					})
				}),
			},
		}),
	)
	restore := func() {
		title, message := "Restore "+strings.TrimSpace(official)+"?", "This installs the original files. A changed copy is backed up first."
		if strings.TrimSpace(official) == "" {
			title, message = "Restore all official skills?", "This installs every official optional skill with its original files. Changed copies are backed up first."
		}
		p.OnConfirm(&capConfirmAction{
			ID:      "skills-restore-confirm",
			Title:   title,
			Message: message,
			Label:   "Restore",
			Run:     func() { repair(true) },
		})
	}
	officialRow := component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
		skillInlineInput("skills-official-name", "Skill name (all)", official, setOfficial, func() { repair(false) }),
		kit.SecondaryBtn("skills-repair", "Repair", style.ToneAuto, func() { repair(false) }),
		kit.SecondaryBtn("skills-restore", "Restore", style.Warning, restore),
	)

	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		kit.GroupCard(t, "GitHub repositories", "", nil, tapRows...),
		kit.GroupCard(t, "Trusted projects", "", nil, trustRows...),
		kit.GroupCard(t, "", "", nil, builtinRow),
		kit.GroupCard(t, "Official optional skills", "Repair install records or restore the original files", nil, officialRow),
	)
})

func skillInlineInput(id, placeholder, value string, set func(string), submit func()) element.Node {
	return component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{ID: id, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				Value: state.Bind(value, set),
			},
			Placeholder: placeholder,
			OnSubmit:    func(string) { submit() },
		},
	})
}
