#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
npm ci
npm run build
ls -lh ../../internal/control/assets/codemirror.bundle.js
