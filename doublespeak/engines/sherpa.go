// Copyright (c) 2026 Neomantra Corp.

package engines

// The native sherpa-onnx runtime registers itself with providers/sherpa when
// built with cgo on a platform its bindings support; otherwise this is an
// empty package and sherpa reports itself unavailable.
import _ "nimbleterminal.dev/ntspeech/sherpa"
