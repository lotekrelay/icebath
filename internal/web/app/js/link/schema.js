// The shapes of the server's API: what the generated modules in js/gen are made of, and the way their messages turn into JSON and back.
//
// A message is a plain object with every field of its type: a field the server left out has its zero value (an empty string, 0, false, an
// empty list), and null when it is a message or an optional field. A time is a Date, a duration is a number of milliseconds, bytes are a
// Uint8Array, and an enum value is its name, such as Kind.TOGGLE.
//
// Calling a method makes a Call, which is only a description of a request. Nothing is sent until one of the primitives in this folder
// takes it, so a stream cannot be opened and dropped, and an answer cannot be left unread.

/** @typedef {Date} Time */
/** @typedef {any} Json */
/** @typedef {{ type: string, json: any }} Any A message whose type the sender chose. Read it with unpack. */
/**
 * What a request is made from: any of its fields, at any depth.
 * @template T
 * @typedef {T extends Date | Uint8Array ? T : T extends (infer U)[] ? Init<U>[] : T extends object ? { [K in keyof T]?: Init<T[K]> | null } : T} Init
 */
/** @typedef {'unary' | 'stream' | 'upload' | 'pipe'} Shape */
/**
 * @template {Shape} S
 * @typedef {object} Method
 * @property {string} service The full name of the service.
 * @property {string} name
 * @property {string} path The path of the procedure.
 * @property {S} shape Which side streams: neither, the server, the client, or both.
 * @property {Message<any>} input
 * @property {Message<any>} output
 * @property {boolean} reads It changes nothing, so it can be sent again at any time.
 * @property {boolean} repeats A second identical call leaves the same state.
 * @property {boolean} long It can run for minutes, so it gets no deadline.
 * @property {boolean} restarts It can go again to the server that takes over from one that restarted.
 */
/** @template In, Out @typedef {Call<'unary', In, Out>} Unary */
/** @template In, Out @typedef {Call<'stream', In, Out>} Stream */
/** @template In, Out @typedef {Call<'upload', In, Out>} Upload */
/** @template In, Out @typedef {Call<'pipe', In, Out>} Pipe */
/** @typedef {[name: string, kind: string, shape: '' | 'list' | 'map' | 'maybe', number: number, of?: any]} FieldSpec */

/**
 * A message type.
 * @template T
 */
export class Message {
  /** @param {string} type @param {() => FieldSpec[]} fields */
  constructor(type, fields) {
    this.type = type
    this.make = fields
    /** @type {FieldSpec[] | null} */
    this.list = null
    /** @type {Map<string, FieldSpec> | null} */
    this.byName = null
  }

  get fields() {
    return (this.list ??= this.make())
  }

  /** @param {string} name */
  field(name) {
    this.byName ??= new Map(this.fields.map((f) => [f[0], f]))
    return this.byName.get(name)
  }

  /**
   * Reads the JSON of a message.
   * @param {any} json
   * @returns {T}
   */
  decode(json) {
    /** @type {any} */
    const out = {}
    for (const f of this.fields) out[f[0]] = decodeField(f, json?.[f[0]])
    return out
  }

  /**
   * Reads the binary form of a message, which the details of an error come in. It reads the kinds those details have: text, numbers, true
   * or false, and messages. It throws for bytes that are no such message.
   * @param {Uint8Array} bytes
   * @returns {T}
   */
  parse(bytes) {
    const out = this.decode({})
    let at = 0
    const varint = () => {
      let n = 0
      for (let shift = 1; ; shift *= 128) {
        const b = bytes[at++]
        if (b === undefined) throw new Error(`${this.type} ends early.`)
        n += (b & 127) * shift
        if (b < 128) return n
      }
    }
    while (at < bytes.length) {
      const tag = varint(), number = Math.floor(tag / 8), wire = tag & 7
      const f = this.fields.find((x) => x[3] === number)
      /** @type {any} */
      let v
      if (wire === 0) v = varint()
      else if (wire === 1) at += 8
      else if (wire === 5) at += 4
      else if (wire === 2) {
        const size = varint()
        v = bytes.subarray(at, (at += size))
        if (at > bytes.length) throw new Error(`${this.type} ends early.`)
        if (f?.[1] === 'string') v = new TextDecoder().decode(v)
        else if (f?.[1] === 'message') v = f[4].parse(v)
      } else throw new Error(`${this.type} is not readable.`)
      if (!f || v === undefined) continue
      if (f[1] === 'bool') v = v !== 0
      if (f[2] === 'list') /** @type {any} */ (out)[f[0]].push(v)
      else /** @type {any} */ (out)[f[0]] = v
    }
    return out
  }

  /**
   * Turns a request into JSON. It throws for a field the message does not have, so a renamed field is found where it is used.
   * @param {any} value
   * @returns {any}
   */
  encode(value) {
    /** @type {any} */
    const out = {}
    for (const name of Object.keys(value ?? {})) {
      const f = this.field(name)
      if (!f) throw new TypeError(`${this.type} has no field ${name}.`)
      const v = value[name]
      if (v === undefined || v === null) continue
      if (f[2] === 'list') {
        if (v.length) out[name] = Array.from(v, (/** @type {any} */ item) => encodeOne(this, f, item))
      } else if (f[2] === 'map') {
        const entries = Object.entries(v)
        if (entries.length) out[name] = Object.fromEntries(entries.map(([k, item]) => [k, encodeOne(this, f, item)]))
      } else {
        out[name] = encodeOne(this, f, v)
      }
    }
    return out
  }
}

