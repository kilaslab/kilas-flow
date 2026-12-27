"""A way to a database that takes MS each way. usage: far.py PORT TO MS"""
import asyncio, sys

PORT, TO, MS = int(sys.argv[1]), int(sys.argv[2]), float(sys.argv[3])


async def pipe(r, w):
    loop, q = asyncio.get_running_loop(), asyncio.Queue()
    async def out():
        while True:
            at, data = await q.get()
            if (d := at - loop.time()) > 0: await asyncio.sleep(d)
            if not data: w.close(); return
            w.write(data); await w.drain()
    t = asyncio.create_task(out())
    try:
        while data := await r.read(65536): q.put_nowait((loop.time() + MS / 1000, data))
    except OSError: pass
    q.put_nowait((loop.time() + MS / 1000, b"")); await t


async def one(r, w):
    try: r2, w2 = await asyncio.open_connection("127.0.0.1", TO)
    except OSError: w.close(); return
    await asyncio.gather(pipe(r, w2), pipe(r2, w), return_exceptions=True)


async def main():
    async with await asyncio.start_server(one, "0.0.0.0", PORT) as s: await s.serve_forever()


asyncio.run(main())
