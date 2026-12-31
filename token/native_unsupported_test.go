//go:build !cgo || !((darwin || linux) && (amd64 || arm64))

package token

import (
	"context"
	"strings"
	"testing"
)

func TestUnavailable(t *testing.T) {
	tk := Token{FlagUC: "u", Tkey: strings.Repeat("test", 8)}
	if _, err := tk.Pack(context.Background()); err != errUnsupported {
		t.Fatal("native support should be unavailable")
	}
}
