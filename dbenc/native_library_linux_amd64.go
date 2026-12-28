//go:build cgo && linux && amd64

package dbenc

import (
	_ "embed"
)

//go:embed lib/linux-amd64/libdbenc.so
var embeddedNativeLibrary []byte
