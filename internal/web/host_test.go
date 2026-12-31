package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/lotekrelay/icebath-server/v2/pkg/proc"
)

// neutral is what this computer is called for everything a test starts, and account what the account is called. Pictures and the text of pages show
// them, so they show nothing of the person whose computer it is.
const neutral, account = "workshop", "person"

// known are facts of this computer a page may show.
type known struct {
	Host, Account, FullName, Home string
	// No process can be told another processor or kernel, so these are covered in the page while a picture is taken.
	Processor, Kernel string
}

var (
	// real are the real ones. No test writes them anywhere.
	real known
	// renamed is whether this process and what it starts know the computer as neutral and the account as person.
	renamed bool
)

// realNames reads the facts of this computer, before anything is renamed.
func realNames() known {
	var k known
	k.Host, _ = os.Hostname()
	if me, err := user.Current(); err == nil {
		k.Account, k.FullName, k.Home = me.Username, me.Name, me.HomeDir
	}
	k.Processor = proc.ReadHost().CPUModel
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	k.Kernel = strings.TrimSpace(string(kernel))
	return k
}

type fact struct {
	real    string
	name    *regexp.Regexp
	neutral string
	// covered is whether a page may hold it, because it is covered before a picture.
	covered bool
}

// gap stands between two parts of a name that a page draws in elements or lines of their own. The sign \x01 is where one element ends.
const gap = `[\s\x01]`

// pattern finds a name in the text of a page: as it is, broken at a word or beside a sign, over several elements too, and cut with an ellipsis at its
// end, its start or in the middle. least is how much of it stands before a cut that still says something, and 0 is for a name that is never cut.
func pattern(name string, least int) string {
	parts := regexp.MustCompile(`[\p{L}\p{N}]+|\s+|[^\p{L}\p{N}\s]`).FindAllString(name, -1)
	var whole strings.Builder
	for i, part := range parts {
		switch {
		case strings.TrimSpace(part) == "":
			whole.WriteString(gap + "+")
			continue
		case i > 0 && strings.TrimSpace(parts[i-1]) != "":
			whole.WriteString(gap + "*")
		}
		whole.WriteString(regexp.QuoteMeta(part))
	}
	all := []string{whole.String()}
	letters := []rune(name)
	before := `(^|[^\p{L}\p{N}_])`
	if least == 0 {
		return "(?:" + before + "(?:" + all[0] + "))(?=END)"
	}
	var ends []string
	for n := 1; len(letters)-n >= 3; n++ {
		ends = append(ends, regexp.QuoteMeta(string(letters[n:])))
	}
	const cut = `(?:…|\.\.\.)`
	end := "(?:" + strings.Join(ends, "|") + ")"
	for n := len(letters) - 1; n >= least; n-- {
		all = append(all, regexp.QuoteMeta(string(letters[:n]))+cut+end+"?")
	}
	found := before + "(?:" + strings.Join(all, "|") + ")|(…|\\.\\.\\.)" + end
	return "(?:" + found + ")(?=END)"
}

// facts finds the real names as words of their own, written as they are, since a title may have the same letters with a capital. A name that is an
// ordinary word of the client, such as server, is left out: it gives nobody away.
var facts = sync.OnceValue(func() []fact {
	var client []byte
	_ = filepath.WalkDir("app", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.HasSuffix(path, ".js") {
			text, _ := os.ReadFile(path)
			client = append(client, text...)
		}
		return nil
	})
	var out []fact
	for _, f := range []struct {
		real, neutral string
		least         int
		covered       bool
	}{{real.Home, "/home/" + account, strings.LastIndex(real.Home, "/") + 2, false}, {real.Host, neutral, 0, false}, {real.FullName, "Person", 0, false}, {real.Account, account, 0, false}, {real.Processor, "A processor", 3, true}, {real.Kernel, "6.1", 3, true}} {
		if len(f.real) < 2 || f.real == f.neutral || f.real == "localhost" || f.real == "/root" {
			continue
		}
		name := regexp.MustCompile(strings.ReplaceAll(pattern(f.real, f.least), "(?=END)", `($|[^\p{L}\p{N}_])`))
		if !name.Match(client) {
			out = append(out, fact{f.real, name, f.neutral, f.covered})
		}
	}
	return out
})

