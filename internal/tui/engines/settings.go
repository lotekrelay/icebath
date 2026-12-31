package engines

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	doctorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1"
	languagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

type settingsTreeNode struct {
	Key      string // "grp:..." for folders (NEVER a page), "cfg:..." or "sys:..." for leaf pages
	Label    string
	Category string // top-level category title for compact Select grouping
	IsFolder bool
	Children []settingsTreeNode
}

type settingsTreeModel struct {
	Roots        []settingsTreeNode
	IsFolder     map[string]bool
	Ancestors    map[string][]string          // leafKey -> ordered ancestor folder keys
	FirstLeafOf  map[string]string            // folderKey or secKey -> concrete leaf page key
	SysToLeaf    map[string]string            // "sys:doctor" -> "cfg:doctor" (when unified)
	IntoOf       map[string]string            // secKey -> target area key (when Section.Into != "")
	SubSections  map[string][]*configv1.Section // areaKey -> ordered child sections rendered inline as sub-tabs
	ParentLeafOf map[string]string            // child secKey -> owning top-level leaf key ("cfg:<area>")
	Leaves       []settingsTreeNode           // flat ordered leaves for compact Select
	DefaultLeaf  string
}

type settingsData struct {
	Rev           uint64
	Loaded        bool
	Sections      []*configv1.Section
	Settings      []*configv1.Setting
	RawFiles      *configv1.FilesResponse
	SearchHits    []*configv1.Hit
	SearchBusy    bool
	SearchErr     string
	Profiles      *profilev1.ListResponse
	Backups       *backupv1.ArchivesResponse
	Programs      []*packagesv1.Program
	DoctorRows    []*doctorv1.Result
	DoctorSum     *doctorv1.Summary
	DoctorBusy    bool
	DoctorTotal   int
	DoctorDone    int
	UpdateOffer   *updatev1.Offer
	Sources       []*migratev1.Source
	Languages     *languagesv1.ListResponse
	ShareLink     string
	RawFileName   string
	RawFilePath   string
	RawErr        string
	RawOpen       bool
	PickerKey     string
	PickerTitle   string
	PickerSearch  bool
	PickerCustom  bool
	PickerOpts    *configv1.OptionsResponse
	ConsentKey    string
	ConsentVal    any
	ConsentPut    bool
	ConsentPutVal string
	ConsentPutTag string
	ConsentBeside map[string]string
	ConsentWhy    string
	ArchiveAct    ArchiveAction
	ArchiveTgt    string
	MicCount      int
	SpkCount      int
	Err           string
}

