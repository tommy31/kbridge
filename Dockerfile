# syntax=docker/dockerfile:1

# The build stage runs on the builder's own platform and cross-compiles, so that a
# multi-platform build needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/kbridge ./cmd/kbridge

# The static distroless image holds no shell and no package manager; nonroot runs as 65532.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/kbridge /kbridge
COPY providers /providers
USER 65532:65532
ENTRYPOINT ["/kbridge"]
