#!/bin/sh
# wall.sh -- wall-clock min/median and deterministic steps for bench/.
# Usage: bench/wall.sh [VAU_BIN] [REPS]
# Delegates to `vau bench-wall`, which loads the world once and times each
# script's last workload form after one warmup; wall time is report-only.
set -eu
vau=${1:-./bin/vau}
reps=${2:-5}
exec "$vau" bench-wall "$reps"
