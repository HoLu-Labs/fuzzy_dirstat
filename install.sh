#!/bin/sh
# Build dirstat and install it to /usr/local/bin.
set -e
cd "$(dirname "$0")"

go build -o /tmp/dirstat ./cmd/dirstat
if [ -w /usr/local/bin ]; then
    install /tmp/dirstat /usr/local/bin/dirstat
else
    sudo install /tmp/dirstat /usr/local/bin/dirstat
fi
rm /tmp/dirstat
echo "installed: $(command -v dirstat)"
