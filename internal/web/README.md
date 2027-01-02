# icebath-web: Developer Guide for Places

`icebath-web` is the built-in browser client. It uses standard ES modules, CSS, and fonts loaded directly by the browser with no package manager, bundler, or third-party dependencies. `web.go` embeds these assets, the `icebath` binary passes them to the server, and the server serves them at `/webapp/` on its listener.

```
web.go                 Files(): exposes the client assets as an fs.FS
internal/gen/          Generates js/gen from server descriptors and .proto comments
app/css/icebath.css    Base design system; parts.css adds app-level components using the same tokens
app/js/core/           Signals, DOM helpers, router, keybinds, focus management, storage
app/js/link/           Server transport layer; import from link/link.js or a specific helper
app/js/gen/            Generated RPC wrappers (do not edit manually; run go generate ./internal/web)
app/js/ui/             Shared UI components
app/js/shell/          App shell, place registry, navigation, page layout, arrival flow, and pending prompts
app/js/settingsform/   Schema-driven settings renderer covering all server setting kinds and pickers
app/js/voice/          Browser microphone, audio playback, and wake-word integration
app/js/settings/       Reference place implementation
app/js/<place>/        Your place directory
```

## Adding a place in five steps

1. Create `app/js/<place>/place.js` exporting a `Place` object (see `shell/registry.js`).
2. Import and register it in `app/js/places.js`.
3. Add `app/js/<place>` to the `go:embed` directive in `web.go`.
4. Use the page IDs listed under `owners` in `coverage_test.go`. They match the terminal client so cross-links resolve to your page.
5. Run `go test -tags goolm -run TestCoverage/<place> ./internal/web` to see which RPCs still need UI controls. Only add a method to `testdata/exclusions.txt` if it is strictly programmatic or already delivered by an active stream.

Place-specific styles go in `app/css/<place>.css`, linked in `app/index.html` after `parts.css`. Scope every rule inside `@scope ([data-place='<place>']) { ... }` so class names cannot collide across places. Each page and its overlays automatically carry `data-place`. When one place renders a component owned by another place, tag it explicitly: `h('div.account', { data: { place: 'models' } }, ...)` for inline fragments, or `dialog(title, view, { place: 'models' })` for dialogs.

```js
import { mcpPage } from './mcp.js'

/** @type {import('../shell/registry.js').Place} */
export const toolbox = {
  id: 'toolbox', title: 'Toolbox', letter: 'b',            // g then b navigates here
  count: () => null,                                       // optional { n, need } badge; keep it lightweight
  pages: [{
    id: 'mcp', title: 'MCP servers', aliases: ['connectors'],
    targets: ['mcp-events'],                               // server OPEN_VIEW targets (page id is always included)
    areas: ['tools.mcp'],                                  // settings sections owned by this page ('*' is Settings)
    services: ['icebath.plugins.mcp.v1.McpService'],       // services whose custom settings link here
    open: (argument, target) => ({ item: argument, more: { tab: target === 'mcp-events' ? 'events' : '' } }),
    count: () => null,
    view: mcpPage,
  }],
  editors: {},                                             // custom editors keyed by Setting.domain.domain: managedTable, managedValue
  sheets: {},                                              // shared sheets (signin, model) opened when actions require them
}
```

`view(visit)` is called once per profile session. The page stays mounted in the DOM with its drafts and scroll position while other pages are active. `visit.item` holds the path item after the page ID, and `visit.param('tab', 'tools')` holds a named query parameter. Both expose a reactive `.value` that UI controls can bind to directly. `visit.go(item)` pushes a history entry so `Esc` navigates back. `visit.shown` tracks whether the page is currently visible.

Exactly one page sets `console: true` (the main Chat conversation). Its item is the active session ID and its composer draft comes from `messageDraft(session)` in `shell/nav.js`. At most one page may set `widgets: true`.

## Signals and elements

```js
import { computed, effect, signal } from '../core/signal.js'
import { choose, each, h, when } from '../core/dom.js'

const n = signal(0)
h('p.help', { hidden: () => n.value === 0 }, 'Waiting: ', () => n.value)   // pass a function or signal to stay reactive
each(() => items.value, (i) => i.id, (i) => h('div', () => i.value.title), () => empty('Nothing here'))
when(() => n.value > 0, () => h('b', 'yes'))
choose(() => tab.value, (now) => (now === 'a' ? partA() : partB()))
```

