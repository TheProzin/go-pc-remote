package server

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testServerWithPhone(phone string) *Server {
	return New(Options{Version: "teste", Token: testToken, PhoneBase: phone})
}

func TestQRURLComPhoneBase(t *testing.T) {
	s := testServerWithPhone("http://192.168.2.50:7090/")
	r := httptest.NewRequest(http.MethodGet, "/qr", nil)
	r.Host = "127.0.0.1:7090"

	want := "http://192.168.2.50:7090/?t=" + testToken
	if got := s.qrURL(r); got != want {
		t.Fatalf("qrURL = %q, quer %q", got, want)
	}
}

func TestQRURLFallbackHost(t *testing.T) {
	s := testServer()
	r := httptest.NewRequest(http.MethodGet, "/qr", nil)
	r.Host = "192.168.2.50:7090"

	want := "http://192.168.2.50:7090/?t=" + testToken
	if got := s.qrURL(r); got != want {
		t.Fatalf("qrURL fallback = %q, quer %q", got, want)
	}
}

func TestLocalBaseURL(t *testing.T) {
	cases := []struct{ host, want string }{
		{"127.0.0.1:7094", "http://127.0.0.1:7094"},
		{"192.168.2.50:7090", "http://127.0.0.1:7090"},
		{"localhost", "http://127.0.0.1:7090"},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(http.MethodGet, "/qr", nil)
		r.Host = tc.host
		if got := localBaseURL(r); got != tc.want {
			t.Errorf("localBaseURL(%q) = %q, quer %q", tc.host, got, tc.want)
		}
	}
}

func TestAPIQRSemToken(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/api/qr")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("QR sem token = %d, quer 401", rec.Code)
	}
}

func TestAPIQRComToken(t *testing.T) {
	s := testServerWithPhone("http://192.168.2.50:7090")
	req := httptest.NewRequest(http.MethodGet, "/api/qr", nil)
	req.Host = "127.0.0.1:7094"
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("QR com token = %d, quer 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, quer image/png", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control = %q, quer no-store", cc)
	}
	if x := rec.Header().Get("X-Content-Type-Options"); x != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, quer nosniff", x)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("corpo não começa com assinatura PNG (primeiros bytes: % x)", rec.Body.Bytes()[:min(len(rec.Body.Bytes()), 8)])
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("PNG inválido: %v", err)
	}
	if cfg.Width != 512 || cfg.Height != 512 {
		t.Fatalf("QR = %dx%d, quer 512x512", cfg.Width, cfg.Height)
	}
}

func TestAPIQRComCookie(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/qr", nil)
	req.Host = "127.0.0.1:7094"
	req.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
	rec := httptest.NewRecorder()
	testServerWithPhone("http://192.168.2.50:7090").Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("QR com cookie = %d, quer 200", rec.Code)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("corpo não começa com assinatura PNG")
	}
}

func TestAPIQRComQuerySemCookie(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/qr?t="+testToken, nil)
	req.Host = "127.0.0.1:7094"
	rec := httptest.NewRecorder()
	testServerWithPhone("http://192.168.2.50:7090").Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("QR com ?t= e sem cookie = %d, quer 200", rec.Code)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("corpo não começa com assinatura PNG")
	}
}

func TestQRPageSemToken(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/qr")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("página /qr sem token = %d, quer 401", rec.Code)
	}
}

func TestQRPageTokenInvalido(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/qr?t=invalido")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("página /qr com token inválido = %d, quer 401", rec.Code)
	}
}

func TestQRPageComToken(t *testing.T) {
	s := testServerWithPhone("http://192.168.2.50:7090")
	req := httptest.NewRequest(http.MethodGet, "/qr?t="+testToken, nil)
	req.Host = "127.0.0.1:7094"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("página /qr com token = %d, quer 200 (sem redirecionar)", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Fatalf("página /qr não deveria redirecionar, Location = %q", loc)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != cookieName || cookies[0].Value != testToken {
		t.Fatalf("cookie de pareamento ausente ou incorreto")
	}
	if cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("SameSite = %v, quer Lax", cookies[0].SameSite)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "/api/qr") {
		t.Fatalf("página sem <img src=/api/qr>")
	}
	if !strings.Contains(body, "/api/qr?t=") {
		t.Fatalf("imagem do QR não leva o token na query")
	}
	if !strings.Contains(body, "/static/icon-192.png?v=6") {
		t.Fatalf("página sem o ícone do app no cabeçalho")
	}
	if !strings.Contains(body, `rel="icon"`) {
		t.Fatalf("página sem favicon rel=icon")
	}
	if !strings.Contains(body, "/static/apple-touch-icon.png?v=6") {
		t.Fatalf("página sem apple-touch-icon")
	}
	if !strings.Contains(body, "Copiar link") || !strings.Contains(body, "Parear celular") {
		t.Fatalf("página sem os elementos de pareamento")
	}
	if !strings.Contains(body, "http://192.168.2.50:7090/?t="+testToken) {
		t.Fatalf("link do celular não foi injetado na página")
	}
	if strings.Contains(body, "{{LINK}}") || strings.Contains(body, "{{LOCAL}}") {
		t.Fatalf("placeholders não foram substituídos")
	}
	if !strings.Contains(body, "http://127.0.0.1:7094") {
		t.Fatalf("rodapé com endereço local ausente")
	}
}

func TestQRPageComCookie(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/qr", nil)
	req.Host = "127.0.0.1:7094"
	req.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
	rec := httptest.NewRecorder()
	testServer().Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("página /qr com cookie = %d, quer 200", rec.Code)
	}
}
