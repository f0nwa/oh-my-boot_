#!/usr/bin/env bash
set -euo pipefail

bundle=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
exec bash "$bundle/scripts/offline-deploy.sh" install \
    "$bundle/apt-repo" "$bundle/omb-release-public.pem"
