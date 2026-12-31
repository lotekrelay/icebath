// What a key of the browser is called on the desktop: the keysyms of the X Window System.

/** @type {Record<string, number>} */
const named = {
  Backspace: 0xff08, Tab: 0xff09, Enter: 0xff0d, Pause: 0xff13, ScrollLock: 0xff14, Escape: 0xff1b, Delete: 0xffff, Home: 0xff50, ArrowLeft: 0xff51, ArrowUp: 0xff52, ArrowRight: 0xff53, ArrowDown: 0xff54,
  PageUp: 0xff55, PageDown: 0xff56, End: 0xff57, PrintScreen: 0xff61, Insert: 0xff63, ContextMenu: 0xff67, NumLock: 0xff7f, Shift: 0xffe1, Control: 0xffe3, CapsLock: 0xffe5, Alt: 0xffe9, AltGraph: 0xfe03, Meta: 0xffeb,
}
/** The keys there are two of, by which one it is. @type {Record<string, number>} */
const right = { ShiftRight: 0xffe2, ControlRight: 0xffe4, AltRight: 0xffea, MetaRight: 0xffec }

/** The keysym of a character. @param {string} c */
export function keysymOf(c) {
  const point = /** @type {number} */ (c.codePointAt(0))
  if (c === '\n') return named.Enter
  if (c === '\t') return named.Tab
  // The first 256 characters have their own number, and every other one is found by its number in Unicode.
  return (point >= 0x20 && point <= 0x7e) || (point >= 0xa0 && point <= 0xff) ? point : 0x01000000 + point
}

/** The keysym of a key that was pressed, 0 for one that means nothing by itself, such as a dead key. @param {{ key: string, code?: string }} e */
export function keysym({ key, code = '' }) {
  if (named[key] === undefined) return [...key].length === 1 ? keysymOf(key) : /^F([1-9]|1[0-9]|2[0-4])$/.test(key) ? 0xffbd + Number(key.slice(1)) : 0
  return key !== 'AltGraph' && right[code] ? right[code] : named[key]
}
