#!/usr/bin/env bash

# Run the opt-in ORM/GORM pressure test while sampling host process and disk
# metrics. The script is intentionally separate from go test so ordinary ORM
# tests never depend on ps, pgrep or iostat being installed.
set -u

DURATION="${ORM_PRESSURE_DURATION:-30s}"
WORKERS="${ORM_PRESSURE_WORKERS:-16}"
INTERVAL="${ORM_HOST_SAMPLE_INTERVAL:-1}"
OUT_DIR="${ORM_HOST_MONITOR_DIR:-pressure-results/$(date +%Y%m%d-%H%M%S)}"

mkdir -p "$OUT_DIR"
TEST_LOG="$OUT_DIR/test.log"
PROCESS_LOG="$OUT_DIR/process.csv"
IO_LOG="$OUT_DIR/iostat.log"

printf 'timestamp,pid,ppid,cpu_percent,rss_kb,elapsed,command\n' >"$PROCESS_LOG"

collect_descendants() {
	local parent="$1"
	local child
	for child in $(pgrep -P "$parent" 2>/dev/null || true); do
		printf '%s\n' "$child"
		collect_descendants "$child"
	done
}

sample_processes() {
	local timestamp="$1"
	local pid
	local pids="$TEST_PID $(collect_descendants "$TEST_PID")"
	for pid in $pids; do
		ps -p "$pid" -o pid=,ppid=,pcpu=,rss=,etime=,command= 2>/dev/null |
			awk -v ts="$timestamp" '
        {
          pid=$1; ppid=$2; cpu=$3; rss=$4; elapsed=$5
          $1=$2=$3=$4=$5=""
          sub(/^ +/, "")
          print ts "," pid "," ppid "," cpu "," rss "," elapsed ",\"" $0 "\""
        }
      ' >>"$PROCESS_LOG" || true
	done
}

sample_disk_io() {
	if ! command -v iostat >/dev/null 2>&1; then
		printf 'iostat is unavailable on this host\n' >"$IO_LOG"
		return
	fi
	case "$(uname -s)" in
	Darwin)
		iostat -d -w "$INTERVAL" >"$IO_LOG" 2>&1 &
		;;
	*)
		iostat -d "$INTERVAL" >"$IO_LOG" 2>&1 &
		;;
	esac
	IO_PID=$!
}

export ORM_RUN_PRESSURE=1
export ORM_PRESSURE_DURATION="$DURATION"
export ORM_PRESSURE_WORKERS="$WORKERS"

go test -mod=readonly -run '^TestBatchPressureBenchmark$' -count=1 -v . >"$TEST_LOG" 2>&1 &
TEST_PID=$!
IO_PID=""
sample_disk_io

while kill -0 "$TEST_PID" 2>/dev/null; do
	sample_processes "$(date +%s)"
	sleep "$INTERVAL"
done

wait "$TEST_PID"
TEST_STATUS=$?

if [ -n "$IO_PID" ]; then
	kill "$IO_PID" 2>/dev/null || true
	wait "$IO_PID" 2>/dev/null || true
fi

printf '\nHost process summary\n'
awk -F, '
NR > 1 {
  cpu=$4+0
  rss=$5+0
  if (cpu > max_cpu) max_cpu=cpu
  if (rss > max_rss) max_rss=rss
  if ($7 ~ /-test\.paniconexit0/) {
    if (cpu > test_max_cpu) test_max_cpu=cpu
    if (rss > test_max_rss) test_max_rss=rss
  }
  samples++
}
END {
  printf "samples=%d tree_max_cpu_percent=%.1f tree_max_rss_kb=%d test_max_cpu_percent=%.1f test_max_rss_kb=%d\n", samples, max_cpu, max_rss, test_max_cpu, test_max_rss
}
' "$PROCESS_LOG"

printf 'test_status=%d\nresults=%s\n' "$TEST_STATUS" "$OUT_DIR"
exit "$TEST_STATUS"
