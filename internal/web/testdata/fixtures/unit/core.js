// Tests of the reactive core and the pieces under every page. The page sets document.title once they ran.
import { batch, computed, effect, onCleanup, onError, provide, inject, root, scope, signal } from '/webapp/js/core/signal.js'
import { choose, each, h, mount, when } from '/webapp/js/core/dom.js'
import { parseValue, writeValue, keyParts, entryKey } from '/webapp/js/settingsform/yaml.js'
import { diffLines } from '/webapp/js/ui/diff.js'
import { enumeration, message, service, fromBase64, toBase64 } from '/webapp/js/link/schema.js'
import { broken, did, judged } from '/webapp/js/link/outcome.js'
import { refusalOf, refused } from '/webapp/js/link/refusal.js'
import { address, parse } from '/webapp/js/core/router.js'
import { Source } from '/webapp/js/link/load.js'
import { show } from '/webapp/js/ui/parts.js'

// A browser without moveBefore has to keep the focus too.
if (location.search === '?old') { delete Element.prototype.moveBefore; delete DocumentFragment.prototype.moveBefore; delete Document.prototype.moveBefore }

const results = []
const eq = (got, want, what = '') => { const [a, b] = [JSON.stringify(got), JSON.stringify(want)]; if (a !== b) throw new Error(`${what} got ${a}, want ${b}`) }
const ok = (v, what) => { if (!v) throw new Error(what) }
async function test(name, f) {
  const box = document.createElement('div')
  document.body.append(box)
  try { await f(box); results.push({ name, ok: true }) } catch (error) { results.push({ name, ok: false, why: String(error.stack ?? error) }) }
  box.remove()
}

