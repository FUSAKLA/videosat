#!/usr/bin/env bash
# Deploys the binary to the Raspberry Pi: uploads it to the home directory of the user (where an unprivileged user can write), then
# installs it as videosat.new next to the current one, saves the current one as videosat.prev, restarts the service and restores the
# previous version if the restart fails or the service is not running afterwards. The commands with sudo run in a terminal (ssh -t), so sudo can ask for the password.
set -euo pipefail

host=${1:?usage: deploy.sh <user@host> <binary>}
bin=${2:?usage: deploy.sh <user@host> <binary>}
dest=/usr/local/bin

upload() {
  scp "$bin" "$host:videosat.upload"
}

# Puts the new binary in place and keeps the current one as videosat.prev. A failure here leaves the service as it was or with
# the previous binary (the binary is replaced by one mv, last), so there is nothing to roll back.
swap() {
  ssh -t "$host" "set -e
    sudo install -m 755 -o root -g root ~/videosat.upload $dest/videosat.new
    rm -f ~/videosat.upload
    if [ -f $dest/videosat ]; then sudo cp $dest/videosat $dest/videosat.prev; fi
    sudo mv $dest/videosat.new $dest/videosat"
}

restart() {
  ssh -t "$host" "sudo systemctl restart videosat"
}

rollback() {
  echo "The service did not start with the new binary, rolling back to videosat.prev" >&2
  if ! ssh "$host" "test -f $dest/videosat.prev"; then
    echo "There is no previous version to restore (this was the first deploy)." >&2
    exit 1
  fi
  ssh -t "$host" "sudo cp $dest/videosat.prev $dest/videosat && sudo systemctl restart videosat"
  exit 1
}

check_active() {
  sleep "${DEPLOY_WAIT:-5}"
  ssh "$host" "systemctl is-active --quiet videosat"
}

upload
swap
# the restart can fail by itself (ssh reports it), or the service can stop shortly after it: both go back to the previous version
restart || rollback
check_active || rollback
echo "Deployed."
