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
                key = (row.get("workload", ""), row.get("callers", 0), row["engine"], row["database"], row["progress"], row.get("kilasWorkers", 0), row.get("memoryLimitMiB", 4096))
                groups[key].append(row)
        print(f"\n## {path}\n")
        if any(row["suite"] == "startup" for rows in groups.values() for row in rows):
            print("| Engine | First start, s | Restart to first answer, s | Idle memory, MiB | Idle CPU, % of a core | Idle database CPU, % |")
            print("| --- | ---: | ---: | ---: | ---: | ---: |")
            for key, rows in sorted(groups.items()):
                print(f"| {key[2]} | {spread(rows, 'firstReadySeconds', 2)} | {spread(rows, 'restartSeconds', 2)} | {spread(rows, 'idleMiB', 0)} | {spread(rows, 'idleCpuPercent')} | {spread(rows, 'idleBackendCpuPercent')} |")
        else:
            print("| Workload | Callers | Engine | Runs/s | p50, ms | p95, ms | p99, ms | CPU per run, ms | Database CPU per run, ms | Peak memory, MiB | Errors | Rounds |")
            print("| --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
            for (workload, callers, engine, database, progress, _, memory), rows in sorted(groups.items()):
                errors = sum(sum(row.get("errors", {}).values()) for row in rows)
                name = f"{engine}, {database}" + (", progress saved" if progress else "") + (f", {memory:,} MiB" if memory != 4096 else "")
                cells = [spread(rows, field) for field in ("perSecond", "p50Ms", "p95Ms", "p99Ms", "cpuMsPerRun", "backendCpuMsPerRun")]
                print(f"| {workload} | {callers} | {name} | " + " | ".join(cells) + f" | {spread(rows, 'peakMiB', 0)} | {errors} | {len(rows)} |")
                for row in rows:
                    if database == "postgres" and row.get("saved") != row.get("sent"):
                        print(f"| | | round {row['round']}: {row.get('saved')} runs stored, {row.get('sent')} answered | | | | | | | | | |")
        for row in failures:
            print(f"\nFailed: {row['engine']} {row.get('workload', '')} round {row['round']}: {row['failure'][:300]}")


if __name__ == "__main__":
    main(sys.argv[1:])
