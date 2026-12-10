# cmpsr in a container: docker run --rm -e COMPRESSOR_API_KEY -v "$PWD:/work" ghcr.io/compressor-app/cmpsr photo.jpg

# Built on the machine's own architecture and cross-compiled, which is much
# faster than compiling under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /cmpsr ./cmd/cmpsr

FROM alpine:3

LABEL org.opencontainers.image.title="cmpsr" \
      org.opencontainers.image.description="The command line for Compressor: compress and convert images, video, audio and documents" \
      org.opencontainers.image.url="https://compressor.app/docs/api/cli" \
      org.opencontainers.image.source="https://github.com/compressor-app/compressor-cli" \
      org.opencontainers.image.licenses="MIT"

# The binary needs nothing but the certificates to check api.compressor.app.
RUN apk add --no-cache ca-certificates && mkdir /work
COPY --from=build /cmpsr /usr/local/bin/cmpsr

# Settings and a saved login live here, for any user the container runs as.
ENV HOME=/tmp

WORKDIR /work

ENTRYPOINT ["cmpsr"]
