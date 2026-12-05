#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/lib.sh"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
out="$tmp/out"

source "$ABLATION_DIR/grade.sh"
cat > "$tmp/provider.toml" <<'EOF'
[model_providers.fake]
name = "Fake"
base_url = "https://example.invalid"
wire_api = "responses"
experimental_bearer_token = "fake-token"
env_key = "FAKE_API_KEY"
api_key = "fake-key"
secret = "fake-secret"
password = "fake-password"
EOF
{
	printf 'model = "fake-model"\nmodel_provider = "fake"\n'
	cat "$tmp/provider.toml"
	printf '[unrelated]\ntoken = "not-a-provider-key"\n'
} > "$tmp/source-config.toml"
mkdir "$tmp/config"
ABLATION_CODEX_CONFIG="$tmp/source-config.toml" write_judge_config "$tmp/config"
awk '/^\[model_providers.fake\]$/ {active=1} active {print}' "$tmp/config/config.toml" > "$tmp/copied-provider.toml"
cmp "$tmp/provider.toml" "$tmp/copied-provider.toml"
perl -e 'exit (((stat($ARGV[0]))[2] & 0777) == 0600 ? 0 : 1)' "$tmp/config/config.toml"

[[ "$(printf '%s\n' '```json' '{"score":3,"reason":"ok"}' '```' | parse_judge_score)" == 3 ]]
[[ "$(printf '%s\n' '{"score":3,"reason":"ok"}' | parse_judge_score)" == 3 ]]
[[ "$(printf '%s\n' '{"score":1}' '最后评分：{"score":4,"reason":"包含 { 和 }","details":{"ok":true}}' | parse_judge_score)" == 4 ]]
for invalid in '没有评分' '{"score":5}' '{"score":"3"}' '{"score":true}' '{"score":3} {"reason":"缺少分数"}'; do
	if printf '%s\n' "$invalid" | parse_judge_score > /dev/null; then exit 1; fi
done

mkdir "$tmp/bin"
cat > "$tmp/bin/codex" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1" == exec ]]
shift
workdir=""
while (( $# )); do
	if [[ "$1" == -C ]]; then workdir="$2"; shift; fi
	shift
done
[[ -n "$workdir" && "$workdir" != "$CODEX_HOME" ]]
[[ -z "$(find "$workdir" -mindepth 1 -maxdepth 1 -print)" ]]
perl -e 'for (@ARGV) { exit 1 unless ((stat($_))[2] & 0777) == 0700 }' "$CODEX_HOME" "$workdir"
perl -e 'exit (((stat($ARGV[0]))[2] & 0777) == 0600 ? 0 : 1)' "$CODEX_HOME/config.toml"
printf '%s\n%s\n' "$CODEX_HOME" "$workdir" > "$ABLATION_SELFTEST_JUDGE_STATE"
[[ -n "$(cat)" ]]
if [[ "${ABLATION_SELFTEST_JUDGE_FAILURE:-0}" == 1 ]]; then
	printf '%s\n' '{"type":"error","message":"fake judge error"}' '{"type":"turn.failed","error":{"message":"fake turn failure"}}'
	exit 1
fi
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"```json\n{\"score\":3,\"reason\":\"ok\"}\n```"}}'
EOF
chmod +x "$tmp/bin/codex"
printf '%s\n' '假评审' > "$tmp/judge-prompt.txt"
judge_env=("PATH=$tmp/bin:$PATH" "ABLATION_CODEX_CONFIG=$tmp/source-config.toml" "ABLATION_SELFTEST_JUDGE_STATE=$tmp/judge-state" "ABLATION_JUDGE_ONLY=$tmp/judge-prompt.txt")
[[ "$(env "${judge_env[@]}" bash "$ABLATION_DIR/grade.sh")" == 3 ]]
while IFS= read -r dir; do [[ ! -e "$dir" ]]; done < "$tmp/judge-state"
if env "${judge_env[@]}" ABLATION_SELFTEST_JUDGE_FAILURE=1 bash "$ABLATION_DIR/grade.sh" > "$tmp/judge-stdout" 2> "$tmp/judge-stderr"; then exit 1; fi
[[ ! -s "$tmp/judge-stdout" ]]
grep -Fq 'fake judge error' "$tmp/judge-stderr"
grep -Fq 'fake turn failure' "$tmp/judge-stderr"
while IFS= read -r dir; do [[ ! -e "$dir" ]]; done < "$tmp/judge-state"

printf '#!/usr/bin/env bash\nexit 1\n' > "$tmp/bin/go"
chmod +x "$tmp/bin/go"
mkdir -p "$tmp/grade/diffs"
for cond in A B; do
	mkdir -p "$tmp/grade/work/T1-$cond-1/internal/ui"
	touch "$tmp/grade/diffs/T1-$cond-1.diff"
