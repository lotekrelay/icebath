package views

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	trajectoriesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/trajectories/v1/trajectoriesv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// trajectoryView is the view that shows the profile's saved trajectories and the jobs that compress them to a token budget.
func trajectoryView() View {
	return View{
		Target: "trajectory", Also: []string{"trajectories"}, Title: "Trajectories",
		About: "Sessions saved as training trajectories, and the jobs that compress them", Group: GroupSystem,
		Words:  "training dataset hugging face compress jobs export fine tune",
		Render: func(open Open) m.Node { return trajectoryPage(open) },
	}
}

// trajectoryAsked is what the /trajectory argument asks the view to do.
type trajectoryAsked struct {
	// tab is the tab the view opens on, and verb the /trajectory verb to start with
	tab, verb string
	// target is the file or the job the verb names
	target string
	// options are what a compress verb asks for, and public what an upload verb asks for
	options *trajectoriesv1.CompressOptions
	public  bool
}

// trajectoryParse reads the /trajectory argument: "list", "save on|off", "upload <file> [--public]", "compress <file or folder>
// [options]", "jobs", "show <id>", "stop <id>", "continue <id>" or "remove <id>".
func trajectoryParse(argument string) trajectoryAsked {
	words := strings.Fields(argument)
	asked := trajectoryAsked{tab: "files"}
	if len(words) == 0 {
		return asked
	}
	asked.verb = strings.ToLower(words[0])
	rest := words[1:]
	switch asked.verb {
	case "jobs", "show", "stop", "continue", "remove":
		asked.tab = "jobs"
	case "compress":
		asked.options = &trajectoriesv1.CompressOptions{}
	}
	var loose []string
	for n := 0; n < len(rest); n++ {
		word := rest[n]
		if !strings.HasPrefix(word, "--") {
			loose = append(loose, word)
			continue
		}
		name, value, inline := strings.Cut(strings.TrimPrefix(word, "--"), "=")
		takes := func() string {
			if inline {
				return value
			}
			if n+1 < len(rest) {
				n++
				return rest[n]
			}
			return ""
		}
		switch name {
		case "public":
			asked.public = true
		case "dry":
			if asked.options != nil {
				asked.options.Dry = true
			}
		case "output", "target", "summary", "tokenizer", "model", "sample", "seed":
			given := takes()
			if asked.options == nil {
				continue
			}
			switch name {
			case "output":
				asked.options.Output = given
			case "tokenizer":
				asked.options.Tokenizer = given
			case "model":
				asked.options.Model = given
			case "target":
				if n, err := strconv.Atoi(given); err == nil {
					asked.options.Target = int32(n)
				}
			case "summary":
				if n, err := strconv.Atoi(given); err == nil {
					asked.options.Summary = int32(n)
				}
			case "sample":
				if n, err := strconv.ParseFloat(given, 64); err == nil {
					asked.options.Sample = n
				}
			case "seed":
				if n, err := strconv.ParseInt(given, 10, 64); err == nil {
					asked.options.Seed = n
				}
			}
		}
	}
	asked.target = strings.Join(loose, " ")
	if asked.options != nil {
		asked.options.Input = asked.target
	}
	return asked
}

// trajectoryAt returns at as a time, and the zero time when at is nil.
func trajectoryAt(at *timestamppb.Timestamp) time.Time {
	return kit.At(at)
}

// trajectoryStamp says the date and time in at, and nothing when at is nil.
func trajectoryStamp(w *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return w.When(kit.At(at))
}

