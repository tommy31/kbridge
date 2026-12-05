# syntax=docker/dockerfile:1

FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/kbridge ./cmd/kbridge

# The static distroless image holds no shell and no package manager; nonroot runs as 65532.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/kbridge /kbridge
COPY providers /providers
USER 65532:65532
ENTRYPOINT ["/kbridge"]
