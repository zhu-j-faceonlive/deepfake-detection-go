# ---- Build stage -----------------------------------------------------------
# cgo is required because the service binds to the native FaceOnLive
# deepfake detection shared library.
FROM golang:1.22 AS build

WORKDIR /src

# Cache module downloads (this example uses the standard library only, but the
# pattern keeps builds fast if dependencies are added later).
COPY go.mod ./
RUN go mod download

COPY . .

ENV CGO_ENABLED=1
# NOTE: to actually link the proprietary SDK, make the header + libdeepfake.so
# available at build time (e.g. COPY them into /opt/faceonlive and set
# CGO_CFLAGS / CGO_LDFLAGS accordingly) and enable the cgo calls in
# detector/detector.go.
RUN go build -o /out/deepfake-detection-go .

# ---- Runtime stage ---------------------------------------------------------
FROM debian:bookworm-slim

# ca-certificates is handy for outbound calls; libc is already present.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY --from=build /out/deepfake-detection-go /app/deepfake-detection-go

# The proprietary FaceOnLive library is mounted or copied in at deploy time,
# e.g.  docker run -v /opt/faceonlive:/opt/faceonlive:ro ...
# and referenced via FACEONLIVE_SDK_LIB.
ENV FACEONLIVE_SDK_LIB=/opt/faceonlive/libdeepfake.so \
    PORT=8090

EXPOSE 8090

# Provide FACEONLIVE_LICENSE_KEY at runtime (never bake it into the image):
#   docker run -e FACEONLIVE_LICENSE_KEY=<YOUR_LICENSE_KEY> ...
ENTRYPOINT ["/app/deepfake-detection-go"]