// trajectoryPage follows the profile's compression jobs, reads its trajectory files, and draws the tab the user is on.
var trajectoryPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	parsed := m.UseMemo(c, func() trajectoryAsked { return trajectoryParse(open.Argument) }, open.Argument)
	tab, setTab := m.UseState(c, parsed.tab)
	// first says the user has not switched tabs yet, so the tab the argument opened still acts on what the argument asks for.
	first, setFirst := m.UseState(c, true)
	asked := parsed
	if !first {
		asked = trajectoryAsked{tab: tab}
	}
	onTab := func(id string) {
		setFirst(false)
		setTab(id)
	}
	picked, setPicked := m.UseState(c, "")
	jobs, followed := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func([]*trajectoriesv1.Job)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		var held []*trajectoriesv1.Job
		return client.FollowTrajectoryJobs(ctx, &trajectoriesv1.JobsRequest{}, func(change icebath.ListChange[trajectoriesv1.Job]) {
			switch change.Kind {
			case icebath.ListReplaced:
				held = slices.Clone(change.Items)
			case icebath.ListChanged:
				next := slices.Clone(held)
				if at := slices.IndexFunc(next, func(job *trajectoriesv1.Job) bool { return job.GetId() == change.ID }); at >= 0 {
					next[at] = change.Item
				} else {
					next = append([]*trajectoriesv1.Job{change.Item}, next...)
				}
				held = next
			case icebath.ListRemoved:
				held = slices.DeleteFunc(slices.Clone(held), func(job *trajectoriesv1.Job) bool { return job.GetId() == change.ID })
			}
			each(held)
		}, icebath.FollowOptions{}).Stop
	})
	ended := 0
	for _, job := range jobs {
		if job.GetState() != "running" {
			ended++
		}
	}
	files := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*trajectoriesv1.FilesResponse, error) {
		return trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Files(ctx, &trajectoriesv1.FilesRequest{})
	}, nil, ended)
	acted := m.UseRef(c, false)

	compress := func(options *trajectoriesv1.CompressOptions) {
		nav.Ask(func(close func()) m.Node {
			return trajectoryCompress(trajectoryCompressProps{options: options, close: close, started: func(id string) {
				setPicked(id)
				onTab("jobs")
			}})
		})
	}
	saving := files.Value.GetSaving()
	toggle := func(on bool) {
		title, about, action := w.T("Stop saving trajectories?"), w.T("Replies are no longer kept as trajectories. The files saved so far stay."),
			w.T("Stop saving")
		if on {
			title, about, action = w.T("Save every reply as a trajectory?"),
				w.T("Each reply in the profile's sessions is kept in the trajectories folder for training models."), w.T("Start saving")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, About: about, Action: action, Close: close,
				Run: func(ctx context.Context) error {
					changed, err := core.Call(app, func(_ context.Context, conn core.Conn) (*trajectoriesv1.ChangeResponse, error) {
						return trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Save(ctx, &trajectoriesv1.SaveRequest{On: on})
					})
					if err != nil {
						return err
					}
					files.Reload()
					if said := changed.GetMessage(); said != "" {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Trajectories"), Text: said, Key: "trajectories"})
					}
					return nil
				}})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !files.Ready {
			return nil
		}
		acted.Current = true
		switch asked.verb {
		case "save":
			switch strings.ToLower(asked.target) {
			case "on":
				toggle(true)
			case "off":
				toggle(false)
			}
		case "compress":
			options := asked.options
			if defaults := files.Value.GetDefaults(); defaults != nil {
				options = trajectoryMerged(defaults, options)
			}
			compress(options)
		}
		return nil
	}, files.Ready)

	start := func() {
		compress(trajectoryMerged(files.Value.GetDefaults(), &trajectoriesv1.CompressOptions{Input: files.Value.GetFolder()}))
	}
	nothing := off(files.Ready && len(files.Value.GetFiles()) == 0,
		w.T("There is no trajectory to compress yet. Start saving replies, or export a session as a trajectory."))
	page := kit.PageProps{
		Title: w.T("Trajectories"), Close: open.Close, Tab: tab, OnTab: onTab,
		Tabs: []kit.Tab{{ID: "files", Title: w.T("Files"), Count: len(files.Value.GetFiles())}, {ID: "jobs", Title: w.T("Compression jobs"),
			Count: len(jobs)}},
		Actions: []kit.Action{
			{Key: "n", Title: w.T("compress all"), Off: nothing, Run: start},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("trajectories") }},
		},
	}
	if tab == "jobs" {
		choose := picked
		if choose == "" && asked.tab == "jobs" {
			choose = asked.target
		}
		return trajectoryJobs(trajectoryJobsProps{page: page, jobs: jobs, followed: followed, choose: choose, verb: asked.verb,
			start: start, nothing: nothing}).Key("jobs:" + choose)
	}
	page.Busy = files.Loading && files.Ready
	page.Note = trajectoryNote(w, files.Value)
	page.Actions = append(page.Actions,
		kit.Action{Key: "space", Title: trajectorySaving(w, saving), Off: off(!files.Ready, w.T("Trajectories are still loading.")),
			Run: func() { toggle(!saving) }},
		kit.Action{Key: "R", Title: w.T("refresh"), Run: files.Reload})
	if !files.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: files.Problem == "", Problem: files.Problem}))
	}
	return trajectoryFiles(trajectoryFilesProps{page: page, files: files.Value, asked: asked, compress: compress, reload: files.Reload,
		toggle: toggle})
})

