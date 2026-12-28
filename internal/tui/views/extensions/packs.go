package extensions

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type packsProps struct {
	desk
	marks string // Changes when an extension is added or removed, which can leave a pack incomplete
}

// packsTab lists the installed packs, and lets the user install, export and remove packs.
var packsTab = component.New(func(c *state.Ctx, props packsProps) element.Node {
	d := props.desk
	packs := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.PacksResponse, error) {
		return d.api().Packs(ctx, &extensionsv1.PacksRequest{Profile: d.profile})
	}, d.profile, props.marks)
	show := func(source string) {
		d.env.Push(kit.T("Review the pack"), packReviewPage(packReviewProps{desk: d, source: source, leave: func() { d.env.Back() },
			done: packs.Reload}))
	}
	return kit.Body(kit.BodyProps{
		Plain: true, Group: kit.T("Packs"),
		About: kit.T("A pack is a file that lists extensions, settings and skills to install together."),
		Actions: []kit.Action{
			{Label: kit.T("Install a pack"), Key: "a", Primary: true, Do: func() {
				d.env.Prompt(kit.Prompt{
					Title: kit.T("Install a pack"), Label: kit.T("Pack"), Placeholder: "https://...", Yes: kit.T("Review"),
					Hint: kit.T("The full path to a pack file on the server's computer, or its HTTPS address. Nothing is installed " +
						"until you have reviewed its contents."),
					Submit: func(_ context.Context, source string) error {
						show(strings.TrimSpace(source))
						return nil
					},
				})
			}},
			{Label: kit.T("Install from a file"), Key: "f", Hidden: !icebath.SameComputer(d.env.Client.Reach().Server), Do: func() {
				d.env.PickFile(kit.FilePick{Title: kit.T("Pack file"), Extensions: []string{".yaml", ".yml"},
					Pick: func(_ context.Context, path string) error {
						show(path)
						return nil
					}})
			}},
			{Label: kit.T("Export"), Key: "e", Do: func() { exportPack(d) }},
			{Label: kit.T("Reload"), Key: "r", Do: packs.Reload},
		},
	}, kit.Load(packs, func(r *extensionsv1.PacksResponse) element.Node {
		return kit.Table(kit.TableProps[*extensionsv1.Pack]{
			Label: kit.T("Installed packs"), Items: r.GetPacks(), Key: (*extensionsv1.Pack).GetName,
			Empty: kit.T("No packs are installed."),
			Columns: []kit.Column[*extensionsv1.Pack]{
				{Title: kit.T("Pack"), Width: style.Fr(2), Text: (*extensionsv1.Pack).GetName},
				{Title: kit.T("Version"), Width: 10, Text: (*extensionsv1.Pack).GetVersion},
				{Title: kit.T("Extensions"), Width: style.Fr(3), Text: func(p *extensionsv1.Pack) string { return list(p.GetParts()) }},
				{Title: kit.T("Missing"), Width: 9, Align: style.End,
					Text: func(p *extensionsv1.Pack) string { return count(len(p.GetGaps())) },
					Tone: func(*extensionsv1.Pack) style.Tone { return style.Warning }},
				{Title: kit.T("Installed"), Width: 16, Quiet: true,
					Text: func(p *extensionsv1.Pack) string { return short(p.GetInstalled()) }},
			},
			OnOpen: func(p *extensionsv1.Pack) { d.env.Show(p.GetName(), packFacts(p)) },
			Actions: func(p *extensionsv1.Pack) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Reinstall"), Key: "i", Hidden: p.GetSource() == "", Do: func() { show(p.GetSource()) }},
					{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Do: func() { removePack(d, p, packs.Reload) }},
				}
			},
		})
	}))
})

// packFacts shows an installed pack's contents and its missing parts.
func packFacts(p *extensionsv1.Pack) element.Node {
	return component.Col(component.Props{Gap: 1},
		sectionOf(kit.T("Missing"), bullets(p.GetGaps())),
		kit.Facts(
			kit.Fact{Label: kit.T("Version"), Value: p.GetVersion()},
			kit.Fact{Label: kit.T("Author"), Value: p.GetAuthor()},
			kit.Fact{Label: kit.T("Source"), Value: p.GetSource()},
			kit.Fact{Label: kit.T("Installed"), Value: when(p.GetInstalled())},
			kit.Fact{Label: kit.T("Extensions"), Value: list(p.GetParts())},
			kit.Fact{Label: kit.T("Extensions it installed"), Value: list(p.GetBrought())},
			kit.Fact{Label: kit.T("Skills it installed"), Value: list(p.GetSkills())},
			kit.Fact{Label: kit.T("Settings it changed"), Value: list(p.GetSeeded())},
			kit.Fact{Label: kit.T("Extensions only this pack needs"), Value: list(p.GetOnly())},
			kit.Fact{Label: kit.T("Skills only this pack needs"), Value: list(p.GetOnlySkills())},
		))
}

