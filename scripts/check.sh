#!/usr/bin/env bash
set -euo pipefail

# 统一检查入口：格式、构建、go vet、依赖规则、单测，可选 --race 与 --changed。
# 兼容 macOS 自带 bash 3.2（不用 mapfile / readarray / 关联数组）。
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

# 检查期间禁止 gostash 自动 GC，避免并发 go 构建/测试中途删除缓存文件。
export GOSTASH_GC_ENABLED=false

RACE=0
CHANGED=0
SERIAL=0
for arg in "$@"; do
    case "$arg" in
    --race)
        RACE=1
        ;;
    --changed)
        CHANGED=1
        ;;
    --serial)
        SERIAL=1
        ;;
    *)
        echo "用法: $0 [--race] [--changed] [--serial]" >&2
        exit 2
        ;;
    esac
done

COUNT_FLAG=""
if [[ $CHANGED -eq 0 ]]; then
    COUNT_FLAG="-count=1"
fi

# --changed 模式仅用于跳过未改动 web/ 的前端检查；无 upstream 或查询失败时回退为照常跑。
should_run_web_checks() {
    if [[ $CHANGED -eq 0 ]]; then
        return 0
    fi
    local merge_base
    if ! merge_base="$(git merge-base HEAD '@{upstream}' 2>/dev/null)" || [[ -z "$merge_base" ]]; then
        return 0
    fi
    local diff_files untracked_files
    if ! diff_files="$(git diff --name-only "$merge_base" 2>/dev/null)"; then
        return 0
    fi
    if ! untracked_files="$(git ls-files --others --exclude-standard 2>/dev/null)"; then
        return 0
    fi
    if printf '%s\n%s\n' "$diff_files" "$untracked_files" | grep -q '^web/'; then
        return 0
    fi
    return 1
}

# 解析 internal/ui 分片数：显式指定 MCODE_UI_SHARDS 时校验正整数，否则按 ncpu/2 并在 [4, 6] 间钳制（避免与未分片包、internal/app 与 internal/remote 各 3 片分片及 Web 检查并发时过度超卖 CPU）。
resolve_ui_shards() {
    if [[ -n "${MCODE_UI_SHARDS:-}" ]]; then
        if ! [[ "$MCODE_UI_SHARDS" =~ ^[1-9][0-9]*$ ]]; then
            echo "错误: MCODE_UI_SHARDS 必须为正整数: $MCODE_UI_SHARDS" >&2
            exit 1
        fi
        printf '%s' "$MCODE_UI_SHARDS"
        return 0
    fi
    local cpu_count=""
    if command -v sysctl >/dev/null 2>&1; then
        cpu_count="$(sysctl -n hw.ncpu 2>/dev/null || true)"
    fi
    if [[ -z "$cpu_count" ]] && command -v nproc >/dev/null 2>&1; then
        cpu_count="$(nproc 2>/dev/null || true)"
    fi
    if ! [[ "$cpu_count" =~ ^[1-9][0-9]*$ ]]; then
        cpu_count=8
    fi
    local shards=$(( cpu_count / 2 ))
    if (( shards < 4 )); then
        shards=4
    elif (( shards > 6 )); then
        shards=6
    fi
    printf '%s' "$shards"
}

UI_SHARD_COUNT="$(resolve_ui_shards)"

# 解析 internal/app 与 internal/remote 分片数：默认 3 片，显式指定 MCODE_OTHER_SHARDS 时校验正整数。
resolve_other_shards() {
    if [[ -n "${MCODE_OTHER_SHARDS:-}" ]]; then
        if ! [[ "$MCODE_OTHER_SHARDS" =~ ^[1-9][0-9]*$ ]]; then
            echo "错误: MCODE_OTHER_SHARDS 必须为正整数: $MCODE_OTHER_SHARDS" >&2
            exit 1
        fi
        printf '%s' "$MCODE_OTHER_SHARDS"
        return 0
    fi
    printf '%s' "3"
}

OTHER_SHARD_COUNT="$(resolve_other_shards)"

