package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testToken = "0123456789abcdef0123456789abcdef"

func testServer() *Server {
	return New(Options{Version: "teste", Token: testToken})
}

func request(t *testing.T, srv *Server, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = "127.0.0.1:7091"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestAPIHealthSemToken(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/api/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("health = %d, quer 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"app":"go-pc-remote"`) {
		t.Fatalf("resposta inesperada: %s", rec.Body.String())
	}
}

func TestAPIStateSemToken(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/api/state")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("sem token = %d, quer 401", rec.Code)
	}
}

func TestAPIStateTokenCorreto(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*http.Request)
		url   string
	}{
		{
			name: "query",
			url:  "/api/state?t=" + testToken,
		},
		{
			name: "bearer",
			setup: func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer "+testToken)
			},
			url: "/api/state",
		},
		{
			name: "cookie",
			setup: func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
			},
			url: "/api/state",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			req.Host = "127.0.0.1:7091"
			if tc.setup != nil {
				tc.setup(req)
			}
			rec := httptest.NewRecorder()
			testServer().Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, quer 200 (corpo: %s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"capabilities"`) {
				t.Fatalf("esperava JSON de estado: %s", rec.Body.String())
			}
		})
	}
}

func TestAPIStateTokenErrado(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/api/state?t=errado")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("token errado = %d, quer 401", rec.Code)
	}
}

func TestHostEstranho(t *testing.T) {
	for _, path := range []string{"/api/health", "/", "/static/app.js"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "evil.example"
		rec := httptest.NewRecorder()
		testServer().Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s com Host evil = %d, quer 403", path, rec.Code)
		}
	}
}

func TestOriginCruzado(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/state?t="+testToken, nil)
	req.Host = "127.0.0.1:7091"
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	testServer().Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("Origin cruzado = %d, quer 403", rec.Code)
	}
}

func TestOriginIgualAceito(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/state?t="+testToken, nil)
	req.Host = "127.0.0.1:7091"
	req.Header.Set("Origin", "http://127.0.0.1:7091")
	rec := httptest.NewRecorder()
	testServer().Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Origin igual = %d, quer 200", rec.Code)
	}
}

func TestPostExigeJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/volume", strings.NewReader(`{"level":40}`))
	req.Host = "127.0.0.1:7091"
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	testServer().Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("Content-Type errado = %d, quer 415", rec.Code)
	}
}

func TestIndexSemCookie(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("index sem cookie = %d, quer 401", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "token") {
		t.Fatalf("página deveria instruir sobre o link com token: %s", rec.Body.String())
	}
}

func TestIndexTokenServeUIDireto(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/?t="+testToken, nil)
	req.Host = "127.0.0.1:7091"
	rec := httptest.NewRecorder()
	testServer().Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("link com token = %d, quer 200 (sem redirect)", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Fatalf("link com token não deveria redirecionar, Location = %q", loc)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control = %q, quer no-store", cc)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "app.js") || !strings.Contains(body, `id="conn"`) {
		t.Fatalf("corpo não contém o shell da PWA")
	}
	if !strings.Contains(body, "/static/app.js?v=6") {
		t.Fatalf("index não referencia o app.js versionado (cache-busting)")
	}
	if !strings.Contains(body, "/static/icon-192.png?v=6") {
		t.Fatalf("index não referencia o ícone versionado (cache-busting)")
	}

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("esperava 1 cookie, obtido %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != cookieName || c.Value != testToken {
		t.Fatalf("cookie = %s=%s", c.Name, c.Value)
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("cookie sem as proteções esperadas: %#v", c)
	}
	if c.MaxAge != 365*24*60*60 {
		t.Fatalf("MaxAge = %d, quer 1 ano", c.MaxAge)
	}
}

func TestIndexTokenInvalido(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/?t=invalido")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("token inválido = %d, quer 401", rec.Code)
	}
}

func TestIndexComCookie(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:7091"
	req.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
	rec := httptest.NewRecorder()
	testServer().Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("index com cookie = %d, quer 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "go-pc-remote") || !strings.Contains(body, "manifest.webmanifest") {
		t.Fatalf("index inesperado: %s", body[:min(len(body), 200)])
	}
}

func TestIndexCookieInvalido(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:7091"
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "outro"})
	rec := httptest.NewRecorder()
	testServer().Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("cookie inválido = %d, quer 401", rec.Code)
	}
}

func TestHealthTambemValidaHost(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Host = "evil.example"
	rec := httptest.NewRecorder()
	testServer().Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("health com Host evil = %d, quer 403", rec.Code)
	}
}

func TestStaticAppJSComVersao(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/static/app.js?v=6")
	if rec.Code != http.StatusOK {
		t.Fatalf("app.js versionado = %d, quer 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "apiURL") {
		t.Fatalf("app.js servido não contém apiURL (cache antigo?)")
	}
}

func TestStaticRevalidaCache(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/static/icon-192.png?v=6")
	if rec.Code != http.StatusOK {
		t.Fatalf("ícone versionado = %d, quer 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("Cache-Control = %q, quer no-cache", cc)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, quer image/png", ct)
	}
}

func TestFaviconICO(t *testing.T) {
	rec := request(t, testServer(), http.MethodGet, "/favicon.ico")
	if rec.Code != http.StatusOK {
		t.Fatalf("favicon.ico = %d, quer 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, quer image/png", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Fatalf("Cache-Control = %q, quer public, max-age=86400", cc)
	}
	if x := rec.Header().Get("X-Content-Type-Options"); x != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, quer nosniff", x)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("corpo não começa com assinatura PNG (primeiros bytes: % x)", rec.Body.Bytes()[:min(len(rec.Body.Bytes()), 8)])
	}
}