// removePack asks how to remove a pack, and shows the result for each part.
func removePack(d desk, p *extensionsv1.Pack, done func()) {
	hint := kit.T("This pack did not install anything that only it needs.")
	if only := slices.Concat(p.GetOnly(), p.GetOnlySkills()); len(only) > 0 {
		hint = kit.T("Also removes %s. If you leave this off, they stay installed.", list(only))
	}
	d.env.Ask(kit.T("Remove the pack %s", p.GetName()), kit.FormProps{
		Message: &extensionsv1.RemovePackRequest{Profile: d.profile, Name: p.GetName()}, Only: []string{"take"}, Yes: kit.T("Remove"),
		Tone:   style.Danger,
		Labels: map[string]string{"take": kit.T("Remove parts that only this pack needs")}, Hints: map[string]string{"take": hint},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.api().RemovePack(ctx, m.(*extensionsv1.RemovePackRequest))
			if err != nil {
				return err
			}
			done()
			if len(answer.GetSteps()) == 0 {
				d.env.Done(kit.T("The pack was removed"))
				return nil
			}
			d.env.Show(kit.T("The pack was removed"), steps(answer.GetSteps()))
			return nil
		},
	})
}

// steps shows the result for each part of a pack.
func steps(all []*extensionsv1.PackStep) element.Node {
	rows := make([]line, len(all))
	for i, s := range all {
		rows[i] = stepLine(s)
	}
	return lines(rows)
}

// stepLine returns the result for one part of a pack.
func stepLine(s *extensionsv1.PackStep) line {
	if s.GetDone() {
		return line{style.Success, "✓ " + s.GetPart() + ": " + s.GetSaid()}
	}
	return line{style.Danger, "✗ " + s.GetPart() + ": " + s.GetSaid()}
}

// exportPack asks how to export the profile's extensions as a pack, and shows the pack.
func exportPack(d desk) {
	d.env.Ask(kit.T("Export a pack"), kit.FormProps{
		Message: &extensionsv1.ExportPackRequest{Profile: d.profile}, Yes: kit.T("Export"),
		Labels: map[string]string{"name": kit.T("Pack name"), "on": kit.T("Only extensions that are on"),
			"path": kit.T("File on the server's computer")},
		Hints: map[string]string{
			"name": kit.T("The default is my-icebath-pack."),
			"path": kit.T("The full path for the pack file. If you leave it empty, the pack is only shown here, and you can copy it or save " +
				"it on this computer."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.api().ExportPack(ctx, m.(*extensionsv1.ExportPackRequest))
			if err != nil {
				return err
			}
			d.env.Push(kit.T("Exported pack"), exportedPage(exportedProps{desk: d, pack: answer}))
			return nil
		},
	})
}

type exportedProps struct {
	desk
	pack *extensionsv1.ExportPackResponse
}

// exportedPage shows an exported pack and the parts that were left out.
var exportedPage = component.New(func(c *state.Ctx, props exportedProps) element.Node {
	d, p := props.desk, props.pack
	var written element.Node
	if p.GetPath() != "" {
		written = kit.Banner(style.Success, kit.T("The pack was written to %s on the server's computer.", p.GetPath()))
	}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Copy"), Key: "y", Primary: true, Do: func() { d.env.Copy(p.GetText()) }},
		{Label: kit.T("Save on this computer"), Key: "s", Do: func() { saveHere(d.env, "icebath-pack.yaml", []byte(p.GetText())) }},
	}}, written,
		scroll(sectionOf(kit.T("Left out"), bullets(p.GetLeft())),
			component.CodeBlock(component.CodeBlockProps{Code: p.GetText(), Language: "yaml"})))
})

// saveHere asks where to save data on this computer, and writes it to a new file.
func saveHere(env *kit.Env, name string, content []byte) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Save on this computer"), Label: kit.T("File"), Value: env.ExpandPath(name), Yes: kit.T("Save"),
		Hint: kit.T("The path to a new file on this computer."),
		Submit: func(_ context.Context, path string) error {
			path = env.ExpandPath(path)
			file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if errors.Is(err, fs.ErrExist) {
				return errors.New(kit.T("The file %s already exists. Choose another name.", path))
			}
			if err == nil {
				_, err = file.Write(content)
				err = errors.Join(err, file.Close())
			}
			if err != nil {
				return errors.New(kit.T("The file could not be written: %s.", err.Error()))
			}
			env.Notify(style.Success, kit.T("Saved"), path)
			return nil
		},
	})
}

