#!/bin/sh
set -eu
cd "$(dirname "$0")/integration"
exec go test -v -timeout 30s "$@"
