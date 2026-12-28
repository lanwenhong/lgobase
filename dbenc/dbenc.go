package dbenc

import (
	"context"
	"fmt"
	"os"
	"strings"
	"unicode"

	config "github.com/lanwenhong/lgobase/gconfig"
	"github.com/lanwenhong/lgobase/logger"
)

type DbConf struct {
	DbConfFile    string
	Dbconf        *config.Gconf
	DbConfFileBuf string
}

func GenAesIv() (string, error) {
	// This is the historical MD5("qfpay.com") value.  Keeping the public
	// helper avoids breaking callers, while the actual legacy decryptor lives
	// in the native library and is not part of the Go package implementation.
	return "fb1fcec0c6084351f9e84329761549b5", nil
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
	_ = ctx
	return nativeDecrypt([]byte(compact))
}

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
