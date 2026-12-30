#!/usr/bin/env bash
# Appends one row per command to bench/results.csv, timing it in the view's first member directly
# and through the view. The view must be unmounted: the script mounts it with the given FUSE
# options and unmounts it on exit.
#
# usage: bench/bench.sh [-v view] [-r runs] [-n notes] [-- fuse opts...]
#   -v  view to mount (default vw-bench)
#   -r  timed runs per warm command (default 3 for tsc, 10 for the rest)
#   -n  free text for the notes column
#   BENCH_CSV  file to append to (default bench/results.csv)
#   VW  vw binary to run (default: vw on PATH); its build info gives vw_commit
# repo_commit is the commit checked out in the member
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
csv=${BENCH_CSV:-$here/results.csv}
view=vw-bench
runs=
notes=

while getopts "v:r:n:h" opt; do
	case $opt in
	v) view=$OPTARG ;;
	r) runs=$OPTARG ;;
	n) notes=$OPTARG ;;
	*) sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;;
	esac
done
shift $((OPTIND - 1))
[[ ${1:-} == -- ]] && shift
fuse_opts=("$@")

vw=${VW:-$(command -v vw || true)}
for tool in "$vw" hyperfine jq; do
	command -v "$tool" >/dev/null || { echo "bench: $tool not found" >&2; exit 1; }
done

# Same files in the same order cgofuse tries (host_cgo.go), since it doesn't say which it loaded.
backend() {
	if [[ -e /usr/local/lib/libfuse.2.dylib || -e /usr/local/lib/libosxfuse.2.dylib ]]; then
		[[ " ${fuse_opts[*]-} " == *backend=fskit* ]] && echo macfuse-fskit || echo macfuse-kext
	elif [[ -e /usr/local/lib/libfuse-t.dylib ]]; then
		echo fuse-t
	else
		echo none
	fi
}

vw_commit() {
	local info rev
	info=$(go version -m "$vw" 2>/dev/null) || { echo unknown; return; }
	rev=$(sed -n 's/.*vcs.revision=\(.\{7\}\).*/\1/p' <<<"$info")
	grep -q 'vcs.modified=true' <<<"$info" && rev+=-dirty
	echo "${rev:-unknown}"
}

repo_commit() {
	local rev
	rev=$(git -C "$1" rev-parse --short HEAD 2>/dev/null) || { echo unknown; return; }
	[[ -n $(git -C "$1" status --porcelain 2>/dev/null) ]] && rev+=-dirty
	echo "$rev"
}

mem_free_pct() { memory_pressure | awk '/free percentage/ {sub("%", "", $NF); print $NF}'; }
swapouts() { vm_stat | awk '/Swapouts/ {sub("\\.", "", $2); print $2}'; }

is_mounted() { [[ -d $1 && $(stat -f %d "$1") != $(stat -f %d "$(dirname "$1")") ]]; }

csv_row() {
	local out= field
	for field in "$@"; do out+=\"${field//\"/\"\"}\",; done
	echo "${out%,}" >>"$csv"
}

info=$("$vw" list "$view" --json)
mnt=$(jq -r .mount <<<"$info")
direct=$(jq -r '.members[0].path' <<<"$info")
through=$mnt/$(jq -r '.members[0].name' <<<"$info")
[[ $(jq '.members | length' <<<"$info") == 1 ]] || echo "bench: $view has several members; using the first" >&2
is_mounted "$mnt" && { echo "bench: $mnt is already mounted; unmount it first" >&2; exit 1; }

tmp=$(mktemp -d)
mount_pid=
cleanup() {
	if is_mounted "$mnt"; then umount "$mnt" 2>/dev/null || diskutil unmount force "$mnt" >/dev/null || true; fi
	[[ -n $mount_pid ]] && wait "$mount_pid" 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT

"$vw" mount "$view" ${fuse_opts[@]+"${fuse_opts[@]}"} &
mount_pid=$!
for _ in $(seq 200); do
	is_mounted "$mnt" && break
	kill -0 "$mount_pid" 2>/dev/null || { echo "bench: vw mount exited" >&2; exit 1; }
	sleep 0.1
done
is_mounted "$mnt" || { echo "bench: $mnt did not mount within 20 s" >&2; exit 1; }

date=$(date -u +%Y-%m-%dT%H:%M:%SZ)
commit=$(vw_commit)
repo=$(repo_commit "$direct")
be=$(backend)
opts=${fuse_opts[*]-}

bench() {
	local label=$1 warmup=$2 n=$3 cmd mem swap0 note=$notes
	shift 3
	printf -v cmd '%q ' "$@"
	mem=$(mem_free_pct)
	swap0=$(swapouts)
	echo "== $label" >&2
	hyperfine -i --shell=default --style basic --warmup "$warmup" --runs "$n" --export-json "$tmp/view.json" \
		-n view "cd $(printf %q "$through") && $cmd" >&2
	hyperfine -i --shell=default --style basic --warmup "$warmup" --runs "$n" --export-json "$tmp/direct.json" \
		-n direct "cd $(printf %q "$direct") && $cmd" >&2
	local vmean vsd dmean vcodes dcodes
	vmean=$(jq '.results[0].summary.time_wall_clock.mean' "$tmp/view.json")
	vsd=$(jq '.results[0].summary.time_wall_clock.stddev // 0' "$tmp/view.json")
	dmean=$(jq '.results[0].summary.time_wall_clock.mean' "$tmp/direct.json")
	vcodes=$(jq -c '[.results[0].measurements[].exit_code] | unique' "$tmp/view.json")
	dcodes=$(jq -c '[.results[0].measurements[].exit_code] | unique' "$tmp/direct.json")
	if [[ $vcodes != "$dcodes" ]]; then
		echo "bench: warning: exit codes differ, view $vcodes vs direct $dcodes" >&2
		note="${note:+$note; }exit codes differ: view $vcodes, direct $dcodes"
	fi
	csv_row "$date" "$commit" "$repo" "$be" "$opts" "$label" \
		"$(printf %.3f "$dmean")" "$(printf %.3f "$vmean")" "$(printf %.3f "$vsd")" \
		"$(jq -n "$vmean / $dmean * 100 | round / 100")" "$mem" "$(($(swapouts) - swap0))" "$note"
}

[[ -s $csv ]] || echo "date,vw_commit,repo_commit,backend,mount_opts,command,direct_mean_s,view_mean_s,view_stddev_s,ratio,mem_free_pct,swapouts_delta,notes" >"$csv"

tsc=(bunx tsc --noEmit --incremental false)
bench "tsc (cold)" 0 1 "${tsc[@]}"
bench "tsc (warm)" 1 "${runs:-3}" "${tsc[@]}"
bench "rg -l useState src" 1 "${runs:-10}" rg -l useState src
bench "git status" 1 "${runs:-10}" git status

echo >&2
tail -n 4 "$csv" | column -t -s, >&2