// SettingsViewProps configures the unified Settings + Server/Device/Doctor/Programs/Profiles workbench.
type SettingsViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	FocusKey   string
	NavSeq     uint64
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// SettingsView implements the full Matrix Guide Settings workbench:
// - Left rail: strict 2-level category tree (Category header -> direct leaf page ONLY; zero depth-3 nesting).
// - Multi-section areas (Agent, Model list, Connections, Voice, Tools, Sandbox, Chat apps) render inline sub-tabs.
// - Debounced, race-free ConfigService.Find search jumping directly to (leafPage, subTab, highlightKey).
// - Airy Matrix Guide transparent rounded GroupCards with Divider hairlines and aligned SettingRows.
var SettingsView = component.New(func(c *state.Ctx, p SettingsViewProps) element.Node {
	t := state.Use(c, app.Theme)
	seedBind := state.Use(c, app.ThemeSeed)
	themeCtrl := state.Use(c, theme.Control)
	shell := state.Use(c, p.Runtime.ShellStore)
	voiceSnap := state.Use(c, p.Runtime.Voice.Store)

	storeRef := state.UseRef(c, state.NewStore(settingsData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	treeRef := state.UseRef(c, component.ListHandle{})
	findGenRef := state.UseRef(c, &atomic.Uint64{})

	initTarget := resolveSettingsInitTarget(p.InitialSec)
	activePage, setActivePage := state.UseState(c, initTarget)
	activeSub, setActiveSub := state.UseState(c, "")
	expanded, setExpanded := state.UseState(c, []string{"grp:cat:general"})
	highlightKey, setHighlightKey := state.UseState(c, "")

	initQuery := ""
	if p.InitialSec == "config" && p.FocusKey != "" && p.FocusKey != "settings" {
		initQuery = p.FocusKey
	}
	searchQuery, setSearchQuery := state.UseState(c, initQuery)
	debouncedQuery := state.UseDebounce(c, strings.TrimSpace(searchQuery), 160*time.Millisecond)

	remoteAddr, setRemoteAddr := state.UseState(c, shell.SavedServer)
	remotePass, setRemotePass := state.UseState(c, "")
	newProfName, setNewProfName := state.UseState(c, "")
	rawEditor, setRawEditor := state.UseState(c, "")
	pickerFilter, setPickerFilter := state.UseState(c, "")
	pickerCustomVal, setPickerCustomVal := state.UseState(c, "")
	doctorFilter, setDoctorFilter := state.UseState(c, "all")
	doctorShowAll, setDoctorShowAll := state.UseState(c, false)
	pendingScrollLeaf, setPendingScrollLeaf := state.UseState(c, "")

	// Mutex-protected edit buffers so async loadAll never races with render reads/writes.
	editMuRef := state.UseRef(c, &sync.Mutex{})
	editBufsRef := state.UseRef(c, map[string]string{})
	dirtyBufsRef := state.UseRef(c, map[string]bool{})
	_, setEditTick := state.UseState(c, 0)

	getEditBuf := func(key, fallback string) string {
		editMuRef.Current.Lock()
		defer editMuRef.Current.Unlock()
		if v, ok := editBufsRef.Current[key]; ok {
			return v
		}
		return fallback
	}
	setEditBuf := func(key, val string) {
		editMuRef.Current.Lock()
		editBufsRef.Current[key] = val
		dirtyBufsRef.Current[key] = true
		editMuRef.Current.Unlock()
		setEditTick(int(time.Now().UnixNano()))
	}
	clearDirtyBuf := func(key string) {
		editMuRef.Current.Lock()
		delete(dirtyBufsRef.Current, key)
		delete(editBufsRef.Current, key)
		editMuRef.Current.Unlock()
	}
	isDirtyBuf := func(key string) bool {
		editMuRef.Current.Lock()
		defer editMuRef.Current.Unlock()
		return dirtyBufsRef.Current[key]
	}

	updateData := func(fn func(*settingsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	loadAll := func() {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *settingsData) { d.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()

			// Publish ConfigService.List immediately so Settings renders right away!
			var sections []*configv1.Section
			var settings []*configv1.Setting
			var rawFiles *configv1.FilesResponse
			if svcs.Config != nil {
				if resp, err := svcs.Config.List(bg, &configv1.ListRequest{}); err == nil {
					sections = resp.GetSections()
					settings = resp.GetSettings()
				}
				rawFiles, _ = svcs.Config.Files(bg, &configv1.FilesRequest{})
			}
			// Refresh non-dirty edit buffers under mutex using raw editable values (NEVER localized Shown!).
			editMuRef.Current.Lock()
			for _, st := range settings {
				k := st.GetKey()
				if dirtyBufsRef.Current[k] {
					continue
				}
				editBufsRef.Current[k] = rawEditableValue(st)
			}
			editMuRef.Current.Unlock()

			updateData(func(d *settingsData) {
				d.Loaded = true
				d.Sections = sections
				d.Settings = settings
				d.RawFiles = rawFiles
			})

			var profs *profilev1.ListResponse
			if svcs.Profiles != nil {
				profs, _ = svcs.Profiles.List(bg, &profilev1.ListRequest{})
			}
			var bks *backupv1.ArchivesResponse
			if svcs.Backup != nil {
				bks, _ = svcs.Backup.Archives(bg, &backupv1.ArchivesRequest{})
			}
			var progs []*packagesv1.Program
			if svcs.Packages != nil {
				if resp, err := svcs.Packages.List(bg, &packagesv1.ListRequest{}); err == nil {
					progs = resp.GetPrograms()
				}
			}
			var offer *updatev1.Offer
			if svcs.Update != nil {
				if resp, err := svcs.Update.Check(bg, &updatev1.CheckRequest{}); err == nil {
					offer = resp.GetOffer()
				}
			}
			var srcs []*migratev1.Source
			if svcs.Migrate != nil {
				if resp, err := svcs.Migrate.Sources(bg, &migratev1.SourcesRequest{}); err == nil {
					srcs = resp.GetSources()
				}
			}
			var langs *languagesv1.ListResponse
			if svcs.Language != nil {
				langs, _ = svcs.Language.List(bg, &languagesv1.ListRequest{})
			}
			mics, _ := icebath.Microphones()
			spks, _ := icebath.Speakers()

			updateData(func(d *settingsData) {
				d.Profiles = profs
				d.Backups = bks
				d.Programs = progs
				d.UpdateOffer = offer
				d.Sources = srcs
				d.Languages = langs
				d.MicCount = len(mics)
				d.SpkCount = len(spks)
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		loadAll()
		return nil
	}, state.On(p.Runtime))

	// Build the usefulness-ordered tree model whenever sections change.
	treeModel := buildSettingsTree(data.Sections)

	ensureAncestorsExpanded := func(leafKey string) {
		ancs := treeModel.Ancestors[leafKey]
		if len(ancs) == 0 {
			return
		}
		changed := false
		next := slices.Clone(expanded)
		for _, a := range ancs {
			if !slices.Contains(next, a) {
				next = append(next, a)
				changed = true
			}
		}
		if changed {
			setExpanded(next)
		}
	}

	// Sync external navigation into Settings (including NavSeq so re-clicking local/@default always navigates!).
	// If data.Sections has not loaded yet, keep the raw target ("cfg:widgets", "cfg:browser", etc.) intact so the
	// post-hydration effect resolves it to the real leaf once ConfigService.List returns!
	state.UseEffect(c, func() state.Cleanup {
		target := resolveSettingsInitTarget(p.InitialSec)
		if len(data.Sections) == 0 {
			if target != "" {
				setActivePage(target)
				setActiveSub("")
			}
		} else {
			resolved := resolveLeafKey(treeModel, target)
			if resolved != "" {
				setActivePage(resolved)
				setActiveSub("")
				ensureAncestorsExpanded(resolved)
				setPendingScrollLeaf(resolved)
			}
		}
		if p.InitialSec == "config" && p.FocusKey != "" && p.FocusKey != "settings" {
			setSearchQuery(p.FocusKey)
			setHighlightKey("")
		} else {
			setSearchQuery("")
			if p.FocusKey != "" && p.FocusKey != p.InitialSec && p.FocusKey != "settings" {
				setHighlightKey(p.FocusKey)
			} else {
				setHighlightKey("")
			}
		}
		return nil
	}, state.On(p.InitialSec, p.FocusKey, p.NavSeq))

	// Once ConfigService.List hydrates sections, resolve the intended target leaf and expand its ancestor folder.
	state.UseEffect(c, func() state.Cleanup {
		if len(data.Sections) == 0 {
			return nil
		}
		if strings.HasPrefix(activePage, "cfg:") {
			bare := strings.TrimPrefix(activePage, "cfg:")
			if parentLeaf, ok := treeModel.ParentLeafOf[bare]; ok && parentLeaf != "" {
				setActivePage(parentLeaf)
				setActiveSub(bare)
				ensureAncestorsExpanded(parentLeaf)
				setPendingScrollLeaf(parentLeaf)
				return nil
			}
		}
		resolved := resolveLeafKey(treeModel, activePage)
		if resolved != "" && resolved != activePage {
			setActivePage(resolved)
		}
		if resolved != "" {
			ensureAncestorsExpanded(resolved)
			setPendingScrollLeaf(resolved)
		}
		return nil
	}, state.On(len(data.Sections) > 0))

	// Keep remoteAddr synced when switching servers/profiles externally.
	state.UseEffect(c, func() state.Cleanup {
		if shell.SavedServer != "" {
			setRemoteAddr(shell.SavedServer)
		}
		return nil
	}, state.On(shell.SavedServer))

	// Debounced, race-safe ConfigService.Find search.
	state.UseEffect(c, func() state.Cleanup {
		q := debouncedQuery
		gen := findGenRef.Current.Add(1)
		if q == "" {
			updateData(func(d *settingsData) {
				d.SearchHits = nil
				d.SearchBusy = false
				d.SearchErr = ""
			})
			return nil
		}
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil {
			return nil
		}
		updateData(func(d *settingsData) { d.SearchBusy = true; d.SearchErr = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Config.Find(bg, &configv1.FindRequest{Query: q})
			// Drop stale in-flight results if user typed again or cleared search!
			if findGenRef.Current.Load() != gen {
				return
			}
			if err != nil {
				updateData(func(d *settingsData) {
					d.SearchHits = nil
					d.SearchBusy = false
					d.SearchErr = rt.DescribeError(err).Message
				})
				return
			}
			updateData(func(d *settingsData) {
				d.SearchHits = resp.GetHits()
				d.SearchBusy = false
				d.SearchErr = ""
			})
		}()
		return nil
	}, state.On(debouncedQuery))

	// Typed setting saver (bool, string, nil reset, picker beside via icebath.Encoded).
	saveSetting := func(key string, val any, beside map[string]string, consented bool) {
		cli := p.Runtime.Client()
		if cli == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			vals := []icebath.SettingValue{{Key: key, Value: val}}
			for bk, bv := range beside {
				vals = append(vals, icebath.SettingValue{Key: bk, Value: icebath.Encoded(bv)})
			}
			res, err := cli.SaveSettings(bg, icebath.SettingsSave{
				Values:    vals,
				Consented: consented,
			})
			if err != nil {
				desc := rt.DescribeError(err)
				if desc.NeedsConsent {
					updateData(func(d *settingsData) {
						d.ConsentKey = key
						d.ConsentVal = val
						d.ConsentPut = false
						d.ConsentBeside = beside
						d.ConsentWhy = desc.Message
					})
					return
				}
				if p.OnNotice != nil {
					p.OnNotice(desc.Message)
				}
				return
			}
			clearDirtyBuf(key)
			if p.OnNotice != nil {
				msg := "Saved " + key
				if val == nil {
					msg = "Reset " + key + " to default"
				}
				if res != nil && res.Note != "" {
					msg = res.Note
				}
				p.OnNotice(msg)
			}
			loadAll()
			if isVoiceConfigKey(key) {
				go p.Runtime.RefreshVoice()
			}
		}()
	}

	// Raw-input setting saver using ConfigService.Put (handles numbers, durations, tags, lists natively!).
	putSetting := func(key, rawVal, tag string, consented bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Config.Put(bg, &configv1.PutRequest{
				Key:       key,
				Value:     rawVal,
				Tag:       tag,
				Consented: consented,
			})
			if err != nil {
				desc := rt.DescribeError(err)
				if desc.NeedsConsent {
					updateData(func(d *settingsData) {
						d.ConsentKey = key
						d.ConsentPut = true
						d.ConsentPutVal = rawVal
						d.ConsentPutTag = tag
						d.ConsentBeside = nil
						d.ConsentWhy = desc.Message
					})
					return
				}
				if p.OnNotice != nil {
					p.OnNotice(desc.Message)
				}
				return
			}
			clearDirtyBuf(key)
			if p.OnNotice != nil {
				msg := "Saved " + key
				if resp != nil && resp.GetNote() != "" {
					msg = resp.GetNote()
				} else if resp != nil && resp.GetWarning() != "" {
					msg = resp.GetWarning()
				}
				p.OnNotice(msg)
			}
			loadAll()
			if isVoiceConfigKey(key) {
				go p.Runtime.RefreshVoice()
			}
		}()
	}

	runDoctor := func(repair bool, findingRef string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Doctor == nil {
			return
		}
		updateData(func(d *settingsData) {
			d.DoctorBusy = true
			d.Err = ""
			if findingRef == "" {
				d.DoctorRows = nil
				d.DoctorSum = nil
				d.DoctorTotal = 0
				d.DoctorDone = 0
			}
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
			defer cancel()
			stream, err := svcs.Doctor.Run(bg, &doctorv1.RunRequest{
				Repair:  repair,
				Finding: findingRef,
			})
			if err != nil {
				updateData(func(d *settingsData) {
					d.DoctorBusy = false
					d.Err = rt.DescribeError(err).Message
				})
				return
			}
			defer stream.Close()
			var rows []*doctorv1.Result
			var sum *doctorv1.Summary
			totalChecks := 0
			for {
				ev, rerr := stream.Receive()
				if rerr != nil {
					if !errors.Is(rerr, io.EOF) {
						updateData(func(d *settingsData) { d.Err = rt.DescribeError(rerr).Message })
					}
					break
				}
				if pl := ev.GetPlan(); pl != nil {
					totalChecks = len(pl.GetChecks())
					updateData(func(d *settingsData) { d.DoctorTotal = totalChecks })
				}
				if res := ev.GetResult(); res != nil {
					rows = append(rows, res)
					snapRows := append([]*doctorv1.Result(nil), rows...)
					doneN := len(rows)
					updateData(func(d *settingsData) {
						if findingRef == "" {
							d.DoctorRows = snapRows
						}
						d.DoctorDone = doneN
					})
				}
				if s := ev.GetSummary(); s != nil {
					sum = s
				}
			}
			if findingRef != "" {
				updateData(func(d *settingsData) { d.DoctorBusy = false })
				if p.OnNotice != nil {
					p.OnNotice("Repair finished; refreshing diagnostics")
				}
				go func() {
					bg2, cancel2 := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
					defer cancel2()
					st2, err2 := svcs.Doctor.Run(bg2, &doctorv1.RunRequest{})
					if err2 != nil {
						return
					}
					defer st2.Close()
					var r2 []*doctorv1.Result
					var s2 *doctorv1.Summary
					for {
						ev2, e2 := st2.Receive()
						if e2 != nil {
							break
						}
						if ev2.GetResult() != nil {
							r2 = append(r2, ev2.GetResult())
						}
						if ev2.GetSummary() != nil {
							s2 = ev2.GetSummary()
						}
					}
					updateData(func(d *settingsData) {
						d.DoctorRows = r2
						d.DoctorSum = s2
						d.DoctorDone = len(r2)
					})
				}()
				return
			}
			updateData(func(d *settingsData) {
				d.DoctorBusy = false
				d.DoctorRows = rows
				d.DoctorSum = sum
				d.DoctorDone = len(rows)
			})
		}()
	}

	dismissFinding := func(ref string, restore bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Doctor == nil || ref == "" {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			if _, err := svcs.Doctor.Dismiss(bg, &doctorv1.DismissRequest{Ref: ref, Restore: restore}); err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if p.OnNotice != nil {
				if restore {
					p.OnNotice("Restored finding")
				} else {
					p.OnNotice("Dismissed finding")
				}
			}
			runDoctor(false, "")
		}()
	}

	// Resolve current active leaf page (strictly NEVER a folder!).
	curPage := resolveLeafKey(treeModel, activePage)
	if curPage == "" {
		curPage = treeModel.DefaultLeaf
	}

	// Deferred ScrollToItem so expanding a collapsed category finishes mounting before scrolling.
	state.UseEffect(c, func() state.Cleanup {
		if pendingScrollLeaf != "" {
			treeRef.Current.ScrollToItem(pendingScrollLeaf, style.Center)
			setPendingScrollLeaf("")
		}
		return nil
	}, state.On(pendingScrollLeaf, len(expanded)))

	// Navigate cleanly to any leaf page (plus optional inline sub-tab), expanding its category & scrolling tree into view.
	jumpToLeaf := func(leafKey, subSecKey, hlKey string) {
		if leafKey == "" {
			return
		}
		setActivePage(leafKey)
		setActiveSub(subSecKey)
		setHighlightKey(hlKey)
		findGenRef.Current.Add(1) // invalidate any in-flight Find RPC
		setSearchQuery("")
		updateData(func(d *settingsData) {
			d.SearchHits = nil
			d.SearchBusy = false
			d.SearchErr = ""
		})
		ensureAncestorsExpanded(leafKey)
		setPendingScrollLeaf(leafKey)
	}

	// Resolve any ConfigService.Find Hit to its exact leaf page + inline sub-tab!
	openSearchHit := func(hit *configv1.Hit) {
		if hit == nil {
			return
		}
		var secKey string
		var hlKey string
		if hit.GetKind() == configv1.HitKind_HIT_KIND_SECTION {
			secKey = hit.GetKey()
		} else {
			hlKey = hit.GetKey()
			// Look up computed Setting.Place first (handles Into-joined settings like stt.* -> voice, language.* -> general!).
			for _, st := range data.Settings {
				if st.GetKey() == hit.GetKey() {
					secKey = st.GetPlace()
					if secKey == "" {
						secKey = st.GetSection()
					}
					break
				}
			}
			if secKey == "" {
				secKey = hit.GetSection()
			}
		}
		// Sign-in proxy lives inside Models -> Providers now.
		if secKey == "signin_proxy" && p.OnNavigate != nil {
			p.OnNavigate(nav.Route{View: nav.ViewModels, Section: "providers"})
			return
		}
		if len(data.Sections) == 0 {
			if secKey != "" {
				jumpToLeaf("cfg:"+secKey, "", hlKey)
			}
			return
		}
		// Walk Section.Into chain (e.g. stt -> voice, language -> general)
		for range 4 {
			into, ok := treeModel.IntoOf[secKey]
			if !ok || into == "" || into == secKey {
				break
			}
			secKey = into
		}
		subSec := ""
		if parentLeaf, ok := treeModel.ParentLeafOf[secKey]; ok && parentLeaf != "" {
			subSec = secKey
			jumpToLeaf(parentLeaf, subSec, hlKey)
			return
		}
		leaf := resolveLeafKey(treeModel, "cfg:"+secKey)
		if leaf == "" {
			leaf = treeModel.DefaultLeaf
		}
		jumpToLeaf(leaf, "", hlKey)
	}

	// Open raw config.yaml / .env via ConfigService.Files + Read (+ Seed on fresh profile).
	openRaw := func(kind string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			files := data.RawFiles
			if files == nil {
				files, _ = svcs.Config.Files(bg, &configv1.FilesRequest{})
			}
			var targetPath, displayName string
			if kind == "env" {
				displayName = ".env"
				if files != nil {
					targetPath = files.GetEnv()
				}
			} else {
				displayName = "config.yaml"
				if files != nil {
					targetPath = files.GetOwn()
					if targetPath == "" {
						targetPath = files.GetShared()
					}
				}
			}
			if targetPath == "" {
				if p.OnNotice != nil {
					p.OnNotice("No " + displayName + " file available for this profile.")
				}
				return
			}
			resp, err := svcs.Config.Read(bg, &configv1.ReadRequest{Path: targetPath})
			if err != nil {
				if _, seedErr := svcs.Config.Seed(bg, &configv1.SeedRequest{Path: targetPath}); seedErr == nil {
					resp, err = svcs.Config.Read(bg, &configv1.ReadRequest{Path: targetPath})
				}
			}
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setRawEditor(resp.GetText())
			updateData(func(d *settingsData) {
				d.RawFiles = files
				d.RawFileName = displayName
				d.RawFilePath = targetPath
				d.RawErr = ""
				d.RawOpen = true
			})
		}()
	}

	isSearching := strings.TrimSpace(searchQuery) != ""
	treeSelected := curPage
	if isSearching {
		treeSelected = ""
	}

	// Left rail: airy Matrix Guide transparent sidebar, recessed search input, usefulness-ordered Tree,
	// and single footer for raw config.yaml / .env files (instead of repeating on 40+ page headers).
	leftPane := component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Padding:   style.Edges{Top: 1},
		Gap:       1,
	},
		component.Box(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, FlexShrink: style.Off},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:    "settings-search",
							Width: style.Full,
							OnKeyDown: func(ev *event.KeyEvent) {
								if ev != nil && ev.Key == event.KeyEscape && strings.TrimSpace(searchQuery) != "" {
									ev.PreventDefault()
									ev.StopPropagation()
									findGenRef.Current.Add(1)
									setSearchQuery("")
									updateData(func(d *settingsData) { d.SearchHits = nil; d.SearchBusy = false; d.SearchErr = "" })
								}
							},
						},
						Value: state.Bind(searchQuery, setSearchQuery),
					},
					Placeholder: "Find setting...",
					OnSubmit: func(string) {
						if len(data.SearchHits) > 0 {
							openSearchHit(data.SearchHits[0])
						}
					},
				},
				Prefix: "⌕ ",
			}),
		),
		component.Tree(component.TreeProps[settingsTreeNode]{
			Collection: component.Collection[settingsTreeNode]{
				Props:    component.Props{ID: "settings-tree", Label: "Settings navigation", Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero},
				Ref:      treeRef,
				Items:    treeModel.Roots,
				ItemKey:  func(it settingsTreeNode) string { return it.Key },
				ItemText: func(it settingsTreeNode) string { return it.Label },
				Selected: state.Bind(treeSelected, nil),
				OnSelect: func(e component.Entry[settingsTreeNode]) {
					if !e.Item.IsFolder {
						setActivePage(e.Key)
						setActiveSub("")
						setHighlightKey("")
						if strings.TrimSpace(searchQuery) != "" {
							findGenRef.Current.Add(1)
							setSearchQuery("")
						}
					}
				},
				ScrollMargin: 1,
			},
			Children: func(it settingsTreeNode) []settingsTreeNode { return it.Children },
			Leaf:     func(it settingsTreeNode) bool { return !it.IsFolder },
			Expanded: state.Bind(expanded, setExpanded),
			Render: func(e component.Entry[settingsTreeNode]) element.Node {
				look := style.Style{TextWrap: style.WrapTruncate, FG: t.FGSecondary}
				switch {
				case e.Item.IsFolder:
					look.Ink = style.Ink{FG: t.FG, Attrs: style.Bold}
				case e.Key == curPage && !isSearching:
					look.Ink = style.Ink{FG: t.Primary, Attrs: style.Bold}
				}
				return component.Text(e.Item.Label, look)
			},
		}),
		component.Col(component.Props{
			Width:      style.Full,
			Padding:    style.Edges{Right: 1, Bottom: 1},
			Gap:        1,
			FlexShrink: style.Off,
		},
			component.Divider(component.Props{Width: style.Full, FG: t.Border}),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
				kit.SecondaryBtn("cfg-raw-yaml", "config.yaml", style.ToneAuto, func() { openRaw("yaml") }),
				kit.SecondaryBtn("cfg-raw-env", ".env", style.ToneAuto, func() { openRaw("env") }),
			),
		),
	)

	// Human breadcrumb lookup for ConfigService.Find hits
	secTrailByKey := make(map[string]string, len(data.Sections))
	for _, s := range data.Sections {
		if len(s.GetTrail()) > 0 {
			secTrailByKey[s.GetKey()] = strings.Join(s.GetTrail(), " › ")
		} else if s.GetTitle() != "" {
			secTrailByKey[s.GetKey()] = s.GetTitle()
		}
	}

	var rightNodes []element.Node
	q := strings.TrimSpace(searchQuery)
	if q != "" {
		sub := fmt.Sprintf("%d matches", len(data.SearchHits))
		if data.SearchBusy {
			sub = "Searching..."
		}
		rightNodes = append(rightNodes, kit.SectionHead(t, fmt.Sprintf("Search · %q", q), sub,
			kit.SecondaryBtn("search-clear", "Clear", style.ToneAuto, func() {
				findGenRef.Current.Add(1)
				setSearchQuery("")
				updateData(func(d *settingsData) { d.SearchHits = nil; d.SearchBusy = false; d.SearchErr = "" })
			}),
		))
		if data.SearchErr != "" {
			rightNodes = append(rightNodes, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.SearchErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if data.SearchBusy && len(data.SearchHits) == 0 {
			rightNodes = append(rightNodes, kit.LoadingRow(t, "Searching settings..."))
		} else if len(data.SearchHits) == 0 {
			rightNodes = append(rightNodes, kit.EmptyState(t, "No matching settings", "Try another keyword or clear the search filter.", nil))
		} else {
			hoverBG, _, _ := t.Paint(style.Surface{Material: style.Panel, Elevation: 1}, 0)
			var hitRows []element.Node
			for i, h := range data.SearchHits {
				hit := h
				trail := secTrailByKey[hit.GetSection()]
				if hit.GetKind() == configv1.HitKind_HIT_KIND_SECTION {
					if tr := secTrailByKey[hit.GetKey()]; tr != "" {
						trail = tr
					} else {
						trail = "Section"
					}
				}
				if trail == "" {
					trail = hit.GetSection()
				}
				btnID := fmt.Sprintf("cfg-hit-%d", i)
				hitRows = append(hitRows, component.Box(component.Props{
					ID:         btnID,
					Label:      hit.GetTitle(),
					Role:       "button",
					Focusable:  true,
					Width:      style.Full,
					FlexShrink: style.Off,
					MouseShape: style.MouseShapePointer,
					When: style.When{
						style.Hovered:      {Ink: style.Ink{BG: hoverBG}},
						style.FocusVisible: {Ink: style.Ink{BG: hoverBG}},
					},
					OnClick: func(*event.MouseEvent) { openSearchHit(hit) },
					OnKeyDown: func(ev *event.KeyEvent) {
						if ev.Mod != 0 || ev.Repeat {
							return
						}
						if ev.Key == event.KeyEnter || ev.Key == event.KeySpace {
							ev.PreventDefault()
							ev.StopPropagation()
							openSearchHit(hit)
						}
					},
				}, kit.ListRow(t, hit.GetTitle(), trail, hit.GetDescription(),
					component.Text("›", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
				)))
			}
			if card := kit.GroupCard(t, "", "", nil, hitRows...); card != nil {
				rightNodes = append(rightNodes, card)
			}
		}
	} else {
		rightNodes = renderActiveSettingsPage(
			t, seedBind, themeCtrl, p, shell, data, voiceSnap, treeModel, curPage, activeSub, setActiveSub, highlightKey,
			remoteAddr, setRemoteAddr, remotePass, setRemotePass, newProfName, setNewProfName,
			getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting,
			updateData, loadAll, runDoctor, dismissFinding, doctorFilter, setDoctorFilter, doctorShowAll, setDoctorShowAll,
			func(st *configv1.Setting) {
				svcs := p.Runtime.Services()
				if svcs == nil || svcs.Config == nil {
					return
				}
				setPickerFilter("")
				setPickerCustomVal("")
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := svcs.Config.Options(bg, &configv1.OptionsRequest{Key: st.GetKey()})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					title := st.GetTitle()
					if title == "" {
						title = st.GetKey()
					}
					var searchable, allowCustom bool
					if pk := st.GetPicker(); pk != nil {
						searchable = pk.GetSearchable()
						allowCustom = pk.GetAllowCustom()
					}
					updateData(func(d *settingsData) {
						d.PickerKey = st.GetKey()
						d.PickerTitle = title
						d.PickerSearch = searchable || len(resp.GetOptions()) > 8
						d.PickerCustom = allowCustom
						d.PickerOpts = resp
					})
				}()
			},
		)
	}

	rightPane := kit.ScrollBody(false, rightNodes...)

	var body element.Node
	if p.Viewport.W < kit.WideFrom {
		// Compact <104 col: grouped leaf-only Select (NEVER lists folder headers as pages!)
		secOpts := make([]component.Choice[string], 0, len(treeModel.Leaves))
		for _, lf := range treeModel.Leaves {
			secOpts = append(secOpts, component.Choice[string]{
				Item:  component.Item{Label: lf.Label, Group: lf.Category},
				Value: lf.Key,
			})
		}
		body = component.Col(component.Props{
			Width:     style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinHeight: style.Zero,
			Padding:   style.Edges{Top: 1},
			Gap:       1,
		},
			component.Row(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "settings-compact-sec", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						Value: state.Bind(curPage, func(next string) {
							setActivePage(next)
							setActiveSub("")
							setHighlightKey("")
							setSearchQuery("")
						}),
					},
					Choices: component.Choices[string]{Options: secOpts},
				}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "settings-search", Width: style.Cells(24)},
							Value: state.Bind(searchQuery, setSearchQuery),
						},
						Placeholder: "Find...",
					},
					Prefix: "⌕ ",
				}),
			),
			rightPane,
		)
	} else {
		body = kit.WorkbenchCols("settings-split", p.Viewport, 28, leftPane, rightPane)
	}

	var overlays []element.Node

	// Dynamic Picker Dialog (unified Elevation-1 ModalDialog, flat hairline rows, native scrolling)
	if data.PickerOpts != nil && data.PickerKey != "" {
		pf := strings.ToLower(strings.TrimSpace(pickerFilter))
		var optRows []element.Node
		for _, o := range data.PickerOpts.GetOptions() {
			opt := o
			lbl := opt.GetTitle()
			if lbl == "" {
				lbl = opt.GetValue()
			}
			if pf != "" && !strings.Contains(strings.ToLower(lbl+" "+opt.GetDescription()+" "+opt.GetValue()), pf) {
				continue
			}
			meta := opt.GetBadge()
			if opt.GetGroup() != "" {
				if meta != "" {
					meta = opt.GetGroup() + " · " + meta
				} else {
					meta = opt.GetGroup()
				}
			}
			desc := opt.GetDescription()
			var act element.Node
			if opt.GetUnavailable() {
				act = component.Text("Unavailable", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone})
			} else if opt.GetCurrent() {
				act = kit.SecondaryBtn("pick-"+opt.GetValue(), "Current", style.Primary, func() {
					updateData(func(d *settingsData) { d.PickerKey = ""; d.PickerOpts = nil })
				})
			} else {
				act = kit.SecondaryBtn("pick-"+opt.GetValue(), "Choose", style.ToneAuto, func() {
					saveSetting(data.PickerKey, opt.GetValue(), opt.GetSets(), false)
					updateData(func(d *settingsData) { d.PickerKey = ""; d.PickerOpts = nil })
				})
			}
			if len(optRows) > 0 {
				optRows = append(optRows, kit.Hairline(t, 1))
			}
			optRows = append(optRows, kit.ListRow(t, lbl, meta, desc, act))
		}

		var dlgChildren []element.Node
		if data.PickerSearch {
			dlgChildren = append(dlgChildren, component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "picker-filter",
							Width:     style.Full,
							Material:  style.Panel,
							Elevation: style.Flat,
							AutoFocus: true,
						},
						Value: state.Bind(pickerFilter, setPickerFilter),
					},
					Placeholder: "Filter options...",
				},
				Prefix: "⌕ ",
			}))
		}
		if len(optRows) == 0 {
			dlgChildren = append(dlgChildren, component.Text("No matching options.", style.Style{FG: t.FGSecondary}))
		} else {
			dlgChildren = append(dlgChildren, component.Col(component.Props{Width: style.Full, Gap: 1}, optRows...))
		}
		if data.PickerCustom {
			dlgChildren = append(dlgChildren, kit.Hairline(t, 1), component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{
								ID:        "picker-custom",
								FlexGrow:  1,
								FlexBasis: style.Zero,
								MinWidth:  style.Zero,
								Material:  style.Panel,
								Elevation: style.Flat,
							},
							Value: state.Bind(pickerCustomVal, setPickerCustomVal),
						},
						Placeholder: "Or enter custom value...",
						OnSubmit: func(v string) {
							if strings.TrimSpace(v) != "" {
								saveSetting(data.PickerKey, strings.TrimSpace(v), nil, false)
								updateData(func(d *settingsData) { d.PickerKey = ""; d.PickerOpts = nil })
							}
						},
					},
				}),
				kit.PrimaryBtn("picker-custom-save", "Use", style.Primary, func() {
					if strings.TrimSpace(pickerCustomVal) != "" {
						saveSetting(data.PickerKey, strings.TrimSpace(pickerCustomVal), nil, false)
						updateData(func(d *settingsData) { d.PickerKey = ""; d.PickerOpts = nil })
					}
				}),
			))
		}

		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "settings-picker-dialog",
			Title:    data.PickerTitle,
			MaxWidth: 68,
			OnClose: func() {
				updateData(func(d *settingsData) { d.PickerKey = ""; d.PickerOpts = nil })
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, dlgChildren...)))
	}

	// Consent Dialog (single-title unified ConfirmDialog)
	if data.ConsentKey != "" {
		key := data.ConsentKey
		val := data.ConsentVal
		usePut := data.ConsentPut
		putVal := data.ConsentPutVal
		putTag := data.ConsentPutTag
		beside := data.ConsentBeside
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "settings-consent-dialog",
			Title:        "Confirm change to " + key,
			Message:      data.ConsentWhy,
			ConfirmLabel: "Confirm",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Warning,
			OnCancel: func() {
				updateData(func(d *settingsData) { d.ConsentKey = ""; d.ConsentBeside = nil; d.ConsentWhy = "" })
			},
			OnConfirm: func() {
				updateData(func(d *settingsData) { d.ConsentKey = ""; d.ConsentBeside = nil; d.ConsentWhy = "" })
				if usePut {
					putSetting(key, putVal, putTag, true)
				} else {
					saveSetting(key, val, beside, true)
				}
			},
		}))
	}

	// Raw config.yaml / .env Editor Dialog (Elevation-1 ModalDialog, Elevation: Flat TextArea, line numbers & active line)
	if data.RawOpen {
		fname := data.RawFileName
		fpath := data.RawFilePath
		if fpath == "" {
			fpath = fname
		}
		var rawNodes []element.Node
		if data.RawErr != "" {
			rawNodes = append(rawNodes, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.RawErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		editorBG := kit.CodeEditorBG(t)
		rawNodes = append(rawNodes, component.Box(component.Props{
			Width:   style.Full,
			BG:      editorBG,
			Padding: style.XY(1, 0),
			When: style.When{
				style.Hovered:      {BG: editorBG},
				style.Focused:      {BG: editorBG},
				style.FocusVisible: {BG: editorBG},
			},
		}, component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        "settings-raw-editor",
						Width:     style.Full,
						BG:        editorBG,
						Border:    style.Border{Frame: style.FrameNone},
						AutoFocus: true,
						When: style.When{
							style.Hovered:      {BG: editorBG},
							style.Focused:      {BG: editorBG},
							style.FocusVisible: {BG: editorBG},
						},
					},
					Value: state.Bind(rawEditor, setRawEditor),
				},
			},
			Lines:          component.Lines{LineNumbers: true},
			Rows:           16,
			MaxRows:        22,
			ActiveLine:     true,
			ExternalEditor: true,
		})))
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "settings-raw-dialog",
			Title:    "Edit " + fname,
			Subtitle: fpath,
			MaxWidth: 88,
			OnClose: func() {
				updateData(func(d *settingsData) { d.RawOpen = false; d.RawErr = "" })
			},
			Actions: []element.Node{
				kit.SecondaryBtn("raw-cancel", "Cancel", style.ToneAuto, func() {
					updateData(func(d *settingsData) { d.RawOpen = false; d.RawErr = "" })
				}),
				kit.PrimaryBtn("raw-save", "Save file", style.Primary, func() {
					svcs := p.Runtime.Services()
					if svcs == nil || svcs.Config == nil {
						return
					}
					content := rawEditor
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						_, err := svcs.Config.Write(bg, &configv1.WriteRequest{Path: fpath, Text: content})
						if err != nil {
							msg := rt.DescribeError(err).Message
							updateData(func(d *settingsData) { d.RawErr = msg })
							if p.OnNotice != nil {
								p.OnNotice(msg)
							}
							return
						}
						if p.OnNotice != nil {
							p.OnNotice("Saved " + fname)
						}
						updateData(func(d *settingsData) { d.RawOpen = false; d.RawErr = "" })
						loadAll()
					}()
				}),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, rawNodes...)))
	}

	if data.ArchiveAct != "" {
		overlays = append(overlays, ArchiveDialog(ArchiveDialogProps{
			Runtime: p.Runtime,
			Action:  data.ArchiveAct,
			Target:  data.ArchiveTgt,
			OnClose: func() { updateData(func(d *settingsData) { d.ArchiveAct = "" }) },
			OnDone: func(msg string) {
				if p.OnNotice != nil {
					p.OnNotice(msg)
				}
				loadAll()
			},
		}))
	}

	if len(overlays) == 0 {
		return body
	}
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, append([]element.Node{body}, overlays...)...)
})

