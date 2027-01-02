# icebath-web: Developer Guide for Places

Built-in browser client using native ES modules, CSS, and fonts with no package manager, bundler, or third-party dependencies. `web.go` embeds assets; the `icebath` binary passes them to the server, which serves them at `/webapp/` on its listener.

```
web.go                 Files(): exposes client assets as an fs.FS
internal/gen/          Generates js/gen from server descriptors and .proto comments
app/css/icebath.css    Base design system; parts.css adds app-level components using the same tokens
app/js/core/           Signals, DOM helpers, router, keybinds, focus management, storage
app/js/link/           Server transport layer; import from link/link.js or a specific helper
app/js/gen/            Generated RPC wrappers (do not edit; run go generate ./internal/web)
app/js/ui/             Shared UI components
app/js/shell/          App shell, place registry, navigation, page layout, arrival flow, pending prompts
app/js/settingsform/   Schema-driven settings renderer for all server setting kinds and pickers
app/js/voice/          Browser microphone, audio playback, wake-word integration
app/js/settings/       Reference place implementation
app/js/<place>/        Your place directory
```

## Adding a place in five steps

1. Create `app/js/<place>/place.js` exporting a `Place` object (`shell/registry.js`).
2. Import and register it in `app/js/places.js`.
3. Add `app/js/<place>` to `go:embed` in `web.go`.
4. Use page IDs from `owners` in `coverage_test.go` (matches terminal client so cross-links resolve).
5. Run `go test -tags goolm -run TestCoverage/<place> ./internal/web` to find uncovered RPCs. Add methods to `testdata/exclusions.txt` only if strictly programmatic or already delivered by an active stream.

**Styles and scoping:**
- Put place CSS in `app/css/<place>.css`, linked in `app/index.html` after `parts.css`.
- Wrap all rules in `@scope ([data-place='<place>']) { ... }` to prevent class collisions across places.
- Pages and overlays automatically carry `data-place`. Tag cross-place components explicitly: `h('div.account', { data: { place: 'models' } }, ...)` for inline fragments, `dialog(title, view, { place: 'models' })` for dialogs.

```js
import { mcpPage } from './mcp.js'

/** @type {import('../shell/registry.js').Place} */
export const toolbox = {
  id: 'toolbox', title: 'Toolbox', letter: 'b',            // g then b navigates here
  count: () => null,                                       // optional { n, need } badge; keep lightweight
  pages: [{
    id: 'mcp', title: 'MCP servers', aliases: ['connectors'],
    targets: ['mcp-events'],                               // server OPEN_VIEW targets (page id always included)
    areas: ['tools.mcp'],                                  // owned settings sections ('*' is Settings)
    services: ['icebath.plugins.mcp.v1.McpService'],       // services whose custom settings link here
    open: (argument, target) => ({ item: argument, more: { tab: target === 'mcp-events' ? 'events' : '' } }),
    count: () => null,
    view: mcpPage,
  }],
  editors: {},                                             // custom editors keyed by Setting.domain.domain: managedTable, managedValue
  sheets: {},                                              // shared sheets (signin, model) opened when actions require them
}
```

**`view(visit)` API and page flags:**
- Called once per profile session; page stays mounted in DOM with drafts and scroll position preserved across navigation.
- `visit.item`: path item after page ID (reactive `.value`).
- `visit.param('tab', 'tools')`: named query parameter (reactive `.value`).
- `visit.go(item)`: pushes a history entry so `Esc` navigates back.
- `visit.shown`: tracks whether the page is currently visible.
- `console: true`: set on exactly one page (main Chat conversation); item is active session ID, composer draft comes from `messageDraft(session)` in `shell/nav.js`.
- `widgets: true`: set on at most one page.

## Signals and elements

```js
import { computed, effect, signal } from '../core/signal.js'
import { choose, each, h, when } from '../core/dom.js'

const n = signal(0)
h('p.help', { hidden: () => n.value === 0 }, 'Waiting: ', () => n.value) // pass function or signal for reactivity
each(() => items.value, (i) => i.id, (i) => h('div', () => i.value.title), () => empty('Nothing here'))
when(() => n.value > 0, () => h('b', 'yes'))
choose(() => tab.value, (now) => (now === 'a' ? partA() : partB()))
```

- DOM elements are created once and updated in place (preserves input focus and caret position).
- Read signals inside reactive functions; reading `.value` directly evaluates only once.
- Never hard-code colors, pixel sizes, or `innerHTML`.
- CSP blocks inline scripts, `data:` URLs, and external origins.

## Profile switching

- Switching profiles recreates every page from scratch (page-local signals reset automatically).
- URL item clears on switch unless the page sets `everywhere: true` (items shared across profiles).
- Persist cross-profile state (e.g. unsent drafts) using `draft` from `core/store.js` with a profile-scoped key.

## Calling the server

`js/gen/<package>.js` exports one object per ConnectRPC service with one function per method. Calling a method returns a `Call` descriptor (does not send a request); pass it to one of the four transport primitives below.

```js
import { ProfileService } from '../gen/profile.js'
ProfileService.Rename({ old: 'work', new: 'home' }) // Call descriptor; camelCase fields, all optional
```

