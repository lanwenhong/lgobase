//go:build !cgo || !((darwin || linux) && (amd64 || arm64))

package dbenc

import "fmt"

func nativeDecrypt(_ []byte) ([]byte, error) {
	return nil, fmt.Errorf("dbenc: native decryptor is unavailable on this platform")
}