// ---------------------------------------------------------------------------
// Tree Construction: Usefulness-Ordered Categories + Strictly Leaf-Only Pages
// ---------------------------------------------------------------------------

func resolveSettingsInitTarget(sec string) string {
	switch strings.ToLower(strings.TrimSpace(sec)) {
	case "", "config", "settings", "general", "language":
		return "cfg:general"
	case "profiles":
		return "sys:profiles"
	case "setup":
		return "sys:setup"
	case "server", "system", "daemon":
		return "sys:server"
	case "doctor":
		return "sys:doctor"
	case "programs", "packages":
		return "sys:programs"
	case "backups", "backup", "snapshot":
		return "sys:backups"
	case "update", "updates":
		return "sys:updates"
	case "migrate", "migrations":
		return "sys:migrate"
	case "voice":
		return "sys:voice"
	default:
		return "cfg:" + sec
	}
}

func resolveLeafKey(m settingsTreeModel, raw string) string {
	if raw == "" {
		return m.DefaultLeaf
	}
	if mapped, ok := m.SysToLeaf[raw]; ok {
		raw = mapped
	}
	if !m.IsFolder[raw] {
		if _, hasAnc := m.Ancestors[raw]; hasAnc {
			return raw
		}
	}
	if lf, ok := m.FirstLeafOf[raw]; ok && lf != "" {
		return lf
	}
	// Try stripping prefix for section keys
	if strings.HasPrefix(raw, "cfg:") {
		bare := strings.TrimPrefix(raw, "cfg:")
		if parentLeaf, ok := m.ParentLeafOf[bare]; ok && parentLeaf != "" {
			return parentLeaf
		}
		if into, ok := m.IntoOf[bare]; ok && into != "" {
			if lf := resolveLeafKey(m, "cfg:"+into); lf != "" {
				return lf
			}
		}
		if lf, ok := m.FirstLeafOf["grp:"+bare]; ok && lf != "" {
			return lf
		}
	}
	return m.DefaultLeaf
}

