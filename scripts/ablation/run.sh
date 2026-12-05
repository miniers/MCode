#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/lib.sh"
[[ $# == 4 ]] || { echo "用法：run.sh <task> <cond> <rep> <out_root>" >&2; exit 2; }
task="$1" cond="$2" rep="$3" out_root="$4"
mkdir -p "$out_root"
out_root="$(cd "$out_root" && pwd)"
work="$out_root/work/$task-$cond-$rep"
base="$task-$cond-$rep"
[[ -d "$work/.git" ]] || { echo "工作目录缺少准备提交：$work" >&2; exit 2; }
mkdir -p "$out_root/logs" "$out_root/diffs"
settings="$HOME/.claude/settings.json"
[[ -r "$settings" ]] || { echo "缺少 Claude 设置文件" >&2; exit 2; }
export ANTHROPIC_BASE_URL="$(jq -r '.env.ANTHROPIC_BASE_URL // empty' "$settings")"
export ANTHROPIC_AUTH_TOKEN="$(jq -r '.env.ANTHROPIC_AUTH_TOKEN // .env.ANTHROPIC_API_KEY // empty' "$settings")"
[[ -n "$ANTHROPIC_AUTH_TOKEN" ]] || { echo "Claude 设置中缺少认证环境值" >&2; exit 2; }
prompt="$(cat "$ABLATION_DIR/tasks/$task/prompt.md")"
cd "$work"
status=0
perl -e 'alarm 1500; exec @ARGV' claude -p "$prompt" --setting-sources project --strict-mcp-config \
	--disable-slash-commands --output-format stream-json --verbose --model claude-sonnet-5-5 \
	--permission-mode bypassPermissions --max-budget-usd 6 2>/dev/null \
	| jq -c --arg token "$ANTHROPIC_AUTH_TOKEN" 'walk(if type == "string" then split($token) | join("[REDACTED]") else . end)' \
	> "$out_root/logs/$base.jsonl" || status=$?
git add -A
git diff --cached HEAD | perl -pe 's/\Q$ENV{ANTHROPIC_AUTH_TOKEN}\E/[REDACTED]/g' > "$out_root/diffs/$base.diff"
exit "$status"
