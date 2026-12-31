//go:build cgo && darwin && arm64

package token

import _ "embed"

//go:embed lib/darwin-arm64/libtoken.so
var library []byte
