FROM golang:1.27-bookworm AS builder
WORKDIR /workspace

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN set -eu; \
    mkdir -p /out; \
    for cmd in ping ping-healthcheck; do \
      CGO_ENABLED=1 go build -trimpath \
        -tags 'netgo osusergo sqlite_omit_load_extension' \
        -ldflags '-s -w -linkmode external -extldflags "-static"' \
        -o "/out/${cmd}" "./cmd/${cmd}"; \
    done

FROM gcr.io/distroless/static-debian12:nonroot
USER 65532:65532
EXPOSE 8000
COPY --from=builder /out/ping /out/ping-healthcheck /go/bin/
HEALTHCHECK --start-period=1s --interval=30s --timeout=5s --retries=1 \
  CMD [ "/go/bin/ping-healthcheck" ]
ENTRYPOINT [ "/go/bin/ping" ]