// trajectorySaving returns the label for the action that turns saving trajectories on or off.
func trajectorySaving(w *lang.Language, saving bool) string {
	if saving {
		return w.T("stop saving")
	}
	return w.T("start saving")
}

// trajectoryNote says whether replies are saved as trajectories and where.
func trajectoryNote(w *lang.Language, files *trajectoriesv1.FilesResponse) string {
	if files == nil {
		return ""
	}
	if files.GetSaving() {
		return w.T("Saving replies to %s", kit.Tilde(files.GetFolder()))
	}
	return w.T("Not saving replies")
}

// trajectoryMerged returns the starting options for a compression: the options in asked, and the settings' defaults for those it
// leaves empty.
func trajectoryMerged(defaults, asked *trajectoriesv1.CompressOptions) *trajectoriesv1.CompressOptions {
	return &trajectoriesv1.CompressOptions{
		Input:     cmp.Or(asked.GetInput(), defaults.GetInput()),
		Output:    cmp.Or(asked.GetOutput(), defaults.GetOutput()),
		Tokenizer: cmp.Or(asked.GetTokenizer(), defaults.GetTokenizer()),
		Target:    trajectoryFirst(asked.GetTarget(), defaults.GetTarget()),
		Summary:   trajectoryFirst(asked.GetSummary(), defaults.GetSummary()),
		Sample:    trajectoryFirst(asked.GetSample(), defaults.GetSample()),
		Seed:      trajectoryFirst(asked.GetSeed(), defaults.GetSeed()),
		Dry:       asked.GetDry(),
		Model:     cmp.Or(asked.GetModel(), defaults.GetModel()),
	}
}

// trajectoryFirst returns the first number that is not zero.
func trajectoryFirst[N int32 | int64 | float64](numbers ...N) N {
	for _, n := range numbers {
		if n != 0 {
			return n
		}
	}
	return 0
}

// trajectoryFilesProps describe the files tab.
type trajectoryFilesProps struct {
	// page is the view's frame, and files what the server listed
	page  kit.PageProps
	files *trajectoriesv1.FilesResponse
	// asked is what the view's argument asks for
	asked trajectoryAsked
	// compress starts a compression with options, reload reads the files again and toggle turns saving on or off
	compress func(options *trajectoriesv1.CompressOptions)
	reload   func()
	toggle   func(on bool)
}

