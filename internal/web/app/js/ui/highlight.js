// The colors of code: comments, strings, numbers and the words of the language, for the languages that come up most. It reads lines one after
// the other and carries on what a line leaves open, so code that is still being written only has its new lines read.

import { h } from '../core/dom.js'

/**
 * How a language is written. line and block begin comments, quotes delimit strings, and long ones may go over several lines.
 * @typedef {{ line?: string[], block?: [string, string][], quotes?: string, long?: string[], words?: Set<string>, fold?: boolean, tags?: boolean, keys?: boolean }} Language
 */
/** @param {string} text */
const set = (text) => new Set(text.split(' '))
/** @type {[string, string][]} */
const SLASH = [['/*', '*/']]
const C = 'if else for while do switch case default break continue return goto sizeof struct union enum typedef const static extern void int char short long float double unsigned signed bool true false NULL nullptr class public private protected virtual override template typename namespace using new delete this throw try catch auto constexpr inline operator friend include define ifdef ifndef endif'

/** @type {Record<string, Language>} */
const languages = {
  go: { line: ['//'], block: SLASH, quotes: '"\'', long: ['`'], words: set('break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false iota string int int8 int16 int32 int64 uint uint8 uint16 uint32 uint64 byte rune bool error any float32 float64 make new len cap append copy delete panic recover close') },
  js: { line: ['//'], block: SLASH, quotes: '"\'', long: ['`'], words: set('abstract as async await break case catch class const continue debugger declare default delete do else enum export extends false finally for from function get if implements import in instanceof interface keyof let namespace new null of private protected public readonly return satisfies set static super switch this throw true try type typeof undefined unknown var void while with yield any boolean number string never') },
  py: { line: ['#'], quotes: '"\'', long: ['"""', "'''"], words: set('and as assert async await break class continue def del elif else except False finally for from global if import in is lambda match case None nonlocal not or pass raise return self True try while with yield print len range str int float list dict set tuple bool') },
  rust: { line: ['//'], block: SLASH, quotes: '"', words: set('as async await break const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while i8 i16 i32 i64 u8 u16 u32 u64 usize isize f32 f64 bool char str String Vec Option Some None Result Ok Err Box') },
  c: { line: ['//'], block: SLASH, quotes: '"\'', words: set(C) },
  java: { line: ['//'], block: SLASH, quotes: '"\'', long: ['"""'], words: set('abstract as assert async await base boolean bool break byte case catch char class companion const continue data default delegate do double else enum event extends final finally float for foreach fun get guard if implements import in init instanceof int interface internal is let long namespace new null object open out override package private protected public readonly record ref return sealed set short static string String struct super suspend switch synchronized this throw throws true false try typeof using val var virtual void volatile when where while yield nil func protocol extension self') },
  sh: { line: ['#'], quotes: '"\'', long: [], words: set('if then else elif fi for while until do done case esac in function return local export readonly declare unset set shift exit break continue source alias echo cd true false test sudo') },
  rb: { line: ['#'], quotes: '"\'', words: set('alias and begin break case class def do else elsif end ensure false for if in module next nil not or redo rescue retry return self super then true undef unless until when while yield require attr_accessor attr_reader puts private protected public') },
  php: { line: ['//', '#'], block: SLASH, quotes: '"\'', words: set('abstract and array as break callable case catch class clone const continue declare default do echo else elseif empty enum extends final finally fn for foreach function global if implements include instanceof interface isset match namespace new null or private protected public readonly require return static switch this throw trait true false try use var while yield') },
  sql: { line: ['--'], block: SLASH, quotes: '\'"', fold: true, words: set('select from where and or not in is null as on join left right inner outer full cross group by order having limit offset insert into values update set delete create table index view drop alter add column primary key foreign references unique default constraint with recursive union all distinct case when then else end exists between like ilike asc desc begin commit rollback returning conflict do nothing cascade if integer int bigint text varchar boolean timestamp date numeric true false count sum avg min max coalesce') },
  yaml: { line: ['#'], quotes: '"\'', keys: true, words: set('true false null yes no on off') },
  toml: { line: ['#', ';'], quotes: '"\'', long: ['"""'], keys: true, words: set('true false') },
  json: { line: ['//'], block: SLASH, quotes: '"', keys: true, words: set('true false null') },
  css: { block: SLASH, quotes: '"\'', keys: true, words: set('important media supports container import font-face keyframes layer') },
  html: { block: [['<!--', '-->']], quotes: '"\'', tags: true },
  lua: { line: ['--'], quotes: '"\'', words: set('and break do else elseif end false for function goto if in local nil not or repeat return then true until while require') },
  docker: { line: ['#'], quotes: '"\'', fold: true, words: set('from run cmd label expose env add copy entrypoint volume user workdir arg onbuild stopsignal healthcheck shell as') },
}
/** Other names of the same way to write. @type {Record<string, string>} */
const names = {
  golang: 'go', javascript: 'js', jsx: 'js', ts: 'js', tsx: 'js', typescript: 'js', mjs: 'js', cjs: 'js', svelte: 'html', vue: 'html', python: 'py', python3: 'py', pyi: 'py', starlark: 'py', rs: 'rust', cpp: 'c', cc: 'c', h: 'c', hpp: 'c', cxx: 'c', objc: 'c', m: 'c',
  cs: 'java', csharp: 'java', kotlin: 'java', kt: 'java', kts: 'java', swift: 'java', scala: 'java', groovy: 'java', dart: 'java', proto: 'java', bash: 'sh', shell: 'sh', zsh: 'sh', fish: 'sh', console: 'sh', make: 'sh', makefile: 'sh', mk: 'sh', nix: 'sh', ruby: 'rb', gemspec: 'rb', ex: 'rb', exs: 'rb', elixir: 'rb',
  yml: 'yaml', ini: 'toml', conf: 'toml', cfg: 'toml', env: 'toml', properties: 'toml', jsonc: 'json', json5: 'json', jsonl: 'json', scss: 'css', less: 'css', xml: 'html', svg: 'html', xhtml: 'html', plist: 'html', dockerfile: 'docker', postgres: 'sql', postgresql: 'sql', sqlite: 'sql', mysql: 'sql',
}

