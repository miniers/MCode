#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/lib.sh"
[[ $# == 2 && "$2" =~ ^[1-9][0-9]*$ ]] || { echo "用法：run_all.sh <out_root> <parallel>" >&2; exit 2; }
out_root="$1" parallel="$2"
export ABLATION_DIR REPO_ROOT
for task in T1 T2; do for cond in A B C; do for rep in 1 2 3; do printf '%s-%s-%s\n' "$task" "$cond" "$rep"; done; done; done \
	| xargs -P "$parallel" -I ITEM bash -c '
set -euo pipefail
IFS=- read -r task cond rep <<< "$1"
bash "$ABLATION_DIR/prepare.sh" "$task" "$cond" "$rep" "$2"
bash "$ABLATION_DIR/run.sh" "$task" "$cond" "$rep" "$2"
' _ ITEM "$out_root"
bash "$ABLATION_DIR/audit.sh" "$out_root"
bash "$ABLATION_DIR/grade.sh" "$out_root"
bash "$ABLATION_DIR/report.sh" "$out_root"
