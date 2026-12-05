#!/usr/bin/env bash
set -euo pipefail

ABLATION_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(git -C "$ABLATION_DIR/../.." rev-parse --show-toplevel)"

snapshot() {
	local commit="$1" dir="$2"
	mkdir -p "$dir"
	git -C "$REPO_ROOT" archive "$commit" | tar -x -C "$dir"
}

strip_text() {
	local dir="$1"
	rm -rf "$dir/AGENTS.md" "$dir/CLAUDE.md" "$dir/.agents" "$dir/.claude" \
		"$dir/.cursor" "$dir/docs/dev" "$dir/docs/superpowers" "$dir/docs/reviews"
	rm -f "$dir"/docs/mygo-1.0-migration*.md "$dir"/internal/providers/*/README.md
}

copy_path() {
	local src="$1" dst="$2"
	[[ -e "$src" ]] || return 0
	mkdir -p "$(dirname "$dst")"
	cp -R "$src" "$dst"
}

materialize() {
	local cond="$1" src="$2" dir="$3" f
	copy_path "$src/AGENTS.md" "$dir/AGENTS.md"
	copy_path "$src/CLAUDE.md" "$dir/CLAUDE.md"
	case "$cond" in
		A)
			copy_path "$src/.agents/skills" "$dir/.agents/skills"
			copy_path "$src/.agents/skills" "$dir/.claude/skills"
			copy_path "$src/docs/dev" "$dir/docs/dev"
			for f in "$src"/docs/mygo-1.0-migration*.md "$src"/internal/providers/*/README.md; do
				[[ -f "$f" ]] || continue
				copy_path "$f" "$dir/${f#"$src"/}"
			done
			;;
		B) ;;
		C)
			if [[ -f "$dir/AGENTS.md" ]]; then
				awk '/^## / {n++; if (n == 2) exit} {print}' "$dir/AGENTS.md" > "$dir/AGENTS.md.tmp"
				mv "$dir/AGENTS.md.tmp" "$dir/AGENTS.md"
			fi
			;;
		*) echo "未知条件：$cond" >&2; return 2 ;;
	esac
}

seal() {
	local dir="$1"
	git -C "$dir" init -q -b main
	git -C "$dir" add -A
	GIT_AUTHOR_NAME='Ablation' GIT_AUTHOR_EMAIL='ablation@example.invalid' \
	GIT_COMMITTER_NAME='Ablation' GIT_COMMITTER_EMAIL='ablation@example.invalid' \
	GIT_AUTHOR_DATE='2000-01-01T00:00:00Z' GIT_COMMITTER_DATE='2000-01-01T00:00:00Z' \
		git -C "$dir" -c commit.gpgsign=false commit -q -m 'ablation baseline'
}