func sysPanelForSectionKey(key string) string {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "server", "daemon":
		return "sys:server"
	case "profiles":
		return "sys:profiles"
	case "backup", "backups":
		return "sys:backups"
	case "doctor":
		return "sys:doctor"
	case "packages", "programs":
		return "sys:programs"
	case "updates", "update":
		return "sys:updates"
	case "migrate", "migrations":
		return "sys:migrate"
	case "voice":
		return "sys:voice"
	}
	return ""
}

type settingsCategory struct {
	ID       string
	Label    string
	Priority []string // ordered section keys (first = most useful to a human user!)
}

// Clean, shallow 2-level Settings hierarchy (Category -> direct Leaf page ONLY, zero depth-3 nesting, zero "&" mashups).
// Server sub-sections (Agent -> Prompt/Tool loops, Model list -> Safeguards, Connections -> APIs, Voice -> STT/TTS, Chat apps -> platforms)
// render cleanly as inline sub-tabs on the right-hand page. Sign-in proxy lives directly on matching providers in Models -> Providers.
var curatedCategories = []settingsCategory{
	{
		ID:       "general",
		Label:    "General",
		Priority: []string{"general", "sys:setup", "profiles", "server", "backup"},
	},
	{
		ID:       "agents",
		Label:    "Agents",
		Priority: []string{"agent", "sessions", "context", "references", "trajectories", "providers", "agent.moa", "auxiliary", "models", "transports"},
	},
	{
		ID:       "tools",
		Label:    "Tool Management",
		Priority: []string{"tools", "terminal", "tools.mcp", "tools.lsp", "web", "browser", "bot_desktop", "tools.computer_use", "memory", "skills", "extensions", "widgets", "hooks", "delegation"},
	},
	{
		ID:       "chat_apps",
		Label:    "Chat Apps",
		Priority: []string{"gateway", "rooms", "bots", "meet", "msgraph", "teams_pipeline"},
	},
	{
		ID:       "automation",
		Label:    "Automation",
		Priority: []string{"cron", "loops", "webhooks", "kanban", "batch", "runner"},
	},
	{
		ID:       "safety",
		Label:    "Safety",
		Priority: []string{"approvals", "pause", "security", "security_guidance", "osv"},
	},
	{
		ID:       "secrets",
		Label:    "Secret Management",
		Priority: []string{"secrets", "vault", "credentials"},
	},
	{
		ID:       "media",
		Label:    "Media",
		Priority: []string{"voice", "image_gen", "video_gen"},
	},
	{
		ID:       "system",
		Label:    "System",
		Priority: []string{"packages", "doctor", "updates", "migrate", "api", "acp", "logging", "monitoring", "status", "launch", "lifecycle", "power", "prompt_cache", "tokenizers", "relay", "disk_cleanup", "peers", "diagnostics", "debug", "uninstall"},
	},
}

func isVoiceConfigKey(key string) bool {
	return strings.HasPrefix(key, "voice.") ||
		strings.HasPrefix(key, "stt.") ||
		strings.HasPrefix(key, "tts.") ||
		strings.HasPrefix(key, "wake_word.")
}

func categoryForSection(sec *configv1.Section) string {
	k := sec.GetKey()
	for _, cat := range curatedCategories {
		if slices.Contains(cat.Priority, k) {
			return cat.ID
		}
	}
	switch sec.GetGroup() {
	case "models", "sessions":
		return "agents"
	case "abilities":
		return "tools"
	case "safety":
		return "safety"
	case "secrets":
		return "secrets"
	case "voice", "media":
		return "media"
	default:
		return "system"
	}
}

func sectionLabel(sec *configv1.Section) string {
	lbl := strings.TrimSpace(sec.GetTitle())
	if lbl == "" {
		lbl = sec.GetKey()
	}
	if sec.GetChanged() > 0 {
		lbl = fmt.Sprintf("%s (%d)", lbl, sec.GetChanged())
	}
	return lbl
}

func buildSettingsTree(sections []*configv1.Section) settingsTreeModel {
	model := settingsTreeModel{
		IsFolder:     make(map[string]bool),
		Ancestors:    make(map[string][]string),
		FirstLeafOf:  make(map[string]string),
		SysToLeaf:    make(map[string]string),
		IntoOf:       make(map[string]string),
		SubSections:  make(map[string][]*configv1.Section),
		ParentLeafOf: make(map[string]string),
	}

	secByKey := make(map[string]*configv1.Section, len(sections))
	for _, s := range sections {
		if s.GetKey() == "signin_proxy" {
			continue // surfaced dynamically on matching provider cards in Models -> Providers
		}
		secByKey[s.GetKey()] = s
		if s.GetInto() != "" {
			model.IntoOf[s.GetKey()] = s.GetInto()
		}
		if sysKey := sysPanelForSectionKey(s.GetKey()); sysKey != "" {
			model.SysToLeaf[sysKey] = "cfg:" + s.GetKey()
		}
	}

	// Partition into top-level area sections vs nested child sections.
	// Every area section becomes a direct 2nd-level leaf in the sidebar; its descendants become inline sub-tabs!
	childOf := make(map[string][]*configv1.Section)
	intoWithChildren := make(map[string][]*configv1.Section)
	var areaSections []*configv1.Section

	for _, s := range sections {
		if s.GetKey() == "signin_proxy" {
			continue
		}
		if s.GetInto() != "" {
			continue
		}
		parent := s.GetParent()
		if s.GetArea() || parent == "" {
			areaSections = append(areaSections, s)
			continue
		}
		childOf[parent] = append(childOf[parent], s)
	}
	for _, s := range sections {
		if s.GetKey() == "signin_proxy" {
			continue
		}
		if s.GetInto() != "" && len(childOf[s.GetKey()]) > 0 {
			intoWithChildren[s.GetInto()] = append(intoWithChildren[s.GetInto()], s)
		}
	}

	// Flatten descendant child sections of each area so the right-hand page presents them as clean inline sub-tabs.
	var collectSubs func(areaKey, curKey string)
	collectSubs = func(areaKey, curKey string) {
		for _, sub := range intoWithChildren[curKey] {
			// Into intermediary (e.g., stt, tts, wake_word): collect its concrete children under areaKey.
			collectSubs(areaKey, sub.GetKey())
		}
		for _, ch := range childOf[curKey] {
			model.SubSections[areaKey] = append(model.SubSections[areaKey], ch)
			model.ParentLeafOf[ch.GetKey()] = "cfg:" + areaKey
			collectSubs(areaKey, ch.GetKey())
		}
	}
	for _, area := range areaSections {
		collectSubs(area.GetKey(), area.GetKey())
	}

	// Bucket area sections into usefulness-ordered categories
	byCat := make(map[string][]*configv1.Section)
	for _, s := range areaSections {
		cid := categoryForSection(s)
		byCat[cid] = append(byCat[cid], s)
	}

	for _, cat := range curatedCategories {
		list := byCat[cat.ID]
		rankOf := make(map[string]int, len(cat.Priority))
		for idx, pk := range cat.Priority {
			rankOf[pk] = idx
		}
		sort.SliceStable(list, func(i, j int) bool {
			ri, oki := rankOf[list[i].GetKey()]
			rj, okj := rankOf[list[j].GetKey()]
			if oki && okj {
				return ri < rj
			}
			if oki {
				return true
			}
			if okj {
				return false
			}
			return strings.ToLower(list[i].GetTitle()) < strings.ToLower(list[j].GetTitle())
		})

		var children []settingsTreeNode
		insertedSetup := false
		for _, s := range list {
			children = append(children, settingsTreeNode{
				Key:      "cfg:" + s.GetKey(),
				Label:    sectionLabel(s),
				Category: cat.Label,
				IsFolder: false,
			})
			if cat.ID == "general" && s.GetKey() == "general" {
				children = append(children, settingsTreeNode{
					Key:      "sys:setup",
					Label:    "Setup",
					Category: cat.Label,
					IsFolder: false,
				})
				insertedSetup = true
			}
		}
		if cat.ID == "general" && !insertedSetup {
			children = append(children, settingsTreeNode{
				Key:      "sys:setup",
				Label:    "Setup",
				Category: cat.Label,
				IsFolder: false,
			})
		}
		// Fallback operational leaves before ConfigService.List hydrates
		if len(sections) == 0 {
			switch cat.ID {
			case "general":
				children = []settingsTreeNode{
					{Key: "cfg:general", Label: "General", Category: cat.Label},
					{Key: "sys:setup", Label: "Setup", Category: cat.Label},
					{Key: "sys:profiles", Label: "Profiles", Category: cat.Label},
					{Key: "sys:server", Label: "Server", Category: cat.Label},
					{Key: "sys:backups", Label: "Backups", Category: cat.Label},
				}
			case "system":
				children = []settingsTreeNode{
					{Key: "sys:programs", Label: "Programs", Category: cat.Label},
					{Key: "sys:doctor", Label: "Doctor", Category: cat.Label},
					{Key: "sys:updates", Label: "Updates", Category: cat.Label},
				}
			}
		}
		if len(children) == 0 {
			continue
		}
		model.Roots = append(model.Roots, settingsTreeNode{
			Key:      "grp:cat:" + cat.ID,
			Label:    cat.Label,
			Category: cat.Label,
			IsFolder: true,
			Children: children,
		})
	}

	// Index folder flags, ancestors, first leaf of every folder, and flat leaf list
	var walk func(node settingsTreeNode, trail []string) string
	walk = func(node settingsTreeNode, trail []string) string {
		if node.IsFolder {
			model.IsFolder[node.Key] = true
			nextTrail := append(slices.Clone(trail), node.Key)
			firstLeaf := ""
			for _, ch := range node.Children {
				lf := walk(ch, nextTrail)
				if firstLeaf == "" {
					firstLeaf = lf
				}
			}
			model.FirstLeafOf[node.Key] = firstLeaf
			return firstLeaf
		}
		model.Ancestors[node.Key] = slices.Clone(trail)
		model.Leaves = append(model.Leaves, node)
		if model.DefaultLeaf == "" {
			model.DefaultLeaf = node.Key
		}
		return node.Key
	}
	for _, root := range model.Roots {
		walk(root, nil)
	}
	if _, ok := model.Ancestors["cfg:general"]; ok {
		model.DefaultLeaf = "cfg:general"
	} else if _, ok := model.Ancestors["cfg:profiles"]; ok {
		model.DefaultLeaf = "cfg:profiles"
	}
	return model
}

// ---------------------------------------------------------------------------
// Active Page Dispatcher (Unified Operational Panel + Grouped Schema Settings)
// ---------------------------------------------------------------------------

