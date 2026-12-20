#!/usr/bin/env bash
set -euo pipefail

apt-get update
DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
  build-essential \
  ca-certificates \
  curl \
  desktop-file-utils \
  file \
  git \
  libgirepository1.0-dev \
  libgtk-4-dev \
  librsvg2-dev \
  libwebkitgtk-6.0-dev \
  pkg-config \
  unzip \
  xz-utils \
  zstd
rm -rf /var/lib/apt/lists/*
