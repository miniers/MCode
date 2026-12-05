#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/lib.sh"
[[ $# == 1 ]] || { echo "用法：audit.sh <out_root>" >&2; exit 2; }
mkdir -p "$1"
out_root="$(cd "$1" && pwd)"
mkdir -p "$out_root"
audit="$out_root/audit.tsv"
leaks="$out_root/leaks.txt"
printf 'kind\tcond\trep\ttool\tpath\topened_count\n' > "$audit"
: > "$leaks"
for log in "$out_root"/logs/*.jsonl; do
	[[ -f "$log" ]] || continue
	base="$(basename "$log" .jsonl)"
	cond="${base#*-}"; cond="${cond%%-*}"
	rep="${base##*-}"
	sanitized="$(jq -c 'del(.memory_paths)' "$log")"
	for marker in ponytail PONYTAIL RTK.md ASD-STE100 /Users/liukai/.claude /Users/liukai/.agents; do
		if grep -Fq "$marker" <<< "$sanitized"; then printf 'LEAK\t%s\t%s\n' "$base" "$marker" >> "$leaks"; fi
	done
	while IFS=$'\t' read -r tool path; do
		[[ -n "$path" ]] || continue
		printf 'opened\t%s\t%s\t%s\t%s\t\n' "$cond" "$rep" "$tool" "$path" >> "$audit"
	done < <(jq -r '.message.content[]? | select(.type == "tool_use") | [.name, (.input.file_path // .input.path // .input.pattern // .input.command // "")] | @tsv' "$log" 2>/dev/null || true)
done

inventory="$(mktemp)"
trap 'rm -f "$inventory"' EXIT
for cond in A B C; do
	: > "$inventory"
	for work in "$out_root"/work/*-"$cond"-*; do
		[[ -d "$work" ]] || continue
		find "$work" -type f | while IFS= read -r path; do
			rel="${path#"$work"/}"
			case "$rel" in
				AGENTS.md|CLAUDE.md|.agents/skills/*|.claude/skills/*|docs/mygo-1.0-migration*.md|internal/providers/*/README.md) printf '%s\n' "$rel" ;;
				docs/dev/*) [[ "$rel" == *.md ]] && printf '%s\n' "$rel" ;;
			esac
		done >> "$inventory"
	done
	sort -u "$inventory" -o "$inventory"
	while IFS= read -r rel; do
		count="$(awk -F '\t' -v c="$cond" -v p="$rel" '$1=="opened" && $2==c && ($5==p || $5 ~ "/" p "$") {n++} END {print n+0}' "$audit")"
		printf 'text\t%s\tall\t\t%s\t%s\n' "$cond" "$rel" "$count" >> "$audit"
	done < "$inventory"
done
if [[ ! -s "$leaks" ]]; then echo '未发现指定泄漏标记' > "$leaks"; fi
