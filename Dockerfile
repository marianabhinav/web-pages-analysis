# Start from the official Go image for building
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go env -w GOPROXY=https://proxy.golang.org,direct
COPY . .
RUN go build -o /out/web-pages-analysis ./main.go

# Minimal runtime image
FROM alpine:latest
RUN addgroup -S app && adduser -S app -G app
COPY --from=build /out/web-pages-analysis /usr/local/bin/web-pages-analysis
USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/web-pages-analysis","-addr",":8080"]

