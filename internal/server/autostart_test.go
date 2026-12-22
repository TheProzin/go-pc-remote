package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-pc-remote/internal/autostart"
)

type autostartJSON struct {
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
	Path      string `json:"path"`
	Exec      string `json:"exec"`
	Error     string `json:"error"`
}

func autostartRequest(t *testing.T, srv *Server, method, body string) (*httptest.ResponseRecorder, autostartJSON) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/api/autostart?t="+testToken, reader)
	req.Host = "127.0.0.1:7091"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	var got autostartJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%s %s: corpo não é JSON: %q (%v)", method, body, rec.Body.String(), err)
	}
	return rec, got
}

func resolvedTestExec(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Clean(exe)
}

func TestAutostartExigeToken(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPIMAGE", "")

	rec := request(t, testServer(), http.MethodGet, "/api/autostart")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET sem token = %d, quer 401 (corpo: %s)", rec.Code, rec.Body.String())
	}

	req := httptest.NewRequest(http.MethodPost, "/api/autostart", strings.NewReader(`{"enabled":true}`))
	req.Host = "127.0.0.1:7091"
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	testServer().Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST sem token = %d, quer 401 (corpo: %s)", rec.Code, rec.Body.String())
	}
}

func TestAutostartInicialDesabilitado(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPIMAGE", "")

	srv := New(Options{Version: "teste", Token: testToken})
	rec, got := autostartRequest(t, srv, http.MethodGet, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d, quer 200 (corpo: %s)", rec.Code, rec.Body.String())
	}
	if got.Enabled {
		t.Fatalf("GET inicial enabled = true, quer false")
	}
	if !got.Available {
		t.Fatalf("GET inicial available = false (%q), quer true", got.Error)
	}
	if got.Exec != resolvedTestExec(t) {
		t.Fatalf("exec = %q, quer %q", got.Exec, resolvedTestExec(t))
	}
	if got.Path == "" {
		t.Fatal("path vazio no JSON")
	}
}

func TestAutostartHabilitarCriaArquivo(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("APPIMAGE", "")

	srv := New(Options{Version: "teste", Token: testToken})
	rec, got := autostartRequest(t, srv, http.MethodPost, `{"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST enabled=true = %d, quer 200 (corpo: %s)", rec.Code, rec.Body.String())
	}
	if !got.Enabled || !got.Available {
		t.Fatalf("POST enabled=true: enabled=%v available=%v (%q)", got.Enabled, got.Available, got.Error)
	}

	path := filepath.Join(xdg, "autostart", "go-pc-remote.desktop")
	if got.Path != path {
		t.Fatalf("path = %q, quer %q", got.Path, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("lendo %s: %v", path, err)
	}
	content := string(data)
	wantExec := resolvedTestExec(t)
	if !strings.Contains(content, "Exec=env GO_PC_REMOTE_AUTOSTART=1 "+wantExec+"\n") {
		t.Fatalf("arquivo sem Exec com o prefixo de autostart (%q):\n%s", wantExec, content)
	}
	for _, want := range []string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=go-pc-remote",
		"Comment=Controle remoto do PC pelo celular",
		"Terminal=false",
		"X-GNOME-Autostart-enabled=true",
		"X-GNOME-Autostart-Delay=3",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("arquivo sem %q:\n%s", want, content)
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("permissão = %o, quer 644", perm)
	}
}

func TestAutostartHabilitarNaoReescreve(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("APPIMAGE", "")

	srv := New(Options{Version: "teste", Token: testToken})
	if rec, got := autostartRequest(t, srv, http.MethodPost, `{"enabled":true}`); rec.Code != http.StatusOK || !got.Enabled {
		t.Fatalf("primeiro POST = %d enabled=%v (%s)", rec.Code, got.Enabled, rec.Body.String())
	}

	path := filepath.Join(xdg, "autostart", "go-pc-remote.desktop")
	first, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat inicial: %v", err)
	}
	firstData, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("lendo arquivo inicial: %v", err)
	}

	if rec, got := autostartRequest(t, srv, http.MethodPost, `{"enabled":true}`); rec.Code != http.StatusOK || !got.Enabled {
		t.Fatalf("segundo POST = %d enabled=%v (%s)", rec.Code, got.Enabled, rec.Body.String())
	}

	second, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat após segundo POST: %v", err)
	}
	if !second.ModTime().Equal(first.ModTime()) {
		t.Fatalf("mtime mudou (%v -> %v); conteúdo idêntico não deveria reescrever", first.ModTime(), second.ModTime())
	}
	secondData, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("lendo arquivo final: %v", err)
	}
	if string(firstData) != string(secondData) {
		t.Fatalf("conteúdo mudou entre POSTs idempotentes")
	}
}

func TestAutostartStatusMigraFormatoAntigo(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("APPIMAGE", "")

	path := filepath.Join(xdg, "autostart", "go-pc-remote.desktop")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("criando diretório: %v", err)
	}
	legacy := "[Desktop Entry]\nType=Application\nName=go-pc-remote\nExec=" + resolvedTestExec(t) + "\nTerminal=false\n"
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatalf("criando .desktop antigo: %v", err)
	}

	srv := New(Options{Version: "teste", Token: testToken})
	_, got := autostartRequest(t, srv, http.MethodGet, "")
	if !got.Enabled {
		t.Fatalf("GET do formato antigo: enabled = false, quer true")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("lendo arquivo migrado: %v", err)
	}
	if !strings.Contains(string(data), "Exec=env GO_PC_REMOTE_AUTOSTART=1 "+resolvedTestExec(t)+"\n") {
		t.Fatalf("formato antigo não foi migrado:\n%s", data)
	}
}

func TestAutostartDesabilitarRemoveArquivo(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("APPIMAGE", "")

	srv := New(Options{Version: "teste", Token: testToken})
	if rec, _ := autostartRequest(t, srv, http.MethodPost, `{"enabled":true}`); rec.Code != http.StatusOK {
		t.Fatalf("habilitar = %d", rec.Code)
	}

	path := filepath.Join(xdg, "autostart", "go-pc-remote.desktop")
	rec, got := autostartRequest(t, srv, http.MethodPost, `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("desabilitar = %d, quer 200 (corpo: %s)", rec.Code, rec.Body.String())
	}
	if got.Enabled {
		t.Fatal("enabled = true após desabilitar")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("arquivo ainda existe após desabilitar (err=%v)", err)
	}

	// Repetir é idempotente: 200, sem erro.
	rec, got = autostartRequest(t, srv, http.MethodPost, `{"enabled":false}`)
	if rec.Code != http.StatusOK || got.Error != "" {
		t.Fatalf("segundo desabilitar = %d erro=%q, quer 200 sem erro", rec.Code, got.Error)
	}
}

