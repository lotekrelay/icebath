package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/fsx"
	extensionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/v1"
	profilev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// chooser asks where to install from: the catalog, an address, a folder on this computer, a pack or a profile distribution, or
// whether to only check a folder or a pack.
func (d extensionsDo) chooser() {
	w := d.w
	folder := w.T("A folder with an extension you develop")
	if !d.here {
		folder = w.T("Only a server on this computer reads its folders. Use an address for this server.")
	}
	options := []kit.Option{
		{Value: "catalog", Title: w.T("From the catalog"), About: w.T("The extensions icebath offers, reviewed and ready")},
		{Value: "address", Title: w.T("From an address"), About: w.T("A catalog name, owner/repo or a git address")},
		{Value: "folder", Title: w.T("From a folder on this computer"), About: folder, Off: !d.here},
		{Value: "pack", Title: w.T("From a pack"), About: w.T("Several extensions with their settings and skills at once")},
		{Value: "distribution", Title: w.T("From a profile distribution"), About: w.T("A whole profile from a folder on this computer or a git address")},
		{Value: "validate", Title: w.T("Only check a folder or a pack"), About: w.T("What would stop an install, without installing")},
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Install an extension"), Options: options, Close: close,
			Submit: func(_ context.Context, value string) error {
				switch value {
				case "catalog":
					d.show(extensionsCatalog, "")
				case "address":
					d.askSource()
				case "folder":
					d.askFolder()
				case "pack":
					d.askPack()
				case "distribution":
					d.askDistribution()
				case "validate":
					d.askValidate()
				}
				return nil
			}})
	})
}

// askSource asks for an extension's address and reviews it.
func (d extensionsDo) askSource() {
	w := d.w
	d.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Install from an address"), Hint: w.T("owner/repo"), Action: w.T("Review"), Close: close,
			About: w.T("A catalog name, owner/repo or a git address. Add @ and a branch, tag or commit to pin one, and # and a folder for an extension inside a repository."),
			Submit: func(ctx context.Context, source string) error {
				if strings.TrimSpace(source) == "" {
					return errors.New(w.T("Type where the extension is, such as owner/repo."))
				}
				return d.review(ctx, func(ctx context.Context, service extensionsService) (*extensionsv1.Review, error) {
					return service.Inspect(ctx, &extensionsv1.InspectRequest{Profile: d.profile, Source: strings.TrimSpace(source),
						RequestId: uuid.NewString()})
				})
			}})
	})
}

// askFolder asks for a folder on this computer that holds an extension and reviews it.
func (d extensionsDo) askFolder() {
	w := d.w
	d.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Install from a folder on this computer"), Hint: "~/code/my-extension",
			About:  w.T("The folder with the extension's manifest. icebath copies the folder now, and again on each update."),
			Action: w.T("Review"), Close: close,
			Submit: func(ctx context.Context, text string) error {
				if strings.TrimSpace(text) == "" {
					return errors.New(w.T("Type the folder the extension is in, such as ~/code/my-extension."))
				}
				path, ok := extensionsLocal(d.app.Folder, text)
				if !ok {
					return errors.New(w.T("No folder %s exists on this computer.", cmp.Or(path, text)))
				}
				return d.review(ctx, func(ctx context.Context, service extensionsService) (*extensionsv1.Review, error) {
					return service.Inspect(ctx, &extensionsv1.InspectRequest{Profile: d.profile, Source: path, RequestId: uuid.NewString()})
				})
			}})
	})
}

// extensionsService is the extension service client.
type extensionsService interface {
	Inspect(context.Context, *extensionsv1.InspectRequest) (*extensionsv1.Review, error)
	Update(context.Context, *extensionsv1.UpdateRequest) (*extensionsv1.Review, error)
}

// review asks the server for a review with ask and shows it, so the user decides whether to install.
func (d extensionsDo) review(ctx context.Context, ask func(ctx context.Context, service extensionsService) (*extensionsv1.Review, error)) error {
	review, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.Review, error) {
		return ask(ctx, d.service(conn))
	})
	if err != nil {
		return err
	}
	d.nav.Ask(func(close func()) m.Node { return d.reviewSheet(review, close) })
	return nil
}

// inspect reviews the extension source names, in the background, and shows the review.
func (d extensionsDo) inspect(source string) {
	d.run.Do(d.w.T("Extensions"), func(ctx context.Context, _ core.Conn) error {
		return d.review(ctx, func(ctx context.Context, service extensionsService) (*extensionsv1.Review, error) {
			return service.Inspect(ctx, &extensionsv1.InspectRequest{Profile: d.profile, Source: source, RequestId: uuid.NewString()})
		})
	})
}

// update fetches the extension name again from where it came from, and shows the review of the update.
func (d extensionsDo) update(name string) {
	d.run.Do(d.w.T("Extensions"), func(ctx context.Context, _ core.Conn) error {
		return d.review(ctx, func(ctx context.Context, service extensionsService) (*extensionsv1.Review, error) {
			return service.Update(ctx, &extensionsv1.UpdateRequest{Profile: d.profile, Name: name, RequestId: uuid.NewString()})
		})
	})
}

