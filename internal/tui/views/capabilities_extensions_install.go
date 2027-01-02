package views

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// extCatalogPage is how many catalog rows are shown at a time.
const extCatalogPage = 40

type extInstallState struct {
	Rev      uint64
	Busy     string
	Err      string
	Catalog  *extensionsv1.CatalogResponse
	Picks    []*extensionsv1.Presence
	Entry    *extensionsv1.Entry
	Presence *extensionsv1.Presence
	Review   *extensionsv1.Review
	Done     *extensionsv1.InstallResponse
}

type extensionInstallProps struct {
	Runtime  *rt.Runtime
	Viewport style.Size
	Mode     string // "catalog", "source", or "update"
	Name     string // installed extension to update
	OnClose  func()
}

// extensionInstallDialog browses the catalog or takes a source, reviews the extension, and installs or updates it.
var extensionInstallDialog = component.New(func(c *state.Ctx, p extensionInstallProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(extInstallState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	ctxRef := state.UseRef[context.Context](c, nil)
	snap := state.Use(c, storeRef.Current)

	filter, setFilter := state.UseState(c, "")
	category, setCategory := state.UseState(c, "")
	limit, setLimit := state.UseState(c, extCatalogPage)
	source, setSource := state.UseState(c, "")
	ref, setRef := state.UseState(c, "")
	values, setValues := state.UseState(c, map[string]string{})
	confirmOpen, setConfirmOpen := state.UseState(c, false)

	update := func(fn func(*extInstallState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	svcs := p.Runtime.Services()
	ready := svcs != nil && svcs.Extensions != nil

	discard := func(token string) {
		if token == "" || !ready {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			_, _ = svcs.Extensions.Cancel(bg, &extensionsv1.CancelRequest{Token: token})
		}()
	}
	dropReview := func() {
		token := ""
		update(func(s *extInstallState) {
			token = s.Review.GetToken()
			s.Review, s.Err = nil, ""
		})
		discard(token)
	}

	loadCatalog := func(ctx context.Context, fresh bool) {
		if !ready {
			update(func(s *extInstallState) { s.Err = "Disconnected from server" })
			return
		}
		update(func(s *extInstallState) { s.Busy, s.Err = "Loading catalog...", "" })
		go func() {
			bg, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			resp, err := svcs.Extensions.Catalog(bg, &extensionsv1.CatalogRequest{Fresh: fresh})
			update(func(s *extInstallState) {
				s.Busy = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Catalog, s.Err = resp, resp.GetError()
			})
		}()
	}

	// inspect fetches and scans a source, or the update of an installed extension, for review.
	inspect := func(ctx context.Context, src, gitRef string) {
		if !ready {
			update(func(s *extInstallState) { s.Err = "Disconnected from server" })
			return
		}
		update(func(s *extInstallState) { s.Busy, s.Err = "Fetching and scanning...", "" })
		setValues(map[string]string{})
		go func() {
			bg, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			var rev *extensionsv1.Review
			var err error
			if p.Mode == "update" {
				rev, err = svcs.Extensions.Update(bg, &extensionsv1.UpdateRequest{Name: p.Name})
			} else {
				rev, err = svcs.Extensions.Inspect(bg, &extensionsv1.InspectRequest{Source: src, Ref: gitRef})
			}
			if ctx.Err() != nil {
				discard(rev.GetToken())
				return
			}
			update(func(s *extInstallState) {
				s.Busy = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Review = rev
			})
		}()
	}

	install := func(anyway bool) {
		rev := snap.Review
		if rev == nil || snap.Busy != "" || !ready {
			return
		}
		given := map[string]string{}
		for k, v := range values {
			if v = strings.TrimSpace(v); v != "" {
				given[k] = v
			}
		}
		busy := "Installing..."
		if rev.GetBuilds() {
			busy = "Building and installing..."
		}
		update(func(s *extInstallState) { s.Busy, s.Err = busy, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Minute)
			defer cancel()
			resp, err := svcs.Extensions.Install(bg, &extensionsv1.InstallRequest{Token: rev.GetToken(), Values: given, Anyway: anyway})
			update(func(s *extInstallState) {
				// The server drops the review on every install attempt.
				s.Busy, s.Review = "", nil
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Done = resp
			})
			setValues(map[string]string{})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		ctxRef.Current = ctx
		switch p.Mode {
		case "catalog":
			loadCatalog(ctx, false)
			if ready {
				go func() {
					if resp, err := svcs.Extensions.Onboarding(ctx, &extensionsv1.OnboardingRequest{}); err == nil {
						update(func(s *extInstallState) { s.Picks = resp.GetEntries() })
					}
				}()
			}
		case "update":
			inspect(ctx, "", "")
		}
		return func() {
			cancel()
			if cur := storeRef.Current.Get(); cur.Busy == "" {
				discard(cur.Review.GetToken())
			}
		}
	}, state.On(p.Runtime, p.Mode, p.Name))

	openEntry := func(name string) {
		var entry *extensionsv1.Entry
		for _, e := range snap.Catalog.GetEntries() {
			if e.GetName() == name {
				entry = e
			}
		}
		if entry == nil {
			return
		}
		update(func(s *extInstallState) { s.Entry, s.Presence, s.Err = entry, nil, "" })
		ctx := ctxRef.Current
		go func() {
			bg, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			resp, err := svcs.Extensions.Presence(bg, &extensionsv1.PresenceRequest{Names: []string{name}})
			if err != nil || len(resp.GetEntries()) == 0 {
				return
			}
			update(func(s *extInstallState) {
				if s.Entry.GetName() == name {
					s.Presence = resp.GetEntries()[0]
				}
			})
		}()
	}

	title, subtitle := "Extension catalog", ""
	var height style.Dimension
	var body, actions []element.Node
	add := func(n element.Node) {
		if n != nil {
			body = append(body, n)
		}
	}

	switch {
	case snap.Done != nil:
		ext := snap.Done.GetExtension()
		title = ext.GetTitle()
		add(extMessage(t, style.Success, strings.TrimSpace("Installed "+ext.GetTitle()+" "+ext.GetVersion())))
		for _, n := range renderExtActivation(t, snap.Done.GetActivation()) {
			add(n)
		}
		if len(ext.GetMissing()) > 0 {
			add(extMessage(t, style.Warning, "Missing: "+strings.Join(ext.GetMissing(), ", ")))
		}
		if p.Mode == "catalog" {
			actions = append(actions, kit.SecondaryBtn("ext-install-catalog", "Back to catalog", style.ToneAuto, func() {
				update(func(s *extInstallState) { s.Done, s.Entry = nil, nil })
				loadCatalog(ctxRef.Current, false)
			}))
		}
		actions = append(actions, kit.PrimaryBtn("ext-install-done", "Done", style.Primary, p.OnClose))

	case snap.Review != nil:
		rev := snap.Review
		title = "Install " + rev.GetTitle()
		label := "Install"
		if rev.GetReplaces() {
			title, label = "Update "+rev.GetTitle(), "Update"
		}
		for _, n := range renderExtReview(t, rev) {
			add(n)
		}
		add(renderExtNeeds(t, "ext-need-", rev.GetMissing(), values, setValues))
		if snap.Busy != "" {
			add(kit.LoadingRow(t, snap.Busy))
			break
		}
		if p.Mode != "update" {
			actions = append(actions, kit.SecondaryBtn("ext-review-back", "Back", style.ToneAuto, dropReview))
		} else {
			actions = append(actions, kit.SecondaryBtn("ext-review-cancel", "Cancel", style.ToneAuto, p.OnClose))
		}
		if rev.GetDangerous() {
			actions = append(actions, kit.PrimaryBtn("ext-review-install", label+" anyway", style.Danger, func() { setConfirmOpen(true) }))
		} else {
			actions = append(actions, kit.PrimaryBtn("ext-review-install", label, style.Primary, func() { install(false) }))
		}

	case snap.Entry != nil:
		en := snap.Entry
		title = en.GetTitle()
		add(extMessage(t, style.Danger, snap.Err))
		if snap.Busy != "" {
			add(kit.LoadingRow(t, snap.Busy))
		}
		add(extMessage(t, style.Danger, en.GetProblem()))
		if pr := snap.Presence; pr.GetSentence() != "" {
			add(kit.StatusRow(t.Warning, t.FG, pr.GetSentence()))
		} else if pr.GetState() == "present" {
			add(kit.StatusRow(t.Success, t.FG, "Required program found on the server"))
		}
		if disc := strings.TrimSpace(en.GetDisclosure()); disc != "" {
			add(extMessage(t, style.Warning, "Disclosure: "+disc))
		} else if disc := strings.TrimSpace(snap.Presence.GetDisclosure()); disc != "" {
			add(extMessage(t, style.Warning, "Disclosure: "+disc))
		}
		add(kit.TextOrNil(en.GetDescription(), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		add(extGroup(t, "",
			extFact(t, "Version", en.GetVersion()),
			extFact(t, "Tier", en.GetTier()),
			extFact(t, "Category", en.GetCategory()),
			extFact(t, "License", en.GetLicense()),
			extFact(t, "Platforms", strings.Join(en.GetPlatforms(), ", ")),
			extFact(t, "Tools", strings.Join(en.GetTools(), ", ")),
			extFact(t, "Hooks", strings.Join(en.GetHooks(), ", ")),
			extFact(t, "Requires", strings.Join(en.GetNeeds(), ", ")),
			extFact(t, "Tags", strings.Join(en.GetTags(), ", ")),
			extFact(t, "Repository", en.GetRepo()),
			extFact(t, "Docs", en.GetDocs()),
		))
		add(extGroup(t, "Known issues", extBullets(t, en.GetIssues())...))
		if snap.Busy == "" {
			actions = append(actions, kit.SecondaryBtn("ext-entry-back", "Back", style.ToneAuto, func() {
				update(func(s *extInstallState) { s.Entry, s.Err = nil, "" })
			}))
			switch {
			case en.GetInstalled():
				actions = append(actions, kit.StatusDot(t.Success, t.FGSecondary, "Installed"))
			case en.GetProblem() == "":
				actions = append(actions, kit.PrimaryBtn("ext-entry-install", "Review install", style.Primary, func() {
					inspect(ctxRef.Current, en.GetName(), "")
				}))
			}
		}

	case p.Mode == "source":
		title = "Install extension"
		fetch := func() {
			if src := strings.TrimSpace(source); src != "" && snap.Busy == "" {
				inspect(ctxRef.Current, src, strings.TrimSpace(ref))
			}
		}
		add(extInput(t, "ext-source", "Repository, git URL, or folder on the server", "owner/repo", source, setSource, true, false, fetch))
		add(extInput(t, "ext-source-ref", "Branch, tag, or commit (optional)", "Latest", ref, setRef, false, false, fetch))
		add(extMessage(t, style.Danger, snap.Err))
		if snap.Busy != "" {
			add(kit.LoadingRow(t, snap.Busy))
		}
		actions = append(actions,
			kit.SecondaryBtn("ext-source-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("ext-source-fetch", "Review install", style.Primary, fetch),
		)

	case p.Mode == "update":
		title = "Update " + p.Name
		add(extMessage(t, style.Danger, snap.Err))
		if snap.Busy != "" {
			add(kit.LoadingRow(t, snap.Busy))
		} else {
			actions = append(actions,
				kit.SecondaryBtn("ext-update-close", "Close", style.ToneAuto, p.OnClose),
				kit.PrimaryBtn("ext-update-retry", "Try again", style.Primary, func() { inspect(ctxRef.Current, "", "") }),
			)
		}

	default:
		// Fixed height keeps the dialog still while the filter narrows the list.
		height = style.Cells(max(min(p.Viewport.H-4, 40), 16))
		entries := snap.Catalog.GetEntries()
		if snap.Catalog != nil {
			subtitle = kit.Plural(len(entries), "extension", "extensions")
		}
		add(extMessage(t, style.Danger, snap.Err))
		if snap.Busy != "" {
			add(kit.LoadingRow(t, snap.Busy))
		}
		if len(entries) > 0 {
			choices := []component.Choice[string]{{Item: component.Item{Label: "All"}, Value: ""}}
			var seen []string
			for _, e := range entries {
				if cat := e.GetCategory(); cat != "" && !slices.Contains(seen, cat) {
					seen = append(seen, cat)
					choices = append(choices, component.Choice[string]{Item: component.Item{Label: cat}, Value: cat})
				}
			}
			add(component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "ext-cat-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(filter, func(v string) {
								setFilter(v)
								setLimit(extCatalogPage)
							}),
						},
						Placeholder: "Filter catalog...",
					},
					Prefix: "⌕ ",
				}),
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "ext-cat-category", Width: style.Cells(18)},
						Value: state.Bind(category, func(v string) {
							setCategory(v)
							setLimit(extCatalogPage)
						}),
					},
					Choices: component.Choices[string]{Options: choices},
				}),
			))
		}
		q := strings.ToLower(strings.TrimSpace(filter))
		if q == "" && category == "" {
			var pickRows []element.Node
			for _, pk := range snap.Picks {
				pick := pk
				desc := pick.GetDescription()
				if pick.GetSentence() != "" {
					desc = pick.GetSentence()
				}
				if pick.GetDisclosure() != "" {
					if desc != "" {
						desc += " · Disclosure: " + pick.GetDisclosure()
					} else {
						desc = "Disclosure: " + pick.GetDisclosure()
					}
				}
				pickRows = append(pickRows, kit.ListRow(t, pick.GetTitle(), pick.GetTier(), desc,
					kit.SecondaryBtn("ext-pick-"+pick.GetName(), "View", style.ToneAuto, func() { openEntry(pick.GetName()) }),
				))
			}
			add(extRowGroup(t, "Recommended", pickRows))
		}
		var rows []element.Node
		matched := 0
		for _, e := range entries {
			en := e
			if category != "" && en.GetCategory() != category {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(en.GetName()+" "+en.GetTitle()+" "+en.GetDescription()+" "+strings.Join(en.GetTags(), " ")), q) {
				continue
			}
			matched++
			if matched > limit {
				continue
			}
			meta := en.GetTier()
			switch {
			case en.GetInstalled():
				meta += " · installed"
			case en.GetProblem() != "":
				meta += " · unavailable"
			}
			rows = append(rows, kit.ListRow(t, en.GetTitle(), meta, extBrief(en.GetDescription()),
				kit.SecondaryBtn("ext-cat-"+en.GetName(), "View", style.ToneAuto, func() { openEntry(en.GetName()) }),
			))
		}
		heading := "All extensions"
		if q != "" || category != "" {
			heading = fmt.Sprintf("Matches (%d)", matched)
		}
		if len(rows) > 0 {
			add(extRowGroup(t, heading, rows))
		} else if snap.Catalog != nil && len(entries) == 0 {
			add(kit.EmptyState(t, "Catalog is empty", "Extensions can still be installed from a URL or folder.", nil))
		} else if snap.Catalog != nil {
			add(kit.EmptyState(t, "No extensions match", "Clear the filter to see the whole catalog.", nil))
		}
		if matched > limit {
			add(component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
				component.Text(fmt.Sprintf("Showing %d of %d", limit, matched), style.Style{FG: t.FGSecondary}),
				kit.SecondaryBtn("ext-cat-more", "Show more", style.ToneAuto, func() { setLimit(limit + extCatalogPage) }),
			))
		}
		if q == "" && category == "" {
			var removed []element.Node
			for _, r := range snap.Catalog.GetRemoved() {
				removed = append(removed, kit.ListRow(t, r.GetName(), r.GetDate(), r.GetReason()))
			}
			add(extRowGroup(t, "Removed from the catalog", removed))
		}
		if snap.Busy == "" {
			actions = append(actions,
				kit.SecondaryBtn("ext-install-close", "Close", style.ToneAuto, p.OnClose),
				kit.SecondaryBtn("ext-cat-refresh", "Refresh", style.ToneAuto, func() { loadCatalog(ctxRef.Current, true) }),
			)
		}
	}

	dlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "ext-install-dialog",
		Title:    title,
		Subtitle: subtitle,
		MaxWidth: 88,
		Height:   height,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	var confirmNode element.Node
	if confirmOpen && snap.Review != nil {
		confirmNode = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "ext-anyway-confirm",
			Title:        "Install " + snap.Review.GetTitle() + " anyway?",
			Message:      "The security scan flagged dangerous content in this extension.",
			ConfirmLabel: "Install anyway",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmOpen(false) },
			OnConfirm: func() {
				setConfirmOpen(false)
				install(true)
			},
		})
	}
	return component.Box(component.Props{}, dlg, confirmNode)
})

