package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestEventsRetryEPing fixa o contrato do SSE que a PWA usa para reconectar
// rápido: a primeira linha é a dica `retry: 2000` e o keep-alive é um evento
// `ping` nomeado (o app.js mede vivacidade por ele, ao contrário de um
// comentário `: ping`, que o EventSource não entrega ao JavaScript).
func TestEventsRetryEPing(t *testing.T) {
	old := ssePingInterval
	ssePingInterval = 40 * time.Millisecond
	defer func() { ssePingInterval = old }()

	srv := testServer()
	defer srv.Close()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events?t="+testToken, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, quer 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, quer text/event-stream", ct)
	}

	br := bufio.NewReader(resp.Body)
	if line, err := br.ReadString('\n'); err != nil || line != "retry: 2000\n" {
		t.Fatalf("primeira linha = %q (err=%v), quer %q", line, err, "retry: 2000\n")
	}

	var seenState, seenPing bool
	var pingT int64
	// Limite de segurança: se o ping não vier, o cancelamento destrava o read.
	stop := time.AfterFunc(3*time.Second, cancel)
	defer stop.Stop()

	expectData := ""
	for !(seenState && pingT > 0) {
		line, err := br.ReadString('\n')
		if err != nil {
			break
		}
		line = strings.TrimSpace(line)
		switch {
		case line == "event: state":
			seenState = true
			expectData = ""
		case line == "event: ping":
			seenPing = true
			expectData = "ping"
		case expectData == "ping" && strings.HasPrefix(line, "data: "):
			var payload struct {
				T int64 `json:"t"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &payload); err != nil {
				t.Fatalf("data do ping não é JSON: %q (%v)", line, err)
			}
			if payload.T <= 0 {
				t.Fatalf("data do ping sem timestamp: %q", line)
			}
			pingT = payload.T
			expectData = ""
		}
	}

	if !seenState {
		t.Fatal("evento state inicial não chegou")
	}
	if !seenPing {
		t.Fatal("evento ping do keep-alive não chegou")
	}
	if pingT <= 0 {
		t.Fatal("ping chegou sem data JSON válido")
	}
}
