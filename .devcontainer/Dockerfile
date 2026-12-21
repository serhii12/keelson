# The dev container: the Go toolchain image of the app build, plus the
# tools that scripts/setup.sh checks for. Every download is pinned.
FROM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50

RUN apt-get update \
 && apt-get install -y --no-install-recommends jq postgresql-client \
 && rm -rf /var/lib/apt/lists/*

# pnpm 12 is one binary. It downloads the Node version that package.json names.
ARG PNPM_VERSION=12.30.1
ARG TARGETARCH
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) arch=x64; sum=a380c12cb70d0f40b1e632ca1d19d9c1be6b95bfa885df284e11b3e04c9eeeef ;; \
      arm64) arch=arm64; sum=97778eb737c7425ee4a3637d9e83ab9b1631cfd471efd68debd3fef686fac200 ;; \
      *) echo "no pinned pnpm for $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/pnpm.tgz "https://registry.npmjs.org/@pnpm/exe.linux-$arch/-/exe.linux-$arch-$PNPM_VERSION.tgz"; \
    echo "$sum  /tmp/pnpm.tgz" | sha256sum -c -; \
    tar -xzf /tmp/pnpm.tgz -C /usr/local/bin --strip-components=1 package/pnpm; \
    rm /tmp/pnpm.tgz; \
    pnpm --version
