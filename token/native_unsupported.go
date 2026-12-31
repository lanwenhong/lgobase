//go:build !cgo || !((darwin || linux) && (amd64 || arm64))

package token

import "errors"

var errUnsupported = errors.New("token: native support requires CGO on darwin/linux amd64/arm64")

func (*Token) nativePack(uint16) ([]byte, error)       { return nil, errUnsupported }
func (*Token) nativeUnpack([]byte, bool) error         { return errUnsupported }
func nativeMAC([]byte, []byte, []byte) ([]byte, error) { return nil, errUnsupported }
