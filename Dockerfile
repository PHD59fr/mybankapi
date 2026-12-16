FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
RUN apk add --no-cache ca-certificates upx
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/mybankapi . \
 && upx --best --lzma /out/mybankapi && upx -t /out/mybankapi \
 && mkdir /out/data /out/config

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/mybankapi /mybankapi
# Owned by the runtime user, so that named volumes are writable.
COPY --from=build --chown=1000:1000 /out/data /data
COPY --from=build --chown=1000:1000 /out/config /config
ENV MYBANKAPI_DATA=/data MYBANKAPI_CONFIG=/config MYBANKAPI_ADDR=0.0.0.0:8080 TZ=Europe/Paris
VOLUME ["/data", "/config"]
EXPOSE 8080
USER 1000:1000
ENTRYPOINT ["/mybankapi"]
CMD ["serve"]
