// The one-line YAML that settings travel in: reading a value the server sent, and writing one back.

/**
 * Reads one line of flow YAML. Text the server left unquoted keeps its meaning: true and false, numbers and null are what they look like.
 * @param {string} text @returns {any}
 */
export function parseValue(text) {
  let at = 0
  const space = () => { while (text[at] === ' ' || text[at] === '\n') at++ }
  const fail = (/** @type {string} */ what) => { throw new Error(`The value ${JSON.stringify(text.slice(0, 80))} cannot be read: ${what}.`) }

  /** @param {string} stops Characters that end plain text here. @returns {any} */
  const value = (stops) => {
    space()
    const c = text[at]
    if (c === '[') {
      const list = []
      at++
      for (space(); text[at] !== ']'; space()) {
        if (at >= text.length) fail('a list does not end')
        const item = value(',]')
        space()
        // An entry such as [a: 1] is a mapping of its own.
        if (text[at] === ':') { at++; list.push({ [String(item)]: value(',]') }); space() } else list.push(item)
        if (text[at] === ',') at++
      }
      at++
      return list
    }
    if (c === '{') {
      /** @type {Record<string, any>} */
      const map = {}
      at++
      for (space(); text[at] !== '}'; space()) {
        if (at >= text.length) fail('a mapping does not end')
        const key = scalar(':,}', true)
        space()
        let v = null
        if (text[at] === ':') { at++; space(); v = text[at] === ',' || text[at] === '}' ? null : value(',}') }
        Object.defineProperty(map, String(key), { value: v, enumerable: true, configurable: true, writable: true })
        space()
        if (text[at] === ',') at++
      }
      at++
      return map
    }
    return scalar(stops, false)
  }

  /** @param {string} stops @param {boolean} key */
  const scalar = (stops, key) => {
    space()
    if (text[at] === '"') {
      const from = at++
      while (at < text.length && text[at] !== '"') at += text[at] === '\\' ? 2 : 1
      if (at >= text.length) fail('a quoted text does not end')
      return unescaped(text.slice(from + 1, at++))
    }
    if (text[at] === "'") {
      let out = ''
      for (at++; ; at++) {
        if (at >= text.length) fail('a quoted text does not end')
        if (text[at] !== "'") out += text[at]
        else if (text[at + 1] === "'") { out += "'"; at++ } else break
      }
      at++
      return out
    }
    if (text[at] === '!') { while (at < text.length && text[at] !== ' ') at++; return scalar(stops, key) }
    const from = at
    while (at < text.length) {
      const c = text[at]
      if (stops && ((c === ':' && stops.includes(':') && (key ? /^$|[\s,}\]]/.test(text[at + 1] ?? '') : false)) || (c !== ':' && stops.includes(c)))) break
      if (stops && !stops.includes(':') && c === ':' && text[at + 1] === ' ' && stops.includes(']')) break
      at++
    }
    const plain = text.slice(from, at).trim()
    return key ? plain : meaning(plain)
  }

  const out = value('')
  space()
  if (at < text.length) fail('something follows it')
  return out
}

/** @param {string} plain */
function meaning(plain) {
  if (plain === '' || plain === '~' || /^null$/i.test(plain)) return null
  if (/^true$/i.test(plain)) return true
  if (/^false$/i.test(plain)) return false
  if (/^[-+]?(\d[\d_]*)?(\.\d+)?([eE][-+]?\d+)?$/.test(plain) && /\d/.test(plain)) { const n = Number(plain.replace(/_/g, '')); if (Number.isSafeInteger(n) || !Number.isInteger(n)) return n }
  return plain
}

/** @type {Record<string, string>} */
const escapes = { 0: '\0', a: '\x07', b: '\b', t: '\t', n: '\n', v: '\v', f: '\f', r: '\r', e: '\x1b', N: '\x85', _: '\xa0', L: '\u2028', P: '\u2029' }

/** @param {string} text */
const unescaped = (text) => text.replace(/\\(x[0-9a-fA-F]{2}|u[0-9a-fA-F]{4}|U[0-9a-fA-F]{8}|[\s\S])/g, (_, e) => (e.length > 1 ? String.fromCodePoint(parseInt(e.slice(1), 16)) : escapes[e] ?? e))

/** Writes a value on one line. Text is always quoted, so it stays text, and mappings have their keys in order. @param {any} v @returns {string} */
export function writeValue(v) {
  if (v === null || v === undefined) return 'null'
  if (typeof v === 'string') return JSON.stringify(v).replace(/[\x7f-\x9f\u2028\u2029\ufeff]/g, (c) => `\\u${c.charCodeAt(0).toString(16).padStart(4, '0')}`)
  if (Array.isArray(v)) return `[${v.map(writeValue).join(', ')}]`
  if (typeof v === 'object') return `{${Object.keys(v).sort().map((k) => `${writeValue(k)}: ${writeValue(v[k])}`).join(', ')}}`
  return String(v)
}

/** A part of a key as a key holds it: its own dots are escaped. @param {string} name */
export const escapeKey = (name) => name.replace(/\\/g, '\\\\').replace(/\./g, '\\.')

/** The key of a table's entry, or of a field of it. @param {string} table @param {string} name @param {string} [field] */
export const entryKey = (table, name, field) => `${table}.${escapeKey(name)}${field ? `.${field}` : ''}`

/** The parts of a key without their escapes. @param {string} key */
export function keyParts(key) {
  const parts = ['']
  for (let i = 0; i < key.length; i++) {
    if (key[i] === '\\' && i + 1 < key.length) parts[parts.length - 1] += key[++i]
    else if (key[i] === '.') parts.push('')
    else parts[parts.length - 1] += key[i]
  }
  return parts
}