// givesAway reports whether a text holds a real name of this computer or its account.
func givesAway(text string) bool {
	return slices.ContainsFunc(facts(), func(f fact) bool { return !f.covered && f.name.MatchString(text) })
}

// discreet is a text of a page for a log, without what it says about this computer.
func discreet(text string) string {
	for _, f := range facts() {
		// A cut has a group of its own for its sign, which stays. The last group is what follows the name.
		last := fmt.Sprintf("${%d}", f.name.NumSubexp())
		mark := ""
		if f.name.NumSubexp() == 3 {
			mark = "${2}"
		}
		text = f.name.ReplaceAllString(text, "${1}"+mark+f.neutral+last)
	}
	return text
}

// cover puts neutral words in the place of the processor and the kernel in the page, and returns what brings the real ones back. A name that is drawn in
// several elements is neutral in the first and gone from the others.
func (p *tab) cover() func() {
	var words [][2]string
	for _, f := range facts() {
		if f.covered {
			words = append(words, [2]string{strings.ReplaceAll(pattern(f.real, 3), "(?=END)", `(?=$|[^\p{L}\p{N}_])`), f.neutral})
		}
	}
	list, _ := json.Marshal(words)
	_ = p.eval(`(words => {
		const nodes = []
		for (const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT); walk.nextNode();) nodes.push(walk.currentNode)
		const was = nodes.map(n => n.data), now = [...was]
		for (const [name, neutral] of words) {
			const starts = []
			let all = ''
			for (const text of now) { starts.push(all.length); all += text + '\x01' }
			// From the last one to the first, so what comes before stays where it was found.
			for (const m of [...all.matchAll(new RegExp(name, 'gu'))].reverse()) {
				const from = m.index + (m[1] ?? m[2] ?? '').length, to = m.index + m[0].length
				for (let i = now.length - 1; i >= 0; i--) {
					const a = Math.max(from, starts[i]) - starts[i], b = Math.min(to, starts[i] + now[i].length) - starts[i]
					if (a < b) now[i] = now[i].slice(0, a) + (starts[i] <= from ? neutral : '') + now[i].slice(b)
				}
			}
		}
		window.covered = nodes.flatMap((n, i) => (now[i] === was[i] ? [] : [[n, was[i], now[i]]]))
		for (const [n, , text] of covered) n.data = text
	})(`+string(list)+`)`, nil)
	return func() {
		_ = p.eval(`(() => { for (const [node, was, text] of window.covered ?? []) if (node.data === text) node.data = was; delete window.covered })()`, nil)
	}
}

// drawn is everything a picture of the page could show as text, with what stands in fields.
const drawn = `[document.title, document.body?.innerText ?? '', ...[...document.querySelectorAll('input,textarea')].map(e => e.value + ' ' + e.placeholder)].join('\n')`

