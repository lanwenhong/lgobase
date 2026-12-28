//go:build cgo && linux && arm64

package dbenc

import (
	_ "embed"
)

//go:embed lib/linux-arm64/libdbenc.so
var embeddedNativeLibrary []byte
