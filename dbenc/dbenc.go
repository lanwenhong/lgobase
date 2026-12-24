package dbenc

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode"

	config "github.com/lanwenhong/lgobase/gconfig"
	"github.com/lanwenhong/lgobase/logger"
	"github.com/lanwenhong/lgobase/util"
)

type DbConf struct {
	DbConfFile    string
	Dbconf        *config.Gconf
	DbConfFileBuf string
}

func GenAesIv() (string, error) {
	gen_str := "qfpay.com"
	md5ctx := md5.New()
	md5ctx.Write([]byte(gen_str))
	md5_cipher := md5ctx.Sum(nil)
	return hex.EncodeToString(md5_cipher), nil
}

// Load reads a legacy dbpool configuration file. Plain INI files and the
// historical FFFFFFFF-prefixed AES-CBC format are both supported. The
// decrypted contents are parsed in memory and are never written back to disk.
func Load(ctx context.Context, filename string) (*DbConf, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(filename) == "" {
		return nil, fmt.Errorf("dbenc: empty database config filename")
	}
	fbuf, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("dbenc: read database config %q: %w", filename, err)
	}
	if len(fbuf) == 0 {
		return nil, fmt.Errorf("dbenc: database config %q is empty", filename)
	}

	content := fbuf
	compact := compactEncryptedConfig(fbuf)
	if strings.HasPrefix(compact, "FFFFFFFF") {
		content, err = decryptLegacyConfig(ctx, compact)
		if err != nil {
			return nil, fmt.Errorf("dbenc: decrypt database config %q: %w", filename, err)
		}
	}

	cfg := config.NewGconf(filename)
	if err := cfg.GconfParseFromString(string(content)); err != nil {
		return nil, fmt.Errorf("dbenc: parse database config %q: %w", filename, err)
	}
	return &DbConf{
		DbConfFile: filename,
		Dbconf:     cfg,
		// Keep the historical field populated for encrypted files. It contains
		// ciphertext only and is retained for callers that inspect this struct.
		DbConfFileBuf: func() string {
			if strings.HasPrefix(compact, "FFFFFFFF") {
				return compact
			}
			return ""
		}(),
	}, nil
}

// DbConfNew preserves the original dbpool constructor signature. New code can
// use Load to receive an actionable error instead of a nil configuration.
func DbConfNew(ctx context.Context, filename string) *DbConf {
	if ctx == nil {
		ctx = context.Background()
	}
	dbc, err := Load(ctx, filename)
	if err != nil {
		logger.Warn(ctx, "load database config failed", "filename", filename, "err", err)
		return nil
	}
	return dbc
}

func compactEncryptedConfig(content []byte) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, string(content))
}

func decryptLegacyConfig(ctx context.Context, compact string) ([]byte, error) {
	if len(compact) < 16 || compact[:8] != "FFFFFFFF" {
		return nil, fmt.Errorf("invalid legacy header")
	}
	keyLength, err := strconv.ParseUint(compact[8:16], 16, 32)
	if err != nil || keyLength == 0 || keyLength%32 != 0 {
		return nil, fmt.Errorf("invalid encrypted key length")
	}
	if keyLength > uint64(len(compact)-16) {
		return nil, fmt.Errorf("encrypted key exceeds file length")
	}
	keyEnd := 16 + int(keyLength)
	if keyEnd == len(compact) {
		return nil, fmt.Errorf("encrypted config payload is empty")
	}
	encryptedKey := compact[16:keyEnd]
	encryptedData := compact[keyEnd:]
	if err := validateHexCiphertext(encryptedKey); err != nil {
		return nil, fmt.Errorf("invalid encrypted key: %w", err)
	}
	if err := validateHexCiphertext(encryptedData); err != nil {
		return nil, fmt.Errorf("invalid encrypted config payload: %w", err)
	}

	iv, err := GenAesIv()
	if err != nil || len(iv) < 16 {
		return nil, fmt.Errorf("invalid legacy IV")
	}
	ivHex := hex.EncodeToString([]byte(iv[:16]))
	wrappedKey, err := util.AesCbcDec(ctx, iv, encryptedKey, ivHex)
	if err != nil {
		return nil, fmt.Errorf("decrypt wrapped key: %w", err)
	}
	key, err := unpadLegacy(wrappedKey)
	if err != nil {
		return nil, fmt.Errorf("unwrap encryption key: %w", err)
	}
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return nil, fmt.Errorf("invalid AES key size")
	}
	plain, err := util.AesCbcDec(ctx, string(key), encryptedData, ivHex)
	if err != nil {
		return nil, fmt.Errorf("decrypt config payload: %w", err)
	}
	plain, err = unpadLegacy(plain)
	if err != nil {
		return nil, fmt.Errorf("unpad config payload: %w", err)
	}
	return plain, nil
}

func validateHexCiphertext(value string) error {
	if len(value) == 0 || len(value)%32 != 0 {
		return fmt.Errorf("ciphertext length is not an AES block multiple")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return fmt.Errorf("ciphertext is not hexadecimal")
	}
	return nil
}

func unpadLegacy(value []byte) ([]byte, error) {
	if len(value) == 0 {
		return nil, fmt.Errorf("empty padded value")
	}
	padding := int(value[len(value)-1])
	if padding == 0 || padding > aesBlockSize || padding > len(value) {
		return nil, fmt.Errorf("invalid padding length")
	}
	for _, item := range value[len(value)-padding:] {
		if int(item) != padding {
			return nil, fmt.Errorf("invalid padding bytes")
		}
	}
	return value[:len(value)-padding], nil
}

const aesBlockSize = 16

func (dbc *DbConf) DbConfReadGroup(group string) map[string]string {
	ret := make(map[string]string)
	if dbc == nil || dbc.Dbconf == nil {
		return ret
	}
	if vGroup, ok := dbc.Dbconf.Gcf[group]; ok {
		//ret[group] = v[0]
		for k, v := range vGroup {
			ret[k] = v[0]
		}
	}
	//return dbc.Dbconf.Gcf[group]
	return ret
}

func (dbc *DbConf) DbConfReadGroupWithCtx(ctx context.Context, group string) map[string]string {
	ret := make(map[string]string)
	if dbc == nil || dbc.Dbconf == nil {
		return ret
	}
	if vGroup, ok := dbc.Dbconf.Gcf[group]; ok {
		//ret[group] = v[0]
		for k, v := range vGroup {
			ret[k] = v[0]
		}
	}
	return ret
}
