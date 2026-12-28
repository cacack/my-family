#!/bin/bash
# Pull the PostgreSQL image the Go tests run against, before the tests start
# (#1543). testcontainers discards the error when an image layer fails to
# download, so without this every PostgreSQL test fails with "No such image".
#
# For CI: needs Docker and GNU coreutils' timeout.
set -euo pipefail

cd "$(dirname "$0")/.."

attempts=3
source_file=internal/testutil/pgtest/pgtest.go

# pgtest owns the image name; read it from there so the two cannot differ.
image=$(sed -nE 's/^[[:space:]]*image[[:space:]]*=[[:space:]]*"([^"]+)".*/\1/p' "$source_file")
if [ -z "$image" ]; then
	echo "::error::no image constant found in $source_file"
	exit 1
fi

for ((attempt = 1; attempt <= attempts; attempt++)); do
	echo "Pulling $image (attempt $attempt of $attempts)"
	if timeout 120 docker pull "$image"; then
		exit 0
	fi
	if ((attempt < attempts)); then
		sleep $((attempt * 5))
	fi
done

echo "::error::could not pull $image after $attempts attempts. If this job's log says 'domain not allowed', add that host to the job's harden-runner allowed-endpoints."
exit 1
