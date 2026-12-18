package web

import (
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"os"
	"path/filepath"
	"testing"
)

func TestRevisionKeyBoundToGateway(t *testing.T) {
	p := &Platform{ModelKeyPath: filepath.Join(t.TempDir(), "model.key")}
	d := store.Definition{BaseURL: "https://gateway.example/v1/"}
	if err := p.prepareGateway(&d, "example-key"); err != nil {
		t.Fatal(err)
	}
	if key, err := p.modelKey(d); err != nil || key != "example-key" {
		t.Fatal("credential round trip failed")
	}
	d.BaseURL = "https://other.example/v1"
	if _, err := p.modelKey(d); err == nil {
		t.Fatal("credential decrypted for a different gateway")
	}
}

func TestConfiguredMasterKeyOpensExistingCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model.key")
	legacy := &Platform{ModelKeyPath: path}
	d := store.Definition{BaseURL: "https://gateway.example/v1"}
	if err := legacy.prepareGateway(&d, "example-key"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	configured := &Platform{ModelMasterKey: raw}
	if key, err := configured.modelKey(d); err != nil || key != "example-key" {
		t.Fatal("configured master key could not open existing credential", err)
	}
}
