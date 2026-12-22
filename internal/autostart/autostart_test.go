package autostart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setup isola XDG_CONFIG_HOME num diretório temporário e devolve o Manager
// apontando para um executável fictício.
func setup(t *testing.T) (*Manager, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	exe := filepath.Join(t.TempDir(), "go-pc-remote")
	return NewWithExec(exe), exe
}

// desktopPath resolve o caminho real do arquivo pelo próprio pacote.
func desktopPath(t *testing.T, m *Manager) string {
	t.Helper()
	_, file, _, err := m.paths()
	if err != nil {
		t.Fatalf("paths(): %v", err)
	}
	return file
}

func TestEnableWritesAutostartEnv(t *testing.T) {
	m, exe := setup(t)

	if err := m.Enable(); err != nil {
		t.Fatalf("Enable(): %v", err)
	}
	data, err := os.ReadFile(desktopPath(t, m))
	if err != nil {
		t.Fatalf("lendo o .desktop: %v", err)
	}
	want := "Exec=env GO_PC_REMOTE_AUTOSTART=1 " + exe
	if !strings.Contains(string(data), want) {
		t.Errorf(".desktop não contém %q:\n%s", want, data)
	}

	st := m.Status()
	if !st.Enabled {
		t.Errorf("Status().Enabled = false, quer true")
	}
	if st.Exec != exe {
		t.Errorf("Status().Exec = %q, quer %q", st.Exec, exe)
	}
}

func TestStatusMigratesLegacyFormat(t *testing.T) {
	m, exe := setup(t)
	file := desktopPath(t, m)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatalf("criando o diretório: %v", err)
	}
	legacy := strings.Replace(desktopFile(exe), "Exec="+autostartEnv, "Exec=", 1)
	if err := os.WriteFile(file, []byte(legacy), 0o644); err != nil {
		t.Fatalf("gravando o formato antigo: %v", err)
	}

	st := m.Status()
	if !st.Enabled {
		t.Fatalf("Status().Enabled = false para o formato antigo, quer true")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("lendo o .desktop: %v", err)
	}
	if !strings.Contains(string(data), "Exec="+autostartEnv+exe) {
		t.Errorf("formato antigo não foi migrado:\n%s", data)
	}
}

func TestStatusOtherExecutableDisabled(t *testing.T) {
	m, _ := setup(t)
	file := desktopPath(t, m)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatalf("criando o diretório: %v", err)
	}
	other := "/outro/lugar/go-pc-remote"
	content := strings.Replace(desktopFile(other), "Exec="+autostartEnv, "Exec=", 1)
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatalf("gravando o .desktop: %v", err)
	}

	if st := m.Status(); st.Enabled {
		t.Errorf("Status().Enabled = true para outro executável, quer false")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("lendo o .desktop: %v", err)
	}
	if string(data) != content {
		t.Errorf("arquivo de outro executável foi alterado:\n%s", data)
	}
}