await test('what the person stopped is no failure, and what the server canceled is one', () => {
  eq([broken(refused(new DOMException('', 'AbortError'))).tone, broken(refusalOf({ code: 'canceled', message: 'The call was cancelled.' })).tone], ['note', 'bad'])
})
await test('what shows a read never sees it without a value', (box) => {
  const source = new Source(), seen = []
  mount(box, () => h('div', show(source, (now) => () => { seen.push(now().n); return now().n })))
  source.got({ n: 1 }); source.got({ n: 2 }); source.forget(); source.got({ n: 3 })
  eq([seen.includes(undefined), box.textContent, seen.at(-1)], [false, '3', 3])
})
await test('an effect runs once for a batch and never sees a mix', () => {
  const a = signal(1), b = signal(2), seen = []
  const sum = computed(() => a.value + b.value)
  root(() => effect(() => seen.push([a.value, sum.value])))
  batch(() => { a.value = 10; b.value = 20 })
  eq(seen, [[1, 3], [10, 30]])
})
await test('a computed runs only when read and only after a change', () => {
  let runs = 0
  const a = signal(1), c = computed(() => { runs++; return a.value % 2 })
  eq(runs, 0); c.value; c.value; eq(runs, 1)
  const seen = []
  root(() => effect(() => seen.push(c.value)))
  a.value = 3
  eq([runs, seen], [2, [1]], 'an unchanged result reaches nobody')
  a.value = 4
  eq(seen, [1, 0])
})
await test('a diamond runs its end once', () => {
  const a = signal(1); let runs = 0
  const l = computed(() => a.value + 1), r = computed(() => a.value + 2), end = computed(() => { runs++; return l.value + r.value })
  root(() => effect(() => end.value))
  a.value = 2
  eq([runs, end.value], [2, 7])
})
await test('dependencies follow what is read', () => {
  const on = signal(true), a = signal('a'), b = signal('b'), seen = []
  root(() => effect(() => seen.push(on.value ? a.value : b.value)))
  b.value = 'b2'; on.value = false; a.value = 'a2'; b.value = 'b3'
  eq(seen, ['a', 'b2', 'b3'])
  eq([a.readers.size, b.readers.size], [0, 1])
})
await test('cleanups run before the next run and at the end, newest first', () => {
  const a = signal(1), log = []
  root((end) => { effect(() => { const v = a.value; onCleanup(() => log.push(`first ${v}`)); onCleanup(() => log.push(`second ${v}`)) }); a.value = 2; end() })
  eq(log, ['second 1', 'first 1', 'second 2', 'first 2'])
  a.value = 3
  eq(log.length, 4)
})
await test('an effect inside an effect ends with it', () => {
  const a = signal(1), b = signal(1); let inner = 0
  root(() => effect(() => { a.value; effect(() => { b.value; inner++ }) }))
  a.value = 2; inner = 0; b.value = 2
  eq(inner, 1)
})
await test('what contains a part goes before the part', () => {
  const item = signal({ name: 'x' }), seen = []
  root(() => effect(() => { if (item.value) effect(() => seen.push(item.value.name)) }))
  item.value = null
  eq(seen, ['x'])
})
await test('an error in one effect stops neither the others nor the next run', () => {
  const heard = [], a = signal(1), seen = []
  onError((e) => heard.push(e.message))
  root(() => { effect(() => { if (a.value === 2) throw new Error('no') }); effect(() => seen.push(a.value)) })
  a.value = 2; a.value = 3
  onError((e) => console.error(e))
  eq([heard, seen], [['no'], [1, 2, 3]])
})
await test('an error in a computed reaches its reader and goes away', () => {
  const a = signal(1), c = computed(() => { if (a.value === 1) throw new Error('one'); return a.value })
  let said = ''
  try { c.value } catch (e) { said = e.message }
  a.value = 2
  eq([said, c.value], ['one', 2])
})
await test('effects that feed themselves are stopped', () => {
  const heard = [], a = signal(0)
  onError((e) => heard.push(e.message))
  root(() => effect(() => { a.value = a.value + 1 }))
  onError((e) => console.error(e))
  ok(heard[0]?.includes('keep changing'), 'no error was told')
  const b = signal(0); let runs = 0
  root(() => effect(() => { b.value; runs++ })); b.value = 1
  eq(runs, 2, 'other effects still run')
})
await test('context is found from the parts inside', () => {
  const seen = []
  root(() => { provide('k', 1); scope(() => { seen.push(inject('k')); provide('k', 2); effect(() => seen.push(inject('k'))) }); seen.push(inject('k'), inject('none')) })
  eq(seen, [1, 2, 1, null].map((x) => x ?? undefined))
})
await test('nothing is left of what ended', () => {
  const a = signal(0)
  for (let i = 0; i < 200; i++) root((end) => { const c = computed(() => a.value); effect(() => c.value); effect(() => a.value); end() })
  eq(a.readers.size, 0)
})
await test('a part of the page follows a signal and keeps its element', (box) => {
  const n = signal(1), kind = signal('a')
  mount(box, () => h('p.x', { class: () => kind.value, title: n, hidden: () => n.value > 5 }, 'n is ', n))
  const p = box.firstChild
  n.value = 2; kind.value = 'b c'
  eq([p.textContent, p.className, p.title, p.hidden], ['n is 2', 'x b c', '2', false])
  kind.value = ''; n.value = 6
  eq([p.className, p.hidden, box.firstChild === p], ['x', true, true])
})
await test('a taken-out page leaves no reader behind', (box) => {
  const n = signal(1), list = signal([{ id: 1 }, { id: 2 }])
  const out = mount(box, () => h('div', { class: () => `c${n.value}` }, () => n.value, each(list, (i) => i.id, (i) => h('b', () => i.value.id + n.value)), when(() => n.value > 0, () => h('i', n))))
  ok(n.readers.size > 3, 'it reads')
  out()
  eq([n.readers.size, list.readers.size, box.childNodes.length], [0, 0, 0])
})
await test('when makes its part again only when the condition turns', (box) => {
  const n = signal(1); let made = 0
  mount(box, () => h('div', when(() => n.value > 0, () => { made++; return h('input') }, () => 'none')))
  const field = box.querySelector('input')
  n.value = 2; n.value = 3
  eq([made, box.querySelector('input') === field], [1, true])
  n.value = 0; eq(box.textContent, 'none')
  n.value = 1; eq(made, 2)
})
await test('choose makes a part for each key', (box) => {
  const k = signal('a'), made = []
  mount(box, () => h('div', choose(() => k.value, (v) => { made.push(v); return h('b', v) })))
  k.value = 'a'; k.value = 'b'
  eq([made, box.textContent], [['a', 'b'], 'b'])
})

