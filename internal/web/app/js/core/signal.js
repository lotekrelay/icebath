// The reactive core: values that know who reads them.
//
//   const count = signal(0)
//   const twice = computed(() => count.value * 2)
//   effect(() => console.log(twice.value))   // runs now, and again after count.value = 1
//
// A computed runs only when it is read and something it read changed. An effect runs again once after a batch of writes, never with a mix of
// old and new values. Everything made inside an effect or a scope belongs to it and ends with it: effects, listeners added with onCleanup, and
// the parts of the page in dom.js.

const CLEAN = 0, CHECK = 1, DIRTY = 2

/** @type {Reaction<any> | null} The reaction that is reading. */
let reader = null
/** @type {Owner | null} What new reactions belong to. */
let owner = null
let batching = 0
/** @type {Reaction<any>[]} */
let waiting = []

/** Something that owns reactions and cleanups, and ends with them. */
export class Owner {
  constructor() {
    /** @type {Owner | null} */
    this.parent = owner
    /** @type {Set<Owner> | null} */
    this.children = null
    /** @type {(() => void)[] | null} */
    this.cleanups = null
    /** @type {Map<any, any> | null} */
    this.context = null
    this.ended = false
    /** @type {number} */
    this.depth = owner ? owner.depth + 1 : 0
    if (owner) (owner.children ??= new Set()).add(this)
  }

  /** Ends everything this owns, the newest first. */
  clear() {
    if (this.children) {
      const children = [...this.children].reverse()
      this.children = null
      for (const child of children) child.dispose()
    }
    if (this.cleanups) {
      const cleanups = this.cleanups.reverse()
      this.cleanups = null
      untrack(() => { for (const f of cleanups) guard(f) })
    }
  }

  dispose() {
    if (this.ended) return
    this.ended = true
    this.parent?.children?.delete(this)
    this.clear()
  }

  /**
   * Runs f so that what it makes belongs here, such as after an await.
   * @template T
   * @param {() => T} f
   * @returns {T}
   */
  run(f) {
    const [wasOwner, wasReader] = [owner, reader]
    owner = this
    reader = null
    try { return f() } finally { owner = wasOwner; reader = wasReader }
  }
}

/** @type {(error: unknown) => void} */
let failed = (error) => { console.error(error) }

/** Sets who hears an error thrown inside an effect or a cleanup. @param {(error: unknown) => void} f */
export function onError(f) { failed = f }

/** @param {() => void} f */
function guard(f) { try { f() } catch (error) { failed(error) } }

/** @template T */
export class Signal {
  /** @param {T} value @param {(a: T, b: T) => boolean} [equals] */
  constructor(value, equals = Object.is) {
    this.held = value
    this.equals = equals
    /** @type {Set<Reaction<any>>} */
    this.readers = new Set()
  }

  /** @returns {T} */
  get value() { this.track(); return this.held }

  /** @param {T} next */
  set value(next) {
    if (this.equals(this.held, next)) return
    this.held = next
    this.changed()
  }

  track() {
    if (reader && !reader.ended) { reader.sources.add(this); this.readers.add(reader) }
  }

  changed() {
    batch(() => { for (const r of [...this.readers]) r.mark(DIRTY) })
  }

  /** The value, without depending on it. @returns {T} */
  peek() { return this.held }

  /** Sets the value from the one it has. @param {(value: T) => T} f */
  update(f) { this.value = f(this.peek()) }

  /** Whether anything on the page depends on it now. */
  get observed() { return this.readers.size > 0 }
}

/** @template T */
export class Reaction extends Owner {
  /** @param {() => T} f @param {boolean} eager @param {(a: T, b: T) => boolean} [equals] */
  constructor(f, eager, equals = Object.is) {
    super()
    this.f = f
    this.eager = eager
    this.equals = equals
    this.state = DIRTY
    /** @type {T} */
    this.held = /** @type {any} */ (undefined)
    /** Whether it has a value to compare with. */
    this.made = false
    /** @type {unknown} */
    this.threw = null
    /** @type {Set<Signal<any> | Reaction<any>>} */
    this.sources = new Set()
    /** @type {Set<Reaction<any>>} */
    this.readers = new Set()
  }

  /** @param {number} state */
  mark(state) {
    if (this.state >= state) return
    const was = this.state
    this.state = state
    if (was !== CLEAN) return
    if (this.eager) waiting.push(this)
    for (const r of [...this.readers]) r.mark(CHECK)
  }

  /** Brings the value up to date. */
  refresh() {
    if (this.state === CHECK) {
      for (const source of this.sources) {
        if (source instanceof Reaction) source.refresh()
        if (/** @type {number} */ (this.state) === DIRTY) break
      }
      if (this.state === CHECK) this.state = CLEAN
    }
    if (this.state === DIRTY && !this.ended) this.work()
  }

