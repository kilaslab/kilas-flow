#!/usr/bin/env python3
"""Turn compare's result files into Markdown tables: summarise.py FILE...

Each cell is the median of the rounds, with the lowest and highest beside it.
"""
import json
import sys
from collections import defaultdict
from statistics import median


def spread(rows, field, digits=1):
    values = [row[field] for row in rows if field in row]
    if not values:
        return ""
    middle = f"{median(values):,.{digits}f}"
    if len(values) < 2 or min(values) == max(values):
        return middle
    return f"{middle} ({min(values):,.{digits}f} to {max(values):,.{digits}f})"


def limits(row):
    """What the container was held to, where it is not the usual."""
    memory, cpus, heap = row.get("memoryLimitMiB", 4096), row.get("cpuLimit"), row.get("n8nHeapMiB")
    return (f", {memory:,} MiB" if memory != 4096 else "") + (f", {cpus:g} CPU" if cpus else "") + (f", heap {heap} MiB" if heap else "")


def main(paths):
    for path in paths:
        groups, failures = defaultdict(list), []
        with open(path, encoding="utf-8") as file:
            for line in file:
                row = json.loads(line)
                if row["suite"] == "environment":
                    continue
                if row.get("failure"):
                    failures.append(row)
                    continue
                key = (row.get("workload", ""), row.get("callers", 0), row["engine"], row["database"], row["progress"], row.get("kilasWorkers", 0), limits(row))
                groups[key].append(row)
        print(f"\n## {path}\n")
        waits = [row for rows in groups.values() for row in rows if row["suite"] in ("slow", "agents")]
        if waits:
            print("| Suite | Requests | Engine | Right | Failed | p50, ms | p95, ms | p99, ms | Slowest, ms | Slow runs finished right | Last one after, s | Peak memory, MiB | Rounds |")
            print("| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
            for (workload, callers, engine, database, _, workers, limit), rows in sorted(groups.items()):
                asked = f"{callers} at once" if callers else f"{rows[0]['rate']} a second"
                failed = sum(sum(row.get("errors", {}).values()) for row in rows)
                cells = [spread(rows, field) for field in ("p50Ms", "p95Ms", "p99Ms", "maxMs")] + [spread(rows, "finished", 0), spread(rows, "lastSeconds"), spread(rows, "peakMiB", 0)]
                print(f"| {rows[0]['suite']} | {workload}, {asked} | {engine}, {database}{limit or ', 4,096 MiB'}{f', {workers} workers' if workers else ''} | {spread(rows, 'completed', 0)} | {failed} | " + " | ".join(cells) + f" | {len(rows)} |")
        elif any(row["suite"] == "startup" for rows in groups.values() for row in rows):
            print("| Engine | First start, s | Restart to first answer, s | Idle memory, MiB | Idle CPU, % of a core | Idle database CPU, % |")
            print("| --- | ---: | ---: | ---: | ---: | ---: |")
            for key, rows in sorted(groups.items()):
                print(f"| {key[2]} | {spread(rows, 'firstReadySeconds', 2)} | {spread(rows, 'restartSeconds', 2)} | {spread(rows, 'idleMiB', 0)} | {spread(rows, 'idleCpuPercent')} | {spread(rows, 'idleBackendCpuPercent')} |")
        else:
            print("| Workload | Callers | Engine | Runs/s | p50, ms | p95, ms | p99, ms | CPU per run, ms | Database CPU per run, ms | Peak memory, MiB | Errors | Rounds |")
            print("| --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
            for (workload, callers, engine, database, progress, _, limit), rows in sorted(groups.items()):
                errors = sum(sum(row.get("errors", {}).values()) for row in rows)
                name = f"{engine}, {database}" + (", progress saved" if progress else "") + limit
                cells = [spread(rows, field) for field in ("perSecond", "p50Ms", "p95Ms", "p99Ms", "cpuMsPerRun", "backendCpuMsPerRun")]
                print(f"| {workload} | {callers} | {name} | " + " | ".join(cells) + f" | {spread(rows, 'peakMiB', 0)} | {errors} | {len(rows)} |")
                for row in rows:
                    if database == "postgres" and row.get("saved") != row.get("sent"):
                        print(f"| | | round {row['round']}: {row.get('saved')} runs stored, {row.get('sent')} answered | | | | | | | | | |")
        for row in failures:
            print(f"\nFailed: {row['engine']} {row.get('workload', '')} round {row['round']}: {row['failure'][:300]}")


if __name__ == "__main__":
    main(sys.argv[1:])