const row = (i) => h('li', { data: { id: i.peek().id } }, h('input'), () => i.value.text ?? '')
const ids = (box) => [...box.querySelectorAll('li')].map((l) => Number(l.dataset.id))
await test('a list reorders without making anything again', (box) => {
  const list = signal([1, 2, 3, 4, 5].map((id) => ({ id }))); let made = 0
  mount(box, () => h('ul', each(list, (i) => i.id, (i) => { made++; return row(i) }, () => h('em', 'nothing'))))
  const before = new Map([...box.querySelectorAll('li')].map((l) => [l.dataset.id, l]))
  const orders = [[5, 4, 3, 2, 1], [2, 1, 3, 5, 4], [3], [], [1, 9, 3, 8, 5], [8, 5, 3, 9, 1, 7], [7, 1, 9, 3, 5, 8]]
  for (const order of orders) {
    list.value = order.map((id) => ({ id }))
    eq(ids(box), order)
    eq(!!box.querySelector('em'), order.length === 0, 'the empty part')
  }
  list.value = [1, 2, 3, 4, 5].map((id) => ({ id })); made = 0
  for (let n = 0; n < 60; n++) {
    const order = [1, 2, 3, 4, 5].map((id) => [Math.random(), id]).sort((a, b) => a[0] - b[0]).map((x) => x[1])
    list.value = order.map((id) => ({ id })); eq(ids(box), order)
  }
  eq(made, 0, 'rows made during the reorders')
  ok(before.size === 5, '')
})
await test('the field with the focus keeps it, its caret and its text through every reorder', (box) => {
  const list = signal([1, 2, 3, 4, 5, 6].map((id) => ({ id, text: 'a' })))
  mount(box, () => h('ul', each(list, (i) => i.id, row)))
  const field = box.querySelector('li[data-id="3"] input')
  field.focus(); field.value = 'hello there'; field.setSelectionRange(2, 7)
  let blurred = 0
  field.addEventListener('blur', () => blurred++)
  for (let n = 0; n < 80; n++) {
    const order = [1, 2, 3, 4, 5, 6, 7].filter((id) => id === 3 || Math.random() > 0.3).map((id) => [Math.random(), id]).sort((a, b) => a[0] - b[0]).map((x) => x[1])
    list.value = order.map((id) => ({ id, text: `t${n}` }))
    eq(ids(box), order)
    ok(document.activeElement === field, `the focus went in round ${n}`)
    eq([field.value, field.selectionStart, field.selectionEnd], ['hello there', 2, 7])
  }
  eq(blurred, 0, 'the field was never left')
})
await test('an item changes in place', (box) => {
  const list = signal([{ id: 1, text: 'one' }])
  mount(box, () => h('ul', each(list, (i) => i.id, row)))
  const li = box.querySelector('li')
  list.value = [{ id: 1, text: 'two' }]
  eq([li.textContent, box.querySelector('li') === li], ['two', true])
})
await test('a row of several live parts moves and goes as a whole', (box) => {
  const list = signal([1, 2, 3]), more = signal(false)
  mount(box, () => h('div', each(list, (i) => i, (i) => [h('b', i.peek()), () => (more.value ? [h('i', 'x'), h('i', 'y')] : null)])))
  more.value = true
  eq(box.textContent, '1xy2xy3xy')
  list.value = [3, 1]; eq(box.textContent, '3xy1xy')
  more.value = false; eq(box.textContent, '31')
  list.value = []; eq(box.textContent, '')
})
await test('two items with one key are an error', (box) => {
  const heard = []; onError((e) => heard.push(e.message))
  mount(box, () => h('div', each(() => [1, 1], (i) => i, (i) => h('b', i.peek()))))
  onError((e) => console.error(e))
  ok(heard[0]?.includes('have the key 1'), 'no error')
})
await test('typing into a bound field keeps the caret, and a composition is left alone', (box) => {
  const text = signal('abc')
  mount(box, () => h('input', { value: text, oninput: (e) => { text.value = e.target.value } }))
  const field = box.firstChild
  field.focus(); field.setSelectionRange(1, 1)
  document.execCommand('insertText', false, 'X')
  eq([text.value, field.value, field.selectionStart], ['aXbc', 'aXbc', 2])
  text.value = 'aXbc'; eq(field.selectionStart, 2)
  field.dispatchEvent(new CompositionEvent('compositionstart', { bubbles: true }))
  text.value = 'other'; eq(field.value, 'aXbc')
  field.dispatchEvent(new CompositionEvent('compositionend', { bubbles: true }))
  text.value = 'done'; eq(field.value, 'done')
})
await test('writes in a listener reach the page together', (box) => {
  const a = signal(1), b = signal(1), seen = []
  mount(box, () => { effect(() => seen.push(a.value + b.value)); return h('button', { onclick: () => { a.value = 5; b.value = 5 } }) })
  box.firstChild.click()
  eq(seen, [2, 10])
})
await test('attributes come and go', (box) => {
  const v = signal('x')
  mount(box, () => h('div', { 'data-a': v, 'aria-label': v, style: { width: () => (v.value ? '10px' : null) } }))
  const el = box.firstChild
  eq([el.dataset.a, el.getAttribute('aria-label'), el.style.width], ['x', 'x', '10px'])
  v.value = ''
  eq([el.hasAttribute('aria-label'), el.style.width], [false, ''])
  v.value = null; eq(el.hasAttribute('data-a'), false)
})

