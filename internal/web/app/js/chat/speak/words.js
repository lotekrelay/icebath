// The words of a Markdown text for a voice to read: blocks of code, addresses and the marks are left out, and a line that is a heading, an item or a
// row of a table ends like a sentence.

const RULE = /^\s*(?:(?:[-*_=]\s*){3,}|\|?[\s:|-]*-{3,}[\s:|-]*)$/
const HEADING = /^\s{0,3}#{1,6}\s+(.*?)\s*#*$/
const LEADING = /^\s*(?:>\s?|[-*+]\s+(?:\[[ xX]\]\s+)?|\d+[.)]\s+)+/

/** @type {[RegExp, string][]} */
const MARKS = [
  [/!\[([^\]]*)\]\([^)]*\)/g, '$1'], [/\[([^\]]+)\]\([^)]*\)/g, '$1'], [/\[\^[^\]\s]+\]:?/g, ''], [/<?https?:\/\/[^\s>]+>?/g, ''], [/<\/?[A-Za-z][^<>]*>/g, ''],
  [/\*\*(.+?)\*\*|\b__(.+?)__\b|~~(.+?)~~/g, '$1$2$3'], [/\*(\S(?:[^*]*\S)?)\*|(^|\W)_(\S(?:[^_]*\S)?)_(?=\W|$)/g, '$1$2$3'],
]
/** @type {Record<string, string>} */
const NAMED = { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: ' ' }

/** One line without its marks. What stands in code marks is read as it is. @param {string} line */
function plain(line) {
  /** @type {string[]} */
  const code = []
  line = line.replace(/`+([^`]+)`+/g, (_, words) => { code.push(words); return '\0' })
  for (const [mark, to] of MARKS) line = line.replace(mark, (...m) => to.replace(/\$(\d)/g, (_, n) => m[Number(n)] ?? ''))
  line = line.replace(/&(\w+);/g, (all, name) => NAMED[name] ?? all).replace(/\0/g, () => code.shift() ?? '')
  return line.replace(/[ \t]+/g, ' ').trim()
}

/** @param {string} markdown */
export function spoken(markdown) {
  /** @type {string[]} */
  const all = []
  let fence = ''
  for (let line of markdown.split(/\r?\n/)) {
    const bare = line.trim()
    if (fence) { if (bare.startsWith(fence) && !bare.replaceAll(fence[0], '')) fence = ''; continue }
    const opens = /^(`{3,}|~{3,})/.exec(bare)
    if (opens) { fence = opens[1]; continue }
    if (!bare || RULE.test(line)) { all.push(''); continue }
    let whole = false
    const heading = HEADING.exec(line), mark = LEADING.exec(line)?.[0] ?? ''
    if (heading) { line = heading[1]; whole = true }
    else if (mark) { line = line.slice(mark.length); whole = mark.replace(/[>\s]/g, '') !== '' }
    else if (bare.startsWith('|')) { line = bare.replace(/^\||\|$/g, '').split('|').map((c) => c.trim()).join(', '); whole = true }
    line = plain(line)
    if (!line) continue
    all.push(whole && !/[.!?:,;]$/.test(line) ? `${line}.` : line)
  }
  return all.join('\n').replace(/\n{3,}/g, '\n\n').trim()
}
