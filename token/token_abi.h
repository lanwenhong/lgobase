#ifndef LGO_TOKEN_ABI_H
#define LGO_TOKEN_ABI_H

#include <stddef.h>
#include <stdint.h>

/* ABI v1. Caller owns all buffers. No pointers are retained after a call. */
typedef struct {
    uint64_t uid, deadline;
    uint32_t version, expire;
    uint16_t opuid;
    uint8_t idc, flag, udid_len;
    uint8_t udid[192];
} token_fields;

typedef int token_pack_fn(token_fields *, const uint8_t key[32], uint16_t random,
                          uint8_t out[64]);
typedef int token_unpack_fn(token_fields *, const uint8_t key[32],
                            const uint8_t *, size_t, int legacy);
typedef int token_mac_fn(const uint8_t *, size_t, const uint8_t key[32],
                         const uint8_t iv[16], uint8_t out[8]);
#endif
