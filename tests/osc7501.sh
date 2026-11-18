#!/bin/sh
# OSC 7501 examples from the Rex Program Status Protocol, revision 0.4.
# Source: https://www.superlogical.com/rex/docs/build/program-status
status() {
  printf '\e]7501;state=%s:msg=%s\e\\' "$1" "$(printf '%s' "$2" | base64 | tr -d '\n')"
}
status working "Syncing photos"
sleep 5 && status done "Photos synced" || status error "rsync failed"