// extBrief returns the first sentence of a catalog description, shortened to about two lines.
func extBrief(desc string) string {
	desc = strings.TrimSpace(desc)
	if i := strings.Index(desc, ". "); i > 0 {
		desc = desc[:i]
	}
	if r := []rune(desc); len(r) > 120 {
		cut := string(r[:120])
		if i := strings.LastIndex(cut, " "); i > 0 {
			cut = cut[:i]
		}
		desc = strings.TrimRight(cut, " ,;:-(") + "..."
	}
	return desc
}

// renderExtReview returns what an extension review reports: origin, permissions, scan findings, and notes.
func renderExtReview(t style.Theme, rev *extensionsv1.Review) []element.Node {
	version := rev.GetVersion()
	if old := rev.GetReplacedVersion(); rev.GetReplaces() && old != "" {
		version = old + " → " + version
	}
	source := rev.GetSource()
	if rev.GetUrl() != "" {
		source += " · " + rev.GetUrl()
	}
	if rev.GetCommit() != "" {
		source += " @ " + extCommit(rev.GetCommit())
	}
	out := []element.Node{
		kit.TextOrNil(rev.GetDescription(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
	}
	if rev.GetWidened() {
		out = append(out, extMessage(t, style.Warning, "This version asks for more permissions than the installed one"))
	}
	if rev.GetReport() != "" {
		tone := style.Warning
		if rev.GetDangerous() {
			tone = style.Danger
		}
		out = append(out, extMessage(t, tone, rev.GetReport()))
	}
	build := ""
	if rev.GetBuilds() {
		build = "Compiled from Go source during install"
	}
	return append(out,
		extGroup(t, "",
			extFact(t, "Version", version),
			extFact(t, "Tier", rev.GetTier()),
			extFact(t, "Runtime", rev.GetRuntime()),
			extFact(t, "Build", build),
			extFact(t, "Author", rev.GetAuthor()),
			extFact(t, "License", rev.GetLicense()),
			extFact(t, "Source", source),
			extFact(t, "Works with", strings.Join(rev.GetWorks(), ", ")),
			extFact(t, "Tags", strings.Join(rev.GetTags(), ", ")),
		),
		extGroup(t, "Permissions", extBullets(t, rev.GetGrants())...),
		extGroup(t, "Notes", extBullets(t, rev.GetNotes())...),
	)
}

// renderExtNeeds returns one field per environment variable the extension still needs.
func renderExtNeeds(t style.Theme, idPrefix string, needs []*extensionsv1.Need, values map[string]string, set func(map[string]string)) element.Node {
	var fields []element.Node
	for _, nd := range needs {
		key := idPrefix + nd.GetName()
		valueKey := nd.GetName()
		hint := nd.GetDescription()
		if nd.GetUrl() != "" {
			hint = strings.TrimSpace(hint + " " + nd.GetUrl())
		}
		fields = append(fields, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			extInput(t, key, nd.GetName(), "Set now or later", values[valueKey], func(v string) {
				next := map[string]string{}
				for k, old := range values {
					next[k] = old
				}
				next[valueKey] = v
				set(next)
			}, false, nd.GetSecret(), nil),
			kit.TextOrNil(hint, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		))
	}
	return extGroup(t, "Required values", fields...)
}

// renderExtActivation returns what an installed extension added and whether its servers connected.
func renderExtActivation(t style.Theme, act *extensionsv1.Activation) []element.Node {
	if act == nil {
		return nil
	}
	var commands []string
	for _, cmd := range act.GetCommands() {
		commands = append(commands, "/"+strings.TrimPrefix(cmd, "/"))
	}
	var servers []element.Node
	for _, sv := range act.GetServers() {
		dot, line := t.Success, fmt.Sprintf("%s · %s", sv.GetName(), kit.Plural(int(sv.GetTools()), "tool", "tools"))
		if !sv.GetConnected() {
			dot, line = t.Danger, strings.TrimSuffix(sv.GetName()+": "+sv.GetError(), ": ")
		}
		servers = append(servers, kit.StatusRow(dot, t.FG, line))
	}
	return []element.Node{
		extMessage(t, style.Danger, act.GetFailed()),
		extGroup(t, "Active now",
			extFact(t, "Commands", strings.Join(commands, ", ")),
			extFact(t, "Hooks", strings.Join(act.GetHooks(), ", ")),
			extFact(t, "Chat apps", strings.Join(act.GetApps(), ", ")),
			extFact(t, "Languages", strings.Join(act.GetLocales(), ", ")),
			extFact(t, "Skills", strings.Join(act.GetSkills(), ", ")),
		),
		extGroup(t, "MCP servers", servers...),
		extGroup(t, "Takes effect on the next response",
			extFact(t, "Tools", strings.Join(act.GetTools(), ", ")),
			extFact(t, "Prompts", strings.Join(act.GetPrompts(), ", ")),
		),
	}
}
