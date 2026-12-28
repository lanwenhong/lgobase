//go:build cgo && darwin && amd64

package dbenc

import (
	_ "embed"
)

//go:embed lib/darwin-amd64/libdbenc.so
var embeddedNativeLibrary []byte
