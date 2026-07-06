# Deepfake Detection Microservice (Go)

[![CI](https://github.com/zhu-j-faceonlive/deepfake-detection-go/actions/workflows/ci.yml/badge.svg)](https://github.com/zhu-j-faceonlive/deepfake-detection-go/actions/workflows/ci.yml)

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](./LICENSE)
[![Go 1.22](https://img.shields.io/badge/Go-1.22-00ADD8.svg)](https://go.dev/)

A small, production-shaped **on-premises deepfake detection** microservice written in Go. It exposes a REST API for **AI-generated image detection**, **image forensics**, and **synthetic media** classification — the building blocks of a modern **content moderation** pipeline — while keeping every byte of image data inside your own infrastructure. No cloud round-trips, no third-party image sharing: detection runs entirely **on-premises**.

> This repository is an **example integration** that is part of the [FaceOnLive](https://faceonlive.com) on-premises biometric SDK suite. See the [FaceOnLive GitHub organization](https://github.com/FaceOnLive) for related SDKs (face recognition, liveness, ID OCR/MRZ, eKYC). The example code here is MIT-licensed; the underlying deepfake detection engine is a proprietary FaceOnLive SDK licensed separately.

## Features

- **On-premises deepfake / AI-generated image detection** — image bytes never leave your servers.
- **Simple REST API** — `POST /v1/detect` with a multipart image upload returns a clean JSON verdict.
- **Structured, honest responses** — `{ "is_deepfake": bool, "confidence": float, "label": string }`. The service never fabricates a score; if the licensed engine is unavailable it returns `503`.
- **Configurable decision threshold** — tune the confidence cutoff for your moderation policy.
- **Robust upload handling** — multipart parsing, content-type validation (with magic-byte sniffing), and a request size limit.
- **Operational niceties** — health endpoint, request logging, graceful shutdown, env-based configuration.
- **Single, clearly-marked integration seam** — all native SDK binding lives in `detector/detector.go`.

## Requirements

- **Go 1.22** or newer.
- The **FaceOnLive deepfake detection shared library** (`libdeepfake.so`) plus a valid FaceOnLive license key. Get a free trial key at [faceonlive.com](https://faceonlive.com).
- **cgo** enabled (`CGO_ENABLED=1`) and a C toolchain, because the service binds to the native SDK.

## Quickstart

1. **Get a free license key** at [faceonlive.com](https://faceonlive.com) and obtain the deepfake detection SDK library for your platform.

2. **Configure the environment:**

   ```bash
   cp .env.example .env
   # then edit .env
   ```

   Set at minimum:

   ```bash
   export FACEONLIVE_LICENSE_KEY=<YOUR_LICENSE_KEY>
   export FACEONLIVE_SDK_LIB=/opt/faceonlive/libdeepfake.so
   ```

3. **Build:**

   ```bash
   go build ./...
   ```

   > To link the proprietary library you must make its header and `libdeepfake.so` available to the C toolchain and enable the cgo calls marked in `detector/detector.go`. Without the licensed library linked in, the service starts but the detector reports the engine as unavailable — by design, so the example never emits fake results.

4. **Run:**

   ```bash
   ./deepfake-detection-go
   # listening on :8090
   ```

## API Reference

| Method | Path         | Description                                              | Request                          | Success response |
|--------|--------------|----------------------------------------------------------|----------------------------------|------------------|
| `GET`  | `/health`    | Liveness + engine readiness check.                       | –                                | `200` `{ "status": "ok", "engine": "ready" }` |
| `POST` | `/v1/detect` | Detect whether an uploaded image is a deepfake / AI-generated. | multipart form, field `image`    | `200` `{ "is_deepfake": false, "confidence": 0.07, "label": "real" }` |

Error responses use `{ "error": "..." }` with an appropriate status code (`400` bad upload, `413` too large, `415` unsupported type, `503` engine unavailable).

## Example: detect via curl

```bash
curl -sS -X POST http://localhost:8090/v1/detect \
  -F "image=@/path/to/photo.jpg;type=image/jpeg"
```

Example response:

```json
{
  "is_deepfake": true,
  "confidence": 0.94,
  "label": "deepfake"
}
```

## How the SDK integration works

All native binding is isolated in **`detector/detector.go`** — the single integration seam:

- The **cgo preamble** at the top of the file declares the linkage to the licensed shared library (`#cgo LDFLAGS: -ldeepfake` and the SDK header). The **exact exported C symbols, struct layout, and header name depend on the licensed SDK build** you receive from FaceOnLive, so the representative declarations are documented inline and commented out.
- `detector.New(libPath, licenseKey, threshold)` **loads and activates** the library once at process startup. `main.go` calls it exactly once and shares the resulting `*Detector` across requests (it is safe for concurrent use).
- `Detector.Detect(img []byte)` forwards the raw image bytes to the native inference function and maps the returned confidence into a `Result{ IsDeepfake, Confidence, Label }`.
- If the library or license is missing, `New` / `Detect` return `detector.ErrEngineUnavailable` — the service **never invents a detection result**.

To go live: link the real `libdeepfake.so`, replace the commented C declarations with the ones from your SDK header, and swap the placeholder `activate` / `nativeDetect` bodies for the reference C calls shown alongside them.

## Docker

```bash
# Build (cgo enabled in the build stage)
docker build -t deepfake-detection-go .

# Run — mount the licensed library and pass the key at runtime
docker run --rm -p 8090:8090 \
  -e FACEONLIVE_LICENSE_KEY=<YOUR_LICENSE_KEY> \
  -e FACEONLIVE_SDK_LIB=/opt/faceonlive/libdeepfake.so \
  -v /opt/faceonlive:/opt/faceonlive:ro \
  deepfake-detection-go
```

The license key is supplied at runtime and never baked into the image.

## License & links

- Example integration code: **MIT** (see [LICENSE](./LICENSE)). The FaceOnLive deepfake detection SDK itself is proprietary and licensed separately.
- Website: [faceonlive.com](https://faceonlive.com)
- Documentation: [faceonlive.com/docs/](https://faceonlive.com/docs/)
- Deepfake detector product page: [faceonlive.com/deepfake-detector/](https://faceonlive.com/deepfake-detector/)
- GitHub organization: [github.com/FaceOnLive](https://github.com/FaceOnLive)
- Contact: [contact@faceonlive.com](mailto:contact@faceonlive.com)
