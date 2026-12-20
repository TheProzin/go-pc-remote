// Package config lê e grava as configurações do go-pc-remote.
//
// O arquivo fica em ~/.config/go-pc-remote/config.json (ou em
// $XDG_CONFIG_HOME/go-pc-remote/config.json) e é criado no primeiro uso com um
// token aleatório persistido, para o atalho do celular continuar válido entre
// reinícios.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// DefaultAddr é o endereço padrão. Escutar em todas as interfaces é o ponto do
// aplicativo: ele precisa ser acessível pelo celular na mesma rede.
const DefaultAddr = "0.0.0.0:7090"

// Config guarda as opções persistidas.
type Config struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
}

// DefaultPath devolve o caminho padrão do config.json no diretório XDG.
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return filepath.Join(".", "go-pc-remote", "config.json")
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "go-pc-remote", "config.json")
}

// Default devolve a configuração base, ainda sem token.
func Default() Config {
	return Config{Addr: DefaultAddr}
}

// NewToken gera 32 caracteres hexadecimais (16 bytes) com crypto/rand.
func NewToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("gerando token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Load lê o arquivo JSON. Um arquivo inexistente devolve os padrões e
// exists=false, sem erro.
func Load(path string) (cfg Config, exists bool, err error) {
	cfg = Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, false, nil
	}
	if err != nil {
		return cfg, false, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), true, fmt.Errorf("JSON inválido em %s: %w", path, err)
	}
	return cfg, true, nil
}

// LoadOrCreate lê o arquivo; se ele não existir, cria com um token novo. Se o
// arquivo existir mas estiver sem token (editado à mão), gera e regrava para
// não deixar o servidor sem autenticação.
func LoadOrCreate(path string) (Config, error) {
	cfg, exists, err := Load(path)
	if err != nil {
		return cfg, err
	}
	if !exists {
		cfg.Token, err = NewToken()
		if err != nil {
			return cfg, err
		}
		if err := Save(path, cfg); err != nil {
			return cfg, fmt.Errorf("criando configuração: %w", err)
		}
		return cfg, nil
	}

	changed := false
	if cfg.Addr == "" {
		cfg.Addr = DefaultAddr
		changed = true
	}
	if cfg.Token == "" {
		cfg.Token, err = NewToken()
		if err != nil {
			return cfg, err
		}
		changed = true
	}
	if changed {
		if err := Save(path, cfg); err != nil {
			return cfg, fmt.Errorf("atualizando configuração: %w", err)
		}
	}
	return cfg, nil
}

// Save grava a configuração com permissão 0600: o token é uma credencial.
func Save(path string, cfg Config) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o600)
}
