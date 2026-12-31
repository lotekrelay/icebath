# icebath-web: a guide for place authors

icebath-web is the complete browser client. It is standard JavaScript modules, CSS and fonts that a browser loads as they are: no package
manager, no bundler, no third-party code. `web.go` embeds them, the icebath program hands them to its server, and the server serves them under
`/webapp/` on its own listener.

```
web.go                 Files(): the client as an fs.FS
internal/gen/          the generator of js/gen, from the server's own descriptors and .proto comments
app/css/icebath.css    the design system. parts.css adds what the real app needs, in the same language
app/js/core/           signals, elements, router, keys, focus, storage
app/js/link/           the only code that talks to the server. Import from link/link.js or from the file you need
app/js/gen/            one function for each RPC. Never edit it: go generate ./internal/web
app/js/ui/             shared components
app/js/shell/          the window, the registry, going somewhere, the page's shape, the arrival, the requests that wait
app/js/settingsform/   the schema renderer: any sections of the server's settings, with every editor
app/js/voice/          this browser's microphone and speaker, and the wake word
app/js/settings/       the reference place. Copy its idioms
app/js/<place>/        yours
```

## Your place in five steps

1. Write `app/js/<place>/place.js`, which exports a `Place` (see `shell/registry.js`).
2. Add one import and one entry to `app/js/places.js`.
3. Add `app/js/<place>` to the `go:embed` line in `web.go`.
4. Take the page IDs from `owners` in `coverage_test.go`. They are the terminal client's, so its links land on your page.
5. `go test -tags goolm -run TestCoverage/<place> ./internal/web` lists the RPCs you still have to give a control. You are done when it
   passes. A line in `testdata/exclusions.txt` is only for a method that no person would use, or that a stream you follow delivers.

Styles of your own go into `app/css/<place>.css`, linked in `app/index.html` after `parts.css`. Every rule in it stands in
`@scope ([data-place='<place>']) { ... }`, so two places may use the same class name for different things. A page and every overlay opened from it
carry `data-place`. What a place draws for another one names its own: `h('div.account', { data: { place: 'models' } }, ...)` for a part of a page, and
`dialog(title, view, { place: 'models' })` for a dialog.

```js
import { mcpPage } from './mcp.js'

/** @type {import('../shell/registry.js').Place} */
export const toolbox = {
  id: 'toolbox', title: 'Toolbox', letter: 'b',            // g then b goes here
  count: () => null,                                       // { n, need } beside the name. Keep it cheap
  pages: [{
    id: 'mcp', title: 'MCP servers', aliases: ['connectors'],
    targets: ['mcp-events'],                               // the server's open-view targets. The ID is always one
    areas: ['tools.mcp'],                                  // the settings that are at home here. '*' is taken by Settings
    services: ['icebath.plugins.mcp.v1.McpService'],       // where a setting the feature manages itself links to
    open: (argument, target) => ({ item: argument, more: { tab: target === 'mcp-events' ? 'events' : '' } }),
    count: () => null,
    view: mcpPage,
  }],
  editors: {},                                             // editors by Setting.domain.domain: managedTable, managedValue
  sheets: {},                                              // signin or model: what the shell shows when an action needs one
}
```

`view(visit)` is called once. The page then stays, with its drafts and its scroll, while another one shows. `visit.item` is what the address
names after the page and `visit.param('tab', 'tools')` is a named part of it. Both have a `value` you read and write, and any control takes them
in place of a signal. `visit.go(item)` adds a step to the history, so Esc comes back. `visit.shown` says whether the page shows.

One page sets `console: true`: the conversation. Its item is the session, and it reads what was typed from `messageDraft(session)` of
`shell/nav.js`. One page may set `widgets: true`.

## Signals and elements

```js
import { computed, effect, signal } from '../core/signal.js'
import { choose, each, h, when } from '../core/dom.js'

const n = signal(0)
h('p.help', { hidden: () => n.value === 0 }, 'Waiting: ', () => n.value)   // a function or a signal stays live
each(() => items.value, (i) => i.id, (i) => h('div', () => i.value.title), () => empty('Nothing here'))
when(() => n.value > 0, () => h('b', 'yes'))
choose(() => tab.value, (now) => (now === 'a' ? partA() : partB()))
```