await test('one-line YAML is read as the server means it', () => {
  eq(parseValue('[a, "b, c", \'d\'\'e\', 5, true, null, 1.5]'), ['a', 'b, c', "d'e", 5, true, null, 1.5])
  eq(parseValue('{a: {b: [1, 2], "x y": http://h:1/p}, c: , d: \'\'}'), { a: { b: [1, 2], 'x y': 'http://h:1/p' }, c: null, d: '' })
  eq(parseValue('"yes\\n\\u00e9\\x41"'), 'yes\né' + 'A')
  eq([parseValue('yes'), parseValue('90s'), parseValue('1e3'), parseValue(''), parseValue('${NAME}')], ['yes', '90s', 1000, null, '${NAME}'])
  let threw = 0
  for (const bad of ['[a', '{a: 1', '"a', '[a] b']) try { parseValue(bad) } catch { threw++ }
  eq(threw, 4)
})
await test('one-line YAML is written so it stays what it is', () => {
  eq(writeValue({ b: 'yes', a: ['50', 50, true, null] }), '{"a": ["50", 50, true, null], "b": "yes"}')
  for (const v of ['', 'a: b', '#x', "it's", 'line\nbreak', '\u2028', { 'a.b': { c: [] } }, []]) eq(parseValue(writeValue(v)), v)
  eq([entryKey('api', 'prod.eu', 'oauth.id'), keyParts('api.prod\\.eu.oauth')], ['api.prod\\.eu.oauth.id', ['api', 'prod.eu', 'oauth']])
})
await test('a difference has the lines that came and went', () => {
  eq(diffLines('a\nb\nc\n', 'a\nx\nc\nd\n').map((l) => l.kind + l.text), [' a', '-b', '+x', ' c', '+d'])
  eq(diffLines('', 'a').map((l) => l.kind + l.text), ['+a'])
})

