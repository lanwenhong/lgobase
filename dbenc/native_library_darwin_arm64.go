//go:build cgo && darwin && arm64

package dbenc

import (
	_ "embed"
)

//go:embed lib/darwin-arm64/libdbenc.so
var embeddedNativeLibrary []byte