DOM elements are created once and updated in place so inputs retain focus and caret position. Always read signals inside a reactive function; reading `.value` directly evaluates only once. Never hard-code colors, pixel sizes, or `innerHTML`. The Content Security Policy blocks inline scripts, `data:` URLs, and external origins.

## Profile switching

Switching profiles recreates every page from scratch, so page-local signals reset automatically without manual cleanup. The URL item is also cleared unless the page sets `everywhere: true` (for items shared across profiles). State that must survive profile switches (such as unsent drafts) should use `draft` from `core/store.js` with a profile-scoped key.

## Calling the server

`js/gen/<package>.js` exports one object per ConnectRPC service with a function for each method. **Calling a method function does not send a request**—it returns a call descriptor passed to one of the four transport primitives below.

```js
import { ProfileService } from '../gen/profile.js'
ProfileService.Rename({ old: 'work', new: 'home' })        // returns a Call descriptor; camelCase fields, all optional
```

Invalid or mistyped field names throw immediately at runtime and are caught by `tsc -p jsconfig.json`. Responses populate every field: strings, numbers, arrays, and maps are never `undefined`, while omitted messages and optional scalars are `null`. Timestamps decode to `Date`, durations to milliseconds, bytes to `Uint8Array`, 64-bit integers to numbers, and enums to their string names (`Kind.TOGGLE`). Always import a service under its generated name and invoke it as `XService.Method(` so `coverage_test.go` can detect it statically.

### `load`: one-shot reads

```js
const list = load(() => SkillsService.List({}), { name: 'Skills', topics: ['skills'] })
show(list, (now) => h('p', () => `${now().skills.length} skills`), { what: 'Skills' })
```

`load` automatically re-fetches on server restart, profile or language changes, reactive signal changes, and matching `topics` from `AgentService.Changes`. Returning `null` skips the request. `every: 5000` polls while the page is visible. `show` renders loading, error (with Retry), and ready states. Any read failure not rendered by the page is surfaced as a notification.

### `live`: server streams

```js
const stops = live(() => PauseService.Watch({}))                           // full snapshot per message
const jobs = live(() => ProcessService.Watch({}), listed({ mark: (m) => m.listed === true, item: (m) => m.started ?? m.moved ?? m.ended, id: (p) => p.id, gone: (m) => m.removed?.id }))
```

`FRONTEND_CONTRACT.md` §4.6 specifies how each stream initializes, resumes, and terminates (`start`, `take`, `mark`, `resume`, `restart`, `final`, `complete`). Use `signals({ opened, on })` for invalidation-only streams. Inactive page streams stay open for 30 seconds after navigating away, then close automatically.

### `act`: mutations

```js
const rename = act('Rename profile', (to) => ProfileService.Rename({ old: name, new: to }), (answer) => did(answer.name))
button({ title: 'Rename', run: () => { rename.run(to.value) } }, { action: rename })
outcome(rename)
```

The result handler (third argument) is required because many server failures are reported inside a response payload. Return `did(msg)`, `note(msg)`, `partly(msg, { detail })`, `failed(msg, { next, field })`, or `asks(question, changes)` to prompt the user and retry with updated fields. Prefer server-supplied messages. Any unhandled `error`, `problem`, or `ok: false` field is treated as a failure. Pass `confirm` to require confirmation first, putting the server's impact explanation in `text` and setting `danger: true` for irreversible actions. Consent prompts, missing sign-ins, and missing models are handled automatically by the shell.

Each action stays bound to the profile active when the user triggered it, including its undo callback and any code after `await`. If the user switched profiles or pages in the meantime, the outcome appears as a notification and any pending confirmation closes without running. Check `stayed()` from `link/here.js` before mutating page state with an action result. Follow-up prompts open as a dialog if the user has not interacted elsewhere since clicking, or queue as a notification otherwise.

### `task`: finite streaming operations

```js
const install = task('Install language server', (server) => LspService.Install({ server }), {
  progress: (shown, m) => (m.out ? [...(shown ?? []), m.out] : shown),
  outcome: (m) => (m.exitCode === null ? null : m.exitCode ? failed('Installation failed.') : did()),
})
install.run('gopls');  install.progress.value;  install.stop()
```