// reviewSheet draws the review of an extension: what it is, what it asks for, what the security scan found, and the values it needs.
// Installing sends the values, and closing the dialog without installing discards the review on the server.
func (d extensionsDo) reviewSheet(r *extensionsv1.Review, close func()) m.Node {
	return extensionsReview(extensionsReviewProps{do: d, review: r, close: close})
}

// extensionsReviewProps configure one extension's review.
type extensionsReviewProps struct {
	// do is how the view acts
	do extensionsDo
	// review is the review the server staged
	review *extensionsv1.Review
	// close closes the dialog
	close func()
}

// extensionsReview draws the review of one extension before it installs or updates.
var extensionsReview = m.Component(func(c *m.Ctx, p extensionsReviewProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	d, r := p.do, p.review
	title := cmp.Or(r.GetTitle(), r.GetName())
	format := ""
	if r.GetPortable() {
		format = w.T("Agent Plugins manifest")
	}
	warns := make([]m.Node, 0, 5)
	say := func(tone core.Tone, text string) {
		warns = append(warns, m.Text(text, m.NewStyle().FGColor(kit.Tone(th, tone)).WrapMode(m.WrapWord)).Key(text))
	}
	if r.GetDangerous() {
		say(core.ToneError, w.T("The security scan found dangerous content in this extension."))
	} else if r.GetCaution() {
		say(core.ToneWarn, w.T("The security scan found something worth a look before you install."))
	}
	if r.GetWidened() {
		say(core.ToneWarn, w.T("This version asks for more than the version installed: more files, hosts, variables or capabilities."))
	}
	if r.GetReplaces() {
		say(core.ToneInfo, w.T("It replaces version %s, which is installed.", cmp.Or(r.GetReplacedVersion(), "?")))
	}
	if r.GetBuilds() {
		say(core.ToneInfo, w.T("Its Go source is compiled while it installs."))
	}
	body := []m.Node{
		kit.Heading(th, strings.TrimSpace(title+" "+r.GetVersion()), r.GetDescription()),
		m.Col(m.Props{Style: m.NewStyle().WPct(100)}, warns...),
		kit.Facts([]kit.Fact{
			{Name: w.T("Name"), Value: r.GetName(), Code: true},
			{Name: w.T("Runs as"), Value: extensionsRuntime(w, r.GetRuntime())},
			{Name: w.T("Comes from"), Value: extensionsSource(w, r.GetSource())},
			{Name: w.T("Address"), Value: r.GetUrl(), Code: true},
			{Name: w.T("Commit"), Value: extensionsCommit(r.GetCommit()), Code: true},
			{Name: w.T("Reviewed as"), Value: cmp.Or(r.GetTier(), w.T("Not reviewed by the catalog"))},
			{Name: w.T("Author"), Value: r.GetAuthor()},
			{Name: w.T("License"), Value: r.GetLicense()},
			{Name: w.T("Tags"), Value: strings.Join(r.GetTags(), ", ")},
			{Name: w.T("Works with"), Value: strings.Join(r.GetWorks(), ", ")},
			{Name: w.T("Format"), Value: format},
		}),
		kit.Part(th, w.T("It asks for"), kit.Items(th, core.ToneWarn, r.GetGrants()...)),
		kit.Part(th, w.T("Security scan"), kit.Quiet(th, r.GetReport())),
		kit.Part(th, w.T("Notes"), kit.Items(th, core.ToneInfo, r.GetNotes()...)),
	}
	fields := make([]kit.Field, 0, len(r.GetMissing())+1)
	for _, need := range r.GetMissing() {
		kind := kit.FieldText
		if need.GetSecret() {
			kind = kit.FieldSecret
		}
		help := strings.TrimSpace(need.GetDescription() + " " + need.GetUrl())
		fields = append(fields, kit.Field{Key: need.GetName(), Label: need.GetName(), Help: help, Kind: kind,
			Hint: w.T("Leave it blank to set it later")})
	}
	if r.GetDangerous() {
		fields = append(fields, kit.Field{Key: "\x00anyway", Label: w.T("Install it despite the dangerous findings"), Kind: kit.FieldToggle,
			Value: "false"})
	}
	heading, action := w.T("Install %s?", title), w.T("Install")
	if r.GetReplaces() {
		heading, action = w.T("Update %s?", title), w.T("Update")
	}
	return extensionsSheet(extensionsSheetProps{
		title: heading, body: body, fields: fields, action: action, danger: r.GetDangerous(), close: p.close,
		dismiss: func() {
			token := r.GetToken()
			go func() {
				_, _ = core.Call(d.app, func(ctx context.Context, conn core.Conn) (*extensionsv1.CancelResponse, error) {
					return d.service(conn).Cancel(ctx, &extensionsv1.CancelRequest{Profile: d.profile, Token: token})
				})
			}()
		},
		submit: func(ctx context.Context, values map[string]string) error {
			anyway := values["\x00anyway"] == "true"
			if r.GetDangerous() && !anyway {
				return errors.New(w.T("The security scan found dangerous content. Turn on the switch to install it anyway."))
			}
			sent := map[string]string{}
			for _, need := range r.GetMissing() {
				if value := strings.TrimSpace(values[need.GetName()]); value != "" {
					sent[need.GetName()] = value
				}
			}
			answer, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.InstallResponse, error) {
				return d.service(conn).Install(ctx, &extensionsv1.InstallRequest{Profile: d.profile, Token: r.GetToken(), Values: sent,
					Anyway: anyway, RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			d.reread()
			d.installed(cmp.Or(answer.GetExtension().GetTitle(), title), answer.GetActivation())
			return nil
		},
	})
})

// installed tells the user what the extension title does once it installed: what is live at once, what the open sessions pick up
// with their next reply, and why it did not load when it did not.
func (d extensionsDo) installed(title string, a *extensionsv1.Activation) {
	text := extensionsActivation(d.w, a)
	if text == "" {
		d.app.Notify(core.Note{Tone: core.ToneGood, Title: d.w.T("Extensions"), Text: d.w.T("%s is installed.", title)})
		return
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Show(kit.ShowProps{Title: d.w.T("%s is installed", title), Prose: text, Failed: a.GetFailed() != "", Close: close})
	})
}

// extensionsActivation writes what an extension that loaded does, as Markdown, and nothing when it says nothing.
func extensionsActivation(w *lang.Language, a *extensionsv1.Activation) string {
	var lines []string
	add := func(title string, names []string) {
		if len(names) > 0 {
			lines = append(lines, "- "+title+": "+strings.Join(names, ", "))
		}
	}
	commands := make([]string, 0, len(a.GetCommands()))
	for _, name := range a.GetCommands() {
		commands = append(commands, "/"+name)
	}
	servers := make([]string, 0, len(a.GetServers()))
	for _, server := range a.GetServers() {
		if server.GetConnected() {
			servers = append(servers, server.GetName()+" ("+w.N(server.GetTools(), "%d tool", "%d tools", server.GetTools())+")")
		} else {
			servers = append(servers, server.GetName()+" ("+cmp.Or(server.GetError(), w.T("not connected"))+")")
		}
	}
	add(w.T("Slash commands"), commands)
	add(w.T("Hooks"), a.GetHooks())
	add(w.T("Chat apps"), a.GetApps())
	add(w.T("Languages"), a.GetLocales())
	add(w.T("Skills"), a.GetSkills())
	add(w.T("MCP servers"), servers)
	add(w.T("Tools, starting with the next reply"), a.GetTools())
	add(w.T("Prompt parts, starting with the next reply"), a.GetPrompts())
	parts := make([]string, 0, 3)
	if a.GetFailed() != "" {
		parts = append(parts, "**"+w.T("It did not load")+"**: "+a.GetFailed())
	}
	if a.GetNotice() != "" {
		parts = append(parts, a.GetNotice())
	}
	if len(lines) > 0 {
		parts = append(parts, strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

// check asks the server which installed extensions have an update, so the list shows them as outdated, and tells the user how many.
func (d extensionsDo) check() {
	var answer *extensionsv1.CheckUpdatesResponse
	d.run.Do(d.w.T("Extensions"), func(ctx context.Context, conn core.Conn) error {
		var err error
		answer, err = d.service(conn).CheckUpdates(ctx, &extensionsv1.CheckUpdatesRequest{Profile: d.profile})
		return err
	}, func() {
		w := d.w
		count := len(answer.GetUpdates())
		text := w.N(count, "%d extension has an update.", "%d extensions have an update.", count)
		if count == 0 {
			text = w.T("Every extension is up to date.")
		}
		tone := core.ToneGood
		if answer.GetError() != "" {
			text, tone = text+" "+answer.GetError(), core.ToneWarn
		}
		d.app.Notify(core.Note{Tone: tone, Title: w.T("Extensions"), Text: text, Key: "extensions:updates"})
	})
}

// updates plans an update for every installed extension and asks whether to apply the planned moves.
func (d extensionsDo) updates() {
	var plan *extensionsv1.UpdateAllResponse
	d.run.Do(d.w.T("Extensions"), func(ctx context.Context, conn core.Conn) error {
		var err error
		plan, err = d.service(conn).UpdateAll(ctx, &extensionsv1.UpdateAllRequest{Profile: d.profile, RequestId: uuid.NewString()})
		return err
	}, func() {
		d.nav.Ask(func(close func()) m.Node {
			return extensionsUpdates(extensionsUpdatesProps{do: d, plan: plan, close: close})
		})
	})
}

// extensionsUpdatesProps configure the update plan dialog.
type extensionsUpdatesProps struct {
	// do is how the view acts
	do extensionsDo
	// plan is what the server plans
	plan *extensionsv1.UpdateAllResponse
	// close closes the dialog
	close func()
}

// extensionsUpdates draws the update plan: the moves, the skipped extensions with each reason, and the count already up to date, and
// applies the moves one by one when the user asks.
var extensionsUpdates = m.Component(func(c *m.Ctx, p extensionsUpdatesProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	d, plan := p.do, p.plan
	moves := make([]string, 0, len(plan.GetMovable()))
	for _, move := range plan.GetMovable() {
		moves = append(moves, move.GetName()+": "+extensionsMove(w, move.GetFrom(), move.GetTo())+", "+extensionsSource(w, move.GetSource()))
	}
	skips := make([]string, 0, len(plan.GetSkipped()))
	for _, skip := range plan.GetSkipped() {
		skips = append(skips, skip.GetName()+": "+skip.GetReason())
	}
	current := ""
	if plan.GetCurrent() > 0 {
		current = w.N(plan.GetCurrent(), "%d extension is up to date.", "%d extensions are up to date.", plan.GetCurrent())
	}
	body := []m.Node{
		kit.Part(th, w.T("Updates"), kit.Items(th, core.ToneGood, moves...)),
		kit.Part(th, w.T("Not updated"), kit.Items(th, core.ToneWarn, skips...)),
		kit.Quiet(th, current),
	}
	if plan.GetError() != "" {
		body = append(body, m.Text(plan.GetError(), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	if len(moves) == 0 {
		body = append(body, kit.Quiet(th, w.T("Nothing is to update.")))
		return extensionsSheet(extensionsSheetProps{title: w.T("Updates"), body: body, action: w.T("Close"), close: p.close,
			submit: func(context.Context, map[string]string) error { return nil }})
	}
	return extensionsSheet(extensionsSheetProps{
		title: w.N(len(moves), "Update %d extension?", "Update %d extensions?", len(moves)), body: body, action: w.T("Update all"),
		close: p.close,
		submit: func(ctx context.Context, _ map[string]string) error {
			done, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.UpdateAllResponse, error) {
				return d.service(conn).UpdateAll(ctx, &extensionsv1.UpdateAllRequest{Profile: d.profile, Apply: true, RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			d.reread()
			lines := make([]string, 0, len(done.GetOutcomes()))
			failed := false
			for _, outcome := range done.GetOutcomes() {
				failed = failed || outcome.GetStatus() == "failed"
				line := "- **" + outcome.GetName() + "**: " + extensionsOutcome(w, outcome.GetStatus())
				if outcome.GetDetail() != "" {
					line += ". " + outcome.GetDetail()
				}
				if notice := outcome.GetActivation().GetNotice(); notice != "" {
					line += " " + notice
				}
				lines = append(lines, line)
			}
			d.nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: w.T("Updates"), Prose: cmp.Or(strings.Join(lines, "\n"), w.T("Nothing was updated.")),
					Failed: failed, Close: close})
			})
			return nil
		},
	})
})

// extensionsOutcome says how one extension's update ended, by its status.
func extensionsOutcome(w *lang.Language, status string) string {
	switch status {
	case "updated":
		return w.T("Updated")
	case "current":
		return w.T("Already up to date")
	case "review":
		return w.T("Waits for your review: update it individually")
	case "failed":
		return w.T("Failed")
	}
	return status
}

// askPack asks for a pack file or a pack's HTTPS address, and shows the install preview.
func (d extensionsDo) askPack() {
	w := d.w
	d.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Install a pack"), Hint: "https://example.com/team-pack.yaml", Action: w.T("Review"),
			About: w.T("A pack file on the host, or its HTTPS address. Nothing installs before you agree."), Close: close,
			Submit: func(ctx context.Context, source string) error {
				if strings.TrimSpace(source) == "" {
					return errors.New(w.T("Type the pack file or its address, such as https://example.com/team-pack.yaml."))
				}
				return d.packReview(ctx, source)
			}})
	})
}

// showPack shows what installing the pack at source does, in the background.
func (d extensionsDo) showPack(source string) {
	d.run.Do(d.w.T("Extensions"), func(ctx context.Context, _ core.Conn) error { return d.packReview(ctx, source) })
}

// packReview asks the server to stage the pack at source and shows its review.
func (d extensionsDo) packReview(ctx context.Context, source string) error {
	source = strings.TrimSpace(source)
	if d.here && !strings.Contains(source, "://") {
		if path, err := extensionsFile(d.app.Folder, source); err == nil {
			source = path
		}
	}
	review, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.PackReview, error) {
		return d.service(conn).ShowPack(ctx, &extensionsv1.ShowPackRequest{Profile: d.profile, Source: source, RequestId: uuid.NewString()})
	})
	if err != nil {
		return err
	}
	d.nav.Ask(func(close func()) m.Node {
		return extensionsPack(extensionsPackProps{do: d, review: review, close: close})
	})
	return nil
}