// trajectoryFiles lists the profile's trajectory files by kind, and compresses and uploads them.
var trajectoryFiles = m.Component(func(c *m.Ctx, p trajectoryFilesProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	acted := m.UseRef(c, false)
	listed := p.files.GetFiles()
	kind := func(file *trajectoriesv1.File) string {
		switch file.GetKind() {
		case "turns":
			return w.T("Saved replies")
		case "failed":
			return w.T("Failed replies")
		case "batch":
			return w.T("Batch runs")
		case "compressed":
			return w.T("Compressed")
		}
		return file.GetKind()
	}
	upload := func(file *trajectoriesv1.File, public bool) {
		path := file.GetPath()
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Upload %s", cmp.Or(file.GetTitle(), filepath.Base(path))), Action: w.T("Upload"), Close: close,
				About: w.T("The file goes to your Hugging Face trajectory dataset, with keys, tokens and passwords taken out first."),
				Fields: []kit.Field{
					{Key: "public", Label: w.T("Make the dataset public"), Kind: kit.FieldToggle, Value: strconv.FormatBool(public),
						Help: w.T("A new dataset is private unless you make it public.")},
					{Key: "token", Label: w.T("Hugging Face token"), Kind: kit.FieldSecret,
						Help: w.T("Leave it blank to use the token the profile keeps.")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					sent, err := core.Call(app, func(_ context.Context, conn core.Conn) (*trajectoriesv1.UploadResponse, error) {
						return trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Upload(ctx, &trajectoriesv1.UploadRequest{Path: path,
							Public: values["public"] == "true", Token: strings.TrimSpace(values["token"]), RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					if !sent.GetSent() {
						return errors.New(cmp.Or(sent.GetMessage(), w.T("The file was not uploaded.")))
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Trajectories"), Text: sent.GetMessage(), Key: "trajectories"})
					return nil
				},
			})
		})
	}
	choose := ""
	for _, file := range listed {
		if p.asked.target != "" && (file.GetPath() == p.asked.target || file.GetName() == p.asked.target ||
			filepath.Base(file.GetPath()) == p.asked.target) {
			choose = file.GetPath()
		}
	}
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current {
			return nil
		}
		acted.Current = true
		if p.asked.verb == "upload" && choose != "" {
			for _, file := range listed {
				if file.GetPath() == choose {
					upload(file, p.asked.public)
				}
			}
		}
		return nil
	}, m.OnMount)

	empty := kit.EmptyProps{Title: w.T("No trajectories yet"),
		About:  w.T("Turn on saving, and each reply in the profile's sessions is kept as a trajectory for training models."),
		Action: &kit.Action{Title: w.T("Start saving"), Run: func() { p.toggle(true) }}}
	if p.files.GetSaving() {
		empty = kit.EmptyProps{Title: w.T("No trajectories yet"),
			About:  w.T("Replies are saved here once a session replies. You can also export a session you had as a trajectory."),
			Action: &kit.Action{Title: w.T("Export a session"), Run: func() { nav.Open("storage", "export --format trajectory") }}}
	}
	return kit.Browse(kit.BrowseProps[*trajectoriesv1.File]{
		Page: p.page, ID: "trajectory-files", Items: listed, Choose: choose, Empty: empty,
		Row: func(file *trajectoriesv1.File) kit.Row {
			return kit.Row{Key: file.GetPath(), Title: kit.OneLine(cmp.Or(file.GetTitle(), filepath.Base(file.GetPath()))), Group: kind(file),
				Note:  w.T("%s, %s", w.N(file.GetLines(), "%d trajectory", "%d trajectories", file.GetLines()), w.Size(float64(file.GetSize()))),
				Badge: kit.Since(w, trajectoryAt(file.GetModified())), Tone: core.ToneGood, Find: file.GetPath()}
		},
		Detail: func(file *trajectoriesv1.File) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(file.GetTitle(), filepath.Base(file.GetPath()))), kind(file)),
				kit.Facts([]kit.Fact{
					{Name: w.T("Trajectories"), Value: w.Number(file.GetLines())},
					{Name: w.T("Size"), Value: w.Size(float64(file.GetSize()))},
					{Name: w.T("Last changed"), Value: trajectoryStamp(w, file.GetModified())},
					{Name: w.T("File"), Value: kit.Tilde(file.GetPath()), Code: true},
					{Name: w.T("In the dataset as"), Value: file.GetName(), Code: true},
				}),
			)
		},
		Actions: func(file *trajectoriesv1.File) []kit.Action {
			path := file.GetPath()
			return []kit.Action{
				{Key: "enter", Title: w.T("compress"), Main: true, Run: func() {
					p.compress(trajectoryMerged(p.files.GetDefaults(), &trajectoriesv1.CompressOptions{Input: path}))
				}},
				{Key: "u", Title: w.T("upload"), Run: func() { upload(file, false) }},
				{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() { clip.Copy(path) }},
			}
		},
	})
})

// trajectoryCompressProps describe the form that starts a compression.
type trajectoryCompressProps struct {
	// options are the values the form shows when it opens
	options *trajectoriesv1.CompressOptions
	// started hears the new job's ID, and close closes the form
	started func(id string)
	close   func()
}

