//go:build cgo && (darwin || linux) && (amd64 || arm64)

package dbenc

/*
#cgo linux LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef int (*dbenc_decrypt_fn)(const uint8_t *, size_t, uint8_t **, size_t *, char **);
typedef void (*dbenc_free_fn)(void *);

static void *lgobase_dbenc_handle;
static dbenc_decrypt_fn lgobase_dbenc_decrypt;
static dbenc_free_fn lgobase_dbenc_free;

static char *lgobase_dbenc_strdup(const char *value) {
    size_t length;
    char *copy;
    if (value == NULL) return NULL;
    length = strlen(value);
    copy = (char *)malloc(length + 1);
    if (copy != NULL) memcpy(copy, value, length + 1);
    return copy;
}

static int lgobase_dbenc_open(const char *path, char **error_message) {
    if (lgobase_dbenc_handle != NULL) return 0;
    lgobase_dbenc_handle = dlopen(path, RTLD_NOW | RTLD_LOCAL);
    if (lgobase_dbenc_handle == NULL) {
        const char *detail = dlerror();
        if (error_message != NULL && detail != NULL) *error_message = lgobase_dbenc_strdup(detail);
        return 1;
    }
    dlerror();
    *(void **)(&lgobase_dbenc_decrypt) = dlsym(lgobase_dbenc_handle, "DBEncDecrypt");
    *(void **)(&lgobase_dbenc_free) = dlsym(lgobase_dbenc_handle, "DBEncFreeBuffer");
    if (lgobase_dbenc_decrypt == NULL || lgobase_dbenc_free == NULL) {
        const char *detail = dlerror();
        if (error_message != NULL && detail != NULL) *error_message = lgobase_dbenc_strdup(detail);
        dlclose(lgobase_dbenc_handle);
        lgobase_dbenc_handle = NULL;
        lgobase_dbenc_decrypt = NULL;
        lgobase_dbenc_free = NULL;
        return 1;
    }
    return 0;
}

static int lgobase_dbenc_call(const uint8_t *input, size_t input_len,
                              uint8_t **output, size_t *output_len,
                              char **error_message) {
    if (lgobase_dbenc_decrypt == NULL) {
        if (error_message != NULL) *error_message = lgobase_dbenc_strdup("native library is not loaded");
        return 1;
    }
    return lgobase_dbenc_decrypt(input, input_len, output, output_len, error_message);
}

static void lgobase_dbenc_release(void *buffer) {
    if (buffer != NULL && lgobase_dbenc_free != NULL) lgobase_dbenc_free(buffer);
}

static void lgobase_dbenc_release_error(char *message) {
    lgobase_dbenc_release((void *)message);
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

var nativeLibraryState struct {
	sync.Once
	err error
}

func loadNativeLibrary() error {
	nativeLibraryState.Do(func() {
		file, err := os.CreateTemp("", "lgobase-dbenc-*.so")
		if err != nil {
			nativeLibraryState.err = fmt.Errorf("create native decryptor: %w", err)
			return
		}
		path := file.Name()
		defer func() {
			_ = file.Close()
			// dlopen keeps the mapped image alive after unlinking the temporary
			// pathname, so the library is not left in the filesystem.
			_ = os.Remove(path)
		}()
		if _, err := file.Write(embeddedNativeLibrary); err != nil {
			nativeLibraryState.err = fmt.Errorf("write native decryptor: %w", err)
			return
		}
		if err := file.Chmod(0o700); err != nil {
			nativeLibraryState.err = fmt.Errorf("protect native decryptor: %w", err)
			return
		}
		cpath := C.CString(filepath.Clean(path))
		defer C.free(unsafe.Pointer(cpath))
		var cerror *C.char
		if C.lgobase_dbenc_open(cpath, &cerror) != 0 {
			if cerror != nil {
				nativeLibraryState.err = fmt.Errorf("load native decryptor: %s", C.GoString(cerror))
				C.free(unsafe.Pointer(cerror))
			} else {
				nativeLibraryState.err = fmt.Errorf("load native decryptor failed")
			}
		}
	})
	return nativeLibraryState.err
}

func nativeDecrypt(input []byte) ([]byte, error) {
	if err := loadNativeLibrary(); err != nil {
		return nil, err
	}
	if len(input) == 0 {
		return nil, fmt.Errorf("dbenc: encrypted input is empty")
	}
	cinput := C.CBytes(input)
	defer C.free(cinput)
	var output *C.uint8_t
	var outputLen C.size_t
	var cerror *C.char
	rc := C.lgobase_dbenc_call((*C.uint8_t)(cinput), C.size_t(len(input)), &output, &outputLen, &cerror)
	defer func() {
		if output != nil {
			C.lgobase_dbenc_release(unsafe.Pointer(output))
		}
		if cerror != nil {
			C.lgobase_dbenc_release_error(cerror)
		}
	}()
	if rc != 0 {
		if cerror != nil {
			return nil, fmt.Errorf("%s", C.GoString(cerror))
		}
		return nil, fmt.Errorf("dbenc: native decryptor failed")
	}
	if output == nil {
		return nil, fmt.Errorf("dbenc: native decryptor returned no plaintext")
	}
	return C.GoBytes(unsafe.Pointer(output), C.int(outputLen)), nil
}