const Kind = enumeration('t.Kind', { UNSPECIFIED: 'KIND_UNSPECIFIED', ONE: 'KIND_ONE' })
const Inner = message('t.Inner', () => [['name', 'string', '', 1]])
const All = message('t.All', () => [['text', 'string', '', 1], ['on', 'bool', '', 2], ['big', 'long', '', 3], ['raw', 'bytes', '', 4], ['at', 'time', 'maybe', 5], ['took', 'span', '', 6], ['kind', 'enum', '', 7, Kind], ['one', 'message', 'maybe', 8, Inner],
  ['many', 'message', 'list', 9, Inner], ['map', 'number', 'map', 10], ['maybe', 'string', 'maybe', 11], ['requestId', 'string', '', 12]])
await test('a message has every field', () => {
  const m = All.decode({})
  eq([m.text, m.on, m.big, m.raw.length, m.at, m.took, m.kind, m.one, m.many, m.map, m.maybe], ['', false, 0, 0, null, 0, 'KIND_UNSPECIFIED', null, [], {}, null])
  const full = All.decode({ big: '12', raw: 'AQI=', at: '2026-01-02T03:04:05Z', took: '1.5s', kind: 'KIND_ONE', one: { name: 'x' }, many: [{}], map: { a: 1 } })
  eq([full.big, [...full.raw], full.at.getTime(), full.took, full.kind, full.one.name, full.many[0].name, full.map.a], [12, [1, 2], 1767323045000, 1500, 'KIND_ONE', 'x', '', 1])
})
await test('a request is checked where it is made', () => {
  const S = service('t.S', { Do: ['unary', () => All, () => All, ['repeats']] })
  eq(S.Do({ text: 'a', big: 5, took: 90_000, at: new Date(0), raw: new Uint8Array([1]), many: [{ name: 'n' }], maybe: '' }).json, { text: 'a', big: '5', took: '90s', at: '1970-01-01T00:00:00.000Z', raw: 'AQ==', many: [{ name: 'n' }], maybe: '' })
  for (const bad of [{ nope: 1 }, { text: 5 }, { on: 'yes' }, { kind: 'KIND_TWO' }, { one: { nope: 1 } }]) { let threw = false; try { S.Do(bad) } catch { threw = true } ok(threw, JSON.stringify(bad)) }
  eq([S.Do({}).takes('requestId'), S.Do({ text: 'a' }).with({ on: true }).json], [true, { text: 'a', on: true }])
})
await test('the binary details of an error are read', () => {
  // { text: "hi", on: true, big: 300, one: { name: "x" }, many: [{ name: "a" }, {}] } and a field the client does not know.
  const bytes = new Uint8Array([10, 2, 104, 105, 16, 1, 24, 172, 2, 66, 3, 10, 1, 120, 74, 3, 10, 1, 97, 74, 0, 250, 1, 1, 9])
  const m = All.parse(bytes)
  eq([m.text, m.on, m.big, m.one.name, m.many.map((x) => x.name)], ['hi', true, 300, 'x', ['a', '']])
  let threw = false; try { All.parse(bytes.subarray(0, 3)) } catch { threw = true } ok(threw, 'cut bytes')
  eq([...fromBase64(toBase64(new Uint8Array(70000).fill(7)))].length, 70000)
})
await test('an answer that says it failed is never a success', () => {
  eq([judged({ ok: false }, () => did('fine')).tone, judged({ error: 'it broke' }, () => did()).said, judged({ warning: 'careful' }, () => did('fine')).tone], ['bad', 'it broke', 'warn'])
  eq([judged({ ok: false }, (a) => did(a.ok ? 'yes' : 'no')).said, judged({ ok: true, error: '' }, () => did('fine')).tone, judged({ failed: ['a'] }, () => did()).said], ['no', 'good', 'a'])
})
await test('an address and a place are the same thing', () => {
  const href = address('mcp', 'a/b c?', { tab: 'x&y', none: '' })
  eq(parse(href), { page: 'mcp', item: 'a/b c?', more: { tab: 'x&y' } })
})

window.results = results
document.title = 'ran'
