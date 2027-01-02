# KilasFlow's own code: it runs the body of a Python Code node.
import _ast, builtins, io, sys, time
import json as _json

_SHELL = "def __code__(_items, _item, _itemIndex, _input, _json, _binary):\n pass\n"
_SOURCE = "<code>"
_OLDER = {"_node", "_now", "_today", "_workflow", "_execution", "_prevNode", "_vars", "_env", "_jmespath",
          "_getWorkflowStaticData", "_runIndex", "_secrets", "_query"}


class _Record(dict):
    """A dict whose keys can be read and set as attributes too, which code written for
    n8n's older Python does: item.json.name."""

    def __getattr__(self, name):
        try:
            return self[name]
        except KeyError:
            raise AttributeError(name) from None

    __setattr__ = dict.__setitem__

    def __delattr__(self, name):
        try:
            del self[name]
        except KeyError:
            raise AttributeError(name) from None

    def to_py(self):
        return self


class _Input:
    """What n8n's older Python calls _input."""

    def __init__(self, items, item):
        self._items = items
        if item is not None:
            self.item = item

    def all(self):
        return self._items

    def first(self):
        return self._items[0] if self._items else None

    def last(self):
        return self._items[-1] if self._items else None


class _Invalid(Exception):
    pass


class _TooLarge(Exception):
    pass


