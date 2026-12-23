uname -r; id -u; ulimit -u; nproc; free -m
cat /proc/self/cgroup; cat /proc/sys/kernel/threads-max /proc/sys/kernel/pid_max /proc/loadavg
g=/sys/fs/cgroup$(cut -d: -f3 /proc/self/cgroup); d=$g
while [ "$d" != /sys/fs/cgroup ] && [ "$d" != / ]; do echo "$d max=$(cat $d/pids.max) now=$(cat $d/pids.current) mem=$(cat $d/memory.max)"; d=$(dirname $d); done
free() { awk '/MemAvail/{print int($2/1024)}' /proc/meminfo; }
a=$(free); sh -c 'i=0; while [ $i -lt 2000 ]; do (sleep 5; :) & i=$((i+1)); done; wait' & sleep 4; b=$(free); echo "4000 small processes take $((a-b)) MB"; wait
export CGO_ENABLED=0; go test -c -o /tmp/t ./internal/hostcommand; chmod 755 /tmp/t
cat > /tmp/inside.sh <<'I'
g=/sys/fs/cgroup$(cut -d: -f3 /proc/self/cgroup)
sample() { while :; do read -r _ _ _ la _ < /proc/loadavg; read -r cg < $g/pids.current; read -r m < $g/memory.current; echo "all=$la group=$cg memory=$((m>>20))"; sleep 0.05; done; }
sample > /tmp/samples & watcher=$!
timeout 60 /tmp/t -test.run 'ForkBombsTog' -test.v > /tmp/out 2>&1; echo "exit $?"
kill $watcher
grep -E "newosproc|have .* already|^ *---|probe_test" /tmp/out | cut -c1-200 | head
echo most; sed 's/.*group=//' /tmp/samples | sort -n -r | head -2; echo most memory; sed 's/.*memory=//' /tmp/samples | sort -n -r | head -1
grep -c "command ended" /tmp/out; grep -oE "duration=[0-9.]+s" /tmp/out | sort | tail -3; cat $g/memory.events | tr '\n' ' '
I
cd internal/hostcommand
for round in 1 2; do sudo systemd-run --quiet --scope --uid=$(id -u) --gid=$(id -g) -p MemoryMax=5G -p MemorySwapMax=0 -p TasksMax=infinity bash /tmp/inside.sh; echo; sleep 3; done
sudo dmesg | grep -i "out of memory\|oom" | cut -c1-160 | tail -5
