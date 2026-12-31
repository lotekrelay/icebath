// Numbers, sizes and times as a person reads them, in the window's language.

import { here } from '../link/here.js'

const lang = () => here.language.value || undefined

/** @param {number} n @param {Intl.NumberFormatOptions} [options] */
export const number = (n, options) => new Intl.NumberFormat(lang(), options).format(n)

/** A count in short, such as 68k. @param {number} n */
export const short = (n) => number(n, { notation: 'compact', maximumFractionDigits: 1 })

/** @param {number} usd */
export const money = (usd) => number(usd, { style: 'currency', currency: 'USD', maximumFractionDigits: usd && Math.abs(usd) < 0.01 ? 4 : 2 })

/** A size in the largest unit that keeps it above one. @param {number} n */
export function bytes(n) {
  const units = ['byte', 'kilobyte', 'megabyte', 'gigabyte', 'terabyte']
  let i = 0
  while (n >= 1000 && i < units.length - 1) { n /= 1000; i++ }
  return number(n, { style: 'unit', unit: units[i], unitDisplay: i ? 'short' : 'long', maximumFractionDigits: n < 10 && i ? 1 : 0 })
}

/** How long something takes, such as 2m 8s. @param {number} ms */
export function span(ms) {
  const s = Math.max(0, ms) / 1000
  if (s < 10) return `${Math.round(s * 10) / 10}s`
  const all = Math.round(s), d = Math.floor(all / 86400), hours = Math.floor(all / 3600) % 24, m = Math.floor(all / 60) % 60
  if (d) return hours ? `${d}d ${hours}h` : `${d}d`
  if (hours) return m ? `${hours}h ${m}m` : `${hours}h`
  return m ? `${m}m ${all % 60}s` : `${all}s`
}

/** How long ago or how far away a time is, such as "3 hours ago". @param {Date | null | undefined} at @param {number} [now] */
export function ago(at, now = Date.now()) {
  if (!at) return ''
  const s = (at.getTime() - now) / 1000, by = Math.abs(s)
  const [unit, size] = /** @type {[Intl.RelativeTimeFormatUnit, number]} */ (by < 60 ? ['second', 1] : by < 3600 ? ['minute', 60] : by < 86400 ? ['hour', 3600] : by < 86400 * 30 ? ['day', 86400] : by < 86400 * 365 ? ['month', 86400 * 30] : ['year', 86400 * 365])
  return new Intl.RelativeTimeFormat(lang(), { numeric: 'auto' }).format(by < 60 ? 0 : Math.round(s / size), unit)
}

/** The time of day for today, else the day, else the date. @param {Date | null | undefined} at */
export function when(at) {
  if (!at) return ''
  const now = new Date()
  if (at.toDateString() === now.toDateString()) return at.toLocaleTimeString(lang(), { hour: '2-digit', minute: '2-digit' })
  return at.toLocaleDateString(lang(), at.getFullYear() === now.getFullYear() ? { day: 'numeric', month: 'short' } : { day: 'numeric', month: 'short', year: 'numeric' })
}

/** The whole date and time. @param {Date | null | undefined} at */
export const moment = (at) => (at ? at.toLocaleString(lang(), { dateStyle: 'medium', timeStyle: 'short' }) : '')
