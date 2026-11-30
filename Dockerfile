FROM node:22-bookworm-slim AS dashboard
WORKDIR /web
COPY web/package*.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27.4-bookworm AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir -p /out && for name in server worker host-agent microvm-registry; do CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/$name ./cmd/$name; done

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/* && useradd -u 10001 -m registry && mkdir -p /data /replica && chown registry:registry /data /replica
COPY --from=backend /out/ /usr/local/bin/
COPY --from=dashboard /web/dist/ /opt/microvm/web/
USER 10001:10001
ENV MVR_STORAGE_DIR=/data MVR_WEB_DIR=/opt/microvm/web MVR_LISTEN_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["server"]