A stream that closes before `outcome` returns a result is treated as a failure. Use `send: (file) => parts(file, (chunk) => ({ chunk }))` for chunked uploads. Leaving the page cancels the stream unless `background: true` is set. Use `pipe` for bidirectional streams.

## Building pages with shared components

Standard master-detail layout with keyboard shortcuts (`Enter` runs the primary action, buttons display shortcut keys, and `?` opens the shortcut list):

```js
export function mcpPage(visit) {
  const list = load(() => McpService.List({}), { name: 'MCP servers' })
  const remove = act('Remove server', (name) => McpService.Remove({ name }), (a) => { list.reload(); return a.removed ? did() : note('Server was already removed.') }, {
    confirm: (name) => ({ title: `Remove ${name}?`, text: 'Its tools will also be removed.', yes: 'Remove', danger: true }) })
  const commands = (s) => [{ title: 'Remove', key: 'Delete', danger: true, run: () => { remove.run(s.name) } }]
  return layout({
    head: pageHead({ title: 'MCP servers', actions: button({ title: 'Add server', key: 'n', run: adding }, { kind: 'go' }) }),
    main: show(list, (now) => browse({
      label: 'MCP servers', items: () => now().servers, key: (s) => s.name, chosen: visit.item, focus: true, commands,
      row: (s) => [h('b', () => s().name), st(() => (s().error ? 'fail' : s().enabled ? 'ok' : 'off'), () => s().state)],
      detail: (s) => [h('div.dh', h('h2', () => s().name)), commandButtons(() => commands(s())), outcome(remove)],
      empty: () => empty('No MCP servers', 'Add an MCP server to give the agent more tools.', button({ title: 'Add server', run: adding })),
    }), { what: 'MCP servers' }),
  })
}
```

Keep forms open with user input intact until the server accepts the submission. Use `failed(msg, { field: 'name' })` to attach an error directly to a field:

```js
const name = signal('')
const add = act('Create profile', () => ProfileService.Create({ name: name.peek() }), (a) => did(`Created profile ${a.profile?.name}.`))
dialog('New profile', (close) => h('div.confirm', form({ action: add, submit: 'Create', cancel: close, ready: () => !!name.value,
  run: async () => { if ((await add.run()).tone !== 'bad') close() } }, input({ label: 'Name', value: name, focus: true, error: errorOf(add, 'name') }))))
```

`layout({ side, main, info, head })` builds the page frame; omitting `side` automatically renders the place's navigation list. `[data-focus]` marks the initial focus target on page entry (the first matching element wins, waiting for async content if needed). With `focus: true`, an empty `browse` focuses its empty-state primary button (`{ focus: true }`) or first interactive control. When a primary panel loads asynchronously above another focusable panel, place `data-focus` on its loading placeholder: `show(list, view, { loading: () => h('div', { 'data-focus': true }, skeleton()) })`.

`markdown(text, { live, open })` in `ui/markdown.js` safely renders untrusted agent or third-party text: links require explicit navigation, raw HTML is escaped as text, and hidden control characters are revealed. `codeLines(text, language)` in `ui/highlight.js` provides syntax highlighting. Additional primitives (`table`, `tabs`, `segments`, `select`, `toggle`, `search`, `chart`, `diff`, `code`, `kv`, `facts`, `meter`, `menu`, `overlay`) live in `ui/`.

Lists supporting arrow-key navigation use `data-rows` on the container and `data-row` with `tabindex: -1` on each item. Inline buttons inside table rows are pointer-only: pass `{ inRow: true }` and expose an equivalent keyboard command (or `open` for `Enter`) on the row itself. On narrow viewports, secondary `pageHead` buttons collapse automatically into an **Actions** menu.

## Settings ownership