Elements are made once and then change in place, so a field keeps its focus and its caret. Read a signal inside a function, or it is read once.
Never write a color, a size or `innerHTML`. The content security policy refuses inline scripts, `data:` addresses and other origins.

## Another profile

When the window moves to another profile every page is made anew, so what your page holds in signals never needs clearing. The address loses its item too,
unless the page says `everywhere: true`: its items are the same in every profile. What has to outlive that, such as a draft, is kept with
`draft` of `core/store.js` under a name with the profile in it.

## Calling the server

`js/gen/<package>.js` has an object for each service with one function for each method. **Calling one sends nothing.** It describes a call, and
one of the four primitives takes it.

```js
import { ProfileService } from '../gen/profile.js'
ProfileService.Rename({ old: 'work', new: 'home' })        // a Call. Field names are camelCase, any may be left out
```

A field that does not exist or has the wrong type throws at once, and `tsc -p jsconfig.json` finds it before that. In an answer every field is
there: text, numbers, lists and maps are never undefined, and a message or an optional field the server left out is `null`. A time is a `Date`, a
duration a number of milliseconds, bytes a `Uint8Array`, a 64-bit number a number, and an enum value its name (`Kind.TOGGLE`). Import a
service under its own name and call it as `XService.Method(`, because the coverage test reads the source.

### load: read once

```js
const list = load(() => SkillsService.List({}), { name: 'The skills', topics: ['skills'] })
show(list, (now) => h('p', () => `${now().skills.length} skills`), { what: 'The skills' })
```

It reads again when the server restarts, when the profile or the language changes, when a signal it read changes, and when one of `topics`
(AgentService.Changes) does. `null` reads nothing. `every: 5000` reads again while the page shows. `show` draws loading, broken with a way to
try again, and ready. A read whose error no part of the page draws is told as a notice.

### live: follow a stream

```js
const stops = live(() => PauseService.Watch({}))                           // each message is the whole answer
const jobs = live(() => ProcessService.Watch({}), listed({ mark: (m) => m.listed === true, item: (m) => m.started ?? m.moved ?? m.ended, id: (p) => p.id, gone: (m) => m.removed?.id }))
```

Contract section 4.6 says how each stream starts, resumes and ends for good: `start`, `take`, `mark`, `resume`, `restart`, `final`, `complete`.
`signals({ opened, on })` is for a stream that only says something changed. A stream rests 30 seconds after its page stopped showing.

### act: change something

```js
const rename = act('Rename the profile', (to) => ProfileService.Rename({ old: name, new: to }), (answer) => did(answer.name))
button({ title: 'Rename', run: () => { rename.run(to.value) } }, { action: rename })
outcome(rename)
```

The third argument is required: the server reports many failures inside an answer. Return `did(said)`, `note(said)`, `partly(said, { detail })`,
`failed(said, { next, field })`, or `asks(question, changes)` to ask the person and send the call again. Use the server's words. An answer with a
filled `error`, `problem`, `ok: false` and the like that you did not read is shown as failed. `confirm` asks first: put what the server says about
the consequence in `text`, and `danger: true` for what cannot be undone. Consent, a missing sign-in and a missing model are handled for you.

An action belongs to the press that started it. It goes to the profile the window worked in then, however long it waits, and so does its undo and
what your code runs after `await`. When the window moved meanwhile, a notice says how it went, and an open question is closed with nothing done.
An outcome that writes the answer into what the page shows asks `stayed()` of `link/here.js` first. A question opens as a dialog while the person
has done nothing else since the press, and waits as a notice otherwise.

### task: run a stream to its end

```js
const install = task('Install it', (server) => LspService.Install({ server }), {
  progress: (shown, m) => (m.out ? [...(shown ?? []), m.out] : shown),
  outcome: (m) => (m.exitCode === null ? null : m.exitCode ? failed('Something still blocks it.') : did()),
})
install.run('gopls');  install.progress.value;  install.stop()
```

A stream that ends before `outcome` returned something is a failure. `send: (file) => parts(file, (chunk) => ({ chunk }))` sends a file.
Leaving the page stops it unless `background: true`. `pipe` is for a stream both sides send on.

