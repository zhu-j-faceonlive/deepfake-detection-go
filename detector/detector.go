// Package detector wraps the proprietary FaceOnLive deepfake / AI-generated
// image detection SDK. The heavy lifting is done by a native shared library
// (libdeepfake.so) that ships with a FaceOnLive license. This file is the
// single, clearly-marked seam where the Go service binds to that library.
//
// The example code in this repository is MIT-licensed. The native SDK it calls
// is proprietary and licensed separately by FaceOnLive (https://faceonlive.com).
package detector

/*
// ---------------------------------------------------------------------------
// cgo INTEGRATION SEAM
// ---------------------------------------------------------------------------
// The block below is the cgo preamble that binds this package to the licensed
// FaceOnLive deepfake detection shared library.
//
// The EXACT exported C symbols, struct layout, and header name depend on the
// licensed SDK build you receive from FaceOnLive. Replace the declarations
// below with the ones from the header shipped in your SDK package
// (typically something like <faceonlive/deepfake.h>). The signatures shown
// here are representative of how the SDK is called and are intentionally
// commented out so this repository compiles without the proprietary library
// present.
//
// Typical SDK surface (names are illustrative — see your SDK docs at
// https://faceonlive.com/docs/):
//
//   #cgo LDFLAGS: -ldeepfake
//   #include <faceonlive/deepfake.h>
//
//   // int  fol_deepfake_activate(const char* license_key);
//   // void* fol_deepfake_init(void);
//   // int  fol_deepfake_detect(void* handle,
//   //                          const unsigned char* image, int image_len,
//   //                          double* out_confidence);
//   // void fol_deepfake_release(void* handle);
//   // const char* fol_deepfake_last_error(void);
//
// When you enable the real binding, delete the pure-Go fallback in
// nativeDetect below and call the C functions directly (see the commented
// reference implementation in that function).
// ---------------------------------------------------------------------------
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"sync"
)

// Result is the outcome of a single deepfake detection.
type Result struct {
	// IsDeepfake is true when Confidence is at or above the configured threshold.
	IsDeepfake bool `json:"is_deepfake"`
	// Confidence is the model's probability (0.0–1.0) that the image is
	// AI-generated / manipulated.
	Confidence float64 `json:"confidence"`
	// Label is a human-readable classification, e.g. "real" or "deepfake".
	Label string `json:"label"`
}

// ErrEngineUnavailable is returned when the native SDK library or license is
// not available. The detector never fabricates a result in that case.
var ErrEngineUnavailable = errors.New("detector: FaceOnLive deepfake SDK is not available (check FACEONLIVE_SDK_LIB and FACEONLIVE_LICENSE_KEY)")

// Detector is a thread-safe handle to an activated deepfake detection engine.
type Detector struct {
	libPath   string
	threshold float64

	mu       sync.Mutex
	handle   uintptr // opaque handle returned by the native fol_deepfake_init()
	released bool

	// activated reflects whether the license was accepted and the native
	// engine handle was successfully created.
	activated bool
}

// New loads and activates the licensed FaceOnLive deepfake detection library.
//
// libPath is the absolute path to the shared library (e.g.
// /opt/faceonlive/libdeepfake.so). licenseKey is the FaceOnLive license key.
// threshold is the confidence value (0.0–1.0) at or above which an image is
// labelled a deepfake.
//
// It returns ErrEngineUnavailable (wrapped) if the library file is missing,
// or an activation error if the license is rejected. It NEVER returns a
// usable Detector unless the native engine was genuinely activated.
func New(libPath, licenseKey string, threshold float64) (*Detector, error) {
	if libPath == "" {
		return nil, fmt.Errorf("%w: empty library path", ErrEngineUnavailable)
	}
	if licenseKey == "" {
		return nil, fmt.Errorf("%w: empty license key", ErrEngineUnavailable)
	}
	if threshold < 0 || threshold > 1 {
		return nil, fmt.Errorf("detector: threshold %.3f out of range [0,1]", threshold)
	}

	// The native library is dynamically linked at build time via the cgo
	// LDFLAGS above. We still verify the file is present so we can fail with a
	// clear, actionable error rather than a cryptic loader crash.
	if _, err := os.Stat(libPath); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEngineUnavailable, err)
	}

	d := &Detector{
		libPath:   libPath,
		threshold: threshold,
	}

	// ---- NATIVE ACTIVATION SEAM --------------------------------------------
	// With the real SDK linked, activation looks like:
	//
	//   ckey := C.CString(licenseKey)
	//   defer C.free(unsafe.Pointer(ckey))
	//   if C.fol_deepfake_activate(ckey) != 0 {
	//       return nil, fmt.Errorf("detector: license activation failed: %s",
	//           C.GoString(C.fol_deepfake_last_error()))
	//   }
	//   h := C.fol_deepfake_init()
	//   if h == nil {
	//       return nil, fmt.Errorf("detector: engine init failed: %s",
	//           C.GoString(C.fol_deepfake_last_error()))
	//   }
	//   d.handle = uintptr(h)
	//   d.activated = true
	//   return d, nil
	//
	// Until the proprietary library is linked in, we cannot activate a real
	// engine, so we refuse to hand back a Detector that would produce fake
	// results. This keeps the example honest.
	if err := d.activate(licenseKey); err != nil {
		return nil, err
	}

	return d, nil
}

// activate performs native license activation and engine initialisation.
//
// This is the pure-Go placeholder. Once the proprietary library is linked (see
// the cgo preamble above), replace the body with the real C calls shown in the
// NATIVE ACTIVATION SEAM comment in New.
func (d *Detector) activate(_ string) error {
	return fmt.Errorf(
		"%w: native library %q is present but this build was compiled without the "+
			"proprietary SDK binding — link libdeepfake and enable the cgo calls in "+
			"detector/detector.go to activate the engine",
		ErrEngineUnavailable, d.libPath)
}

// Detect runs deepfake / AI-generated image detection on the raw bytes of a
// single image (JPEG/PNG/WebP as accepted by the SDK build).
//
// It returns ErrEngineUnavailable if the engine was never activated, and a
// decoding/inference error if the native call fails. It never invents a score.
func (d *Detector) Detect(img []byte) (Result, error) {
	if len(img) == 0 {
		return Result{}, errors.New("detector: empty image payload")
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if d.released {
		return Result{}, errors.New("detector: engine already released")
	}
	if !d.activated {
		return Result{}, ErrEngineUnavailable
	}

	confidence, err := d.nativeDetect(img)
	if err != nil {
		return Result{}, err
	}

	return d.classify(confidence), nil
}

// classify turns a raw confidence score into a labelled Result using the
// configured threshold.
func (d *Detector) classify(confidence float64) Result {
	isDeepfake := confidence >= d.threshold
	label := "real"
	if isDeepfake {
		label = "deepfake"
	}
	return Result{
		IsDeepfake: isDeepfake,
		Confidence: confidence,
		Label:      label,
	}
}

// nativeDetect calls the licensed SDK to obtain a deepfake confidence score.
//
// Reference implementation with the real binding enabled:
//
//	var conf C.double
//	rc := C.fol_deepfake_detect(
//	    unsafe.Pointer(d.handle),
//	    (*C.uchar)(unsafe.Pointer(&img[0])),
//	    C.int(len(img)),
//	    &conf,
//	)
//	if rc != 0 {
//	    return 0, fmt.Errorf("detector: inference failed: %s",
//	        C.GoString(C.fol_deepfake_last_error()))
//	}
//	return float64(conf), nil
//
// Because this repository compiles without the proprietary library, the
// placeholder below returns ErrEngineUnavailable instead of a fabricated score.
func (d *Detector) nativeDetect(_ []byte) (float64, error) {
	return 0, ErrEngineUnavailable
}

// Ready reports whether the detector holds an activated native engine.
func (d *Detector) Ready() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.activated && !d.released
}

// Close releases the native engine handle. It is safe to call multiple times.
func (d *Detector) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.released {
		return nil
	}
	d.released = true

	// ---- NATIVE RELEASE SEAM -----------------------------------------------
	// With the real SDK linked:
	//
	//   if d.handle != 0 {
	//       C.fol_deepfake_release(unsafe.Pointer(d.handle))
	//       d.handle = 0
	//   }
	// ------------------------------------------------------------------------
	d.activated = false
	return nil
}