/** @param {string} name */
function languageOf(name) {
  const own = Object.hasOwn(names, name) ? names[name] : name
  return Object.hasOwn(languages, own) ? languages[own] : null
}

/** The language of a file, by its name. @param {string} path */
export function languageOfFile(path) {
  const base = path.split(/[/\\]/).at(-1)?.toLowerCase() ?? ''
  const name = base.includes('.') ? base.slice(base.lastIndexOf('.') + 1) : base
  return languageOf(name) ? name : ''
}

/**
 * Colors one line. open is what the line before left open: the end it waits for with the look it has. It returns the parts and what this
 * line leaves open. A line too long to be code someone reads stays plain.
 * @param {string} line @param {Language} l @param {{ end: string, look: string } | null} open
 * @returns {[parts: (Node | string)[], open: { end: string, look: string } | null]}
 */
function color(line, l, open) {
  if (line.length > 4000) return [[line], open]
  /** @type {(Node | string)[]} */
  const out = []
  let plain = '', i = 0
  const put = (/** @type {string} */ look, /** @type {string} */ text) => { if (plain) out.push(plain); plain = ''; if (text) out.push(h(`span.${look}`, text)) }
  if (open) {
    const end = line.indexOf(open.end)
    if (end < 0) return [line ? [h(`span.${open.look}`, line)] : [], open]
    i = end + open.end.length
    put(open.look, line.slice(0, i))
  }
  const word = /[\p{L}_$@][\p{L}\p{N}_$-]*/uy, number = /(?:0[xXbBoO][\da-fA-F_]+|\d[\d_]*(?:\.\d+)?(?:[eE][+-]?\d+)?)\w*/y
  while (i < line.length) {
    const c = line[i], rest = (/** @type {string} */ s) => line.startsWith(s, i)
    const block = l.block?.find(([start]) => rest(start))
    if (block) {
      const end = line.indexOf(block[1], i + block[0].length)
      if (end < 0) { put('hl-c', line.slice(i)); return [out, { end: block[1], look: 'hl-c' }] }
      put('hl-c', line.slice(i, (i = end + block[1].length)))
      continue
    }
    if (l.line?.some(rest) && (c !== '#' || i === 0 || /\s/.test(line[i - 1]))) { put('hl-c', line.slice(i)); break }
    const long = l.long?.find(rest)
    if (long) {
      const end = line.indexOf(long, i + long.length)
      if (end < 0) { put('hl-s', line.slice(i)); return [out, { end: long, look: 'hl-s' }] }
      put('hl-s', line.slice(i, (i = end + long.length)))
      continue
    }
    if (l.quotes?.includes(c)) {
      let end = i + 1
      while (end < line.length && line[end] !== c) end += line[end] === '\\' ? 2 : 1
      const text = line.slice(i, Math.min(end + 1, line.length))
      put(l.keys && /^\s*:/.test(line.slice(end + 1)) ? 'hl-k' : 'hl-s', text)
      i += text.length
      continue
    }
    if (l.tags && c === '<') {
      const tag = /^<\/?[\w:-]+/.exec(line.slice(i, i + 80))
      if (tag) { put('hl-k', tag[0]); i += tag[0].length; continue }
    }
    word.lastIndex = number.lastIndex = i
    let m = word.exec(line)
    if (m) {
      const w = m[0].replace(/^[@$]/, ''), after = line.slice(i + m[0].length, i + m[0].length + 3)
      if (l.words?.has(l.fold ? w.toLowerCase() : w)) put('hl-k', m[0])
      else if (l.keys && /^\s*[:=]/.test(after)) put('hl-k', m[0])
      else if (!l.keys && !l.tags && after[0] === '(') put('hl-f', m[0])
      else plain += m[0]
      i += m[0].length
      continue
    }
    m = number.exec(line)
    if (m) { put('hl-n', m[0]); i += m[0].length; continue }
    plain += c
    i++
  }
  put('hl-c', '')
  return [out, null]
}

/** Colors for lines given one after the other. @param {string} language */
export function highlighter(language) {
  const l = languageOf(language)
  /** @type {{ end: string, look: string } | null} */
  let open = null
  return (/** @type {string} */ line) => {
    if (language === 'diff' || language === 'patch') return [/^\+/.test(line) ? h('span.hl-add', line) : /^-/.test(line) ? h('span.hl-del', line) : /^@@/.test(line) ? h('span.hl-c', line) : line]
    if (!l) return [line]
    const [parts, next] = color(line, l, open)
    open = next
    return parts
  }
}

/** All of a code text in its colors. @param {string} text @param {string} language @returns {(Node | string)[]} */
export function codeLines(text, language) {
  const next = highlighter(language)
  return text.split('\n').flatMap((line, i) => (i ? ['\n', ...next(line)] : next(line)))
}
