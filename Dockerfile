FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/mediahub ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates su-exec \
    && adduser -D -H -u 10001 mediahub
COPY --from=build /out/mediahub /usr/local/bin/mediahub
COPY deploy/entrypoint.sh /entrypoint.sh
RUN chmod 0755 /entrypoint.sh
ENV MEDIAHUB_ADDR=:8080 \
    MEDIAHUB_DATA=/data \
    MEDIAHUB_SERVE_FILES=0 \
    MEDIAHUB_TRUST_PROXY=1
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["/entrypoint.sh"]
CMD ["serve"]