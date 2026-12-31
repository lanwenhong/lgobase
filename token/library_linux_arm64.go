//go:build cgo && linux && arm64

package token

import _ "embed"

//go:embed lib/linux-arm64/libtoken.so
var library []byte
