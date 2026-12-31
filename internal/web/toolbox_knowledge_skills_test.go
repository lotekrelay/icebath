package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1/curatorv1connect"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
)

const knowledgePage = `document.querySelector('.page:not([hidden])')`

// knowledgeSite is a web site on loopback that publishes skills the way the hub finds them on any site.
type knowledgeSite struct {
	URL    string
	mu     sync.Mutex
	skills map[string]string
}

func newKnowledgeSite(t *testing.T, skills map[string]string) *knowledgeSite {
	s := &knowledgeSite{skills: skills}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		rest, ok := strings.CutPrefix(r.URL.Path, "/.well-known/skills/")
		if ok && rest == "index.json" {
			var all []map[string]any
			for name := range s.skills {
				all = append(all, map[string]any{"name": name, "description": "Published on the test site.", "files": []string{"SKILL.md"}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"skills": all})
			return
		}
		if text, there := s.skills[strings.TrimSuffix(rest, "/SKILL.md")]; ok && there && strings.HasSuffix(rest, "/SKILL.md") {
			fmt.Fprint(w, text)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	s.URL = server.URL
	return s
}

func (s *knowledgeSite) publish(name, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.skills[name] = text
}

// at is the identifier a skill of the site has in the hub.
func (s *knowledgeSite) at(name string) string {
	return "well-known:" + s.URL + "/.well-known/skills/" + name
}

func knowledgeSkill(name, about, body string) string {
	return "---\nname: " + name + "\ndescription: " + about + "\n---\n\n" + body + "\n"
}

// knowledgeRefuses lets the page report that the server refused one method with one status, and nothing else.
func knowledgeRefuses(r *rig, status, method string) {
	r.Allow("status of " + status + " http://" + r.Address + "/" + method)
}

// knowledgeSet changes settings of the profile.
func knowledgeSet(r *rig, pairs ...string) {
	r.t.Helper()
	c := configv1connect.NewConfigServiceClient(r.Conn)
	for i := 0; i < len(pairs); i += 2 {
		ask(r, c.Set, &configv1.SetRequest{Key: pairs[i], Value: pairs[i+1], Consented: true})
	}
}

// knowledgeWrites puts skills into the profile's folder, the way a person does by hand, and has the curator look after them.
func knowledgeWrites(r *rig, skills map[string]string) {
	r.t.Helper()
	c := skillsv1connect.NewSkillsServiceClient(r.Conn)
	dir := ask(r, c.List, &skillsv1.ListRequest{}).GetSkillsDir()
	if strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(os.Getenv("HOME"), dir[2:])
	}
	for name, text := range skills {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "SKILL.md"), []byte(text), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
	ask(r, c.Reload, &skillsv1.ReloadRequest{})
	for name := range skills {
		ask(r, curatorv1connect.NewCuratorServiceClient(r.Conn).Adopt, &curatorv1.SkillRequest{Name: name})
	}
}

// knowledgeHas returns the skill called name as the server lists it, nil when there is none.
func knowledgeHas(r *rig, name string) *skillsv1.Skill {
	r.t.Helper()
	for _, s := range ask(r, skillsv1connect.NewSkillsServiceClient(r.Conn).List, &skillsv1.ListRequest{Surface: "webapp"}).GetSkills() {
		if s.GetName() == name {
			return s
		}
	}
	return nil
}

func knowledgeText(r *rig, name string) string {
	r.t.Helper()
	return ask(r, skillsv1connect.NewSkillsServiceClient(r.Conn).Show, &skillsv1.ShowRequest{Name: name}).GetContent()
}

// TestToolboxKnowledgeSkillFromASite installs a skill from a site on loopback with its scan and the person's word, reads it, turns it off here and
// everywhere, updates it when the site has a newer one, and uninstalls it.
func TestToolboxKnowledgeSkillFromASite(t *testing.T) {
	site := newKnowledgeSite(t, map[string]string{"release-notes": knowledgeSkill("release-notes", "Writes release notes from the changes since the last tag.", "# Release notes\n\nRead the log since the last tag. <b>Never</b> invent a change.")})
	r := open(t, options{Path: "skills", Prepare: func(r *rig) { knowledgeSet(r, "web.allow_private_urls", "true") }})
	r.Until("the skills", knowledgePage+`.querySelectorAll('.srv').length > 3`)
	r.Press("Escape")
	r.Shot("skills-list")

	// Nothing reaches the profile before the person says so, and closing the dialog drops what was downloaded.
	r.Press("n")
	r.Until("the field", `document.activeElement.closest('.dialog') && document.activeElement.matches('input')`)
	r.Type(site.at("release-notes"))
	r.Press("Enter")
	// The hub asks one registry after the other, and each that cannot be reached takes its time.
	r.Within(2*time.Minute, "the gate", `document.querySelector('.dialog .gate')`)
	r.Until("the focus on the answer", `document.activeElement.innerText.startsWith('Install it')`)
	r.Shot("skills-gate")
	if knowledgeHas(r, "release-notes") != nil {
		t.Fatal("The skill was installed before the person said so.")
	}
	r.Press("Escape")
	r.Until("the dialog gone", `!document.querySelector('.dialog')`)
	r.Press("n")
	r.Type(site.at("release-notes"))
	r.Press("Enter")
	r.Within(2*time.Minute, "the gate", `document.activeElement.closest('.gate')`)
	r.Press("Enter")
	r.Eventually("the skill", func() bool { return knowledgeHas(r, "release-notes") != nil })
	r.Until("the end", `document.activeElement.innerText === 'Close' && document.querySelector('.dialog').innerText.includes('It is installed') || document.querySelector('.dialog .hublog')`)
	r.Shot("skills-installed")
	r.Press("Escape")

	r.Visit("skills/release-notes")
	r.Until("its text", knowledgePage+`.querySelector('.reading > .written')?.innerText.includes('<b>Never</b> invent')`)
	r.Shot("skills-detail")
	r.Reach("release-notes")
	r.Press("o")
	r.Eventually("it off", func() bool { return !knowledgeHas(r, "release-notes").GetEnabled() })
	r.Until("the new state", knowledgePage+`.querySelector('.dh .st').innerText.trim() === 'Off'`)
	r.Press("o")
	r.Eventually("it on", func() bool { return knowledgeHas(r, "release-notes").GetEnabled() })
	r.Visit("skills/release-notes?part=where")
	r.Until("the apps", knowledgePage+`.querySelectorAll('.switchline .sw').length > 3`)
	r.Shot("skills-where")
	var here string
	r.Eval(knowledgePage+`.querySelectorAll('.switchline .sw')[2].getAttribute('aria-label')`, &here)
	r.Reach(here)
	r.Press("Space")
	r.Eventually("it off in one app", func() bool {
		s := knowledgeHas(r, "release-notes")
		return s.GetEnabled() && len(s.GetDisabledOn()) == 1
	})

	site.publish("release-notes", knowledgeSkill("release-notes", "Writes release notes from the changes since the last tag.", "# Release notes\n\nThe second edition."))
	r.Visit("skills?tab=sources")
	r.Until("the sources", knowledgePage+`.innerText.includes('From the hub')`)
	r.Reach("Look for updates")
	r.Press("Enter")
	r.Within(2*time.Minute, "the update", knowledgePage+`.innerText.includes('update there')`)
	r.Shot("skills-updates")
	r.Reach("Update")
	for r.Focused() != "Update" {
		r.Press("Tab")
	}
	r.Press("Enter")
	r.Eventually("the second edition", func() bool { return strings.Contains(knowledgeText(r, "release-notes"), "The second edition") })

	r.Visit("skills/release-notes?part=read")
	r.Until("it", knowledgePage+`.querySelector('.dh h2')?.innerText === 'release-notes'`)
	r.Reach("More for release-notes")
	r.Press("Enter")
	r.Until("the menu", `document.querySelector('.menu')`)
	r.Press("End")
	r.Until("the last entry", `document.activeElement.innerText === 'Uninstall it'`)
	r.Press("Enter")
	r.See("Uninstall release-notes?")
	// A skill that goes is never asked for again, so nothing says for a moment that it could not be read.
	r.Eval(`(() => { window.broke = 0; new MutationObserver(() => { if (document.querySelector('.broken, .stale .note')) window.broke++ }).observe(document.body, { childList: true, subtree: true }) })()`, nil)
	r.Reach("Uninstall")
	r.Press("Enter")
	r.Eventually("it gone", func() bool { return knowledgeHas(r, "release-notes") == nil })
	r.Until("another skill in its place", `![...`+knowledgePage+`.querySelectorAll('.srv')].some(e => e.innerText.includes('release-notes'))`)
	time.Sleep(time.Second)
	var broke int
	r.Eval(`window.broke`, &broke)
	if broke > 0 {
		t.Error("The page showed a broken read while the skill went.")
	}
}

// TestToolboxKnowledgeCurator previews and runs the curator against a scripted model whose edit waits for the person. The change is looked at,
// revised and approved, and then taken back.
func TestToolboxKnowledgeCurator(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "skills?tab=upkeep", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		knowledgeSet(r, "curator.consolidate", "true", "skills.write_approval", "true")
		knowledgeWrites(r, map[string]string{
			"tag-a-release": knowledgeSkill("tag-a-release", "Tags a release.", "# Tag a release\n\nTag from main."),
			"write-a-tag":   knowledgeSkill("write-a-tag", "Writes a tag.", "# Write a tag\n\nSign the tag."),
		})
	}})
	c := curatorv1connect.NewCuratorServiceClient(r.Conn)
	s := skillsv1connect.NewSkillsServiceClient(r.Conn)
	r.Until("the curator", knowledgePage+`.innerText.includes('It has not run yet')`)
	r.Press("Escape")
	r.Shot("skills-upkeep-empty")
	m.On("This is a preview", say{Text: "I would merge write-a-tag into tag-a-release."})
	r.Press("v")
	r.Eventually("the preview", func() bool {
		h := ask(r, c.State, &curatorv1.StateRequest{}).GetHistory()
		return len(h) == 1 && h[0].GetPreview()
	})
	r.Until("what it said", knowledgePage+`.innerText.includes('I would merge write-a-tag into tag-a-release.')`)
	r.Shot("skills-upkeep-preview")

	m.On("Skills you may merge", say{Tool: "skill_view", Args: map[string]any{"name": "tag-a-release"}},
		say{Tool: "skill_manage", Args: map[string]any{"operations": []any{map[string]any{"action": "patch", "name": "tag-a-release", "old_string": "Tag from main.", "new_string": "Tag from main, and sign the tag."}}}},
		say{Text: "I added the signing rule."})
	r.Press("r")
	r.Eventually("the run", func() bool { return len(ask(r, c.State, &curatorv1.StateRequest{}).GetHistory()) == 2 })
	r.Eventually("a change that waits", func() bool { return len(ask(r, s.Waiting, &skillsv1.WaitingRequest{}).GetWrites()) == 1 })
	r.Shot("skills-upkeep-run")

	r.Visit("skills?tab=waiting")
	r.Until("the difference", knowledgePage+`.querySelector('.diff .a')?.innerText.includes('sign the tag')`)
	r.Shot("skills-waiting")
	knowledgeRefuses(r, "400 (Bad Request)", "icebath.plugins.skills.v1.SkillsService/Revise")
	r.Press("e")
	r.Until("the operations", `document.activeElement.matches('.dialog textarea')`)
	r.Clear()
	r.Type(`not json`)
	r.Reach("Save the change")
	r.Press("Enter")
	r.Until("the refusal, with the text kept", `document.querySelector('.dialog .outcome.bad') && document.querySelector('.dialog textarea').value === 'not json'`)
	r.ReachBack("Operations")
	r.Clear()
	r.Type(`[{"action":"patch","name":"tag-a-release","old_string":"Tag from main.","new_string":"Tag from main, and always sign it."}]`)
	r.Reach("Save the change")
	r.Press("Enter")
	r.Until("the new difference", `!document.querySelector('.dialog') && `+knowledgePage+`.querySelector('.diff .a')?.innerText.includes('always sign it')`)
	if w := ask(r, s.Waiting, &skillsv1.WaitingRequest{}).GetWrites(); len(w) != 1 || !w[0].GetRevised() {
		t.Fatalf("The waiting change is %v.", w)
	}
	r.Press("a")
	r.Eventually("the text", func() bool { return strings.Contains(knowledgeText(r, "tag-a-release"), "always sign it") })
	r.Until("nothing left", knowledgePage+`.innerText.includes('Nothing waits for you')`)

	r.Visit("skills?tab=upkeep&see=changes")
	r.Until("the change", knowledgePage+`.querySelector('.grid tbody tr[data-row]')`)
	r.Shot("skills-changes")
	r.Reach("Take back")
	r.Press("Enter")
	r.See("Take this change back?")
	r.Press("Enter")
	r.Eventually("the text as it was", func() bool { return !strings.Contains(knowledgeText(r, "tag-a-release"), "always sign it") })
}