func renderActiveSettingsPage(
	t style.Theme,
	seedBind state.Binding[style.Seed],
	themeCtrl theme.Controller,
	p SettingsViewProps,
	shell rt.ShellSnapshot,
	data settingsData,
	voiceSnap rt.VoiceSnapshot,
	treeModel settingsTreeModel,
	curPage, activeSub string,
	setActiveSub func(string),
	highlightKey string,
	remoteAddr string,
	setRemoteAddr func(string),
	remotePass string,
	setRemotePass func(string),
	newProfName string,
	setNewProfName func(string),
	getEditBuf func(key, fallback string) string,
	setEditBuf func(key, val string),
	isDirtyBuf func(key string) bool,
	saveSetting func(key string, val any, beside map[string]string, consented bool),
	putSetting func(key, rawVal, tag string, consented bool),
	updateData func(func(*settingsData)),
	loadAll func(),
	runDoctor func(repair bool, findingRef string),
	dismissFinding func(ref string, restore bool),
	doctorFilter string,
	setDoctorFilter func(string),
	doctorShowAll bool,
	setDoctorShowAll func(bool),
	openPicker func(*configv1.Setting),
) []element.Node {
	var secKey string
	var sysKey string
	if strings.HasPrefix(curPage, "cfg:") {
		secKey = strings.TrimPrefix(curPage, "cfg:")
		sysKey = sysPanelForSectionKey(secKey)
	} else {
		sysKey = curPage
	}

	var nodes []element.Node
	// Operational interactive panel first when applicable (Profiles, Server, Backups, Doctor, Programs, Updates, Setup, Migrate, Voice)
	switch sysKey {
	case "sys:server":
		nodes = append(nodes, renderServerSection(t, p, shell, data, remoteAddr, setRemoteAddr, remotePass, setRemotePass, updateData)...)
	case "sys:profiles":
		nodes = append(nodes, renderProfilesSection(t, p, data, newProfName, setNewProfName, updateData, loadAll)...)
	case "sys:backups":
		nodes = append(nodes, renderBackupsSection(t, p, data, updateData, loadAll)...)
	case "sys:doctor":
		nodes = append(nodes, renderDoctorSection(t, data, runDoctor, dismissFinding, doctorFilter, setDoctorFilter, doctorShowAll, setDoctorShowAll)...)
	case "sys:programs":
		nodes = append(nodes, renderProgramsSection(t, p, data, loadAll)...)
	case "sys:updates":
		nodes = append(nodes, renderUpdatesSection(t, p, data, loadAll)...)
	case "sys:setup":
		return []element.Node{SetupPanel(SetupPanelProps{Runtime: p.Runtime, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice})}
	case "sys:migrate":
		nodes = append(nodes, renderMigrateSection(t, p, data, loadAll)...)
	case "sys:voice":
		nodes = append(nodes, renderVoiceHardwareSection(t, p, data, voiceSnap)...)
	}

	if secKey != "" {
		subs := treeModel.SubSections[secKey]
		targetSec := secKey
		var subSwitcher element.Node
		if len(subs) > 0 {
			// Resolve active inline sub-tab (defaults to parent overview section).
			validSub := activeSub == "" || activeSub == secKey
			if !validSub {
				for _, ch := range subs {
					if ch.GetKey() == activeSub {
						validSub = true
						break
					}
				}
			}
			if !validSub {
				activeSub = ""
			}
			if activeSub != "" {
				targetSec = activeSub
			}

			secTitleByKey := make(map[string]string, len(data.Sections))
			for _, s := range data.Sections {
				secTitleByKey[s.GetKey()] = s.GetTitle()
			}
			subLabel := func(ch *configv1.Section) string {
				lbl := sectionLabel(ch)
				if par := ch.GetParent(); par != "" && par != secKey {
					if pt := secTitleByKey[par]; pt != "" && !strings.HasPrefix(strings.ToLower(lbl), strings.ToLower(pt)) {
						lbl = pt + " · " + lbl
					}
				}
				return lbl
			}

			if len(subs)+1 <= 6 {
				opts := make([]kit.SegmentOption, 0, len(subs)+1)
				opts = append(opts, kit.SegmentOption{ID: "subsec-" + secKey + "-main", Label: "General", Value: secKey})
				for _, ch := range subs {
					opts = append(opts, kit.SegmentOption{
						ID:    "subsec-" + ch.GetKey(),
						Label: subLabel(ch),
						Value: ch.GetKey(),
					})
				}
				subSwitcher = kit.SegmentedBar("cfg-subsec-"+secKey, opts, targetSec, func(next string) {
					if next == secKey {
						setActiveSub("")
					} else {
						setActiveSub(next)
					}
				})
			} else {
				choices := make([]component.Choice[string], 0, len(subs)+1)
				choices = append(choices, component.Choice[string]{
					Item:  component.Item{Label: "General"},
					Value: secKey,
				})
				for _, ch := range subs {
					grp := ""
					if par := ch.GetParent(); par != "" && par != secKey {
						grp = secTitleByKey[par]
					}
					choices = append(choices, component.Choice[string]{
						Item:  component.Item{Label: sectionLabel(ch), Group: grp},
						Value: ch.GetKey(),
					})
				}
				subSwitcher = component.Row(component.Props{Width: style.Full, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
					component.Text("Section", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
					component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "cfg-subsec-select-" + secKey, Width: style.Cells(34)},
							Value: state.Bind(targetSec, func(next string) {
								if next == secKey {
									setActiveSub("")
								} else {
									setActiveSub(next)
								}
							}),
						},
						Choices: component.Choices[string]{
							Options: choices,
							Filter:  component.Filter{Show: true, Placeholder: "Filter sections..."},
						},
					}),
				)
			}
		}

		cfgNodes := renderConfigSectionGroups(
			t, seedBind, themeCtrl, p, data, secKey, targetSec, subSwitcher, highlightKey, sysKey == "",
			getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting, openPicker,
		)
		nodes = append(nodes, cfgNodes...)
	}
	return nodes
}

// ---------------------------------------------------------------------------
// Schema Section Renderer (Matrix Guide GroupCards + Divider + SettingRows)
// ---------------------------------------------------------------------------

func renderConfigSectionGroups(
	t style.Theme,
	seedBind state.Binding[style.Seed],
	themeCtrl theme.Controller,
	p SettingsViewProps,
	data settingsData,
	areaKey, secKey string,
	subSwitcher element.Node,
	highlightKey string,
	showHeader bool,
	getEditBuf func(key, fallback string) string,
	setEditBuf func(key, val string),
	isDirtyBuf func(key string) bool,
	saveSetting func(key string, val any, beside map[string]string, consented bool),
	putSetting func(key, rawVal, tag string, consented bool),
	openPicker func(*configv1.Setting),
) []element.Node {
	var areaSec, sec *configv1.Section
	secTitleByKey := make(map[string]string, len(data.Sections))
	for _, s := range data.Sections {
		secTitleByKey[s.GetKey()] = s.GetTitle()
		if s.GetKey() == areaKey {
			areaSec = s
		}
		if s.GetKey() == secKey {
			sec = s
		}
	}
	headSec := areaSec
	if headSec == nil {
		headSec = sec
	}

	title := areaKey
	if len(title) > 0 {
		clean := strings.ReplaceAll(title, "_", " ")
		if dot := strings.LastIndex(clean, "."); dot >= 0 && dot+1 < len(clean) {
			clean = clean[dot+1:]
		}
		title = strings.ToUpper(clean[:1]) + clean[1:]
	}
	desc := ""
	if headSec != nil {
		if headSec.GetTitle() != "" {
			title = headSec.GetTitle()
		}
		desc = headSec.GetDescription()
	}
	if areaKey == "general" {
		desc = "Appearance, language, and time zone"
	}

	var nodes []element.Node
	if showHeader {
		nodes = append(nodes, kit.SectionHead(t, title, desc))
	}
	if subSwitcher != nil {
		nodes = append(nodes, subSwitcher)
	}

	if sec != nil && sec.GetDomain() != nil && sec.GetDomain().GetDomain() != "" && p.OnNavigate != nil {
		domTarget := sec.GetDomain().GetDomain()
		domLabel := sec.GetDomain().GetLabel()
		if domLabel == "" {
			domLabel = "Open " + domTarget
		}
		nodes = append(nodes, kit.TintBar(t, style.Primary, 2,
			component.Text("Managed in dedicated workspace", style.Style{FG: t.FG}),
			kit.PrimaryBtn("cfg-domain-open", domLabel, style.Primary, func() {
				p.OnNavigate(nav.ResolveOpenView(domTarget, ""))
			}),
		))
	}

	// Filter settings strictly using Setting.Place == secKey (respects Section.Into & never leaks child areas!),
	// excluding Internal, CoveredBy, and EntryOf fields per config.proto!
	var primary, advanced []*configv1.Setting
	for _, st := range data.Settings {
		if st.GetInternal() || st.GetCoveredBy() != "" || st.GetEntryOf() != "" {
			continue
		}
		place := st.GetPlace()
		if place == "" {
			place = st.GetSection()
		}
		if place != secKey {
			continue
		}
		if st.GetAdvanced() {
			advanced = append(advanced, st)
		} else {
			primary = append(primary, st)
		}
	}

	if len(primary) == 0 && len(advanced) == 0 && secKey != "general" {
		if !data.Loaded {
			nodes = append(nodes, kit.LoadingRow(t, "Loading settings..."))
		} else if showHeader {
			nodes = append(nodes, kit.EmptyState(t, "No editable settings in this section", "Use config.yaml or the dedicated view to inspect advanced options.", nil))
		}
		return nodes
	}

	// Group primary settings cleanly: merge single-item Into sub-sections into the primary card
	// (avoiding bloated 1-row-per-box cards!), and break out multi-item sub-sections into titled GroupCards.
	type groupBucket struct {
		key   string
		title string
		items []*configv1.Setting
	}
	var buckets []*groupBucket
	bucketIdx := make(map[string]int)
	for _, st := range primary {
		gk := st.GetSection()
		if gk == "" {
			gk = secKey
		}
		idx, exists := bucketIdx[gk]
		if !exists {
			gt := secTitleByKey[gk]
			if gk == secKey {
				gt = ""
				if !showHeader {
					gt = "Configuration"
				}
			}
			idx = len(buckets)
			bucketIdx[gk] = idx
			buckets = append(buckets, &groupBucket{key: gk, title: gt})
		}
		buckets[idx].items = append(buckets[idx].items, st)
	}

	var mergedPrimary []element.Node
	if secKey == "general" {
		reg := themeCtrl.Registry
		if reg == nil {
			reg = theme.DefaultRegistry
		}
		activeSpec, curVariant := themeCtrl.Active()
		applyTheme := themeCtrl.Apply
		if applyTheme == nil {
			applyTheme = func(id string, v theme.Variant) {
				sp, ok := reg.Get(id)
				if !ok {
					sp = reg.Default()
				}
				seedBind.Update(func(prev style.Seed) style.Seed {
					return sp.SeedFor(v, prev.Settings)
				})
			}
		}

		// Row 1: Theme dropdown (extensible registry starting with "Icebath")
		allThemes := reg.List()
		themeChoices := make([]component.Choice[string], 0, len(allThemes))
		for _, sp := range allThemes {
			themeChoices = append(themeChoices, component.Choice[string]{
				Item:  component.Item{ID: sp.ID, Label: sp.Name, Description: sp.Description},
				Value: sp.ID,
			})
		}
		themeSelect := kit.MarkTall(component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "settings-theme", Width: style.Cells(26)},
				Value: state.Bind(activeSpec.ID, func(nextID string) {
					if nextID != "" {
						applyTheme(nextID, curVariant)
					}
				}),
			},
			Choices: component.Choices[string]{Options: themeChoices},
		}))
		mergedPrimary = append(mergedPrimary, kit.SettingRow(t, "Theme", "", "Visual style preset for the terminal interface.", themeSelect, highlightKey == "theme"))

		// Row 2: Dynamic Theme variant (Dark / Light / System when both exist; disabled immutable field when single-variant)
		var variantCtrl element.Node
		variantDesc := "Choose Dark, Light, or follow your terminal."
		if activeSpec.HasBoth() {
			variantCtrl = kit.SegmentedBar("settings-theme-variant", []kit.SegmentOption{
				{ID: "settings-theme-dark", Label: "Dark", Value: string(theme.VariantDark)},
				{ID: "settings-theme-light", Label: "Light", Value: string(theme.VariantLight)},
				{ID: "settings-theme-system", Label: "System", Value: string(theme.VariantSystem)},
			}, string(curVariant), func(v string) {
				applyTheme(activeSpec.ID, theme.Variant(v))
			})
		} else {
			only := activeSpec.NormalizeVariant(curVariant)
			variantDesc = fmt.Sprintf("Fixed to %s for %s.", only.Label(), activeSpec.Name)
			variantCtrl = kit.MarkTall(component.Button(component.ButtonProps{
				Props: component.Props{
					ID:         "settings-theme-variant-locked",
					Label:      only.Label(),
					Material:   style.Tint,
					Tone:       style.Neutral,
					Height:     style.Cells(3),
					Disabled:   true,
					FlexShrink: style.Off,
				},
			}))
		}
		mergedPrimary = append(mergedPrimary, kit.SettingRow(t, "Theme variant", "", variantDesc, variantCtrl, highlightKey == "theme_variant"))
	}
	var extraCards []element.Node
	primaryTitle := ""
	if !showHeader {
		primaryTitle = "Configuration"
	}
	for _, b := range buckets {
		dupTitle := b.title != "" && len(b.items) > 0 && strings.EqualFold(b.title, b.items[0].GetTitle())
		if b.key == secKey || len(b.items) == 1 || (dupTitle && len(b.items) <= 2) {
			for _, st := range b.items {
				mergedPrimary = append(mergedPrimary, renderSettingRow(t, p, data, st, st.GetKey() == highlightKey, getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting, openPicker))
			}
			continue
		}
		var rows []element.Node
		for _, st := range b.items {
			rows = append(rows, renderSettingRow(t, p, data, st, st.GetKey() == highlightKey, getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting, openPicker))
		}
		if card := kit.GroupCard(t, b.title, "", nil, rows...); card != nil {
			extraCards = append(extraCards, card)
		}
	}
	if card := kit.GroupCard(t, primaryTitle, "", nil, mergedPrimary...); card != nil {
		nodes = append(nodes, card)
	}
	nodes = append(nodes, extraCards...)

	if len(advanced) > 0 {
		var advRows []element.Node
		for _, st := range advanced {
			advRows = append(advRows, renderSettingRow(t, p, data, st, st.GetKey() == highlightKey, getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting, openPicker))
		}
		if card := kit.GroupCard(t, "Advanced", "", nil, advRows...); card != nil {
			nodes = append(nodes, card)
		}
	}

	return nodes
}

