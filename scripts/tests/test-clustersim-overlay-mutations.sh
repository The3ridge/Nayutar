#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
harness_src="$repo_root/core/sim/clustersim/ctrl_harness.go"
roc_src="$repo_root/core/controller/roc.go"

tmp_dir="$(mktemp -d "${TMPDIR:-/tmp}/nayutar-clustersim-overlay.XXXXXX")"
cleanup() {
  rm -rf "$tmp_dir"
}
trap cleanup EXIT

make_harness_overlay() {
  local name="$1"
  local flag="$2"
  local patched="$tmp_dir/${name}_ctrl_harness.go"
  local overlay="$tmp_dir/${name}_overlay.json"
  python3 - "$harness_src" "$patched" "$overlay" "$flag" <<'PY'
import json, sys
src, dst, overlay_path, flag = sys.argv[1:]
text = open(src, encoding="utf-8").read()
if flag:
    old = f"\t{flag}"
    lines = text.splitlines(True)
    replaced = 0
    for i, line in enumerate(lines):
        if line.startswith(old) and "= false\n" in line:
            lines[i] = line.replace("= false\n", "= true\n", 1)
            replaced += 1
    if replaced != 1:
        sys.stderr.write(f"expected exactly 1 occurrence of {flag} = false, got {replaced}\n")
        sys.exit(2)
    text = "".join(lines)
    open(dst, "w", encoding="utf-8").write(text)
    payload = {"Replace": {src: dst}}
else:
    payload = {"Replace": {}}
open(overlay_path, "w", encoding="utf-8").write(json.dumps(payload, indent=2) + "\n")
PY
  printf '%s\n' "$overlay"
}

make_roc_stale_initial_overlay() {
  local name="$1"
  local patched="$tmp_dir/${name}_roc.go"
  local overlay="$tmp_dir/${name}_overlay.json"
  python3 - "$roc_src" "$patched" "$overlay" <<'PY'
import json, sys
src, dst, overlay_path = sys.argv[1:]
text = open(src, encoding="utf-8").read()
target = "if attempt == 0 && initial != nil {"
count = text.count(target)
if count != 5:
    sys.stderr.write(f"expected 5 occurrences of {target!r} in roc.go, got {count}\n")
    sys.exit(2)
text = text.replace(target, "if initial != nil {")
open(dst, "w", encoding="utf-8").write(text)
open(overlay_path, "w", encoding="utf-8").write(json.dumps({"Replace": {src: dst}}, indent=2) + "\n")
PY
  printf '%s\n' "$overlay"
}

make_roc_skip_nontarget_reread_overlay() {
  local name="$1"
  local patched="$tmp_dir/${name}_roc.go"
  local overlay="$tmp_dir/${name}_overlay.json"
  python3 - "$roc_src" "$patched" "$overlay" <<'PY'
import json, sys
src, dst, overlay_path = sys.argv[1:]
text = open(src, encoding="utf-8").read()
apply_target = "if attempt == 0 && (initial != nil || latest == nil) {"
apply_count = text.count(apply_target)
if apply_count != 1:
    sys.stderr.write(f"expected 1 occurrence of {apply_target!r} in roc.go, got {apply_count}\n")
    sys.exit(2)
other_target = "if attempt == 0 {"
other_count = text.count(other_target)
if other_count != 7:
    sys.stderr.write(f"expected 7 occurrences of {other_target!r} in roc.go, got {other_count}\n")
    sys.exit(2)
# Keep CheckThen*'s own target re-read (`if attempt == 0 && initial != nil {`) intact;
# skip only non-target re-reads (workload Get, unit List, ListNodes) when attempt > 0.
text = text.replace(apply_target, "if attempt > 0 || initial != nil || latest == nil {")
text = text.replace(other_target, "if true {")
open(dst, "w", encoding="utf-8").write(text)
open(overlay_path, "w", encoding="utf-8").write(json.dumps({"Replace": {src: dst}}, indent=2) + "\n")
PY
  printf '%s\n' "$overlay"
}

names=()
overlays=()
expects=()
expect_faileds=()
expect_viols=()
pids=()

queue_case() {
  local name="$1"
  local overlay="$2"
  local expect_status="$3"
  local expect_failed_exact="$4"
  local expect_viol="${5:-0}"
  local idx="${#names[@]}"
  names+=("$name")
  overlays+=("$overlay")
  expects+=("$expect_status")
  expect_faileds+=("$expect_failed_exact")
  expect_viols+=("$expect_viol")

  local log_file="$tmp_dir/${name}.log"
  local rc_file="$tmp_dir/${name}.rc"
  (
    cd "$repo_root"
    rc=0
    go test -count=1 -v -overlay "$overlay" -run '^TestControllerClusterSimUnifiedGateSuite$' ./core/sim/clustersim >"$log_file" 2>&1 || rc=$?
    printf '%d\n' "$rc" >"$rc_file"
  ) &
  pids[idx]=$!
}

