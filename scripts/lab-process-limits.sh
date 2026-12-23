uname -a; id; ulimit -a | grep -E "processes|memory"; nproc; free -m
cat /proc/self/cgroup; cat /proc/sys/kernel/threads-max /proc/sys/kernel/pid_max /proc/loadavg
g=/sys/fs/cgroup$(cut -d: -f3 /proc/self/cgroup); d=$g
while [ "$d" != /sys/fs/cgroup ] && [ "$d" != / ]; do echo "$d max=$(cat $d/pids.max) now=$(cat $d/pids.current) mem=$(cat $d/memory.max)"; d=$(dirname $d); done
export CGO_ENABLED=0; go test -c -o /tmp/t ./internal/hostcommand
cd internal/hostcommand
sample() { while :; do read -r _ _ _ la _ < /proc/loadavg; read -r cg < $g/pids.current; echo "all=$la group=$cg $(awk '/MemAvail/{printf "avail=%d ",$2/1024} /Committed/{printf "committed=%d",$2/1024}' /proc/meminfo)"; sleep 0.05; done; }
for round in 1 2 3 4; do
  sample > /tmp/s$round & watcher=$!
  timeout 60 /tmp/t -test.run 'ForkBombsTog' -test.v > /tmp/o$round 2>&1; echo "== round $round exit $?"
  kill $watcher
  grep -E "newosproc|have .* already|^ *---" /tmp/o$round | head -5
  echo "most:"; sed 's/all=[0-9]*\///' /tmp/s$round | sort -n -r | head -3
  echo "least memory:"; sed 's/.*avail=//' /tmp/s$round | sort -n | head -1
  sleep 3
done
cat $g/pids.events; sudo dmesg | tail -15