func rawEditableValue(st *configv1.Setting) string {
	if st == nil {
		return ""
	}
	if inp := st.GetInput(); inp != "" {
		return inp
	}
	v := strings.TrimSpace(icebath.ValueText(st.GetValue()))
	if v == "null" || v == "~" {
		return ""
	}
	return v
}

func effectiveLanguageInfo(data settingsData) (code, name string) {
	code = "en"
	if data.Languages != nil && strings.TrimSpace(data.Languages.GetSpeaking()) != "" {
		code = strings.TrimSpace(data.Languages.GetSpeaking())
	}
	if data.Languages != nil {
		for _, lg := range data.Languages.GetLanguages() {
			if strings.EqualFold(lg.GetId(), code) {
				if n := strings.TrimSpace(lg.GetEnglish()); n != "" {
					return code, n
				}
				if n := strings.TrimSpace(lg.GetEndonym()); n != "" {
					return code, n
				}
			}
		}
	}
	if strings.EqualFold(code, "en") {
		return "en", "English"
	}
	return code, code
}

func renderSettingRow(
	t style.Theme,
	p SettingsViewProps,
	data settingsData,
	st *configv1.Setting,
	highlighted bool,
	getEditBuf func(key, fallback string) string,
	setEditBuf func(key, val string),
	isDirtyBuf func(key string) bool,
	saveSetting func(key string, val any, beside map[string]string, consented bool),
	putSetting func(key, rawVal, tag string, consented bool),
	openPicker func(*configv1.Setting),
) element.Node {
	key := st.GetKey()
	title := st.GetTitle()
	if title == "" {
		title = key
	}

	// Raw YAML value for accurate Toggle / Select / Input binding (NEVER localized Shown!)
	rawVal := rawEditableValue(st)
	shownVal := strings.TrimSpace(st.GetShown())

	// Compact inline status tags right next to the title
	var tags []string
	if st.GetChanged() {
		tags = append(tags, "Modified")
	}
	switch st.GetSource() {
	case configv1.Source_SOURCE_ENVIRONMENT:
		if v := st.GetVariable(); v != "" {
			tags = append(tags, "env:"+v)
		} else {
			tags = append(tags, "Env")
		}
	case configv1.Source_SOURCE_MANAGED:
		tags = append(tags, "Managed")
	}
	switch st.GetApply() {
	case configv1.Apply_APPLY_NEXT_MESSAGE:
		tags = append(tags, "Next message")
	case configv1.Apply_APPLY_NEW_SESSIONS:
		tags = append(tags, "New sessions")
	case configv1.Apply_APPLY_RESTART:
		tags = append(tags, "Restart")
	}
	if st.GetLocked() != "" {
		tags = append(tags, "Locked")
	}

	desc := strings.TrimSpace(st.GetDescription())
	locked := st.GetLocked() != ""

	// Clarify known opaque or contradictory server descriptions without altering server semantics.
	switch key {
	case "setup.profile_offer":
		desc = "On your profile's first message, offer once to learn your name, role, and preferences and save them to Memory (asks before any lookup)."
	case "language.use":
		desc = "Interface, command messages, and default language (falls back to OS or chat-app language when unset)."
	case "language.agent":
		effCode, effName := effectiveLanguageInfo(data)
		on := strings.EqualFold(rawVal, "true") || rawVal == "1" || strings.EqualFold(rawVal, "yes")
		if strings.EqualFold(effCode, "en") {
			tags = append(tags, "No effect in English")
		} else if on {
			tags = append(tags, "Active · "+effName)
		} else {
			tags = append(tags, "UI only · agent matches prompt")
		}
	}
	meta := strings.Join(tags, " · ")

	var control element.Node
	switch {
	case st.GetCustom():
		// Custom settings are managed via their domain RPC view, never SetAll!
		target := ""
		lbl := "Manage"
		if st.GetDomain() != nil && st.GetDomain().GetDomain() != "" {
			target = st.GetDomain().GetDomain()
			if st.GetDomain().GetLabel() != "" {
				lbl = st.GetDomain().GetLabel()
			}
		} else if st.GetSlash() != "" {
			target = strings.TrimPrefix(st.GetSlash(), "/")
		}
		if target != "" && p.OnNavigate != nil {
			lowLbl := strings.ToLower(strings.TrimSpace(lbl))
			if !strings.HasPrefix(lowLbl, "open ") && !strings.HasPrefix(lowLbl, "manage") && !strings.HasPrefix(lowLbl, "configure") && !strings.HasPrefix(lowLbl, "edit ") && !strings.HasPrefix(lowLbl, "view ") {
				lbl = "Open " + lbl
			}
			tgt := target
			control = kit.SecondaryBtn("set-open-"+key, lbl, style.ToneAuto, func() {
				p.OnNavigate(nav.ResolveOpenView(tgt, ""))
			})
		} else if shownVal != "" {
			control = component.Text(shownVal, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone})
		}

	case st.GetPicks() != "" || st.GetPicker() != nil:
		// Inline aligned value-picker trigger button (NO detached Choose..., NO redundant "Current: ..." line!)
		curDisp := shownVal
		if key == "language.use" && rawVal == "" {
			_, effName := effectiveLanguageInfo(data)
			curDisp = "System (" + effName + ")"
		}
		if curDisp == "" {
			curDisp = st.GetDefaultShown()
		}
		if curDisp == "" {
			curDisp = "Choose..."
		}
		control = kit.MarkTall(component.Button(component.ButtonProps{
			Props: component.Props{
				ID:             "set-pick-" + key,
				Width:          style.Cells(26),
				Material:       style.Panel,
				Elevation:      -1,
				JustifyContent: style.SpaceBetween,
				Disabled:       locked,
				FlexShrink:     style.Off,
				OnClick: func(*event.MouseEvent) {
					if !locked {
						openPicker(st)
					}
				},
			},
		},
			component.Text(curDisp, style.Style{FG: t.FG, TextWrap: style.WrapTruncate}),
			component.Text("⌄", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		))

	case st.GetKind() == configv1.Kind_KIND_TOGGLE:
		// Read true/false from raw YAML value (fixes broken localized "On"/"Off" bug!)
		on := strings.EqualFold(rawVal, "true") || rawVal == "1" || strings.EqualFold(rawVal, "yes")
		control = component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "set-toggle-" + key, Disabled: locked},
				Value: state.Bind(on, func(next bool) {
					if !locked {
						saveSetting(key, next, nil, false)
					}
				}),
			},
		})

	case st.GetKind() == configv1.Kind_KIND_CHOICE && len(st.GetOptions()) > 0:
		// Bind Select strictly to raw Option.GetValue() (fixes broken "Select..." mismatch!)
		// Inside transparent GroupCard, default WellStyle (Panel -1) renders a crisp visible well!
		opts := make([]component.Choice[string], 0, len(st.GetOptions()))
		matchedVal := rawVal
		for _, o := range st.GetOptions() {
			lbl := o.GetTitle()
			if lbl == "" {
				lbl = o.GetValue()
			}
			opts = append(opts, component.Choice[string]{
				Item:  component.Item{Label: lbl, Description: o.GetDescription()},
				Value: o.GetValue(),
			})
			if o.GetCurrent() {
				matchedVal = o.GetValue()
			}
		}
		control = kit.MarkTall(component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "set-choice-" + key, Width: style.Cells(26), Disabled: locked},
				Value: state.Bind(matchedVal, func(next string) {
					if !locked && next != "" {
						saveSetting(key, next, nil, false)
					}
				}),
			},
			Choices:     component.Choices[string]{Options: opts},
			Placeholder: shownVal,
		}))

	case st.GetKind() == configv1.Kind_KIND_TEXT && len(st.GetNames()) > 0:
		// Named free-text settings (e.g. general.timezone with ~418 IANA zones) render as an instant-save searchable Select!
		opts := make([]component.Choice[string], 0, len(st.GetNames())+2)
		hasRaw := rawVal == ""
		if st.GetEmpty() {
			zeroLbl := cmp.Or(strings.TrimSpace(st.GetZero()), "Server default")
			opts = append(opts, component.Choice[string]{
				Item:  component.Item{Label: zeroLbl, Description: "Use server default", Keywords: []string{"default", "auto", "server"}},
				Value: "",
			})
		}
		for _, n := range st.GetNames() {
			val := n.GetValue()
			if val == rawVal {
				hasRaw = true
			}
			lbl := cmp.Or(strings.TrimSpace(n.GetTitle()), val)
			opts = append(opts, component.Choice[string]{
				Item: component.Item{
					Label:       lbl,
					Description: n.GetDescription(),
					Group:       n.GetGroup(),
					Keywords:    []string{val, n.GetDescription()},
				},
				Value: val,
			})
		}
		if !hasRaw && rawVal != "" {
			opts = append([]component.Choice[string]{{
				Item:  component.Item{Label: rawVal},
				Value: rawVal,
			}}, opts...)
		}
		control = kit.MarkTall(component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "set-names-" + key, Width: style.Cells(26), Disabled: locked},
				Value: state.Bind(rawVal, func(next string) {
					if !locked && (next != "" || st.GetEmpty()) {
						saveSetting(key, next, nil, false)
					}
				}),
			},
			Choices: component.Choices[string]{
				Options: opts,
				Filter:  component.Filter{Show: len(opts) > 8, Placeholder: "Search..."},
				OnCustom: func(q string) {
					if !locked {
						saveSetting(key, strings.TrimSpace(q), nil, false)
					}
				},
			},
			Placeholder: cmp.Or(shownVal, st.GetZero(), "Select..."),
		}))

	default:
		fallbackVal := rawVal
		if st.GetSecret() {
			fallbackVal = ""
		}
		cur := getEditBuf(key, fallbackVal)
		placeholder := st.GetDefaultShown()
		if placeholder == "" {
			placeholder = st.GetZero()
		}
		var mask rune
		if st.GetSecret() {
			mask = '•'
			if shownVal != "" {
				placeholder = "Saved · replace"
			}
		}
		unitSuffix := st.GetInputTag()
		if unitSuffix == "" {
			unitSuffix = st.GetUnit()
		}
		shownCheck := cur
		if shownCheck == "" {
			shownCheck = placeholder
		}
		if unitSuffix != "" && (strings.Contains(shownCheck, " ") || strings.HasSuffix(strings.ToLower(shownCheck), strings.ToLower(unitSuffix))) {
			unitSuffix = ""
		}

		commit := func(v string) {
			if locked {
				return
			}
			putSetting(key, v, st.GetInputTag(), false)
		}

		ctrlParts := []element.Node{
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "set-input-" + key, Width: style.Cells(26), Disabled: locked},
						Value: state.Bind(cur, func(v string) { setEditBuf(key, v) }),
					},
					Placeholder: placeholder,
					OnSubmit:    commit,
				},
				Suffix: unitSuffix,
				Mask:   mask,
			}),
		}
		if isDirtyBuf(key) && !locked {
			ctrlParts = append(ctrlParts, kit.PrimaryBtn("set-save-"+key, "Save", style.Primary, func() { commit(getEditBuf(key, fallbackVal)) }))
		}
		control = kit.MarkTall(component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, ctrlParts...))
	}

	if st.GetChanged() && !locked && !st.GetCustom() && control != nil {
		if st.GetKind() == configv1.Kind_KIND_TOGGLE {
			control = component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
				control,
				kit.PlainBtn("set-reset-"+key, "Reset", t.FGSecondary, true, func() {
					saveSetting(key, nil, nil, false)
				}),
			)
		} else {
			control = kit.MarkTall(component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				control,
				kit.PlainBtn("set-reset-"+key, "Reset", t.FGSecondary, false, func() {
					saveSetting(key, nil, nil, false)
				}),
			))
		}
	}

	return kit.SettingRow(t, title, meta, desc, control, highlighted)
}

