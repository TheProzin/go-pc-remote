package config

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreateGeraTokenEPersiste(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "go-pc-remote", "config.json")

	cfg, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}
	if cfg.Addr != DefaultAddr {
		t.Fatalf("addr = %q, quer %q", cfg.Addr, DefaultAddr)
	}
	if len(cfg.Token) != 32 {
		t.Fatalf("token com %d caracteres, quer 32", len(cfg.Token))
	}
	if _, err := hex.DecodeString(cfg.Token); err != nil {
		t.Fatalf("token não é hexadecimal: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("config não foi criado: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("permissão = %o, quer 600", info.Mode().Perm())
	}

	again, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("segundo LoadOrCreate: %v", err)
	}
	if again.Token != cfg.Token {
		t.Fatalf("token mudou entre execuções: %q != %q", again.Token, cfg.Token)
	}
}

func TestLoadOrCreateCompletaTokenAusente(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"addr":"127.0.0.1:7091"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}
	if cfg.Addr != "127.0.0.1:7091" {
		t.Fatalf("addr = %q", cfg.Addr)
	}
	if len(cfg.Token) != 32 {
		t.Fatalf("token = %q", cfg.Token)
	}

	// O token gerado precisa ter sido gravado, não só devolvido.
	reloaded, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Token != cfg.Token {
		t.Fatalf("token não foi persistido: %q != %q", reloaded.Token, cfg.Token)
	}
}

func TestLoadOrCreateMantemTokenExistente(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	const token = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := os.WriteFile(path, []byte(`{"addr":"0.0.0.0:7090","token":"`+token+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != token {
		t.Fatalf("token = %q, quer %q", cfg.Token, token)
	}
}