## Pages from the shared parts

A list with the detail beside it. Enter runs the first command, the keys are on the buttons, and `?` shows them:

```js
export function mcpPage(visit) {
  const list = load(() => McpService.List({}), { name: 'The MCP servers' })
  const remove = act('Remove the server', (name) => McpService.Remove({ name }), (a) => { list.reload(); return a.removed ? did() : note('It was gone already.') }, {
    confirm: (name) => ({ title: `Remove ${name}?`, text: 'Its tools go with it.', yes: 'Remove', danger: true }) })
  const commands = (s) => [{ title: 'Remove', key: 'Delete', danger: true, run: () => { remove.run(s.name) } }]
  return layout({
    head: pageHead({ title: 'MCP servers', actions: button({ title: 'Add a server', key: 'n', run: adding }, { kind: 'go' }) }),
    main: show(list, (now) => browse({
      label: 'MCP servers', items: () => now().servers, key: (s) => s.name, chosen: visit.item, focus: true, commands,
      row: (s) => [h('b', () => s().name), st(() => (s().error ? 'fail' : s().enabled ? 'ok' : 'off'), () => s().state)],
      detail: (s) => [h('div.dh', h('h2', () => s().name)), commandButtons(() => commands(s())), outcome(remove)],
      empty: () => empty('No server yet', 'A server gives the agent more tools.', button({ title: 'Add a server', run: adding })),
    }), { what: 'The MCP servers' }),
  })
}
```

A form stays open with what was typed until the server took it. `failed(said, { field: 'name' })` puts the sentence on that field:

```js
const name = signal('')
const add = act('Create the profile', () => ProfileService.Create({ name: name.peek() }), (a) => did(`${a.profile?.name} is there.`))
dialog('New profile', (close) => h('div.confirm', form({ action: add, submit: 'Create it', cancel: close, ready: () => !!name.value,
  run: async () => { if ((await add.run()).tone !== 'bad') close() } }, input({ label: 'Name', value: name, focus: true, error: errorOf(add, 'name') }))))
```

`layout({ side, main, info, head })`: without `side` the column lists the place's pages. `[data-focus]` is where the focus lands on arrival, once.
The first one on the page counts, and it is waited for. With `focus: true` an empty `browse` gives the focus to its empty state: to the button
with `{ focus: true }`, else to the first control. A part that is still being read has no `[data-focus]` yet, so on a page with another one
further down put one around its loading lines: `show(list, view, { loading: () => h('div', { 'data-focus': true }, skeleton()) })`.
`markdown(text, { live, open })` of `ui/markdown.js` draws text of the agent or of somebody else: its links never leave by themselves, HTML shows as
text and hidden characters show. `codeLines(text, language)` of `ui/highlight.js` colors code.
`table`, `tabs`, `segments`, `select`, `toggle`, `search`, `chart`, `diff`, `code`, `kv`, `facts`, `meter`, `menu` and `overlay` are in `ui/`.
A list the arrows move in has `data-rows` on it and `data-row` with `tabindex: -1` on each row. A button in a row of a `table` is for the pointer:
give it `{ inRow: true }`, and give the row a command with a key, or `open` for Enter, that does the same. On a phone the small buttons of `pageHead`
go into its menu Actions by themselves.

## Settings on your page

**Every setting is shown by exactly one page: the one with the claim nearest to it.** From the setting outward that is its own key, its section, then
the section that one joins (`into`), or else the one it sits under (`parent`), step by step. What no page claims stays on All settings. So claim
sections in `areas`, or the key of a single setting to take it out of a section another page has, and show all that is yours:

```js
{ value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) }     // an entry of tabs()
```

It has every editor, a search and undo, and it opens the setting `?setting=<key>` names. `sections` narrows it to a part of what is yours, for a page
that shows its settings in several places. Links and the search lead to you, to `?tab=settings&setting=<key>` unless your page has `setting(key)`.
`homeOf(key)`, `settingsOf(page)` and `settingLink(key)` answer the rest. `TestEverySettingHasOneHome` goes over the whole schema and fails with
the key and the pages that show it, also when a page claims something and does not show it. Do not draw a `settingRow` for a setting of another page:
link to it. First-run setup is no home: it takes a person through settings where they stand. The palette and the search lead to a setting and never change it.

