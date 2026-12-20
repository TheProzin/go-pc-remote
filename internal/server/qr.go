package server

import (
	"html"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/skip2/go-qrcode"
)

const qrSize = 512

// qrURL devolve o link completo que o celular deve abrir. O PhoneBase vem do
// endereço da LAN; em testes sem ele, cai no Host da requisição.
func (s *Server) qrURL(r *http.Request) string {
	base := s.phoneBase
	if base == "" {
		base = "http://" + r.Host
	}
	return strings.TrimRight(base, "/") + "/?t=" + s.token
}

// localBaseURL é o endereço mostrado no rodapé da página de pareamento para
// uso no próprio PC. Usa a porta da requisição, caindo em 7090.
func localBaseURL(r *http.Request) string {
	port := "7090"
	if _, p, err := net.SplitHostPort(r.Host); err == nil && p != "" {
		port = p
	}
	return "http://127.0.0.1:" + port
}

// handleQRPage entrega a página de pareamento. Exige token/cookie como o
// index; com ?t= válido grava o cookie e renderiza direto (sem redirecionar).
func (s *Server) handleQRPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/qr" {
		http.NotFound(w, r)
		return
	}
	if !s.authorizePage(w, r) {
		return
	}

	data, err := webFS.ReadFile("qr.html")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "página de pareamento indisponível"})
		return
	}
	// A imagem também leva o token na query: assim o QR aparece mesmo quando o
	// navegador não guarda/envia o cookie.
	qrSrc := "/api/qr?t=" + url.QueryEscape(s.token)
	page := strings.NewReplacer(
		"{{LINK}}", html.EscapeString(s.qrURL(r)),
		"{{LOCAL}}", html.EscapeString(localBaseURL(r)),
		"{{QR_SRC}}", html.EscapeString(qrSrc),
	).Replace(string(data))

	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(page))
}

// handleQRImage gera o PNG 512x512 do link do celular. O conteúdo contém o
// token, então nunca é logado.
func (s *Server) handleQRImage(w http.ResponseWriter, r *http.Request) {
	png, err := qrcode.Encode(s.qrURL(r), qrcode.Medium, qrSize)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "não foi possível gerar o QR"})
		return
	}
	noStore(w)
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(png)
}
