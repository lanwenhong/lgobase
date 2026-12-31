//go:build cgo && linux && amd64

package token

import _ "embed"

//go:embed lib/linux-amd64/libtoken.so
var library []byte