type packReviewProps struct {
	desk
	source string
	leave  func() // Closes the page
	done   func() // Called after the pack is installed
}

// packReviewPage shows a pack's contents, asks for approval part by part, and installs the pack. Closing the page before the
// install cancels the review.
var packReviewPage = component.New(func(c *state.Ctx, props packReviewProps) element.Node {
	d := props.desk
	held := state.UseMemo(c, func() *waiting[*extensionsv1.PackReview] {
		return &waiting[*extensionsv1.PackReview]{cancel: func(token string) {
			_, err := d.api().CancelPack(d.env.Life(), &extensionsv1.CancelPackRequest{Profile: d.profile, Token: token})
			d.env.Fail(kit.T("Cancel the review"), err)
		}}
	}, state.OnMount)
	review := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.PackReview, error) {
		return held.fetch(ctx, d.env.Life(), func(ctx context.Context) (*extensionsv1.PackReview, error) {
			return d.api().ShowPack(ctx, &extensionsv1.ShowPackRequest{Profile: d.profile, Source: props.source,
				RequestId: uuid.NewString()})
		})
	})
	useHeld(c, held, review.Reload)
	done, setDone := state.UseState(c, (*extensionsv1.InstallPackResponse)(nil))
	if done != nil {
		return kit.Body(kit.BodyProps{About: kit.T("Here is the result for each part of the pack."), Actions: []kit.Action{
			{Label: kit.T("Close"), Key: "x", Primary: true, Do: props.leave},
		}}, scroll(steps(done.GetSteps())))
	}
	if !review.Loaded && review.Err == nil {
		return kit.Loading(kit.T("Reading the pack and fetching its parts. Nothing is installed yet."))
	}
	return kit.Load(review, func(r *extensionsv1.PackReview) element.Node {
		return packBody(packBodyProps{desk: d, review: r, held: held, loading: review.Pending, leave: props.leave,
			done: func(answer *extensionsv1.InstallPackResponse) {
				setDone(answer)
				if props.done != nil {
					props.done()
				}
			}})
	})
})

type packBodyProps struct {
	desk
	review  *extensionsv1.PackReview
	held    *waiting[*extensionsv1.PackReview]
	loading bool // The review is loading again
	done    func(*extensionsv1.InstallPackResponse)
	leave   func()
}

// packBody is the pack review's content.
var packBody = component.New(func(c *state.Ctx, props packBodyProps) element.Node {
	d, r := props.desk, props.review
	busy, setBusy := state.UseState(c, false)
	agreed, setAgreed := state.UseState(c, []string(nil))
	anyway, setAnyway := state.UseState(c, []string(nil))
	values, setValues := state.UseState(c, map[string]map[string]string{})
	install := func() {
		request := &extensionsv1.InstallPackRequest{Profile: d.profile, Token: r.GetToken(), Agreed: agreed, Anyway: anyway,
			Values: map[string]*extensionsv1.PackValues{}, RequestId: uuid.NewString()}
		for name, given := range values {
			if given = filled(given); len(given) > 0 {
				request.Values[name] = &extensionsv1.PackValues{Values: given}
			}
		}
		props.held.take()
		setBusy(true)
		d.env.Task(kit.Task{Title: kit.T("Install the pack %s", r.GetName()), Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Installing the parts one by one"), 0, 0)
			answer, err := d.api().InstallPack(ctx, request)
			if err != nil {
				return err
			}
			for _, s := range answer.GetSteps() {
				l := stepLine(s)
				log.Say(l.tone, l.said)
			}
			props.done(answer)
			return nil
		}, Done: func(err error) {
			setBusy(false)
			if err != nil {
				props.held.give()
			}
		}})
	}
	act := kit.Action{Label: kit.T("Install the pack"), Key: "i", Primary: true, Disabled: busy || props.loading, Do: install}
	if len(anyway) > 0 {
		act.Tone = style.Danger
		act.Confirm = kit.T("The security scan found something dangerous in %s. It can harm this computer and read your data. Continue "+
			"only if you have read the findings and trust the authors.", list(anyway))
	}
	all := []element.Node{
		component.Row(component.Props{Gap: 1}, kit.Strong(r.GetName()), kit.Quiet(r.GetVersion())),
		kit.Facts(
			kit.Fact{Label: kit.T("Description"), Value: r.GetDescription()},
			kit.Fact{Label: kit.T("Author"), Value: r.GetAuthor()},
			kit.Fact{Label: kit.T("Source"), Value: r.GetSource()},
		),
	}
	for i, p := range r.GetParts() {
		all = append(all, packPart(p, agreed, setAgreed, anyway, setAnyway, values[p.GetName()], func(given map[string]string) {
			next := map[string]map[string]string{}
			for name, v := range values {
				next[name] = v
			}
			next[p.GetName()] = given
			setValues(next)
		}).Key(kit.Number(i)+p.GetShown()))
	}
	all = append(all, sectionOf(kit.T("Settings"), lines(settingLines(r.GetSettings()))),
		sectionOf(kit.T("Skills"), lines(skillLines(r.GetSkills()))))
	return kit.Body(kit.BodyProps{Group: kit.T("This pack"), Actions: []kit.Action{act,
		{Label: kit.T("Cancel"), Key: "x", Disabled: busy, Do: props.leave}}}, scroll(all...))
})

