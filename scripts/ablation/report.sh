#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/lib.sh"
[[ $# == 1 ]] || { echo "用法：report.sh <out_root>" >&2; exit 2; }
out_root="$(cd "$1" && pwd)"
scores="$out_root/scores.tsv"
[[ -f "$scores" ]] || { echo "缺少 scores.tsv" >&2; exit 2; }
median() {
	local cond="$1" task="${2:-}"
	awk -F '\t' -v c="$cond" -v t="$task" 'NR>1 && $2==c && (t=="" || $1==t) && $5!="NA" && $6!="NA" {print $6}' "$scores" \
		| sort -n | awk '{v[NR]=$1} END {if (!NR) {print "NA"; exit} if (NR%2) print v[(NR+1)/2]; else printf "%.3f\n", (v[NR/2]+v[NR/2+1])/2}'
}
awk -F '\t' 'NR>1 && ($5=="NA" || $6=="NA") {n++} END {printf "NA 数量：%d\n", n}' "$scores"
printf '条件\t合并中位数\tT1 中位数\tT2 中位数\n'
for cond in A B C; do printf '%s\t%s\t%s\t%s\n' "$cond" "$(median "$cond")" "$(median "$cond" T1)" "$(median "$cond" T2)"; done
b="$(median B)" c="$(median C)"
if [[ "$b" == NA && "$c" == NA ]]; then winner=NA
elif [[ "$c" == NA ]]; then winner=B
elif [[ "$b" != NA ]] && awk -v b="$b" -v c="$c" 'BEGIN {exit !(b-c>=2)}'; then winner=B
else winner=C; fi
a="$(median A)" prev="$(median "$winner")"
if [[ "$a" != NA ]] && { [[ "$prev" == NA ]] || awk -v a="$a" -v p="$prev" 'BEGIN {exit !(a-p>=2)}'; }; then winner=A; fi
printf '胜出条件：%s\n' "$winner"
printf 'A、B 中全部复现未打开的文本文件：\n'
if [[ -f "$out_root/audit.tsv" ]]; then
	awk -F '\t' 'NR>1 && ($2=="A" || $2=="B") && $1=="text" && $6==0 {print $2 "\t" $5}' "$out_root/audit.tsv" | sort -u
fi