// extensionsFile returns the file text names on this computer, with a leading ~ for the home folder and a relative path read from
// folder, when such a file exists.
func extensionsFile(folder, text string) (string, error) {
	path, _ := extensionsLocal(folder, text)
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", errors.New(path)
	}
	return path, nil
}

// extensionsPackProps configure a pack's review.
type extensionsPackProps struct {
	// do is how the view acts
	do extensionsDo
	// review is the pack the server staged
	review *extensionsv1.PackReview
	// close closes the dialog
	close func()
}

// extensionsPack draws the review of a pack: each extension it installs with its own review, the settings it seeds and the skills it
// brings, and asks for the values its extensions need and the approvals some of them ask for.
var extensionsPack = m.Component(func(c *m.Ctx, p extensionsPackProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	d, r := p.do, p.review
	line := func(key string, tone core.Tone, text, note string) m.Node {
		return m.Row(m.Props{Key: key, Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Dot(th, tone),
			m.Text(kit.Clean(text), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord).Shrink(1).MinW(0)),
			m.Text(kit.Clean(note), m.NewStyle().FGColor(kit.Tone(th, tone)).WrapMode(m.WrapWord).Flex(1).MinW(0)),
		)
	}
	var parts, settings, skills []m.Node
	var fields []kit.Field
	for _, part := range r.GetParts() {
		title := cmp.Or(part.GetTitle(), part.GetName(), part.GetShown())
		tone, note := core.ToneGood, w.T("installs")
		switch {
		case part.GetProblem() != "":
			tone, note = core.ToneError, part.GetProblem()
		case part.GetInstalled():
			tone, note = core.ToneInfo, w.T("already installed")
		case part.GetReview().GetDangerous():
			tone, note = core.ToneError, w.T("the security scan found dangerous content")
		case part.GetReview().GetCaution() || len(part.GetAsks()) > 0:
			tone, note = core.ToneWarn, strings.Join(part.GetAsks(), " ")
		}
		parts = append(parts, line("part:"+part.GetShown(), tone, strings.TrimSpace(title+" "+part.GetRef()), note))
		for _, grant := range part.GetReview().GetGrants() {
			parts = append(parts, m.Text("  "+kit.Clean(grant), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)).Key("grant:"+part.GetName()+grant))
		}
		for _, need := range part.GetReview().GetMissing() {
			kind := kit.FieldText
			if need.GetSecret() {
				kind = kit.FieldSecret
			}
			fields = append(fields, kit.Field{Key: "value\x00" + part.GetName() + "\x00" + need.GetName(), Label: title + ": " + need.GetName(),
				Help: strings.TrimSpace(need.GetDescription() + " " + need.GetUrl()), Kind: kind, Hint: w.T("Leave it blank to set it later")})
		}
		if len(part.GetAsks()) > 0 && part.GetProblem() == "" && !part.GetInstalled() {
			fields = append(fields, kit.Field{Key: "agree\x00" + part.GetName(), Kind: kit.FieldToggle, Value: "false",
				Label: w.T("Install %s: %s", title, strings.Join(part.GetAsks(), " "))})
		}
		if part.GetReview().GetDangerous() && part.GetProblem() == "" && !part.GetInstalled() {
			fields = append(fields, kit.Field{Key: "anyway\x00" + part.GetName(), Kind: kit.FieldToggle, Value: "false",
				Label: w.T("Install %s despite the dangerous findings", title)})
		}
	}
	for _, setting := range r.GetSettings() {
		tone, note := core.ToneGood, extensionsMove(w, setting.GetFrom(), setting.GetTo())
		switch {
		case setting.GetProblem() != "":
			tone, note = core.ToneError, setting.GetProblem()
		case setting.GetKept():
			tone, note = core.ToneInfo, w.T("your value stays")
		}
		settings = append(settings, line("setting:"+setting.GetKey(), tone, cmp.Or(setting.GetTitle(), setting.GetKey())+" ("+setting.GetExtension()+")", note))
	}
	for _, skill := range r.GetSkills() {
		tone, note := core.ToneGood, strings.TrimSpace(skill.GetSource()+" "+skill.GetTrust())
		switch {
		case skill.GetProblem() != "":
			tone, note = core.ToneError, skill.GetProblem()
		case skill.GetInstalled():
			tone, note = core.ToneInfo, w.T("already installed")
		}
		skills = append(skills, line("skill:"+skill.GetId(), tone, cmp.Or(skill.GetName(), skill.GetId()), note))
	}
	body := []m.Node{
		kit.Heading(th, strings.TrimSpace(r.GetName()+" "+r.GetVersion()), r.GetDescription()),
		kit.Facts([]kit.Fact{
			{Name: w.T("Author"), Value: r.GetAuthor()},
			{Name: w.T("From"), Value: r.GetSource(), Code: true},
		}),
		kit.Part(th, w.T("Extensions"), extensionsNodes(parts)),
		kit.Part(th, w.T("Settings"), extensionsNodes(settings)),
		kit.Part(th, w.T("Skills"), extensionsNodes(skills)),
	}
	return extensionsSheet(extensionsSheetProps{
		title: w.T("Install the pack %s?", r.GetName()), body: body, fields: fields, action: w.T("Install"), close: p.close,
		dismiss: func() {
			token := r.GetToken()
			go func() {
				_, _ = core.Call(d.app, func(ctx context.Context, conn core.Conn) (*extensionsv1.CancelPackResponse, error) {
					return d.service(conn).CancelPack(ctx, &extensionsv1.CancelPackRequest{Profile: d.profile, Token: token})
				})
			}()
		},
		submit: func(ctx context.Context, values map[string]string) error {
			request := &extensionsv1.InstallPackRequest{Profile: d.profile, Token: r.GetToken(), Values: map[string]*extensionsv1.PackValues{},
				RequestId: uuid.NewString()}
			for key, value := range values {
				bits := strings.Split(key, "\x00")
				switch {
				case len(bits) == 3 && bits[0] == "value" && strings.TrimSpace(value) != "":
					held := request.Values[bits[1]]
					if held == nil {
						held = &extensionsv1.PackValues{Values: map[string]string{}}
						request.Values[bits[1]] = held
					}
					held.Values[bits[2]] = strings.TrimSpace(value)
				case len(bits) == 2 && bits[0] == "agree" && value == "true":
					request.Agreed = append(request.Agreed, bits[1])
				case len(bits) == 2 && bits[0] == "anyway" && value == "true":
					request.Anyway = append(request.Anyway, bits[1])
				}
			}
			answer, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.InstallPackResponse, error) {
				return d.service(conn).InstallPack(ctx, request)
			})
			if err != nil {
				return err
			}
			d.reread()
			d.steps(w.T("The pack %s", r.GetName()), answer.GetSteps())
			return nil
		},
	})
})