// TestNothingNamesThisComputer looks for the real names where the client shows some, and holds the check of the pictures to them.
func TestNothingNamesThisComputer(t *testing.T) {
	const how = " On Linux that takes a system that allows user namespaces. Elsewhere there is no way yet."
	if name, err := os.Hostname(); err != nil || name != neutral {
		t.Fatal("The tests know the real name of this computer." + how)
	}
	if me, err := user.Current(); err != nil || me.Username != account || me.HomeDir != "/home/"+account || me.Uid != strconv.Itoa(os.Getuid()) {
		t.Fatal("The tests know the real name of this account." + how)
	}
	r := open(t, options{Fixtures: true, Path: "board"})
	r.Until("the neutral name", `document.querySelector('.top .chip').innerText.includes('`+neutral+`')`)
	r.Reach(neutral)
	r.Press("Enter")
	r.See("Attached to this server")
	var page string
	if r.Eval(drawn, &page); givesAway(page) {
		t.Fatal("The page shows a real name of this computer.")
	}
	dir := t.TempDir()
	if err := r.picture(dir, "fine"); err != nil {
		t.Fatal(err)
	}
	for what, name := range map[string]string{"computer": real.Host, "account": real.Account, "person": real.FullName, "home folder": real.Home} {
		if name == "" || !givesAway("on "+name+", here") {
			continue
		}
		// A page that does show it gets no picture, and the text of it for a log has another name.
		r.Eval(`(document.getElementById('leak') ?? document.querySelector('.windows').appendChild(Object.assign(document.createElement('p'), { id: 'leak' }))).textContent = `+quoted("on "+name+", here"), nil)
		if err := r.picture(dir, "wrong"); err == nil {
			t.Errorf("A page with the real name of the %s got a picture.", what)
		}
		if _, err := os.Stat(filepath.Join(dir, "wrong.png")); err == nil {
			t.Error("The picture was written.")
		}
		if text := r.text(); givesAway(text) || !strings.Contains(text, ", here") {
			t.Errorf("The text of a page for a log holds the real name of the %s.", what)
		}
	}

	// The processor and the kernel are covered while the picture is taken, and are back after it, in every way a page draws them.
	if real.Processor == "" || real.Kernel == "" {
		t.Fatal("The processor or the kernel of this computer is not known, so this shows nothing.")
	}
	for i, name := range []string{real.Processor, real.Kernel, real.Home} {
		letters := []rune(name)
		half := len(letters) / 2
		for i > 0 && half > 0 && !strings.ContainsRune("/.-", letters[half]) {
			half--
		}
		for i == 0 && letters[half] != ' ' {
			half--
		}
		first, second := string(letters[:half]), strings.TrimSpace(string(letters[half:]))
		for how, parts := range map[string][]string{
			"in one piece": {name}, "in two elements": {first, second}, "cut at its end": {string(letters[:len(letters)-2]) + "…"}, "cut at its start": {"…" + string(letters[2:])},
			"cut in the middle": {string(letters[:max(half, len(letters)-4)]) + "…" + string(letters[len(letters)-3:])},
		} {
			list, _ := json.Marshal(parts)
			r.Eval(`(parts => {
				document.getElementById('leak')?.remove(); document.getElementById('machine')?.remove()
				const box = Object.assign(document.createElement('div'), { id: 'machine' })
				box.style.width = '60px'
				for (const text of parts) box.append(Object.assign(document.createElement('div'), { textContent: text }))
				document.querySelector('.windows').append('on ', box, ' here')
			})(`+string(list)+`)`, nil)
			holds := func(text string) bool {
				return slices.ContainsFunc(parts, func(part string) bool {
					return slices.ContainsFunc(strings.Split(part, "…"), func(word string) bool {
						return word != "" && !strings.Contains("/home/"+account, word) && strings.Contains(text, word)
					})
				})
			}
			if text := r.text(); holds(text) {
				t.Errorf("Fact %d %s: the text of a page for a log holds it.", i, how)
			}
			if name == real.Home {
				if err := r.picture(dir, "wrong"); err == nil {
					t.Errorf("The home folder %s got a picture.", how)
				}
				continue
			}
			var before, during, after string
			r.Eval(`document.getElementById('machine').textContent`, &before)
			back := r.cover()
			r.Eval(`document.getElementById('machine').textContent`, &during)
			back()
			r.Eval(`document.getElementById('machine').textContent`, &after)
			if holds(during) || during == "" {
				t.Errorf("Fact %d %s: it is not covered in a picture.", i, how)
			}
			if after != before {
				t.Errorf("Fact %d %s: it is not back after the picture.", i, how)
			}
		}
	}
}

// TestTheOtherNameGivesNoRights holds the process with the neutral name to what the person may do. It had the right to set that name, and a
// process that kept it would read and write what a test means to be out of reach.
func TestTheOtherNameGivesNoRights(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "closed")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "secret")
	if err := os.WriteFile(file, []byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(file); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("A file nobody may read was read: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	if err := os.WriteFile(filepath.Join(dir, "new"), nil, 0o600); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("A file was made in a folder nobody may write: %v", err)
	}
	if status, err := os.ReadFile("/proc/self/status"); err == nil && !strings.Contains(string(status), "CapEff:\t0000000000000000") {
		t.Error("The tests run with rights the person does not have.")
	}
}
