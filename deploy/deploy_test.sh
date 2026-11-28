#!/usr/bin/env bash
# Tests of deploy.sh with a fake ssh and scp: which commands it runs and when it rolls back.
# The fake ssh answers by what the command contains: FAIL_SWAP, FAIL_RESTART and FAIL_ACTIVE make that step fail, NO_PREV makes
# the check for videosat.prev fail; the rollback itself always works.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
cat > "$tmp/bin/scp" <<'SH'
#!/usr/bin/env bash
echo "scp $*" >> "$LOG"
SH
cat > "$tmp/bin/ssh" <<'SH'
#!/usr/bin/env bash
cmd="$*"
echo "ssh $cmd" >> "$LOG"
case "$cmd" in
  *"sudo cp /usr/local/bin/videosat.prev"*) exit 0 ;;                          # the rollback
  *"test -f"*videosat.prev*) [ -z "${NO_PREV:-}" ] ;;
  *"sudo mv "*) [ -z "${FAIL_SWAP:-}" ] ;;
  *"systemctl restart videosat") [ -z "${FAIL_RESTART:-}" ] ;;
  *"is-active"*) [ -z "${FAIL_ACTIVE:-}" ] ;;
esac
SH
chmod +x "$tmp/bin/ssh" "$tmp/bin/scp"
echo binary > "$tmp/videosat-test"

fails=0
# run <name> <expected exit status> <expect rollback: yes|no> [VAR=1 ...]
run() {
  local name=$1 want=$2 rollback=$3
  shift 3
  export LOG="$tmp/log"
  : > "$LOG"
  env "$@" PATH="$tmp/bin:$PATH" DEPLOY_WAIT=0 bash "$here/deploy.sh" pi@example "$tmp/videosat-test" > "$tmp/out" 2>&1
  local got=$? rolled=no
  grep -q 'sudo cp /usr/local/bin/videosat.prev' "$LOG" && rolled=yes
  if [ "$got" != "$want" ] || [ "$rolled" != "$rollback" ]; then
    echo "FAIL $name: exit $got (want $want), rollback $rolled (want $rollback)"
    sed 's/^/    /' "$LOG" "$tmp/out"
    fails=$((fails + 1))
  else
    echo "ok   $name"
  fi
}

run "a good deploy"                              0 no  X=1
run "the restart fails"                          1 yes FAIL_RESTART=1
run "the service is not active afterwards"       1 yes FAIL_ACTIVE=1
run "the swap fails: nothing to roll back"       1 no  FAIL_SWAP=1
run "the restart fails on the first deploy"      1 no  FAIL_RESTART=1 NO_PREV=1
[ "$fails" = 0 ]