A setting your
feature manages with calls of its own (`Setting.custom`) gets its editor from `Place.editors`: `managedValue(call)` for one value and
`managedTable({ list, entries, save, named, remove, rename })` for a table. `settings/place.js` and `settings/voice.js` use both.

## Conversations

`show(profile, id)` of `link/link.js` follows a conversation the page shows, and `session.listen({ event, restart })` hears it from its start.
However many parts show one, there is one stream. `writing(id).can` is true, false, or undefined until the server said, by the
server's word alone. A browser opened from a terminal writes beside it, and the terminal keeps the conversation's life: when
`writing(id).holder` is `'launcher'`, do not offer to end, close, renew or delete it. No window writes in a conversation of a chat app, a schedule
or a subagent, and none holds it. The one message field of the client is that of the Chat place (`chat/compose`). Another place puts text into it
with `openChat({ session, text })` of `shell/nav.js`. `waiting` is everything that waits for the person, and
`requestCard` draws one: draw it anew when `meaningOf(request)` changes, because
what a person saw of a request counts for what it asked then. What lets something happen works once all of it was on screen (`judged` of `ui/seen.js`). `onWake(f)` of `voice/wake.js` sets what the wake word does. Until a place sets it, a conversation opens.

## Tests

A test drives headless Chromium by keyboard on a real server of its own and reads back what the server has:

In a page, `shown('.dh h2')` and `shownAll('.set')` look in the page that shows. The pages before it stay in the document, so `document.querySelector`
may find one of those.

```go
func TestRename(t *testing.T) {
	r := open(t, options{Path: "mcp"})
	r.See("MCP servers")
	r.Press("Escape")                                    // closes the arrival panel
	r.Reach("Rename")                                    // Tab until the focus is there, which proves it can be reached
	r.Press("Enter")
	r.Type("docs")
	r.Press("Enter")
	r.Eventually("the new name", func() bool { return ask(r, client.List, &mcpv1.ListRequest{}).GetServers()[0].GetName() == "docs" })
	r.Shot("mcp")
}
```

`Until` waits for a condition in the page, and `Shot` saves a picture to `ICEBATH_TEST_SHOTS`. A script error or a failed request fails the test
unless you `Allow` its words. `newModel` is a scripted model on loopback. `options` has `Light`, `Phone`, `Door`, `Launch`, `Prepare`, and
`Fixtures`, which puts the pages of `testdata/fixtures` in place of the client's. Add your pages to `looked` in `look_test.go`: they are then
checked in the dark, in the light and on a phone for text that is hard to read, controls without a name or out of the keyboard's reach, and
anything wider than the window. Use `scratch(t)` for a folder and never `/tmp`. A test starts with nothing of the person who runs it, reaches
nothing but this computer, and leaves nothing behind however it ends.

## Rules

- A page never uses `fetch`, a stream, a timer for the server, or `link/call.js`.
- Never hard-code a model, a provider, a list of settings or a list of choices the server can give. Show its titles and sentences.
- Nothing that arrives by itself moves the focus or opens a dialog. `arrive` and `overlay` are for what the person set off.
- No single key over a browser's or a field's own. `useCommands` refuses the known ones.
- A place's `commands` work on every page while nothing lies over it. Its `urgent` commands work over a dialog and a question too, which only
  Safety's emergency stop on Alt+. needs: nobody closes a question first to stop an agent, and no page gives that key to anything else.
- A mark (`st`) always has a word. Red is for what needs the person, what failed and what removes.
- Loading, broken, empty and ended look different, and an empty list offers what fills it.
- Secrets are never filled in, shown, or put into storage. What the person typed is kept with `draft`, a choice of theirs with `choice`.

## Two kinds of browser

A browser the terminal opened has the standing of the terminal's connection. One that signed in with the password is never on the server's
computer for the server, even when it is: worktrees, build and test, language servers and parts of System refuse it. Show the refusal as the
server says it, and test such a page with `open(t, options{Path: ...})`, which is a browser of the terminal. `passwordWay({ actions })` of
`shell/arrival.js` offers the way to what only the password allows. `Door: true` starts a test at the sign-in page.
