// What a tool result holds, read from its typed fields: ToolResult and the object in ToolResult.data. The transcript shows a part of it and the
// reader all of it, so both read it here. Nothing is ever shown as raw JSON: a shape no rule knows becomes names with their values.

import { DiffLineKind, SavedKind, ToolViewKind } from '../../gen/tools.js'
import { number, span } from '../../ui/format.js'
import { languageOfFile } from '../../ui/highlight.js'

/** @typedef {import('../../gen/sessions.js').Message} Message */
/** @typedef {import('../../gen/sessions.js').ToolCall} ToolCall */
/** @typedef {import('../../gen/tools.js').ToolResult} ToolResult */
/** @typedef {import('../../ui/parts.js').Mark} Mark */
/** @typedef {{ name: string, value: string, rows: Fact[] }} Fact */
/** One entry of a list, such as a match of a search. @typedef {{ mark: Mark, name: string, about: string, text: string, link: string }} Item */
/** An image, a video or a recording: its bytes, or the file that has them. saved says that ToolService.Saved reads the file.
 * @typedef {{ name: string, type: string, data: Uint8Array | null, path: string, saved: boolean }} Medium */
/** @typedef {{ id: string, content: string, status: string, parent: string }} Task */
/**
 * @typedef {object} Content
 * @property {string} status The few words at the end of the row.
 * @property {[number, number] | null} changed The lines that came and went.
 * @property {boolean} failed
 * @property {string} fault Why it failed, in the server's words.
 * @property {string} text Its lines.
 * @property {boolean} terminal The lines may carry colors, and the last ones matter most.
 * @property {boolean} prose The text is Markdown.
 * @property {string} language The language of source code, empty for plain text.
 * @property {number} first The number of the first line, 0 when lines have none.
 * @property {import('../../gen/tools.js').DiffLine[]} diff
 * @property {Item[]} items
 * @property {Fact[]} facts
 * @property {Task[]} tasks
 * @property {{ question: string, answer: string, status: string }[]} answers
 * @property {Medium[]} media
 * @property {string[]} notes What the server says about it.
 */

/** @returns {Content} */
const nothing = () => ({ status: '', changed: null, failed: false, fault: '', text: '', terminal: false, prose: false, language: '', first: 0, diff: [], items: [], facts: [], tasks: [], answers: [], media: [], notes: [] })

