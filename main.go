// Command deepfake-detection-go is an on-premises deepfake / AI-generated
// image detection microservice. It exposes a small REST API in front of the
// proprietary FaceOnLive deepfake detection SDK (see package detector).
//
// The example server code is MIT-licensed; the native SDK it calls is
// proprietary. Learn more at https://faceonlive.com/deepfake-detector/.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/zhu-j-faceonlive/deepfake-detection-go/detector"
)

const (
	// maxUploadBytes caps a single multipart image upload.
	maxUploadBytes = 12 << 20 // 12 MiB

	// multipartFormField is the form field name expected for the image.
	multipartFormField = "image"

	readHeaderTimeout = 10 * time.Second
	shutdownTimeout   = 10 * time.Second
)

// config holds runtime configuration read from the environment.
type config struct {
	Port       string
	LicenseKey string
	LibPath    string
	Threshold  float64
}

func loadConfig() (config, error) {
	cfg := config{
		Port:       getenv("PORT", "8090"),
		LicenseKey: os.Getenv("FACEONLIVE_LICENSE_KEY"),
		LibPath:    getenv("FACEONLIVE_SDK_LIB", "/opt/faceonlive/libdeepfake.so"),
		Threshold:  0.5,
	}

	if raw := os.Getenv("DEEPFAKE_THRESHOLD"); raw != "" {
		t, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return cfg, fmt.Errorf("invalid DEEPFAKE_THRESHOLD %q: %w", raw, err)
		}
		cfg.Threshold = t
	}

	if cfg.LicenseKey == "" {
		return cfg, errors.New("FACEONLIVE_LICENSE_KEY is required (get a free trial key at https://faceonlive.com)")
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// server bundles the HTTP handlers and their dependencies.
type server struct {
	det    *detector.Detector
	logger *log.Logger
}

func main() {
	logger := log.New(os.Stdout, "", log.LstdFlags|log.LUTC)

	cfg, err := loadConfig()
	if err != nil {
		logger.Fatalf("config error: %v", err)
	}

	// Activate + initialise the native detector exactly once at startup.
	det, err := detector.New(cfg.LibPath, cfg.LicenseKey, cfg.Threshold)
	if err != nil {
		logger.Fatalf("failed to initialise deepfake detector: %v", err)
	}
	defer det.Close()

	srv := &server{det: det, logger: logger}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", srv.handleHealth)
	mux.HandleFunc("POST /v1/detect", srv.handleDetect)

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           requestLogger(logger, mux),
		ReadHeaderTimeout: readHeaderTimeout,
	}

	// Run the server and wait for a shutdown signal.
	serverErr := make(chan error, 1)
	go func() {
		logger.Printf("deepfake detection service listening on :%s (threshold=%.2f)", cfg.Port, cfg.Threshold)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		logger.Fatalf("server error: %v", err)
	case sig := <-stop:
		logger.Printf("received %s, shutting down", sig)
	}

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		logger.Printf("graceful shutdown failed: %v", err)
	}
}

// requestLogger is a minimal logging middleware.
func requestLogger(logger *log.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sr, r)
		logger.Printf("%s %s %d %s", r.Method, r.URL.Path, sr.status, time.Since(start).Round(time.Millisecond))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// ---- Handlers --------------------------------------------------------------

type healthResponse struct {
	Status string `json:"status"`
	Engine string `json:"engine"`
}

func (s *server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	engine := "unavailable"
	status := http.StatusServiceUnavailable
	if s.det.Ready() {
		engine = "ready"
		status = http.StatusOK
	}
	writeJSON(w, status, healthResponse{Status: "ok", Engine: engine})
}

// detectResponse is the public shape of a /v1/detect success response.
type detectResponse struct {
	IsDeepfake bool    `json:"is_deepfake"`
	Confidence float64 `json:"confidence"`
	Label      string  `json:"label"`
}

func (s *server) handleDetect(w http.ResponseWriter, r *http.Request) {
	// Enforce the upload size limit before parsing.
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)

	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusRequestEntityTooLarge,
			"could not parse multipart form (is the request a multipart upload under 12 MiB?)")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile(multipartFormField)
	if err != nil {
		writeError(w, http.StatusBadRequest,
			fmt.Sprintf("missing multipart file field %q", multipartFormField))
		return
	}
	defer file.Close()

	img, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read uploaded image")
		return
	}
	if len(img) == 0 {
		writeError(w, http.StatusBadRequest, "uploaded image is empty")
		return
	}

	if !isSupportedImage(header.Header.Get("Content-Type"), img) {
		writeError(w, http.StatusUnsupportedMediaType,
			"unsupported image type: expected JPEG, PNG or WebP")
		return
	}

	result, err := s.det.Detect(img)
	if err != nil {
		if errors.Is(err, detector.ErrEngineUnavailable) {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		s.logger.Printf("detection error: %v", err)
		writeError(w, http.StatusInternalServerError, "detection failed")
		return
	}

	writeJSON(w, http.StatusOK, detectResponse{
		IsDeepfake: result.IsDeepfake,
		Confidence: result.Confidence,
		Label:      result.Label,
	})
}

// isSupportedImage validates the declared content type and sniffs the magic
// bytes so a mislabelled upload is still rejected.
func isSupportedImage(declared string, data []byte) bool {
	sniffed := http.DetectContentType(data)
	ct := strings.ToLower(strings.TrimSpace(declared))

	switch {
	case strings.HasPrefix(sniffed, "image/jpeg"),
		strings.HasPrefix(sniffed, "image/png"),
		strings.HasPrefix(sniffed, "image/webp"):
		return true
	}

	// Some clients set a correct content type even when DetectContentType is
	// conservative (e.g. WebP on older Go versions); honour an explicit,
	// supported declaration as a fallback.
	switch ct {
	case "image/jpeg", "image/jpg", "image/png", "image/webp":
		return true
	}
	return false
}

// ---- JSON helpers ----------------------------------------------------------

type errorResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		// Body may already be partially written; nothing else we can do.
		log.Printf("failed to encode response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorResponse{Error: msg})
}
