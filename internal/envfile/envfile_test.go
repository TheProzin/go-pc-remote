package envfile

import (
	"os"
	"path/filepath"
	"testing"
)

// clearEnv remove as chaves antes do teste e restaura o valor anterior (ou a
// ausência) no fim, para os Setenv feitos por Load não vazarem entre testes.
func clearEnv(t *testing.T, keys ...string) {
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

func TestParseLine(t *testing.T) {
	cases := []struct {
		name  string
		line  string
		key   string
		value string
		ok    bool
	}{
		{name: "simples", line: "PCR_A=1", key: "PCR_A", value: "1", ok: true},
		{name: "espaços em volta", line: "  PCR_A = valor com espaço  ", key: "PCR_A", value: "valor com espaço", ok: true},
		{name: "aspas duplas", line: `PCR_A="com espaço"`, key: "PCR_A", value: "com espaço", ok: true},
		{name: "aspas simples", line: `PCR_A='com espaço'`, key: "PCR_A", value: "com espaço", ok: true},
		{name: "aspas desencontradas", line: `PCR_A="sem fim`, key: "PCR_A", value: `"sem fim`, ok: true},
		{name: "export", line: "export PCR_A=1", key: "PCR_A", value: "1", ok: true},
		{name: "export com tab", line: "export\tPCR_A='x'", key: "PCR_A", value: "x", ok: true},
		{name: "sem interpolação", line: "PCR_A=$HOME/${USER}", key: "PCR_A", value: "$HOME/${USER}", ok: true},
		{name: "cerquilha no valor", line: "PCR_A=abc#def", key: "PCR_A", value: "abc#def", ok: true},
		{name: "vazio", line: "PCR_A=", key: "PCR_A", value: "", ok: true},
		{name: "comentário", line: "# PCR_A=1", ok: false},
		{name: "comentário indentado", line: "   # PCR_A=1", ok: false},
		{name: "linha vazia", line: "   ", ok: false},
		{name: "sem igual", line: "PCR_A", ok: false},
		{name: "sem chave", line: "=1", ok: false},
		{name: "export colado", line: "exportPCR_A=1", ok: false},
		{name: "sem prefixo", line: "OUTRA=1", ok: false},
		{name: "só prefixo", line: "PCR_=1", ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, value, ok := parseLine(tc.line)
			if ok != tc.ok || key != tc.key || value != tc.value {
				t.Fatalf("parseLine(%q) = (%q, %q, %v), quer (%q, %q, %v)",
					tc.line, key, value, ok, tc.key, tc.value, tc.ok)
			}
		})
	}
}

func TestLoadAplicaRegrasDoFormato(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	clearEnv(t,
		"PCR_ENV_FILE",
		"PCR_TEST_ALPHA", "PCR_TEST_BETA", "PCR_TEST_SINGLE", "PCR_TEST_DOUBLE",
		"PCR_TEST_LITERAL", "PCR_TEST_EMPTY", "NAO_PCR_DEVE_IGNORAR",
	)

	path := filepath.Join(dir, "teste.env")
	content := "# comentário\n" +
		"\n" +
		"   \n" +
		"PCR_TEST_ALPHA=simple\n" +
		"export PCR_TEST_BETA = com espaço \n" +
		"PCR_TEST_SINGLE='aspas simples'\n" +
		"PCR_TEST_DOUBLE=\"aspas duplas\"\n" +
		"PCR_TEST_LITERAL=$HOME/${USER}\n" +
		"PCR_TEST_EMPTY=\n" +
		"linha sem igual\n" +
		"NAO_PCR_DEVE_IGNORAR=1\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PCR_ENV_FILE", path)

	gotPath, applied, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if gotPath != path {
		t.Fatalf("caminho = %q, quer %q", gotPath, path)
	}
	if applied != 6 {
		t.Fatalf("aplicadas = %d, quer 6", applied)
	}

	want := map[string]string{
		"PCR_TEST_ALPHA":   "simple",
		"PCR_TEST_BETA":    "com espaço",
		"PCR_TEST_SINGLE":  "aspas simples",
		"PCR_TEST_DOUBLE":  "aspas duplas",
		"PCR_TEST_LITERAL": "$HOME/${USER}",
		"PCR_TEST_EMPTY":   "",
	}
	for key, value := range want {
		if got := os.Getenv(key); got != value {
			t.Errorf("%s = %q, quer %q", key, got, value)
		}
	}
	if _, exists := os.LookupEnv("NAO_PCR_DEVE_IGNORAR"); exists {
		t.Errorf("chave sem prefixo PCR_ foi aplicada")
	}
}

