//go:build cgo && (linux || darwin) && (amd64 || arm64)

package token

import (
	"context"
	"encoding/base64"
	"strings"
	"sync"
	"testing"
)

// Historical fixtures from the Go implementation.
const (
	sampleKey     = "IypMcRkPXkbeNDRl6Km43boHr98udp7o"
	oldSample     = "CgAAAN-GTvV4QPdOsGRa5NhGx5vDXcwWqpYuc-PNHbkhMYKJ"
	currentSample = "MC8_7wAJ6gAPYR2BiP869Bqb3SWv8eeWNbocq3OfU624ckkEiO7a3WMztqXu-1C-"
)

func TestFixtures(t *testing.T) {
	ctx := context.Background()
	tk := Token{Tkey: sampleKey}
	if err := tk.UnPack(ctx, currentSample); err != nil || tk.Uid != 1130011169 || tk.Expire != 259200 || tk.Udid != "0" {
		t.Fatal("current fixture", err)
	}
	a, b := Token{Tkey: sampleKey}, Token{Tkey: sampleKey}
	if err := a.UnPackOld(ctx, oldSample); err != nil {
		t.Fatal(err)
	}
	if err := b.UnPack(ctx, oldSample); err != nil {
		t.Fatal(err)
	}
	b.Magic = 0
	if a != b {
		t.Fatal("legacy automatic selection")
	}
	if tk.UnpackReplace(ctx, tk.PackReplace(ctx, "+/8=")) != "+/8=" {
		t.Fatal("URL encoding")
	}
}

func TestRoundTrip(t *testing.T) {
	ctx := context.Background()
	tk := Token{Tkey: strings.Repeat("test", 8), Ver: 1, Idc: 3, FlagUC: "u", OpUid: 65535, Expire: 123}
	for _, uid := range []uint64{1 << 32, ^uint64(0), 1<<32 - 1, 0} {
		for _, dl := range []uint64{1 << 32, 1<<32 - 1} {
			for _, s := range []string{"", "a\x00b", strings.Repeat("x", 21), strings.Repeat("x", 256)} {
				tk.Uid, tk.Deadline, tk.Udid = uid, dl, s
				val, err := tk.Pack(ctx)
				if err != nil {
					t.Fatal(err)
				}
				decoded := Token{Tkey: tk.Tkey}
				if err = decoded.UnPack(ctx, val); err != nil {
					t.Fatal(err)
				}
				want := tk
				want.Magic = TOKEN_HEADER_MAGIC
				want.Udid = s[:min(21, len(s))]
				if decoded != want {
					t.Fatalf("mismatch uid=%d deadline=%d len=%d", uid, dl, len(s))
				}
			}
		}
	}
}

func TestRejectInvalid(t *testing.T) {
	ctx := context.Background()
	tk := Token{Tkey: sampleKey, Uid: 99}
	if _, err := tk.Pack(ctx); err == nil {
		t.Fatal("missing flag")
	}
	data, err := base64.RawURLEncoding.DecodeString(currentSample)
	if err != nil {
		t.Fatal(err)
	}
	data[8] ^= 1
	for _, s := range []string{"", "bad!", strings.Repeat("x", 257), currentSample[:32], base64.RawURLEncoding.EncodeToString(data)} {
		before := tk
		if err := tk.UnPack(ctx, s); err == nil || tk != before {
			t.Fatal("invalid input accepted or receiver modified")
		}
	}
	tk.Tkey = "short"
	if err := tk.UnPack(ctx, currentSample); err == nil {
		t.Fatal("short key")
	}
}

func TestVersionValidation(t *testing.T) {
	ctx := context.Background()
	for _, ver := range []uint8{0, TOKEN_VERSION} {
		tk := Token{Tkey: sampleKey, Ver: uint32(ver), FlagUC: "u", Uid: 1}
		wire, err := tk.Pack(ctx)
		if err != nil {
			t.Fatal(err)
		}
		dst := Token{Tkey: sampleKey}
		if err := dst.UnPack(ctx, wire); err != nil {
			t.Fatalf("version %d rejected: %v", ver, err)
		}
		if uint8(dst.Ver) != ver {
			t.Fatalf("decoded version = %d, want %d", uint8(dst.Ver), ver)
		}
	}

	bad := Token{Tkey: sampleKey, Ver: 2, FlagUC: "u", Uid: 1}
	wire, err := bad.Pack(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst := Token{Tkey: sampleKey}
	if err := dst.UnPack(ctx, wire); err != errInvalid {
		t.Fatalf("version 2 err = %v, want invalid token", err)
	}
	// All-'A' legacy-fallback inputs that previously parsed as garbage with
	// version 11 must be rejected by the Go-side version check.
	dst = Token{Tkey: sampleKey}
	if err := dst.UnPack(ctx, strings.Repeat("A", 70)); err != errInvalid {
		t.Fatalf("all-A legacy garbage err = %v, want invalid token", err)
	}
	if err := validateTokenVersion(0); err != nil {
		t.Fatal(err)
	}
	if err := validateTokenVersion(uint32(TOKEN_VERSION)); err != nil {
		t.Fatal(err)
	}
	if err := validateTokenVersion(2); err == nil {
		t.Fatal("version 2 accepted")
	}
}

func TestConcurrent(t *testing.T) {
	var group sync.WaitGroup
	for i := 0; i < 12; i++ {
		group.Go(func() {
			ctx := context.Background()
			for j := 0; j < 50; j++ {
				tk := Token{Tkey: strings.Repeat("test", 8), Uid: uint64(i + 1), FlagUC: "u"}
				val, err := tk.Pack(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				dst := Token{Tkey: tk.Tkey}
				if err = dst.UnPack(ctx, val); err != nil || dst.Uid != tk.Uid {
					t.Error("concurrent round trip", err)
					return
				}
			}
		})
	}
	group.Wait()
}