- Invalid or mistyped field names throw at runtime and fail `tsc -p jsconfig.json`.
- Responses populate all fields: strings, numbers, arrays, and maps are never `undefined`; omitted messages and optional scalars are `null`.
- Type decoding: timestamps -> `Date`, durations -> milliseconds, bytes -> `Uint8Array`, 64-bit integers -> numbers, enums -> string names (`Kind.TOGGLE`).
- Import services under their generated name and call as `XService.Method(` so `coverage_test.go` detects them statically.

### `load`: one-shot reads

```js
const list = load(() => SkillsService.List({}), { name: 'Skills', topics: ['skills'] })
show(list, (now) => h('p', () => `${now().skills.length} skills`), { what: 'Skills' })
```

- Auto-refetches on server restart, profile/language changes, reactive signal changes, and matching `topics` from `AgentService.Changes`.
- Returning `null` skips the request; `every: 5000` polls while the page is visible.
- `show` renders loading, error (with Retry), and ready states; unrendered read failures surface as notifications.

### `live`: server streams

```js
const stops = live(() => PauseService.Watch({})) // full snapshot per message
const jobs = live(() => ProcessService.Watch({}), listed({ mark: (m) => m.listed === true, item: (m) => m.started ?? m.moved ?? m.ended, id: (p) => p.id, gone: (m) => m.removed?.id }))
```

- Stream init, resume, and termination hooks (`start`, `take`, `mark`, `resume`, `restart`, `final`, `complete`) are defined in `FRONTEND_CONTRACT.md` §4.6.
- Use `signals({ opened, on })` for invalidation-only streams.
- Inactive page streams stay open 30s after navigating away, then close automatically.

### `act`: mutations

```js
const rename = act('Rename profile', (to) => ProfileService.Rename({ old: name, new: to }), (answer) => did(answer.name))
button({ title: 'Rename', run: () => { rename.run(to.value) } }, { action: rename })
outcome(rename)
```

- Result handler (3rd arg) is required because server errors often arrive inside response payloads. Return: `did(msg)`, `note(msg)`, `partly(msg, { detail })`, `failed(msg, { next, field })`, or `asks(question, changes)` (prompts user and retries with updated fields).
- Prefer server-supplied messages; unhandled `error`, `problem`, or `ok: false` fields are treated as failures.
- `confirm`: requires confirmation first; put the server's impact explanation in `text` and set `danger: true` for irreversible actions.
- Shell automatically handles consent prompts, missing sign-ins, and missing models.
- Bound to the triggering profile (including undo callback and post-`await` code). If the user switched profiles or pages mid-flight, outcomes appear as notifications and pending confirmations close without running.
- Check `stayed()` from `link/here.js` before mutating page state with an action result.
- Follow-up prompts open as a dialog if the user has not interacted elsewhere since clicking, or queue as a notification otherwise.

### `task`: finite streaming operations

```js
const install = task('Install language server', (server) => LspService.Install({ server }), {
  progress: (shown, m) => (m.out ? [...(shown ?? []), m.out] : shown),
  outcome: (m) => (m.exitCode === null ? null : m.exitCode ? failed('Installation failed.') : did()),
})
install.run('gopls'); install.progress.value; install.stop()
```

- Stream closing before `outcome` returns a result is treated as a failure.
- `send: (file) => parts(file, (chunk) => ({ chunk }))` for chunked uploads.
- Leaving the page cancels the stream unless `background: true` is set.
- Use `pipe` for bidirectional streams.

## Building pages with shared components

Standard master-detail layout (`Enter` runs primary action, buttons show shortcut keys, `?` opens shortcut list):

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

Keep forms open with user input intact until server acceptance; attach field errors via `failed(msg, { field: 'name' })` and `errorOf(add, 'name')`:

```js
const name = signal('')
const add = act('Create profile', () => ProfileService.Create({ name: name.peek() }), (a) => did(`Created profile ${a.profile?.name}.`))
dialog('New profile', (close) => h('div.confirm', form({ action: add, submit: 'Create', cancel: close, ready: () => !!name.value,
  run: async () => { if ((await add.run()).tone !== 'bad') close() } }, input({ label: 'Name', value: name, focus: true, error: errorOf(add, 'name') }))))
```

- **Layout and focus:**
  - `layout({ side, main, info, head })`: builds page frame; omitting `side` renders the place's navigation list automatically.
  - `[data-focus]`: initial focus target on page entry (first match wins, waiting for async content if needed).
  - Empty `browse` with `focus: true` focuses its empty-state primary button (`{ focus: true }`) or first interactive control.
  - Async primary panel above another focusable panel: put `data-focus` on its loading placeholder: `show(list, view, { loading: () => h('div', { 'data-focus': true }, skeleton()) })`.
- **Rendering and UI primitives:**
  - `markdown(text, { live, open })` (`ui/markdown.js`): safe untrusted text rendering (explicit link navigation, raw HTML escaped as text, hidden control characters revealed).
  - `codeLines(text, language)` (`ui/highlight.js`): syntax highlighting.
  - Additional `ui/` primitives: `table`, `tabs`, `segments`, `select`, `toggle`, `search`, `chart`, `diff`, `code`, `kv`, `facts`, `meter`, `menu`, `overlay`.
