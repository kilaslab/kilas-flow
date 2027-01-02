# The worker of a native python3: the worker protocol of internal/jsworker
# (protocol.go), one forked child per job. Prototype, for a benchmark.
import os, resource, signal, struct, sys
import datetime, re, math, hashlib, collections, itertools, functools, base64, random, string, statistics, decimal, zoneinfo  # warm, as the snapshot is

source = sys.stdin.buffer
out = os.dup(1)
os.dup2(os.open("/dev/null", os.O_WRONLY), 1)


def frame():
    prefix = source.read(8)
    if len(prefix) < 8:
        sys.exit(0)
    header, blob = struct.unpack(">II", prefix)
    return _json.loads(source.read(header)), source.read(blob)


def write(header, blob=b""):
    header = header.encode()
    data = memoryview(struct.pack(">II", len(header), len(blob)) + header + blob)
    while data:
        data = data[os.write(out, data):]


hello, _ = frame()
ceiling = hello["heapCeiling"]
with open("/proc/self/oom_score_adj", "w") as file:
    file.write("1000")
write('{"type":"ready","confinement":{"active":["prototype"]},"index":0}')
while True:
    message, blob = frame()
    job = message["job"]
    nonce = message["nonce"]
    pid = os.fork()
    if pid == 0:
        resource.setrlimit(resource.RLIMIT_DATA, (ceiling, ceiling))
        random.seed()
        signal.signal(signal.SIGALRM, signal.SIG_DFL)
        signal.setitimer(signal.ITIMER_REAL, job["limits"]["Timeout"] / 1e9)
        header, output = kf_run(job["source"], job["mode"], blob.decode(), job["limits"]["MaxConsoleBytes"])
        signal.setitimer(signal.ITIMER_REAL, 0)
        write('{"type":"done","nonce":"%s","index":0,%s' % (nonce, header[1:]), output)
        os._exit(0)
    blob = None
    _, status = os.waitpid(pid, 0)
    if status:
        seconds = job["limits"]["Timeout"] / 1e9
        if os.WIFSIGNALED(status) and os.WTERMSIG(status) == signal.SIGALRM:
            error = {"kind": "limit", "cause": "time", "detail": "code exceeded its %gs time limit" % seconds}
        else:
            error = {"kind": "limit", "cause": "memory", "detail": "the code's process ended (%d)" % status}
        write(_json.dumps({"type": "done", "nonce": nonce, "index": 0, "executed": {"userTime": 0}, "outputSizes": [], "error": error}))