func TestLoadNaoSobrescreveAmbiente(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	clearEnv(t, "PCR_ENV_FILE", "PCR_TEST_ALPHA", "PCR_TEST_BETA")
	t.Setenv("PCR_TEST_ALPHA", "do-ambiente")

	path := filepath.Join(dir, "teste.env")
	content := "PCR_TEST_ALPHA=do-arquivo\nPCR_TEST_BETA=novo\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PCR_ENV_FILE", path)

	_, applied, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if applied != 1 {
		t.Fatalf("aplicadas = %d, quer 1 (a já existente não conta)", applied)
	}
	if got := os.Getenv("PCR_TEST_ALPHA"); got != "do-ambiente" {
		t.Fatalf("PCR_TEST_ALPHA = %q, quer o valor do ambiente", got)
	}
	if got := os.Getenv("PCR_TEST_BETA"); got != "novo" {
		t.Fatalf("PCR_TEST_BETA = %q, quer novo", got)
	}
}

func TestLoadArquivoAusenteNaoEErro(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	clearEnv(t, "PCR_ENV_FILE")
	t.Setenv("PCR_ENV_FILE", filepath.Join(dir, "nao-existe.env"))

	path, applied, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if path != "" || applied != 0 {
		t.Fatalf("path=%q applied=%d, quer vazio/0", path, applied)
	}
}

func TestLoadUsaPrimeiroArquivoExistente(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	clearEnv(t, "PCR_ENV_FILE", "PCR_TEST_ORIGEM")

	explicit := filepath.Join(dir, "explicito.env")
	if err := os.WriteFile(explicit, []byte("PCR_TEST_ORIGEM=explicito\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("PCR_TEST_ORIGEM=dotenv\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PCR_ENV_FILE", explicit)

	path, applied, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if path != explicit || applied != 1 {
		t.Fatalf("path=%q applied=%d, quer %q/1", path, applied, explicit)
	}
	if got := os.Getenv("PCR_TEST_ORIGEM"); got != "explicito" {
		t.Fatalf("PCR_TEST_ORIGEM = %q, quer explicito", got)
	}
}

func TestLoadUsaDotEnvDoDiretorioAtual(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	clearEnv(t, "PCR_ENV_FILE", "PCR_TEST_DOT")

	dotenv := filepath.Join(dir, ".env")
	if err := os.WriteFile(dotenv, []byte("PCR_TEST_DOT=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	path, applied, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if path != ".env" || applied != 1 {
		t.Fatalf("path=%q applied=%d, quer .env/1", path, applied)
	}
	if got := os.Getenv("PCR_TEST_DOT"); got != "1" {
		t.Fatalf("PCR_TEST_DOT = %q, quer 1", got)
	}
}

func TestLoadEnvFileInexistenteUsaProximo(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	clearEnv(t, "PCR_ENV_FILE", "PCR_TEST_FALLBACK")

	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("PCR_TEST_FALLBACK=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PCR_ENV_FILE", filepath.Join(dir, "nao-existe.env"))

	path, applied, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if path != ".env" || applied != 1 {
		t.Fatalf("path=%q applied=%d, quer .env/1", path, applied)
	}
	if got := os.Getenv("PCR_TEST_FALLBACK"); got != "1" {
		t.Fatalf("PCR_TEST_FALLBACK = %q, quer 1", got)
	}
}

func TestLoadUsaXDG(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	xdg := filepath.Join(dir, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	clearEnv(t, "PCR_ENV_FILE", "PCR_TEST_XDG")

	envPath := filepath.Join(xdg, "go-pc-remote", ".env")
	if err := os.MkdirAll(filepath.Dir(envPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("PCR_TEST_XDG=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	path, applied, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if path != envPath || applied != 1 {
		t.Fatalf("path=%q applied=%d, quer %q/1", path, applied, envPath)
	}
	if got := os.Getenv("PCR_TEST_XDG"); got != "1" {
		t.Fatalf("PCR_TEST_XDG = %q, quer 1", got)
	}
}

func TestLoadErroDeLeitura(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	clearEnv(t, "PCR_ENV_FILE")

	asDir := filepath.Join(dir, "como-diretorio.env")
	if err := os.Mkdir(asDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PCR_ENV_FILE", asDir)

	path, _, err := Load()
	if err == nil {
		t.Fatal("Load deveria falhar ao ler um diretório")
	}
	if path != asDir {
		t.Fatalf("path = %q, quer %q", path, asDir)
	}
}
