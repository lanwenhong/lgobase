package dbenc

import (
	"context"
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
	legacy, err := os.ReadFile(filepath.Join("testdata", "legacy.ini.enc"))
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
