// Package autostart gerencia o arquivo .desktop que inicia o go-pc-remote
// junto com a sessão gráfica (XDG autostart).
package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	appName     = "go-pc-remote"
	desktopName = "go-pc-remote.desktop"
)

// ErrEphemeral é devolvido quando o executável está dentro de uma montagem
// temporária do AppImage. Registrar esse caminho no autostart deixaria um
// atalho quebrado no próximo login.
var ErrEphemeral = errors.New("não é possível registrar o autostart a partir da montagem do AppImage (rode pelo AppImage integrado ou pelo .deb)")

// Manager conhece o executável a registrar e o diretório XDG autostart.
type Manager struct {
	// ExecPath é o caminho absoluto gravado em Exec=.
	ExecPath string

	execErr error
}

// New resolve o executável atual: APPIMAGE quando presente (caminho estável do
// AppImage integrado) ou os.Executable() com symlinks resolvidos.
func New() *Manager {
	execPath, err := resolveExec()
	return &Manager{ExecPath: execPath, execErr: err}
}

// NewWithExec cria um Manager com um executável fixo. É útil para testes e
// para chamadores que já resolveram o caminho.
func NewWithExec(execPath string) *Manager {
	return &Manager{ExecPath: execPath}
}

// Status é o JSON devolvido pela API.
type Status struct {
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
	Path      string `json:"path"`
	Exec      string `json:"exec"`
	Error     string `json:"error,omitempty"`
}

// Status deriva o estado do arquivo. O diretório autostart é criado se ainda
// não existir; se isso falhar, available fica false com a mensagem do erro.
func (m *Manager) Status() Status {
	st := Status{Exec: m.ExecPath}

	dir, file, display, err := m.paths()
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.Path = display

	if m.execErr != nil {
		st.Error = m.execErr.Error()
		return st
	}
	if ephemeralExec(m.ExecPath) {
		st.Error = ErrEphemeral.Error()
		return st
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		st.Error = fmt.Sprintf("não foi possível criar %s: %v", dir, err)
		return st
	}
	st.Available = true
	st.Enabled = enabledAt(file, m.ExecPath)
	return st
}

// Enable cria ou atualiza o arquivo. Se o conteúdo já for idêntico, não
// reescreve (preserva o mtime).
func (m *Manager) Enable() error {
	if m.execErr != nil {
		return m.execErr
	}
	if ephemeralExec(m.ExecPath) {
		return ErrEphemeral
	}
	dir, file, _, err := m.paths()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("não foi possível criar %s: %w", dir, err)
	}

	content := desktopFile(m.ExecPath)
	if existing, err := os.ReadFile(file); err == nil && string(existing) == content {
		// Conteúdo idêntico: não reescreve (preserva o mtime), mas garante 0644.
		if info, err := os.Stat(file); err == nil && info.Mode().Perm() != 0o644 {
			return os.Chmod(file, 0o644)
		}
		return nil
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		return fmt.Errorf("escrevendo %s: %w", file, err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		return fmt.Errorf("ajustando permissões de %s: %w", file, err)
	}
	return nil
}

// Disable remove o arquivo. A ausência do arquivo não é erro (idempotente).
func (m *Manager) Disable() error {
	_, file, _, err := m.paths()
	if err != nil {
		return err
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removendo %s: %w", file, err)
	}
	return nil
}

func (m *Manager) paths() (dir, file, display string, err error) {
	base, err := configHome()
	if err != nil {
		return "", "", "", err
	}
	dir = filepath.Join(base, "autostart")
	file = filepath.Join(dir, desktopName)
	return dir, file, prettyPath(file), nil
}

func configHome() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return xdg, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("descobrindo o diretório de configuração: %w", err)
	}
	return filepath.Join(home, ".config"), nil
}

// prettyPath mostra ~ em vez do HOME quando o arquivo está dentro dele.
func prettyPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return filepath.Join("~", rel)
}

// enabledAt exige que o arquivo exista e que Exec= aponte para o executável
// atual. Um .desktop apontando para outro binário conta como desabilitado.
func enabledAt(file, execPath string) bool {
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Exec=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "Exec=")) == execPath
		}
	}
	return false
}

func resolveExec() (string, error) {
	if appimage := strings.TrimSpace(os.Getenv("APPIMAGE")); appimage != "" {
		return filepath.Clean(appimage), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("descobrindo o executável: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Clean(exe), nil
}

// ephemeralExec recusa caminhos de montagem temporária criados ao executar um
// AppImage sem integração: eles somem quando o app fecha.
func ephemeralExec(path string) bool {
	clean := filepath.Clean(path)
	return strings.HasPrefix(clean, "/tmp/.mount_") ||
		strings.HasPrefix(clean, "/tmp/appimage_extracted_")
}

func desktopFile(execPath string) string {
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=" + appName + "\n" +
		"Comment=Controle remoto do PC pelo celular\n" +
		"Exec=" + execPath + "\n" +
		"Terminal=false\n" +
		"X-GNOME-Autostart-enabled=true\n" +
		"X-GNOME-Autostart-Delay=3\n"
}