  work() {
    this.clear()
    for (const source of this.sources) source.readers.delete(this)
    this.sources.clear()
    this.state = CLEAN
    const [wasOwner, wasReader, before, threw] = [owner, reader, this.held, this.threw]
    owner = this
    reader = this
    this.threw = null
    try { this.held = this.f() } catch (error) {
      if (this.eager) failed(error)
      else this.threw = error ?? new Error('A computed value failed.')
    } finally { owner = wasOwner; reader = wasReader }
    if (this.eager) return
    if (this.threw || threw || !this.made || !this.equals(before, this.held)) for (const r of this.readers) r.state = DIRTY
    else this.held = before
    this.made = !this.threw
  }

  track() {
    if (reader && !reader.ended) { reader.sources.add(this); this.readers.add(reader) }
  }

  /** @returns {T} */
  get value() {
    this.refresh()
    this.track()
    if (this.threw) throw this.threw
    return this.held
  }

  peek() {
    this.refresh()
    if (this.threw) throw this.threw
    return this.held
  }

  get observed() { return this.readers.size > 0 }

  dispose() {
    if (this.ended) return
    super.dispose()
    for (const source of this.sources) source.readers.delete(this)
    this.sources.clear()
    this.readers.clear()
  }
}

/** @template T @param {T} value @param {(a: T, b: T) => boolean} [equals] @returns {Signal<T>} */
export const signal = (value, equals) => new Signal(value, equals)

/** @template T @param {() => T} f @param {(a: T, b: T) => boolean} [equals] @returns {Reaction<T>} */
export const computed = (f, equals) => new Reaction(f, false, equals)

/**
 * Runs f now and after every change to what it read. It returns what ends it.
 * @param {() => void} f
 */
export function effect(f) {
  const r = new Reaction(f, true)
  r.refresh()
  return () => r.dispose()
}

/**
 * Holds effects back until f returned.
 * @template T
 * @param {() => T} f
 * @returns {T}
 */
export function batch(f) {
  batching++
  try { return f() } finally { if (--batching === 0) flush() }
}

function flush() {
  if (!waiting.length) return
  batching++
  try {
    for (let round = 0; waiting.length; round++) {
      if (round > 100) {
        waiting = []
        failed(new Error('Effects keep changing what they read.'))
        break
      }
      // What contains others goes first, so a part of the page that is about to go never sees the value that removes it.
      const now = waiting.sort((a, b) => a.depth - b.depth)
      waiting = []
      for (const r of now) if (!r.ended) r.refresh()
    }
  } finally { batching-- }
}

/** Reads without depending on what is read. @template T @param {() => T} f @returns {T} */
export function untrack(f) {
  const was = reader
  reader = null
  try { return f() } finally { reader = was }
}

/** Runs f when what is being made ends, or before its effect runs again. @param {() => void} f */
export function onCleanup(f) {
  if (!owner) throw new Error('onCleanup was called outside a component, an effect or a scope.')
  ;(owner.cleanups ??= []).push(f)
}

/** What new parts belong to now. */
export const currentOwner = () => owner

/**
 * Makes an owner with a life of its own. It ends when dispose is called or what it was made in ends.
 * @template T
 * @param {(dispose: () => void) => T} f
 * @returns {T}
 */
export function scope(f) {
  const o = new Owner()
  return o.run(() => f(() => o.dispose()))
}

/**
 * Like scope, but it outlives what it was made in.
 * @template T
 * @param {(dispose: () => void) => T} f
 * @returns {T}
 */
export function root(f) {
  const was = owner
  owner = null
  try { return scope(f) } finally { owner = was }
}

/** Gives everything made from here on a value under a key. @param {any} key @param {any} value */
export function provide(key, value) {
  if (!owner) throw new Error('provide was called outside a component or a scope.')
  ;(owner.context ??= new Map()).set(key, value)
}

/** The nearest value provided under a key. @param {any} key @returns {any} */
export function inject(key) {
  for (let o = owner; o; o = o.parent) if (o.context?.has(key)) return o.context.get(key)
  return undefined
}

/** Reads a signal, calls a function, or gives back a plain value. @template T @param {T | (() => T) | { value: T }} v @returns {T} */
export function read(v) {
  if (typeof v === 'function') return /** @type {() => T} */ (v)()
  if (isSignal(v)) return /** @type {{ value: T }} */ (v).value
  return /** @type {T} */ (v)
}

/** Whether something has a live value: a signal, a computed, or an object with a getter named value, such as a part of the address. @param {any} v */
export const isSignal = (v) => v instanceof Signal || v instanceof Reaction || (v !== null && typeof v === 'object' && !!Object.getOwnPropertyDescriptor(v, 'value')?.get)