// ---------------------------------------------------------------------------
// Unified Operational Sections (Server, Profiles, Backups, Doctor, Programs, Updates, Migrate, Voice)
// ---------------------------------------------------------------------------

func renderServerSection(
	t style.Theme,
	p SettingsViewProps,
	shell rt.ShellSnapshot,
	data settingsData,
	remoteAddr string,
	setRemoteAddr func(string),
	remotePass string,
	setRemotePass func(string),
	updateData func(func(*settingsData)),
) []element.Node {
	svcs := p.Runtime.Services()
	statusTxt := "Connected"
	if !shell.Connected {
		statusTxt = "Disconnected"
	}
	if shell.Version != "" {
		statusTxt += " · " + shell.Version
	}

	mode := "Local server"
	if !shell.Local && shell.ServerName != "" && shell.ServerName != "local" {
		mode = "Remote · " + shell.ServerName
	} else if shell.ReachFell != "" {
		mode = "Local fallback (" + shell.ReachFell + " unreachable)"
	}

	devMode := strings.ToLower(strings.TrimSpace(shell.DeviceMode))
	if devMode == "" {
		devMode = "ask"
	}
	devOpts := []kit.SegmentOption{
		{ID: "device-mode-off", Label: "Off", Value: "off"},
		{ID: "device-mode-ask", Label: "Ask", Value: "ask"},
		{ID: "device-mode-always", Label: "Always", Value: "always"},
	}

	pauseLabel := "Pause all"
	pauseTone := style.Danger
	if shell.Paused {
		pauseLabel = "Resume all"
		pauseTone = style.Success
	}

	connectServer := func(addr, pass string) {
		addr = strings.TrimSpace(addr)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			// Writes/clears THIS computer's local server.json via icebath.Save (never accidentally editing the remote host!).
			redacted, err := p.Runtime.SaveRemoteServer(bg, addr, pass)
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setRemotePass("")
			if p.OnNotice != nil {
				if addr == "" {
					p.OnNotice("Switched to local server")
				} else {
					p.OnNotice("Connecting to " + cmp.Or(redacted, addr))
				}
			}
		}()
	}

	var remoteControls []element.Node
	remoteControls = append(remoteControls,
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "server-addr-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(26)},
					Value: state.Bind(remoteAddr, setRemoteAddr),
				},
				Placeholder: "https://host:7433 or invite link",
				OnSubmit:    func(v string) { connectServer(v, remotePass) },
			},
		}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "server-pass-input", Width: style.Cells(18)},
					Value: state.Bind(remotePass, setRemotePass),
				},
				Placeholder: "Password",
				OnSubmit:    func(v string) { connectServer(remoteAddr, v) },
			},
			Mask: '•',
		}),
		kit.PrimaryBtn("server-connect-btn", "Connect", style.Primary, func() { connectServer(remoteAddr, remotePass) }),
	)
	if !shell.Local || shell.SavedServer != "" {
		remoteControls = append(remoteControls, kit.SecondaryBtn("server-local-btn", "Use local", style.ToneAuto, func() {
			setRemoteAddr("")
			connectServer("", "")
		}))
	}
	if shell.ReachFell != "" && shell.ReachAnswers {
		remoteControls = append(remoteControls, kit.PrimaryBtn("server-reconnect-btn", "Reconnect", style.Primary, func() {
			cli := p.Runtime.Client()
			if cli == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
				defer cancel()
				if err := cli.Move(bg, nil); err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
			}()
		}))
	}
	hostRow := component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexWrap: style.On}, remoteControls...)

	shareBtn := kit.SecondaryBtn("server-share-btn", "Share link", style.ToneAuto, func() {
		if svcs == nil || svcs.Server == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			res, err := svcs.Server.Link(bg, &serverv1.LinkRequest{})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if res.GetProblem() != "" {
				if p.OnNotice != nil {
					p.OnNotice(res.GetProblem())
				}
				return
			}
			link := res.GetUrl()
			if link == "" {
				link = res.GetAddress()
			}
			if link != "" {
				updateData(func(d *settingsData) { d.ShareLink = link })
			}
		}()
	})

	var shareRow element.Node = kit.SettingRow(
		t,
		"Share link",
		"",
		"Generate a connection link so another client can connect to this server.",
		shareBtn,
		false,
	)
	if data.ShareLink != "" {
		shareRow = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			shareRow,
			kit.TintBar(t, style.Primary, 2,
				component.Text("Invite link: "+data.ShareLink, style.Style{FG: t.Primary, TextWrap: style.WrapWord}),
				kit.PlainBtn("share-dismiss", "Dismiss", t.FGSecondary, false, func() {
					updateData(func(d *settingsData) { d.ShareLink = "" })
				}),
			),
		)
	}

	pauseDesc := "Temporarily pause all background server jobs and agent turns."
	if shell.Paused {
		pauseDesc = "All background server activity is paused."
	}
	pauseRow := kit.SettingRow(
		t,
		"Pause activity",
		"",
		pauseDesc,
		kit.SecondaryBtn("server-pause-btn", pauseLabel, pauseTone, func() {
			if svcs == nil || svcs.Pause == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
				defer cancel()
				var err error
				if shell.Paused {
					_, err = svcs.Pause.Unpause(bg, &pausev1.UnpauseRequest{Everything: true})
				} else {
					_, err = svcs.Pause.Pause(bg, &pausev1.PauseRequest{Everything: true})
				}
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					if shell.Paused {
						p.OnNotice("Resumed server activity")
					} else {
						p.OnNotice("Paused all server activity")
					}
				}
			}()
		}),
		false,
	)

	devRow := kit.SettingRow(
		t,
		"Device bridge",
		"",
		"Local device policy — remote servers cannot widen grants on this computer.",
		kit.SegmentedBar("device-mode", devOpts, devMode, func(next string) {
			if err := p.Runtime.SetDeviceMode(next); err != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			} else if p.OnNotice != nil && len(next) > 0 {
				p.OnNotice("Device bridge mode: " + strings.ToUpper(next[:1]) + next[1:])
			}
		}),
		false,
	)

	srvSub := mode
	if statusTxt != "" {
		srvSub += " · " + statusTxt
	}
	return []element.Node{
		kit.SectionHead(t, "Server", srvSub),
		kit.GroupCard(t, "Connection", "", nil, hostRow, devRow),
		kit.GroupCard(t, "Server controls", "", nil, shareRow, pauseRow),
	}
}

func renderProfilesSection(
	t style.Theme,
	p SettingsViewProps,
	data settingsData,
	newProfName string,
	setNewProfName func(string),
	updateData func(func(*settingsData)),
	loadAll func(),
) []element.Node {
	svcs := p.Runtime.Services()
	nodes := []element.Node{
		kit.SectionHead(t, "Profiles", "Isolated configurations and sessions",
			kit.SecondaryBtn("prof-import-btn", "Import archive", style.ToneAuto, func() {
				updateData(func(d *settingsData) { d.ArchiveAct = ArchiveImportProfile; d.ArchiveTgt = "" })
			}),
		),
	}

	var rows []element.Node
	if data.Profiles != nil {
		for _, pr := range data.Profiles.GetProfiles() {
			prof := pr
			isActive := prof.GetName() == data.Profiles.GetActive()
			meta := prof.GetModel()
			if isActive {
				if meta != "" {
					meta = "Active · " + meta
				} else {
					meta = "Active"
				}
			}
			var acts []element.Node
			if !isActive {
				acts = append(acts, kit.PrimaryBtn("prof-use-"+prof.GetName(), "Switch", style.Primary, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						if err := p.Runtime.SwitchProfile(bg, prof.GetName()); err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
							return
						}
						loadAll()
					}()
				}))
			}
			acts = append(acts, kit.SecondaryBtn("prof-exp-"+prof.GetName(), "Export", style.ToneAuto, func() {
				updateData(func(d *settingsData) { d.ArchiveAct = ArchiveExportProfile; d.ArchiveTgt = prof.GetName() })
			}))
			rows = append(rows, kit.ListRow(t, prof.GetName(), meta, "", acts...))
		}
	}

	createRow := component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "prof-new-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					Value: state.Bind(newProfName, setNewProfName),
				},
				Placeholder: "New profile name...",
			},
		}),
		kit.PrimaryBtn("prof-create-btn", "Create", style.Primary, func() {
			name := strings.TrimSpace(newProfName)
			if name == "" || svcs == nil || svcs.Profiles == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Profiles.Create(bg, &profilev1.CreateRequest{Name: name})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
					return
				}
				setNewProfName("")
				loadAll()
			}()
		}),
	)
	rows = append(rows, createRow)

	if card := kit.GroupCard(t, "", "", nil, rows...); card != nil {
		nodes = append(nodes, card)
	}
	return nodes
}

func renderBackupsSection(
	t style.Theme,
	p SettingsViewProps,
	data settingsData,
	updateData func(func(*settingsData)),
	loadAll func(),
) []element.Node {
	svcs := p.Runtime.Services()
	nodes := []element.Node{
		kit.SectionHead(t, "Backups", "Encrypted snapshots and portable archives",
			kit.PrimaryBtn("backup-create", "Create backup", style.Primary, func() {
				if svcs == nil || svcs.Backup == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					_, err := svcs.Backup.Create(bg, &backupv1.CreateRequest{})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Backup archive created")
					}
					loadAll()
				}()
			}),
			kit.SecondaryBtn("backup-upload", "Upload backup", style.ToneAuto, func() {
				updateData(func(d *settingsData) { d.ArchiveAct = ArchiveUploadBackup; d.ArchiveTgt = "" })
			}),
		),
	}

	if data.Backups == nil || len(data.Backups.GetArchives()) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "No backup archives yet", "Create a backup or upload an existing archive.", nil))
		return nodes
	}

	var rows []element.Node
	for _, a := range data.Backups.GetArchives() {
		arch := a
		rows = append(rows, kit.ListRow(t, arch.GetName(), fmt.Sprintf("%d KB", arch.GetSize()/1024), "",
			kit.SecondaryBtn("backup-dl-"+arch.GetName(), "Download", style.ToneAuto, func() {
				updateData(func(d *settingsData) { d.ArchiveAct = ArchiveSaveBackup; d.ArchiveTgt = arch.GetName() })
			}),
		))
	}
	if card := kit.GroupCard(t, "Archives", "", nil, rows...); card != nil {
		nodes = append(nodes, card)
	}
	return nodes
}