// extensionsNodes returns nodes as one column, and nil when there are none, so a part without them is left out.
func extensionsNodes(nodes []m.Node) m.Node {
	if len(nodes) == 0 {
		return nil
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, nodes...)
}

// steps shows what installing or removing a pack did, step by step.
func (d extensionsDo) steps(title string, steps []*extensionsv1.PackStep) {
	lines := make([]string, 0, len(steps))
	failed := false
	for _, step := range steps {
		failed = failed || !step.GetDone()
		mark := d.w.T("done")
		if !step.GetDone() {
			mark = d.w.T("failed")
		}
		lines = append(lines, "- **"+step.GetPart()+"** ("+mark+"): "+step.GetSaid())
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Show(kit.ShowProps{Title: title, Prose: cmp.Or(strings.Join(lines, "\n"), d.w.T("Nothing was changed.")), Failed: failed,
			Close: close})
	})
}

// exportPack asks how to export the profile as a pack, and shows the pack.
func (d extensionsDo) exportPack() {
	w := d.w
	d.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Export a pack"), Action: w.As("verb", "Export"), Close: close,
			About: w.T("A pack has this profile's pinned extensions, its settings that differ from the defaults, and its hub skills, so another profile installs them at once."),
			Fields: []kit.Field{
				{Key: "name", Label: w.T("Name"), Hint: "my-icebath-pack"},
				{Key: "on", Label: w.T("Only the extensions that are on"), Kind: kit.FieldToggle, Value: "false"},
				{Key: "path", Label: w.T("File to write it to"), Hint: "~/my-icebath-pack.yaml",
					Help: w.T("Leave it blank to only show the pack.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				path := strings.TrimSpace(values["path"])
				request := &extensionsv1.ExportPackRequest{Profile: d.profile, Name: strings.TrimSpace(values["name"]), On: values["on"] == "true"}
				if d.here && path != "" {
					request.Path, _ = extensionsLocal(d.app.Folder, path)
				}
				answer, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.ExportPackResponse, error) {
					return d.service(conn).ExportPack(ctx, request)
				})
				if err != nil {
					return err
				}
				written := answer.GetPath()
				if !d.here && path != "" {
					local, _ := extensionsLocal(d.app.Folder, path)
					if err := fsx.Write(local, []byte(answer.GetText()), 0o644); err != nil {
						return errors.New(w.T("The pack cannot be saved to %s: %s.", kit.Tilde(local), skillsReason(err)))
					}
					written = local
				}
				text := "```yaml\n" + answer.GetText() + "\n```"
				if len(answer.GetLeft()) > 0 {
					text += "\n\n**" + w.T("Excluded") + "**\n\n- " + strings.Join(answer.GetLeft(), "\n- ")
				}
				if written != "" {
					text = w.T("Written to %s.", kit.Tilde(written)) + "\n\n" + text
				}
				d.nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: cmp.Or(request.GetName(), "my-icebath-pack"), Prose: text, Close: close})
				})
				return nil
			}})
	})
}

