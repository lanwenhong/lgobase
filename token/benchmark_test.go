//go:build cgo && (linux || darwin) && (amd64 || arm64)

package token_test

import (
	"context"
	"strings"
	"testing"

	"github.com/lanwenhong/lgobase/token"
)

func BenchmarkToken(b *testing.B) {
	ctx := context.Background()
	tk := token.Token{Ver: 1, Idc: 2, FlagUC: "u", Uid: 1, OpUid: 10, Expire: 100000, Deadline: 255, Udid: "0", Tkey: strings.Repeat("test", 8)}
	dst := token.Token{Tkey: tk.Tkey}
	b.ReportAllocs()
	for b.Loop() {
		value, err := tk.Pack(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if err = dst.UnPack(ctx, value); err != nil {
			b.Fatal(err)
		}
	}
}
