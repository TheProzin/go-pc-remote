package server

import (
	"crypto/subtle"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"

	"go-pc-remote/internal/config"
)

const cookieName = "pcrt"

// tokenFromRequest aceita ?t=, o cookie pcrt ou Authorization: Bearer.
func (s *Server) tokenFromRequest(r *http.Request) string {
	if t := r.URL.Query().Get("t"); t != "" {
		return t
	}
	if c, err := r.Cookie(cookieName); err == nil && c.Value != "" {
		return c.Value
	}
	auth := r.Header.Get("Authorization")
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

// validToken compara em tempo constante. ConstantTimeCompare já devolve 0
// para tamanhos diferentes.
func (s *Server) validToken(token string) bool {
	if token == "" || s.token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) == 1
}

// guard valida Host/Origin antes de qualquer coisa (anti-DNS-rebinding) e
// adiciona cabeçalhos de segurança. Não há CORS permissivo.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowedHost(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "host não permitido"})
			return
		}
		if !originMatches(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "origem não permitida"})
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// allowedHost aceita localhost, loopback, IPs das interfaces locais e o
// hostname da máquina. Qualquer outro Host é rejeitado.
func (s *Server) allowedHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return false
	}
	lower := strings.ToLower(host)
	if lower == "localhost" || lower == "127.0.0.1" || lower == "::1" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || config.IsLocalIP(ip) {
			return true
		}
	}
	if name := config.Hostname(); name != "" && strings.EqualFold(host, name) {
		return true
	}
	return false
}

// originMatches exige que o Host do Origin (quando presente) seja igual ao
// Host da requisição. Sem Origin, segue.
func originMatches(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// logAuthFailure registra o motivo da rejeição sem nunca imprimir o token.
// Serve para diagnosticar navegadores que não enviam cookie/query.
func logAuthFailure(r *http.Request) {
	_, cookieErr := r.Cookie(cookieName)
	bearer := false
	if auth := r.Header.Get("Authorization"); len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		bearer = strings.TrimSpace(auth[7:]) != ""
	}
	log.Printf("401 %s %s host=%s query_t=%t cookie=%t bearer=%t path_is_root=%t",
		r.Method,
		r.URL.EscapedPath(),
		r.Host,
		r.URL.Query().Get("t") != "",
		cookieErr == nil,
		bearer,
		r.URL.Path == "/",
	)
}

// requireAPI aplica autenticação e, em POST, exige JSON. A resposta de erro é
// sempre JSON.
func (s *Server) requireAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.validToken(s.tokenFromRequest(r)) {
			logAuthFailure(r)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "token inválido ou ausente"})
			return
		}
		if r.Method == http.MethodPost {
			mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mediaType != "application/json" {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "envie Content-Type: application/json"})
				return
			}
		}
		next(w, r)
	}
}

// setAuthCookie grava o cookie de acesso por um ano. HttpOnly impede leitura
// pelo JS; SameSite=Lax permite o envio em navegação top-level, que é o caso
// do link aberto pela câmera/app. O app não depende deste cookie: o token
// também vai na query de cada chamada da API.
func (s *Server) setAuthCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    s.token,
		Path:     "/",
		MaxAge:   365 * 24 * 60 * 60,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// authorizePage valida ?t= ou o cookie e grava o cookie quando o token vem na
// query. Em caso de falha, loga o diagnóstico e escreve a página 401.
func (s *Server) authorizePage(w http.ResponseWriter, r *http.Request) bool {
	if token := r.URL.Query().Get("t"); token != "" {
		if !s.validToken(token) {
			logAuthFailure(r)
			writeUnauthorizedPage(w)
			return false
		}
		s.setAuthCookie(w)
		return true
	}

	c, err := r.Cookie(cookieName)
	if err != nil || !s.validToken(c.Value) {
		logAuthFailure(r)
		writeUnauthorizedPage(w)
		return false
	}
	return true
}

// handleIndex serve a PWA direto quando o token vem na query (200), sem
// depender de redirect/cookie. Sem token, aceita o cookie; sem nenhum dos
// dois, mostra a página de acesso protegido.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if !s.authorizePage(w, r) {
		return
	}

	data, err := webFS.ReadFile("index.html")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "interface indisponível"})
		return
	}
	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func writeUnauthorizedPage(w http.ResponseWriter) {
	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`<!doctype html>
<html lang="pt-BR"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>go-pc-remote — link necessário</title>
<style>body{background:#0b0d12;color:#e8ecf4;font:16px/1.6 system-ui,sans-serif;margin:0;padding:32px;display:grid;place-items:center;min-height:100vh}main{max-width:30rem}h1{font-size:1.25rem}code{background:#1a1f2b;padding:.15rem .35rem;border-radius:6px}</style>
</head><body><main>
<h1>Acesso protegido</h1>
<p>Abra o link com token exibido no computador (menu da bandeja → <strong>Parear celular (QR)</strong>).</p>
<p>O link tem o formato <code>http://IP:7090/?t=…</code>. O primeiro acesso já serve a interface e guarda o token neste aparelho; se a sessão expirar, abra o QR de pareamento de novo.</p>
</main></body></html>`))
}
