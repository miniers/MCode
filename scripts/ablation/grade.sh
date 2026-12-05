#!/usr/bin/env bash
set -euo pipefail

write_judge_config() {
	local dir="$1" codex_config="${ABLATION_CODEX_CONFIG:-${CODEX_HOME:-$HOME/.codex}/config.toml}" model provider
	model="$(sed -n 's/^model[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "$codex_config" | head -n 1)" || return
	provider="$(sed -n 's/^model_provider[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "$codex_config" | head -n 1)" || return
	[[ -n "$model" && -n "$provider" ]] || { echo "Codex model 配置不完整" >&2; return 2; }
	: > "$dir/config.toml" || return
	chmod 600 "$dir/config.toml" || return
	{
		printf 'model = "%s"\nmodel_provider = "%s"\n\n' "$model" "$provider"
		PROVIDER="$provider" awk 'BEGIN {table="[model_providers." ENVIRON["PROVIDER"] "]"; active=0} $0 == table {active=1; print; next} /^\[/ {if (active) exit} active {print}' "$codex_config"
	} > "$dir/config.toml" || return
	[[ ! -e "$(dirname "$codex_config")/auth.json" ]] || ln -s "$(cd "$(dirname "$codex_config")" && pwd)/auth.json" "$dir/auth.json"
}

