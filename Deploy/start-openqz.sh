#!/bin/sh
set -eu
umask 077
cd /www/openqz
set -a
. /www/openqz/openqz.env
set +a
test -s "$OPENQZ_DB_DSN"
exec /www/openqz/bin/openqz
