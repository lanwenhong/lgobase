package dbenc

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPlainINI(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "db.ini")
	if err := os.WriteFile(filename, []byte("[orders]\nhost = 127.0.0.1\nport = 3306\nuser = app\npswd = secret\ndtbs = orders\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conf, err := Load(context.Background(), filename)
	if err != nil {
		t.Fatal(err)
	}
	values := conf.DbConfReadGroup("orders")
	if values["host"] != "127.0.0.1" || values["dtbs"] != "orders" {
		t.Fatalf("unexpected config values: %#v", values)
	}
}

func TestLoadLegacyEncryptedINI(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "db.ini")
	content := []byte("[orders]\nhost = 127.0.0.1\nport = 3306\nuser = app\npswd = secret\ndtbs = orders\n")
	legacy, err := encryptLegacyConfigForTest(content)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	conf, err := Load(context.Background(), filename)
	if err != nil {
		t.Fatal(err)
	}
	values := conf.DbConfReadGroup("orders")
	if values["user"] != "app" || values["pswd"] != "secret" {
		t.Fatalf("unexpected decrypted config values: %#v", values)
	}
	if !strings.HasPrefix(conf.DbConfFileBuf, "FFFFFFFF") {
		t.Fatalf("encrypted buffer was not retained in legacy format")
	}
}

func TestLoadRejectsMalformedLegacyConfig(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "db.ini")
	if err := os.WriteFile(filename, []byte("FFFFFFFF"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(context.Background(), filename); err == nil {
		t.Fatal("malformed encrypted config was accepted")
	}
	if conf := DbConfNew(context.Background(), filename); conf != nil {
		t.Fatal("DbConfNew returned a config for malformed encrypted data")
	}
}

func encryptLegacyConfigForTest(content []byte) ([]byte, error) {
	iv, err := GenAesIv()
	if err != nil {
		return nil, err
	}
	ivHex := hex.EncodeToString([]byte(iv[:16]))
	ivBytes, err := hex.DecodeString(ivHex)
	if err != nil {
		return nil, err
	}
	key := []byte("0123456789abcdef0123456789abcdef")
	encryptedKey, err := encryptCBCForTest([]byte(iv), ivBytes, pkcs7ForTest(key, aes.BlockSize))
	if err != nil {
		return nil, err
	}
	encryptedData, err := encryptCBCForTest(key, ivBytes, pkcs7ForTest(content, aes.BlockSize))
	if err != nil {
		return nil, err
	}
	keyHex := hex.EncodeToString(encryptedKey)
	return []byte("FFFFFFFF" + formatHexLength(len(keyHex)) + keyHex + hex.EncodeToString(encryptedData)), nil
}

func encryptCBCForTest(key, iv, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(plaintext)%block.BlockSize() != 0 {
		return nil, errInvalidTestPadding
	}
	ciphertext := make([]byte, len(plaintext))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, plaintext)
	return ciphertext, nil
}

func pkcs7ForTest(value []byte, blockSize int) []byte {
	padding := blockSize - len(value)%blockSize
	result := make([]byte, len(value)+padding)
	copy(result, value)
	for i := len(value); i < len(result); i++ {
		result[i] = byte(padding)
	}
	return result
}

func formatHexLength(length int) string {
	return strings.ToUpper(hex.EncodeToString([]byte{
		byte(length >> 24), byte(length >> 16), byte(length >> 8), byte(length),
	}))
}

var errInvalidTestPadding = &testPaddingError{}

type testPaddingError struct{}

func (*testPaddingError) Error() string { return "test plaintext is not block aligned" }
