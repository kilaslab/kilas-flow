// KilasFlow's own code, written for internal/jsworker from Node's documented
// API and the worker protocol (protocol.go). It is not derived from Node's or
// n8n's source.
//
// The Node.js engine's worker: what worker.go and internal/jsrun's engine do
// around goja, done around V8. It reads one job at a time from the server,
// runs it in a VM of its own, and writes back the result.
//
// It never enters Node's event loop. Everything it waits for is a frame on
// its stdin or a timer, so it waits in a blocking read or a sleep, and the
// code runs exactly when this file says it does. That is what makes the
// clock, the timers and the promise jobs behave as they do on goja.
//
// The process is confined before Node starts (node_linux.go). What this file
// takes away from Node's own realm on top of that is a second fence, for code
// that climbs out of its VM: it is not what keeps such code in.
(function (sources, confinement, require) {
  'use strict';

  const fs = require('fs');
  const v8 = require('v8');
  const vm = require('vm');
  const crypto = require('crypto');
  const { performance } = require('perf_hooks');
  const process = globalThis.process;
  const Buffer = globalThis.Buffer;
  const NodeURL = globalThis.URL;
  const NodeURLSearchParams = globalThis.URLSearchParams;
  const { apply } = Reflect;
  const now = () => performance.now();
  const drainTicks = process._tickCallback;
  const exit = process.reallyExit.bind(process);

  // ---- Frames --------------------------------------------------------------------

  // A frame that breaks the protocol ends the worker, as in worker.go.
  function broken(what) {
    try {
      fs.writeSync(2, 'kilasflow js worker: ' + what + '\n');
    } catch {
      // The server closed its end.
    }
    exit(2);
  }

  const chunk = Buffer.allocUnsafeSlow(64 << 10);
  let chunkStart = 0;
  let chunkEnd = 0;

  function readSome(target, offset, length) {
    for (;;) {
      try {
        return fs.readSync(0, target, offset, length, null);
      } catch (error) {
        if (error.code !== 'EINTR' && error.code !== 'EAGAIN') return 0;
      }
    }
  }

  // take reads exactly size bytes. The server closing the pipe between frames
  // is how a worker is told to stop.
  function take(size, between) {
    const out = Buffer.allocUnsafe(size);
    let have = Math.min(size, chunkEnd - chunkStart);
    chunk.copy(out, 0, chunkStart, chunkStart + have);
    chunkStart += have;
    while (have < size) {
      let read;
      if (size - have >= chunk.length) {
        read = readSome(out, have, size - have);
        have += read;
      } else {
        read = readSome(chunk, 0, chunk.length);
        chunkStart = Math.min(read, size - have);
        chunkEnd = read;
        chunk.copy(out, have, 0, chunkStart);
        have += chunkStart;
      }
      if (read === 0) {
        if (between && have === 0) exit(0);
        broken('the stream from the server broke');
      }
    }
    return out;
  }

  function readFrame() {
    const prefix = take(8, job === undefined);
    const header = take(prefix.readUInt32BE(0), false);
    const blob = take(prefix.readUInt32BE(4), false);
    return { m: JSON.parse(header.toString('utf8')), blob };
  }

  function writeFrame(message, ...blobs) {
    const header = Buffer.from(JSON.stringify(message), 'utf8');
    const prefix = Buffer.allocUnsafe(8);
    prefix.writeUInt32BE(header.length, 0);
    prefix.writeUInt32BE(blobs.reduce((sum, blob) => sum + blob.length, 0), 4);
    // One write for a whole frame, so code at the end of its stack cannot
    // leave half of one behind.
    const frame = Buffer.concat([prefix, header, ...blobs]);
    for (let at = 0; at < frame.length;) {
      try {
        at += fs.writeSync(1, frame, at, frame.length - at);
      } catch (error) {
        if (error.code !== 'EINTR' && error.code !== 'EAGAIN') broken('writing to the server: ' + error.code);
      }
    }
  }

  // ---- What the server answers --------------------------------------------------------

  // job is the running job; ended is the nonce of the one before, whose late
  // replies are dropped.
  let job;
  let ended = '';
  let lastID = 0;

  // ask sends a question and waits for its answer. Answers to helper calls
  // that arrive meanwhile are kept for the job loop.
  function ask(question, ...blobs) {
    const id = ++lastID;
    writeFrame({ type: 'call', nonce: job.nonce, id, index: 0, ...question }, ...blobs);
    for (;;) {
      const frame = readFrame();
      if (frame.m.id === id && frame.m.nonce === job.nonce) return frame;
      arrived(frame);
    }
  }

  // arrived files a frame nobody was waiting for by name.
  function arrived({ m, blob }) {
    if (m.type === 'reply' && m.nonce === job.nonce) {
      if (job.calls.delete(m.id)) {
        job.answers.push({ id: m.id, answer: m.answer || { failure: "the server's answer was empty" }, blob });
        return;
      }
      if (m.id === job.wake) {
        job.wake = 0;
        return;
      }
      // A wait another replaced.
      if (m.id < job.wake || job.wake === 0) return;
    }
    if (m.type === 'reply' && m.nonce === ended) return;
    broken('a ' + m.type + ' frame out of turn');
  }

  // ---- Natives: codecs ------------------------------------------------------------------

  // A native's failure, as the kind of error the VM is to throw.
  class Fault {
    constructor(name, message, code) {
      this.name = name;
      this.message = message;
      this.code = code;
    }
  }
  const rangeError = (message) => new Fault('RangeError', message);
  const typeError = (message) => new Fault('TypeError', message);

  const typedArray = Object.getPrototypeOf(Uint8Array.prototype);
  const getter = (owner, name) => Object.getOwnPropertyDescriptor(owner, name).get;
  const viewBuffer = getter(typedArray, 'buffer');
  const viewOffset = getter(typedArray, 'byteOffset');
  const viewLength = getter(typedArray, 'byteLength');
  const bufferLength = getter(ArrayBuffer.prototype, 'byteLength');

  // bytesOf is a view of a VM's bytes. The accessors are this realm's own, so
  // nothing the code did to its prototypes is asked.
  function bytesOf(value, what) {
    if (typeof value === 'string') return Buffer.from(value, 'utf8');
    if (value === undefined || value === null) throw typeError(what + ' is required');
    try {
      if (ArrayBuffer.isView(value)) return Buffer.from(apply(viewBuffer, value, []), apply(viewOffset, value, []), apply(viewLength, value, []));
      apply(bufferLength, value, []);
      return Buffer.from(value);
    } catch {
      throw typeError(what + ' must be bytes or a string');
    }
  }

  function tooManyBytes(size) {
    return rangeError(`a buffer of bytes of ${size} is more than the ${sources.maxBytesPerCall} one call may handle here`);
  }

  function boundedBytes(value, what) {
    const bytes = bytesOf(value, what);
    if (bytes.length > sources.maxBytesPerCall) throw tooManyBytes(bytes.length);
    return bytes;
  }

  const encodingNames = {
    '': 'utf8', 'utf8': 'utf8', 'utf-8': 'utf8', 'hex': 'hex', 'base64': 'base64', 'base64url': 'base64url', 'latin1': 'latin1',
    'binary': 'latin1', 'ascii': 'ascii', 'ucs2': 'utf16le', 'ucs-2': 'utf16le', 'utf16le': 'utf16le', 'utf-16le': 'utf16le',
  };
  const normalEncoding = (name) => {
    const lower = name.toLowerCase();
    return Object.hasOwn(encodingNames, lower) ? encodingNames[lower] : '';
  };
  function encodingOf(name) {
    const encoding = normalEncoding(name);
    if (encoding === '') throw typeError('Unknown encoding: ' + name);
    return encoding;
  }
  const utf16 = new TextDecoder('utf-16le', { ignoreBOM: true });
  const strictUTF8 = new TextDecoder('utf-8', { fatal: true });
  const strictUTF16 = new TextDecoder('utf-16le', { fatal: true });
  function decodes(decoder, bytes) {
    try {
      decoder.decode(bytes);
      return true;
    } catch {
      return false;
    }
  }

  const natives = {
    'codec.decode': (text, encoding) => Buffer.from(text, encodingOf(encoding)),
    'codec.encode': (data, encoding) => {
      const name = encodingOf(encoding);
      const bytes = bytesOf(data, 'the bytes');
      return name === 'utf16le' ? utf16.decode(bytes.subarray(0, bytes.length & ~1)) : bytes.toString(name);
    },
    'codec.validUTF8': (data) => decodes(strictUTF8, bytesOf(data, 'the bytes')),
    'codec.textUTF16LE': (data) => utf16.decode(bytesOf(data, 'the bytes')),
    'codec.validUTF16LE': (data) => decodes(strictUTF16, bytesOf(data, 'the bytes')),
  };

  // ---- Natives: crypto --------------------------------------------------------------------

  // The module keeps a hash in progress in the object the code holds and hands
  // it back on every call. Here that is a token of the VM's, and the hashes
  // stay with the runner; a token never changes what it stands for, which is
  // what lets the module copy one by keeping it.
  const digestOf = (name) => (Object.hasOwn(sources.digests, name.toLowerCase()) ? sources.digests[name.toLowerCase()] : undefined);

  function tokenFor(state) {
    const token = job.vm.glue.token();
    job.tokens.set(token, state);
    return token;
  }
  function stateOf(token, algorithm) {
    const state = job.tokens.get(token);
    if (state === undefined) throw typeError(`the ${algorithm} state is not valid`);
    return state;
  }

  const zeros = Buffer.alloc(16);
  const maxPick = 281474976710655;

  function aesName(key, mode) {
    if (key.length !== 16 && key.length !== 24 && key.length !== 32) throw rangeError('Invalid key length');
    return `aes-${key.length * 8}-${mode}`;
  }
  function ivOf(value, shortest, longest) {
    const iv = boundedBytes(value, 'the IV');
    if (iv.length < shortest || iv.length > longest) throw typeError('Invalid initialization vector');
    return iv;
  }

  // counterXOR runs AES in counter mode over data, offset bytes into the key
  // stream that starts at counter block first. GCM counts in the low 32 bits
  // alone, so its stream is made in runs that end where they wrap.
  function counterXOR(key, first, offset, data, low32) {
    const out = [];
    for (let done = 0; done < data.length;) {
      const position = offset + done;
      const blocks = Math.floor(position / 16);
      const skip = position % 16;
      const counter = Buffer.from(first);
      let run = data.length - done;
      if (low32) {
        counter.writeUInt32BE((first.readUInt32BE(12) + blocks) % 2 ** 32, 12);
        run = Math.min(run, (2 ** 32 - counter.readUInt32BE(12)) * 16 - skip);
      } else {
        const value = (BigInt('0x' + first.toString('hex')) + BigInt(blocks)) & ((1n << 128n) - 1n);
        counter.write(value.toString(16).padStart(32, '0'), 'hex');
      }
      const stream = crypto.createCipheriv(aesName(key, 'ctr'), key, counter);
      if (skip > 0) stream.update(zeros.subarray(0, skip));
      out.push(stream.update(data.subarray(done, done + run)));
      done += run;
    }
    return Buffer.concat(out);
  }

  // gcmCounter is the counter block GCM encrypts a message's first block
  // under: sealing a block of zeros gives it encrypted, and AES decrypts it.
  function gcmCounter(key, iv) {
    const sealed = crypto.createCipheriv(aesName(key, 'gcm'), key, iv).update(zeros);
    const block = crypto.createDecipheriv(aesName(key, 'ecb'), key, null);
    block.setAutoPadding(false);
    return Buffer.concat([block.update(sealed), block.final()]);
  }

  function gcmTagOf(key, iv, aad, plaintext) {
    const cipher = crypto.createCipheriv(aesName(key, 'gcm'), key, iv);
    cipher.setAAD(aad);
    cipher.update(plaintext);
    cipher.final();
    return cipher.getAuthTag();
  }
  const validTag = (length) => length === 4 || length === 8 || (length >= 12 && length <= 16);

  function checkRounds(what, iterations, keyLength, digestSize, saltLength) {
    const blocks = Math.floor((keyLength + digestSize - 1) / digestSize);
    const rounds = blocks * (iterations + Math.floor((saltLength + 4 + 63) / 64));
    if (rounds > sources.maxPBKDF2Rounds) {
      throw rangeError(`${what} of ${rounds} rounds is more than the ${sources.maxPBKDF2Rounds} one call may run here ` +
        `(${iterations} iterations, and a round per 64 bytes of salt, for each of ${blocks} blocks of output)`);
    }
  }

  const digestSizes = { md5: 16, sha1: 20, sha256: 32, sha384: 48, sha512: 64 };

  Object.assign(natives, {
    'crypto.encoding': (name) => normalEncoding(name),
    'crypto.names': () => ({ hashes: sources.hashes, ciphers: sources.ciphers }),
    'crypto.hashInit': (name) => {
      const digest = digestOf(name);
      return digest === undefined ? undefined : tokenFor({ hash: crypto.createHash(digest) });
    },
    'crypto.hashUpdate': (name, token, data) => {
      const hash = stateOf(token, name).hash.copy();
      hash.update(boundedBytes(data, 'the data'));
      return tokenFor({ hash });
    },
    'crypto.hashDigest': (name, token) => stateOf(token, name).hash.copy().digest(),
    // An HMAC is two hashes, the inner and the outer of RFC 2104, because
    // Node's own cannot be copied.
    'crypto.hmacInit': (name, keyValue) => {
      let key = boundedBytes(keyValue, 'the key');
      const digest = digestOf(name);
      if (digest === undefined) return undefined;
      const pad = Buffer.alloc(digest === 'sha384' || digest === 'sha512' ? 128 : 64);
      if (key.length > pad.length) key = crypto.createHash(digest).update(key).digest();
      key.copy(pad);
      const inner = crypto.createHash(digest).update(pad.map((byte) => byte ^ 0x36));
      const outer = crypto.createHash(digest).update(pad.map((byte) => byte ^ 0x5c));
      return tokenFor({ inner, outer });
    },
    'crypto.hmacUpdate': (name, token, data) => {
      const { inner, outer } = stateOf(token, name + ' HMAC');
      return tokenFor({ inner: inner.copy().update(boundedBytes(data, 'the data')), outer });
    },
    'crypto.hmacDigest': (name, token) => {
      const { inner, outer } = stateOf(token, name + ' HMAC');
      return outer.copy().update(inner.copy().digest()).digest();
    },
    'crypto.randomBytes': (size) => {
      if (size > sources.maxBytesPerCall) throw rangeError(`the size must be a whole number from 0 to ${sources.maxBytesPerCall}`);
      return crypto.randomBytes(size);
    },
    'crypto.randomUUID': () => crypto.randomUUID(),
    'crypto.randomInt': (low, high) => {
      if (high <= low || high - low > maxPick) throw rangeError(`max - min must be from 1 to ${maxPick}`);
      return crypto.randomInt(low, high);
    },
    'crypto.timingSafeEqual': (left, right) => {
      const [first, second] = [boundedBytes(left, 'the first buffer'), boundedBytes(right, 'the second buffer')];
      if (first.length !== second.length) throw rangeError('Input buffers must have the same byte length');
      return crypto.timingSafeEqual(first, second);
    },
    'crypto.pbkdf2': (passwordValue, saltValue, iterations, keyLength, name) => {
      const [password, salt] = [boundedBytes(passwordValue, 'the password'), boundedBytes(saltValue, 'the salt')];
      const digest = digestOf(name);
      if (digest === undefined) return undefined;
      if (keyLength > sources.maxBytesPerCall) throw tooManyBytes(keyLength);
      checkRounds('a pbkdf2 derivation', iterations, keyLength, digestSizes[digest], salt.length);
      return keyLength === 0 ? Buffer.alloc(0) : crypto.pbkdf2Sync(password, salt, iterations, keyLength, digest);
    },
    'crypto.scrypt': (passwordValue, saltValue, keyLength, cost, blockSize, parallel) => {
      const [password, salt] = [boundedBytes(passwordValue, 'the password'), boundedBytes(saltValue, 'the salt')];
      if (!Number.isInteger(Math.log2(cost)) || cost < 2) throw rangeError('Invalid scrypt params');
      if (keyLength > sources.maxBytesPerCall) throw tooManyBytes(keyLength);
      if (cost * blockSize * parallel > sources.maxScryptCost) {
        throw rangeError(`scrypt's cost N × r × p, ${cost} × ${blockSize} × ${parallel}, is more than the ${sources.maxScryptCost} one call may run here`);
      }
      const memory = 128 * cost * blockSize;
      if (memory > sources.maxBytesPerCall) {
        throw rangeError(`scrypt with N of ${cost} and r of ${blockSize} needs ${memory} bytes of memory, more than the ${sources.maxBytesPerCall} one call may use here`);
      }
      const mixed = 128 * blockSize * parallel;
      checkRounds("scrypt's first pbkdf2 step", 1, mixed, 32, salt.length);
      checkRounds("scrypt's last pbkdf2 step", 1, keyLength, 32, mixed);
      if (keyLength === 0) return Buffer.alloc(0);
      return crypto.scryptSync(password, salt, keyLength, { N: cost, r: blockSize, p: parallel, maxmem: 2 * memory + 2 * mixed + (1 << 20) });
    },
    'crypto.cipherInfo': (name) => {
      const spec = Object.hasOwn(sources.cipherModes, name.toLowerCase()) ? sources.cipherModes[name.toLowerCase()] : undefined;
      return spec === undefined ? undefined : { mode: spec[0], keyLength: spec[1] };
    },
    'crypto.cbc': (keyValue, ivValue, dataValue, decrypt, last) => {
      const key = boundedBytes(keyValue, 'the key');
      const name = aesName(key, 'cbc');
      const iv = ivOf(ivValue, 16, 16);
      const data = boundedBytes(dataValue, 'the data');
      if (data.length % 16 !== 0 && (decrypt || !last)) {
        throw rangeError(`CBC works in whole blocks of 16 bytes, and was given ${data.length}`);
      }
      const cipher = decrypt ? crypto.createDecipheriv(name, key, iv) : crypto.createCipheriv(name, key, iv);
      cipher.setAutoPadding(last === true);
      try {
        return Buffer.concat([cipher.update(data), cipher.final()]);
      } catch (error) {
        if (decrypt && last) return undefined;
        throw error;
      }
    },
    'crypto.ctr': (keyValue, ivValue, offset, dataValue) =>
      counterXOR(boundedBytes(keyValue, 'the key'), ivOf(ivValue, 16, 16), offset, boundedBytes(dataValue, 'the data'), false),
    'crypto.gcm': (keyValue, ivValue, offset, dataValue) => {
      const [key, iv, data] = [boundedBytes(keyValue, 'the key'), ivOf(ivValue, 1, 128), boundedBytes(dataValue, 'the data')];
      if (offset + data.length > sources.maxBytesPerCall) throw tooManyBytes(offset + data.length);
      return counterXOR(key, gcmCounter(key, iv), offset, data, true);
    },
    'crypto.gcmTag': (keyValue, ivValue, aadValue, plaintextValue, length) => {
      const [key, iv] = [boundedBytes(keyValue, 'the key'), ivOf(ivValue, 1, 128)];
      if (!validTag(length)) throw typeError('Invalid authentication tag length: ' + length);
      return gcmTagOf(key, iv, boundedBytes(aadValue, 'the additional data'), boundedBytes(plaintextValue, 'the message')).subarray(0, length);
    },
    'crypto.gcmCheck': (keyValue, ivValue, aadValue, ciphertextValue, tagValue) => {
      const [key, iv, tag] = [boundedBytes(keyValue, 'the key'), ivOf(ivValue, 1, 128), boundedBytes(tagValue, 'the tag')];
      if (!validTag(tag.length)) throw typeError('Invalid authentication tag length: ' + tag.length);
      const plaintext = counterXOR(key, gcmCounter(key, iv), 0, boundedBytes(ciphertextValue, 'the message'), true);
      const full = gcmTagOf(key, iv, boundedBytes(aadValue, 'the additional data'), plaintext);
      return crypto.timingSafeEqual(full.subarray(0, tag.length), tag);
    },
  });

  // ---- Natives: Intl ---------------------------------------------------------------------------

  // The module's own Intl stays in front (js/modules/intl.js), with the
  // workflow's zone and the locales goja answers for; behind it is V8's.
  // Formatters are kept, since making one costs far more than using it.
  const { DateTimeFormat, NumberFormat, Collator, Locale, getCanonicalLocales } = Intl;
  const dateMethods = { any: Date.prototype.toLocaleString, date: Date.prototype.toLocaleDateString, time: Date.prototype.toLocaleTimeString };
  const formatters = new Map();

  function formatter(key, make) {
    let made = formatters.get(key);
    if (made === undefined) {
      made = make();
      if (formatters.size >= 256) formatters.delete(formatters.keys().next().value);
      formatters.set(key, made);
    }
    return made;
  }

  function canonical(list) {
    const names = [];
    for (let index = 0; index < list.length; index++) names[index] = list[index];
    return getCanonicalLocales(names);
  }

  // The four American rules named for their abbreviations are links to cities
  // since tzdata 2024b, and are named as they are; older V8s keep them apart.
  const linkedZones = { EST5EDT: 'America/New_York', CST6CDT: 'America/Chicago', MST7MDT: 'America/Denver', PST8PDT: 'America/Los_Angeles' };
  function linked(name) {
    const upper = String(name).toUpperCase();
    return Object.hasOwn(linkedZones, upper) ? linkedZones[upper] : name;
  }

  function canonicalZone(given) {
    const name = linked(given);
    return new DateTimeFormat('en-US', { timeZone: name }).resolvedOptions().timeZone;
  }

  const dateFields = ['weekday', 'era', 'year', 'month', 'day', 'dayPeriod', 'hour', 'minute', 'second', 'fractionalSecondDigits', 'timeZoneName'];
  const copied = ['hour12', 'hourCycle', 'dateStyle', 'timeStyle', 'timeZone', ...dateFields];

  // plain copies the module's record, an object of the VM's, into this realm.
  function plain(record, names) {
    const out = {};
    for (const name of names) if (record[name] !== undefined) out[name] = record[name];
    return out;
  }

  function dateFormatter(pattern) {
    return formatter('date' + pattern, () => {
      const [locale, options] = JSON.parse(pattern);
      return new DateTimeFormat(locale, options);
    });
  }

  function dateTimeFormat(list, record) {
    const requested = canonical(list);
    const locale = requested.length === 0 ? new Locale('en-US') : new Locale(requested[0]);
    if (locale.language !== 'en' || ![undefined, 'Latn'].includes(locale.script) || ![undefined, 'US', 'CA', 'GB'].includes(locale.region)) {
      throw rangeError(`date formatting in locale ${requested[0]} is not supported`);
    }
    for (const [name, only] of [['calendar', 'gregory'], ['numberingSystem', 'latn']]) {
      if (record[name] !== undefined && record[name] !== only) throw rangeError(`the ${name} ${record[name]} is not supported; only ${only} is`);
      if (locale[name] !== undefined && locale[name] !== only) throw rangeError(`the locale ${requested[0]} asks for ${locale[name]}, which is not supported`);
    }
    const options = plain(record, copied);
    options.timeZone = linked(options.timeZone ?? record.defaultZone);
    const { required, defaults } = record;
    const styled = options.dateStyle !== undefined || options.timeStyle !== undefined;
    if (styled && dateFields.every((name) => options[name] === undefined)) {
      if (required === 'date' && options.timeStyle !== undefined) throw typeError('Invalid option : timeStyle');
      if (required === 'time' && options.dateStyle !== undefined) throw typeError('Invalid option : dateStyle');
    }
    // The defaults ToDateTimeOptions fills in for Date's own methods.
    const asked = (names) => names.some((name) => options[name] !== undefined);
    const defaulted = !styled && !(required !== 'time' && asked(['weekday', 'year', 'month', 'day'])) &&
      !(required !== 'date' && asked(['dayPeriod', 'hour', 'minute', 'second', 'fractionalSecondDigits']));
    const picky = options.hour12 !== undefined || options.hourCycle !== undefined || locale.hourCycle !== undefined;
    const name = locale.toString();
    if (defaulted && defaults !== 'date') {
      // An hour V8 fills in itself is not always written as one that was asked
      // for, so where an hour cycle is named the Date method is used itself.
      if (picky) {
        const method = dateMethods[required];
        const zone = canonicalZone(options.timeZone);
        apply(method, new Date(0), [name, options]);
        return { pattern: 'method' + JSON.stringify([required, name, options]), zone: options.timeZone, locale: name, timeZone: zone };
      }
      options.hour = options.minute = options.second = 'numeric';
    }
    if (defaulted && defaults !== 'time') options.year = options.month = options.day = 'numeric';
    const pattern = JSON.stringify([name, options]);
    return { ...dateFormatter(pattern).resolvedOptions(), pattern, zone: options.timeZone };
  }

  // spaced writes the narrow no-break space some CLDR versions put before AM
  // and PM as the plain space Node's format has always printed.
  const spaced = (text) => text.replaceAll('\u202f', ' ');
  const flat = (parts) => parts.flatMap(({ type, value }) => [type, spaced(value)]);

  function formatDate(pattern, zone, time, asParts) {
    if (pattern.startsWith('method')) {
      const [required, name, options] = JSON.parse(pattern.slice(6));
      return spaced(apply(dateMethods[required], new Date(time), [name, options]));
    }
    return asParts ? flat(dateFormatter(pattern).formatToParts(time)) : spaced(dateFormatter(pattern).format(time));
  }

  const numberFields = ['numberingSystem', 'style', 'currency', 'currencyDisplay', 'currencySign', 'notation', 'minimumIntegerDigits',
    'minimumFractionDigits', 'maximumFractionDigits', 'minimumSignificantDigits', 'maximumSignificantDigits', 'roundingIncrement',
    'roundingMode', 'roundingPriority', 'trailingZeroDisplay', 'useGrouping', 'signDisplay'];

  const currencyNames = new Intl.DisplayNames('en', { type: 'currency', fallback: 'none' });

  function numberFormatter(list, record) {
    const requested = canonical(list);
    const options = plain(record, numberFields);
    return formatter('number' + JSON.stringify([requested, options]), () => {
      // What goja's Intl refuses by name is refused here too.
      if (options.style === 'unit') throw rangeError('the unit style of Intl.NumberFormat is not supported');
      if (options.style === 'currency') {
        if (options.currency === undefined) throw typeError('Currency code is required with currency style.');
        const code = options.currency.toUpperCase();
        if (!sources.currencies.includes(code) && /^[A-Z]{3}$/.test(code) && currencyNames.of(code) !== undefined) throw rangeError(`the currency ${code} is not supported`);
        if (options.currencyDisplay === 'name') throw rangeError('currencyDisplay name is not supported; use symbol, narrowSymbol or code');
        if (options.currencySign !== 'standard') throw rangeError(`currencySign ${options.currencySign} is not supported`);
      }
      if (options.notation !== 'standard') throw rangeError(`notation ${options.notation} is not supported`);
      if (options.roundingIncrement !== 1) throw rangeError(`roundingIncrement ${options.roundingIncrement} is not supported`);
      if (options.roundingPriority !== 'auto') throw rangeError(`roundingPriority ${options.roundingPriority} is not supported`);
      const locale = requested.length === 0 ? 'en-US' : requested[0];
      const { language, region } = new Locale(locale);
      if (options.style === 'currency' && !sources.currencyLocales.includes(region === undefined ? language : language + '-' + region)) {
        throw rangeError(`currency formatting in locale ${locale} is not supported`);
      }
      const own = new NumberFormat(new Locale(locale).baseName).resolvedOptions().numberingSystem;
      for (const numbering of [new Locale(locale).numberingSystem, options.numberingSystem]) {
        if (numbering !== undefined && numbering !== own) {
          throw rangeError(`the numbering system ${numbering} is not supported; locale ${locale} uses ${own}`);
        }
      }
      return new NumberFormat(locale, options);
    });
  }

  function compare(left, right, list, record) {
    const requested = canonical(list);
    const options = plain(record, ['usage', 'collation', 'numeric', 'caseFirst', 'sensitivity', 'ignorePunctuation']);
    const collator = formatter('compare' + JSON.stringify([requested, options]), () => {
      if ((options.usage ?? 'sort') !== 'sort') throw rangeError(`collation usage ${options.usage} is not supported`);
      if (options.ignorePunctuation) throw rangeError('ignorePunctuation is not supported');
      if ((options.caseFirst ?? 'false') !== 'false') throw rangeError(`caseFirst ${options.caseFirst} is not supported`);
      const kind = requested.length > 0 ? new Locale(requested[0]).collation : undefined;
      if (kind !== undefined && kind !== 'standard') throw rangeError(`the collation ${kind} is not supported`);
      return new Collator(requested.length > 0 ? requested[0] : 'en-US', options);
    });
    return collator.compare(left, right);
  }

  Object.assign(natives, {
    'intl.locales': canonical,
    'intl.zone': canonicalZone,
    'intl.dateTimeFormat': dateTimeFormat,
    'intl.formatDate': formatDate,
    'intl.numberFormat': (list, record) => numberFormatter(list, record).resolvedOptions(),
    'intl.formatNumber': (list, record, value, asParts, isBigInt) => {
      if (typeof value === 'string' && value.length > 10000) {
        throw rangeError(`a number written in ${value.length} characters is more than the 10000 one call may format here`);
      }
      const format = numberFormatter(list, record);
      const exact = isBigInt ? BigInt(value) : value;
      return asParts ? format.formatToParts(exact).flatMap((part) => [part.type, part.value]) : format.format(exact);
    },
    'intl.compare': compare,
    'intl.weekInfo': (name) => {
      const locale = new Locale(canonical([name])[0]);
      const { firstDay, weekend } = typeof locale.getWeekInfo === 'function' ? locale.getWeekInfo() : locale.weekInfo;
      return { firstDay, weekend };
    },
  });

  // ---- The bridge into the VM --------------------------------------------------------------------

  // What crosses is a list whose first entry says what the second is; see
  // answered in context.js.
  function crossing(value) {
    if (Buffer.isBuffer(value)) return ['value', intoVM(value)];
    if (value !== null && typeof value === 'object' && !job.tokens.has(value)) return ['json', JSON.stringify(value)];
    return ['value', value];
  }

  // intoVM copies bytes into an ArrayBuffer of the VM's own.
  function intoVM(bytes) {
    const buffer = new job.vm.glue.ArrayBuffer(bytes.length);
    new Uint8Array(buffer).set(bytes);
    return buffer;
  }

  function guarded(work) {
    try {
      return crossing(work());
    } catch (error) {
      if (error instanceof Fault) return ['throw', error.name, error.message, error.code];
      const name = error instanceof RangeError ? 'RangeError' : error instanceof TypeError ? 'TypeError' : 'Error';
      return ['throw', name, String(error && error.message), error && error.code];
    }
  }

  const urls = new WeakMap();
  const searches = new WeakMap();
  const invalidThis = (name) => new Fault('TypeError', `Value of "this" must be of type ${name}`, 'ERR_INVALID_THIS');
  function urlOf(self) {
    const known = urls.get(self);
    if (known === undefined) throw invalidThis('URL');
    return known;
  }
  function searchOf(self) {
    const known = searches.get(self);
    if (known === undefined) throw invalidThis('URLSearchParams');
    return known;
  }
  const defined = (values) => (values[values.length - 1] === undefined ? values.slice(0, -1) : values);
  const urlOperations = {
    'url.new': (self, [input, base]) => {
      urls.set(self, new NodeURL(input, base));
    },
    'url.get': (self, [name]) => urlOf(self)[name],
    'url.set': (self, [name, value]) => {
      urlOf(self)[name] = value;
    },
    'params.of': (self, [url]) => {
      searches.set(self, urlOf(url).searchParams);
    },
    'params.new': (self, [text]) => {
      searches.set(self, new NodeURLSearchParams(text));
    },
    'params.pairs': (self, [pairs]) => {
      const search = new NodeURLSearchParams();
      for (let index = 0; index < pairs.length; index += 2) search.append(pairs[index], pairs[index + 1]);
      searches.set(self, search);
    },
    'params.append': (self, [name, value]) => searchOf(self).append(name, value),
    'params.set': (self, [name, value]) => searchOf(self).set(name, value),
    'params.delete': (self, args) => searchOf(self).delete(...defined(Array.from(args))),
    'params.get': (self, [name]) => searchOf(self).get(name),
    'params.getAll': (self, [name]) => searchOf(self).getAll(name),
    'params.has': (self, args) => searchOf(self).has(...defined(Array.from(args))),
    'params.sort': (self) => searchOf(self).sort(),
    'params.toString': (self) => searchOf(self).toString(),
    'params.size': (self) => searchOf(self).size,
    'params.list': (self) => [...searchOf(self)],
  };

  function urlCall(operation, self, args) {
    try {
      const value = urlOperations[operation](self, args);
      return value !== null && typeof value === 'object' ? ['json', JSON.stringify(value)] : ['value', value];
    } catch (error) {
      if (error instanceof Fault) return ['throw', error.name, error.message, error.code];
      return ['throw', 'TypeError', String(error.message), error.code, error.input];
    }
  }

  const bridge = Object.freeze({
    __proto__: null,
    native: (name, args) => guarded(() => {
      if (!Object.hasOwn(natives, name)) throw typeError('jsrun: no native named ' + name);
      return natives[name](...Array.from(args));
    }),
    learn(text) {
      removals = JSON.parse(text);
    },
    url: urlCall,
    node(name) {
      const { m, blob } = ask({ method: 'node', name });
      return m.found ? blob.toString('utf8') : null;
    },
    items(name, index) {
      const { m, blob } = ask({ method: 'items', name, index });
      for (const id of m.files ?? []) job.files.add(id);
      return m.found ? blob.toString('utf8') : null;
    },
    pair(name, index) {
      const { m } = ask({ method: 'pair', name, index });
      if (m.index < 0) return m.reason || '';
      return m.reason ? -1 - m.index : m.index;
    },
    previous: (index) => ask({ method: 'previous', index }).blob.toString('utf8'),
    query: (data, query) => guarded(() => {
      const bytes = Buffer.from(data, 'utf8');
      if (bytes.length > sources.maxQueryBytes) {
        throw new Fault('Error', `$jmespath(): the data is more than ${sizeText(sources.maxQueryBytes)} as JSON; query a part of it`);
      }
      // One this long is refused for its length, which its start says as well.
      const { m, blob } = ask({ method: 'query', name: query.slice(0, 1 << 16) }, bytes);
      if (m.reason) throw new Fault('Error', m.reason);
      return blob.toString('utf8');
    }),
    staticData: (kind) => guarded(() => {
      const { m, blob } = ask({ method: 'static', name: kind });
      if (m.reason) throw new Fault('Error', m.reason);
      return blob.toString('utf8');
    }),
    console: (level, text) => printed(level, text),
    call: (request, bytes) => startCall(request, bytes),
    library: (name) => job.vm.libraries[name],
    timerStart: (id, delay, fire) => guarded(() => startTimer(id, delay, fire)),
    timerCancel(id) {
      job.timers.delete(id);
    },
  });

  // ---- Limits ------------------------------------------------------------------------------------------

  // A run's failure, as wire.go's WireError has it.
  class Failure {
    constructor(wire) {
      this.wire = wire;
    }
  }
  const limit = (cause, detail) => new Failure({ kind: 'limit', cause, detail });
  const invalid = (detail) => limit('invalidReturn', detail);
  const named = (cause) => limit(cause, job.words[cause]);

  // stop ends the job with a limit the code hit while it was running. Nothing
  // short of the time limit can take the code off the stack, so it is refused
  // everything from here on, and the first reason is the one reported.
  function stop(failure) {
    job.stopped ??= failure;
  }

  function sizeText(size) {
    if (size >= 1 << 20 && size % (1 << 20) === 0) return size / (1 << 20) + ' MiB';
    if (size >= 1 << 10 && size % (1 << 10) === 0) return size / (1 << 10) + ' KiB';
    return size + ' B';
  }

  // cut is text's first size bytes, less a character they would split.
  function cut(text, size) {
    const bytes = Buffer.from(text, 'utf8');
    if (bytes.length <= size) return text;
    let end = size;
    while (end > 0 && (bytes[end] & 0xc0) === 0x80) end--;
    return bytes.toString('utf8', 0, end);
  }

  function printed(level, text) {
    if (job.truncated) return false;
    const size = Buffer.byteLength(text) + 1;
    const line = (kept) => job.console.push({ Level: level, Text: kept, At: new Date().toISOString() });
    if (job.printedBytes + size > job.limits.MaxConsoleBytes) {
      const room = job.limits.MaxConsoleBytes - job.printedBytes - 1;
      if (room > 0) line(cut(text, room));
      job.printedBytes = job.limits.MaxConsoleBytes;
      job.truncated = true;
      return false;
    }
    job.printedBytes += size;
    line(text);
    return true;
  }

  function startCall(text, bytes) {
    if (job.stopped !== undefined) return 0;
    if (++job.hostCalls > job.limits.MaxHostCalls) {
      stop(named('hostCalls'));
      return 0;
    }
    const request = JSON.parse(text);
    const data = bytes === undefined || bytes === null ? Buffer.alloc(0) : bytesOf(bytes, "a helper's data");
    if (data.length > sources.maxFileBytes) {
      const what = request.method === 'httpRequest' ? 'a request body' : 'a file';
      stop(limit('file', `code handled ${what} of ${sizeText(data.length)}, more than the ${sizeText(sources.maxFileBytes)} one helper call may move`));
      return 0;
    }
    const id = ++lastID;
    job.calls.add(id);
    writeFrame({ type: 'call', nonce: job.nonce, id, index: 0, method: 'helper', request }, data);
    return id;
  }

  // ---- The clock and the timers --------------------------------------------------------------------------

  // The clock runs while the code can run and is paused while it waits on
  // nothing but the server, as internal/jsrun's is.
  const clock = {
    start() {
      if (job.since === undefined) job.since = now();
    },
    pause() {
      if (job.since !== undefined) job.used += now() - job.since;
      job.since = undefined;
    },
    left() {
      return job.budget - job.used - (job.since === undefined ? 0 : now() - job.since);
    },
  };

  function startTimer(id, delay, fire) {
    if (job.timers.size >= sources.maxTimers) throw rangeError(`the code has more than ${sources.maxTimers} timers waiting at once`);
    const wait = delay < 1 || delay > 2147483647 ? 1 : Math.trunc(delay);
    job.timers.set(id, { id, due: now() + wait, order: ++job.armed, fire });
    return undefined;
  }

  function nextTimer() {
    let first;
    for (const timer of job.timers.values()) {
      if (first === undefined || timer.due < first.due || (timer.due === first.due && timer.order < first.order)) first = timer;
    }
    return first;
  }

  const pillow = new Int32Array(new SharedArrayBuffer(4));
  const sleep = (milliseconds) => Atomics.wait(pillow, 0, 0, milliseconds);

  // nextEvent waits for the next thing the code can go on from, a helper's
  // answer or a timer, and returns the work to do in the VM.
  function nextEvent() {
    for (;;) {
      const reply = job.answers.shift();
      if (reply !== undefined) return settling(reply);
      const timer = nextTimer();
      if (timer === undefined) {
        clock.pause();
        arrived(readFrame());
        clock.start();
        continue;
      }
      if (clock.left() <= 0) throw named('time');
      const wait = timer.due - now();
      if (wait <= 0) {
        job.timers.delete(timer.id);
        return () => job.vm.glue.fire(timer.fire, timer.id);
      }
      const nap = Math.min(wait, clock.left());
      if (job.calls.size === 0) {
        sleep(nap);
        continue;
      }
      // Waiting for both, the worker can only read, so the server is asked to
      // write once the timer is due.
      if (job.wake === 0 || job.wakeAt > timer.due) {
        job.wake = ++lastID;
        job.wakeAt = timer.due;
        writeFrame({ type: 'call', nonce: job.nonce, id: job.wake, method: 'wait', index: Math.ceil(nap) });
      }
      arrived(readFrame());
    }
  }

  // settling hands a helper's answer to the code, or stops it for a named
  // limit.
  function settling({ id, answer, blob }) {
    if (answer.error) {
      stop(new Failure(answer.error));
      return () => {};
    }
    if (answer.file) job.files.add(answer.file.id);
    const text = (value) => (value === undefined ? undefined : JSON.stringify(value));
    return () => job.vm.glue.settle(id, answer.failure || undefined, text(answer.http), text(answer.file), intoVM(blob));
  }

  // ---- Running the code ------------------------------------------------------------------------------------

  const enterName = 'kilasflowEnter';
  let entry;
  Object.defineProperty(globalThis, enterName, { value: () => entry(), enumerable: false });
  const enterScript = new vm.Script(enterName + '()', { filename: 'kilasflow:enter' });
  const drainScript = new vm.Script('0', { filename: 'kilasflow:drain' });

  // enter runs work with the rest of the job's time, stopping it, wherever it
  // is, when that is gone.
  function enter(work) {
    const left = clock.left();
    if (left <= 0) throw named('time');
    entry = work;
    try {
      return enterScript.runInThisContext({ timeout: Math.max(1, Math.ceil(left)) });
    } catch (error) {
      if (error !== null && typeof error === 'object' && !(error instanceof Failure) && error.code === 'ERR_SCRIPT_EXECUTION_TIMEOUT') {
        throw job.stopped ?? named('time');
      }
      throw error;
    } finally {
      entry = undefined;
    }
  }

  // drain runs the VM's promise jobs, as goja does whenever an entry returns.
  const drain = () => drainScript.runInContext(job.vm.context);

  // The user's own frames in a V8 stack. The wrapper's own sit on its prelude
  // and trailer lines. goja names no frame of a function that only awaits, so
  // V8's are set aside.
  const awaitingFrame = /\n\s+at async [^\n]*/g;
  const userFrame = /(?:^|[\s(])Code:(\d+):(\d+)\)?/g;

  // thrown describes what the code threw. It runs the code's own getters, so
  // it is called where the clock and the timeout reach.
  function thrown(value) {
    let words;
    try {
      job.vm.glue.describe(value, (kind, name, message, stack, isRange) => {
        words = { kind, name, message, stack, isRange };
      });
    } catch {
      return new Failure({ kind: 'script', script: script('', 'the code threw a value that cannot be shown as text') });
    }
    if (words.kind === 'output') return named('output');
    if (words.kind === 'invalid') return invalid(words.message);
    // goja's own stack overflow cannot be caught. V8's can, and is a limit
    // only once nothing did.
    if (words.isRange && words.message === 'Maximum call stack size exceeded') return named('callDepth');
    // The kernel would give the process no more: see dataLimit in node.go.
    if (words.isRange && words.message === 'Array buffer allocation failed') return named('memory');
    const failure = script(words.name ?? '', words.message ?? '');
    for (const [, lineText, columnText] of (words.stack ?? '').replace(awaitingFrame, '').matchAll(userFrame)) {
      const line = Number(lineText);
      if (line <= 1 || line - 1 > job.lines) continue;
      if (failure.Line === 0) {
        failure.Line = line - 1;
        failure.Column = Number(columnText);
      }
      if (failure.Stack.length < 32) failure.Stack.push(`${line - 1}:${columnText}`);
    }
    if (failure.Stack.length === 0) failure.Stack = null;
    return new Failure({ kind: 'script', script: failure });
  }

  function script(name, message) {
    const kept = cut(message, 4 << 10);
    return { Name: name, Message: kept === message ? message : kept + '…', Line: 0, Column: 0, ItemIndex: -1, Stack: [], Uncaught: false };
  }

  // failed turns anything caught around the VM into a Failure. What is not
  // one was thrown in the VM.
  function failed(error) {
    return error instanceof Failure ? error : thrown(error);
  }

  // The rejections nothing handled. Node looks for them when its queue of
  // ticks runs, which here is when the job loop asks.
  let unhandled = [];
  process.on('unhandledRejection', (reason) => {
    unhandled.push(reason);
  });
  function firstUnhandled() {
    unhandled = [];
    drainTicks();
    return unhandled;
  }

  function uncaught(failure) {
    if (failure.wire.kind === 'script') failure.wire.script.Uncaught = true;
    return failure;
  }

  function whereReturned(index) {
    return job.eachItem ? 'the returned value' : 'item ' + index;
  }

  const inlineAlphabet = /^(?:[A-Za-z0-9+/]*|[A-Za-z0-9_-]*)$/;
  const mediaType = /^[^\s()<>@,;:\\"/[\]?=]+(?:\/[^\s()<>@,;:\\"/[\]?=]+)?\s*(?:;.*)?$/s;

  // checkFiles is internal/jsrun's checkFiles: a returned file must be one
  // the node was given or stored, or be given inline as base64. It returns how
  // many are inline. The server checks all of it again.
  function checkFiles(text) {
    if (!text.includes('"binary":{"')) return 0;
    let inline = 0;
    const byBytes = (left, right) => Buffer.compare(Buffer.from(left), Buffer.from(right));
    JSON.parse(text).forEach((item, index) => {
      for (const property of Object.keys(item.binary ?? {}).sort(byBytes)) {
        const file = item.binary[property];
        const subject = `${whereReturned(index)} has a binary ${JSON.stringify(property)}`;
        const isObject = file !== null && typeof file === 'object' && !Array.isArray(file);
        if (isObject && Object.hasOwn(file, 'id') && file.id) {
          if (typeof file.id !== 'string' || !job.files.has(file.id)) {
            throw invalid(subject + ' naming a file this node was not given and did not store');
          }
          continue;
        }
        if (!isObject || typeof file.data !== 'string') {
          throw invalid(subject + ' that is neither a file reference nor a file given inline; a binary entry can pass on a file the node ' +
            "was given or stored with prepareBinaryData, or give a file's bytes as base64 text in data");
        }
        const clean = file.data.replace(/[ \t\r\n\f\v]/g, '').replace(/=+$/, '');
        if (!inlineAlphabet.test(clean) || clean.length % 4 === 1) throw invalid(subject + ' whose data is not base64 text');
        const size = Math.floor((clean.length * 3) / 4);
        if (size > sources.maxFileBytes) {
          throw limit('file', `code handled a file of ${sizeText(size)}, more than the ${sizeText(sources.maxFileBytes)} one helper call may move`);
        }
        for (const field of ['fileName', 'mimeType']) {
          if (file[field] !== undefined && file[field] !== null && typeof file[field] !== 'string') throw invalid(`${subject} whose ${field} is not text`);
        }
        if (file.mimeType && file.mimeType.trim() !== '' && !mediaType.test(file.mimeType.trim())) {
          throw invalid(`${subject} whose mimeType ${JSON.stringify(file.mimeType)} is not a media type`);
        }
        inline++;
      }
    });
    return inline;
  }

  // collect takes the settled call's result, in the entry it settled in.
  function collect(index, remaining) {
    const { glue } = job.vm;
    if (job.stopped !== undefined) throw job.stopped;
    if (glue.state() === 2) throw thrown(glue.thrown());
    let text;
    try {
      text = glue.finish(job.eachItem, index, job.count, remaining);
    } catch (error) {
      throw thrown(error);
    }
    if (job.stopped !== undefined) throw job.stopped;
    const bytes = Buffer.from(text, 'utf8');
    if (bytes.length > remaining) throw named('output');
    const inline = checkFiles(text);
    job.hostCalls += inline;
    if (inline > 0 && job.hostCalls > job.limits.MaxHostCalls) throw limit('hostCalls', job.words.inlineHostCalls);
    return bytes;
  }

  // forItem names the item a per-item failure happened on.
  function forItem(failure, index) {
    const { wire } = failure;
    if (wire.kind === 'script' && !wire.script.Uncaught) wire.script.ItemIndex = index;
    if (wire.kind === 'limit' && wire.cause === 'invalidReturn') wire.detail += ` [for item ${index}]`;
    return failure;
  }
  const itemScoped = ({ wire }) => (wire.kind === 'script' ? !wire.script.Uncaught : wire.kind === 'limit' && wire.cause === 'invalidReturn');

  // failureText is the failure as Go words it, whose size counts against the
  // output when the run goes on past it.
  function failureText({ wire }) {
    if (wire.kind !== 'script') return wire.detail;
    const { Name, Message, Line, ItemIndex } = wire.script;
    const place = Line > 0 ? ` [line ${Line}, for item ${ItemIndex}]` : ` [for item ${ItemIndex}]`;
    return (Name === '' ? '' : Name + ': ') + Message + place;
  }

  // runCalls calls the code for every item, or once for all of them. Items
  // whose promise settles at once share an entry, because each entry costs a
  // watchdog thread; each still has its promise jobs run to the end before the
  // next begins.
  function runCalls(body, outputs, failures) {
    const { glue } = job.vm;
    const calls = job.eachItem ? job.count : 1;
    let index = 0;
    let started = false;
    let remaining = job.limits.MaxOutputBytes;
    const settle = (work) => {
      try {
        const bytes = work();
        outputs.push(bytes);
        remaining -= bytes.length;
      } catch (error) {
        let failure = failed(error);
        if (job.eachItem) failure = forItem(failure, index);
        if (!job.continues || !itemScoped(failure)) throw failure;
        remaining -= Buffer.byteLength(failureText(failure));
        if (remaining < 0) throw named('output');
        failures.push({ index, error: failure.wire });
        outputs.push(Buffer.alloc(0));
      }
      index++;
      started = false;
    };
    // advance goes on until a call is left waiting, or all are done.
    const advance = () => {
      while (index < calls) {
        if (!started) {
          if (job.eachItem) job.hostCalls = 0;
          started = true;
          glue.begin(body, index);
          drain();
        }
        if (job.stopped === undefined && glue.state() === 0) return;
        settle(() => collect(index, remaining));
        if (clock.left() <= 0) throw named('time');
      }
    };
    enter(advance);
    while (index < calls) {
      const [reason] = firstUnhandled();
      if (unhandled.length > 0) throw enter(() => uncaught(thrown(reason)));
      if (job.timers.size === 0 && job.calls.size === 0 && job.answers.length === 0) {
        throw named('neverSettles');
      }
      const event = nextEvent();
      enter(() => {
        try {
          event();
          drain();
        } catch (error) {
          throw uncaught(failed(error));
        }
        advance();
      });
    }
  }

  // staticData writes back the static data the code was handed.
  function staticData() {
    let kept;
    enter(() => {
      for (const kind of ['global', 'node']) {
        if (!job.vm.glue.handed(kind)) continue;
        let text;
        try {
          text = job.vm.glue.staticData(kind, sources.maxStaticDataBytes);
        } catch (error) {
          const failure = thrown(error);
          throw failure.wire.cause === 'output' ? named('staticData') : failure;
        }
        if (text !== undefined && Buffer.byteLength(text) > sources.maxStaticDataBytes) throw named('staticData');
        if (text === undefined || text[0] !== '{') throw invalid(`the ${kind} static data is no longer an object`);
        kept ??= {};
        kept[kind] = text;
      }
    });
    if (job.stopped !== undefined) throw job.stopped;
    if (clock.left() <= 0) throw named('time');
    return kept;
  }

  // ---- VMs ----------------------------------------------------------------------------------------------------

  const compile = (name, text) => new vm.Script(text, { filename: name });
  const contextScript = compile('kilasflow:context', sources.context);
  const runtimeScript = compile('kilasflow:runtime', sources.runtime);
  const moduleScripts = sources.order.map((name) => [name, compile('kilasflow:' + name, sources.modules[name])]);
  const libraryScripts = Object.keys(sources.libraries).map((name) => [name, compile(name, sources.libraries[name])]);

  // removals are the built-ins goja does not have, once a VM worked them out.
  let removals;

  // makeVM builds a VM up to the point where a job's data is needed. Every job
  // has its own, used once.
  function makeVM() {
    const context = vm.createContext(vm.constants.DONT_CONTEXTIFY, { microtaskMode: 'afterEvaluate', codeGeneration: { strings: true, wasm: false } });
    const glue = contextScript.runInContext(context)(bridge, sources.surface, removals);
    glue.adopt(runtimeScript.runInContext(context));
    for (const [name, factory] of moduleScripts) glue.factory(name, factory.runInContext(context));
    const libraries = {};
    for (const [name, library] of libraryScripts) libraries[name] = library.runInContext(context);
    return { context, glue, libraries };
  }

  // Compiled bodies, the most recently used last. A script holds no state of
  // any VM.
  const bodies = new Map();
  let bodyCharacters = 0;

  function compiled(text) {
    let found = bodies.get(text);
    if (found !== undefined) {
      bodies.delete(text);
      bodies.set(text, found);
      return found;
    }
    try {
      found = new vm.Script(text, { filename: 'Code' });
    } catch (error) {
      if (!(error instanceof SyntaxError)) throw error;
      // What the server's parser let through and V8 does not: the stack names
      // the wrapped line, and points at the column.
      const [, lineText] = /^Code:(\d+)/.exec(error.stack) ?? [0, '0'];
      const pointer = error.stack.split('\n')[2] ?? '';
      const line = Math.min(Math.max(Number(lineText) - 1, 0), job.lines);
      throw new Failure({ kind: 'syntax', syntax: { Message: error.message, Line: line, Column: pointer.indexOf('^') + 1 } });
    }
    bodies.set(text, found);
    bodyCharacters += text.length;
    for (const [oldest] of bodies) {
      if (bodies.size <= 512 && bodyCharacters <= 16 << 20) break;
      bodies.delete(oldest);
      bodyCharacters -= oldest.length;
    }
    return found;
  }

  // ---- What jobs leave behind ----------------------------------------------------------------------------------------

  // Every job has a VM of its own, and the one before is garbage. V8 clears it
  // away once the heap is nearly full. A job that then makes much finds no room,
  // and is stopped for memory that others left. So the worker clears up between
  // two jobs, once they have used half of what there was for them.
  const collectGarbage = (() => {
    v8.setFlagsFromString('--expose-gc');
    const found = vm.runInNewContext('gc');
    // The VMs of jobs are made without it.
    v8.setFlagsFromString('--no-expose-gc');
    return found;
  })();
  const ceiling = Number(/^--max-old-space-size=(\d+)$/m.exec(process.execArgv.join('\n'))[1]) * 2 ** 20;
  const noJobs = v8.getHeapStatistics().number_of_native_contexts;
  let collectAt = 0;

  function letGo() {
    let heap = v8.getHeapStatistics();
    const halfway = () => (heap.used_heap_size + ceiling) / 2;
    if (collectAt === 0) collectAt = halfway();
    if (heap.used_heap_size < collectAt) return;
    // Where V8 is at it already, the first turn ends that, with every VM that
    // was made since it began still there.
    for (let turn = 0; turn < 4; turn++) {
      collectGarbage();
      heap = v8.getHeapStatistics();
      if (heap.number_of_native_contexts <= noJobs) break;
    }
    collectAt = halfway();
  }

  // ---- Jobs --------------------------------------------------------------------------------------------------------

  let spare;

  function run({ m, blob }) {
    const { program } = m;
    const eachItem = m.job.mode === 'runOnceForEachItem';
    job = {
      nonce: m.nonce, limits: m.job.limits, words: program.words, lines: program.lines, eachItem, count: m.job.count,
      continues: eachItem && m.job.continueOnItemError === true, files: new Set(m.job.fileIds ?? []), tokens: new WeakMap(),
      budget: m.job.limits.Timeout / 1e6, used: 0, since: undefined, hostCalls: 0, stopped: undefined,
      console: [], printedBytes: 0, truncated: false,
      calls: new Set(), answers: [], timers: new Map(), armed: 0, wake: 0, wakeAt: 0, vm: spare ?? makeVM(),
    };
    spare = undefined;
    const outputs = [];
    const failures = [];
    let error;
    let kept;
    try {
      const body = compiled(program.text).runInContext(job.vm.context);
      try {
        job.vm.glue.install(program.roots, blob.toString('utf8'), eachItem);
      } catch (cause) {
        throw thrown(cause);
      }
      clock.start();
      if (m.job.mode === 'sortComparator') {
        const text = enter(() => {
          try {
            return job.vm.glue.sort(body, program.where ?? '');
          } catch (cause) {
            throw thrown(cause);
          }
        });
        if (Buffer.byteLength(text) > job.limits.MaxOutputBytes) throw named('output');
        outputs.push(Buffer.from(text));
      } else {
        runCalls(body, outputs, failures);
        kept = staticData();
      }
      if (job.stopped !== undefined) throw job.stopped;
    } catch (cause) {
      if (!(cause instanceof Failure)) throw cause;
      error = job.stopped !== undefined && cause.wire.cause === 'time' ? job.stopped.wire : cause.wire;
      // As in internal/jsrun, a failed all-items run has one empty result.
      if (!eachItem) outputs.splice(0, outputs.length, Buffer.alloc(0));
    }
    clock.pause();
    writeFrame({
      type: 'done', nonce: job.nonce, index: 0, error,
      outputSizes: outputs.map((output) => output.length),
      executed: {
        failures: failures.length > 0 ? failures : undefined, console: job.console, consoleTruncated: job.truncated,
        userTime: Math.round(job.used * 1e6), staticData: kept,
      },
    }, ...outputs);
    // What the job left behind is dropped before the next one is read.
    firstUnhandled();
    unhandled = [];
    ended = job.nonce;
    job = undefined;
  }

  // ---- Node's own realm ------------------------------------------------------------------------------------------------

  // Code that gets out of its VM lands here, where these would be the first
  // things to reach for. Nothing in this file needs them by name any more.
  for (const name of ['getBuiltinModule', 'binding', '_linkedBinding', 'dlopen', 'kill', '_kill', 'abort', 'execve', 'chdir',
    'setuid', 'setgid', 'seteuid', 'setegid', 'setgroups', 'initgroups', '_debugProcess', '_debugEnd', '_startProfilerIdleNotifier',
    '_stopProfilerIdleNotifier', 'openStdin', 'mainModule', 'report', 'permission', 'loadEnvFile', 'env', 'argv', 'execArgv', 'execPath', 'title']) {
    try {
      delete process[name];
    } catch {
      // A property this version keeps.
    }
  }
  const language = new Set(Object.getOwnPropertyNames(vm.runInNewContext('globalThis')));
  for (const key of Reflect.ownKeys(globalThis)) {
    if (language.has(key) || key === enterName) continue;
    try {
      delete globalThis[key];
    } catch {
      // A property this version keeps.
    }
  }

  // A signal is the server's to act on: a worker ends when the server closes
  // its stdin, and when the server dies.
  for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(signal, () => {});

  writeFrame({ type: 'ready', index: 0, confinement });
  spare = makeVM();
  for (;;) {
    const frame = readFrame();
    if (frame.m.type === 'reply' && frame.m.nonce === ended) continue;
    if (frame.m.type !== 'run' || !frame.m.program) broken('expected a job');
    run(frame);
    letGo();
    spare = makeVM();
  }
})