class _Console:
    """Keeps the lines that are printed, until there is no room."""

    def __init__(self, room):
        self.lines, self.room, self.cut = [], room, False

    def add(self, level, text):
        if self.cut:
            return
        size = len(text.encode("utf-8", "replace")) + 1
        if size > self.room:
            self.cut = True
            text = text.encode("utf-8", "replace")[: max(self.room - 1, 0)].decode("utf-8", "ignore")
            if not text:
                return
        self.room -= size
        now = time.time_ns()
        at = time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime(now // 10**9))
        self.lines.append({"Level": level, "Text": text, "At": "%s.%03dZ" % (at, now // 10**6 % 1000)})


class _Stream(io.TextIOBase):
    """sys.stdout and sys.stderr: a line for the node's console at every newline."""

    def __init__(self, console, level):
        self._console, self._level, self._rest = console, level, ""

    encoding = "utf-8"

    def writable(self):
        return True

    def write(self, text):
        *lines, self._rest = (self._rest + text).split("\n")
        for line in lines:
            self._console.add(self._level, line)
        if len(self._rest) > self._console.room:
            self.end()
        return len(text)

    def end(self):
        if self._rest:
            self._console.add(self._level, self._rest)
            self._rest = ""


def _parse(source):
    """The body of the node as a function, its lines numbered as they were written."""
    body = compile(source, _SOURCE, "exec", _ast.PyCF_ONLY_AST)
    shell = compile(_SHELL, _SOURCE, "exec", _ast.PyCF_ONLY_AST)
    if body.body:
        shell.body[0].body = body.body
    names, work = set(), list(body.body)
    while work:
        node = work.pop()
        if isinstance(node, _ast.Name):
            names.add(node.id)
        for field in node._fields:
            value = getattr(node, field, None)
            if isinstance(value, _ast.AST):
                work.append(value)
            elif isinstance(value, list):
                work.extend(one for one in value if isinstance(one, _ast.AST))
    return compile(shell, _SOURCE, "exec"), names


def _line(error):
    line, frame = 0, error.__traceback__
    while frame is not None:
        if frame.tb_frame.f_code.co_filename == _SOURCE:
            line = frame.tb_lineno
        frame = frame.tb_next
    return line


def _failure(error, item):
    if isinstance(error, SyntaxError) and error.filename == _SOURCE:
        return {"kind": "syntax", "syntax": {"Message": str(error.msg), "Line": error.lineno or 0, "Column": error.offset or 0}}
    if isinstance(error, MemoryError):
        return {"kind": "limit", "cause": "memory", "detail": "memory"}
    if isinstance(error, _TooLarge):
        return {"kind": "limit", "cause": "output", "detail": "output"}
    if isinstance(error, _Invalid):
        return {"kind": "limit", "cause": "invalidReturn", "detail": str(error)}
    name, text = type(error).__name__, ""
    try:
        text = str(error)
    except BaseException:
        pass
    if isinstance(error, ModuleNotFoundError) and error.name:
        module = error.name.partition(".")[0]
        if module in sys.stdlib_module_names:
            text = "this Python was built without the module %r" % module.lstrip("_")
        else:
            text = "there is no module %r here: this Python has its standard library and no packages from pip" % module
    if isinstance(error, NameError) and error.name in _OLDER:
        text = "%s is a name of n8n's older Python; code here gets _items, or _item when it runs once for each item" % error.name
    if isinstance(error, SystemExit):
        text = "the code left with sys.exit() or exit(); use return"
    return {"kind": "script", "script": {"Name": name, "Message": text[:10000], "Line": _line(error), "ItemIndex": item}}


def _article(value):
    return "None" if value is None else "a value of type %s" % type(value).__name__


def _item(value, sources, index):
    if not isinstance(value, dict):
        raise _Invalid("the code returned %s where an item, a dict, was expected" % _article(value))
    paired = sources.get(id(value), index)
    inner = value.get("json", value)
    if not isinstance(inner, dict):
        if "json" in value and not value.keys() - {"json", "binary", "pairedItem"}:
            raise _Invalid('the "json" of an item is %s, and it has to be a dict' % _article(inner))
        inner = value
    if inner is value and "binary" in value and not value.keys() - {"binary", "pairedItem"}:
        inner = {}
    item = {"json": inner, "paired": paired}
    if inner is not value or not inner:
        given = value.get("pairedItem")
        if isinstance(given, dict):
            given = given.get("item")
        if isinstance(given, int) and not isinstance(given, bool):
            item["paired"] = given
        if value.get("binary"):
            item["binary"] = value["binary"]
    return item


def _text(items, room):
    try:
        text = _encode(items).encode("utf-8", "surrogatepass")
    except ValueError as error:
        if "JSON compliant" in str(error):
            raise _Invalid("a returned number is NaN or infinite, which JSON has no way to write") from None
        if "Circular" in str(error):
            raise _Invalid("a returned item holds itself") from None
        raise
    except TypeError as error:
        if "keys must be" in str(error):
            raise _Invalid("a returned dict has a key that is not text: %s" % error) from None
        raise
    if len(text) > room:
        raise _TooLarge()
    return text


_encode = _json.JSONEncoder(ensure_ascii=False, separators=(",", ":"), allow_nan=False, default=str).encode
_job = None


def kf_load(source, mode, text, limits):
    global _job
    import random

    random.seed()  # Or every run would draw the numbers the image was about to.
    limits = _json.loads(limits)
    console = _Console(limits["console"])
    streams = sys.stdout, sys.stderr = _Stream(console, "log"), _Stream(console, "error")
    code, items, error = None, [], None
    try:
        parsed, names = _parse(source)
        older = not names.isdisjoint(("_input", "_json", "_binary"))
        items = _json.loads(text, object_hook=_Record if older else None)
        space = {"__builtins__": builtins, "__name__": "__main__"}
        exec(parsed, space)
        code = space["__code__"]
    except BaseException as caught:
        error = _failure(caught, -1)
    _job = code, mode, items, limits, console, streams, error


def kf_run():
    code, mode, items, limits, console, streams, error = _job
    outputs, failures, at, room = [], [], -1, limits["output"]
    began = time.perf_counter_ns()
    if error is None:
        try:
            sources = {}
            for index, item in enumerate(items):
                sources[id(item)] = sources[id(item["json"])] = index
            if mode == "runOnceForEachItem":
                for at, item in enumerate(items):
                    try:
                        result = code(items, item, at, _Input(items, item), item["json"], item.get("binary"))
                        text = _text([] if result is None else [_item(result, sources, at)], room)
                    except (KeyboardInterrupt, MemoryError, _TooLarge):
                        raise
                    except BaseException as caught:
                        if not limits["goOn"]:
                            raise
                        failures.append({"index": at, "error": _failure(caught, at)})
                        text = b""
                        room -= len(str(caught))
                    room -= len(text)
                    if room < 0:
                        raise _TooLarge()
                    outputs.append(text)
            else:
                first = items[0] if items else {}
                result = code(items, None, None, _Input(items, None), first.get("json"), first.get("binary"))
                if result is None:
                    result = []
                elif isinstance(result, dict):
                    result = [result]
                elif not isinstance(result, (list, tuple)):
                    raise _Invalid("the code returned %s, and a list of items was expected" % _article(result))
                outputs.append(_text([_item(value, sources, None) for value in result], room))
        except KeyboardInterrupt:
            raise
        except BaseException as caught:
            error = _failure(caught, at)
    spent = time.perf_counter_ns() - began
    for stream in streams:
        stream.end()
    said = {
        "executed": {"console": console.lines, "consoleTruncated": console.cut, "failures": failures, "userTime": spent},
        "sizes": [len(output) for output in outputs],
    }
    if error is not None:
        said["error"] = error
    return _json.dumps(said), b"".join(outputs)