**Every server setting belongs to exactly one page: the one with the most specific claim.** Precedence runs from the setting key itself, to its section, to the section it merges into (`into`), and up through parent sections (`parent`). Unclaimed settings stay on **All settings**. Claim sections in `areas` (or an individual key to override another page's section) and embed the shared form:

```js
{ value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) }     // inside tabs()
```

`settingsForm` provides all field editors, search, undo, and `?setting=<key>` deep-linking. Pass `sections` to split a page's settings across multiple tabs. Links and search route to `?tab=settings&setting=<key>` unless the page provides a custom `setting(key)` handler. `homeOf(key)`, `settingsOf(page)`, and `settingLink(key)` resolve ownership programmatically. `TestEverySettingHasOneHome` checks the full schema and fails if any setting is missing, duplicated, or claimed without being rendered. Never render a `settingRow` for a setting owned by another page—link to it instead. First-run setup is not an owner; it walks through settings in place. The command palette and search navigate to settings without modifying them.

Settings managed through feature-specific RPCs (`Setting.custom`) register custom editors on `Place.editors` using `managedValue(call)` or `managedTable({ list, entries, save, named, remove, rename })` (see `settings/place.js` and `settings/voice.js`).

## Conversations

`show(profile, id)` in `link/link.js` subscribes to a conversation, and `session.listen({ event, restart })` receives events from the start. Multiple views showing the same session share a single underlying stream. `writing(id).can` is `true`, `false`, or `undefined` until the server reports write authority. A browser launched from the terminal shares write access while the terminal owns the session lifecycle: when `writing(id).holder` is `'launcher'`, do not offer to end, close, renew, or delete the session. Chat-app, scheduled, and subagent conversations are read-only and never held by a browser window.

The client has a single composer in Chat (`chat/compose`); other pages populate it via `openChat({ session, text })` in `shell/nav.js`. `waiting` holds all pending user prompts, rendered by `requestCard`. Re-render a card whenever `meaningOf(request)` changes so the user's approval always matches what they actually reviewed. Approval buttons stay disabled until the full request is visible (`judged` in `ui/seen.js`). `onWake(f)` in `voice/wake.js` registers the wake-word handler (defaulting to opening Chat).

## Tests

Browser tests drive headless Chromium via keyboard against an isolated live server and verify state directly via RPC.

Use `shown('.dh h2')` and `shownAll('.set')` to query only the currently visible page; previously visited pages remain mounted in the DOM, so plain `document.querySelector` can match hidden pages.

```go
func TestRename(t *testing.T) {
	r := open(t, options{Path: "mcp"})
	r.See("MCP servers")
	r.Press("Escape")                                    // dismiss arrival banner
	r.Reach("Rename")                                    // Tab until focused to verify keyboard reachability
	r.Press("Enter")
	r.Type("docs")
	r.Press("Enter")
	r.Eventually("the new name", func() bool { return ask(r, client.List, &mcpv1.ListRequest{}).GetServers()[0].GetName() == "docs" })
	r.Shot("mcp")
}
```

`Until` waits for a DOM condition and `Shot` writes screenshots to `ICEBATH_TEST_SHOTS`. Any uncaught script error or failed RPC fails the test unless explicitly whitelisted with `Allow`. `newModel` starts a scripted loopback model server. `options` supports `Light`, `Phone`, `Door`, `Launch`, `Prepare`, and `Fixtures` (mounting `testdata/fixtures`). Add new pages to `looked` in `look_test.go` to verify contrast, accessible labels, keyboard focusability, and horizontal overflow across dark, light, and mobile viewports. Use `scratch(t)` for temporary directories—never `/tmp`. Every test runs hermetically with no host state, no external network calls, and full cleanup on exit.

## Rules

- Pages must not call `fetch`, raw streams, polling timers for server state, or `link/call.js` directly.
- Never hard-code model names, providers, setting lists, or server-provided options; render titles and descriptions from the server.
- Unsolicited server updates must never steal focus or open dialogs. Reserve `arrive` and `overlay` for explicit user actions.
- Do not override standard browser or text-input shortcuts (`useCommands` rejects reserved keys).
- A place's `commands` are active whenever no modal or prompt overlays the page. `urgent` commands stay active over dialogs and prompts—reserved exclusively for Safety's `Alt+.` emergency stop.
- Every status indicator (`st`) must include a text label. Use red strictly for required user action, errors, and destructive actions.
- Loading, error, empty, and ended states must be visually distinct, and empty lists should offer a primary creation action.
- Never prefill, display, or persist secrets in browser storage. Store user drafts with `draft` and UI preferences with `choice`.

## Browser connection modes

A browser opened from the terminal inherits the terminal's local standing. A browser authenticated with the server password is treated as a remote client even on the same host, so host-local operations (worktrees, build/test verification, language servers, and local system controls) return a refusal. Display server refusals verbatim and test local-standing pages with `open(t, options{Path: ...})`. Use `passwordWay({ actions })` from `shell/arrival.js` for actions available only in password-authenticated sessions, and pass `Door: true` to start a test on the sign-in screen.