func TestAutostartUsaAppImageDoAmbiente(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPIMAGE", "/opt/go-pc-remote.AppImage")

	srv := New(Options{Version: "teste", Token: testToken})
	rec, got := autostartRequest(t, srv, http.MethodGet, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d, quer 200", rec.Code)
	}
	if got.Exec != "/opt/go-pc-remote.AppImage" {
		t.Fatalf("exec = %q, quer o APPIMAGE", got.Exec)
	}
	if !got.Available {
		t.Fatalf("available = false com APPIMAGE (%q)", got.Error)
	}
}

func TestAutostartCaminhoEfemeroRecusado(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPIMAGE", "")

	ephemeral := "/tmp/.mount_xyz/usr/bin/go-pc-remote"
	srv := New(Options{
		Version:   "teste",
		Token:     testToken,
		Autostart: autostart.NewWithExec(ephemeral),
	})

	rec, got := autostartRequest(t, srv, http.MethodGet, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d, quer 200", rec.Code)
	}
	if got.Available {
		t.Fatal("available = true para caminho efêmero")
	}
	if got.Enabled {
		t.Fatal("enabled = true para caminho efêmero")
	}
	if !strings.Contains(got.Error, "montagem do AppImage") {
		t.Fatalf("error = %q, quer mensagem sobre montagem do AppImage", got.Error)
	}

	rec, got = autostartRequest(t, srv, http.MethodPost, `{"enabled":true}`)
	if rec.Code == http.StatusInternalServerError {
		t.Fatalf("POST efêmero devolveu 500 cru: %s", rec.Body.String())
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST efêmero = %d, quer 409 com JSON de erro", rec.Code)
	}
	if got.Available || got.Enabled || got.Error == "" {
		t.Fatalf("POST efêmero sem erro JSON: %s", rec.Body.String())
	}
}

func TestAutostartDiretorioNaoCriavel(t *testing.T) {
	base := t.TempDir()
	blocker := filepath.Join(base, "arquivo")
	if err := os.WriteFile(blocker, []byte("não é diretório"), 0o644); err != nil {
		t.Fatalf("criando bloqueio: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(blocker, "sub"))
	t.Setenv("APPIMAGE", "")

	srv := New(Options{Version: "teste", Token: testToken})
	rec, got := autostartRequest(t, srv, http.MethodGet, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d, quer 200", rec.Code)
	}
	if got.Available || got.Error == "" {
		t.Fatalf("available=%v error=%q, quer available=false com erro de criação", got.Available, got.Error)
	}

	rec, got = autostartRequest(t, srv, http.MethodPost, `{"enabled":true}`)
	if rec.Code == http.StatusInternalServerError {
		t.Fatalf("POST com diretório inviável devolveu 500 cru: %s", rec.Body.String())
	}
	if got.Error == "" {
		t.Fatalf("POST com diretório inviável sem erro JSON: %s", rec.Body.String())
	}
}

func TestAutostartExecDeOutroBinarioConsideraDesabilitado(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("APPIMAGE", "")

	path := filepath.Join(xdg, "autostart", "go-pc-remote.desktop")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("criando diretório: %v", err)
	}
	other := "[Desktop Entry]\nType=Application\nName=go-pc-remote\nExec=/usr/bin/outro-binario\nTerminal=false\n"
	if err := os.WriteFile(path, []byte(other), 0o644); err != nil {
		t.Fatalf("criando .desktop alheio: %v", err)
	}

	srv := New(Options{Version: "teste", Token: testToken})
	_, got := autostartRequest(t, srv, http.MethodGet, "")
	if !got.Available {
		t.Fatalf("available = false (%q)", got.Error)
	}
	if got.Enabled {
		t.Fatal("enabled = true para Exec de outro binário")
	}

	rec, got := autostartRequest(t, srv, http.MethodPost, `{"enabled":true}`)
	if rec.Code != http.StatusOK || !got.Enabled {
		t.Fatalf("habilitar após Exec alheio = %d enabled=%v (%s)", rec.Code, got.Enabled, rec.Body.String())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("lendo arquivo reescrito: %v", err)
	}
	if !strings.Contains(string(data), "Exec=env GO_PC_REMOTE_AUTOSTART=1 "+resolvedTestExec(t)+"\n") {
		t.Fatalf("Exec alheio não foi reescrito:\n%s", data)
	}
}
