//go:build cgo && darwin && amd64

package token

import _ "embed"

//go:embed lib/darwin-amd64/libtoken.so
var library []byte
