// Package envfile carrega um arquivo .env para o ambiente do processo.
//
// O formato é CHAVE=VALOR, uma por linha. Linhas em branco e comentários (#)
// são ignorados; aceita "export " antes da chave; remove aspas simples ou
// duplas em volta do valor; não faz interpolação de variáveis; e ignora linhas
// malformadas (sem "=") sem falhar. Somente chaves com o prefixo PCR_ são
// aplicadas, e variáveis já definidas no ambiente nunca são sobrescritas.
package envfile

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Prefix é o prefixo das variáveis que o arquivo pode definir.
const Prefix = "PCR_"

// Load procura o primeiro arquivo existente na ordem $PCR_ENV_FILE, ./.env e
// ${XDG_CONFIG_HOME:-~/.config}/go-pc-remote/.env, e aplica as chaves PCR_ que
// ainda não existem no ambiente do processo. Devolve o caminho carregado (""
// quando nenhum arquivo existe) e quantas variáveis foram aplicadas. Os valores
// nunca são devolvidos nem logados. Arquivo ausente não é erro.
func Load() (path string, applied int, err error) {
	for _, candidate := range candidates() {
		info, statErr := os.Stat(candidate)
		if errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return candidate, 0, fmt.Errorf("lendo %s: %w", candidate, statErr)
		}
		if info.IsDir() {
			return candidate, 0, fmt.Errorf("lendo %s: é um diretório", candidate)
		}
		n, applyErr := applyFile(candidate)
		if applyErr != nil {
			return candidate, n, fmt.Errorf("lendo %s: %w", candidate, applyErr)
		}
		return candidate, n, nil
	}
	return "", 0, nil
}

// candidates devolve os caminhos na ordem de busca. PCR_ENV_FILE vazio é
// ignorado, assim como a busca XDG quando o diretório pessoal é desconhecido.
func candidates() []string {
	var out []string
	if p := strings.TrimSpace(os.Getenv("PCR_ENV_FILE")); p != "" {
		out = append(out, p)
	}
	out = append(out, ".env")
	if dir := configDir(); dir != "" {
		out = append(out, filepath.Join(dir, "go-pc-remote", ".env"))
	}
	return out
}

func configDir() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config")
}

func applyFile(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	applied := 0
	scanner := bufio.NewScanner(f)
	// Um token/URL não deve esbarrar no limite padrão de 64 KiB por linha.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		key, value, ok := parseLine(scanner.Text())
		if !ok {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return applied, err
		}
		applied++
	}
	return applied, scanner.Err()
}

// parseLine extrai uma chave PCR_ e seu valor de uma linha. Devolve ok=false
// para comentários, linhas vazias, linhas sem "=" e chaves fora do prefixo.
func parseLine(line string) (key, value string, ok bool) {
	line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	if strings.HasPrefix(line, "export") {
		rest := line[len("export"):]
		if rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
			return "", "", false
		}
		line = strings.TrimSpace(rest)
	}

	eq := strings.IndexByte(line, '=')
	if eq <= 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:eq])
	value = strings.TrimSpace(line[eq+1:])

	if !strings.HasPrefix(key, Prefix) || key == Prefix || strings.ContainsAny(key, " \t") {
		return "", "", false
	}
	return key, unquote(value), true
}

func unquote(v string) string {
	if len(v) >= 2 {
		first, last := v[0], v[len(v)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}
