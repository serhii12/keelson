# syntax=docker/dockerfile:1

# web:start
FROM node:26.15.1-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS web
WORKDIR /src
# Node 25 and later no longer bundle corepack.
ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0
RUN --mount=type=cache,target=/root/.npm npm install -g corepack@0.37.0 && corepack enable
COPY api/frontends/web/package.json api/frontends/web/pnpm-lock.yaml api/frontends/web/pnpm-workspace.yaml api/frontends/web/.pnpmfile.cjs api/frontends/web/
RUN --mount=type=cache,target=/pnpm/store \
    pnpm --dir api/frontends/web install --frozen-lockfile --store-dir /pnpm/store
COPY api/frontends/web/ api/frontends/web/
RUN pnpm --dir api/frontends/web build
# web:end

FROM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
RUN --mount=type=bind,source=go.mod,target=go.mod \
    --mount=type=bind,source=go.sum,target=go.sum \
    --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY go.mod go.sum ./
COPY api/ api/
COPY app/ app/
COPY business/ business/
COPY foundation/ foundation/
# web:start
COPY --from=web /src/api/frontends/web/dist/ api/frontends/web/dist/
# web:end
ARG GIT_SHA=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags "-s -w -X main.gitSHA=${GIT_SHA}" -o /out/app ./api/services/app

# static-debian12 is no longer updated; the distroless README lists only debian13 tags.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS runtime
ARG GIT_SHA=dev
LABEL org.opencontainers.image.source="https://github.com/<owner>/keelson" \
      org.opencontainers.image.revision="${GIT_SHA}"
ENV PORT=3000 GIT_SHA=${GIT_SHA}
COPY --from=build --link /out/app /app
USER nonroot:nonroot
EXPOSE 3000
ENTRYPOINT ["/app"]
