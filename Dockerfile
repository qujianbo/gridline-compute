FROM node:24-alpine AS web
WORKDIR /src
RUN npm install -g pnpm@11.25.0
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.27.4-alpine AS backend
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -o /platform ./cmd/platform

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=backend /platform /usr/local/bin/platform
COPY --from=web /src/dist /opt/gridline/web
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/platform"]
