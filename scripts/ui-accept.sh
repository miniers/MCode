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

if [[ -n "${JOBS:-}" ]]; then
    JOB_COUNT="$JOBS"
else
    ncpu="$(getconf _NPROCESSORS_ONLN 2>/dev/null || true)"
    if ! [[ "$ncpu" =~ ^[1-9][0-9]*$ ]]; then
        ncpu="$(sysctl -n hw.ncpu 2>/dev/null || true)"
    fi
    if ! [[ "$ncpu" =~ ^[1-9][0-9]*$ ]]; then
        ncpu=1
    fi
    JOB_COUNT=$((ncpu / 2))
    if (( JOB_COUNT < 1 )); then
        JOB_COUNT=1
    fi
fi

if ! [[ "$JOB_COUNT" =~ ^[1-9][0-9]*$ ]]; then
    echo "错误: JOBS 必须为正整数: $JOB_COUNT" >&2
    exit 2
fi

POOL_PIDS=()

cleanup_pool() {
    local pid
    if (( ${#POOL_PIDS[@]} > 0 )); then
        for pid in "${POOL_PIDS[@]}"; do
            kill -TERM "$pid" 2>/dev/null || true
        done
        for pid in "${POOL_PIDS[@]}"; do
            wait "$pid" 2>/dev/null || true
        done
        POOL_PIDS=()
    fi
}

trap 'cleanup_pool; exit 130' INT
trap 'cleanup_pool; exit 143' TERM
trap 'cleanup_pool' EXIT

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
echo "jobs: $JOB_COUNT"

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
            if { (( ${#CHUNK_NAMES[@]} > 0 )) && is_in_array "$name" "${CHUNK_NAMES[@]}"; } || { (( ${#TEST_NAMES[@]} > 0 )) && is_in_array "$name" "${TEST_NAMES[@]}"; }; then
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

run_test_cmd() {
    local log="$1"
    shift
    local child_pid=""
    local rc=0
    trap 'trap - TERM INT; if [[ -n "$child_pid" ]]; then kill -TERM "$child_pid" 2>/dev/null || true; wait "$child_pid" 2>/dev/null || true; fi; exit 143' TERM INT
    set +e
    (cd "$UI_DIR" && exec "$@") < /dev/null > "$log" 2>&1 &
    child_pid=$!
    wait "$child_pid"
    rc=$?
    set -e
    trap - TERM INT
    return "$rc"
}

run_chunk() {
    local log="$1"
    local run_re="$2"
    local limit="$3"
    run_test_cmd "$log" "$BIN" -test.count=1 -test.v -test.timeout "$limit" -test.run "$run_re"
}

run_single() {
    local name="$1"
    local log="$2"
    run_test_cmd "$log" "$BIN" -test.count=1 -test.v -test.timeout 60s -test.run "^${name}$"
}

pool_run() {
    if [[ "${1:-}" == "--wait" ]]; then
        local pid
        if (( ${#POOL_PIDS[@]} > 0 )); then
            for pid in "${POOL_PIDS[@]}"; do
                wait "$pid"
            done
        fi
        POOL_PIDS=()
        return 0
    fi

    while (( ${#POOL_PIDS[@]} >= JOB_COUNT )); do
        local alive=()
        local pid
        for pid in "${POOL_PIDS[@]}"; do
            if kill -0 "$pid" 2>/dev/null; then
                alive+=("$pid")
            else
                wait "$pid"
            fi
        done
        if (( ${#alive[@]} > 0 )); then
            POOL_PIDS=("${alive[@]}")
        else
            POOL_PIDS=()
        fi
        if (( ${#POOL_PIDS[@]} >= JOB_COUNT )); then
            sleep 0.2
        fi
    done

    (
        POOL_PIDS=()
        trap - INT TERM EXIT
        "$@"
    ) &
    POOL_PIDS+=("$!")
}

process_chunk() {
    local chunk_number="$1"
    local chunk_start="$2"
    local chunk_end="$3"
    local CHUNK_NAMES=()
    local CHUNK_STATUS=()
    local SUSPECT_NAMES=()
    local PASS_LINES=()
    local PENDING_NAMES=()
    local i log chunk_regex retry retry_regex name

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

    : > "$TMP_DIR/chunk-${chunk_number}.pass"
    if (( ${#PASS_LINES[@]} > 0 )); then
        printf '%s\n' "${PASS_LINES[@]}" > "$TMP_DIR/chunk-${chunk_number}.pass"
    fi

    : > "$TMP_DIR/chunk-${chunk_number}.suspects"
    if (( ${#SUSPECT_NAMES[@]} > 0 )); then
        printf '%s\n' "${SUSPECT_NAMES[@]}" > "$TMP_DIR/chunk-${chunk_number}.suspects"
    fi

    : > "$TMP_DIR/chunk-${chunk_number}.status"
    for i in "${!CHUNK_NAMES[@]}"; do
        printf '%s %s\n' "${CHUNK_NAMES[$i]}" "${CHUNK_STATUS[$i]}" >> "$TMP_DIR/chunk-${chunk_number}.status"
    done
}

run_single_job() {
    local name="$1"
    local single_log="$2"
    echo "single $name -> $single_log"
    run_single "$name" "$single_log" || true
}

CHUNK_NAMES=()
chunk_number=0
chunk_start=0
while (( chunk_start < ${#TEST_NAMES[@]} )); do
    chunk_number=$((chunk_number + 1))
    chunk_end=$((chunk_start + CHUNK_SIZE))
    if (( chunk_end > ${#TEST_NAMES[@]} )); then
        chunk_end=${#TEST_NAMES[@]}
    fi
    pool_run process_chunk "$chunk_number" "$chunk_start" "$chunk_end"
    chunk_start=$chunk_end
done
pool_run --wait

chunk_idx=1
while (( chunk_idx <= chunk_number )); do
    while IFS= read -r line || [[ -n "$line" ]]; do
        [[ -z "$line" ]] && continue
        PASS_LINES+=("$line")
    done < "$TMP_DIR/chunk-${chunk_idx}.pass"

    while IFS= read -r name || [[ -n "$name" ]]; do
        [[ -z "$name" ]] && continue
        if (( ${#SUSPECT_NAMES[@]} == 0 )) || ! is_in_array "$name" "${SUSPECT_NAMES[@]}"; then
            SUSPECT_NAMES+=("$name")
        fi
    done < "$TMP_DIR/chunk-${chunk_idx}.suspects"

    while IFS=' ' read -r name status || [[ -n "$name" ]]; do
        [[ -z "$name" ]] && continue
        if [[ "$status" == PASS ]]; then
            if (( ${#SUSPECT_NAMES[@]} == 0 )) || ! is_in_array "$name" "${SUSPECT_NAMES[@]}"; then
                PASS_COUNT=$((PASS_COUNT + 1))
            fi
        elif [[ "$status" == FAIL ]]; then
            if (( ${#FAILED_NAMES[@]} == 0 )) || ! is_in_array "$name" "${FAILED_NAMES[@]}"; then
                FAILED_NAMES+=("$name")
            fi
        fi
    done < "$TMP_DIR/chunk-${chunk_idx}.status"
    chunk_idx=$((chunk_idx + 1))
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
        pool_run run_single_job "$name" "$single_log"
    done
    pool_run --wait

    for name in "${SINGLE_NAMES[@]}"; do
        single_log="$TMP_DIR/single-${name}.log"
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
