#!/usr/bin/env bash
set -euo pipefail

apt-get update
DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
  build-essential \
  ca-certificates \
  curl \
  git \
  libgtk-4-dev \
  libwebkitgtk-6.0-dev \
  pkg-config \
  unzip \
  xz-utils \
  zstd
rm -rf /var/lib/apt/lists/*
