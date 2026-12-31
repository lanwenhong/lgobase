//go:build cgo && (linux || darwin) && (amd64 || arm64)

package token

/*
#cgo linux LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdlib.h>
#include <string.h>
#include "token_abi.h"

static token_pack_fn *pack_fn;
static token_unpack_fn *unpack_fn;
static token_mac_fn *mac_fn;

static int load_token(const char *path, char **error) {
    void *handle = dlopen(path, RTLD_NOW | RTLD_LOCAL);
    if (!handle) {
        const char *detail = dlerror();
        if (detail) *error = strdup(detail);
        return -1;
    }
    token_pack_fn *pack = (token_pack_fn *)dlsym(handle, "LgoTokenPackV1");
    token_unpack_fn *unpack = (token_unpack_fn *)dlsym(handle, "LgoTokenUnpackV1");
    token_mac_fn *mac = (token_mac_fn *)dlsym(handle, "LgoTokenMacV1");
    if (!pack || !unpack || !mac) {
        dlclose(handle);
        *error = strdup("incompatible token library");
        return -1;
    }
    pack_fn = pack;
    unpack_fn = unpack;
    mac_fn = mac;
    return 0;
}
static int pack_token(token_fields *fields, const uint8_t *key, uint16_t random, uint8_t *out) {
    return pack_fn(fields, key, random, out);
}
static int unpack_token(token_fields *fields, const uint8_t *key, const uint8_t *raw, size_t n, int legacy) {
    return unpack_fn(fields, key, raw, n, legacy);
}
static int token_mac(const uint8_t *data, size_t len, const uint8_t *key, const uint8_t *iv, uint8_t *out) {
    return mac_fn(data, len, key, iv, out);
}
*/
import "C"

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"
)

// Keep the handle for the lifetime of this process. The temporary directory
// is private so other users cannot replace the library between write and open.
var loadLibrary = sync.OnceValue(func() error {
	dir, err := os.MkdirTemp("", "lgobase-token-*")
	if err != nil {
		return fmt.Errorf("token: create library directory: %w", err)
	}
	defer os.Remove(dir)
	path, err := filepath.Abs(filepath.Join(dir, "libtoken.so"))
	if err != nil {
		return err
	}
	defer os.Remove(path)
	if err = os.WriteFile(path, library, 0600); err != nil {
		return fmt.Errorf("token: write library: %w", err)
	}
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	var msg *C.char
	if C.load_token(p, &msg) != 0 {
		if msg == nil {
			return fmt.Errorf("token: load library failed")
		}
		defer C.free(unsafe.Pointer(msg))
		return fmt.Errorf("token: load library: %s", C.GoString(msg))
	}
	return nil
})

func bytesPtr(b []byte) *C.uint8_t { return (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(b))) }

// The native functions borrow Tkey only during the call and never write to it.
func (tk *Token) keyPtr() *C.uint8_t {
	return (*C.uint8_t)(unsafe.Pointer(unsafe.StringData(tk.Tkey)))
}

func (tk *Token) nativePack(random uint16) ([]byte, error) {
	if err := loadLibrary(); err != nil {
		return nil, err
	}
	fields := C.token_fields{
		uid: C.uint64_t(tk.Uid), deadline: C.uint64_t(tk.Deadline),
		version: C.uint32_t(tk.Ver), expire: C.uint32_t(tk.Expire),
		opuid: C.uint16_t(tk.OpUid), idc: C.uint8_t(tk.Idc), flag: C.uint8_t(tk.FlagUC[0]),
	}
	fields.udid_len = C.uint8_t(min(len(tk.Udid), 21))
	for i := 0; i < int(fields.udid_len); i++ {
		fields.udid[i] = C.uint8_t(tk.Udid[i])
	}
	var raw [64]byte
	n := int(C.pack_token(&fields, tk.keyPtr(), C.uint16_t(random), bytesPtr(raw[:])))
	if n <= 0 || n > len(raw) {
		return nil, errInvalid
	}
	tk.Ver = uint32(fields.version)
	return raw[:n], nil
}

func (tk *Token) nativeUnpack(raw []byte, legacy bool) error {
	if err := loadLibrary(); err != nil {
		return err
	}
	var old C.int
	if legacy {
		old = 1
	}
	var fields C.token_fields
	rc := C.unpack_token(&fields, tk.keyPtr(), bytesPtr(raw), C.size_t(len(raw)), old)
	if rc != 0 || int(fields.udid_len) > len(fields.udid) {
		return errInvalid
	}
	if legacy {
		tk.Ver = uint32(fields.version)
	}
	tk.Idc = uint8(fields.idc)
	tk.FlagUC = string(rune(fields.flag))
	tk.Uid = uint64(fields.uid)
	tk.OpUid = uint16(fields.opuid)
	tk.Expire = uint32(fields.expire)
	tk.Deadline = uint64(fields.deadline)
	tk.Udid = C.GoStringN((*C.char)(unsafe.Pointer(&fields.udid[0])), C.int(fields.udid_len))
	return nil
}

func nativeMAC(data, key, iv []byte) ([]byte, error) {
	if err := loadLibrary(); err != nil {
		return nil, err
	}
	var out [8]byte
	if C.token_mac(bytesPtr(data), C.size_t(len(data)), bytesPtr(key), bytesPtr(iv), bytesPtr(out[:])) != 0 {
		return nil, errInvalid
	}
	return out[:], nil
}
