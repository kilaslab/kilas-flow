# KilasFlow's own code: what runs a Python Code node's body, the same file on
# the embedded interpreter and on a native python3. Prototype, for a benchmark.
import _ast, builtins, sys, time
import json as _json

_TEMPLATE = "def __code__(_items, _item, _itemIndex):\n pass\n"
_encode = _json.JSONEncoder(ensure_ascii=False, separators=(",", ":"), allow_nan=False).encode


def _parse(source):
    body = compile(source, "<code>", "exec", _ast.PyCF_ONLY_AST)
    tree = compile(_TEMPLATE, "<code>", "exec", _ast.PyCF_ONLY_AST)
    if body.body:
        tree.body[0].body = body.body
    return compile(tree, "<code>", "exec")


def _line(error):
    line, frame = 0, error.__traceback__
    while frame is not None:
        if frame.tb_frame.f_code.co_filename == "<code>":
            line = frame.tb_lineno
        frame = frame.tb_next
    return line


def _failure(error, item):
    if isinstance(error, SyntaxError) and error.filename == "<code>":
        return {"kind": "syntax", "syntax": {"Message": error.msg, "Line": error.lineno or 0, "Column": error.offset or 0}}
    if isinstance(error, MemoryError):
        return {"kind": "limit", "cause": "memory", "detail": "code was stopped because it reached its memory limit"}
    if isinstance(error, _Invalid):
        return {"kind": "limit", "cause": "invalidReturn", "detail": str(error)}
    return {"kind": "script", "script": {"Name": type(error).__name__, "Message": str(error), "Line": _line(error), "ItemIndex": item}}


class _Invalid(Exception):
    pass


def _item(value, sources, index):
    if not isinstance(value, dict):
        raise _Invalid("the code returned %s where an item, a dict, was expected" % type(value).__name__)
    paired = sources.get(id(value), index)
    inner = value.get("json")
    if isinstance(inner, dict):
        item = {"json": inner, "paired": paired}
        if value.get("binary"):
            item["binary"] = value["binary"]
        return item
    return {"json": value, "paired": paired}


def kf_run(source, mode, text, limit):
    console, room = [], [limit]

    def _print(*values, sep=" ", end="\n", file=None, flush=False):
        line = (" " if sep is None else sep).join([str(value) for value in values])
        if room[0] > 0:
            line = line[:room[0]]
            room[0] -= len(line) + 1
            console.append({"Level": "log", "Text": line, "At": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())})

    outputs, error, at, began = [], None, -1, time.perf_counter_ns()
    try:
        space = {"__builtins__": builtins, "__name__": "__main__", "print": _print}
        exec(_parse(source), space)
        code = space["__code__"]
        items = _json.loads(text)
        began = time.perf_counter_ns()
        sources = {}
        for index, item in enumerate(items):
            sources[id(item)] = sources[id(item["json"])] = index
        if mode == "runOnceForEachItem":
            for at, item in enumerate(items):
                result = code(items, item, at)
                outputs.append(_encode([] if result is None else [_item(result, sources, at)]).encode())
        else:
            result = code(items, None, None)
            if result is None:
                result = []
            elif isinstance(result, dict):
                result = [result]
            elif not isinstance(result, list):
                raise _Invalid("the code returned %s, and a list of items was expected" % type(result).__name__)
            outputs.append(_encode([_item(value, sources, None) for value in result]).encode())
    except KeyboardInterrupt:
        raise
    except BaseException as caught:
        error = _failure(caught, at)
    header = {
        "executed": {"console": console, "consoleTruncated": room[0] <= 0, "userTime": time.perf_counter_ns() - began},
        "outputSizes": [len(output) for output in outputs],
    }
    if error is not None:
        header["error"] = error
    return _encode(header), b"".join(outputs)
