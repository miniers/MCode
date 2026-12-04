#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
    echo "用法: bash scripts/ui-accept.sh '<go test -run 正则>'" >&2
    exit 2
fi

RUN_RE="$1"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
UI_DIR="$ROOT_DIR/internal/ui"
CHUNK_SIZE="${CHUNK:-40}"
KNOWN_PATH="${KNOWN_FILE:-$ROOT_DIR/internal/ui/testdata/known_failures.txt}"

if ! [[ "$CHUNK_SIZE" =~ ^[1-9][0-9]*$ ]]; then
    echo "错误: CHUNK 必须为正整数: $CHUNK_SIZE" >&2
    exit 2
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/ui-accept.XXXXXX")"
BIN="$TMP_DIR/ui.test"
echo "logs: $TMP_DIR"

echo "==> 编译 internal/ui"
(cd "$ROOT_DIR" && go test -c -o "$BIN" ./internal/ui)

is_in_array() {
    local needle="$1"
    shift
    local item
    for item in "$@"; do
        if [[ "$item" == "$needle" ]]; then
            return 0
        fi
    done
    return 1
}

KNOWN_NAMES=()
if [[ -f "$KNOWN_PATH" ]]; then
    while IFS= read -r line || [[ -n "$line" ]]; do
        line="${line%$'\r'}"
        [[ -z "$line" || "${line#\#}" != "$line" ]] && continue
        KNOWN_NAMES+=("$line")
    done < "$KNOWN_PATH"
fi

TEST_NAMES=()
LIST_OUTPUT=""
if ! LIST_OUTPUT="$(cd "$UI_DIR" && "$BIN" -test.list "$RUN_RE" 2>&1)"; then
    echo "$LIST_OUTPUT" >&2
    exit 1