done
if env "${judge_env[@]}" ABLATION_JUDGE_ONLY= ABLATION_SELFTEST_JUDGE_FAILURE=1 bash "$ABLATION_DIR/grade.sh" "$tmp/grade" > "$tmp/grade-stdout" 2> "$tmp/grade-stderr"; then exit 1; fi
[[ "$(awk -F '\t' 'NR>1 && $5=="NA" && $6=="NA" {n++} END {print n+0}' "$tmp/grade/scores.tsv")" == 2 ]]

mkdir -p "$tmp/source/docs/dev" "$tmp/source/.agents/skills/s"
cat > "$tmp/source/AGENTS.md" <<'EOF'
# AGENTS.md
## 通用
通用规则
## Go 与协议
协议规则
## 桌面 UI
界面规则
EOF
printf '开发文档\n' > "$tmp/source/docs/dev/x.md"
printf '技能\n' > "$tmp/source/.agents/skills/s/SKILL.md"
for cond in A B C; do
	mkdir -p "$out/work/T1-$cond-1"
	materialize "$cond" "$tmp/source" "$out/work/T1-$cond-1"
done
[[ -f "$out/work/T1-A-1/docs/dev/x.md" && -f "$out/work/T1-A-1/.agents/skills/s/SKILL.md" ]]
cmp "$tmp/source/AGENTS.md" "$out/work/T1-B-1/AGENTS.md"
[[ "$(grep -c '^## ' "$out/work/T1-C-1/AGENTS.md")" == 1 ]]
[[ ! -e "$out/work/T1-B-1/.agents" && ! -e "$out/work/T1-B-1/docs/dev" ]]
mkdir "$tmp/empty" "$tmp/missing"
materialize A "$tmp/empty" "$tmp/missing"
materialize C "$tmp/empty" "$tmp/missing"
cp -R "$tmp/source" "$tmp/stripped"
strip_text "$tmp/stripped"
[[ ! -e "$tmp/stripped/AGENTS.md" && ! -e "$tmp/stripped/.agents" && ! -e "$tmp/stripped/docs/dev" ]]

mkdir "$tmp/seal1" "$tmp/seal2"
echo same > "$tmp/seal1/file"
echo same > "$tmp/seal2/file"
seal "$tmp/seal1"
seal "$tmp/seal2"
[[ "$(git -C "$tmp/seal1" rev-parse HEAD)" == "$(git -C "$tmp/seal2" rev-parse HEAD)" ]]

mkdir -p "$tmp/audit/logs"
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/work/AGENTS.md"}}]}}' '{"type":"init","memory_paths":["/Users/liukai/.claude/projects/example"]}' '{"type":"assistant","message":{"content":[{"type":"text","text":"ponytail"}]}}' > "$tmp/audit/logs/T1-A-1.jsonl"
bash "$ABLATION_DIR/audit.sh" "$tmp/audit"
grep -Fq $'Read\t/work/AGENTS.md' "$tmp/audit/audit.tsv"
grep -Fq 'ponytail' "$tmp/audit/leaks.txt"
! grep -Fq '/Users/liukai/.claude' "$tmp/audit/leaks.txt"

cat > "$tmp/scores.tsv" <<'EOF'
task	cond	rep	probe_ratio	judge	score
T1	A	1	1	1	7
T1	A	2	1	1	7
T1	A	3	1	1	7
T2	A	1	1	1	7
T2	A	2	1	1	7
T2	A	3	1	1	7
T1	B	1	1	3	9
T1	B	2	1	3	9
T1	B	3	1	3	9
T2	B	1	1	3	9
T2	B	2	1	3	9
T2	B	3	1	3	9
T1	C	1	1	0	6
T1	C	2	1	0	6
T1	C	3	1	0	6
T2	C	1	1	0	6
T2	C	2	1	0	6
T2	C	3	1	0	6
EOF
touch "$tmp/audit.tsv"
winner="$(bash "$ABLATION_DIR/report.sh" "$tmp" | sed -n 's/^胜出条件：//p')"
[[ "$winner" == B ]]
printf 'T1\tB\t4\t1\tNA\tNA\nT1\tB\t5\t1\tNA\tNA\nT1\tB\t6\t1\tNA\tNA\n' >> "$tmp/scores.tsv"
bash "$ABLATION_DIR/report.sh" "$tmp" > "$tmp/report.txt"
grep -Fqx 'NA 数量：3' "$tmp/report.txt"
grep -Fqx $'B\t9.000\t9\t9' "$tmp/report.txt"
grep -Fqx '胜出条件：B' "$tmp/report.txt"
printf 'task\tcond\trep\tprobe_ratio\tjudge\tscore\nT1\tB\t1\t1\tNA\tNA\n' > "$tmp/scores.tsv"
bash "$ABLATION_DIR/report.sh" "$tmp" > "$tmp/report.txt"
grep -Fqx 'NA 数量：1' "$tmp/report.txt"
grep -Fqx '胜出条件：NA' "$tmp/report.txt"