/** @param {FieldSpec} f @param {any} v */
function decodeField(f, v) {
  const [, kind, shape, , of] = f
  if (shape === 'list') return v ? v.map((/** @type {any} */ item) => decodeOne(kind, of, item)) : []
  if (shape === 'map') return v ? Object.fromEntries(Object.entries(v).map(([k, item]) => [k, decodeOne(kind, of, item)])) : {}
  if (v === undefined || v === null) {
    if (shape === 'maybe') return null
    return zero(kind, of)
  }
  return decodeOne(kind, of, v)
}

/** @param {string} kind @param {any} of */
function zero(kind, of) {
  switch (kind) {
    case 'string': return ''
    case 'bool': return false
    case 'number': case 'long': case 'span': return 0
    case 'bytes': return new Uint8Array()
    case 'enum': return zeros.get(of)
  }
  return null
}

/** @param {string} kind @param {any} of @param {any} v */
function decodeOne(kind, of, v) {
  switch (kind) {
    case 'number': case 'long': return Number(v)
    case 'bytes': return fromBase64(v)
    case 'time': return new Date(v)
    case 'span': return parseFloat(v) * 1000
    case 'message': return of.decode(v)
    case 'any': return { type: String(v['@type'] ?? '').replace(/^.*\//, ''), json: v }
  }
  return v
}

/** @param {Message<any>} m @param {FieldSpec} f @param {any} v */
function encodeOne(m, f, v) {
  const [name, kind, , , of] = f
  const wrong = (/** @type {string} */ what) => new TypeError(`${m.type}.${name} takes ${what}, not ${typeof v}.`)
  switch (kind) {
    case 'string': if (typeof v !== 'string') throw wrong('text'); return v
    case 'bool': if (typeof v !== 'boolean') throw wrong('true or false'); return v
    case 'number': if (typeof v !== 'number') throw wrong('a number'); return v
    case 'long': if (typeof v !== 'number') throw wrong('a number'); return String(v)
    case 'bytes': return toBase64(v)
    case 'time': return new Date(v).toISOString()
    case 'span': if (typeof v !== 'number') throw wrong('milliseconds'); return (v / 1000).toFixed(9).replace(/\.?0+$/, '') + 's'
    case 'enum': if (typeof v !== 'string' || !names.get(of)?.has(v)) throw new TypeError(`${m.type}.${name} has no value ${v}.`); return v
    case 'message': if (typeof v !== 'object') throw wrong('an object'); return of.encode(v)
    case 'any': return v.json
  }
  return v
}

/** @param {string} text */
export function fromBase64(text) {
  const raw = atob(text.replace(/-/g, '+').replace(/_/g, '/'))
  const out = new Uint8Array(raw.length)
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i)
  return out
}

/** @param {Uint8Array} bytes */
export function toBase64(bytes) {
  let raw = ''
  for (let i = 0; i < bytes.length; i += 0x8000) raw += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  return btoa(raw)
}

/** @type {WeakMap<object, string>} */
const zeros = new WeakMap()
/** @type {WeakMap<object, Set<string>>} */
const names = new WeakMap()

/**
 * @template T
 * @param {string} type
 * @param {() => FieldSpec[]} fields
 * @returns {Message<T>}
 */
export function message(type, fields) {
  return new Message(type, fields)
}

/**
 * @template {Record<string, string>} T
 * @param {string} type
 * @param {T} values
 * @returns {Readonly<T>}
 */
export function enumeration(type, values) {
  zeros.set(values, Object.values(values)[0])
  names.set(values, new Set(Object.values(values)))
  return Object.freeze(values)
}

/**
 * A request that was described and not sent.
 * @template {Shape} S
 * @template In, Out
 */
export class Call {
  /** @param {Method<S>} method @param {any} request */
  constructor(method, request) {
    this.method = method
    /** @type {any} */
    this.request = request ?? {}
    this.json = method.input.encode(this.request)
    /** @type {In | undefined} */
    this.in = undefined
    /** @type {Out | undefined} */
    this.out = undefined
  }

  /**
   * The same call with some fields of its request changed.
   * @param {any} changes
   * @returns {Call<S, In, Out>}
   */
  with(changes) {
    return new Call(this.method, { ...this.request, ...changes })
  }

  /** Whether the request has a field of that name, such as requestId. @param {string} name */
  takes(name) {
    return this.method.input.field(name) !== undefined
  }

  /** What tells this call from another one. */
  get key() {
    return this.method.path + ' ' + JSON.stringify(this.json)
  }
}

/**
 * @param {string} type
 * @param {Record<string, [Shape, () => Message<any>, () => Message<any>, string[]]>} methods
 * @returns {any}
 */
export function service(type, methods) {
  /** @type {any} */
  const out = {}
  for (const [name, [shape, input, output, marks]] of Object.entries(methods)) {
    const method = {
      service: type, name, path: `/${type}/${name}`, shape,
      get input() { return input() },
      get output() { return output() },
      reads: marks.includes('reads'), repeats: marks.includes('repeats'), long: marks.includes('long'), restarts: marks.includes('restarts'),
    }
    out[name] = (/** @type {any} */ request) => new Call(method, request)
  }
  return Object.freeze(out)
}

/**
 * Reads a message whose type the sender chose. It returns null when it is of another type.
 * @template T
 * @param {Any | null | undefined} any
 * @param {Message<T>} type
 * @returns {T | null}
 */
export function unpack(any, type) {
  return any && any.type === type.type ? type.decode(any.json) : null
}
