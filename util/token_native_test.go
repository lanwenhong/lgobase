//go:build cgo && (linux || darwin) && (amd64 || arm64)

package util_test

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/lanwenhong/lgobase/token"
)

func TestLegacyTokenNative(t *testing.T) {
	for i, encoded := range legacyFixtures {
		body := decodeLegacyFixture(t, encoded)
		var got token.Token
		got.Tkey = legacyFixtureKey
		if err := got.UnPack(context.Background(), encoded); err != nil {
			t.Fatalf("fixture %d: %v", i, err)
		}
		// Legacy IDs may be truncated in the fixed-size device field.
		n := min(int(body[17]), len(body)-18)
		if got.Ver != uint32(body[0]) || got.Idc != body[1] || got.FlagUC != string(rune(body[2])) ||
			got.Uid != uint64(binary.LittleEndian.Uint32(body[3:7])) ||
			got.OpUid != binary.LittleEndian.Uint16(body[7:9]) ||
			got.Expire != binary.LittleEndian.Uint32(body[9:13]) ||
			got.Deadline != uint64(binary.LittleEndian.Uint32(body[13:17])) ||
			got.Udid != string(body[18:18+n]) {
			t.Fatalf("fixture %d: native legacy fields differ from Go", i)
		}
	}
}
