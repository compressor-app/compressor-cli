# cmpsr in a container: docker run --rm -e COMPRESSOR_API_KEY -v "$PWD:/work" ghcr.io/compressor-app/cmpsr photo.jpg

FROM node:22-alpine AS build

WORKDIR /src

COPY package.json package-lock.json ./
RUN npm ci

COPY tsconfig.json tsup.config.ts ./
COPY src ./src
RUN npm run build

FROM node:22-alpine

LABEL org.opencontainers.image.title="cmpsr" \
      org.opencontainers.image.description="The command line for Compressor: compress and convert images, video, audio and documents" \
      org.opencontainers.image.url="https://compressor.app/docs/api/cli" \
      org.opencontainers.image.source="https://github.com/compressor-app/compressor-cli" \
      org.opencontainers.image.licenses="MIT"

# The build is one file without dependencies. The package.json next to it
# only tells Node that the file is an ES module.
COPY --from=build /src/dist/cli.js /opt/cmpsr/cli.js
RUN echo '{"type":"module"}' > /opt/cmpsr/package.json \
    && ln -s /opt/cmpsr/cli.js /usr/local/bin/cmpsr \
    && mkdir /work

# Settings and a saved login live here, for any user the container runs as.
ENV HOME=/tmp

WORKDIR /work

ENTRYPOINT ["cmpsr"]
