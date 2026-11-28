#!/usr/bin/env bash
# Deploys the binary to the Raspberry Pi: uploads it to the home directory of the user (where an unprivileged user can write), then
# installs it as videosat.new next to the current one, saves the current one as videosat.prev, restarts the service and restores the
# previous version if the start fails. The commands with sudo run in a terminal (ssh -t), so sudo can ask for the password.
set -euo pipefail

host=${1:?usage: deploy.sh <user@host> <binary>}
bin=${2:?usage: deploy.sh <user@host> <binary>}
dest=/usr/local/bin

upload() {
  scp "$bin" "$host:videosat.upload"
}

swap_and_restart() {
  ssh -t "$host" "set -e
    sudo install -m 755 -o root -g root ~/videosat.upload $dest/videosat.new
    rm -f ~/videosat.upload
    if [ -f $dest/videosat ]; then sudo cp $dest/videosat $dest/videosat.prev; fi
    sudo mv $dest/videosat.new $dest/videosat
    sudo systemctl restart videosat"
}

rollback() {
  echo "The service is not running after the restart, rolling back to videosat.prev" >&2
  ssh -t "$host" "sudo cp $dest/videosat.prev $dest/videosat && sudo systemctl restart videosat"
  exit 1
}

check_active() {
  sleep 5
  ssh "$host" "systemctl is-active --quiet videosat"
}

upload
swap_and_restart
check_active || rollback
echo "Deployed."