// askValidate asks for a folder or a pack file to check against the install rules.
func (d extensionsDo) askValidate() {
	w := d.w
	d.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Check a folder or a pack"), Hint: "~/code/my-extension", Action: w.T("Check"),
			About: w.T("An extension folder or a pack file on the host. icebath loads it on trial and reports what an install would refuse or warn about, without changing the profile."),
			Close: close,
			Submit: func(ctx context.Context, path string) error {
				if strings.TrimSpace(path) == "" {
					return errors.New(w.T("Type the folder or the pack file to check, such as ~/code/my-extension."))
				}
				answer, err := d.validated(ctx, path)
				if err != nil {
					return err
				}
				d.verdict(answer)
				return nil
			}})
	})
}

// validate checks the folder or the pack file at path in the background, and shows the verdict.
func (d extensionsDo) validate(path string) {
	var answer *extensionsv1.ValidateResponse
	d.run.Do(d.w.T("Extensions"), func(ctx context.Context, _ core.Conn) error {
		var err error
		answer, err = d.validated(ctx, path)
		return err
	}, func() { d.verdict(answer) })
}

// validated asks the server to check the folder or the pack file at path, a path this computer reads when the server runs here.
func (d extensionsDo) validated(ctx context.Context, path string) (*extensionsv1.ValidateResponse, error) {
	path = strings.TrimSpace(path)
	if d.here {
		path, _ = extensionsLocal(d.app.Folder, path)
	}
	return core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.ValidateResponse, error) {
		return d.service(conn).Validate(ctx, &extensionsv1.ValidateRequest{Profile: d.profile, Path: path})
	})
}

