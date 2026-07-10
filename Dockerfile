# --- CSS stage: compile Tailwind → web/app.css (standalone CLI, no Node) ---
FROM alpine:3.20 AS css
WORKDIR /src
# curl to fetch the CLI; libstdc++/libgcc are runtime deps of the musl Tailwind binary.
RUN apk add --no-cache curl libstdc++ libgcc
COPY . .
# Scans the Go template sources (via @source in tailwind/input.css) and emits
# the minified web/app.css that the Go build embeds.
RUN sh tailwind/build.sh

# --- Build stage ---
FROM golang:1.24-alpine AS build
WORKDIR /src

# Cache deps first
COPY go.mod go.sum ./
RUN go mod download

# Copy the rest of the sources (ALL .go files)
COPY . .
# Overwrite the committed CSS with the freshly compiled one.
COPY --from=css /src/web/app.css ./web/app.css

# Build the server entrypoint.
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /out/cls ./cmd/cls-server

# --- Run stage ---
FROM alpine:3.20
WORKDIR /app
RUN addgroup -S app && adduser -S -G app -u 10001 app
COPY --from=build /out/cls /app/cls
USER app:app
EXPOSE 8088
ENTRYPOINT ["/app/cls"]