- **Keyboard, tables, and responsive:**
  - Arrow-key lists: `data-rows` on container, `data-row` with `tabindex: -1` on each item.
  - Inline table-row buttons are pointer-only: pass `{ inRow: true }` and expose an equivalent keyboard command (or `open` for `Enter`) on the row.
  - Narrow viewports automatically collapse secondary `pageHead` buttons into an **Actions** menu.

## Settings ownership

- **Rule:** Every server setting belongs to exactly one page (most specific claim wins).
- **Precedence:** setting key -> section -> merged section (`into`) -> parent sections (`parent`). Unclaimed settings stay on **All settings**.
- Claim sections in `areas` (or an individual key to override another page's section) and embed:
  ```js
  { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) } // inside tabs()
  ```
- `settingsForm` provides all field editors, search, undo, and `?setting=<key>` deep-linking. Pass `sections` to split a page's settings across multiple tabs.
- Links and search route to `?tab=settings&setting=<key>` unless the page provides a custom `setting(key)` handler.
- Ownership helpers: `homeOf(key)`, `settingsOf(page)`, `settingLink(key)`.
- `TestEverySettingHasOneHome` validates the full schema and fails if any setting is missing, duplicated, or claimed without being rendered.
- Never render a `settingRow` for another page's setting; link to it instead.
- First-run setup is not an owner (walks through settings in place). Command palette and search navigate to settings without modifying them.
- Custom settings (`Setting.custom`, feature-specific RPCs): register editors on `Place.editors` with `managedValue(call)` or `managedTable({ list, entries, save, named, remove, rename })` (see `settings/place.js`, `settings/voice.js`).

## Conversations

- `show(profile, id)` (`link/link.js`) subscribes to a conversation; `session.listen({ event, restart })` receives events from the start. Multiple views of the same session share one underlying stream.
- `writing(id).can` is `true`, `false`, or `undefined` until the server reports write authority.
- A terminal-launched browser shares write access while the terminal owns session lifecycle: when `writing(id).holder === 'launcher'`, do not offer to end, close, renew, or delete the session.
- Chat-app, scheduled, and subagent conversations are read-only and never held by a browser window.
- Single composer lives in Chat (`chat/compose`); other pages populate it via `openChat({ session, text })` (`shell/nav.js`).
- `waiting` holds pending user prompts rendered by `requestCard`. Re-render whenever `meaningOf(request)` changes so user approval matches reviewed content.
- Approval buttons stay disabled until the full request is visible (`judged` in `ui/seen.js`).
- `onWake(f)` (`voice/wake.js`) registers the wake-word handler (defaults to opening Chat).

## Tests

Headless Chromium driven via keyboard against an isolated live server, verifying state directly via RPC.

- Use `shown('.dh h2')` and `shownAll('.set')` to query only the visible page (visited pages stay mounted in DOM, so `document.querySelector` can match hidden pages).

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

- `Until`: waits for a DOM condition.
- `Shot`: writes screenshots to `ICEBATH_TEST_SHOTS`.
- Uncaught script errors and failed RPCs fail the test unless whitelisted via `Allow`.
- `newModel`: starts a scripted loopback model server.
- `options`: `Path`, `Light`, `Phone`, `Door`, `Launch`, `Prepare`, `Fixtures` (mounts `testdata/fixtures`).
- `look_test.go`: add new pages to `looked` to verify contrast, accessible labels, keyboard focusability, and horizontal overflow across dark, light, and mobile viewports.
- Use `scratch(t)` for temporary directories (never `/tmp`). Tests are hermetic: no host state, no external network calls, full cleanup on exit.

## Rules

- Pages must not call `fetch`, raw streams, polling timers for server state, or `link/call.js` directly.
- Never hard-code model names, providers, setting lists, or server-provided options; render titles and descriptions from the server.
- Unsolicited server updates must never steal focus or open dialogs; reserve `arrive` and `overlay` for explicit user actions.
- Do not override standard browser or text-input shortcuts (`useCommands` rejects reserved keys).
- Place `commands` are active whenever no modal or prompt overlays the page; `urgent` commands stay active over dialogs and prompts and are reserved exclusively for Safety's `Alt+.` emergency stop.
- Every status indicator (`st`) must include a text label; use red strictly for required user action, errors, and destructive actions.
- Loading, error, empty, and ended states must be visually distinct; empty lists should offer a primary creation action.
- Never prefill, display, or persist secrets in browser storage; store user drafts with `draft` and UI preferences with `choice`.

## Browser connection modes

- A terminal-launched browser inherits the terminal's local standing.
- A password-authenticated browser is treated as remote even on the same host: host-local operations (worktrees, build/test verification, language servers, local system controls) return a refusal.
- Display server refusals verbatim.
- Test local-standing pages with `open(t, options{Path: ...})`.
- Use `passwordWay({ actions })` (`shell/arrival.js`) for actions available only in password-authenticated sessions; pass `Door: true` to start a test on the sign-in screen.