// verdict shows whether an install would go ahead after the check, and every finding, most serious first.
func (d extensionsDo) verdict(answer *extensionsv1.ValidateResponse) {
	w := d.w
	head := w.T("An install would go ahead.")
	switch answer.GetVerdict() {
	case extensionsv1.Verdict_VERDICT_WARNED:
		head = w.T("An install would go ahead, with warnings to review.")
	case extensionsv1.Verdict_VERDICT_REFUSED:
		head = w.T("An install would be refused.")
	}
	parts := []string{"**" + head + "**"}
	what := w.T("Extension")
	if answer.GetPack() {
		what = w.T("Pack")
	}
	parts = append(parts, what+": "+strings.TrimSpace(cmp.Or(answer.GetTitle(), answer.GetName())+" "+kit.Tilde(answer.GetPath())))
	var findings []string
	for _, finding := range answer.GetFindings() {
		level := w.As("severity", "Note")
		switch finding.GetLevel() {
		case extensionsv1.FindingLevel_FINDING_LEVEL_WARNED:
			level = w.T("Warning")
		case extensionsv1.FindingLevel_FINDING_LEVEL_REFUSED:
			level = w.T("Refused")
		}
		where := finding.GetFile()
		if finding.GetLine() > 0 {
			where += ":" + w.Number(finding.GetLine())
		}
		item := "- **" + level + "**: " + finding.GetText()
		if where != "" {
			item += " (`" + where + "`)"
		}
		findings = append(findings, item)
	}
	if len(findings) > 0 {
		parts = append(parts, strings.Join(findings, "\n"))
	}
	var registered []string
	for _, group := range answer.GetRegistered() {
		registered = append(registered, "- "+group.GetNoun()+": "+strings.Join(group.GetNames(), ", "))
	}
	if len(registered) > 0 {
		parts = append(parts, "**"+w.T("It registered")+"**\n\n"+strings.Join(registered, "\n"))
	}
	if len(answer.GetAllows()) > 0 {
		parts = append(parts, "**"+w.T("It asks for")+"**\n\n- "+strings.Join(answer.GetAllows(), "\n- "))
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Show(kit.ShowProps{Title: w.As("noun", "Check"), Prose: strings.Join(parts, "\n\n"),
			Failed: answer.GetVerdict() == extensionsv1.Verdict_VERDICT_REFUSED, Close: close})
	})
}

