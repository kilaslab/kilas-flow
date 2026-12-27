// KilasFlow's own code, written for internal/jsrun from the WHATWG URL
// standard and Node's documented url module. It is not derived from Node's or
// n8n's source.
//
// URL and URLSearchParams, where the engine has none (goja has none), and what
// require('url') answers with. url.go reads and writes the addresses; what the
// objects are is here. Node's legacy url.parse and url.format are not
// provided; new URL() is the documented replacement.
(function (kit) {
  'use strict';

  var global = kit.global;
  if (global.URL !== undefined) return { URL: global.URL, URLSearchParams: global.URLSearchParams };

  var apply = kit.apply;
  var native = kit.native;
  var defineProperty = Object.defineProperty;
  var create = Object.create;
  var iterator = Symbol.iterator;
  var StringType = String;
  var TypeErrorType = TypeError;

  function coded(code, message) {
    var error = new TypeErrorType(message);
    error.code = code;
    defineProperty(error, 'toString', { value: function toString() {
      return this.name + ' [' + this.code + ']: ' + this.message;
    }, writable: true, configurable: true });
    return error;
  }

  function wrongThis(name) {
    return coded('ERR_INVALID_THIS', 'Value of "this" must be of type ' + name);
  }

  function need(count, least) {
    if (count < least) {
      throw coded('ERR_MISSING_ARGS', least === 2 ? 'The "name" and "value" arguments must be specified' : 'The "name" argument must be specified');
    }
  }

  // What an object holds, by the object: a URL its parts as url.go gives them
  // and its query, a URLSearchParams its query. A query knows its pairs, and
  // whether they changed since the URL they belong to was written.
  var urls = new WeakMap();
  var queries = new WeakMap();

  // ---- URL -------------------------------------------------------------------

  function parsed(input, base) {
    var parts = native('url.parse', input, base);
    if (parts !== undefined) return parts;
    var error = coded('ERR_INVALID_URL', 'Invalid URL');
    error.input = input;
    if (base !== undefined) error.base = base;
    throw error;
  }

  function URL(input, base) {
    if (new.target === undefined) throw new TypeErrorType("Class constructor URL cannot be invoked without 'new'");
    if (arguments.length === 0) throw coded('ERR_MISSING_ARGS', 'The "url" argument must be specified');
    urls.set(this, { parts: parsed(StringType(input), base === undefined ? undefined : StringType(base)), query: undefined });
  }

  function urlOf(self) {
    var url = urls.get(self);
    if (url === undefined) throw wrongThis('URL');
    if (url.query !== undefined && url.query.changed) {
      url.parts = native('url.set', url.parts[0], 'search', written(url.query));
      url.query.changed = false;
    }
    return url;
  }

  function pairsIn(query) {
    var fields = native('url.query', query);
    var pairs = [];
    for (var index = 0; index < fields.length; index += 2) pairs.push([fields[index], fields[index + 1]]);
    return pairs;
  }

  function written(query) {
    var fields = [];
    for (var index = 0; index < query.pairs.length; index++) fields.push(query.pairs[index][0], query.pairs[index][1]);
    return native('url.writeQuery', fields);
  }

  function readQuery(url) {
    url.query.pairs = pairsIn(url.parts[search].slice(1));
  }

  // The order of the parts is url.go's.
  var search = 9;
  ['href', 'origin', 'protocol', 'username', 'password', 'host', 'hostname', 'port', 'pathname', 'search', 'hash'].forEach(function (name, index) {
    defineProperty(URL.prototype, name, {
      get: function () { return urlOf(this).parts[index]; },
      set: name === 'origin' ? undefined : function (value) {
        var url = urlOf(this);
        value = StringType(value);
        url.parts = name === 'href' ? parsed(value) : native('url.set', url.parts[0], name, value);
        if (url.query !== undefined && (name === 'href' || name === 'search')) readQuery(url);
      },
      configurable: false, enumerable: true,
    });
  });
  defineProperty(URL.prototype, 'searchParams', {
    get: function () {
      var url = urlOf(this);
      if (url.query === undefined) {
        url.query = { pairs: undefined, changed: false };
        readQuery(url);
        url.params = create(params);
        queries.set(url.params, url.query);
      }
      return url.params;
    },
    configurable: false, enumerable: true,
  });
  URL.prototype.toString = function toString() { return urlOf(this).parts[0]; };
  URL.prototype.toJSON = function toJSON() { return urlOf(this).parts[0]; };

  // ---- URLSearchParams -------------------------------------------------------

  function pairsFrom(source) {
    var pairs = [];
    if (source[iterator] === undefined || source[iterator] === null) {
      var names = Object.keys(source);
      for (var index = 0; index < names.length; index++) pairs.push([names[index], StringType(source[names[index]])]);
      return pairs;
    }
    for (var entry of source) {
      var tuple = entry === null || entry === undefined || typeof entry[iterator] !== 'function' ? [] : Array.from(entry);
      if (tuple.length !== 2) throw coded('ERR_INVALID_TUPLE', 'Each query pair must be an iterable [name, value] tuple');
      pairs.push([StringType(tuple[0]), StringType(tuple[1])]);
    }
    return pairs;
  }

  function URLSearchParams(init) {
    if (new.target === undefined) throw new TypeErrorType("Class constructor URLSearchParams cannot be invoked without 'new'");
    var pairs = [];
    if (typeof init === 'object' && init !== null || typeof init === 'function') pairs = pairsFrom(init);
    else if (init !== undefined && init !== null) pairs = pairsIn(StringType(init).replace(/^\?/, ''));
    queries.set(this, { pairs: pairs, changed: false });
  }

  function queryOf(self) {
    var query = queries.get(self);
    if (query === undefined) throw wrongThis('URLSearchParams');
    return query;
  }

  // unlike says which pairs are not the ones that name, and value if given,
  // stand for.
  function unlike(name, value) {
    name = StringType(name);
    if (value !== undefined) value = StringType(value);
    return function (pair) { return pair[0] !== name || value !== undefined && pair[1] !== value; };
  }

  var params = URLSearchParams.prototype;
  params.append = function append(name, value) {
    var query = queryOf(this);
    need(arguments.length, 2);
    query.pairs.push([StringType(name), StringType(value)]);
    query.changed = true;
  };
  params.set = function set(name, value) {
    var query = queryOf(this);
    need(arguments.length, 2);
    name = StringType(name);
    value = StringType(value);
    var pairs = [];
    var found = false;
    for (var index = 0; index < query.pairs.length; index++) {
      var pair = query.pairs[index];
      if (pair[0] !== name) pairs.push(pair);
      else if (!found) found = pairs.push([name, value]) > 0;
    }
    if (!found) pairs.push([name, value]);
    query.pairs = pairs;
    query.changed = true;
  };
  params['delete'] = function (name, value) {
    var query = queryOf(this);
    need(arguments.length, 1);
    query.pairs = query.pairs.filter(unlike(name, value));
    query.changed = true;
  };
  defineProperty(params['delete'], 'name', { value: 'delete' });
  params.get = function get(name) {
    var query = queryOf(this);
    need(arguments.length, 1);
    name = StringType(name);
    for (var index = 0; index < query.pairs.length; index++) {
      if (query.pairs[index][0] === name) return query.pairs[index][1];
    }
    return null;
  };
  params.getAll = function getAll(name) {
    var query = queryOf(this);
    need(arguments.length, 1);
    name = StringType(name);
    return query.pairs.filter(function (pair) { return pair[0] === name; }).map(function (pair) { return pair[1]; });
  };
  params.has = function has(name, value) {
    var query = queryOf(this);
    need(arguments.length, 1);
    return !query.pairs.every(unlike(name, value));
  };
  params.sort = function sort() {
    var query = queryOf(this);
    query.pairs.sort(function (a, b) { return a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0; });
    query.changed = true;
  };
  params.toString = function toString() { return written(queryOf(this)); };
  params.forEach = function forEach(callback, self) {
    var query = queryOf(this);
    if (typeof callback !== 'function') throw coded('ERR_INVALID_ARG_TYPE', 'The "callback" argument must be of type function.');
    for (var index = 0; index < query.pairs.length; index++) {
      var pair = query.pairs[index];
      apply(callback, self, [pair[1], pair[0], this]);
    }
  };
  defineProperty(params, 'size', { get: function () { return queryOf(this).pairs.length; }, configurable: false, enumerable: true });

  // A walk goes by position, so that what the loop adds or takes away counts.
  var walks = new WeakMap();
  var steps = create(Object.getPrototypeOf(Object.getPrototypeOf([][iterator]())));
  steps.next = function next() {
    var walk = walks.get(this);
    if (walk === undefined) throw wrongThis('URLSearchParamsIterator');
    var pair = walk.query.pairs[walk.index++];
    return pair === undefined ? { value: undefined, done: true } : { value: walk.pick(pair), done: false };
  };
  defineProperty(steps, Symbol.toStringTag, { value: 'URLSearchParams Iterator', configurable: true });
  function walker(self, pick) {
    var walk = create(steps);
    walks.set(walk, { query: queryOf(self), index: 0, pick: pick });
    return walk;
  }
  params.entries = function entries() { return walker(this, function (pair) { return [pair[0], pair[1]]; }); };
  params.keys = function keys() { return walker(this, function (pair) { return pair[0]; }); };
  params.values = function values() { return walker(this, function (pair) { return pair[1]; }); };
  defineProperty(params, iterator, { value: params.entries, writable: true, configurable: true });

  kit.define('URL', URL);
  kit.define('URLSearchParams', URLSearchParams);
  return { URL: URL, URLSearchParams: URLSearchParams };
})