// trajectoryCompress asks for what a compression job compresses and how, and starts it.
var trajectoryCompress = m.Component(func(c *m.Ctx, p trajectoryCompressProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	options := p.options
	number := func(n int64) string {
		if n == 0 {
			return ""
		}
		return strconv.FormatInt(n, 10)
	}
	sample := ""
	if options.GetSample() > 0 {
		sample = strconv.FormatFloat(options.GetSample(), 'f', -1, 64)
	}
	return kit.Form(kit.FormProps{
		Title: w.T("Compress trajectories"), Action: w.T("Start"), Close: p.close,
		About: w.T("A helper model sums up each trajectory's middle turns until it fits the token budget. The job runs on the server, and you can stop and continue it."),
		Fields: []kit.Field{
			{Key: "input", Label: w.T("Trajectories to compress"), Value: options.GetInput(), Needed: true,
				Hint: w.T("A file or a folder on the server's computer")},
			{Key: "output", Label: w.T("Write to"), Value: options.GetOutput(), Help: w.T("Leave it blank to write beside the input.")},
			{Key: "target", Label: w.T("Token budget"), Value: number(int64(options.GetTarget())),
				Help: w.T("Leave it blank to use the profile's setting.")},
			{Key: "summary", Label: w.T("Summary size in tokens"), Value: number(int64(options.GetSummary())),
				Help: w.T("Leave it blank to use the profile's setting.")},
			{Key: "tokenizer", Label: w.T("Tokenizer"), Value: options.GetTokenizer(),
				Help: w.T("Leave it blank to use the profile's setting.")},
			{Key: "model", Label: w.T("Summary model"), Value: options.GetModel(), Hint: "provider:model",
				Help: w.T("A provider and a model with a colon between them. Leave it blank to use the model the profile picks for " +
					"trajectory summaries.")},
			{Key: "sample", Label: w.T("Share to compress, in percent"), Value: sample,
				Help: w.T("Picks this share of the trajectories at random. Leave it blank to compress them all.")},
			{Key: "seed", Label: w.T("Random seed"), Value: number(options.GetSeed()), Help: w.T("The same seed picks the same trajectories.")},
			{Key: "dry", Label: w.T("Only count and plan, write nothing"), Kind: kit.FieldToggle, Value: strconv.FormatBool(options.GetDry())},
		},
		Submit: func(ctx context.Context, values map[string]string) error {
			whole := func(key, name string) (int64, error) {
				text := strings.TrimSpace(values[key])
				if text == "" {
					return 0, nil
				}
				n, err := strconv.ParseInt(text, 10, 64)
				if err != nil {
					return 0, errors.New(w.T("%s takes a whole number.", name))
				}
				return n, nil
			}
			target, err := whole("target", w.T("Token budget"))
			if err != nil {
				return err
			}
			summary, err := whole("summary", w.T("Summary size in tokens"))
			if err != nil {
				return err
			}
			seed, err := whole("seed", w.T("Random seed"))
			if err != nil {
				return err
			}
			share := 0.0
			if text := strings.TrimSpace(strings.TrimSuffix(values["sample"], "%")); text != "" {
				if share, err = strconv.ParseFloat(text, 64); err != nil {
					return errors.New(w.T("The share to compress takes a number from 0 to 100."))
				}
			}
			started, err := core.Call(app, func(_ context.Context, conn core.Conn) (*trajectoriesv1.JobResponse, error) {
				return trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Compress(ctx, &trajectoriesv1.CompressRequest{
					RequestId: uuid.NewString(),
					Options: &trajectoriesv1.CompressOptions{Input: strings.TrimSpace(values["input"]), Output: strings.TrimSpace(values["output"]),
						Tokenizer: strings.TrimSpace(values["tokenizer"]), Target: int32(target), Summary: int32(summary), Sample: share,
						Seed: seed, Dry: values["dry"] == "true", Model: strings.TrimSpace(values["model"])}})
			})
			if err != nil {
				return err
			}
			p.started(started.GetJob().GetId())
			return nil
		},
	})
})

// trajectoryJobsProps describe the jobs tab.
type trajectoryJobsProps struct {
	// page is the view's frame
	page kit.PageProps
	// jobs are the compression jobs newest first, and followed says the stream listed them
	jobs     []*trajectoriesv1.Job
	followed bool
	// choose is the job to choose, and verb the /trajectory verb to start with on it
	choose, verb string
	// start asks for a new compression, and nothing says why there is nothing to compress yet
	start   func()
	nothing string
}

// trajectoryTone returns how a compression job in state is doing.
func trajectoryTone(state string) core.Tone {
	switch state {
	case "done":
		return core.ToneGood
	case "failed":
		return core.ToneError
	case "stopped", "cut":
		return core.ToneWarn
	}
	return core.ToneInfo
}