/** @param {any} v @param {string} name */
const str = (v, name) => (v && typeof v === 'object' && typeof v[name] === 'string' ? v[name] : '')
/** @param {any} v @param {string} name */
const num = (v, name) => (v && typeof v === 'object' && typeof v[name] === 'number' ? v[name] : 0)
/** @param {any} v @param {string} name @returns {any[]} */
const list = (v, name) => (v && typeof v === 'object' && Array.isArray(v[name]) ? v[name] : [])
/** @param {string} text */
const lines = (text) => (text ? text.split('\n').length : 0)
/** @param {number} n @param {string} one @param {string} [more] */
export const plural = (n, one, more = `${one}s`) => `${number(n)} ${n === 1 ? one : more}`
/** The beginning of a Markdown text as words on one line. @param {string} text */
export const onOneLine = (text) => text.slice(0, 2000).replace(/^[ \t]*(?:```|~~~).*$/gm, '').replace(/^[ \t]*\|?[ \t:|-]*-[ \t:|-]*$/gm, '').replace(/^[ \t]*\|(.*)$/gm, (_, row) => row.replace(/\|/g, ' ')).replace(/^[ \t]*(?:#+|[-*>])[ \t]+/gm, '').replace(/\*\*|__|`/g, '').replace(/\s+/g, ' ').trim()
/** The name of a field, such as status_code or retryAfter, in words. @param {string} name */
export const worded = (name) => { const s = name.replace(/([a-z])([A-Z])/g, (_, a, b) => `${a} ${b.toLowerCase()}`).replace(/[_.-]+/g, ' ').trim(); return s.charAt(0).toUpperCase() + s.slice(1) }
/** @param {string} status */
const plainWords = (status) => status.replace(/_/g, ' ')

/** Reads a JSON object or list, null for any other text. @param {string} text @returns {any} */
export function parsed(text) {
  if (!/^\s*(?:\{\s*["}]|\[\s*[{["\]])/.test(text)) return null
  try { return JSON.parse(text) } catch { return null }
}

/** A path from the folder the conversation works in. @param {string} path @param {string} dir */
export const short = (path, dir) => (dir && path.startsWith(dir.replace(/[/\\]*$/, '/')) ? path.slice(dir.replace(/[/\\]*$/, '/').length) : path)

/** The first label of a call. @param {ToolCall | null | undefined} call */
export const labelOf = (call) => call?.labels[0] ?? null

/** The kind of a result, from the result or else from the label of its call. @param {ToolCall | null} call @param {Message | null} m */
export function kindOf(call, m) {
  const kind = m?.result?.kind
  return kind && kind !== ToolViewKind.UNSPECIFIED ? kind : labelOf(call)?.viewKind ?? ToolViewKind.UNSPECIFIED
}

/** Reads a tool result. dir is the folder the conversation works in. @param {ToolCall | null} call @param {Message} m @param {string} dir @returns {Content} */
export function contentOf(call, m, dir) {
  const d = nothing(), r = m.result
  const raw = r?.text || m.text, whole = r?.data ?? null, data = whole ?? (r?.cut || m.truncated ? null : parsed(raw))
  if (m.failed) { d.failed = true; d.fault = r?.error || str(data, 'error') }
  if (r?.repeats) { d.status = 'same as before'; return d }
  const kind = kindOf(call, m)
  switch (kind) {
    case ToolViewKind.DIFF: diff(d, r, data, m.shown); break
    case ToolViewKind.TERMINAL: terminal(d, m, data, raw); break
    case ToolViewKind.CONTENT_BLOCKS: blocks(d, r); break
    case ToolViewKind.MEDIA_IMAGE: case ToolViewKind.MEDIA_VIDEO: media(d, m, data, raw, kind === ToolViewKind.MEDIA_VIDEO ? 'video/*' : 'image/*'); break
    case ToolViewKind.TASK_LIST: d.tasks = list(data, 'todos').map((t) => ({ id: str(t, 'id'), content: str(t, 'content'), status: str(t, 'status'), parent: str(t, 'parent') })); if (d.tasks.length) d.status = doneOf(d.tasks); break
    case ToolViewKind.SEARCH_RESULTS: found(d, data, dir); break
    case ToolViewKind.CONNECTIONS: connections(d, data); break
    case ToolViewKind.DELEGATION: delegated(d, r?.delegation ?? null); break
    case ToolViewKind.CLARIFY:
      d.answers = list(data, 'responses').map((a) => ({ question: str(a, 'question'), answer: inline(a?.user_response), status: plainWords(str(a, 'status') || 'no answer') }))
      if (d.answers.length) d.status = plural(d.answers.length, 'question')
      say(d, data, 'notice')
      break
    case ToolViewKind.FILE_READ: read(d, call, data); break
  }
  // A result of no known shape, or of a tool that says nothing about it, still reads as words.
  const known = d.text || d.diff.length || d.items.length || d.facts.length || d.tasks.length || d.answers.length || d.media.length || d.status
  if (!known && !r?.cut) {
    if (data !== null && typeof data === 'object') { if (!d.fault || kind === ToolViewKind.UNSPECIFIED) d.facts = facts(data, d.fault) } else if (raw.trim() !== d.fault.trim() && !(m.truncated && /^\s*[{[]/.test(raw))) d.text = raw.trimEnd()
  }
  if (r?.notes) d.notes.push(r.notes.trim())
  if (!d.status && !d.changed && d.text) d.status = plural(lines(d.text), 'line')
  if (m.effectDisposition === 'unknown') d.notes.push('It was cut off, so part of it may have happened.')
  if (m.effectDisposition === 'none') d.notes.push('It did not run.')
  if (m.unreadExcerpt) d.notes.push('The agent keeps only an excerpt of this.')
  for (const f of r?.saved ?? []) if (f.kind === SavedKind.MEDIA && !d.media.some((x) => x.path === f.path)) d.media.push({ name: base(f.path), type: '', data: null, path: f.path, saved: true })
  if (d.failed && !d.fault && !d.text && !d.facts.length && !d.notes.length) d.fault = 'It failed without a reason.'
  return d
}

/** @param {string} path */
export const base = (path) => path.split(/[/\\]/).at(-1) || path

/** Adds the sentences of fields to the notes. @param {Content} d @param {any} data @param {...string} names */
function say(d, data, ...names) {
  for (const name of names) { const words = str(data, name).trim(); if (words && words !== d.fault && !d.notes.includes(words)) d.notes.push(words) }
}

/** The lines of a unified diff, for a result that carries it as text. @param {string} text @returns {import('../../gen/tools.js').DiffLine[]} */
function linesOf(text) {
  // A hunk says how many lines of each side it has, so a removed line that looks like the head of a file is told from one.
  let old = 0, now = 0
  return text.trimEnd().split('\n').map((line) => {
    const hunk = /^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@/.exec(line)
    if (hunk && old <= 0 && now <= 0) { old = Number(hunk[1] ?? 1); now = Number(hunk[2] ?? 1); return { kind: DiffLineKind.HUNK, text: line } }
    if (line.startsWith('\\')) return { kind: DiffLineKind.NOTE, text: line }
    if (old <= 0 && now <= 0) return { kind: DiffLineKind.HEADER, text: line }
    if (line.startsWith('+')) { now--; return { kind: DiffLineKind.ADDED, text: line } }
    old--
    if (line.startsWith('-')) return { kind: DiffLineKind.REMOVED, text: line }
    now--
    return { kind: DiffLineKind.CONTEXT, text: line }
  })
}

/** @param {Content} d @param {ToolResult | null} r @param {any} data @param {string} shown */
function diff(d, r, data, shown) {
  const text = str(data, 'diff') || shown
  d.diff = r?.diff.length ? r.diff : text.includes('@@') ? linesOf(text) : []
  if (d.diff.length) d.changed = [d.diff.filter((l) => l.kind === DiffLineKind.ADDED).length, d.diff.filter((l) => l.kind === DiffLineKind.REMOVED).length]
  else if (data?.no_change === true) d.status = 'no change'
  say(d, data, 'note', 'message', '_warning', 'lsp_diagnostics')
  if (str(data?.lint, 'status') === 'error') d.notes.push([str(data.lint, 'message'), str(data.lint, 'output')].filter(Boolean).join('\n') || 'The check after the change found a problem.')
  if (!d.diff.length && !d.failed && !d.notes.length && !r?.cut) d.notes.push('Nothing in the file changed.')
}

/** A text without the characters of a set at its end. @param {string} text @param {string} chars */
function cutEnd(text, chars) {
  let end = text.length
  while (end > 0 && chars.includes(text[end - 1])) end--
  return text.slice(0, end)
}

/** Output as a terminal shows it once the command is over: a line that was written over keeps its last words. @param {string} text */
export function screen(text) {
  const all = cutEnd(text, '\r\n ')
  if (!all.includes('\r')) return all
  return all.split('\n').map((line) => { const rest = cutEnd(line, '\r'); return rest.slice(rest.lastIndexOf('\r') + 1) }).join('\n')
}

/** @param {Content} d @param {Message} m @param {any} data @param {string} raw */
function terminal(d, m, data, raw) {
  d.terminal = true
  if (data === null) { if (!m.result?.cut && !m.truncated && !(m.failed && raw.trim() === d.fault.trim())) d.text = screen(raw); return }
  const out = str(data, 'output') || str(data, 'stdout') || str(data, 'log') || str(data, 'tail'), errors = str(data, 'stderr')
  d.text = screen(out)
  if (errors.trim() && !out.includes(errors.trim())) d.text = [d.text, screen(errors)].filter(Boolean).join('\n')
  const running = list(data, 'processes')
  if (!d.text && running.length) {
    d.items = running.map((p) => ({ mark: str(p, 'status') === 'running' ? 'run' : '', name: str(p, 'command') || str(p, 'session_id'), about: plainWords(str(p, 'status')), text: '', link: '' }))
    d.status = plural(running.length, 'process', 'processes')
    return
  }
  const total = num(data, 'output_total_chars'), size = total ? plural(total, 'character') : d.text ? plural(lines(d.text), 'line') : ''
  const code = typeof data.exit_code === 'number' ? data.exit_code : null
  // A command can answer with its exit code, as grep does, and then says what it means.
  if (code) d.failed = m.failed || !str(data, 'exit_code_meaning')
  d.status = [size, code ? `exit ${code}` : ''].filter(Boolean).join(', ') || plainWords(str(data, 'status')) || 'no output'
  const fault = str(data, 'error')
  if (fault && !d.fault) d.fault = fault
  if (d.fault.trim() && d.text.includes(d.fault.trim())) d.fault = ''
  say(d, data, 'exit_code_meaning', 'approval', 'auto_backgrounded', 'promoted_from_foreground', 'environment_recreated', 'cwd_fallback', 'pty_note', 'note', 'warning')
}

/** @param {Content} d @param {ToolResult | null} r */
function blocks(d, r) {
  const saved = new Map((r?.saved ?? []).map((f) => [f.field, f.path])), texts = []
  for (const [i, b] of (r?.blocks ?? []).entries()) {
    const path = saved.get(`blocks.${i}.uri`) ?? ''
    if (b.type === 'text' || !b.type) {
      const value = parsed(b.text)
      if (value !== null) d.facts.push(...facts(value, d.fault))
      else if (b.text.trim() !== d.fault.trim()) texts.push(b.text.trim())
    } else if (b.type === 'image' || b.type === 'audio') d.media.push({ name: b.name || `${b.type === 'image' ? 'Image' : 'Recording'} ${i + 1}`, type: b.mimeType || `${b.type}/*`, data: b.data.length ? b.data : null, path, saved: !!path })
    else if (b.type === 'resource' && b.resource) {
      const { uri, mimeType, text, thumbnail } = b.resource
      if (thumbnail.length) d.media.push({ name: uri, type: 'image/*', data: thumbnail, path: '', saved: false })
      d.items.push({ mark: '', name: uri, about: mimeType, text, link: uri })
    } else d.items.push({ mark: '', name: b.name || b.uri || worded(b.type), about: b.description || b.mimeType, text: '', link: b.uri })
  }
  d.text = texts.filter(Boolean).join('\n\n')
  d.prose = !!d.text
  if (r?.structured && !d.facts.length && !d.text) d.facts = facts(r.structured, d.fault)
  if (d.items.length && !d.text) d.status = plural(d.items.length, 'resource')
}

/** @param {Content} d @param {Message} m @param {any} data @param {string} raw @param {string} type */
function media(d, m, data, raw, type) {
  d.media = m.media.map((x, i) => ({ name: `${x.mimeType.startsWith('video/') ? 'Video' : 'Image'} ${i + 1}`, type: x.mimeType, data: x.data.length ? x.data : null, path: '', saved: false }))
  const saved = m.result?.saved.filter((f) => f.kind === SavedKind.DECLARED || f.kind === SavedKind.MEDIA) ?? []
  const file = str(data, 'file') || str(data, 'cached_image') || str(data, 'cached_video') || str(data, 'image') || str(data, 'video')
  if (saved.length && !d.media.some((x) => x.data)) d.media = saved.map((f) => ({ name: base(f.path), type, data: null, path: f.path, saved: true }))
  else if (file && !d.media.some((x) => x.data)) d.media = [{ name: base(file), type, data: null, path: file, saved: false }]
  if (num(data, 'width') && num(data, 'height')) d.status = `${num(data, 'width')} × ${num(data, 'height')}`
  d.text = str(data, 'analysis') || (data === null && !m.failed && !raw.startsWith('data:') ? raw.trim() : '')
  d.prose = !!d.text
  say(d, data, 'scale_note', 'note')
  if (d.media.length && !d.status) d.status = d.media.length === 1 ? d.media[0].name : plural(d.media.length, type.startsWith('video') ? 'video' : 'image')
}

/** How much of a to-do list is done. @param {readonly { status: string }[]} all */
export const doneOf = (all) => `${all.filter((t) => t.status === 'completed' || t.status === 'cancelled').length} of ${all.length} done`

/** @param {Content} d @param {any} data @param {string} dir */
function found(d, data, dir) {
  if (data === null) return
  for (const all of ['matches', 'results', 'web', 'files', 'sessions', 'skills', 'citations', 'messages', 'tools'].map((n) => list(data, n)).concat([list(data.data, 'web')])) {
    for (const v of all) {
      if (typeof v === 'string') { d.items.push({ mark: '', name: short(v, dir), about: '', text: '', link: v }); continue }
      const path = short(str(v, 'path'), dir), url = str(v, 'url'), line = num(v, 'line')
      const name = line ? `${path}:${line}` : str(v, 'title') || str(v, 'name') || path || url || str(v, 'session_id')
      const about = line ? '' : url || str(v, 'when') || str(v, 'category')
      d.items.push({ mark: '', name, about: about === name ? '' : about, text: line ? str(v, 'content').trim() : (str(v, 'description') || str(v, 'snippet') || str(v, 'preview') || str(v, 'content') || str(v, 'about')).trim(), link: url })
    }
  }
  for (const [name, n] of Object.entries(data.counts && typeof data.counts === 'object' ? data.counts : {})) d.items.push({ mark: '', name: short(name, dir), about: plural(Number(n), 'match', 'matches'), text: '', link: '' })
  d.text = (str(data, 'matches_text') || str(data, 'answer')).trim()
  d.prose = !!str(data, 'answer')
  const total = Math.max(num(data, 'total_count'), num(data, 'count'), d.items.length)
  d.status = total ? (data.truncated === true || data.total_count_is_lower_bound === true ? 'at least ' : '') + plural(total, 'match', 'matches') : 'nothing found'
  if (!d.items.length && !d.text && total) d.facts = facts(data, d.fault)
  say(d, data, 'message', 'warning', 'limit_reason', '_omitted', 'degraded_reason')
}

/** @param {Content} d @param {any} data */
function connections(d, data) {
  /** @type {Record<string, Mark>} */
  const marks = { connected: 'ok', failed: 'fail', disabled: 'off' }
  d.items = [...list(data, 'servers'), ...list(data, 'targets')].map((s) => ({ mark: marks[str(s, 'state')] ?? 'warn', name: str(s, 'name'), link: '',
    about: [str(s, 'shown') || str(s, 'detail') || plainWords(str(s, 'state')), num(s, 'tools') ? plural(num(s, 'tools'), 'tool') : ''].filter(Boolean).join(', '), text: str(s, 'error') || str(s, 'discovery_error') || str(s, 'instructions') }))
  if (d.items.length) d.status = plural(d.items.length, 'connection')
  say(d, data, 'said', 'note')
}

/** @param {Content} d @param {import('../../gen/tools.js').Delegation | null} done */
function delegated(d, done) {
  if (!done) return
  for (const t of done.tasks) d.items.push({ mark: t.status === 'completed' ? 'done' : 'fail', name: `Task ${t.index + 1}`, about: [plainWords(t.status), t.seconds ? span(t.seconds * 1000) : '', t.model].filter(Boolean).join(', '), text: t.error || t.summary, link: '' })
  for (const s of done.subagents) d.items.push({ mark: 'run', name: s.goal, about: plainWords(s.status || 'working'), text: s.note, link: '' })
  for (const goal of done.goals) d.items.push({ mark: '', name: goal, about: '', text: '', link: '' })
  d.status = done.totalSeconds ? `${plural(done.tasks.length, 'task')}, ${span(done.totalSeconds * 1000)}` : done.status ? plainWords(done.status) : d.items.length ? plural(d.items.length, 'subagent') : ''
  // What a call that starts work adds is written for the agent. What an action on it adds is news.
  if (done.action && done.note) d.notes.push(done.note)
}

/** @param {Content} d @param {ToolCall | null} call @param {any} data */
function read(d, call, data) {
  if (data === null) return
  const pages = list(data, 'results')
  if (pages.length) {
    d.items = pages.map((p) => ({ mark: /** @type {Mark} */ (str(p, 'error') ? 'fail' : ''), name: str(p, 'title') || str(p, 'url'), about: str(p, 'title') ? str(p, 'url') : '', text: str(p, 'error') || str(p, 'content'), link: str(p, 'url') }))
    d.status = plural(pages.length, 'page')
    return
  }
  if (typeof data.content !== 'string') { d.text = str(data, 'message').trim(); d.status = plainWords(str(data, 'status')); return }
  ;[d.first, d.text] = unnumbered(data.content)
  d.language = languageOfFile(str(data, 'path') || labelOf(call)?.preview || '')
  const total = num(data, 'total_lines'), here = lines(d.text)
  if (total) d.status = here && here < total ? `${number(here)} of ${plural(total, 'line')}` : plural(total, 'line')
  if (!d.fault) say(d, data, '_warning')
  if (!d.text) say(d, data, 'hint')
  const similar = list(data, 'similar_files').filter((s) => typeof s === 'string')
  if (similar.length) d.notes.push(`Similar: ${similar.join(', ')}`)
}

/** Takes the number and the bar off each line of a file as the agent reads it. @param {string} text @returns {[number, string]} */
export function unnumbered(text) {
  const all = text.split('\n'), first = parseInt(all[0])
  const out = []
  for (const [i, line] of all.entries()) {
    const m = /^\s*(\d+)\|/.exec(line)
    if (!m || Number(m[1]) !== first + i) return [0, text]
    out.push(line.slice(m[0].length))
  }
  return [first, out.join('\n')]
}

/** A value that fits on a line, empty for one that needs lines of its own. @param {any} v @returns {string} */
function inline(v) {
  if (typeof v === 'string') return parsed(v) === null ? v.trim() : ''
  if (typeof v === 'number') return String(v)
  if (typeof v === 'boolean') return v ? 'yes' : 'no'
  if (Array.isArray(v) && v.every((x) => x === null || typeof x !== 'object')) return v.map(inline).join(', ')
  return ''
}

const FIRST = ['name', 'title', 'message', 'status']
/** A value of any shape as names with their values. known is left out, since it shows already. @param {any} v @param {string} [known] @param {number} [depth] @returns {Fact[]} */
export function facts(v, known = '', depth = 0) {
  if (typeof v === 'string') { const inside = parsed(v); if (inside !== null && depth < 12) return facts(inside, known, depth + 1) }
  if (v === null || typeof v !== 'object') { const value = inline(v); return value && value !== known ? [{ name: 'Value', value, rows: [] }] : [] }
  if (depth > 12) return flat(v)
  const entries = Object.entries(v)
  if (!Array.isArray(v)) entries.sort(([a], [b]) => (FIRST.indexOf(a) + 1 || 9) - (FIRST.indexOf(b) + 1 || 9))
  return entries.flatMap(([key, x]) => {
    const name = Array.isArray(v) ? String(Number(key) + 1) : worded(key), value = inline(x)
    if (value) return value === known ? [] : [{ name, value, rows: [] }]
    const rows = facts(x, known, depth + 1)
    if (!rows.length) return []
    // An entry of a list is known by its name.
    const called = Array.isArray(v) ? rows.findIndex((r) => (r.name === 'Name' || r.name === 'Title') && r.value) : -1
    return [called < 0 ? { name, value: '', rows } : { name: rows[called].value, value: '', rows: rows.filter((_, i) => i !== called) }]
  })
}

/** What lies deeper than anyone reads as a tree: every value on a line of its own, under the names that lead to it last. @param {any} v @returns {Fact[]} */
function flat(v) {
  /** @type {Fact[]} */
  const out = []
  /** @type {[string[], any][]} */
  const left = [[[], v]]
  for (let next; (next = left.pop());) {
    const [names, x] = next
    if (x !== null && typeof x === 'object') { for (const [key, y] of Object.entries(x).reverse()) left.push([[...names.slice(-2), Array.isArray(x) ? String(Number(key) + 1) : worded(key)], y]) } else if (x !== null && x !== '') out.push({ name: names.join(', '), value: typeof x === 'boolean' ? (x ? 'yes' : 'no') : String(x), rows: [] })
  }
  return out
}

/** Every item under the one it is a part of, with how deep it stands. @template {{ id: string, parent: string }} T @param {readonly T[]} all @returns {{ item: T, depth: number }[]} */
export function nested(all) {
  const known = new Set(all.map((t) => t.id)), seen = new Set()
  /** @type {Map<string, T[]>} */
  const under = new Map()
  for (const t of all) { const parent = known.has(t.parent) && t.parent !== t.id ? t.parent : ''; const kids = under.get(parent); if (kids) kids.push(t); else under.set(parent, [t]) }
  /** @type {{ item: T, depth: number }[]} */
  const out = []
  const left = (under.get('') ?? []).map((item) => ({ item, depth: 0 })).reverse()
  for (let next; (next = left.pop());) {
    if (seen.has(next.item)) continue
    seen.add(next.item)
    out.push(next)
    const kids = next.item.id ? under.get(next.item.id) ?? [] : []
    for (let i = kids.length - 1; i >= 0; i--) left.push({ item: kids[i], depth: next.depth + 1 })
  }
  // Items that only name each other.
  for (const t of all) if (!seen.has(t)) out.push({ item: t, depth: 0 })
  return out
}

/** The saved file with the whole of an output the result shows a part of, null when it shows all. @param {ToolResult | null | undefined} r */
export const wholeOf = (r) => r?.saved.find((f) => f.kind === SavedKind.OUTPUT || f.kind === SavedKind.REPEATED || (f.kind === SavedKind.DECLARED && r.kind === ToolViewKind.TERMINAL)) ?? null

/** Everything the content says as plain text. @param {Content} d */
export function plainOf(d) {
  /** @param {Fact[]} all @param {string} pad @returns {string[]} */
  const said = (all, pad = '') => all.flatMap((f) => [`${pad}${f.name}${f.value ? `: ${f.value}` : ''}`, ...said(f.rows, `${pad}  `)])
  return [d.fault, d.diff.map((l) => l.text).join('\n'), d.terminal ? bare(d.text) : d.text,
    d.items.map((i) => [[i.name, i.about].filter(Boolean).join('  '), i.text].filter(Boolean).join('\n')).join('\n'), said(d.facts).join('\n'),
    d.answers.map((a) => `${a.question}\n${a.answer || a.status}`).join('\n'),
    nested(d.tasks).map((t) => `${'  '.repeat(Math.min(t.depth, 12))}- [${t.item.status === 'completed' ? 'x' : ' '}] ${t.item.content}`).join('\n'), d.notes.join('\n')].filter((s) => s.trim()).join('\n\n')
}

/** Output without its colors and other terminal codes. @param {string} text */
export const bare = (text) => text.replace(/\x1b(?:\][^\x07\x1b]*(?:\x07|\x1b\\)?|[PX^_][^\x1b]*(?:\x1b\\)?|\[[0-?]*[ -/]*[@-~]?|[ -/]*[0-~]?)/g, '').replace(/[\x00-\x08\x0b-\x1a\x1c-\x1f\x7f]/g, '')
