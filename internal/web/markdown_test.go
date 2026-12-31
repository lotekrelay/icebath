package web

import (
	"strings"
	"testing"
)

// markdown mounts the renderer on a page that has nothing of its own. window.say sets the text and window.live whether more of it comes.
func markdown(t *testing.T, o options) *rig {
	t.Helper()
	o.Fixtures, o.Path = true, "board"
	r := open(t, o)
	r.Press("Escape")
	r.See("The board")
	r.Eval(`Promise.all([import('/webapp/js/core/dom.js'), import('/webapp/js/core/signal.js'), import('/webapp/js/ui/markdown.js')]).then(([d, s, m]) => {
		const text = s.signal(''), live = s.signal(false), box = document.createElement('div')
		box.id = 'md'
		box.style.cssText = 'position:fixed;inset:60px 0 0;overflow:auto;padding:16px;z-index:20;background:var(--panel)'
		document.body.append(box)
		window.opened = []
		d.mount(box, () => [m.markdown(text, { live: () => live.value, ...(window.shellOpens ? {} : { open: (to) => window.opened.push(to) }) })])
		window.say = (now, more = false) => { s.batch(() => { live.value = more; text.value = now }) }
		window.md = box.firstElementChild
	})`, nil)
	return r
}

func (r *rig) markdownSay(text string) {
	r.t.Helper()
	r.Eval("say("+quoted(text)+")", nil)
}

// markdownShape is what an element holds: the names of the elements with their text, and nothing of the buttons.
const markdownShape = `((e) => { const walk = (n) => n.nodeType === 3 ? n.data : n.matches('.code-end') ? '' : '<' + (n.className && n.localName !== 'a' ? n.localName + '.' + n.className.split(' ')[0] : n.localName) + '>' + [...n.childNodes].map(walk).join('') + '</>'; return [...e.childNodes].map(walk).join('') })(window.md)`