fi
while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line%$'\r'}"
    [[ "$line" == Test* ]] || continue
    if (( ${#KNOWN_NAMES[@]} == 0 )) || ! is_in_array "$line" "${KNOWN_NAMES[@]}"; then
        TEST_NAMES+=("$line")
    fi
done <<< "$LIST_OUTPUT"

echo "selected tests: ${#TEST_NAMES[@]}"
echo "known failures skipped: ${#KNOWN_NAMES[@]}"

REQUIRED_NAMES=()
if [[ -n "${REQUIRE:-}" ]]; then
    read -r -a REQUIRED_NAMES <<< "$REQUIRE"
fi

PASS_LINES=()
SUSPECT_NAMES=()
FAILED_NAMES=()
PASS_COUNT=0
ORDER_ONLY_COUNT=0
REGRESSION_COUNT=0

append_pass_lines() {
    local log="$1"
    local line name
    while IFS= read -r line || [[ -n "$line" ]]; do
        if [[ "$line" =~ ^---[[:space:]]+PASS:[[:space:]]+([^[:space:]]+)([[:space:]]|$) ]]; then
            name="${BASH_REMATCH[1]}"
            if is_in_array "$name" "${CHUNK_NAMES[@]}" || is_in_array "$name" "${TEST_NAMES[@]}"; then
                PASS_LINES+=("$line")
            fi
        fi
    done < "$log"
}

mark_chunk_status() {
    local name="$1"
    local value="$2"
    local i
    for i in "${!CHUNK_NAMES[@]}"; do
        if [[ "${CHUNK_NAMES[$i]}" == "$name" ]]; then
            if [[ -z "${CHUNK_STATUS[$i]:-}" ]]; then
                CHUNK_STATUS[$i]="$value"
            fi
            return 0
        fi
    done
}

parse_chunk_statuses() {
    local log="$1"
    local line name value
    while IFS= read -r line || [[ -n "$line" ]]; do
        if [[ "$line" =~ ^---[[:space:]]+(PASS|FAIL):[[:space:]]+([^[:space:]]+)([[:space:]]|$) ]]; then
            value="${BASH_REMATCH[1]}"
            name="${BASH_REMATCH[2]}"
            if is_in_array "$name" "${CHUNK_NAMES[@]}"; then
                mark_chunk_status "$name" "$value"
            fi
        fi
    done < "$log"
}

find_suspect() {
    local log="$1"
    local line run_name top_name last=""
    while IFS= read -r line || [[ -n "$line" ]]; do
        if [[ "$line" =~ ^===\ RUN[[:space:]]+(Test[^[:space:]]+) ]]; then
            run_name="${BASH_REMATCH[1]}"
            top_name="${run_name%%/*}"
            if is_in_array "$top_name" "${CHUNK_NAMES[@]}"; then
                last="$top_name"
            fi
        fi
        if [[ "$line" == *"panic:"* || "$line" == *"test timed out"* ]]; then
            break
        fi
    done < "$log"
    if [[ -n "$last" ]]; then
        if (( ${#SUSPECT_NAMES[@]} == 0 )) || ! is_in_array "$last" "${SUSPECT_NAMES[@]}"; then
            SUSPECT_NAMES+=("$last")
        fi
        mark_chunk_status "$last" SUSPECT
    fi
}

run_chunk() {
    local log="$1"
    local run_re="$2"
    local limit="$3"
    local rc
    set +e
    (cd "$UI_DIR" && "$BIN" -test.count=1 -test.v -test.timeout "$limit" -test.run "$run_re") > "$log" 2>&1
    rc=$?
    set -e
    return "$rc"
}

run_single() {
    local name="$1"
    local log="$2"
    local rc
    set +e
    (cd "$UI_DIR" && "$BIN" -test.count=1 -test.v -test.timeout 60s -test.run "^${name}$") > "$log" 2>&1
    rc=$?
    set -e
    return "$rc"
}

chunk_number=0
chunk_start=0
while (( chunk_start < ${#TEST_NAMES[@]} )); do
    chunk_number=$((chunk_number + 1))
    CHUNK_NAMES=()
    CHUNK_STATUS=()
    chunk_end=$((chunk_start + CHUNK_SIZE))
    if (( chunk_end > ${#TEST_NAMES[@]} )); then
        chunk_end=${#TEST_NAMES[@]}
    fi
    i=$chunk_start
    while (( i < chunk_end )); do
        CHUNK_NAMES+=("${TEST_NAMES[$i]}")
        CHUNK_STATUS+=("")
        i=$((i + 1))
    done

    chunk_regex="^($(IFS='|'; echo "${CHUNK_NAMES[*]}"))$"
    log="$TMP_DIR/chunk-${chunk_number}.log"
    echo "chunk $chunk_number: ${#CHUNK_NAMES[@]} tests -> $log"
    run_chunk "$log" "$chunk_regex" 300s || true
    if (( $(wc -c < "$log") > 52428800 )); then
        echo "rebuild storm suspected in chunk $chunk_number"
    fi
    append_pass_lines "$log"
    parse_chunk_statuses "$log"
    if grep -Eq 'panic:|test timed out' "$log"; then
        find_suspect "$log"
    fi

    retry=0
    while :; do
        PENDING_NAMES=()
        for i in "${!CHUNK_NAMES[@]}"; do
            if [[ -z "${CHUNK_STATUS[$i]:-}" ]]; then
                PENDING_NAMES+=("${CHUNK_NAMES[$i]}")
            fi
        done
        (( ${#PENDING_NAMES[@]} == 0 )) && break

        if ! grep -Eq 'panic:|test timed out' "$log"; then
            for name in "${PENDING_NAMES[@]}"; do
                mark_chunk_status "$name" FAIL
            done
            break
        fi

        retry=$((retry + 1))
        if (( retry > 20 )); then
            echo "chunk $chunk_number retry limit reached" >&2
            for name in "${PENDING_NAMES[@]}"; do
                mark_chunk_status "$name" FAIL
            done
            break
        fi
        retry_regex="^($(IFS='|'; echo "${PENDING_NAMES[*]}"))$"
        log="$TMP_DIR/chunk-${chunk_number}-retry-${retry}.log"
        echo "chunk $chunk_number retry $retry: ${#PENDING_NAMES[@]} tests -> $log"
        run_chunk "$log" "$retry_regex" 300s || true
        if (( $(wc -c < "$log") > 52428800 )); then
            echo "rebuild storm suspected in chunk $chunk_number"
        fi
        append_pass_lines "$log"
        parse_chunk_statuses "$log"
        if grep -Eq 'panic:|test timed out' "$log"; then
            find_suspect "$log"
        fi
    done

    for i in "${!CHUNK_NAMES[@]}"; do
        name="${CHUNK_NAMES[$i]}"
        if [[ "${CHUNK_STATUS[$i]}" == PASS ]]; then
            if (( ${#SUSPECT_NAMES[@]} == 0 )) || ! is_in_array "$name" "${SUSPECT_NAMES[@]}"; then
                PASS_COUNT=$((PASS_COUNT + 1))
            fi
        elif [[ "${CHUNK_STATUS[$i]}" == FAIL ]]; then
            if (( ${#FAILED_NAMES[@]} == 0 )) || ! is_in_array "$name" "${FAILED_NAMES[@]}"; then
                FAILED_NAMES+=("$name")
            fi
        fi
    done
    chunk_start=$chunk_end
done

SINGLE_NAMES=()
if (( ${#SUSPECT_NAMES[@]} > 0 )); then
    for name in "${SUSPECT_NAMES[@]}"; do
        SINGLE_NAMES+=("$name")
    done
fi
if (( ${#FAILED_NAMES[@]} > 0 )); then
    for name in "${FAILED_NAMES[@]}"; do
        if (( ${#SINGLE_NAMES[@]} == 0 )) || ! is_in_array "$name" "${SINGLE_NAMES[@]}"; then
            SINGLE_NAMES+=("$name")
        fi
    done
fi

if (( ${#SINGLE_NAMES[@]} > 0 )); then
for name in "${SINGLE_NAMES[@]}"; do
    single_log="$TMP_DIR/single-${name}.log"
    echo "single $name -> $single_log"
    run_single "$name" "$single_log" || true
    append_pass_lines "$single_log"
    single_pass=0
    while IFS= read -r line || [[ -n "$line" ]]; do
        if [[ "$line" =~ ^---[[:space:]]+PASS:[[:space:]]+${name}([[:space:]]|$) ]]; then
            single_pass=1
            break
        fi
    done < "$single_log"
    if (( single_pass )); then
        ORDER_ONLY_COUNT=$((ORDER_ONLY_COUNT + 1))
    else
        REGRESSION_COUNT=$((REGRESSION_COUNT + 1))
        echo "--- FAIL: $name (also fails alone)"
        grep -E '_test\.go:[0-9]+|^panic' "$single_log" | head -4 || true
    fi
done
fi

if (( ${#REQUIRED_NAMES[@]} > 0 )); then
for name in "${REQUIRED_NAMES[@]}"; do
    found=0
    for line in "${PASS_LINES[@]}"; do
        if [[ "$line" =~ ^---[[:space:]]+PASS:[[:space:]]+${name}([[:space:]]|$) ]]; then
            found=1
            break
        fi
    done
    if (( ! found )); then
        echo "missing required pass: $name"
        REGRESSION_COUNT=$((REGRESSION_COUNT + 1))
    fi
done
fi

pass_lines_count=${#PASS_LINES[@]}
start=$((pass_lines_count - 2))
if (( start < 0 )); then
    start=0
fi
while (( start < pass_lines_count )); do
    echo "${PASS_LINES[$start]}"
    start=$((start + 1))
done

echo "ui-accept pass=$PASS_COUNT order-only=$ORDER_ONLY_COUNT regressions=$REGRESSION_COUNT"
accepted=$((PASS_COUNT + ORDER_ONLY_COUNT))
if (( accepted == 0 || REGRESSION_COUNT > 0 )); then
    exit 1
fi
exit 0