// trajectoryJobs lists the profile's compression jobs as they run, with their progress and metrics, and stops, continues and removes
// them.
var trajectoryJobs = m.Component(func(c *m.Ctx, p trajectoryJobsProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	chosen, setChosen := m.UseState(c, p.choose)
	var current *trajectoriesv1.Job
	for _, job := range p.jobs {
		if job.GetId() == chosen {
			current = job
		}
	}
	shown := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*trajectoriesv1.JobResponse, error) {
		if chosen == "" {
			return nil, nil
		}
		return trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Job(ctx, &trajectoriesv1.JobRequest{Id: chosen})
	}, nil, chosen, current.GetState(), current.GetDone())
	acted := m.UseRef(c, false)

	stop := func(job *trajectoriesv1.Job) {
		id := job.GetId()
		run.Do(w.T("Trajectories"), func(ctx context.Context, conn core.Conn) error {
			changed, err := trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Stop(ctx, &trajectoriesv1.StopRequest{Id: id,
				RequestId: uuid.NewString()})
			if err == nil && changed.GetMessage() != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Trajectories"), Text: changed.GetMessage(), Key: "trajectories"})
			}
			return err
		})
	}
	resume := func(job *trajectoriesv1.Job) {
		id := job.GetId()
		run.Do(w.T("Trajectories"), func(ctx context.Context, conn core.Conn) error {
			_, err := trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Continue(ctx, &trajectoriesv1.ContinueRequest{Id: id,
				RequestId: uuid.NewString()})
			return err
		})
	}
	remove := func(job *trajectoriesv1.Job) {
		id := job.GetId()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove this job?"), Detail: kit.Tilde(job.GetOptions().GetInput()), Danger: true,
				About: w.T("The job's record and its metrics go. The trajectories it wrote stay."), Action: w.T("Remove"), Close: close,
				Run: func(ctx context.Context) error {
					changed, err := core.Call(app, func(_ context.Context, conn core.Conn) (*trajectoriesv1.ChangeResponse, error) {
						return trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Remove(ctx, &trajectoriesv1.RemoveRequest{Id: id,
							RequestId: uuid.NewString()})
					})
					if err == nil && changed.GetMessage() != "" {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Trajectories"), Text: changed.GetMessage(), Key: "trajectories"})
					}
					return err
				}})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || current == nil {
			return nil
		}
		acted.Current = true
		switch p.verb {
		case "stop":
			if current.GetState() == "running" {
				stop(current)
			}
		case "continue":
			if current.GetState() != "running" && current.GetState() != "done" {
				resume(current)
			}
		case "remove":
			if current.GetState() != "running" {
				remove(current)
			}
		}
		return nil
	}, current != nil)

	page := p.page
	page.Busy = run.Busy
	running := 0
	for _, job := range p.jobs {
		if job.GetState() == "running" {
			running++
		}
	}
	if running > 0 {
		page.Note = w.N(running, "%d job running", "%d jobs running", running)
	}
	return kit.Browse(kit.BrowseProps[*trajectoriesv1.Job]{
		Page: page, ID: "trajectory-jobs", Items: p.jobs, Choose: p.choose,
		Chosen: func(job *trajectoriesv1.Job) { setChosen(job.GetId()) },
		Empty: kit.EmptyProps{Loading: !p.followed, Title: w.T("No compression jobs"),
			About:  w.T("A compression job sums up the middle turns in each trajectory until it fits a token budget."),
			Action: &kit.Action{Title: w.T("Compress trajectories"), Off: p.nothing, Run: p.start}},
		Row: func(job *trajectoriesv1.Job) kit.Row {
			row := kit.Row{Key: job.GetId(), Title: kit.Tilde(job.GetOptions().GetInput()), Badge: job.GetState(),
				Tone: trajectoryTone(job.GetState()), Busy: job.GetState() == "running", Find: job.GetId()}
			if total := job.GetTotal(); total > 0 {
				row.Note = w.T("%s of %s", w.Number(job.GetDone()), w.Number(total))
			}
			return row
		},
		Detail: func(job *trajectoriesv1.Job) m.Node {
			metrics := job.GetMetrics()
			if fresh := shown.Value.GetJob(); fresh.GetId() == job.GetId() && fresh.GetMetrics() != nil {
				metrics = fresh.GetMetrics()
			}
			options := job.GetOptions()
			var progress m.Node
			if total := job.GetTotal(); total > 0 {
				progress = m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)},
					sizeShare(th, float64(job.GetDone())/float64(total), sizeName+sizeWidth),
					m.Text(w.T("%s of %s", w.Number(job.GetDone()), w.Number(total)), kit.Line().FGColor(th.FGSecondary)))
			}
			took := ""
			if started, ended := trajectoryAt(job.GetStarted()), trajectoryAt(job.GetEnded()); !started.IsZero() && !ended.IsZero() {
				took = kit.Took(ended.Sub(started))
			}
			where := w.T("Another process")
			if job.GetHere() {
				where = w.T("This server")
			}
			if job.GetState() != "running" {
				where = ""
			}
			var said m.Node
			if shown.Problem != "" {
				said = m.Text(shown.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
			}
			facts := []kit.Fact{
				{Name: w.T("State"), Value: job.GetState(), Tone: trajectoryTone(job.GetState())},
				{Name: w.T("Compressed"), Value: w.Number(job.GetCompressed())},
				{Name: w.T("Skipped"), Value: w.Number(job.GetSkipped())},
				{Name: w.T("Failed"), Value: trajectoryCount(w, job.GetFailed()), Tone: core.ToneError},
				{Name: w.T("Timed out"), Value: trajectoryCount(w, job.GetTimeouts())},
				{Name: w.T("Working on"), Value: trajectoryCount(w, job.GetInFlight())},
				{Name: w.T("Summaries requested"), Value: trajectoryCount(w, job.GetSummaries())},
				{Name: w.T("Started"), Value: trajectoryStamp(w, job.GetStarted())},
				{Name: w.T("Took"), Value: took},
				{Name: w.T("Runs in"), Value: where},
				{Name: w.T("Writes to"), Value: kit.Tilde(job.GetOutput()), Code: true},
				{Name: w.T("Metrics file"), Value: kit.Tilde(job.GetMetricsFile()), Code: true},
				{Name: w.T("Job"), Value: job.GetId(), Code: true},
			}
			asked := []kit.Fact{
				{Name: w.T("Token budget"), Value: trajectoryCount(w, options.GetTarget())},
				{Name: w.T("Summary size"), Value: trajectoryCount(w, options.GetSummary())},
				{Name: w.T("Tokenizer"), Value: options.GetTokenizer(), Code: true},
				{Name: w.T("Summary model"), Value: options.GetModel(), Code: true},
				{Name: w.T("Share compressed"), Value: trajectoryShare(w, options.GetSample())},
				{Name: w.T("Random seed"), Value: trajectoryCount(w, options.GetSeed())},
				{Name: w.T("Plan only"), Value: trajectoryWhen(options.GetDry(), w.T("Yes"))},
			}
			measured := trajectoryMetrics(w, metrics)
			// The sheets for the job, the options and the metrics share one name column, so their values line up.
			width := kit.FactsWidth(facts, asked, measured)
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.Tilde(options.GetInput()), cmp.Or(job.GetReason(), job.GetState())),
				progress,
				trajectoryFacts(facts, width),
				kit.Part(th, w.T("Options"), trajectoryFacts(asked, width)),
				kit.Part(th, w.T("Metrics"), trajectoryFacts(measured, width)),
				said,
			)
		},
		Actions: func(job *trajectoriesv1.Job) []kit.Action {
			state, output := job.GetState(), job.GetOutput()
			acts := []kit.Action{}
			switch state {
			case "running":
				acts = append(acts, kit.Action{Key: "space", Title: w.T("stop"), Main: true, Run: func() { stop(job) }})
			case "done":
			default:
				acts = append(acts, kit.Action{Key: "space", Title: w.T("continue"), Main: true, Run: func() { resume(job) }})
			}
			acts = append(acts,
				kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Off: off(state == "running", w.T("Stop the job first.")),
					Run: func() { remove(job) }},
				kit.Action{Key: "c", Title: w.T("copy output path"), Quiet: true, Off: off(output == "", w.T("The job has not named its output yet.")),
					Run: func() { clip.Copy(output) }},
			)
			return acts
		},
	})
})

