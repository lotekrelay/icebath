package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"maps"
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
	DoctorRows          []*doctorv1.Result
	DoctorSum           *doctorv1.Summary
	DoctorBusy          bool
	DoctorTotal         int
	DoctorDone          int
	DoctorLastRepairs   []*doctorv1.Repair
	DoctorRepairConfirm string // "" = none, "__all__" = repair all, else finding ref
	UpdateOffer         *updatev1.Offer
	Sources             []*migratev1.Source
	Languages           *languagesv1.ListResponse
	ShareLink           string
	ShareAddr           string
	SharePass           string
	ShareReveal         bool
	PauseConfirm        bool
	RawFileName         string
	RawFilePath         string
	RawFileKind         string
	RawExists           bool
	SeedConfirm         bool
	RawErr              string
	RawOpen             bool
	PickerKey           string
	PickerTitle         string
	PickerSearch        bool
	PickerCustom        bool
	PickerOpts          *configv1.OptionsResponse
	PickerSelected      []string
	PickerOrdered       bool
	PickerEmpty         bool
	PickerZero          string
	PickerBeside        []string
	ConsentKey          string
	ConsentVal          any
	ConsentPut          bool
	ConsentPutVal       string
	ConsentPutTag       string
	ConsentBeside       map[string]string
	ConsentWhy          string
	ResetConfirmKey     string
	ResetConfirmTitle   string
	ResetConfirmBeside  map[string]string
	ArchiveAct          ArchiveAction
	ArchiveTgt          string
	MicCount            int
	SpkCount            int
	Err                 string

	ConsentDo  func()
	Problems   map[string]string // setting key -> why the typed value is invalid
	RawNotes   []string
	RawSeq     uint64
	TableKey   string
	TableTitle string
	LangOpen   bool
}