// askDistribution asks for a profile distribution, plans its install and shows the plan.
func (d extensionsDo) askDistribution() {
	w := d.w
	d.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Install a profile distribution"), Hint: "~/code/my-distribution", Action: w.As("verb", "Plan"),
			About: w.T("A distribution is a whole profile: its soul, settings, skills and scheduled jobs. Give a folder on this computer, a git address or owner/repo."),
			Close: close,
			Submit: func(ctx context.Context, text string) error {
				if strings.TrimSpace(text) == "" {
					return errors.New(w.T("Type the distribution's folder or address, such as owner/repo."))
				}
				request := &profilev1.PlanRequest{}
				path, local := extensionsLocal(d.app.Folder, text)
				switch {
				case local && d.here:
					request.Source = path
				case local:
					client := d.app.Client()
					if client == nil {
						return core.ErrOffline
					}
					uploaded, err := client.UploadDistribution(ctx, path, nil)
					if err != nil {
						return err
					}
					request.Upload = uploaded.ID
				default:
					request.Source = strings.TrimSpace(text)
				}
				answer, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*profilev1.PlanResponse, error) {
					return profilev1connect.NewProfileServiceClient(conn).Plan(ctx, request)
				})
				if err != nil {
					return err
				}
				d.nav.Ask(func(close func()) m.Node {
					return extensionsDistribution(extensionsDistributionProps{do: d, plan: answer.GetPlan(), source: request.GetSource(),
						upload: request.GetUpload(), close: close})
				})
				return nil
			}})
	})
}

// extensionsDistributionProps configure a distribution's install plan.
type extensionsDistributionProps struct {
	// do is how the view acts
	do extensionsDo
	// plan is what installing the distribution would do
	plan *profilev1.Plan
	// source and upload give the distribution's origin: an address or a server folder, or an upload from this computer
	source, upload string
	// close closes the dialog
	close func()
}

