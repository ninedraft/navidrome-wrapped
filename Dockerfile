# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false -o /out/navidrome-wrapped ./cmd/navidrome-wrapped \
    && mkdir -m 0700 /state

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/navidrome-wrapped /navidrome-wrapped
COPY --from=build --chown=10001:10001 --chmod=0700 /state/ /state/
COPY LICENSE /LICENSE
ENV WRAPPED_ADDR=0.0.0.0:8080 \
    WRAPPED_DB_PATH=/state/wrapped.sqlite \
    WRAPPED_INGEST_TOKEN_FILE=/run/secrets/ingest-token \
    SQLITE_TMPDIR=/state
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/navidrome-wrapped"]