// trajectoryFacts draws facts as a sheet with its name column at least width cells wide, and nothing when not one of them has a value,
// so the part with them is left out.
func trajectoryFacts(facts []kit.Fact, width int) m.Node {
	for _, fact := range facts {
		if strings.TrimSpace(fact.Value) != "" {
			return kit.FactsWide(facts, width)
		}
	}
	return nil
}

// trajectoryWhen returns text when cond is true, and nothing otherwise.
func trajectoryWhen(cond bool, text string) string {
	if cond {
		return text
	}
	return ""
}

// trajectoryCount says a number, and nothing for 0.
func trajectoryCount[N int32 | int64](w *lang.Language, n N) string {
	if n == 0 {
		return ""
	}
	return w.Number(n)
}

// trajectoryShare says a share in percent, and nothing when share is zero or below.
func trajectoryShare(w *lang.Language, share float64) string {
	if share <= 0 {
		return ""
	}
	return w.T("%s%%", w.Number(share))
}

// trajectoryMetrics returns what a compression job measured, as facts: tokens and turns before and after, how much it saved, and how
// its summaries went.
func trajectoryMetrics(w *lang.Language, metrics *trajectoriesv1.Metrics) []kit.Fact {
	if metrics == nil {
		return nil
	}
	ratio := func(n float64) string {
		if n == 0 {
			return ""
		}
		return w.T("%s%%", w.Number(n*100))
	}
	took := ""
	if seconds := metrics.GetDurationSeconds(); seconds > 0 {
		took = kit.Took(time.Duration(seconds * float64(time.Second)))
	}
	rate := ""
	if metrics.GetTotal() > 0 {
		rate = ratio(metrics.GetSuccessRate())
	}
	spread := ""
	if metrics.GetRatioMax() > 0 {
		spread = w.T("%s to %s, median %s", ratio(metrics.GetRatioMin()), ratio(metrics.GetRatioMax()), ratio(metrics.GetRatioMedian()))
	}
	saved := ""
	if metrics.GetSavedMax() > 0 {
		saved = w.T("%s to %s tokens, median %s", kit.Short(metrics.GetSavedMin()), kit.Short(metrics.GetSavedMax()),
			kit.Short(metrics.GetSavedMedian()))
	}
	return []kit.Fact{
		{Name: w.T("Trajectories"), Value: trajectoryCount(w, metrics.GetTotal())},
		{Name: w.T("Compressed"), Value: trajectoryCount(w, metrics.GetCompressed())},
		{Name: w.T("Skipped"), Value: trajectoryCount(w, metrics.GetSkipped())},
		{Name: w.T("Still over the budget"), Value: trajectoryCount(w, metrics.GetOverLimit()), Tone: core.ToneWarn},
		{Name: w.T("Failed"), Value: trajectoryCount(w, metrics.GetFailed()), Tone: core.ToneError},
		{Name: w.T("Tokens before"), Value: trajectoryCount(w, metrics.GetTokensBefore())},
		{Name: w.T("Tokens after"), Value: trajectoryCount(w, metrics.GetTokensAfter())},
		{Name: w.T("Tokens saved"), Value: trajectoryCount(w, metrics.GetTokensSaved())},
		{Name: w.T("Size after"), Value: ratio(metrics.GetRatio())},
		{Name: w.T("Turns before"), Value: trajectoryCount(w, metrics.GetTurnsBefore())},
		{Name: w.T("Turns after"), Value: trajectoryCount(w, metrics.GetTurnsAfter())},
		{Name: w.T("Turns removed"), Value: trajectoryCount(w, metrics.GetTurnsRemoved())},
		{Name: w.T("Average size after"), Value: ratio(metrics.GetAverageRatio())},
		{Name: w.T("Average tokens saved"), Value: trajectoryWhen(metrics.GetAverageSaved() > 0, w.Number(metrics.GetAverageSaved()))},
		{Name: w.T("Average turns removed"), Value: trajectoryWhen(metrics.GetAverageRemoved() > 0, w.Number(metrics.GetAverageRemoved()))},
		{Name: w.T("Size after, spread"), Value: spread},
		{Name: w.T("Tokens saved, spread"), Value: saved},
		{Name: w.T("Summaries"), Value: trajectoryCount(w, metrics.GetSummaries())},
		{Name: w.T("Summaries that failed"), Value: trajectoryCount(w, metrics.GetSummaryErrors()), Tone: core.ToneError},
		{Name: w.T("Worked"), Value: rate},
		{Name: w.T("Took"), Value: took},
	}
}
