#!/usr/bin/env bash
# Deploys the binary to the Raspberry Pi: uploads it as katalog.new, saves the current one as katalog.prev,
# restarts the service and restores the previous version if the start fails.
set -euo pipefail

host=${1:?usage: deploy.sh <user@host> <binary>}
bin=${2:?usage: deploy.sh <user@host> <binary>}
dest=/usr/local/bin

upload() {
  scp "$bin" "$host:$dest/katalog.new"
}

swap_and_restart() {
  ssh "$host" "set -e
    sudo chmod 755 $dest/katalog.new
    [ -f $dest/katalog ] && sudo cp $dest/katalog $dest/katalog.prev
    sudo mv $dest/katalog.new $dest/katalog
    sudo systemctl restart katalog"
}

rollback() {
  echo "The service is not running after the restart, rolling back to katalog.prev" >&2
  ssh "$host" "sudo cp $dest/katalog.prev $dest/katalog && sudo systemctl restart katalog"
  exit 1
}

check_active() {
  sleep 5
  ssh "$host" "systemctl is-active --quiet katalog"
}

upload
swap_and_restart
check_active || rollback
echo "Deployed."