// packPart shows an extension in a pack with its requested permissions, and the switches that approve it.
func packPart(p *extensionsv1.PackPart, agreed []string, setAgreed func([]string), anyway []string, setAnyway func([]string),
	values map[string]string, setValues func(map[string]string)) *element.Element {
	title := kit.Or(p.GetTitle(), p.GetShown())
	head := kit.T("%s at %s", title, kit.Or(brief(p.GetRef()), "-"))
	switch {
	case p.GetProblem() != "":
		return kit.Section(head, kit.Toned(p.GetProblem(), style.Danger))
	case p.GetInstalled():
		return kit.Section(head, kit.Toned(kit.T("Already installed."), style.Success))
	}
	r := p.GetReview()
	pick := func(label, hint string, chosen []string, set func([]string)) element.Node {
		return component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Label: label}, Hint: hint,
			Value: state.Bind(slices.Contains(chosen, p.GetName()), func(on bool) {
				next := slices.DeleteFunc(slices.Clone(chosen), func(name string) bool { return name == p.GetName() })
				if on {
					next = append(next, p.GetName())
				}
				set(next)
			}),
		}})
	}
	var asks, danger, report element.Node
	if len(p.GetAsks()) > 0 {
		asks = component.Col(component.Props{}, bullets(p.GetAsks()),
			pick(kit.T("Install %s", title), kit.T("If you turn this off, the pack is installed without this extension."), agreed,
				setAgreed))
	}
	if r.GetReport() != "" {
		report = component.Text(r.GetReport())
	}
	if r.GetDangerous() {
		danger = component.Col(component.Props{},
			kit.Banner(style.Danger, kit.T("The security scan found something dangerous in this extension.")),
			pick(kit.T("Install %s anyway", title), kit.T("Turn this on only if you have read the findings and trust its author."), anyway,
				setAnyway))
	}
	grants := bullets(r.GetGrants())
	if grants == nil {
		grants = kit.Quiet(kit.T("It does not request any permissions."))
	}
	return kit.Section(head, component.Col(component.Props{Gap: 1, Padding: style.Edges{Left: 2}},
		grants, report, danger, asks, bullets(r.GetNotes()), needs(r.GetMissing(), values, setValues)))
}

// settingLines describes the pack's effect on each setting it includes.
func settingLines(all []*extensionsv1.PackSetting) []line {
	out := make([]line, len(all))
	for i, s := range all {
		title := kit.T("%s in %s", kit.Or(s.GetTitle(), s.GetKey()), s.GetExtension())
		switch {
		case s.GetProblem() != "":
			out[i] = line{style.Danger, title + ": " + s.GetProblem()}
		case s.GetKept():
			out[i] = line{style.Neutral, kit.T("%s stays at %s because you have set it.", title, s.GetFrom())}
		default:
			out[i] = line{style.Primary, title + ": " + s.GetFrom() + " → " + s.GetTo()}
		}
	}
	return out
}

// skillLines describes the pack's effect on each skill it includes.
func skillLines(all []*extensionsv1.PackSkill) []line {
	out := make([]line, len(all))
	for i, s := range all {
		name := kit.Or(s.GetName(), s.GetId())
		switch {
		case s.GetProblem() != "":
			out[i] = line{style.Danger, name + ": " + s.GetProblem()}
		case s.GetInstalled():
			out[i] = line{style.Success, kit.T("%s is already installed.", name)}
		default:
			out[i] = line{style.Primary, kit.T("%s from %s (%s). It is scanned during the install.", name, s.GetSource(),
				kit.Humanize(s.GetTrust()))}
		}
	}
	return out
}
