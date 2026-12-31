// Files that go to the person's computer.

import { h } from '../core/dom.js'

/** Hands the browser a file to save. @param {string} name @param {BlobPart[]} parts @param {string} [type] */
export function saveFile(name, parts, type = 'application/octet-stream') {
  const url = URL.createObjectURL(new Blob(parts, { type }))
  const a = h('a', { href: url, download: name || 'icebath-download', hidden: true })
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 60_000)
}

/** The SHA-256 of a file in lowercase hexadecimal, or an empty text where the browser cannot make one: over plain HTTP from another computer. @param {BufferSource} data */
export async function sha256(data) {
  if (!crypto.subtle) return ''
  return Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', data)), (b) => b.toString(16).padStart(2, '0')).join('')
}