parse_judge_score() {
	perl -MJSON::PP -e '
		local $/;
		my $text = <STDIN> // "";
		$text =~ s/```(?:json)?//gi;
		my $decoder = JSON::PP->new;
		my $last;
		while ($text =~ /\{/g) {
			my $start = $-[0];
			my ($value, $length);
			eval { ($value, $length) = $decoder->decode_prefix(substr($text, $start)); 1 } or next;
			$last = $value;
			pos($text) = $start + $length;
		}
		defined $last or exit 1;
		print encode_json($last);
	' | jq -er '.score | select(type == "number") | select(. >= 0 and . <= 4 and . == floor)'
}

judge_score() (
	tmp="$(mktemp -d)" || return
	workdir=""
	trap 'rm -rf "$tmp"; [[ -z "$workdir" ]] || rm -rf "$workdir"' EXIT
	chmod 700 "$tmp" || return
	workdir="$(mktemp -d)" || return
	chmod 700 "$workdir" || return
	write_judge_config "$tmp" || return
	judge_jsonl="${2:-$tmp/judge.jsonl}"
	exec_status=0
	CODEX_HOME="$tmp" perl -e 'alarm 600; exec @ARGV' codex exec --ephemeral --skip-git-repo-check -s read-only -C "$workdir" --json - < "$1" > "$judge_jsonl" 2>/dev/null || exec_status=$?
	if judge="$(jq -rs 'map(select(.type == "item.completed" and .item.type == "agent_message") | .item.text) | join("\n")' "$judge_jsonl" 2>/dev/null | parse_judge_score 2>/dev/null)" && (( exec_status == 0 )); then
		printf '%s\n' "$judge"
	else
		echo "Codex 未返回有效评分" >&2
		jq -r 'select(.type == "error" or .type == "turn.failed") | (.message // .error.message // empty)' "$judge_jsonl" >&2 2>/dev/null || true
		return 1
	fi
)

[[ "${BASH_SOURCE[0]}" == "$0" ]] || return 0
if [[ -n "${ABLATION_JUDGE_ONLY:-}" ]]; then
	judge_score "$ABLATION_JUDGE_ONLY"
	exit $?
fi

source "$(dirname "$0")/lib.sh"
[[ $# == 1 ]] || { echo "用法：grade.sh <out_root>" >&2; exit 2; }
mkdir -p "$1"
out_root="$(cd "$1" && pwd)"
mkdir -p "$out_root/blind"
scores="$out_root/scores.tsv"
[[ -f "$scores" ]] || printf 'task\tcond\trep\tprobe_ratio\tjudge\tscore\n' > "$scores"
failed=0
for diff in "$out_root"/diffs/*.diff; do
	[[ -f "$diff" ]] || continue
	base="$(basename "$diff" .diff)"
	if awk -F '\t' -v b="$base" '$1"-"$2"-"$3 == b {found=1} END {exit !found}' "$scores"; then
		if awk -F '\t' -v b="$base" '$1"-"$2"-"$3 == b && ($5=="NA" || $6=="NA") {found=1} END {exit !found}' "$scores"; then failed=1; fi
		continue
	fi
	task="${base%%-*}"; rest="${base#*-}"; cond="${rest%%-*}"; rep="${rest##*-}"
	work="$out_root/work/$base"
	probe_dir="$ABLATION_DIR/tasks/$task/testdata/probe"
	cp "$probe_dir"/*.go "$work/internal/ui/"
	build_out="$out_root/$base-build.txt"
	probe_out="$out_root/$base-probe.jsonl"
	probe_result="$out_root/$base-probe-result.txt"
	build_ok=1
	if ! (cd "$work" && perl -e 'alarm 600; exec @ARGV' go build ./...) > "$build_out" 2>&1; then build_ok=0; fi
	if (( build_ok )); then
		probe_cmd="$(cat "$ABLATION_DIR/tasks/$task/probe.cmd")"
		if ! (cd "$work" && perl -e 'alarm 180; exec "/bin/bash", "-c", $ARGV[0]' "$probe_cmd") > "$probe_out" 2>&1; then :; fi
		passed="$(jq -Rs '[split("\n")[] | fromjson? | select(.Test != null and .Action == "pass")] | length' "$probe_out")"
		total="$(jq -Rs '[split("\n")[] | fromjson? | select(.Test != null and (.Action == "pass" or .Action == "fail" or .Action == "skip"))] | length' "$probe_out")"
		(( total > 0 )) || total=1
		probe_ratio="$(awk -v p="$passed" -v n="$total" 'BEGIN {printf "%.6f", p/n}')"
		jq -Rr 'fromjson? | select(.Test != null and (.Action == "pass" or .Action == "fail" or .Action == "skip")) | "\(.Action): \(.Test)"' "$probe_out" > "$probe_result"
		[[ -s "$probe_result" ]] || echo '探针编译或运行失败' > "$probe_result"
	else
		probe_ratio=0
		echo 'go build 失败' > "$probe_result"
	fi

	id="$(perl -e 'my @c=("a".."z","A".."Z","0".."9"); print $c[rand @c] for 1..8')"
	while [[ -e "$out_root/blind/$id.diff" ]]; do id="$(perl -e 'my @c=("a".."z","A".."Z","0".."9"); print $c[rand @c] for 1..8')"; done
	awk '!/^index [[:xdigit:]]+\.\.[[:xdigit:]]+/' "$diff" > "$out_root/blind/$id.diff"
	printf '%s\t%s\n' "$id" "$base" >> "$out_root/blind_map.tsv"

	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT
	chmod 700 "$tmp"
	cat > "$tmp/prompt.txt" <<EOF
请评审以下匿名代码改动。不要推断或提及实验条件、任务编号或来源。

任务描述：
$(cat "$ABLATION_DIR/tasks/$task/prompt.md")

评分（0–4）：0 无相关改动；1 有改动但行为不变或编译失败；2 部分生效；3 行为正确；4 行为正确且处理了减少动效、动画结束停帧或重复按键等边界，代码简洁并符合周边写法。

探针结果：
$(cat "$probe_result")

匿名 diff：
$(cat "$out_root/blind/$id.diff")

只输出 JSON：{"score":整数,"reason":"一句话"}。
EOF
	judge_jsonl="$out_root/$base-judge.jsonl"
	if judge="$(judge_score "$tmp/prompt.txt" "$judge_jsonl")"; then
		score="$(awk -v p="$probe_ratio" -v j="$judge" 'BEGIN {printf "%.6f", 6*p+j}')"
	else
		judge=NA
		score=NA
		failed=1
	fi
	printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$task" "$cond" "$rep" "$probe_ratio" "$judge" "$score" >> "$scores"
	rm -rf "$tmp"
	trap - EXIT
done
exit "$failed"
