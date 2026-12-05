#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/lib.sh"
[[ $# == 4 ]] || { echo "用法：prepare.sh <task> <cond> <rep> <out_root>" >&2; exit 2; }
task="$1" cond="$2" rep="$3" out_root="$4"
case "$task:$cond:$rep" in T1:[ABC]:[123]|T2:[ABC]:[123]) ;; *) echo "参数无效" >&2; exit 2 ;; esac
case "$task" in T1) commit=255d81b09 ;; T2) commit=f032a714d ;; esac
mkdir -p "$out_root"
out_root="$(cd "$out_root" && pwd)"
work="$out_root/work/$task-$cond-$rep"
rm -rf "$work"
snapshot "$commit" "$work"
strip_text "$work"
materialize "$cond" "$REPO_ROOT" "$work"
seal "$work"
