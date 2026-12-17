#!/bin/sh
set -eu
umask 077
cd "$(dirname "$0")"
export GIN_MODE=release
export OPENQZ_STATIC_DIR="$PWD/web"
export OPENQZ_REMOTE_CONFIG="${OPENQZ_REMOTE_CONFIG:-$PWD/remote-acme.json}"
exec ./openqz