# 低内存/CI 串行模式下降低包内分片数，避免同时编译和运行压垮宿主机。
if [[ $SERIAL -eq 1 ]]; then
    if [[ -z "${MCODE_UI_SHARDS:-}" ]]; then
        UI_SHARD_COUNT=2
    fi
    if [[ -z "${MCODE_OTHER_SHARDS:-}" ]]; then
        OTHER_SHARD_COUNT=2
    fi
fi

total_start=$SECONDS
phase_start=$SECONDS
phase_timings=()

phase_done() {
    local name="$1"
    local now=$SECONDS
    phase_timings+=("${name}"$'\t'"$((now - phase_start))")
    phase_start=$now
}

set_lane_timing_trap() {
    LANE_NAME="$1"
    LANE_FILE="$run_tmp/lane-$2.time"
    LANE_START=$SECONDS
    trap 'printf "%d\t%s\n" "$((SECONDS - LANE_START))" "$LANE_NAME" > "$LANE_FILE"' EXIT
}

print_timings() {
    echo "==> 用时"
    local entry name sec
    if [[ ${#phase_timings[@]} -gt 0 ]]; then
        for entry in "${phase_timings[@]}"; do
            IFS=$'\t' read -r name sec <<< "$entry"
            printf '  %s %ss\n' "$name" "$sec"
        done
    fi
    if [[ -n "${run_tmp:-}" ]] && ls "$run_tmp"/lane-*.time >/dev/null 2>&1; then
        while IFS=$'\t' read -r sec name; do
            printf '  %s %ss\n' "$name" "$sec"
        done < <(cat "$run_tmp"/lane-*.time | sort -t $'\t' -k1,1nr -k2,2)
    fi
    printf '  总计 %ss\n' "$((SECONDS - total_start))"
}

on_exit() {
    local rc=$?
    print_timings || true
    rm -rf "${run_tmp:-}"
    if [[ -n "${lock_held:-}" && "$(head -n 1 "$LOCK_DIR/owner" 2>/dev/null)" == "$$" ]]; then
        rm -rf "$LOCK_DIR"
    fi
    return "$rc"
}

run_tmp="$(mktemp -d)"
trap on_exit EXIT
# 让 Ctrl-C 和 SIGTERM 也走 EXIT trap，保证锁一定释放。
trap 'exit 130' INT
trap 'exit 143' TERM

# 多个会话同时跑检查会超卖 CPU，用全机共享的锁让后到的排队（mkdir 原子，macOS 没有 flock）。
LOCK_DIR="${MCODE_CHECK_LOCK_DIR:-${TMPDIR:-/tmp}/mcode-check.lock}"
lock_held=""
lock_waiting=""
phase_start=$SECONDS
while true; do
    if mkdir "$LOCK_DIR" 2>/dev/null; then
        printf '%s\n%s\n' "$$" "$ROOT_DIR" > "$LOCK_DIR/owner"
        lock_held=1
        break
    fi
    owner_pid="$(sed -n 1p "$LOCK_DIR/owner" 2>/dev/null || true)"
    owner_dir="$(sed -n 2p "$LOCK_DIR/owner" 2>/dev/null || true)"
    stale=""
    if [[ -n "$owner_pid" ]]; then
        kill -0 "$owner_pid" 2>/dev/null || stale=1
    else
        # 对方可能刚 mkdir 还没写 owner，连续 5 秒都没有 owner 才算残留。
        : "${no_owner_since:=$SECONDS}"
        if ((SECONDS - no_owner_since >= 5)); then stale=1; fi
    fi
    [[ -n "$owner_pid" ]] && no_owner_since=
    if [[ -n "$stale" ]]; then
        rm -rf "$LOCK_DIR"
        continue
    fi
    if [[ -z "$lock_waiting" ]]; then
        echo "等待另一份检查结束（pid ${owner_pid:-?}，目录 ${owner_dir:-?}）"
        lock_waiting=1
    fi
    sleep 1
done
phase_done "排队等待"

echo "==> 收集待检查包"
# build.noindex 是被 git 忽略的打包产物目录，应用包的 Contents/Resources 里带 .go 文件，
# ./... 会把它们扫进来，这里过滤掉；发布打包产物目录 dist/ 同样被 git 忽略、里面也带 .go 文件，
# 所以一并排除。
# 像 mcode/scripts 这样只有测试文件的包，显式交给 go build 会报 no non-test Go files 并失败，
# 所以用单次 go list 同时收集全部待检查包 pkgs 与含非测试 Go 文件的 build_pkgs。
pkgs=()
build_pkgs=()
while IFS=' ' read -r pkg has_go; do
    if [[ -z "$pkg" ]]; then
        continue
    fi
    pkgs+=("$pkg")
    if [[ "${has_go:-1}" != "0" ]]; then
        build_pkgs+=("$pkg")
    fi
done < <(CGO_ENABLED=0 go list -f '{{.ImportPath}} {{if .GoFiles}}1{{else}}0{{end}}' ./... | grep -vE '^mcode/(build\.noindex|dist)/' || true)
if [[ ${#pkgs[@]} -eq 0 ]]; then
    echo "没有可检查的包" >&2
    exit 1
fi
if [[ ${#build_pkgs[@]} -eq 0 ]]; then
    echo "没有可构建的包" >&2
    exit 1
fi
phase_done "收集待检查包"

echo "==> gofmt 检查"
unformatted="$(git ls-files -z '*.go' | while IFS= read -r -d '' f; do if [[ -f "$f" ]]; then printf '%s\0' "$f"; fi; done | xargs -0 gofmt -l)"
if [[ -n "$unformatted" ]]; then
    echo "以下文件未格式化，请运行 gofmt -w:" >&2
    echo "$unformatted" >&2
    exit 1
fi
phase_done "gofmt 检查"

echo "==> go build"
CGO_ENABLED=0 go build "${build_pkgs[@]}"
phase_done "go build"

echo "==> go vet"
CGO_ENABLED=0 go vet "${pkgs[@]}"
phase_done "go vet"

echo "==> 依赖规则检查"
bash scripts/check-deps.sh
phase_done "依赖规则检查"

echo "==> go test & 前端检查"
test_pkgs=()
has_ui=0
has_app=0
has_remote=0
for pkg in "${pkgs[@]}"; do
    case "$pkg" in
    mcode/internal/ui)
        has_ui=1
        ;;
    mcode/internal/app)
        has_app=1
        ;;
    mcode/internal/remote)
        has_remote=1
        ;;
    *)
        test_pkgs+=("$pkg")
        ;;
    esac
done

run_sharded_pkg() {
    local pkg_path="$1"
    local import_path="$2"
    local shard_count="$3"
    local log_prefix="$4"
    local pkg_label="${pkg_path#./}"
    local bin="$run_tmp/${log_prefix}.test"
    local use_binary=0
    if [[ "$COUNT_FLAG" == "-count=1" ]]; then
        use_binary=1
    fi

    local compile_start=$SECONDS
    local test_list=""
    # 全量模式禁用测试缓存，先编译一次测试二进制供各分片复用；--changed 模式依赖 go test 缓存跳过未改动包，保持 go test -list/-run。
    if [[ $use_binary -eq 1 ]]; then
        if [[ $RACE -eq 1 ]]; then
            echo "==> go test -race -c $pkg_path"
            if ! env -u CGO_ENABLED go test -race -c -o "$bin" "$pkg_path"; then
                printf "%d\t%s\n" "$((SECONDS - compile_start))" "${log_prefix} 编译" > "$run_tmp/lane-${log_prefix}-compile.time"
                return 1
            fi
        else
            echo "==> go test -c $pkg_path"
            if ! CGO_ENABLED=0 go test -c -o "$bin" "$pkg_path"; then
                printf "%d\t%s\n" "$((SECONDS - compile_start))" "${log_prefix} 编译" > "$run_tmp/lane-${log_prefix}-compile.time"
                return 1
            fi
        fi
        if ! test_list="$("$bin" -test.list .)"; then
            printf "%d\t%s\n" "$((SECONDS - compile_start))" "${log_prefix} 编译" > "$run_tmp/lane-${log_prefix}-compile.time"
            return 1
        fi
    else
        if [[ $RACE -eq 1 ]]; then
            echo "==> go test -race -list $pkg_path"
        else
            echo "==> go test -list $pkg_path"
        fi
        if ! test_list="$(CGO_ENABLED=0 go test -list . "$pkg_path")"; then
            printf "%d\t%s\n" "$((SECONDS - compile_start))" "${log_prefix} 编译" > "$run_tmp/lane-${log_prefix}-compile.time"
            return 1
        fi
    fi
    printf "%d\t%s\n" "$((SECONDS - compile_start))" "${log_prefix} 编译" > "$run_tmp/lane-${log_prefix}-compile.time"
    local shards=()
    local i
    for (( i = 0; i < shard_count; i++ )); do
        shards+=("")
    done
    local idx=0
    local weights_file=""
    if [[ -f "$ROOT_DIR/scripts/test_weights.txt" ]]; then
        weights_file="$ROOT_DIR/scripts/test_weights.txt"
    fi
    # shortcut: 权重表是静态快照，测试耗时大变后按文件头命令重新生成
    # 按静态权重降序做贪心 LPT 分片，未收录测试使用默认权重 0.05。
    local shard_idx shard_tests
    while IFS=$'\t' read -r shard_idx shard_tests; do
        if [[ "$shard_idx" == "TOTAL" ]]; then
            idx="$shard_tests"
            continue
        fi
        shards[$shard_idx]="$shard_tests"
    done < <(printf '%s\n' "$test_list" | awk -v pkg_path="$pkg_path" -v shard_count="$shard_count" -v weights_file="$weights_file" '
        function msort(left, right,    ms_mid, ms_i, ms_j, ms_k) {
            if (left >= right) {
                return
            }
            ms_mid = int((left + right) / 2)
            msort(left, ms_mid)
            msort(ms_mid + 1, right)
            for (ms_k = left; ms_k <= right; ms_k++) {
                tmp_name[ms_k] = names[ms_k]
                tmp_w[ms_k] = w[ms_k]
            }
            ms_i = left
            ms_j = ms_mid + 1
            ms_k = left
            while (ms_i <= ms_mid && ms_j <= right) {
                if (tmp_w[ms_i] >= tmp_w[ms_j]) {
                    names[ms_k] = tmp_name[ms_i]
                    w[ms_k] = tmp_w[ms_i]
                    ms_i++
                } else {
                    names[ms_k] = tmp_name[ms_j]
                    w[ms_k] = tmp_w[ms_j]
                    ms_j++
                }
                ms_k++
            }
            while (ms_i <= ms_mid) {
                names[ms_k] = tmp_name[ms_i]
                w[ms_k] = tmp_w[ms_i]
                ms_i++
                ms_k++
            }
            while (ms_j <= right) {
                names[ms_k] = tmp_name[ms_j]
                w[ms_k] = tmp_w[ms_j]
                ms_j++
                ms_k++
            }
        }
        BEGIN {
            if (weights_file != "") {
                while ((getline line < weights_file) > 0) {
                    gsub(/\r$/, "", line)
                    sub(/^[ \t]+/, "", line)
                    if (line == "" || substr(line, 1, 1) == "#") {
                        continue
                    }
                    m = split(line, parts, /[ \t]+/)
                    if (m >= 3 && parts[1] == pkg_path) {
                        weight[parts[2]] = parts[3] + 0
                    }
                }
                close(weights_file)
            }
            n = 0
        }
        {
            gsub(/\r$/, "", $0)
            if ($0 ~ /^(Test|Example|Fuzz)/) {
                split($0, fields, /[ \t]+/)
                tname = fields[1]
                if (tname != "") {
                    n++
                    names[n] = tname
                    w[n] = (tname in weight) ? weight[tname] : 0.05
                }
            }
        }
        END {
            if (n > 1) {
                msort(1, n)
            }
            for (s = 0; s < shard_count; s++) {
                load[s] = 0
                shard_tests[s] = ""
            }
            for (k = 1; k <= n; k++) {
                best = 0
                min_load = load[0]
                for (s = 1; s < shard_count; s++) {
                    if (load[s] < min_load) {
                        min_load = load[s]
                        best = s
                    }
                }
                load[best] += w[k]
                if (shard_tests[best] == "") {
                    shard_tests[best] = names[k]
                } else {
                    shard_tests[best] = shard_tests[best] "|" names[k]
                }
            }
            printf "TOTAL\t%d\n", n
            for (s = 0; s < shard_count; s++) {
                printf "%d\t%s\n", s, shard_tests[s]
            }
        }
    ')

    local pids=()
    local logs=()
    local log_file
    for (( i = 0; i < shard_count; i++ )); do
        if [[ -z "${shards[$i]}" ]]; then
            continue
        fi
        log_file="$run_tmp/${log_prefix}-shard-$i.log"
        logs[$i]="$log_file"
        (
            set_lane_timing_trap "${log_prefix} 分片 $((i + 1))" "${log_prefix}-shard-$i"
            # 多个分片与未分片包并发时限制单分片 GOMAXPROCS，避免过度超卖 CPU 导致定时器/轮询超时。
            export GOMAXPROCS="${GOMAXPROCS:-2}"
            if [[ $use_binary -eq 1 ]]; then
                (cd "$pkg_path" && "$bin" -test.run "^(${shards[$i]})$" -test.timeout 300s)
            elif [[ $RACE -eq 1 ]]; then
                env -u CGO_ENABLED go test -race -timeout 300s $COUNT_FLAG -run "^(${shards[$i]})$" "$pkg_path"
            else
                CGO_ENABLED=0 go test -timeout 300s $COUNT_FLAG -run "^(${shards[$i]})$" "$pkg_path"
            fi
        ) >"$log_file" 2>&1 &
        pids[$i]=$!
    done

    local shard_failed=0
    for (( i = 0; i < shard_count; i++ )); do
        if [[ -z "${pids[$i]:-}" ]]; then
            continue
        fi
        if ! wait "${pids[$i]}"; then
            shard_failed=1
            echo "==> ${pkg_label} 分片 $((i + 1)) 失败:" >&2
            cat "${logs[$i]}" >&2
        fi
    done
    if [[ $shard_failed -ne 0 ]]; then
        return 1
    fi
    echo "ok  	${import_path} (${shard_count} shards, $idx tests)"
}

failed=0
finish_lane() {
    local pid="$1"
    local log_file="$2"
    local fail_header="${3:-}"
    if wait "$pid"; then
        cat "$log_file"
    else
        failed=1
        if [[ -n "$fail_header" ]]; then
            echo "$fail_header" >&2
        fi
        cat "$log_file" >&2
    fi
}

mygo_vet_pid=""
mygo_vet_log="$run_tmp/mygo-vet.log"
(
    set_lane_timing_trap "mygo vet" "mygo-vet"
    echo "==> mygo vet"
    go run github.com/egoist/mygo/cmd/mygo vet .
) >"$mygo_vet_log" 2>&1 &
mygo_vet_pid=$!
if [[ $SERIAL -eq 1 ]]; then
    finish_lane "$mygo_vet_pid" "$mygo_vet_log" "==> mygo vet 失败:"
    mygo_vet_pid=""
fi

test_pkgs_pid=""
test_pkgs_log="$run_tmp/test-pkgs.log"
if [[ ${#test_pkgs[@]} -gt 0 ]]; then
    (
        set_lane_timing_trap "未分片包" "unsharded"
        # 限制未分片包并发数与 GOMAXPROCS，避免与分片测试和前端检查争抢 CPU。
        default_unsharded_p=4
        default_unsharded_procs=3
        if [[ $SERIAL -eq 1 ]]; then
            default_unsharded_p=2
            default_unsharded_procs=2
        fi
        export GOMAXPROCS="${GOMAXPROCS:-$default_unsharded_procs}"
        export GOFLAGS="-p=${MCODE_UNSHARDED_P:-$default_unsharded_p}${GOFLAGS:+ $GOFLAGS}"
        if [[ $RACE -eq 1 ]]; then
            echo "==> go test -race (未分片包)"
            # race 检测需要 cgo，前面已用 CGO_ENABLED=0 校验过无 cgo 依赖，这里直接跑 race 一轮。
            env -u CGO_ENABLED go test -race -timeout 300s $COUNT_FLAG "${test_pkgs[@]}"
        else
            echo "==> go test (未分片包)"
            CGO_ENABLED=0 go test -timeout 300s $COUNT_FLAG "${test_pkgs[@]}"
        fi
    ) >"$test_pkgs_log" 2>&1 &
    test_pkgs_pid=$!
    if [[ $SERIAL -eq 1 ]]; then
        finish_lane "$test_pkgs_pid" "$test_pkgs_log" "==> 未分片包测试失败:"
        test_pkgs_pid=""
    fi
fi

sharded_lane_pids=()
sharded_lane_logs=()
start_sharded_lane() {
    local pkg_path="$1"
    local import_path="$2"
    local shard_count="$3"
    local log_prefix="$4"
    local lane_log="$run_tmp/${log_prefix}-lane.log"
    (
        run_sharded_pkg "$pkg_path" "$import_path" "$shard_count" "$log_prefix"
    ) >"$lane_log" 2>&1 &
    local pid=$!
    if [[ $SERIAL -eq 1 ]]; then
        finish_lane "$pid" "$lane_log"
    else
        sharded_lane_pids+=("$pid")
        sharded_lane_logs+=("$lane_log")
    fi
}

if [[ $has_ui -eq 1 ]]; then
    start_sharded_lane "./internal/ui" "mcode/internal/ui" "$UI_SHARD_COUNT" "ui"
fi
if [[ $has_app -eq 1 ]]; then
    start_sharded_lane "./internal/app" "mcode/internal/app" "$OTHER_SHARD_COUNT" "app"
fi
if [[ $has_remote -eq 1 ]]; then
    start_sharded_lane "./internal/remote" "mcode/internal/remote" "$OTHER_SHARD_COUNT" "remote"
fi

web_lane_pid=""
web_lane_log="$run_tmp/web-lane.log"
web_lane_ran=0
if should_run_web_checks; then
    web_lane_ran=1
    (
        set_lane_timing_trap "前端" "web"
        echo "==> 前端类型检查"
        if [[ -d web/node_modules ]]; then
            (cd web && npx tsc --noEmit)
        else
            echo "web/node_modules 不存在，跳过前端类型检查"
        fi

        echo "==> 前端测试"
        if [[ -d web/node_modules ]]; then
            (cd web && npm test --silent)
        else
            echo "web/node_modules 不存在，跳过前端测试"
        fi
    ) >"$web_lane_log" 2>&1 &
    web_lane_pid=$!
    if [[ $SERIAL -eq 1 ]]; then
        finish_lane "$web_lane_pid" "$web_lane_log" "==> 前端检查失败:"
        web_lane_pid=""
    fi
fi

if [[ -n "$mygo_vet_pid" ]]; then
    finish_lane "$mygo_vet_pid" "$mygo_vet_log" "==> mygo vet 失败:"
fi
if [[ -n "$test_pkgs_pid" ]]; then
    finish_lane "$test_pkgs_pid" "$test_pkgs_log" "==> 未分片包测试失败:"
fi
for (( i = 0; i < ${#sharded_lane_pids[@]}; i++ )); do
    finish_lane "${sharded_lane_pids[$i]}" "${sharded_lane_logs[$i]}"
done
if [[ -n "$web_lane_pid" ]]; then
    finish_lane "$web_lane_pid" "$web_lane_log" "==> 前端检查失败:"
elif [[ $web_lane_ran -eq 0 ]]; then
    echo "web/ 无改动，跳过前端检查"
fi
if [[ $failed -ne 0 ]]; then
    exit 1
fi

echo "全部检查通过"
