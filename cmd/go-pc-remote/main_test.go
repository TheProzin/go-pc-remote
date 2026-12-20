package main

import (
	"os"
	"path/filepath"
	"testing"

	"go-pc-remote/internal/config"
	"go-pc-remote/internal/envfile"
)

func clearPCR(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		key := key
		old, existed := os.LookupEnv(key)
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(key, old)
				return
			}
			_ = os.Unsetenv(key)
		})
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("limpando %s: %v", key, err)
		}
	}
}

func TestResolveServePrecedencia(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	clearPCR(t, "PCR_ENV_FILE", "PCR_ADDR", "PCR_TOKEN", "PCR_PHONE_BASE", "PCR_TRAY")

	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(
		"PCR_ADDR=127.0.0.1:7012\n"+
			"PCR_TOKEN=token-do-env\n"+
			"PCR_PHONE_BASE=http://192.0.2.50:7090/\n"+
			"PCR_TRAY=false\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	envPath, applied, err := envfile.Load()
	if err != nil {
		t.Fatalf("envfile.Load: %v", err)
	}
	if envPath != ".env" || applied != 4 {
		t.Fatalf("env = %q com %d chaves, quer .env com 4", envPath, applied)
	}

	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"addr":"127.0.0.1:7099","token":"token-do-config"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadOrCreate(cfgPath)
	if err != nil {
		t.Fatalf("config.LoadOrCreate: %v", err)
	}

	// .env vence o config.json.
	got := resolveServe(cfg, "", false, true, false)
	if got.Addr != "127.0.0.1:7012" {
		t.Errorf("addr = %q, quer 127.0.0.1:7012 (PCR_ADDR)", got.Addr)
	}
	if got.Token != "token-do-env" {
		t.Errorf("token = %q, quer token-do-env (PCR_TOKEN)", got.Token)
	}
	if got.PhoneBase != "http://192.0.2.50:7090" {
		t.Errorf("phoneBase = %q, quer sem a barra final", got.PhoneBase)
	}
	if got.Tray {
		t.Errorf("tray = true, quer false (PCR_TRAY)")
	}

	// A flag -addr vence o .env; a flag -tray vence PCR_TRAY.
	got = resolveServe(cfg, "127.0.0.1:7013", true, true, true)
	if got.Addr != "127.0.0.1:7013" {
		t.Errorf("addr = %q, quer 127.0.0.1:7013 (flag)", got.Addr)
	}
	if !got.Tray {
		t.Errorf("tray = false, quer true (flag)")
	}
}

func TestResolveServePadroes(t *testing.T) {
	clearPCR(t, "PCR_ADDR", "PCR_TOKEN", "PCR_PHONE_BASE", "PCR_TRAY")
	cfg := config.Config{Addr: "127.0.0.1:7100", Token: "token-do-config"}

	got := resolveServe(cfg, "", false, true, false)
	if got.Addr != cfg.Addr {
		t.Errorf("addr = %q, quer %q", got.Addr, cfg.Addr)
	}
	if got.Token != cfg.Token {
		t.Errorf("token = %q, quer %q", got.Token, cfg.Token)
	}
	if !got.Tray {
		t.Errorf("tray = false, quer o padrão true")
	}
	if want := config.DisplayBase(cfg.Addr); got.PhoneBase != want {
		t.Errorf("phoneBase = %q, quer %q", got.PhoneBase, want)
	}
}