// extensionsDistribution draws what installing a distribution would do, and installs it as the profile the user names.
var extensionsDistribution = m.Component(func(c *m.Ctx, p extensionsDistributionProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	d, plan := p.do, p.plan
	manifest := plan.GetManifest()
	var env []string
	for _, need := range manifest.GetEnv() {
		state := w.As("state", "set")
		switch {
		case !need.GetSet() && need.GetRequired():
			state = w.T("needed")
		case !need.GetSet():
			state = w.T("optional")
		}
		env = append(env, need.GetName()+" ("+state+"): "+need.GetDescription())
	}
	notes := make([]string, 0, 3)
	if plan.GetExisting() {
		notes = append(notes, w.T("A profile with this name exists. Installing over it replaces the files the distribution owns."))
	}
	if plan.GetPreservesConfig() {
		notes = append(notes, w.T("The profile's own settings file is kept."))
	}
	if plan.GetHasCron() {
		notes = append(notes, w.T("It brings scheduled jobs."))
	}
	body := []m.Node{
		kit.Heading(th, strings.TrimSpace(manifest.GetName()+" "+manifest.GetVersion()), manifest.GetDescription()),
		kit.Facts([]kit.Fact{
			{Name: w.T("From"), Value: plan.GetProvenance()},
			{Name: w.T("Into"), Value: kit.Tilde(plan.GetTarget()), Code: true},
			{Name: w.T("Author"), Value: manifest.GetAuthor()},
			{Name: w.T("License"), Value: manifest.GetLicense()},
			{Name: w.T("Needs icebath"), Value: manifest.GetRequires()},
		}),
		kit.Items(th, core.ToneWarn, notes...),
		kit.Part(th, w.T("Variables"), kit.Items(th, core.ToneInfo, env...)),
	}
	fields := []kit.Field{{Key: "name", Label: w.T("Profile name"), Value: manifest.GetName()}}
	if plan.GetExisting() {
		fields = append(fields, kit.Field{Key: "force", Label: w.T("Install over the existing profile"), Kind: kit.FieldToggle, Value: "false"})
	}
	return extensionsSheet(extensionsSheetProps{
		title: w.T("Install the distribution %s?", manifest.GetName()), body: body, fields: fields, action: w.T("Install"),
		danger: plan.GetExisting(), close: p.close,
		submit: func(ctx context.Context, values map[string]string) error {
			name := strings.TrimSpace(values["name"])
			if name == "" {
				return errors.New(w.T("%s is needed.", w.T("Profile name")))
			}
			answer, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*profilev1.InstallResponse, error) {
				return profilev1connect.NewProfileServiceClient(conn).Install(ctx, &profilev1.InstallRequest{Source: p.source, Upload: p.upload,
					Name: name, Force: values["force"] == "true", RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			made := cmp.Or(answer.GetPlan().GetManifest().GetName(), name)
			d.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Profiles"), Text: w.T("The distribution is installed as the profile %s.", made)})
			d.nav.Open("profiles", made)
			return nil
		},
	})
})

// extensionsSheetProps configure a dialog that shows terms to agree to and asks for values beside them.
type extensionsSheetProps struct {
	// title asks the question
	title string
	// body is what the user reads before they agree
	body []m.Node
	// fields are the values the dialog asks for: text, secrets and switches
	fields []kit.Field
	// action labels the button that goes ahead, and danger marks it as one that can do harm
	action string
	danger bool
	// submit takes the values by field key. On a failure the dialog stays open and shows the error
	submit func(ctx context.Context, values map[string]string) error
	// dismiss hears that the user closed the dialog without going ahead. Nil hears nothing
	dismiss func()
	// close closes the dialog
	close func()
}

// extensionsSheet draws a dialog that leads with terms for the user to accept, asks for the values beside them, and goes ahead.
var extensionsSheet = m.Component(func(c *m.Ctx, p extensionsSheetProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	win := m.UseWindowSize(c)
	values, setValues := m.UseStateInit(c, func() map[string]string {
		first := make(map[string]string, len(p.fields))
		for _, field := range p.fields {
			first[field.Key] = field.Value
		}
		return first
	})
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	set := func(key, value string) {
		next := maps.Clone(values)
		next[key] = value
		setValues(next)
		setProblem("")
	}
	dismiss := func() {
		if busy {
			return
		}
		if p.dismiss != nil {
			p.dismiss()
		}
		p.close()
	}
	send := func() {
		if busy {
			return
		}
		setBusy(true)
		setProblem("")
		go func() {
			if err := p.submit(app.Context(), values); err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			p.close()
		}()
	}
	rows := make([]m.Node, 0, len(p.body)+len(p.fields)+1)
	rows = append(rows, p.body...)
	typed := false
	for _, field := range p.fields {
		key, value := field.Key, values[field.Key]
		id := "sheet-" + strings.ReplaceAll(key, "\x00", "-")
		var control m.Node
		switch field.Kind {
		case kit.FieldToggle:
			on := value == "true"
			control = m.Switch(m.SwitchProps{ID: id, Checked: &on, Label: field.Label, OnChange: func(next bool) {
				if next {
					set(key, "true")
				} else {
					set(key, "false")
				}
			}})
		default:
			control = m.Input(m.InputProps{ID: id, AutoFocus: !typed, Value: &value, Placeholder: field.Hint, Password: field.Kind == kit.FieldSecret,
				OnChange: func(next string) { set(key, next) }, OnSubmit: func(string) { send() }, Style: m.NewStyle().WPct(100)})
			typed = true
		}
		part := make([]m.Node, 0, 3)
		if field.Kind != kit.FieldToggle {
			part = append(part, m.Text(field.Label, kit.Line().FGColor(th.FG)))
		}
		part = append(part, control)
		if field.Help != "" {
			part = append(part, m.Text(field.Help, m.NewStyle().FGColor(kit.Faint(th)).WrapMode(m.WrapWord)))
		}
		rows = append(rows, m.Col(m.Props{Key: key, Style: m.NewStyle().WPct(100)}, part...))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	role := m.RolePrimary
	if p.danger {
		role = m.RoleDanger
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 88), OnClose: dismiss, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "sheet-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: dismiss}),
			m.Button(m.ButtonProps{ID: "sheet-yes", Label: p.action, Variant: m.ButtonSolid, Role: role, Compact: true, AutoFocus: !typed,
				Loading: busy, OnClick: send}),
		),
	}, m.ScrollView(m.ScrollViewProps{ID: "sheet-body", Focusable: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})