// TestMarkdownBlocks draws every kind of block and of what stands inside one.
func TestMarkdownBlocks(t *testing.T) {
	r := markdown(t, options{})
	for _, c := range []struct{ name, text, want string }{
		{"paragraphs", "One\ntwo\n\nThree", "<p>One<br></>two</><p>Three</>"},
		{"headings", "# First #\n### Third\nUnder\n===", "<div.hd>First</><div.hd>Third</><div.hd>Under</>"},
		{"emphasis", "*a* **b** ***c*** _d_ __e__ ~~f~~ snake_case_name 2 * 3 * 4 *a **b** c*", "<p><em>a</> <strong>b</> <em><strong>c</></> <em>d</> <strong>e</> <del>f</> snake_case_name 2 * 3 * 4 <em>a <strong>b</> c</></>"},
		{"code inside a line", "a `b *c*` and ``d ` e`` and `open", "<p>a <code>b *c*</> and <code>d ` e</> and `open</>"},
		{"backslashes", `\*a\* \[b\] c\d`, `<p>*a* [b] c\d</>`},
		{"a list in a list", "- a\n  - b\n  - c\n- d\n\n  more", "<ul><li><span.li-text>a</><ul><li><span.li-text>b</></><li><span.li-text>c</></></></><li><span.li-text>d</><p>more</></></>"},
		{"a numbered list", "3. a\n4. b", "<ol><li><span.li-text>a</></><li><span.li-text>b</></></>"},
		{"tasks", "- [x] a\n- [ ] b", "<ul><li.task><span.box-mark></><span.li-text>a</></><li.task><span.box-mark></><span.li-text>b</></></>"},
		{"a quote", "> a\n> - b\nstill\n\nout", "<blockquote><p>a</><ul><li><span.li-text>b<br></>still</></></></><p>out</>"},
		{"a rule", "a\n\n---\n\nb", "<p>a</><hr></><p>b</>"},
		{"a table", "| a | b |\n|---|--:|\n| `x\\|y` | **2** |\n| 3 |", "<div.md-table><table><thead><tr><th>a</><th.right>b</></></><tbody><tr><td><code>x|y</></><td.right><strong>2</></></><tr><td>3</><td.right></></></></></>"},
		{"code", "```\na <b>\n\n  c\n```\nd", "<div.codebox><pre.code><code>a <b>\n\n  c</></></><p>d</>"},
		{"code by its indent", "    a\n\n    b\n\nc", "<div.codebox><pre.code><code>a\n\nb</></></><p>c</>"},
		{"code in a list", "1. a\n   ```\n   b\n   ```\n2. c", "<ol><li><span.li-text>a</><div.codebox><pre.code><code>b</></></></><li><span.li-text>c</></></>"},
		{"links", "[a *b*](https://x.example/1 \"t\") <https://y.example> see https://z.example/a(b). and [n]\n\n[n]: https://n.example", "<p><a>a <em>b</></> <a>https://y.example</> see <a>https://z.example/a(b)</>. and <a>n</></>"},
		{"an image", "![A chart](https://x.example/c.png)", "<p><a>Image: A chart</></>"},
		{"HTML", "<b>a</b> <script>window.owned = 1</script>\n<img src=x onerror=\"window.owned = 1\">", "<p><b>a</b> <script>window.owned = 1</script><br></><img src=x onerror=\"window.owned = 1\"></>"},
		{"line ends of another system", "a\r\n\r\n- b\r\n", "<p>a</><ul><li><span.li-text>b</></></>"},
	} {
		r.markdownSay(c.text)
		var got string
		r.Eval(markdownShape, &got)
		if got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	r.markdownSay("```go\nfunc one() string { return \"s\" } // it\n```")
	r.Until("the colors of the code", `md.querySelector('.hl-k')?.innerText === 'func' && md.querySelector('.hl-s').innerText === '"s"' && md.querySelector('.hl-c').innerText === '// it'`)
	var owned bool
	r.Eval("!!window.owned", &owned)
	if owned {
		t.Error("HTML in the text ran.")
	}
	r.markdownSay("# The harbour\n\nIt is **14** feet deep, says [the chart](https://chart.example/1), with `buoy-1` at its mouth.\n\n## What fills it\n\n- the tide\n  - at noon\n  - at six\n- [x] rain\n- [ ] snow\n\n1. measure\n2. write down\n\n> A quote\n> of two lines\n\n| Place | Deep | About |\n| --- | ---: | :-: |\n| Mouth | 14 | *wide* |\n| Quay | 6 | `narrow` |\n\n```go\n// reconnect joins the old reader first.\nfunc (c *Client) reconnect(n int) error {\n\treturn c.dial(\"tcp\", n+1)\n}\n```\n\n---\n\nThe end.")
	r.Shot("markdown")
	r.Light(true)
	r.Shot("markdown-light")
}

// TestMarkdownLinks follows links the only way there is, and none to where no link may go.
func TestMarkdownLinks(t *testing.T) {
	r := markdown(t, options{})
	r.markdownSay("[one](https://good.example/a) [two](javascript:window.owned=1) [three](data:text/html,x) [four](file:///etc/passwd) [five](/webapp/settings) [six](JaVaScRiPt:alert(1)) [mail](mailto:a@good.example) https://bare.example [https://bank.example](https://evil.example/x)")
	var links []string
	r.Eval(`[...md.querySelectorAll('a')].map(a => a.innerText)`, &links)
	if got := strings.Join(links, " "); got != "one mail https://bare.example https://bank.example" {
		t.Errorf("The links are %s.", got)
	}
	var bare int
	r.Eval(`md.querySelectorAll('[href],[src],[onclick]').length`, &bare)
	if bare != 0 {
		t.Errorf("%d elements carry an address of the text.", bare)
	}
	r.See("(evil.example)")
	r.Eval(`md.querySelector('a').focus()`, nil)
	r.Press("Enter")
	r.Click("#md a:nth-of-type(2)")
	r.Until("both links", `opened.join(' ') === 'https://good.example/a mailto:a@good.example'`)
	r.Eval(`for (const e of md.querySelectorAll('p')) for (const x of [e, ...e.querySelectorAll('*')]) if (!x.closest('a')) x.click()`, nil)
	r.Until("nothing else to happen", `opened.length === 2 && !window.owned && location.pathname === '/webapp/board'`)

	// Without a way of its own a link opens the way the window opens every one: in a tab that knows nothing of this one.
	r.Eval(`document.getElementById('md').remove(); window.shellOpens = true; window.open = (...all) => { window.tab = all }`, nil)
	r.Eval(`Promise.all([import('/webapp/js/core/dom.js'), import('/webapp/js/ui/markdown.js')]).then(([d, m]) => { const box = document.createElement('div'); box.id = 'md2'; document.body.append(box); d.mount(box, () => m.markdown('[one](https://good.example/a)')); box.querySelector('a').click() })`, nil)
	r.Until("the tab", `tab.join(' ') === 'https://good.example/a _blank noopener,noreferrer'`)
}

// TestMarkdownHides writes out what hides in a text or turns its direction, and leaves the spaces and joiners of real languages alone.
func TestMarkdownHides(t *testing.T) {
	r := markdown(t, options{})
	for text, want := range map[string]string{
		"pay\u202eevil":                  `pay\u202eevil`,
		"a\u200bb \u2066c\u2069":         `a\u200bb \u2066c\u2069`,
		"bell\x07 and \x1b[31mred":       `bell\x07 and \x1b[31mred`,
		"`rm\u00a0-rf\u200b`":            `rm\u00a0-rf\u200b`,
		"```\nrm\u202e -rf\u00a0/\n```":  `rm\u202e -rf\u00a0/`,
		"10\u00a0km, 5\u202f%, 漢\u3000字": "10\u00a0km, 5\u202f%, 漢\u3000字",
		"می\u200cخواهم 👩\u200d🚀 ❤\ufe0f": "می\u200cخواهم 👩\u200d🚀 ❤\ufe0f",
		"[a\u202eb](https://x.example)":  `a\u202eb`,
		"![a\u202eb](https://x.example)": `Image: a\u202eb`,
	} {
		r.markdownSay(text)
		var got string
		r.Eval(`(md.querySelector('pre') ?? md.firstElementChild).textContent`, &got)
		if got != want {
			t.Errorf("%q shows as %q, not as %q.", text, got, want)
		}
	}
}

// TestMarkdownCopiesCode copies a block of code from its first to its last line.
func TestMarkdownCopiesCode(t *testing.T) {
	r := markdown(t, options{})
	r.Eval(`navigator.clipboard.writeText = (text) => { window.copied = text; return Promise.resolve() }`, nil)
	code := "func one() {\n" + strings.Repeat("\tcall(\"a\", 1) // again\n", 500) + "}"
	r.markdownSay("Before\n\n```go\n" + code + "\n```\n\nAfter")
	r.Eval(`md.querySelector('.codebox button').focus()`, nil)
	r.Press("Enter")
	r.Until("all of the code", "copied === "+quoted(code))
	r.Until("that it says so", `md.querySelector('.codebox button').innerText === 'Copied'`)
}

// TestMarkdownNarrow draws what is wide on a phone. It scrolls by itself and widens nothing.
func TestMarkdownNarrow(t *testing.T) {
	r := markdown(t, options{Phone: true})
	r.markdownSay("Look at " + strings.Repeat("averylongwordwithoutaspace", 20) + " and https://long.example/" + strings.Repeat("path/", 60) + "\n\n`" + strings.Repeat("code", 60) + "`\n\n```\n" + strings.Repeat("a long line of code ", 30) + "\n```\n\n| " + strings.Repeat("a wide head | ", 12) + "\n|" + strings.Repeat("---|", 12) + "\n| " + strings.Repeat("cell_without_a_break | ", 12) + "\n\n> - " + strings.Repeat("deep", 80))
	var wide []string
	r.Eval(`[...(document.documentElement.scrollWidth > innerWidth ? ['the page'] : []), ...(document.getElementById('md').scrollWidth > innerWidth ? ['the text'] : []), ...[...md.children].filter(e => e.getBoundingClientRect().right > innerWidth).map(e => e.className || e.localName)]`, &wide)
	if len(wide) > 0 {
		t.Errorf("Wider than a phone: %s.", strings.Join(wide, ", "))
	}
	r.Until("what is wide to scroll by itself", `['.md-table', 'pre'].every(s => { const e = md.querySelector(s); return e.scrollWidth > e.clientWidth && getComputedStyle(e).overflowX === 'auto' })`)
	r.Shot("markdown-narrow")
}

// TestMarkdownStreams writes a text piece by piece. What is drawn stays the same elements, with a selection in it, and nothing moves.
func TestMarkdownStreams(t *testing.T) {
	r := markdown(t, options{})
	text := "# Title\n\nThe first paragraph has **some** words.\n\n- one\n- two [link][l]\n\n```go\nfunc one() {\n\treturn\n}\n```\n\n| a | b |\n| - | - |\n| 1 | 2 |\n\nThe last paragraph goes on and on until it ends.\n\n[l]: https://later.example\n"
	var moved []string
	r.Eval(`(async () => {
		const text = `+quoted(text+strings.Repeat("\nAnother paragraph of it.\n", 40))+`, out = [], box = document.getElementById('md')
		let first, second, top, last
		for (let n = 1; n <= text.length; n += 3) {
			say(text.slice(0, n), true)
			if (!first && md.children.length > 2) {
				first = md.children[0]; second = md.children[1]
				getSelection().selectAllChildren(second)
				top = second.getBoundingClientRect().top
			}
			if (n > text.indexOf('The last') + 20 && !last) {
				last = [...md.children].find(e => e.innerText.startsWith('The last'))
				const range = document.createRange(); range.setStart(last.firstChild, 4); range.setEnd(last.firstChild, 8)
				window.held = range
			}
			if (first && (md.children[0] !== first || md.children[1] !== second || second.getBoundingClientRect().top !== top)) out.push('moved at ' + n)
			if (n % 60 === 1) await new Promise(requestAnimationFrame)
			if (md.querySelectorAll('.caret').length !== (md.children.length ? 1 : 0)) out.push('the caret at ' + n)
		}
		say(text, false)
		if (getSelection().toString().trim() !== 'The first paragraph has some words.') out.push('the selection is ' + getSelection())
		if (held.toString() !== 'last') out.push('a range in the text that was written is ' + held)
		if (box.scrollTop !== 0) out.push('it scrolled')
		if (md.querySelector('.caret')) out.push('the caret stays')
		if ([...md.querySelectorAll('a')].map(a => a.dataset.to).join() !== 'https://later.example/') out.push('the link that was named later')
		return out.slice(0, 8)
	})()`, &moved)
	if len(moved) > 0 {
		t.Errorf("While it was written:\n%s", strings.Join(moved, "\n"))
	}
	// Written at once it is the same.
	var streamed, whole string
	r.Eval(markdownShape, &streamed)
	r.markdownSay("")
	r.markdownSay(text + strings.Repeat("\nAnother paragraph of it.\n", 40))
	r.Eval(markdownShape, &whole)
	if streamed != whole {
		t.Errorf("Piece by piece it is\n%s\nand at once\n%s", streamed, whole)
	}
}

// TestMarkdownStaysQuick reads texts made to be slow to read.
func TestMarkdownStaysQuick(t *testing.T) {
	r := markdown(t, options{})
	for name, text := range map[string]string{
		"brackets": strings.Repeat("[", 100_000), "marks": strings.Repeat("*_", 50_000) + "x", "quotes": strings.Repeat("> ", 50_000), "ticks": "```" + strings.Repeat("a`", 50_000), "open marks": strings.Repeat("*a ", 40_000), "close marks": strings.Repeat("a* ", 40_000),
		"items": strings.Repeat("- ", 50_000), "bars": strings.Repeat("|", 50_000) + "\n" + strings.Repeat("-|", 50_000), "links": strings.Repeat("[a](", 20_000), "angles": strings.Repeat("<", 100_000), "waves": strings.Repeat("~", 100_000), "spaces": "# " + strings.Repeat(" ", 100_000) + "x", "mixed": strings.Repeat("*a_ ", 30_000),
		"blank lines": "- a\n" + strings.Repeat("\n", 100_000) + "  b", "named": strings.Repeat("[", 100_000) + "\n\n[a]: https://a.example/",
	} {
		var took float64
		r.Eval(`(() => { const t = performance.now(); say(`+quoted(text)+`); md.getBoundingClientRect(); return performance.now() - t })()`, &took)
		t.Logf("%s: %.0f ms", name, took)
		if took > 1500 {
			t.Errorf("%s take %.0f ms.", name, took)
		}
	}
}
