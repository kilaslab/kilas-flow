// KilasFlow's own code, written for internal/jsworker from the ECMAScript and
// WHATWG specifications and Node's documented API. It is not derived from
// Node's or n8n's source.
//
// The first script to run in every VM of the Node.js engine, before the
// runtime the two engines share (internal/jsrun/js). It does two things:
//
//   - it makes a bare V8 VM look like the one goja gives the runtime: what
//     goja does not have is taken away, and the Buffer, URL and
//     URLSearchParams that a script has there are defined;
//   - it stands between the VM and the runner (runner.js), which lives in
//     Node's own realm. An object of that realm would hand a script Node's
//     own constructors, so none is ever given to code: the runner answers in
//     strings, numbers and bytes, and everything the code can hold is made
//     here. An error the runner raises comes as its name and message, and is
//     thrown from here.
//
// node:vm is not a security boundary, and this file does not make it one. The
// worker's process is the boundary; see internal/jsworker/doc.go.
(function (bridge, surface, removals) {
  'use strict';

  var global = globalThis;
  var apply = Reflect.apply;
  var defineProperty = Object.defineProperty;
  var deleteProperty = Reflect.deleteProperty;
  var create = Object.create;
  var freeze = Object.freeze;
  var parseJSON = JSON.parse;
  var ErrorType = Error;
  var errorTypes = { Error: Error, TypeError: TypeError, RangeError: RangeError };
  var TypeErrorType = TypeError;
  var RangeErrorType = RangeError;
  var PromiseType = Promise;
  var promiseThen = Promise.prototype.then;
  var ArrayBufferType = ArrayBuffer;
  var Uint8ArrayType = Uint8Array;
  var DataViewType = DataView;
  var isArray = Array.isArray;
  var setBytes = Uint8Array.prototype.set;
  var StringType = String;
  var trunc = Math.trunc;
  var push = Array.prototype.push;
  var iterator = Symbol.iterator;
  var WeakMapType = WeakMap;
  var weakGet = WeakMap.prototype.get;
  var weakSet = WeakMap.prototype.set;
  var ownKeys = Object.keys;
  var iteratorPrototype = Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]()));

  // ---- What goja does not have --------------------------------------------------

  // A script must see the same built-ins on both engines: one that worked on
  // this engine alone would fail the day the operator goes back. surface is
  // what goja has, by the path of the object that has it, and anything else is
  // taken away, so a newer Node's additions are too. What that comes to is
  // worked out in a worker's first VM and handed to the next ones.
  var intrinsics = {
    '%TypedArray%': Object.getPrototypeOf(Int8Array),
    '%IteratorPrototype%': iteratorPrototype,
  };
  // V8 records no stack at all without this one.
  var kept = { 'Error.stackTraceLimit': true };

  function at(path) {
    if (path === '') return global;
    var names = path.split('.');
    var found = intrinsics[names[0]] || global[names[0]];
    return names.length > 1 && found ? found[names[1]] : found;
  }

  if (removals === undefined) {
    var symbols = Object.getOwnPropertyNames(Symbol).filter(function (name) { return typeof Symbol[name] === 'symbol'; });
    removals = [];
    ownKeys(surface).forEach(function (path) {
      var owner = at(path);
      if (owner === undefined) return;
      var known = new Set(surface[path]);
      var extra = Object.getOwnPropertyNames(owner);
      symbols.forEach(function (name) {
        if (Object.prototype.hasOwnProperty.call(owner, Symbol[name])) extra.push('@@' + name);
      });
      extra = extra.filter(function (key) { return !known.has(key) && !kept[path + '.' + key]; });
      if (extra.length > 0) removals.push([path].concat(extra));
    });
    bridge.learn(JSON.stringify(removals));
  }
  for (var index = 0; index < removals.length; index++) {
    var owner = at(removals[index][0]);
    for (var entry = 1; entry < removals[index].length; entry++) {
      var key = removals[index][entry];
      // A constant of the language, such as Symbol.asyncIterator, stays.
      deleteProperty(owner, key.slice(0, 2) === '@@' ? Symbol[key.slice(2)] : key);
    }
  }
  defineProperty(global, Symbol.toStringTag, { value: 'global', configurable: true });

  // V8 lets code format a stack itself, and hands it the frames, functions and
  // receivers included. goja does not, and so nor does this: what the code sets
  // is never called.
  defineProperty(Error, 'prepareStackTrace', { get: function () { return undefined; }, set: function () {}, configurable: false, enumerable: false });

  function define(owner, name, value) {
    defineProperty(owner, name, { value: value, writable: true, configurable: true, enumerable: false });
  }

  // ---- The runner's natives --------------------------------------------------------

  // answered turns the runner's answer into a value of this VM: a list whose
  // first entry says what the second is.
  function answered(answer) {
    switch (answer[0]) {
      case 'json': return parseJSON(answer[1]);
      case 'throw': {
        var thrown = new (errorTypes[answer[1]] || ErrorType)(answer[2]);
        if (answer[3] !== undefined) thrown.code = answer[3];
        throw thrown;
      }
    }
    return answer[1];
  }

  function native(name) {
    var args = [];
    for (var index = 1; index < arguments.length; index++) args[index - 1] = arguments[index];
    return answered(bridge.native(name, args));
  }

  // ---- Buffer -----------------------------------------------------------------------

  // The class the runtime's buffer module builds on, with the methods and the
  // words goja_nodejs's has. The module replaces from, alloc and concat with
  // checked ones that call these.
  function coded(Type, code, message) {
    var error = new Type(message);
    error.code = code;
    define(error, 'toString', function toString() {
      return this.name + ' [' + this.code + ']: ' + this.message;
    });
    return error;
  }

  function outOfRange(name, value) {
    return coded(RangeErrorType, 'ERR_OUT_OF_RANGE', 'The value of "' + name + '" ' + StringType(value) + ' is out of range.');
  }

  function wrongType(name, type) {
    return coded(TypeErrorType, 'ERR_INVALID_ARG_TYPE', 'The "' + name + '" argument must be of type ' + type + '.');
  }

  function integer(value) {
    return value !== value ? 0 : trunc(value) + 0;
  }

  function required(value, name) {
    if (value === undefined) throw coded(TypeErrorType, 'ERR_INVALID_ARG_TYPE', 'The "' + name + '" argument is required.');
    if (typeof value !== 'number') throw wrongType(name, 'number');
    return value;
  }

  function viewOf(self) {
    return new DataViewType(self.buffer, self.byteOffset, self.byteLength);
  }

  function offsetOf(self, value, width) {
    if (value !== undefined && typeof value !== 'number') throw wrongType('offset', 'number');
    var offset = value === undefined ? 0 : integer(value);
    if (offset < 0 || offset + width > self.length) throw outOfRange('offset', offset);
    return offset;
  }

  class Buffer extends Uint8ArrayType {}
  define(Buffer, 'poolSize', 8192);
  define(Buffer, 'from', function from(value, offset, length) {
    if (value instanceof ArrayBufferType) return new Buffer(value, offset, length);
    if (value !== null && typeof value === 'object' && ArrayBufferType.isView(value)) {
      var bytes = value instanceof DataViewType ? new Uint8ArrayType(value.buffer, value.byteOffset, value.byteLength) : value;
      var copy = new Buffer(bytes.length);
      apply(setBytes, copy, [bytes]);
      return copy;
    }
    throw coded(TypeErrorType, 'ERR_INVALID_ARG_TYPE',
      'The first argument must be of type string or an instance of Buffer, ArrayBuffer, or Array or an Array-like Object. Received ' + StringType(value));
  });
  define(Buffer, 'alloc', function alloc(size, fill) {
    if (typeof size !== 'number' || integer(size) < 0) throw wrongType('size', 'number');
    var buffer = new Buffer(integer(size));
    if (fill !== undefined && typeof fill !== 'string') {
      var byte = +fill;
      if (byte - byte === 0) buffer.fill(trunc(byte) & 0xff);
    }
    return buffer;
  });
  define(Buffer, 'concat', function concat(list, totalLength) {
    if (!isArray(list)) throw wrongType('list', 'Array');
    var total = 0;
    for (var index = 0; index < list.length; index++) {
      if (!(list[index] instanceof Uint8ArrayType)) {
        throw coded(TypeErrorType, 'ERR_INVALID_ARG_TYPE', 'The "list[' + index + ']" argument must be an instance of Buffer or Uint8Array.');
      }
      total += list[index].length;
    }
    if (arguments.length > 1 && list.length > 0) {
      required(totalLength, 'totalLen');
      if (totalLength !== trunc(totalLength)) throw coded(RangeErrorType, 'ERR_OUT_OF_RANGE', 'The value of "totalLen" is out of range. It must be an integer.');
      if (totalLength < 0) {
        throw coded(RangeErrorType, 'ERR_OUT_OF_RANGE', 'The value of "length" is out of range. It must be >= 0 && <= 9007199254740991. Received ' + totalLength);
      }
      total = totalLength;
    }
    var joined = new Buffer(total);
    var at = 0;
    for (index = 0; index < list.length && at < total; index++) {
      var piece = list[index].length > total - at ? list[index].subarray(0, total - at) : list[index];
      apply(setBytes, joined, [piece, at]);
      at += piece.length;
    }
    return joined;
  });
  method('equals', function equals(other) {
    if (!(other instanceof Uint8ArrayType)) {
      throw coded(TypeErrorType, 'ERR_INVALID_ARG_TYPE', 'The "otherBuffer" argument must be an instance of Buffer or Uint8Array.');
    }
    if (other.length !== this.length) return false;
    for (var index = 0; index < this.length; index++) if (this[index] !== other[index]) return false;
    return true;
  });

  // Each number type is a DataView's, under every name Node gives it: Uint
  // and UInt are two spellings of one method.
  function numbers(names, type, width, low, high) {
    var get = DataViewType.prototype['get' + type];
    var set = DataViewType.prototype['set' + type];
    var big = type.slice(0, 3) === 'Big';
    (width === 1 ? [''] : ['LE', 'BE']).forEach(function (order) {
      var little = order === 'LE';
      var methods = {
        read(offset) {
          return apply(get, viewOf(this), [offsetOf(this, offset, width), little]);
        },
        write(value, offset) {
          if (big) {
            if (value === undefined) required(value, 'value');
            if (typeof value !== 'bigint') throw wrongType('value', 'BigInt');
          } else {
            required(value, 'value');
            if (low !== undefined && type.slice(0, 5) !== 'Float') value = integer(value);
          }
          var place = offsetOf(this, offset, width);
          if (low !== undefined && (value < low || value > high)) throw outOfRange('value', value);
          apply(set, viewOf(this), [place, value, little]);
          return place + width;
        },
      };
      names.forEach(function (name) {
        method('read' + name + order, methods.read);
        method('write' + name + order, methods.write);
      });
    });
  }

  function method(name, fn) {
    if (fn.name === 'read' || fn.name === 'write') defineProperty(fn, 'name', { value: name });
    // Enumerable, as Node's and goja_nodejs's are.
    Buffer.prototype[name] = fn;
  }

  numbers(['Int8'], 'Int8', 1, -128, 127);
  numbers(['UInt8', 'Uint8'], 'Uint8', 1, 0, 255);
  numbers(['Int16'], 'Int16', 2, -32768, 32767);
  numbers(['UInt16', 'Uint16'], 'Uint16', 2, 0, 65535);
  numbers(['Int32'], 'Int32', 4, -2147483648, 2147483647);
  numbers(['UInt32', 'Uint32'], 'Uint32', 4, 0, 4294967295);
  numbers(['Float'], 'Float32', 4, -3.4028234663852886e38, 3.4028234663852886e38);
  numbers(['Double'], 'Float64', 8);
  numbers(['BigInt64'], 'BigInt64', 8);
  numbers(['BigUInt64', 'BigUint64'], 'BigUint64', 8);

  // The variable-width integers, of 1 to 6 bytes.
  [['Int', true], ['UInt', false], ['Uint', false]].forEach(function (kind) {
    ['LE', 'BE'].forEach(function (order) {
      var little = order === 'LE';
      var signed = kind[1];
      function place(self, offset, byteLength) {
        offset = integer(required(offset, 'offset'));
        byteLength = integer(required(byteLength, 'byteLength'));
        if (byteLength < 1 || byteLength > 6) throw outOfRange('byteLength', byteLength);
        if (offset < 0 || offset + byteLength > self.length) throw outOfRange('offset', offset);
      }
      method('read' + kind[0] + order, function read(offset, byteLength) {
        place(this, offset, byteLength);
        offset = integer(offset);
        byteLength = integer(byteLength);
        var value = 0;
        for (var index = 0; index < byteLength; index++) {
          value = value * 256 + this[offset + (little ? byteLength - 1 - index : index)];
        }
        var span = 2 ** (8 * byteLength);
        return signed && value >= span / 2 ? value - span : value;
      });
      method('write' + kind[0] + order, function write(value, offset, byteLength) {
        value = integer(required(value, 'value'));
        place(this, offset, byteLength);
        offset = integer(offset);
        byteLength = integer(byteLength);
        var span = 2 ** (8 * byteLength);
        if (signed ? value < -span / 2 || value >= span / 2 : value < 0 || value >= span) throw outOfRange('value', value);
        if (value < 0) value += span;
        for (var index = 0; index < byteLength; index++) {
          this[offset + (little ? index : byteLength - 1 - index)] = value % 256;
          value = (value - value % 256) / 256;
        }
        return offset + byteLength;
      });
    });
  });
  define(global, 'Buffer', Buffer);

  // ---- URL and URLSearchParams ---------------------------------------------------------

  // The parsing is Node's own URL, held by the runner. What the code holds is
  // an object of this VM, which the runner knows the URL or the parameters by.
  function url(operation, self) {
    var args = [];
    for (var index = 2; index < arguments.length; index++) args[index - 2] = arguments[index];
    var answer = bridge.url(operation, self, args);
    if (answer[0] !== 'throw') return answered(answer);
    var error = coded(errorTypes[answer[1]] || ErrorType, answer[3], answer[2]);
    if (answer[4] !== undefined) error.input = answer[4];
    throw error;
  }

  function missing(message) {
    return coded(TypeErrorType, 'ERR_MISSING_ARGS', message);
  }

  var linked = new WeakMapType();
  function URL(input, base) {
    if (new.target === undefined) throw new TypeErrorType("Class constructor URL cannot be invoked without 'new'");
    if (arguments.length === 0) throw missing('The "url" argument must be specified');
    url('url.new', this, StringType(input), base === undefined ? undefined : StringType(base));
  }
  ['hash', 'host', 'hostname', 'href', 'password', 'pathname', 'port', 'protocol', 'search', 'username', 'origin'].forEach(function (name) {
    defineProperty(URL.prototype, name, {
      get: function () { return url('url.get', this, name); },
      set: name === 'origin' ? undefined : function (value) { url('url.set', this, name, StringType(value)); },
      configurable: false, enumerable: true,
    });
  });
  defineProperty(URL.prototype, 'searchParams', {
    get: function () {
      url('url.get', this, 'href');
      var known = apply(weakGet, linked, [this]);
      if (known === undefined) {
        known = create(URLSearchParams.prototype);
        url('params.of', known, this);
        apply(weakSet, linked, [this, known]);
      }
      return known;
    },
    configurable: false, enumerable: true,
  });
  URL.prototype.toString = function toString() { return url('url.get', this, 'href'); };
  URL.prototype.toJSON = function toJSON() { return url('url.get', this, 'href'); };
  define(global, 'URL', URL);

  function pairsOf(source) {
    var pairs = [];
    if (source[iterator] !== undefined && source[iterator] !== null) {
      for (var entry of source) {
        var tuple = [];
        if (entry === null || entry === undefined || typeof entry[iterator] !== 'function') throw invalidTuple();
        for (var part of entry) apply(push, tuple, [StringType(part)]);
        if (tuple.length !== 2) throw invalidTuple();
        apply(push, pairs, [tuple[0], tuple[1]]);
      }
      return pairs;
    }
    var names = ownKeys(source);
    for (var index = 0; index < names.length; index++) apply(push, pairs, [names[index], StringType(source[names[index]])]);
    return pairs;
  }

  function invalidTuple() {
    return coded(TypeErrorType, 'ERR_INVALID_TUPLE', 'Each query pair must be an iterable [name, value] tuple');
  }

  function URLSearchParams(init) {
    if (new.target === undefined) throw new TypeErrorType("Class constructor URLSearchParams cannot be invoked without 'new'");
    if (init !== null && (typeof init === 'object' || typeof init === 'function')) url('params.pairs', this, pairsOf(init));
    else url('params.new', this, init === undefined ? '' : StringType(init));
  }
  var params = URLSearchParams.prototype;
  function checkArguments(count, least) {
    if (count >= least) return;
    throw missing(least === 2 ? 'The "name" and "value" arguments must be specified' : 'The "name" argument must be specified');
  }
  params.append = function append(name, value) {
    checkArguments(arguments.length, 2);
    url('params.append', this, StringType(name), StringType(value));
  };
  params.set = function set(name, value) {
    checkArguments(arguments.length, 2);
    url('params.set', this, StringType(name), StringType(value));
  };
  params['delete'] = function (name, value) {
    checkArguments(arguments.length, 1);
    url('params.delete', this, StringType(name), value === undefined ? undefined : StringType(value));
  };
  defineProperty(params['delete'], 'name', { value: 'delete' });
  params.get = function get(name) {
    checkArguments(arguments.length, 1);
    return url('params.get', this, StringType(name));
  };
  params.getAll = function getAll(name) {
    checkArguments(arguments.length, 1);
    return url('params.getAll', this, StringType(name));
  };
  params.has = function has(name, value) {
    checkArguments(arguments.length, 1);
    return url('params.has', this, StringType(name), value === undefined ? undefined : StringType(value));
  };
  params.sort = function sort() { url('params.sort', this); };
  params.toString = function toString() { return url('params.toString', this); };
  defineProperty(params, 'size', { get: function () { return url('params.size', this); }, configurable: false, enumerable: true });
  params.forEach = function forEach(callback) {
    var pairs = url('params.list', this);
    if (typeof callback !== 'function') throw wrongType('callback', 'function');
    // Node calls back with the value first, then the name.
    for (var index = 0; index < pairs.length; index++) apply(callback, undefined, [pairs[index][1], pairs[index][0], this]);
  };

  var walks = new WeakMapType();
  var walkPrototype = create(iteratorPrototype);
  walkPrototype.next = function next() {
    var walk = apply(weakGet, walks, [this]);
    if (walk === undefined) throw coded(TypeErrorType, 'ERR_INVALID_THIS', 'Value of "this" must be of type URLSearchParamIterator');
    var pairs = url('params.list', walk.params);
    if (walk.at >= pairs.length) return { value: undefined, done: true };
    return { value: walk.pick(pairs[walk.at++]), done: false };
  };
  define(walkPrototype, Symbol.toStringTag, 'URLSearchParams Iterator');
  function walker(name, pick) {
    var fn = function () {
      url('params.size', this);
      var walk = create(walkPrototype);
      apply(weakSet, walks, [walk, { params: this, at: 0, pick: pick }]);
      return walk;
    };
    defineProperty(fn, 'name', { value: name });
    params[name] = fn;
  }
  walker('entries', function (pair) { return pair; });
  walker('keys', function (pair) { return pair[0]; });
  walker('values', function (pair) { return pair[1]; });
  define(params, iterator, params.entries);
  define(global, 'URLSearchParams', URLSearchParams);

  // ---- The runtime's host -----------------------------------------------------------------

  // waiting are the helper calls the server has yet to answer, by id.
  var waiting = create(null);
  var kit;
  var factories = {};
  var api;
  // main is what became of the call the runner is waiting for.
  var main = { state: 0, value: undefined };
  var input;

  function startCall(request, bytes) {
    var id = bridge.call(request, bytes);
    return new PromiseType(function (resolve, reject) {
      // A call past a limit is never answered: the runner stops the code as
      // soon as it is back in control.
      if (id > 0) waiting[id] = { resolve: resolve, reject: reject };
    });
  }

  var callbacks = {
    node: function (name) { return bridge.node(StringType(name)); },
    items: function (name, index) { return bridge.items(StringType(name), integer(+index)); },
    pair: function (name, index) { return bridge.pair(StringType(name), integer(+index)); },
    previous: function (index) { return bridge.previous(integer(+index)); },
    query: function (data, query) { return answered(bridge.query(StringType(data), StringType(query))); },
    console: function (level, text) { return bridge.console(level, text); },
    // V8 already words its errors as V8 does.
    reword: function () { return undefined; },
    call: startCall,
    staticData: function (kind) { return answered(bridge.staticData(StringType(kind))); },
    native: native,
    library: function (name) { return bridge.library(name)(); },
    timerStart: function (id, delay, fire) { answered(bridge.timerStart(id, delay, fire)); },
    timerCancel: function (id) { bridge.timerCancel(id); },
  };

  return freeze({
    __proto__: null,
    ArrayBuffer: ArrayBufferType,
    token: function () { return freeze(create(null)); },
    // adopt takes the runtime's helpers and its modules' factories, once a VM.
    adopt: function (runtime) { kit = runtime; },
    factory: function (name, factory) { factories[name] = factory; },
    // install builds the roots over a job's input. Only trusted code runs.
    install: function (roots, text, eachItem) {
      input = parseJSON(text);
      api = kit.install(parseJSON(roots), input, eachItem, callbacks, factories);
    },
    // begin calls the code for one item, or all of them.
    begin: function (body, index) {
      main = { state: 0, value: undefined };
      var mine = main;
      apply(promiseThen, api.run(body, index), [
        function (value) { mine.state = 1; mine.value = value; },
        function (error) { mine.state = 2; mine.value = error; },
      ]);
    },
    state: function () { return main.state; },
    thrown: function () { return main.value; },
    finish: function (eachItem, index, count, limit) {
      return kit.stringify(kit.normalise(main.value, eachItem, index, count), limit);
    },
    sort: function (body, where) { return api.sort(body, where); },
    // describe is what was thrown, as the runner's own plain list.
    describe: function (thrown, report) {
      var words = kit.describe(thrown);
      report(words.kind, words.name, words.message, words.stack, thrown instanceof RangeErrorType);
    },
    fire: function (fire, id) { fire(id); },
    // settle hands a helper's answer to the code that waits for it.
    settle: function (id, failure, response, file, data) {
      var call = waiting[id];
      delete waiting[id];
      if (call === undefined) return;
      if (failure !== undefined) {
        call.reject(new ErrorType(failure));
        return;
      }
      var result = {};
      if (response !== undefined) result.response = parseJSON(response);
      if (file !== undefined) result.file = parseJSON(file);
      result.data = data;
      call.resolve(result);
    },
    // handed says whether the code read the static data of a kind, and
    // staticData is what it left there.
    handed: function (kind) { return api.staticData()[kind] !== undefined; },
    staticData: function (kind, limit) { return kit.stringify(api.staticData()[kind], limit); },
  });
})