func renderDoctorSection(
	t style.Theme,
	data settingsData,
	runDoctor func(repair bool, findingRef string),
	dismissFinding func(ref string, restore bool),
	doctorFilter string,
	setDoctorFilter func(string),
	doctorShowAll bool,
	setDoctorShowAll func(bool),
) []element.Node {
	var headActs []element.Node
	headActs = append(headActs, kit.PrimaryBtn("doctor-run", "Run doctor", style.Primary, func() { runDoctor(false, "") }))
	if data.DoctorSum != nil && data.DoctorSum.GetRepairable() > 0 && !data.DoctorBusy {
		headActs = append(headActs, kit.SecondaryBtn("doctor-repair", fmt.Sprintf("Repair all (%d)", data.DoctorSum.GetRepairable()), style.Warning, func() { runDoctor(true, "") }))
	}
	nodes := []element.Node{
		kit.SectionHead(t, "Doctor", "Merged server and local client diagnostics", headActs...),
	}

	if data.DoctorBusy {
		lbl := "Running diagnostics..."
		if data.DoctorTotal > 0 {
			lbl = fmt.Sprintf("Running diagnostics (%d / %d)...", data.DoctorDone, data.DoctorTotal)
		} else if data.DoctorDone > 0 {
			lbl = fmt.Sprintf("Running diagnostics (%d completed)...", data.DoctorDone)
		}
		nodes = append(nodes, kit.LoadingRow(t, lbl))
	}
	if data.Err != "" {
		nodes = append(nodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if !data.DoctorBusy && data.DoctorSum == nil && len(data.DoctorRows) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "Ready to run diagnostics", "Inspect server health, credentials, dependencies, and local client configuration.",
			kit.PrimaryBtn("doctor-run-empty", "Run doctor", style.Primary, func() { runDoctor(false, "") }),
		))
		return nodes
	}

	if data.DoctorSum != nil {
		s := data.DoctorSum
		spans := []text.Span{
			{Text: fmt.Sprintf("%d checks", s.GetChecks()), Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}},
			{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
			{Text: fmt.Sprintf("%d good", s.GetGood()), Ink: style.Ink{FG: t.Success, Attrs: style.Bold}},
			{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
			{Text: fmt.Sprintf("%d warnings", s.GetWarnings()), Ink: style.Ink{FG: t.Warning, Attrs: style.Bold}},
			{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
			{Text: fmt.Sprintf("%d failures", s.GetFailures()), Ink: style.Ink{FG: t.Danger, Attrs: style.Bold}},
		}
		if s.GetRepaired() > 0 {
			spans = append(spans,
				text.Span{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: fmt.Sprintf("%d repaired", s.GetRepaired()), Ink: style.Ink{FG: t.Primary, Attrs: style.Bold}},
			)
		}
		if s.GetDismissed() > 0 {
			spans = append(spans,
				text.Span{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: fmt.Sprintf("%d dismissed", s.GetDismissed()), Ink: style.Ink{FG: t.FGSecondary}},
			)
		}
		nodes = append(nodes, kit.GroupCard(t, "", "", nil,
			component.RichText(component.Props{TextWrap: style.WrapWord}, spans...),
		))
	}

	nodes = append(nodes, kit.SegmentedBar("doctor-filter", []kit.SegmentOption{
		{ID: "doc-flt-all", Label: "All", Value: "all"},
		{ID: "doc-flt-fail", Label: "Failures", Value: "fail"},
		{ID: "doc-flt-warn", Label: "Warnings", Value: "warn"},
		{ID: "doc-flt-good", Label: "Good", Value: "good"},
	}, doctorFilter, func(next string) {
		setDoctorFilter(next)
		setDoctorShowAll(false)
	}))

	type scoredRow struct {
		res  *doctorv1.Result
		rank int
	}
	var populated []scoredRow
	for _, r := range data.DoctorRows {
		if len(r.GetFindings()) == 0 && len(r.GetRepairs()) == 0 {
			continue
		}
		rank := 3
		hasFail, hasWarn, hasGood := false, false, false
		for _, f := range r.GetFindings() {
			switch f.GetStatus() {
			case doctorv1.Status_STATUS_FAIL:
				rank = 0
				hasFail = true
			case doctorv1.Status_STATUS_WARN:
				if rank > 1 {
					rank = 1
				}
				hasWarn = true
			case doctorv1.Status_STATUS_NOTE:
				if rank > 2 {
					rank = 2
				}
			default:
				hasGood = true
			}
		}
		switch doctorFilter {
		case "fail":
			if !hasFail {
				continue
			}
		case "warn":
			if !hasWarn {
				continue
			}
		case "good":
			if hasFail || hasWarn || !hasGood {
				continue
			}
		}
		populated = append(populated, scoredRow{res: r, rank: rank})
	}
	sort.SliceStable(populated, func(i, j int) bool { return populated[i].rank < populated[j].rank })

	if len(populated) == 0 && !data.DoctorBusy {
		nodes = append(nodes, kit.EmptyState(t, "No findings match this filter", "Switch to All to see every diagnostic check.", nil))
		return nodes
	}

	shown := populated
	truncatedCount := 0
	if !doctorShowAll && len(shown) > 30 {
		truncatedCount = len(shown) - 30
		shown = shown[:30]
	}

	var findingRows []element.Node
	for _, sr := range shown {
		r := sr.res
		var fNodes []element.Node
		for _, rep := range r.GetRepairs() {
			if rep == nil {
				continue
			}
			if rep.GetError() != "" {
				fNodes = append(fNodes, kit.StatusRow(t.Danger, t.Danger, "Repair failed: "+rep.GetError()))
			} else if rep.GetSaid() != "" {
				fNodes = append(fNodes, kit.StatusRow(t.Primary, t.Primary, "Repaired: "+rep.GetSaid()))
			}
		}
		for _, f := range r.GetFindings() {
			dot := t.Success
			switch f.GetStatus() {
			case doctorv1.Status_STATUS_WARN:
				dot = t.Warning
			case doctorv1.Status_STATUS_FAIL:
				dot = t.Danger
			case doctorv1.Status_STATUS_NOTE:
				dot = t.Primary
			}
			line := f.GetText()
			if f.GetDetail() != "" {
				line += " — " + f.GetDetail()
			}
			if f.GetDismissed() {
				line += " (dismissed)"
			}
			var fActs []element.Node
			ref := f.GetRef()
			if f.GetRepairable() && ref != "" && !data.DoctorBusy {
				rref := ref
				fActs = append(fActs, kit.SecondaryBtn("doc-rep-"+rref, "Repair", style.Primary, func() { runDoctor(true, rref) }))
			}
			if ref != "" && (f.GetStatus() == doctorv1.Status_STATUS_WARN || f.GetStatus() == doctorv1.Status_STATUS_FAIL || f.GetDismissed()) {
				rref := ref
				isDis := f.GetDismissed()
				lbl := "Dismiss"
				if isDis {
					lbl = "Restore"
				}
				fActs = append(fActs, kit.PlainBtn("doc-dis-"+rref, lbl, t.FGSecondary, true, func() { dismissFinding(rref, isDis) }))
			}

			var oneFinding []element.Node
			if len(fActs) > 0 {
				oneFinding = append(oneFinding, component.Row(component.Props{
					Width:          style.Full,
					JustifyContent: style.SpaceBetween,
					AlignItems:     style.Center,
					Gap:            2,
				},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, kit.StatusRow(dot, t.FG, line)),
					component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, fActs...),
				))
			} else {
				oneFinding = append(oneFinding, kit.StatusRow(dot, t.FG, line))
			}
			if f.GetFix() != "" {
				oneFinding = append(oneFinding, component.Row(component.Props{
					Width:      style.Full,
					AlignItems: style.Start,
					Padding:    style.Edges{Left: 2},
					FlexShrink: style.Off,
				},
					component.Text("Fix: ", style.Style{FG: t.FGSecondary, Width: style.Cells(5), TextWrap: style.WrapNone, FlexShrink: style.Off}),
					component.Text(f.GetFix(), style.Style{FG: t.FGSecondary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				))
			}
			fNodes = append(fNodes, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, oneFinding...))
		}
		title := "Check"
		if chk := r.GetCheck(); chk != nil {
			title = chk.GetTitle()
			if title == "" {
				title = chk.GetName()
			}
		}
		findingRows = append(findingRows, component.Col(component.Props{Width: style.Full, Gap: 1},
			append([]element.Node{component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold})}, fNodes...)...,
		))
	}
	if card := kit.GroupCard(t, "Findings", fmt.Sprintf("%d shown", len(shown)), nil, findingRows...); card != nil {
		nodes = append(nodes, card)
	}
	if truncatedCount > 0 {
		nodes = append(nodes, kit.SecondaryBtn("doctor-show-all", fmt.Sprintf("Show all %d checks", len(populated)), style.ToneAuto, func() {
			setDoctorShowAll(true)
		}))
	}
	return nodes
}

func renderProgramsSection(t style.Theme, p SettingsViewProps, data settingsData, loadAll func()) []element.Node {
	svcs := p.Runtime.Services()
	nodes := []element.Node{
		kit.SectionHead(t, "Programs", "Server-managed helper runtimes and CLI binaries"),
	}
	if len(data.Programs) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "No managed programs reported", "", nil))
		return nodes
	}

	var rows []element.Node
	for _, pr := range data.Programs {
		prog := pr
		ver := prog.GetVersion()
		if ver == "" {
			ver = "not installed"
		}
		if prog.GetPinned() != "" && prog.GetPinned() != prog.GetVersion() {
			ver += " → " + prog.GetPinned()
		}
		var act element.Node
		switch prog.GetState() {
		case packagesv1.State_STATE_ABSENT, packagesv1.State_STATE_OUTDATED, packagesv1.State_STATE_BROKEN:
			btnLabel := "Install"
			if prog.GetState() == packagesv1.State_STATE_OUTDATED {
				btnLabel = "Update"
			} else if prog.GetState() == packagesv1.State_STATE_BROKEN {
				btnLabel = "Repair"
			}
			act = kit.SecondaryBtn("prog-inst-"+prog.GetName(), btnLabel, style.Primary, func() {
				if svcs == nil || svcs.Packages == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
					defer cancel()
					stream, err := svcs.Packages.Install(bg, &packagesv1.InstallRequest{Names: []string{prog.GetName()}})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					defer stream.Close()
					var streamErr error
					for {
						if _, rerr := stream.Receive(); rerr != nil {
							if !errors.Is(rerr, io.EOF) {
								streamErr = rerr
							}
							break
						}
					}
					if streamErr != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(streamErr).Message)
						}
					} else if p.OnNotice != nil {
						p.OnNotice("Installed " + prog.GetName())
					}
					loadAll()
				}()
			})
		case packagesv1.State_STATE_UNSUPPORTED:
			rows = append(rows, kit.DotListRow(t, t.Warning, prog.GetTitle(), strings.TrimSpace(ver+" unsupported"), prog.GetAbout()))
			continue
		default:
			rows = append(rows, kit.DotListRow(t, t.Success, prog.GetTitle(), ver, prog.GetAbout()))
			continue
		}
		rows = append(rows, kit.DotListRow(t, t.FGDisabled, prog.GetTitle(), ver, prog.GetAbout(), act))
	}
	if card := kit.GroupCard(t, "", "", nil, rows...); card != nil {
		nodes = append(nodes, card)
	}
	return nodes
}

func renderUpdatesSection(t style.Theme, p SettingsViewProps, data settingsData, loadAll func()) []element.Node {
	svcs := p.Runtime.Services()
	nodes := []element.Node{
		kit.SectionHead(t, "Updates", "Server releases and binary upgrades",
			kit.SecondaryBtn("upd-check", "Check now", style.ToneAuto, loadAll),
		),
	}
	if data.UpdateOffer == nil || data.UpdateOffer.GetVersion() == "" {
		nodes = append(nodes, kit.GroupCard(t, "", "", nil,
			kit.StatusRow(t.Success, t.FG, "icebath-server is up to date."),
		))
		return nodes
	}
	off := data.UpdateOffer
	nodes = append(nodes, kit.GroupCard(t, "", "", nil,
		kit.ListRow(t, "Update available: "+off.GetVersion(), off.GetTag(), off.GetSaid(),
			kit.PrimaryBtn("upd-apply", "Install update", style.Primary, func() {
				if svcs == nil || svcs.Update == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 3*time.Minute)
					defer cancel()
					stream, err := svcs.Update.Apply(bg, &updatev1.ApplyRequest{})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					defer stream.Close()
					var streamErr error
					for {
						if _, rerr := stream.Receive(); rerr != nil {
							if !errors.Is(rerr, io.EOF) {
								streamErr = rerr
							}
							break
						}
					}
					if streamErr != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(streamErr).Message)
						}
					} else if p.OnNotice != nil {
						p.OnNotice("Update applied")
					}
					loadAll()
				}()
			}),
		),
	))
	return nodes
}

func renderMigrateSection(t style.Theme, p SettingsViewProps, data settingsData, loadAll func()) []element.Node {
	svcs := p.Runtime.Services()
	nodes := []element.Node{
		kit.SectionHead(t, "Other agents", "Import credentials, sessions, and settings from compatible agents"),
	}
	if len(data.Sources) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "No external agent profiles detected", "Compatible installations appear here automatically.", nil))
		return nodes
	}
	var rows []element.Node
	for _, s := range data.Sources {
		src := s
		rows = append(rows, kit.ListRow(t, src.GetTitle(), src.GetName(), src.GetAbout(),
			kit.PrimaryBtn("mig-"+src.GetName(), "Import", style.Primary, func() {
				if svcs == nil || svcs.Migrate == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
					defer cancel()
					stream, err := svcs.Migrate.Apply(bg, &migratev1.ApplyRequest{Ask: &migratev1.Ask{Source: src.GetName()}})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					defer stream.Close()
					var streamErr error
					for {
						if _, rerr := stream.Receive(); rerr != nil {
							if !errors.Is(rerr, io.EOF) {
								streamErr = rerr
							}
							break
						}
					}
					if streamErr != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(streamErr).Message)
						}
					} else if p.OnNotice != nil {
						p.OnNotice("Imported from " + src.GetTitle())
					}
					loadAll()
				}()
			}),
		))
	}
	if card := kit.GroupCard(t, "", "", nil, rows...); card != nil {
		nodes = append(nodes, card)
	}
	return nodes
}

func renderVoiceHardwareSection(t style.Theme, p SettingsViewProps, data settingsData, voiceSnap rt.VoiceSnapshot) []element.Node {
	var act element.Node
	if voiceSnap.Active {
		act = kit.SecondaryBtn("voice-stop-settings", "Stop voice", style.Danger, func() {
			_ = p.Runtime.Voice.Toggle(p.Runtime.Ctx(), p.Runtime.Client(), "", "")
		})
	} else {
		act = kit.PrimaryBtn("voice-start-settings", "Start hands-free voice", style.Primary, func() {
			if err := p.Runtime.Voice.Toggle(p.Runtime.Ctx(), p.Runtime.Client(), "", ""); err != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			}
		})
	}
	statusHint := "Use Ctrl+V or the header microphone to toggle hands-free voice."
	if voiceSnap.WakeArmed {
		if voiceSnap.WakePhrase != "" {
			statusHint = fmt.Sprintf("Auto-detect armed for %q — or click the header microphone to talk.", voiceSnap.WakePhrase)
		} else {
			statusHint = "Wake-word auto-detect armed — or click the header microphone to talk."
		}
	} else if voiceSnap.HereRunning {
		statusHint = "Voice mode is active on this computer's audio devices."
	}
	return []element.Node{
		kit.SectionHead(t, "Voice", "Hands-free duplex audio, speech-to-text, text-to-speech, and wake word", act),
		kit.GroupCard(t, "Local audio hardware", "", nil,
			kit.ListRow(t, "Audio devices", fmt.Sprintf("%d microphones · %d speakers", data.MicCount, data.SpkCount), statusHint, nil),
		),
	}
}