// SettingsViewProps configures the unified Settings + Server/Device/Doctor/Programs/Profiles workbench.
type SettingsViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	FocusKey   string
	Argument   string
	NavSeq     uint64
	Embedded   bool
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
	curApp := state.Use(c, app.Current)
	seedBind := state.Use(c, app.ThemeSeed)
	themeCtrl := state.Use(c, theme.Control)
	shell := state.Use(c, p.Runtime.ShellStore)
	sessSnap := state.Use(c, p.Runtime.SessionStore)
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
	if p.InitialSec == "config" && p.FocusKey != "" && p.FocusKey != "settings" && p.FocusKey != "config" {
		initQuery = p.FocusKey
	}
	searchQuery, setSearchQuery := state.UseState(c, initQuery)
	debouncedQuery := state.UseDebounce(c, strings.TrimSpace(searchQuery), 160*time.Millisecond)

	remoteAddr, setRemoteAddr := state.UseState(c, shell.SavedServer)
	remotePass, setRemotePass := state.UseState(c, "")
	remotePassReveal, setRemotePassReveal := state.UseState(c, false)
	newProfName, setNewProfName := state.UseState(c, "")
	rawEditor, setRawEditor := state.UseState(c, "")
	rawEditorRef := state.UseRef(c, component.TextHandle{})
	pickerFilter, setPickerFilter := state.UseState(c, "")
	pickerCustomVal, setPickerCustomVal := state.UseState(c, "")
	doctorFilter, setDoctorFilter := state.UseState(c, "all")
	doctorShowAll, setDoctorShowAll := state.UseState(c, false)
	doctorLive, setDoctorLive := state.UseState(c, false)
	doctorOffline, setDoctorOffline := state.UseState(c, false)
	doctorCancelRef := state.UseRef[context.CancelFunc](c, nil)
	pendingScrollLeaf, setPendingScrollLeaf := state.UseState(c, "")

	// Mutex-protected edit buffers so async loadAll never races with render reads/writes.
	editMuRef := state.UseRef(c, &sync.Mutex{})
	editBufsRef := state.UseRef(c, map[string]string{})
	dirtyBufsRef := state.UseRef(c, map[string]bool{})
	editTick, setEditTick := state.UseState(c, 0)
	settledTick := state.UseDebounce(c, editTick, 350*time.Millisecond)
	lastEditRef := state.UseRef(c, "")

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
		lastEditRef.Current = key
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

	// Reload only the settings (used when another client or a file edit changes one).
	reloadConfig := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Config.List(bg, &configv1.ListRequest{})
			if err != nil {
				return
			}
			editMuRef.Current.Lock()
			for _, st := range resp.GetSettings() {
				if k := st.GetKey(); !dirtyBufsRef.Current[k] {
					editBufsRef.Current[k] = rawEditableValue(st)
				}
			}
			editMuRef.Current.Unlock()
			updateData(func(d *settingsData) {
				d.Sections = resp.GetSections()
				d.Settings = resp.GetSettings()
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		editMuRef.Current.Lock()
		clear(editBufsRef.Current)
		clear(dirtyBufsRef.Current)
		lastEditRef.Current = ""
		editMuRef.Current.Unlock()
		updateData(func(d *settingsData) {
			d.Problems = nil
			d.ShareLink, d.ShareAddr, d.SharePass, d.ShareReveal = "", "", "", false
		})
		loadAll()
		return nil
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress))

	// Check typed values against the setting's rules once typing settles.
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		editMuRef.Current.Lock()
		key := lastEditRef.Current
		val, dirty := editBufsRef.Current[key], dirtyBufsRef.Current[key]
		editMuRef.Current.Unlock()
		if !dirty || svcs == nil || svcs.Config == nil {
			return nil
		}
		tag := ""
		for _, st := range data.Settings {
			if st.GetKey() == key {
				tag = st.GetInputTag()
				break
			}
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Config.Validate(bg, &configv1.ValidateRequest{
				Key:       key,
				Input:     &configv1.ValidateRequest_Text{Text: val},
				Tag:       tag,
				Consented: true, // consent is asked for on save
			})
			if err != nil || getEditBuf(key, "") != val {
				return
			}
			updateData(func(d *settingsData) {
				next := maps.Clone(d.Problems)
				if next == nil {
					next = map[string]string{}
				}
				next[key] = resp.GetProblem()
				d.Problems = next
			})
		}()
		return nil
	}, state.On(settledTick))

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

	// Shared target resolution for both NavSeq navigation and post-hydration sync.
	// Preserves sub-sections (ParentLeafOf), honors Voice Argument routing, and jumps directly to FocusKey when known.
	applyTarget := func(target, focusKey, arg string) {
		if len(data.Sections) == 0 {
			if target != "" {
				setActivePage(target)
				setActiveSub("")
			}
		} else {
			sub := ""
			resolved := ""
			if strings.HasPrefix(target, "cfg:") {
				bare := strings.TrimPrefix(target, "cfg:")
				if parentLeaf, ok := treeModel.ParentLeafOf[bare]; ok && parentLeaf != "" {
					resolved = parentLeaf
					sub = bare
				}
			}
			if resolved == "" {
				resolved = resolveLeafKey(treeModel, target)
			}
			// Honor Argument for Voice sub-section routing (e.g. /voice tts, stt, live, wake).
			if (resolved == "cfg:voice" || resolved == "sys:voice") && strings.TrimSpace(arg) != "" {
				if vsub := setVoiceSubForArgument(arg, treeModel.SubSections["voice"]); vsub != "" {
					sub = vsub
				}
			}
			if resolved != "" {
				setActivePage(resolved)
				setActiveSub(sub)
				ensureAncestorsExpanded(resolved)
				setPendingScrollLeaf(resolved)
			}
		}

		if p.InitialSec == "config" && focusKey != "" && focusKey != "settings" {
			// If we already have settings hydrated and focusKey names an exact setting, jump directly to its page + highlight.
			if len(data.Sections) > 0 {
				for _, st := range data.Settings {
					if st.GetKey() == focusKey {
						secKey := cmp.Or(st.GetPlace(), st.GetSection())
						for range 4 {
							into, ok := treeModel.IntoOf[secKey]
							if !ok || into == "" || into == secKey {
								break
							}
							secKey = into
						}
						if parentLeaf, ok := treeModel.ParentLeafOf[secKey]; ok && parentLeaf != "" {
							setActivePage(parentLeaf)
							setActiveSub(secKey)
							ensureAncestorsExpanded(parentLeaf)
							setPendingScrollLeaf(parentLeaf)
						} else if lf := resolveLeafKey(treeModel, "cfg:"+secKey); lf != "" {
							setActivePage(lf)
							setActiveSub("")
							ensureAncestorsExpanded(lf)
							setPendingScrollLeaf(lf)
						}
						setSearchQuery("")
						setHighlightKey(focusKey)
						return
					}
				}
			}
			setSearchQuery(focusKey)
			setHighlightKey("")
		} else if strings.EqualFold(strings.TrimSpace(p.InitialSec), "language") {
			setSearchQuery("")
			setHighlightKey("language.use")
			updateData(func(d *settingsData) { d.LangOpen = true })
		} else {
			setSearchQuery("")
			if focusKey != "" && focusKey != p.InitialSec && focusKey != "settings" {
				setHighlightKey(focusKey)
			} else {
				setHighlightKey("")
			}
		}
	}

	// Open raw config.yaml / .env scrolled to line 1 instead of EOF.
	state.UseLayoutEffect(c, func() state.Cleanup {
		if data.RawOpen {
			rawEditorRef.Current.Select(0, 0)
		}
		return nil
	}, state.On(data.RawOpen, data.RawSeq))

	// Sync external navigation into Settings (including NavSeq so re-clicking local/@default always navigates!).
	// If data.Sections has not loaded yet, keep the raw target ("cfg:widgets", "cfg:browser", etc.) intact so the
	// post-hydration effect resolves it to the real leaf once ConfigService.List returns!
	state.UseEffect(c, func() state.Cleanup {
		target := resolveSettingsInitTarget(p.InitialSec)
		applyTarget(target, p.FocusKey, p.Argument)
		return nil
	}, state.On(p.InitialSec, p.FocusKey, p.Argument, p.NavSeq))

	// Once ConfigService.List hydrates sections, resolve the intended target leaf and expand its ancestor folder.
	state.UseEffect(c, func() state.Cleanup {
		if len(data.Sections) == 0 {
			return nil
		}
		if p.InitialSec == "config" && p.FocusKey != "" && p.FocusKey != "settings" && p.FocusKey != "config" {
			applyTarget(resolveSettingsInitTarget(p.InitialSec), p.FocusKey, p.Argument)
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
		if (resolved == "cfg:voice" || resolved == "sys:voice") && strings.TrimSpace(p.Argument) != "" && activeSub == "" {
			if vsub := setVoiceSubForArgument(p.Argument, treeModel.SubSections["voice"]); vsub != "" {
				setActiveSub(vsub)
			}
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
				if bk == key {
					continue
				}
				if bv == "" || bv == icebath.ResetValue {
					vals = append(vals, icebath.SettingValue{Key: bk, Value: nil})
				} else {
					vals = append(vals, icebath.SettingValue{Key: bk, Value: icebath.Encoded(bv)})
				}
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
			updateData(func(d *settingsData) {
				if d.Problems != nil {
					next := maps.Clone(d.Problems)
					delete(next, key)
					for bk := range beside {
						delete(next, bk)
					}
					d.Problems = next
				}
			})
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
				updateData(func(d *settingsData) {
					next := maps.Clone(d.Problems)
					if next == nil {
						next = map[string]string{}
					}
					next[key] = desc.Message
					d.Problems = next
				})
				if p.OnNotice != nil {
					p.OnNotice(desc.Message)
				}
				return
			}
			clearDirtyBuf(key)
			updateData(func(d *settingsData) {
				if d.Problems != nil {
					next := maps.Clone(d.Problems)
					delete(next, key)
					d.Problems = next
				}
			})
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

	cancelDoctor := func() {
		if fn := doctorCancelRef.Current; fn != nil {
			doctorCancelRef.Current = nil
			fn()
		}
		updateData(func(d *settingsData) { d.DoctorBusy = false })
	}

	runDoctor := func(repair bool, findingRef string, only []string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Doctor == nil {
			return
		}
		if fn := doctorCancelRef.Current; fn != nil {
			fn()
			doctorCancelRef.Current = nil
		}
		liveOpt := doctorLive
		offlineOpt := doctorOffline
		partial := findingRef != "" || len(only) > 0
		updateData(func(d *settingsData) {
			d.DoctorBusy = true
			d.Err = ""
			d.DoctorLastRepairs = nil
			if !partial {
				d.DoctorRows = nil
				d.DoctorSum = nil
				d.DoctorTotal = 0
				d.DoctorDone = 0
			}
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
			doctorCancelRef.Current = cancel
			defer func() {
				cancel()
				if doctorCancelRef.Current != nil {
					doctorCancelRef.Current = nil
				}
			}()
			stream, err := svcs.Doctor.Run(bg, &doctorv1.RunRequest{
				Only:    only,
				Live:    liveOpt,
				Offline: offlineOpt,
				Repair:  repair,
				Finding: findingRef,
			})
			if err != nil {
				updateData(func(d *settingsData) {
					d.DoctorBusy = false
					if bg.Err() == nil {
						d.Err = rt.DescribeError(err).Message
					}
				})
				return
			}
			defer stream.Close()
			var rows []*doctorv1.Result
			var sum *doctorv1.Summary
			var repairs []*doctorv1.Repair
			totalChecks := 0
			for {
				ev, rerr := stream.Receive()
				if rerr != nil {
					if !errors.Is(rerr, io.EOF) && bg.Err() == nil {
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
					repairs = append(repairs, res.GetRepairs()...)
					snapRows := append([]*doctorv1.Result(nil), rows...)
					doneN := len(rows)
					updateData(func(d *settingsData) {
						if !partial {
							d.DoctorRows = snapRows
						}
						d.DoctorDone = doneN
					})
				}
				if s := ev.GetSummary(); s != nil {
					sum = s
				}
			}
			if partial {
				updateData(func(d *settingsData) {
					d.DoctorBusy = false
					d.DoctorLastRepairs = repairs
					if len(d.DoctorRows) == 0 {
						d.DoctorRows = rows
						d.DoctorSum = sum
					} else {
						byName := make(map[string]*doctorv1.Result, len(rows))
						for _, r := range rows {
							if n := r.GetCheck().GetName(); n != "" {
								byName[n] = r
							}
						}
						merged := make([]*doctorv1.Result, 0, len(d.DoctorRows)+len(rows))
						seen := make(map[string]bool, len(rows))
						for _, existing := range d.DoctorRows {
							n := existing.GetCheck().GetName()
							if updated, ok := byName[n]; ok {
								merged = append(merged, updated)
								seen[n] = true
							} else {
								merged = append(merged, existing)
							}
						}
						for _, r := range rows {
							if n := r.GetCheck().GetName(); !seen[n] {
								merged = append(merged, r)
							}
						}
						d.DoctorRows = merged
						d.DoctorDone = len(merged)
					}
				})
				if p.OnNotice != nil {
					if findingRef != "" {
						var msgs []string
						for _, rep := range repairs {
							if rep.GetError() != "" {
								msgs = append(msgs, "Repair failed: "+rep.GetError())
							} else if rep.GetSaid() != "" {
								msgs = append(msgs, rep.GetSaid())
							}
						}
						if len(msgs) > 0 {
							p.OnNotice(strings.Join(msgs, " · "))
						} else {
							p.OnNotice("Repair completed")
						}
					} else if len(only) > 0 {
						p.OnNotice("Finished check " + strings.Join(only, ", "))
					}
				}
				return
			}
			updateData(func(d *settingsData) {
				d.DoctorBusy = false
				d.DoctorRows = rows
				d.DoctorSum = sum
				d.DoctorDone = len(rows)
				d.DoctorLastRepairs = repairs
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
			if _, err := svcs.Doctor.Dismiss(bg, &doctorv1.DismissRequest{Ref: ref, Restore: restore, RequestId: rand.Text()}); err != nil {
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
			runDoctor(false, "", nil)
		}()
	}

	// Resolve current active leaf page (strictly NEVER a folder!).
	curPage := resolveLeafKey(treeModel, activePage)
	if curPage == "" {
		curPage = treeModel.DefaultLeaf
	}

	// Keep the open page current when another client or a file edit changes one of its settings.
	watchSec := cmp.Or(activeSub, strings.TrimPrefix(curPage, "cfg:"))
	var watchKeys []string
	for _, st := range data.Settings {
		if cmp.Or(st.GetPlace(), st.GetSection()) == watchSec && !st.GetInternal() && !st.GetSecret() {
			watchKeys = append(watchKeys, st.GetKey())
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil || len(watchKeys) == 0 {
			return nil
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		first := true
		go func() {
			_ = cli.FollowSettings(ctx, "", watchKeys, func(changes []icebath.Change) {
				if first {
					first = false
					return
				}
				if slices.ContainsFunc(changes, func(ch icebath.Change) bool { return ch.Key == "language.use" }) {
					bg, stop := context.WithTimeout(ctx, 8*time.Second)
					_, _ = cli.PickLanguage(bg, "")
					stop()
					loadAll()
					return
				}
				reloadConfig()
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress, strings.Join(watchKeys, "\n")))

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

	// Open raw config.yaml / shared config.yaml / .env via ConfigService.Files + Read.
	// Never calls ConfigService.Seed silently on view; missing files open empty with a confirmed "Seed defaults" action.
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
			switch kind {
			case "env":
				displayName = ".env"
				if files != nil {
					targetPath = files.GetEnv()
				}
			case "shared":
				displayName = "shared config.yaml"
				if files != nil {
					targetPath = files.GetShared()
				}
			default:
				kind = "yaml"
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
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			var notes []string
			if kind != "env" {
				if chk, chkErr := svcs.Config.Check(bg, &configv1.CheckRequest{}); chkErr == nil {
					notes = chk.GetDiagnostics()
				}
			}
			textContent := ""
			if resp.GetExists() {
				textContent = resp.GetText()
			}
			setRawEditor(textContent)
			updateData(func(d *settingsData) {
				d.RawFiles = files
				d.RawFileName = displayName
				d.RawFilePath = targetPath
				d.RawFileKind = kind
				d.RawExists = resp.GetExists()
				d.SeedConfirm = false
				d.RawErr = ""
				d.RawNotes = notes
				d.RawSeq++
				d.RawOpen = true
			})
		}()
	}

	seedRaw := func(path, name string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil || path == "" {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			if _, err := svcs.Config.Seed(bg, &configv1.SeedRequest{Path: path, RequestId: rand.Text()}); err != nil {
				msg := rt.DescribeError(err).Message
				updateData(func(d *settingsData) { d.SeedConfirm = false; d.RawErr = msg })
				return
			}
			resp, err := svcs.Config.Read(bg, &configv1.ReadRequest{Path: path})
			if err != nil {
				updateData(func(d *settingsData) { d.SeedConfirm = false; d.RawErr = rt.DescribeError(err).Message })
				return
			}
			setRawEditor(resp.GetText())
			updateData(func(d *settingsData) {
				d.SeedConfirm = false
				d.RawExists = resp.GetExists()
				d.RawErr = ""
				d.RawSeq++
			})
			if p.OnNotice != nil {
				p.OnNotice("Created " + name + " with default template")
			}
			loadAll()
		}()
	}

	// Write the raw file, keep the editor open on a syntax error, and report what the server finds wrong with the settings.
	var writeRaw func(path, name, kind, content string, consented bool)
	writeRaw = func(path, name, kind, content string, consented bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Config.Write(bg, &configv1.WriteRequest{Path: path, Text: content, RequestId: rand.Text(), Consented: consented})
			if err != nil {
				desc := rt.DescribeError(err)
				if desc.NeedsConsent && !consented {
					updateData(func(d *settingsData) {
						d.ConsentKey = name
						d.ConsentWhy = desc.Message
						d.ConsentDo = func() { writeRaw(path, name, kind, content, true) }
					})
					return
				}
				updateData(func(d *settingsData) { d.RawErr = desc.Message })
				return
			}
			if msg := resp.GetProblem(); msg != "" {
				errPrefix := "Saved, but the YAML is invalid: "
				if kind == "env" {
					errPrefix = "Saved, but .env has syntax errors: "
				}
				updateData(func(d *settingsData) { d.RawErr = errPrefix + msg })
				loadAll()
				return
			}
			msg := "Saved " + name
			if chk, chkErr := svcs.Config.Check(bg, &configv1.CheckRequest{}); chkErr == nil && len(chk.GetDiagnostics()) > 0 {
				msg += ". See Environment for problems."
			}
			if p.OnNotice != nil {
				p.OnNotice(msg)
			}
			updateData(func(d *settingsData) { d.RawOpen = false; d.RawExists = true; d.RawErr = "" })
			loadAll()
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
		sub := kit.Plural(len(data.SearchHits), "match", "matches")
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
			t, curApp, seedBind, themeCtrl, p, shell, sessSnap, data, voiceSnap, treeModel, curPage, activeSub, setActiveSub, highlightKey,
			remoteAddr, setRemoteAddr, remotePass, setRemotePass, remotePassReveal, setRemotePassReveal, newProfName, setNewProfName,
			getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting,
			updateData, loadAll, runDoctor, cancelDoctor, dismissFinding, doctorFilter, setDoctorFilter, doctorShowAll, setDoctorShowAll,
			doctorLive, setDoctorLive, doctorOffline, setDoctorOffline,
			func(st *configv1.Setting) {
				if isTableSetting(st) {
					updateData(func(d *settingsData) { d.TableKey, d.TableTitle = st.GetKey(), cmp.Or(st.GetTitle(), st.GetKey()) })
					return
				}
				title := cmp.Or(st.GetTitle(), st.GetKey())
				setPickerFilter("")
				setPickerCustomVal("")
				// KIND_LIST with static options or plain string list (no dynamic Picks/Picker): open local multi-select / list modal directly.
				if st.GetPicks() == "" && st.GetPicker() == nil && st.GetKind() == configv1.Kind_KIND_LIST {
					opts := st.GetOptions()
					selected := icebath.ValueList(st.GetValue())
					if len(selected) == 0 {
						for _, o := range opts {
							if o.GetCurrent() && o.GetValue() != "" && !slices.Contains(selected, o.GetValue()) {
								selected = append(selected, o.GetValue())
							}
						}
					}
					allowCustom := len(opts) == 0
					updateData(func(d *settingsData) {
						d.PickerKey = st.GetKey()
						d.PickerTitle = title
						d.PickerSearch = len(opts) > 8
						d.PickerCustom = allowCustom
						d.PickerOpts = &configv1.OptionsResponse{Options: opts, Multi: true, AllowCustom: allowCustom}
						d.PickerSelected = selected
						d.PickerOrdered = st.GetOrdered() || len(opts) == 0
						d.PickerEmpty = st.GetEmpty()
						d.PickerZero = st.GetZero()
						d.PickerBeside = nil
					})
					return
				}
				svcs := p.Runtime.Services()
				if svcs == nil || svcs.Config == nil {
					return
				}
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
					var searchable, allowCustom bool
					var beside []string
					if pk := st.GetPicker(); pk != nil {
						searchable = pk.GetSearchable()
						allowCustom = pk.GetAllowCustom()
						beside = slices.Clone(pk.GetBeside())
					}
					allowCustom = allowCustom || resp.GetAllowCustom()
					var selected []string
					if resp.GetMulti() {
						selected = icebath.ValueList(st.GetValue())
						if len(selected) == 0 {
							for _, o := range resp.GetOptions() {
								if o.GetCurrent() && o.GetValue() != "" && !slices.Contains(selected, o.GetValue()) {
									selected = append(selected, o.GetValue())
								}
							}
						}
					}
					updateData(func(d *settingsData) {
						d.PickerKey = st.GetKey()
						d.PickerTitle = title
						d.PickerSearch = searchable || len(resp.GetOptions()) > 8
						d.PickerCustom = allowCustom
						d.PickerOpts = resp
						d.PickerSelected = selected
						d.PickerOrdered = resp.GetMulti() && st.GetOrdered()
						d.PickerEmpty = st.GetEmpty()
						d.PickerZero = st.GetZero()
						d.PickerBeside = beside
					})
				}()
			},
			openRaw,
		)
	}

	canonicalPage := curPage
	if strings.HasPrefix(curPage, "cfg:") {
		if sk := sysPanelForSectionKey(strings.TrimPrefix(curPage, "cfg:")); sk != "" {
			canonicalPage = sk
		}
	}
	scrollKey := canonicalPage + "|" + activeSub
	if isSearching {
		scrollKey = "__search__"
	}
	rightPane := kit.KeyedScrollBody(scrollKey, false, rightNodes...)

	// Compact <104 col (or embedded Preferences) top bar: grouped leaf-only Select, Search with Esc/Enter, and config.yaml/.env buttons.
	initSecKey := strings.ToLower(strings.TrimSpace(p.InitialSec))
	isDedicatedOp := false
	switch initSecKey {
	case "webapp", "server", "system", "daemon", "doctor", "backup", "backups", "snapshot",
		"profiles", "voice", "environment", "env", "variables", "setup", "programs", "packages",
		"update", "updates", "migrate", "migrations":
		isDedicatedOp = true
	}
	showCompactBar := p.Viewport.W < kit.WideFrom || (p.Embedded && !isDedicatedOp)
	var compactTop element.Node
	if showCompactBar {
		secOpts := make([]component.Choice[string], 0, len(treeModel.Leaves))
		for _, lf := range treeModel.Leaves {
			secOpts = append(secOpts, component.Choice[string]{
				Item:  component.Item{Label: lf.Label, Group: lf.Category},
				Value: lf.Key,
			})
		}
		compactTop = component.Row(component.Props{Width: style.Full, Padding: style.Edges{Right: 1, Bottom: 1}, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "settings-compact-sec", FlexGrow: 2, FlexBasis: style.Zero, MinWidth: style.Cells(20)},
					Value: state.Bind(curPage, func(next string) {
						setActivePage(next)
						setActiveSub("")
						setHighlightKey("")
						setSearchQuery("")
					}),
				},
				Choices: component.Choices[string]{
					Options: secOpts,
					Filter:  component.Filter{Show: true, Placeholder: "Filter categories..."},
				},
			}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "settings-search",
							FlexGrow:  1,
							FlexBasis: style.Zero,
							MinWidth:  style.Cells(14),
							MaxWidth:  style.Cells(20),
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
					Placeholder: "Find...",
					OnSubmit: func(string) {
						if len(data.SearchHits) > 0 {
							openSearchHit(data.SearchHits[0])
						}
					},
				},
				Prefix: "⌕ ",
			}),
			kit.SecondaryBtn("cfg-raw-yaml", "config.yaml", style.ToneAuto, func() { openRaw("yaml") }),
			kit.SecondaryBtn("cfg-raw-env", ".env", style.ToneAuto, func() { openRaw("env") }),
		)
	}
	var body element.Node
	if p.Embedded {
		if isDedicatedOp {
			body = rightPane
		} else {
			body = component.Col(component.Props{
				Width:     style.Full,
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinWidth:  style.Zero,
				MinHeight: style.Zero,
			}, compactTop, rightPane)
		}
	} else {
		body = kit.ResponsiveWorkbench("settings-split", p.Viewport, 28, compactTop, leftPane, rightPane)
	}

	var overlays []element.Node

	// Dynamic Picker Dialog (unified Elevation-1 ModalDialog, flat hairline rows, native scrolling)
	if data.PickerOpts != nil && data.PickerKey != "" {
		multi := data.PickerOpts.GetMulti()
		closePicker := func() {
			updateData(func(d *settingsData) {
				d.PickerKey = ""
				d.PickerOpts = nil
				d.PickerSelected = nil
				d.PickerOrdered = false
				d.PickerEmpty = false
				d.PickerZero = ""
				d.PickerBeside = nil
			})
		}
		addSelected := func(v string) {
			v = strings.TrimSpace(v)
			if v == "" {
				return
			}
			updateData(func(d *settingsData) {
				if !slices.Contains(d.PickerSelected, v) {
					d.PickerSelected = append(slices.Clone(d.PickerSelected), v)
				}
			})
		}
		removeSelected := func(v string) {
			updateData(func(d *settingsData) {
				d.PickerSelected = slices.DeleteFunc(slices.Clone(d.PickerSelected), func(s string) bool { return s == v })
			})
		}
		moveSelected := func(from, to int) {
			updateData(func(d *settingsData) {
				if from < 0 || to < 0 || from >= len(d.PickerSelected) || to >= len(d.PickerSelected) || from == to {
					return
				}
				next := slices.Clone(d.PickerSelected)
				next[from], next[to] = next[to], next[from]
				d.PickerSelected = next
			})
		}

		optTitles := make(map[string]string, len(data.PickerOpts.GetOptions()))
		for _, o := range data.PickerOpts.GetOptions() {
			if o.GetTitle() != "" {
				optTitles[o.GetValue()] = o.GetTitle()
			}
		}

		pf := strings.ToLower(strings.TrimSpace(pickerFilter))
		var optRows []element.Node
		if !multi && data.PickerEmpty && pf == "" {
			hasEmptyOpt := false
			for _, o := range data.PickerOpts.GetOptions() {
				if o.GetValue() == "" {
					hasEmptyOpt = true
					break
				}
			}
			if !hasEmptyOpt {
				clearLbl := cmp.Or(strings.TrimSpace(data.PickerZero), "Not set")
				optRows = append(optRows, kit.ListRow(t, clearLbl, "", "Clear current value",
					kit.SecondaryBtn("pick-clear", "Choose", style.ToneAuto, func() {
						saveSetting(data.PickerKey, nil, setBesideResetMap(data.PickerBeside), false)
						closePicker()
					}),
				))
			}
		}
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
			if multi {
				if slices.Contains(data.PickerSelected, opt.GetValue()) {
					act = kit.SecondaryBtn("pick-"+opt.GetValue(), "Selected", style.Primary, func() {
						removeSelected(opt.GetValue())
					})
				} else if opt.GetUnavailable() {
					act = component.Text("Unavailable", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone})
				} else {
					act = kit.SecondaryBtn("pick-"+opt.GetValue(), "Add", style.ToneAuto, func() {
						addSelected(opt.GetValue())
					})
				}
			} else if opt.GetUnavailable() {
				act = component.Text("Unavailable", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone})
			} else if opt.GetCurrent() {
				act = kit.SecondaryBtn("pick-"+opt.GetValue(), "Current", style.Primary, func() {
					closePicker()
				})
			} else {
				act = kit.SecondaryBtn("pick-"+opt.GetValue(), "Choose", style.ToneAuto, func() {
					if opt.GetValue() == "" && data.PickerEmpty {
						saveSetting(data.PickerKey, nil, setBesideResetMap(data.PickerBeside), false)
					} else {
						saveSetting(data.PickerKey, opt.GetValue(), opt.GetSets(), false)
					}
					closePicker()
				})
			}
			if len(optRows) > 0 {
				optRows = append(optRows, kit.Hairline(t, 1))
			}
			optRows = append(optRows, kit.ListRow(t, lbl, meta, desc, act))
		}

		var dlgChildren []element.Node
		if multi && len(data.PickerSelected) > 0 {
			var selRows []element.Node
			for i, val := range data.PickerSelected {
				idx, v := i, val
				title := cmp.Or(optTitles[v], v)
				meta := ""
				if title != v {
					meta = v
				}
				var acts []element.Node
				if data.PickerOrdered && len(data.PickerSelected) > 1 {
					if idx > 0 {
						acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("pick-sel-up-%d", idx), "↑", style.ToneAuto, func() {
							moveSelected(idx, idx-1)
						}))
					}
					if idx < len(data.PickerSelected)-1 {
						acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("pick-sel-down-%d", idx), "↓", style.ToneAuto, func() {
							moveSelected(idx, idx+1)
						}))
					}
				}
				acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("pick-sel-rm-%d", idx), "Remove", style.Danger, func() {
					removeSelected(v)
				}))
				selRows = append(selRows, kit.ListRow(t, title, meta, "", acts...))
			}
			if card := kit.GroupCard(t, fmt.Sprintf("Selected (%d)", len(data.PickerSelected)), "", nil, selRows...); card != nil {
				dlgChildren = append(dlgChildren, card)
			}
		}
		showSearch := data.PickerSearch && len(data.PickerOpts.GetOptions()) > 0
		if showSearch {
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
		if len(optRows) == 0 && !data.PickerCustom {
			emptyOpt := "No options available."
			if pf != "" {
				emptyOpt = "No matching options."
			}
			dlgChildren = append(dlgChildren, component.Text(emptyOpt, style.Style{FG: t.FGSecondary}))
		} else if len(optRows) > 0 {
			dlgChildren = append(dlgChildren, component.Col(component.Props{Width: style.Full, Gap: 1}, optRows...))
		}
		if data.PickerCustom {
			customPlaceholder, customBtn := "Or enter custom value...", "Use"
			if multi {
				if len(data.PickerOpts.GetOptions()) == 0 {
					customPlaceholder = "Add item..."
				} else {
					customPlaceholder = "Or add custom value..."
				}
				customBtn = "Add"
			}
			applyCustom := func(v string) {
				v = strings.TrimSpace(v)
				if v == "" {
					return
				}
				if multi {
					addSelected(v)
					setPickerCustomVal("")
				} else {
					saveSetting(data.PickerKey, v, nil, false)
					closePicker()
				}
			}
			if len(optRows) > 0 || showSearch {
				dlgChildren = append(dlgChildren, kit.Hairline(t, 1))
			}
			dlgChildren = append(dlgChildren, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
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
								AutoFocus: len(data.PickerOpts.GetOptions()) == 0,
							},
							Value: state.Bind(pickerCustomVal, setPickerCustomVal),
						},
						Placeholder: customPlaceholder,
						OnSubmit:    applyCustom,
					},
				}),
				kit.PrimaryBtn("picker-custom-save", customBtn, style.Primary, func() {
					applyCustom(pickerCustomVal)
				}),
			))
		}
		if note := strings.TrimSpace(data.PickerOpts.GetNote()); note != "" {
			dlgChildren = append(dlgChildren, component.Text(note, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}

		var dlgActions []element.Node
		if multi {
			dlgActions = []element.Node{
				kit.SecondaryBtn("picker-cancel", "Cancel", style.ToneAuto, closePicker),
				kit.PrimaryBtn("picker-save", "Save", style.Primary, func() {
					vals := slices.Clone(data.PickerSelected)
					if vals == nil {
						vals = []string{}
					}
					saveSetting(data.PickerKey, vals, nil, false)
					closePicker()
				}),
			}
		} else {
			dlgActions = []element.Node{kit.SecondaryBtn("picker-close", "Close", style.ToneAuto, closePicker)}
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "settings-picker-dialog",
			Title:    data.PickerTitle,
			MaxWidth: 68,
			OnClose:  closePicker,
			Actions:  dlgActions,
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, dlgChildren...)))
	}

	// Raw config.yaml / .env Editor Dialog (Elevation-1 ModalDialog, Elevation: Flat TextArea, line numbers & active line)
	if data.RawOpen {
		fname := data.RawFileName
		fpath := data.RawFilePath
		fkind := data.RawFileKind
		if fpath == "" {
			fpath = fname
		}
		var rawNodes []element.Node
		if data.RawErr != "" {
			rawNodes = append(rawNodes, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.RawErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if !data.RawExists {
			rawNodes = append(rawNodes, kit.TintBar(t, style.Primary, 2,
				component.Text("This file doesn't exist yet. Save to create it, or seed default comments.", style.Style{FG: t.FG, TextWrap: style.WrapWord}),
				kit.SecondaryBtn("raw-seed-btn", "Seed defaults", style.ToneAuto, func() {
					updateData(func(d *settingsData) { d.SeedConfirm = true })
				}),
			))
		}
		if n := len(data.RawNotes); n > 0 {
			notes := data.RawNotes
			if n > 3 {
				notes = append(slices.Clone(notes[:3]), fmt.Sprintf("%d more in Environment", n-3))
			}
			var lines []element.Node
			for _, line := range notes {
				lines = append(lines, component.Text(line, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
			}
			rawNodes = append(rawNodes, kit.TintPanel(t, style.Warning, 2, 0, lines...))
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
				Ref: rawEditorRef,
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
				updateData(func(d *settingsData) { d.RawOpen = false; d.SeedConfirm = false; d.RawErr = "" })
			},
			Actions: []element.Node{
				kit.SecondaryBtn("raw-cancel", "Cancel", style.ToneAuto, func() {
					updateData(func(d *settingsData) { d.RawOpen = false; d.SeedConfirm = false; d.RawErr = "" })
				}),
				kit.PrimaryBtn("raw-save", "Save file", style.Primary, func() {
					writeRaw(fpath, fname, fkind, rawEditor, false)
				}),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rawNodes...)))

		if data.SeedConfirm {
			overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
				ID:           "settings-seed-confirm",
				Title:        "Create " + fname + " with defaults?",
				Message:      "This writes a new " + fname + " populated with commented defaults to " + fpath + ".",
				ConfirmLabel: "Create file",
				CancelLabel:  "Cancel",
				ConfirmTone:  style.Primary,
				OnCancel:     func() { updateData(func(d *settingsData) { d.SeedConfirm = false }) },
				OnConfirm:    func() { seedRaw(fpath, fname) },
			}))
		}
	}

	if data.TableKey != "" {
		overlays = append(overlays, SettingTableDialog(SettingTableDialogProps{
			Runtime:   p.Runtime,
			Key:       data.TableKey,
			Title:     data.TableTitle,
			OnClose:   func() { updateData(func(d *settingsData) { d.TableKey = "" }) },
			OnChanged: reloadConfig,
			OnNotice:  p.OnNotice,
		}))
	}

	if data.LangOpen {
		overlays = append(overlays, LanguageDialog(LanguageDialogProps{
			Runtime:   p.Runtime,
			OnClose:   func() { updateData(func(d *settingsData) { d.LangOpen = false }) },
			OnChanged: loadAll,
		}))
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

	// Confirm/consent overlays always render last so they stack on top of editor/table modals.
	if data.ConsentKey != "" {
		key := data.ConsentKey
		val := data.ConsentVal
		usePut := data.ConsentPut
		putVal := data.ConsentPutVal
		putTag := data.ConsentPutTag
		beside := data.ConsentBeside
		consentDo := data.ConsentDo
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "settings-consent-dialog",
			Title:        "Confirm change to " + key,
			Message:      data.ConsentWhy,
			ConfirmLabel: "Confirm",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Warning,
			OnCancel: func() {
				updateData(func(d *settingsData) { d.ConsentKey = ""; d.ConsentBeside = nil; d.ConsentWhy = ""; d.ConsentDo = nil })
			},
			OnConfirm: func() {
				updateData(func(d *settingsData) { d.ConsentKey = ""; d.ConsentBeside = nil; d.ConsentWhy = ""; d.ConsentDo = nil })
				if consentDo != nil {
					consentDo()
				} else if usePut {
					putSetting(key, putVal, putTag, true)
				} else {
					saveSetting(key, val, beside, true)
				}
			},
		}))
	}

	// Confirmation before resetting sensitive (secret/table) settings
	if data.ResetConfirmKey != "" {
		rKey := data.ResetConfirmKey
		rTitle := cmp.Or(data.ResetConfirmTitle, rKey)
		rBeside := data.ResetConfirmBeside
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "settings-reset-confirm",
			Title:        "Reset " + rTitle + "?",
			Message:      "This clears the saved value for " + rKey + " and restores the default.",
			ConfirmLabel: "Reset",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel: func() {
				updateData(func(d *settingsData) { d.ResetConfirmKey = ""; d.ResetConfirmTitle = ""; d.ResetConfirmBeside = nil })
			},
			OnConfirm: func() {
				updateData(func(d *settingsData) { d.ResetConfirmKey = ""; d.ResetConfirmTitle = ""; d.ResetConfirmBeside = nil })
				saveSetting(rKey, nil, rBeside, false)
			},
		}))
	}

	// Confirmation before pausing all server activity
	if data.PauseConfirm {
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "server-pause-confirm",
			Title:        "Pause all server activity?",
			Message:      "This pauses all background jobs and active agent turns until resumed.",
			ConfirmLabel: "Pause all",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { updateData(func(d *settingsData) { d.PauseConfirm = false }) },
			OnConfirm: func() {
				updateData(func(d *settingsData) { d.PauseConfirm = false })
				svcs := p.Runtime.Services()
				if svcs == nil || svcs.Pause == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Pause.Pause(bg, &pausev1.PauseRequest{Everything: true}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Paused all server activity")
					}
				}()
			},
		}))
	}

	// Confirmation before Doctor repair
	if data.DoctorRepairConfirm != "" {
		targetRef := data.DoctorRepairConfirm
		title := "Run automatic repairs?"
		msg := "Doctor will apply all available automated repairs and re-check the affected items."
		confirmLbl := "Repair all"
		if targetRef != "__all__" {
			title = "Repair this finding?"
			msg = "Doctor will apply the automated repair for " + targetRef + " and re-run that check."
			confirmLbl = "Repair"
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "doctor-repair-confirm",
			Title:        title,
			Message:      msg,
			ConfirmLabel: confirmLbl,
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { updateData(func(d *settingsData) { d.DoctorRepairConfirm = "" }) },
			OnConfirm: func() {
				updateData(func(d *settingsData) { d.DoctorRepairConfirm = "" })
				if targetRef == "__all__" {
					runDoctor(true, "", nil)
				} else {
					runDoctor(true, targetRef, nil)
				}
			},
		}))
	}

	// Always return a consistent outer Col wrapper so toggling any overlay never remounts body or child panels.
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	}, append([]element.Node{body}, overlays...)...)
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
	case "environment", "variables", "env":
		return "sys:environment"
	case "webapp":
		return "sys:webapp"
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
	if raw == "sys:webapp" {
		return "sys:webapp"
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
		Priority: []string{"agent", "sessions", "context", "references", "trajectories", "providers", "agent.moa", "auxiliary", "models", "transports", "codex_app"},
	},
	{
		ID:       "tools",
		Label:    "Tool management",
		Priority: []string{"tools", "terminal", "tools.mcp", "tools.lsp", "web", "browser", "bot_desktop", "tools.computer_use", "memory", "skills", "extensions", "widgets", "hooks", "delegation"},
	},
	{
		ID:       "chat_apps",
		Label:    "Chat apps",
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
		Label:    "Secret management",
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
				}, settingsTreeNode{
					Key:      "sys:environment",
					Label:    "Environment",
					Category: cat.Label,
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
			}, settingsTreeNode{
				Key:      "sys:environment",
				Label:    "Environment",
				Category: cat.Label,
			})
		}
		// Fallback operational leaves before ConfigService.List hydrates
		if len(sections) == 0 {
			switch cat.ID {
			case "general":
				children = []settingsTreeNode{
					{Key: "cfg:general", Label: "General", Category: cat.Label},
					{Key: "sys:setup", Label: "Setup", Category: cat.Label},
					{Key: "sys:environment", Label: "Environment", Category: cat.Label},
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
	curApp *app.App,
	seedBind state.Binding[style.Seed],
	themeCtrl theme.Controller,
	p SettingsViewProps,
	shell rt.ShellSnapshot,
	sessSnap rt.SessionSnapshot,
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
	remotePassReveal bool,
	setRemotePassReveal func(bool),
	newProfName string,
	setNewProfName func(string),
	getEditBuf func(key, fallback string) string,
	setEditBuf func(key, val string),
	isDirtyBuf func(key string) bool,
	saveSetting func(key string, val any, beside map[string]string, consented bool),
	putSetting func(key, rawVal, tag string, consented bool),
	updateData func(func(*settingsData)),
	loadAll func(),
	runDoctor func(repair bool, findingRef string, only []string),
	cancelDoctor func(),
	dismissFinding func(ref string, restore bool),
	doctorFilter string,
	setDoctorFilter func(string),
	doctorShowAll bool,
	setDoctorShowAll func(bool),
	doctorLive bool,
	setDoctorLive func(bool),
	doctorOffline bool,
	setDoctorOffline func(bool),
	openPicker func(*configv1.Setting),
	openRaw func(kind string),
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
	case "sys:webapp":
		return []element.Node{
			kit.SectionHead(t, "Web interface", "Open Icebath in any desktop or mobile browser"),
			WebClientPanel(WebClientPanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}),
		}
	case "sys:server":
		nodes = append(nodes, renderServerSection(t, curApp, p, shell, data, remoteAddr, setRemoteAddr, remotePass, setRemotePass, remotePassReveal, setRemotePassReveal, updateData)...)
	case "sys:profiles":
		nodes = append(nodes, renderProfilesSection(t, p, data, newProfName, setNewProfName, updateData, loadAll)...)
	case "sys:backups":
		nodes = append(nodes, renderBackupsSection(t, p, data, updateData, loadAll)...)
	case "sys:doctor":
		nodes = append(nodes, renderDoctorSection(t, p, data, runDoctor, cancelDoctor, dismissFinding, doctorFilter, setDoctorFilter, doctorShowAll, setDoctorShowAll, doctorLive, setDoctorLive, doctorOffline, setDoctorOffline, updateData)...)
	case "sys:programs":
		nodes = append(nodes, renderProgramsSection(t, p, data, loadAll)...)
	case "sys:updates":
		nodes = append(nodes, renderUpdatesSection(t, p, data, loadAll)...)
	case "sys:setup":
		return []element.Node{SetupPanel(SetupPanelProps{Runtime: p.Runtime, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice})}
	case "sys:environment":
		return []element.Node{EnvironmentPanel(EnvironmentPanelProps{Runtime: p.Runtime, Editing: data.RawOpen, OnEdit: openRaw, OnChanged: loadAll, OnNotice: p.OnNotice})}
	case "sys:migrate":
		nodes = append(nodes, renderMigrateSection(t, p, data, loadAll)...)
	case "sys:voice":
		nodes = append(nodes, renderVoiceHardwareSection(t, p, shell, sessSnap, data, voiceSnap, loadAll)...)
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
			getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting, openPicker, updateData, loadAll,
			func() { updateData(func(d *settingsData) { d.LangOpen = true }) },
		)
		nodes = append(nodes, cfgNodes...)
		if targetSec == "agent.prompt" {
			nodes = append(nodes, PromptSizePanel(PromptSizePanelProps{Runtime: p.Runtime}))
		}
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
	updateData func(func(*settingsData)),
	loadAll func(),
	openLanguages func(),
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
		bannerText := "Configure in " + cmp.Or(sec.GetDomain().GetLabel(), domTarget)
		nodes = append(nodes, kit.TintBar(t, style.Primary, 2,
			component.Text(bannerText, style.Style{FG: t.FG}),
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
	primarySub := ""
	if !showHeader {
		primaryTitle = "Configuration"
		if secKey == "server" {
			primaryTitle = "This server's listener"
			primarySub = "Address and password this server accepts incoming connections on"
		}
	}
	for _, b := range buckets {
		dupTitle := b.title != "" && len(b.items) > 0 && strings.EqualFold(b.title, b.items[0].GetTitle())
		if b.key == secKey || len(b.items) == 1 || (dupTitle && len(b.items) <= 2) {
			for _, st := range b.items {
				mergedPrimary = append(mergedPrimary, renderSettingRow(t, p, data, areaKey, st, st.GetKey() == highlightKey, getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting, openPicker, updateData, loadAll))
				if st.GetKey() == "language.use" {
					mergedPrimary = append(mergedPrimary, kit.SettingRow(t, "Translations", "", "Installed languages and how much of each is translated.",
						kit.SecondaryBtn("lang-open", "Languages", style.ToneAuto, openLanguages), false))
				}
			}
			continue
		}
		var rows []element.Node
		for _, st := range b.items {
			rows = append(rows, renderSettingRow(t, p, data, areaKey, st, st.GetKey() == highlightKey, getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting, openPicker, updateData, loadAll))
		}
		if card := kit.GroupCard(t, b.title, "", nil, rows...); card != nil {
			extraCards = append(extraCards, card)
		}
	}
	if card := kit.GroupCard(t, primaryTitle, primarySub, nil, mergedPrimary...); card != nil {
		nodes = append(nodes, card)
	}
	nodes = append(nodes, extraCards...)

	if len(advanced) > 0 {
		var advRows []element.Node
		for _, st := range advanced {
			advRows = append(advRows, renderSettingRow(t, p, data, areaKey, st, st.GetKey() == highlightKey, getEditBuf, setEditBuf, isDirtyBuf, saveSetting, putSetting, openPicker, updateData, loadAll))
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
	if st.GetSecret() {
		v := strings.TrimSpace(icebath.ValueText(st.GetValue()))
		if strings.Contains(v, "${") {
			return v
		}
		return ""
	}
	if inp := st.GetInput(); inp != "" {
		return inp
	}
	if st.GetKind() == configv1.Kind_KIND_LIST {
		if v := strings.TrimSpace(st.GetValue()); v != "[]" && v != "null" {
			return v
		}
		return ""
	}
	v := strings.TrimSpace(icebath.ValueText(st.GetValue()))
	if v == "null" || v == "~" {
		return ""
	}
	return v
}

// isTableSetting reports whether a setting holds named table entries or a list of structured records edited in SettingTableDialog.
func isTableSetting(st *configv1.Setting) bool {
	if st == nil || st.GetCustom() {
		return false
	}
	if st.GetKind() == configv1.Kind_KIND_TABLE {
		return true
	}
	return st.GetKind() == configv1.Kind_KIND_LIST && len(st.GetEntry().GetFields()) > 0
}

// setBesideResetMap builds the sibling reset map for a setting's Picker.Beside keys so SaveSettings resets them atomically.
func setBesideResetMap(beside []string) map[string]string {
	if len(beside) == 0 {
		return nil
	}
	out := make(map[string]string, len(beside))
	for _, k := range beside {
		if k = strings.TrimSpace(k); k != "" {
			out[k] = icebath.ResetValue
		}
	}
	return out
}

// setVoiceSubForArgument maps /voice route arguments (tts, stt, live, wake, speech, recognition, speech.*) to a Voice config sub-section key.
func setVoiceSubForArgument(arg string, subs []*configv1.Section) string {
	norm := strings.ToLower(strings.TrimSpace(arg))
	norm = strings.TrimPrefix(norm, "speech.")
	if norm == "" {
		return ""
	}
	var want []string
	switch norm {
	case "tts", "speech", "voices", "voice":
		want = []string{"tts"}
	case "stt", "recognition", "recognizer", "recognizers", "transcribe":
		want = []string{"stt"}
	case "wake", "wake_word", "wakeword":
		want = []string{"wake_word", "wake"}
	case "live", "duplex":
		want = []string{"live", "voice.live"}
	default:
		want = []string{norm}
	}
	for _, w := range want {
		for _, s := range subs {
			k := strings.ToLower(s.GetKey())
			if k == w || strings.HasPrefix(k, w+".") || strings.HasSuffix(k, "."+w) {
				return s.GetKey()
			}
		}
	}
	return ""
}

// setMaskInviteLink hides the password/secret portion of a server invite link for display.
func setMaskInviteLink(link string) string {
	if link == "" {
		return ""
	}
	masked := link
	changed := false
	if idx := strings.Index(masked, "#"); idx >= 0 {
		masked = masked[:idx+1] + "••••••••"
		changed = true
	}
	if q := strings.Index(masked, "?"); q >= 0 {
		masked = masked[:q+1] + "••••••••"
		changed = true
	}
	if at := strings.Index(masked, "@"); at >= 0 {
		if scheme := strings.Index(masked, "://"); scheme >= 0 && scheme+3 < at {
			masked = masked[:scheme+3] + "••••••••" + masked[at:]
			changed = true
		}
	}
	if !changed {
		return "••••••••"
	}
	return masked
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

func setSummarizePickerValue(disp string, maxCols int) string {
	disp = strings.TrimSpace(disp)
	if disp == "" || text.Width(disp) <= maxCols {
		return disp
	}
	parts := strings.Split(disp, ", ")
	if len(parts) < 2 {
		return disp
	}
	first := strings.TrimSpace(parts[0])
	rem := len(parts) - 1
	summary := fmt.Sprintf("%s + %d more", first, rem)
	if text.Width(summary) <= maxCols {
		return summary
	}
	return fmt.Sprintf("%d selected", len(parts))
}

func setShouldUseAutoTextArea(st *configv1.Setting, val string) bool {
	if st == nil || st.GetSecret() {
		return false
	}
	kind := st.GetKind()
	if kind != configv1.Kind_KIND_TEXT && kind != configv1.Kind_KIND_LIST {
		return false
	}
	if strings.Contains(val, "\n") || len(val) > 30 {
		return true
	}
	low := strings.ToLower(st.GetKey() + " " + st.GetTitle())
	for _, tok := range []string{"prompt", "instruction", "template", "command", "description", "note", "url", "address", "persona", "phrases", "system_"} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

func renderSettingRow(
	t style.Theme,
	p SettingsViewProps,
	data settingsData,
	pageSecKey string,
	st *configv1.Setting,
	highlighted bool,
	getEditBuf func(key, fallback string) string,
	setEditBuf func(key, val string),
	isDirtyBuf func(key string) bool,
	saveSetting func(key string, val any, beside map[string]string, consented bool),
	putSetting func(key, rawVal, tag string, consented bool),
	openPicker func(*configv1.Setting),
	updateData func(func(*settingsData)),
	loadAll func(),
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
	if st.GetScope() == configv1.Scope_SCOPE_GLOBAL {
		tags = append(tags, "All profiles")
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
	if st.GetBounds() != "" {
		tags = append(tags, st.GetBounds())
	}
	if st.GetInvalid() {
		tags = append(tags, "Invalid · using default")
	}
	if st.GetLocked() != "" {
		tags = append(tags, "Locked")
	}

	desc := strings.TrimSpace(st.GetDescription())
	locked := st.GetLocked() != ""

	// Clarify known opaque or contradictory server descriptions without altering server semantics.
	switch key {
	case "setup.profile_offer":
		desc = "Offer once on your first message to learn your name, role, and preferences and save them to Memory."
	case "language.use":
		desc = "Language for the interface, commands, and default replies."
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

	var extraNotes []element.Node
	if st.GetLocked() != "" {
		extraNotes = append(extraNotes, component.Text("Locked: "+st.GetLocked(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
	}
	if st.GetInvalid() {
		extraNotes = append(extraNotes, component.Text("Configured value is invalid; using default.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
	}
	if help := strings.TrimSpace(st.GetHelp()); help != "" {
		extraNotes = append(extraNotes, component.Text(help, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	if from := strings.TrimSpace(st.GetFrom()); from != "" && !st.GetChanged() {
		extraNotes = append(extraNotes, component.Text("Falls back to "+from+" when unset.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	if envs := st.GetEnv(); len(envs) > 0 && st.GetSource() != configv1.Source_SOURCE_ENVIRONMENT {
		extraNotes = append(extraNotes, component.Text("Env override: "+strings.Join(envs, ", "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	if problem := data.Problems[key]; problem != "" {
		extraNotes = append(extraNotes, component.Text(problem, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
	}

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
		dest := nav.ResolveOpenView(target, "")
		samePage := target != "" && dest.View == nav.ViewSettings && strings.EqualFold(strings.TrimSpace(dest.Section), strings.TrimSpace(pageSecKey))
		if samePage {
			if strings.EqualFold(target, "profiles") && data.Profiles != nil && len(data.Profiles.GetProfiles()) > 0 && p.Runtime.Services() != nil && p.Runtime.Services().Profiles != nil {
				curStart := cmp.Or(data.Profiles.GetOpeningProfile(), data.Profiles.GetDefaultProfile())
				profOpts := make([]component.Choice[string], 0, len(data.Profiles.GetProfiles()))
				for _, pr := range data.Profiles.GetProfiles() {
					profOpts = append(profOpts, component.Choice[string]{
						Item:  component.Item{Label: pr.GetName()},
						Value: pr.GetName(),
					})
				}
				svcs := p.Runtime.Services()
				control = kit.MarkTall(component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "set-start-profile", Width: style.Cells(26), Disabled: locked},
						Value: state.Bind(curStart, func(next string) {
							if locked || next == "" || next == curStart {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								reqName := next
								if next == data.Profiles.GetDefaultProfile() {
									reqName = ""
								}
								resp, err := svcs.Profiles.SetOpening(bg, &profilev1.SetOpeningRequest{Name: reqName})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									p.OnNotice("Start profile: " + cmp.Or(resp.GetProfile().GetName(), next))
								}
								if loadAll != nil {
									loadAll()
								}
							}()
						}),
					},
					Choices:     component.Choices[string]{Options: profOpts},
					Placeholder: cmp.Or(shownVal, "default"),
				}))
			} else if shownVal != "" {
				control = component.Text(shownVal, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone})
			}
		} else if target != "" && p.OnNavigate != nil {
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

	case isTableSetting(st):
		control = kit.MarkTall(component.Button(component.ButtonProps{
			Props: component.Props{
				ID:             "set-table-" + key,
				Tooltip:        shownVal,
				Width:          style.Cells(26),
				Material:       style.Panel,
				Elevation:      -1,
				JustifyContent: style.SpaceBetween,
				FlexShrink:     style.Off,
				OnClick:        func(*event.MouseEvent) { openPicker(st) },
			},
		},
			component.Text(cmp.Or(shownVal, "None"), style.Style{FG: t.FG, TextWrap: style.WrapTruncate}),
			component.Text("›", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		))

	case st.GetPicks() != "" || st.GetPicker() != nil || (st.GetKind() == configv1.Kind_KIND_LIST && len(st.GetOptions()) > 0):
		// Inline aligned value-picker trigger button (dynamic pickers and KIND_LIST with static Options)
		curDisp := shownVal
		if key == "language.use" && rawVal == "" {
			_, effName := effectiveLanguageInfo(data)
			curDisp = "System (" + effName + ")"
		}
		if curDisp == "" {
			curDisp = st.GetDefaultShown()
		}
		fullDisp := curDisp
		if curDisp == "" {
			curDisp = "Choose..."
		}
		curDisp = setSummarizePickerValue(curDisp, 24)
		pickTip := ""
		if fullDisp != "" && fullDisp != curDisp {
			pickTip = fullDisp
		}
		control = kit.MarkTall(component.Button(component.ButtonProps{
			Props: component.Props{
				ID:             "set-pick-" + key,
				Tooltip:        pickTip,
				Width:          style.Cells(30),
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
		// Bind Select strictly to raw Option.GetValue() with support for Empty:true and Unavailable options.
		opts := make([]component.Choice[string], 0, len(st.GetOptions())+1)
		matchedVal := rawVal
		hasEmptyOpt := false
		for _, o := range st.GetOptions() {
			if o.GetValue() == "" {
				hasEmptyOpt = true
			}
			lbl := cmp.Or(o.GetTitle(), o.GetValue(), st.GetZero(), "Not set")
			badge := o.GetBadge()
			if o.GetUnavailable() && badge == "" {
				badge = "Unavailable"
			}
			opts = append(opts, component.Choice[string]{
				Item: component.Item{
					Label:       lbl,
					Badge:       badge,
					Description: o.GetDescription(),
					Disabled:    o.GetUnavailable(),
				},
				Value: o.GetValue(),
			})
			if o.GetCurrent() {
				matchedVal = o.GetValue()
			}
		}
		allowEmpty := st.GetEmpty() || hasEmptyOpt
		if st.GetEmpty() && !hasEmptyOpt {
			opts = append([]component.Choice[string]{{
				Item:  component.Item{Label: cmp.Or(strings.TrimSpace(st.GetZero()), "Not set")},
				Value: "",
			}}, opts...)
		}
		control = kit.MarkTall(component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "set-choice-" + key, Width: style.Cells(26), Disabled: locked},
				Value: state.Bind(matchedVal, func(next string) {
					if !locked && (next != "" || allowEmpty) {
						if next == "" && st.GetNullable() {
							saveSetting(key, nil, nil, false)
						} else {
							saveSetting(key, next, nil, false)
						}
					}
				}),
			},
			Choices:     component.Choices[string]{Options: opts},
			Placeholder: cmp.Or(shownVal, st.GetZero(), "Select..."),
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
					Disabled:    n.GetUnavailable(),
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
		cur := getEditBuf(key, fallbackVal)
		placeholder := st.GetDefaultShown()
		if placeholder == "" {
			placeholder = st.GetZero()
		}
		var mask rune
		if st.GetSecret() {
			rawStored := strings.TrimSpace(st.GetValue())
			secretSet := rawStored != "" && rawStored != "null" && rawStored != "~"
			if !strings.Contains(cur, "${") {
				mask = '•'
			}
			if secretSet && rawVal == "" {
				placeholder = "Saved · replace"
			} else if !secretSet {
				placeholder = cmp.Or(st.GetZero(), "Not set")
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

		var fieldEl element.Node
		if setShouldUseAutoTextArea(st, cur) {
			fieldEl = kit.AutoTextArea(kit.AutoTextAreaProps{
				ID:            "set-input-" + key,
				Value:         state.Bind(cur, func(v string) { setEditBuf(key, v) }),
				Placeholder:   placeholder,
				MinRows:       1,
				MaxRows:       5,
				SubmitOnEnter: true,
				Disabled:      locked,
				Width:         style.Cells(32),
				OnSubmit:      commit,
			})
		} else {
			fieldEl = component.Input(component.InputProps{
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
			})
		}
		ctrlParts := []element.Node{fieldEl}
		if st.GetKind() == configv1.Kind_KIND_LIST && !locked {
			ctrlParts = append(ctrlParts, kit.SecondaryBtn("set-list-"+key, "Edit", style.ToneAuto, func() { openPicker(st) }))
		}
		if isDirtyBuf(key) && !locked {
			ctrlParts = append(ctrlParts, kit.PrimaryBtn("set-save-"+key, "Save", style.Primary, func() { commit(getEditBuf(key, fallbackVal)) }))
		}
		control = kit.MarkTall(component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, ctrlParts...))
	}

	if st.GetChanged() && !locked && !st.GetCustom() && control != nil {
		besideReset := setBesideResetMap(st.GetPicker().GetBeside())
		needsConfirm := st.GetSecret() || isTableSetting(st)
		doReset := func() {
			if needsConfirm && updateData != nil {
				updateData(func(d *settingsData) {
					d.ResetConfirmKey = key
					d.ResetConfirmTitle = title
					d.ResetConfirmBeside = besideReset
				})
				return
			}
			saveSetting(key, nil, besideReset, false)
		}
		if st.GetKind() == configv1.Kind_KIND_TOGGLE {
			control = component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
				control,
				kit.PlainBtn("set-reset-"+key, "Reset", t.FGSecondary, true, doReset),
			)
		} else {
			control = kit.MarkTall(component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				control,
				kit.PlainBtn("set-reset-"+key, "Reset", t.FGSecondary, false, doReset),
			))
		}
	}

	if len(extraNotes) > 0 {
		row := kit.AlignedListRow(t, title, meta, desc, extraNotes, 0, control)
		if highlighted {
			return kit.TintPanel(t, style.Primary, 1, 0, row)
		}
		return row
	}
	return kit.SettingRow(t, title, meta, desc, control, highlighted)
}

// ---------------------------------------------------------------------------
// Unified Operational Sections (Server, Profiles, Backups, Doctor, Programs, Updates, Migrate, Voice)
// ---------------------------------------------------------------------------

func renderServerSection(
	t style.Theme,
	curApp *app.App,
	p SettingsViewProps,
	shell rt.ShellSnapshot,
	data settingsData,
	remoteAddr string,
	setRemoteAddr func(string),
	remotePass string,
	setRemotePass func(string),
	remotePassReveal bool,
	setRemotePassReveal func(bool),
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

	passMask := '•'
	passRevealLbl := "Show"
	if remotePassReveal {
		passMask = 0
		passRevealLbl = "Hide"
	}
	trimmedAddr := strings.TrimSpace(remoteAddr)
	hasSavedRemote := strings.TrimSpace(shell.SavedServer) != ""
	canConnect := trimmedAddr != ""
	connectTip := "Connect to this remote server"
	if !canConnect {
		connectTip = "Enter a remote server address or invite link first"
	}

	inputRow := component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.End, FlexWrap: style.On},
		component.Col(component.Props{FlexGrow: 2, FlexBasis: style.Zero, MinWidth: style.Cells(28), Gap: 0},
			component.Text("Remote server URL", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "server-addr-input", Width: style.Full},
						Value: state.Bind(remoteAddr, setRemoteAddr),
					},
					Placeholder: "https://host:7433 or invite link",
					OnSubmit: func(v string) {
						if strings.TrimSpace(v) != "" {
							connectServer(v, remotePass)
						}
					},
				},
			}),
		),
		component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(24), Gap: 0},
			component.Text("Remote password", style.Style{FG: t.FGSecondary}),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "server-pass-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(14)},
							Value: state.Bind(remotePass, setRemotePass),
						},
						Placeholder: "Optional password",
						OnSubmit: func(v string) {
							if strings.TrimSpace(remoteAddr) != "" {
								connectServer(remoteAddr, v)
							}
						},
					},
					Mask: passMask,
				}),
				kit.MarkTall(component.Button(component.ButtonProps{
					Props: component.Props{
						ID:         "server-pass-reveal",
						Label:      passRevealLbl,
						Material:   style.Tint,
						Tone:       style.ToneAuto,
						Disabled:   remotePass == "",
						FlexShrink: style.Off,
						OnClick: func(*event.MouseEvent) {
							if remotePass != "" {
								setRemotePassReveal(!remotePassReveal)
							}
						},
					},
				})),
			),
		),
	)

	var remoteActions []element.Node
	if (shell.Local || shell.ServerAddress == "") && (trimmedAddr != "" || hasSavedRemote) {
		remoteActions = append(remoteActions, kit.SecondaryBtn("server-test-btn", "Test", style.ToneAuto, func() {
			testServer(p.Runtime, p.OnNotice, remoteAddr, remotePass)
		}))
	}
	if !shell.Local {
		remoteActions = append(remoteActions, kit.SecondaryBtn("server-local-btn", "Use local", style.ToneAuto, func() {
			setRemoteAddr("")
			connectServer("", "")
		}))
	} else if hasSavedRemote {
		remoteActions = append(remoteActions, kit.SecondaryBtn("server-local-btn", "Clear saved remote", style.ToneAuto, func() {
			setRemoteAddr("")
			connectServer("", "")
		}))
	}
	if shell.ReachFell != "" && shell.ReachAnswers {
		remoteActions = append(remoteActions, kit.PrimaryBtn("server-reconnect-btn", "Reconnect", style.Primary, func() {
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
	remoteActions = append(remoteActions, kit.MarkTall(component.Button(component.ButtonProps{
		Props: component.Props{
			ID:         "server-connect-btn",
			Label:      "Connect",
			Tooltip:    connectTip,
			Material:   style.Solid,
			Tone:       style.Primary,
			Disabled:   !canConnect,
			FlexShrink: style.Off,
			OnClick: func(*event.MouseEvent) {
				if canConnect {
					connectServer(remoteAddr, remotePass)
				}
			},
		},
	})))

	connNote := "Using this computer's local server. Enter a URL above to connect elsewhere."
	if !shell.Local && shell.ServerName != "" {
		connNote = "Connected to remote server " + shell.ServerName + "."
	} else if shell.ReachFell != "" {
		connNote = "Using local fallback while " + shell.ReachFell + " is unreachable."
	}
	hostRow := component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		inputRow,
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexWrap: style.On},
			component.Text(connNote, style.Style{FG: t.FGSecondary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(24), TextWrap: style.WrapWord}),
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, remoteActions...),
		),
	)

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
			if link != "" || res.GetAddress() != "" {
				updateData(func(d *settingsData) {
					d.ShareLink = link
					d.ShareAddr = res.GetAddress()
					d.SharePass = res.GetPassword()
					d.ShareReveal = false
				})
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
		shownLink := setMaskInviteLink(data.ShareLink)
		revealLbl := "Show"
		if data.ShareReveal {
			shownLink = data.ShareLink
			revealLbl = "Hide"
		}
		var detailLines []element.Node
		detailLines = append(detailLines, component.Text("Invite link: "+shownLink, style.Style{FG: t.Primary, TextWrap: style.WrapWord}))
		if data.ShareAddr != "" && data.ShareAddr != data.ShareLink {
			detailLines = append(detailLines, component.Text("Address: "+data.ShareAddr, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if data.SharePass != "" {
			passDisp := "••••••••"
			if data.ShareReveal {
				passDisp = data.SharePass
			}
			detailLines = append(detailLines, component.Text("Password: "+passDisp, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		shareRow = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			shareRow,
			kit.TintBar(t, style.Primary, 2,
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, detailLines...),
				component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
					kit.SecondaryBtn("share-copy", "Copy", style.Primary, func() {
						if curApp != nil && curApp.Clipboard().Write(data.ShareLink) == nil {
							if p.OnNotice != nil {
								p.OnNotice("Copied invite link")
							}
						} else if p.OnNotice != nil {
							p.OnNotice("Clipboard unavailable")
						}
					}),
					kit.SecondaryBtn("share-toggle", revealLbl, style.ToneAuto, func() {
						updateData(func(d *settingsData) { d.ShareReveal = !d.ShareReveal })
					}),
					kit.SecondaryBtn("share-dismiss", "Dismiss", style.ToneAuto, func() {
						updateData(func(d *settingsData) { d.ShareLink, d.ShareAddr, d.SharePass, d.ShareReveal = "", "", "", false })
					}),
				),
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
			if !shell.Paused {
				updateData(func(d *settingsData) { d.PauseConfirm = true })
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
				defer cancel()
				if _, err := svcs.Pause.Unpause(bg, &pausev1.UnpauseRequest{Everything: true}); err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				if p.OnNotice != nil {
					p.OnNotice("Resumed server activity")
				}
			}()
		}),
		false,
	)

	devDesc := "Prompt before a remote server uses this computer's mic, clipboard, or browser."
	switch devMode {
	case "off":
		devDesc = "Block remote servers from using this computer's mic, clipboard, or browser."
	case "always":
		devDesc = "Allow remote servers to use this computer's mic, clipboard, or browser without asking."
	}
	if shell.Local {
		devDesc += " Applies only to remote servers."
	}
	devRow := kit.SettingRow(
		t,
		"Device bridge",
		"",
		devDesc,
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
		kit.SectionHead(t, "Servers & remote", srvSub),
		kit.GroupCard(t, "Connect to a remote server", "Point this client at an icebath server on another computer", nil, hostRow, devRow),
		kit.GroupCard(t, "Server controls", "", nil, shareRow, pauseRow),
		ServerPanel(ServerPanelProps{Runtime: p.Runtime, HideWebClient: p.Embedded, OnNotice: p.OnNotice}),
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
	return []element.Node{ProfilesPanel(ProfilesPanelProps{
		Runtime:   p.Runtime,
		Profiles:  data.Profiles,
		NewName:   newProfName,
		OnNewName: setNewProfName,
		OnArchive: func(action ArchiveAction, target string) {
			updateData(func(d *settingsData) { d.ArchiveAct = action; d.ArchiveTgt = target })
		},
		OnReload: loadAll,
		OnNotice: p.OnNotice,
	})}
}

func renderBackupsSection(
	t style.Theme,
	p SettingsViewProps,
	data settingsData,
	updateData func(func(*settingsData)),
	loadAll func(),
) []element.Node {
	return []element.Node{BackupsPanel(BackupsPanelProps{
		Runtime: p.Runtime,
		Backups: data.Backups,
		OnArchive: func(action ArchiveAction, target string) {
			updateData(func(d *settingsData) { d.ArchiveAct = action; d.ArchiveTgt = target })
		},
		OnReload: loadAll,
		OnNotice: p.OnNotice,
	})}
}

func renderDoctorSection(
	t style.Theme,
	p SettingsViewProps,
	data settingsData,
	runDoctor func(repair bool, findingRef string, only []string),
	cancelDoctor func(),
	dismissFinding func(ref string, restore bool),
	doctorFilter string,
	setDoctorFilter func(string),
	doctorShowAll bool,
	setDoctorShowAll func(bool),
	doctorLive bool,
	setDoctorLive func(bool),
	doctorOffline bool,
	setDoctorOffline func(bool),
	updateData func(func(*settingsData)),
) []element.Node {
	isEmpty := !data.DoctorBusy && data.DoctorSum == nil && len(data.DoctorRows) == 0
	var headActs []element.Node
	if data.DoctorBusy {
		headActs = append(headActs, kit.SecondaryBtn("doctor-cancel", "Cancel", style.Danger, cancelDoctor))
	} else if !isEmpty {
		headActs = append(headActs, kit.PrimaryBtn("doctor-run", "Run doctor", style.Primary, func() { runDoctor(false, "", nil) }))
	}
	if data.DoctorSum != nil && data.DoctorSum.GetRepairable() > 0 && !data.DoctorBusy {
		headActs = append(headActs, kit.SecondaryBtn("doctor-repair", fmt.Sprintf("Repair all (%d)", data.DoctorSum.GetRepairable()), style.Warning, func() {
			updateData(func(d *settingsData) { d.DoctorRepairConfirm = "__all__" })
		}))
	}
	nodes := []element.Node{
		kit.SectionHead(t, "Doctor", "Merged server and local client diagnostics", headActs...),
	}

	optCard := kit.GroupCard(t, "Run options", "", nil,
		kit.SettingRow(t, "Include live checks", "", "Test live providers and external services (slower; may use small API requests).",
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "doc-opt-live", Disabled: data.DoctorBusy},
					Value: state.Bind(doctorLive, func(v bool) {
						setDoctorLive(v)
						if v && doctorOffline {
							setDoctorOffline(false)
						}
					}),
				},
			}), false),
		kit.SettingRow(t, "Offline only", "", "Skip checks that require network access.",
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "doc-opt-offline", Disabled: data.DoctorBusy},
					Value: state.Bind(doctorOffline, func(v bool) {
						setDoctorOffline(v)
						if v && doctorLive {
							setDoctorLive(false)
						}
					}),
				},
			}), false),
	)
	if optCard != nil {
		nodes = append(nodes, optCard)
	}

	doctorPanelNode := DoctorPanel(DoctorPanelProps{
		Runtime:     p.Runtime,
		IncludeLive: doctorLive,
		Busy:        data.DoctorBusy,
		OnToggleLive: func(v bool) {
			setDoctorLive(v)
			if v && doctorOffline {
				setDoctorOffline(false)
			}
		},
		OnRunCheck: func(name string) {
			runDoctor(false, "", []string{name})
		},
	})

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
	if len(data.DoctorLastRepairs) > 0 {
		var repLines []element.Node
		hasErr := false
		for _, rep := range data.DoctorLastRepairs {
			if rep == nil {
				continue
			}
			if rep.GetError() != "" {
				hasErr = true
				repLines = append(repLines, kit.StatusRow(t.Danger, t.Danger, "Repair failed ("+rep.GetRef()+"): "+rep.GetError()))
			} else if rep.GetSaid() != "" {
				repLines = append(repLines, kit.StatusRow(t.Success, t.Success, "Repaired ("+rep.GetRef()+"): "+rep.GetSaid()))
			}
		}
		if len(repLines) > 0 {
			tone := style.Primary
			if hasErr {
				tone = style.Warning
			}
			nodes = append(nodes, kit.TintPanel(t, tone, 2, 0, repLines...))
		}
	}

	if !data.DoctorBusy && data.DoctorSum == nil && len(data.DoctorRows) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "Ready to run diagnostics", "Inspect server health, credentials, dependencies, and local client configuration.",
			kit.PrimaryBtn("doctor-run", "Run doctor", style.Primary, func() { runDoctor(false, "", nil) }),
		))
		return append(nodes, doctorPanelNode)
	}

	if data.DoctorSum != nil {
		s := data.DoctorSum
		spans := []text.Span{
			{Text: kit.Plural(int(s.GetChecks()), "check", "checks"), Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}},
			{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
			{Text: fmt.Sprintf("%d good", s.GetGood()), Ink: style.Ink{FG: t.Success, Attrs: style.Bold}},
			{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
			{Text: kit.Plural(int(s.GetWarnings()), "warning", "warnings"), Ink: style.Ink{FG: t.Warning, Attrs: style.Bold}},
			{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
			{Text: kit.Plural(int(s.GetFailures()), "failure", "failures"), Ink: style.Ink{FG: t.Danger, Attrs: style.Bold}},
		}
		if s.GetNotes() > 0 {
			spans = append(spans,
				text.Span{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: kit.Plural(int(s.GetNotes()), "note", "notes"), Ink: style.Ink{FG: t.Primary, Attrs: style.Bold}},
			)
		}
		if s.GetRepaired() > 0 {
			spans = append(spans,
				text.Span{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: fmt.Sprintf("%d repaired", s.GetRepaired()), Ink: style.Ink{FG: t.Primary, Attrs: style.Bold}},
			)
		}
		if s.GetUnrepaired() > 0 {
			spans = append(spans,
				text.Span{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: fmt.Sprintf("%d unrepaired", s.GetUnrepaired()), Ink: style.Ink{FG: t.Danger, Attrs: style.Bold}},
			)
		}
		if s.GetDismissed() > 0 {
			spans = append(spans,
				text.Span{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: fmt.Sprintf("%d dismissed", s.GetDismissed()), Ink: style.Ink{FG: t.FGSecondary}},
			)
		}
		if skipped := int(s.GetChecks()) - int(s.GetGood()+s.GetWarnings()+s.GetFailures()+s.GetNotes()+s.GetDismissed()); skipped > 0 {
			spans = append(spans,
				text.Span{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: fmt.Sprintf("%d skipped", skipped), Ink: style.Ink{FG: t.FGSecondary}},
			)
		}
		if took := kit.FormatDurationShort(time.Duration(s.GetTook()) * time.Millisecond); took != "" {
			spans = append(spans,
				text.Span{Text: "  ·  ", Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: took, Ink: style.Ink{FG: t.FGSecondary}},
			)
		}
		nodes = append(nodes, kit.GroupCard(t, "", "", nil,
			component.RichText(component.Props{TextWrap: style.WrapWord}, spans...),
		))
		if fixes := s.GetFixes(); len(fixes) > 0 {
			var fixRows []element.Node
			for _, fx := range fixes {
				fixRows = append(fixRows, kit.StatusRow(t.Primary, t.FG, fx))
			}
			if card := kit.GroupCard(t, "Suggested fixes", kit.Plural(len(fixes), "step", "steps"), nil, fixRows...); card != nil {
				nodes = append(nodes, card)
			}
		}
	}

	nodes = append(nodes, kit.SegmentedBar("doctor-filter", []kit.SegmentOption{
		{ID: "doc-flt-all", Label: "All", Value: "all"},
		{ID: "doc-flt-fail", Label: "Failures", Value: "fail"},
		{ID: "doc-flt-warn", Label: "Warnings", Value: "warn"},
		{ID: "doc-flt-note", Label: "Notes", Value: "note"},
		{ID: "doc-flt-good", Label: "Good", Value: "good"},
		{ID: "doc-flt-dismissed", Label: "Dismissed", Value: "dismissed"},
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
		rank := 4
		hasFail, hasWarn, hasNote, hasGood, hasDismissed := false, false, false, false, false
		for _, f := range r.GetFindings() {
			if f.GetDismissed() {
				hasDismissed = true
				if rank > 3 {
					rank = 3
				}
				continue
			}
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
				hasNote = true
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
		case "note":
			if !hasNote {
				continue
			}
		case "good":
			if hasFail || hasWarn || !hasGood {
				continue
			}
		case "dismissed":
			if !hasDismissed {
				continue
			}
		}
		populated = append(populated, scoredRow{res: r, rank: rank})
	}
	sort.SliceStable(populated, func(i, j int) bool { return populated[i].rank < populated[j].rank })

	if len(populated) == 0 && !data.DoctorBusy {
		nodes = append(nodes, kit.EmptyState(t, "No findings match this filter", "Switch to All to see every diagnostic check.", nil))
		return append(nodes, doctorPanelNode)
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
			if doctorFilter == "dismissed" && !f.GetDismissed() {
				continue
			}
			if (doctorFilter == "fail" || doctorFilter == "warn" || doctorFilter == "note" || doctorFilter == "good") && f.GetDismissed() {
				continue
			}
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
				fActs = append(fActs, kit.SecondaryBtn("doc-rep-"+rref, "Repair", style.Primary, func() {
					updateData(func(d *settingsData) { d.DoctorRepairConfirm = rref })
				}))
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
		checkName := ""
		title := "Check"
		if chk := r.GetCheck(); chk != nil {
			checkName = chk.GetName()
			title = cmp.Or(chk.GetTitle(), checkName, "Check")
		}
		var headerRow element.Node = component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold})
		if checkName != "" && !data.DoctorBusy {
			cn := checkName
			headerRow = component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
				component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
				kit.PlainBtn("doc-rerun-"+cn, "Re-run", t.FGSecondary, false, func() { runDoctor(false, "", []string{cn}) }),
			)
		}
		findingRows = append(findingRows, component.Col(component.Props{Width: style.Full, Gap: 1},
			append([]element.Node{headerRow}, fNodes...)...,
		))
	}
	if card := kit.GroupCard(t, "Findings", fmt.Sprintf("%d shown", len(shown)), nil, findingRows...); card != nil {
		nodes = append(nodes, card)
	}
	if truncatedCount > 0 {
		nodes = append(nodes, kit.SecondaryBtn("doctor-show-all", fmt.Sprintf("Show all %s", kit.Plural(len(populated), "check", "checks")), style.ToneAuto, func() {
			setDoctorShowAll(true)
		}))
	}
	return append(nodes, doctorPanelNode)
}

func renderProgramsSection(t style.Theme, p SettingsViewProps, data settingsData, loadAll func()) []element.Node {
	return []element.Node{ProgramsPanel(ProgramsPanelProps{Runtime: p.Runtime, Programs: data.Programs, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice})}
}

func renderUpdatesSection(t style.Theme, p SettingsViewProps, data settingsData, loadAll func()) []element.Node {
	return []element.Node{UpdatesPanel(UpdatesPanelProps{Runtime: p.Runtime, Offer: data.UpdateOffer, OnNotice: p.OnNotice})}
}

func renderMigrateSection(t style.Theme, p SettingsViewProps, data settingsData, loadAll func()) []element.Node {
	return []element.Node{MigratePanel(MigratePanelProps{
		Runtime:  p.Runtime,
		Sources:  data.Sources,
		OnReload: loadAll,
		OnNotice: p.OnNotice,
	})}
}

func renderVoiceHardwareSection(t style.Theme, p SettingsViewProps, shell rt.ShellSnapshot, sessSnap rt.SessionSnapshot, data settingsData, voiceSnap rt.VoiceSnapshot, loadAll func()) []element.Node {
	var act element.Node
	if voiceSnap.Active {
		act = kit.SecondaryBtn("voice-stop-settings", "Stop voice", style.Danger, func() {
			_ = p.Runtime.Voice.Toggle(p.Runtime.Ctx(), p.Runtime.Client(), shell.Profile, sessSnap.SessionID)
		})
	} else {
		act = kit.PrimaryBtn("voice-start-settings", "Start hands-free voice", style.Primary, func() {
			if err := p.Runtime.Voice.Toggle(p.Runtime.Ctx(), p.Runtime.Client(), shell.Profile, sessSnap.SessionID); err != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			}
		})
	}
	statusHint := "Use Alt+V or the header microphone to toggle hands-free voice."
	if voiceSnap.WakeArmed {
		if voiceSnap.WakePhrase != "" {
			statusHint = fmt.Sprintf("Auto-detect armed for %q — or select the header microphone to talk.", voiceSnap.WakePhrase)
		} else {
			statusHint = "Wake-word auto-detect armed — or select the header microphone to talk."
		}
	} else if voiceSnap.HereRunning {
		statusHint = "Voice mode is active on this computer's audio devices."
	}
	return []element.Node{
		kit.SectionHead(t, "Voice", "Hands-free duplex audio, speech-to-text, text-to-speech, and wake word", act),
		kit.GroupCard(t, "Local audio hardware", "", nil,
			kit.ListRow(t, "Audio devices", kit.Plural(data.MicCount, "microphone", "microphones")+" · "+kit.Plural(data.SpkCount, "speaker", "speakers"), statusHint, nil),
		),
		VoicePanel(VoicePanelProps{Runtime: p.Runtime, InitialSection: p.Argument, NavSeq: p.NavSeq, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice, OnChanged: loadAll}),
	}
}