queue_case "baseline"                    "$(make_harness_overlay baseline "")"                                         "PASS" "[]"                          "0"
queue_case "serialize-controllers"       "$(make_harness_overlay serialize defaultMutSerializeControllers)"             "FAIL" "[a c2 d]"                    "0"
queue_case "first-read-live"             "$(make_harness_overlay live defaultMutFirstReadFromLiveStore)"                "FAIL" "[b c c2]"                    "0"
queue_case "advance-self-snapshot"       "$(make_harness_overlay self defaultMutAdvanceSelfSnapshotOnWrite)"            "FAIL" "[b]"                         "0"
queue_case "zero-immediate-retries"      "$(make_harness_overlay zeroretry defaultMutZeroImmediateRetries)"             "FAIL" "[d]"                         "0"
queue_case "disable-requeue"             "$(make_harness_overlay norequeue defaultMutDisableRequeue)"                   "FAIL" "[r1 r2]"                     "0"
queue_case "suppress-perturbations"      "$(make_harness_overlay noperturb defaultMutSuppressPerturbations)"            "FAIL" "[e:intermediate e:unobserved]" "0"
queue_case "reuse-stale-nontarget-retry" "$(make_harness_overlay staleretry defaultMutReuseStaleNonTargetInputsOnRetry)" "FAIL" "[d]"                         "0"
queue_case "roc-reuse-stale-initial"     "$(make_roc_stale_initial_overlay rocstale)"                                   "FAIL" "[d]"                         "0"
queue_case "roc-skip-nontarget-reread"   "$(make_roc_skip_nontarget_reread_overlay rocskipnt)"                          "FAIL" "[d]"                         "0"
queue_case "inject-only-no-interleave"   "$(make_harness_overlay injectonly defaultMutInjectOnlyNoInterleave)"          "FAIL" "[a b c c2 d]"                "0"

for pid in "${pids[@]}"; do
  wait "$pid" || true
done

printf "%-30s %-6s %-6s %-32s %-8s %s\n" "MUTATION" "EXPECT" "GOT" "FAILED_COUNTERS" "VIOLS" "COUNTS"
overall_fail=0

for idx in "${!names[@]}"; do
  name="${names[$idx]}"
  expect_status="${expects[$idx]}"
  expect_failed_exact="${expect_faileds[$idx]}"
  expect_viol="${expect_viols[$idx]}"
  log_file="$tmp_dir/${name}.log"
  rc="$(cat "$tmp_dir/${name}.rc" 2>/dev/null || echo 1)"

  got_status="PASS"
  if [[ "$rc" -ne 0 ]]; then
    got_status="FAIL"
  fi
  failed_line="$(grep -o 'GATE_FAILED_COUNTERS=\[[^]]*\]' "$log_file" | tail -n 1 || true)"
  counts_line="$(grep -o 'GATE_COUNTS .*' "$log_file" | tail -n 1 || true)"
  failed_vals="${failed_line#GATE_FAILED_COUNTERS=}"
  if [[ -z "$failed_vals" ]]; then
    failed_vals="(no-gate-line)"
  fi
  rank_line="$(grep -oE 'ADR 0066 specRank monitor: preRecoveryRecorded=[0-9]+ violations=[0-9]+' "$log_file" | tail -n 1 || true)"
  got_viols="(none)"
  if [[ -n "$rank_line" ]]; then
    got_viols="${rank_line##*violations=}"
  fi

  case_ok=1
  if [[ "$got_status" != "$expect_status" ]]; then
    case_ok=0
  fi
  if [[ "$failed_vals" != "$expect_failed_exact" ]]; then
    case_ok=0
  fi
  if [[ "$got_viols" != "$expect_viol" ]]; then
    case_ok=0
  fi

  verdict="OK"
  if [[ "$case_ok" -ne 1 ]]; then
    verdict="MISMATCH"
    overall_fail=1
  fi
  printf "%-30s %-6s %-6s %-32s %-8s %s [%s]\n" \
    "$name" "$expect_status" "$got_status" "$failed_vals" "$got_viols" "${counts_line#GATE_COUNTS }" "$verdict"
  if [[ "$case_ok" -ne 1 ]]; then
    echo "  expected: status=$expect_status failed=$expect_failed_exact violations=$expect_viol"
    echo "  --- tail of $log_file ---"
    tail -n 30 "$log_file" | sed 's/^/  /'
  fi
done

if [[ "$overall_fail" -ne 0 ]]; then
  echo "ERROR: one or more ADR 0065 overlay mutation checks failed" >&2
  exit 1
fi
echo "ALL ADR 0065 OVERLAY MUTATIONS VERIFIED"
