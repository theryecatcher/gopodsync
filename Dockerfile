# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
ARG COMMIT=
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
	-ldflags="-s -w -X github.com/theryecatcher/gopodsync/internal/buildinfo.Version=${VERSION} -X github.com/theryecatcher/gopodsync/internal/buildinfo.Commit=${COMMIT}" \
	-o /out/gopodsync ./cmd/gopodsync
RUN mkdir -m 0700 /out/data

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/gopodsync /gopodsync
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV DATA_ROOT=/data LISTEN=:8080
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/gopodsync", "healthcheck"]
ENTRYPOINT ["/gopodsync"]
CMD ["serve"]
