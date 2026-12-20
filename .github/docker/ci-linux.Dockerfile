FROM ubuntu:24.04 AS wails-builder

RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
  && rm -rf /var/lib/apt/lists/* \
  && ARCH="$(dpkg --print-architecture)" \
  && case "$ARCH" in \
       amd64) GO_ARCH="amd64" ;; \
       arm64) GO_ARCH="arm64" ;; \
       *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;; \
     esac \
  && curl -fsSL "https://go.dev/dl/go1.27.1.linux-${GO_ARCH}.tar.gz" | tar -C /usr/local -xzf - \
  && GOBIN=/out PATH="/usr/local/go/bin:$PATH" CGO_ENABLED=0 \
     go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0

FROM ubuntu:24.04

COPY --from=wails-builder /out/wails3 /usr/local/bin/wails3
COPY install-linux-deps.sh /tmp/install-linux-deps.sh
RUN sed -i 's/\r$//' /tmp/install-linux-deps.sh \
    && bash /tmp/install-linux-deps.sh \
    && rm -f /tmp/install-linux-deps.sh
