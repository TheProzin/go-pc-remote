// Package server expõe a API HTTP e serve a PWA do go-pc-remote.
package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"go-pc-remote/internal/autostart"
	"go-pc-remote/internal/mpris"
	"go-pc-remote/internal/server/web"
	"go-pc-remote/internal/system"
)

const maxArtBytes = 8 << 20 // 8 MiB

// ssePingInterval é o intervalo do keep-alive do SSE. É var (e não const) para
// os testes encurtarem o ping; em produção fica em 10 s.
var ssePingInterval = 10 * time.Second

var webFS = web.FS

// Options reúne as dependências do servidor. Media/Volume podem ser nil (por
// exemplo em testes ou numa máquina sem D-Bus/pactl).
type Options struct {
	Version   string
	Token     string
	Media     *mpris.Client
	Volume    *system.Volume
	PhoneBase string             // ex.: http://192.0.2.50:7090 (URL do celular)
	Autostart *autostart.Manager // nil resolve o executável atual
}

// Server atende a API e a PWA.
type Server struct {
	version   string
	token     string
	media     *mpris.Client
	volume    *system.Volume
	phoneBase string
	autostart *autostart.Manager

	hub  *hub
	done chan struct{}
	once sync.Once

	stateMu   sync.Mutex
	lastState []byte

	artMu    sync.Mutex
	artCache map[string]artEntry
}

type artEntry struct {
	data    []byte
	mime    string
	expires time.Time
}

// New monta o servidor. Não inicia goroutines; chame Start para a validação
// periódica e os eventos SSE.
func New(opts Options) *Server {
	auto := opts.Autostart
	if auto == nil {
		auto = autostart.New()
	}
	return &Server{
		version:   opts.Version,
		token:     opts.Token,
		media:     opts.Media,
		volume:    opts.Volume,
		phoneBase: strings.TrimRight(strings.TrimSpace(opts.PhoneBase), "/"),
		autostart: auto,
		hub:       newHub(),
		done:      make(chan struct{}),
		artCache:  make(map[string]artEntry),
	}
}

// Start inicia o relógio de 2 s que revalida o estado e alimenta o SSE.
//
// A revalidação só roda quando há conexões SSE: sem subscribers ninguém
// consome o estado e cada evaluate custa subprocessos (pactl) e leituras do
// D-Bus. O primeiro subscriber recebe o estado na hora, dentro de handleEvents.
func (s *Server) Start() {
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		var changes <-chan struct{}
		var unsubscribe func()
		if s.media != nil {
			changes, unsubscribe = s.media.Subscribe()
			defer unsubscribe()
		}

		for {
			select {
			case <-s.done:
				return
			case <-ticker.C:
				s.evaluateIfSubscribed()
			case <-changes:
				s.evaluateIfSubscribed()
			}
		}
	}()
}

// evaluateIfSubscribed evita trabalho (exec de pactl/D-Bus) enquanto não há
// nenhum cliente SSE interessado no estado. Eventos perdidos nesse período não
// importam: handleEvents envia o estado atual assim que um cliente conecta.
func (s *Server) evaluateIfSubscribed() {
	if s.hub.count() == 0 {
		return
	}
	s.evaluate()
}

// Close encerra o relógio de eventos.
func (s *Server) Close() {
	s.once.Do(func() { close(s.done) })
}

// evaluate recalcula o estado e avisa o SSE somente quando o JSON muda.
func (s *Server) evaluate() {
	data, err := s.stateBytes()
	if err != nil {
		return
	}
	s.stateMu.Lock()
	same := bytes.Equal(s.lastState, data)
	if !same {
		s.lastState = append([]byte(nil), data...)
	}
	s.stateMu.Unlock()
	if !same {
		s.hub.notify()
	}
}

// Handler devolve o roteador com a proteção de Host/Origin e autenticação.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/state", s.requireAPI(s.handleState))
	mux.HandleFunc("GET /api/events", s.requireAPI(s.handleEvents))
	mux.HandleFunc("POST /api/players/{id}/action", s.requireAPI(s.handleAction))
	mux.HandleFunc("GET /api/art/{id}", s.requireAPI(s.handleArt))
	mux.HandleFunc("POST /api/volume", s.requireAPI(s.handleVolume))
	mux.HandleFunc("POST /api/mute", s.requireAPI(s.handleMute))
	mux.HandleFunc("GET /api/autostart", s.requireAPI(s.handleAutostartGet))
	mux.HandleFunc("POST /api/autostart", s.requireAPI(s.handleAutostartPost))
	mux.HandleFunc("GET /api/qr", s.requireAPI(s.handleQRImage))

	// Shell da PWA: públicos (não carregam dados), o index em si exige cookie.
	static := http.FileServer(http.FS(webFS))
	mux.Handle("GET /static/", http.StripPrefix("/static/", noCacheHandler(static)))
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		s.serveEmbedded(w, "manifest.webmanifest", "application/manifest+json", "max-age=3600")
	})
	mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Service-Worker-Allowed", "/")
		s.serveEmbedded(w, "sw.js", "text/javascript; charset=utf-8", "no-cache")
	})
	mux.HandleFunc("GET /favicon.ico", s.handleFavicon)
	mux.HandleFunc("GET /qr", s.handleQRPage)
	mux.HandleFunc("GET /", s.handleIndex)

	return s.guard(mux)
}

func (s *Server) serveEmbedded(w http.ResponseWriter, name, contentType, cacheControl string) {
	data, err := webFS.ReadFile(name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "arquivo não encontrado"})
		return
	}
	w.Header().Set("Content-Type", contentType)
	if cacheControl != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}
	_, _ = w.Write(data)
}

func noCacheHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// handleFavicon serve /favicon.ico com os bytes do ícone da PWA. O Chrome
// pede esse caminho por padrão; sem a rota, um 404 o faz reutilizar o ícone
// genérico/antigo mesmo depois de o app trocar de ícone.
func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("icon-192.png")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"app":     "go-pc-remote",
		"version": s.version,
	})
}

type trackJSON struct {
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album"`
	LengthMs   int64  `json:"lengthMs"`
	PositionMs int64  `json:"positionMs"`
	ArtURL     string `json:"artUrl"`
}

type playerJSON struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Identity string    `json:"identity"`
	Status   string    `json:"status"`
	CanPlay  bool      `json:"canPlay"`
	CanPause bool      `json:"canPause"`
	CanNext  bool      `json:"canNext"`
	CanPrev  bool      `json:"canPrev"`
	CanSeek  bool      `json:"canSeek"`
	Track    trackJSON `json:"track"`
}

type volumeJSON struct {
	Level int  `json:"level"`
	Muted bool `json:"muted"`
}

type capabilitiesJSON struct {
	Media  bool `json:"media"`
	Volume bool `json:"volume"`
}

type stateJSON struct {
	Version      string           `json:"version"`
	Capabilities capabilitiesJSON `json:"capabilities"`
	Volume       *volumeJSON      `json:"volume"`
	Players      []playerJSON     `json:"players"`
}

func (s *Server) buildState() stateJSON {
	st := stateJSON{
		Version: s.version,
		Capabilities: capabilitiesJSON{
			Media:  s.media != nil,
			Volume: s.volume != nil && s.volume.Available(),
		},
		Players: []playerJSON{},
	}

	if st.Capabilities.Volume {
		if level, muted, err := s.volume.Get(); err == nil {
			st.Volume = &volumeJSON{Level: level, Muted: muted}
		}
	}

	if s.media != nil {
		for _, p := range s.media.Players() {
			st.Players = append(st.Players, playerJSON{
				ID:       p.ID,
				Name:     p.Name,
				Identity: p.Identity,
				Status:   p.Status,
				CanPlay:  p.CanPlay,
				CanPause: p.CanPause,
				CanNext:  p.CanNext,
				CanPrev:  p.CanPrev,
				CanSeek:  p.CanSeek,
				Track: trackJSON{
					Title:      p.Track.Title,
					Artist:     strings.Join(p.Track.Artist, ", "),
					Album:      p.Track.Album,
					LengthMs:   p.Track.LengthMs,
					PositionMs: p.Track.PositionMs,
					ArtURL:     p.Track.ArtURL,
				},
			})
		}
	}
	return st
}

func (s *Server) stateBytes() ([]byte, error) {
	return json.Marshal(s.buildState())
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	data, err := s.stateBytes()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "SSE indisponível"})
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Dica de reconexão do SSE: sem ela o EventSource usa o padrão do navegador
	// (~3 s) e a PWA demora a voltar quando o celular sai de outra aba.
	_, _ = io.WriteString(w, "retry: 2000\n\n")
	flusher.Flush()

	send := func() bool {
		data, err := s.stateBytes()
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	changes, unsubscribe := s.hub.subscribe()
	defer unsubscribe()

	if !send() {
		return
	}

	// Keep-alive de 10 s como evento nomeado: o app.js mede vivacidade pelo
	// 'ping' e proxies/LB com timeout curto não derrubam a conexão ociosa.
	keepAlive := time.NewTicker(ssePingInterval)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		case <-changes:
			if !send() {
				return
			}
		case <-keepAlive.C:
			if _, err := fmt.Fprintf(w, "event: ping\ndata: {\"t\":%d}\n\n", time.Now().UnixMilli()); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action     string `json:"action"`
		OffsetMs   int64  `json:"offsetMs"`
		PositionMs int64  `json:"positionMs"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido"})
		return
	}
	if s.media == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "controle de mídia indisponível (D-Bus de sessão)"})
		return
	}
	if !validAction(body.Action) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ação inválida"})
		return
	}

	err := s.media.Action(r.PathValue("id"), body.Action, body.OffsetMs, body.PositionMs)
	switch {
	case errors.Is(err, mpris.ErrPlayerNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "player não encontrado"})
		return
	case errors.Is(err, mpris.ErrBadAction):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	case err != nil:
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	s.evaluateIfSubscribed()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func validAction(action string) bool {
	switch action {
	case "play", "pause", "playpause", "stop", "next", "prev", "seek", "setpos":
		return true
	}
	return false
}

func (s *Server) handleVolume(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Level *int `json:"level"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido"})
		return
	}
	if body.Level == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "informe level (0 a 100)"})
		return
	}
	if s.volume == nil || !s.volume.Available() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": system.ErrUnavailable.Error()})
		return
	}
	level := clampLevel(*body.Level)
	if err := s.volume.SetLevel(level); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.evaluateIfSubscribed()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "level": level})
}

func (s *Server) handleMute(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Muted  *bool `json:"muted"`
		Toggle bool  `json:"toggle"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido"})
		return
	}
	if !body.Toggle && body.Muted == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "informe muted ou toggle"})
		return
	}
	if s.volume == nil || !s.volume.Available() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": system.ErrUnavailable.Error()})
		return
	}

	var err error
	if body.Toggle {
		err = s.volume.ToggleMute()
	} else {
		err = s.volume.SetMute(*body.Muted)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.evaluateIfSubscribed()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func clampLevel(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func (s *Server) handleArt(w http.ResponseWriter, r *http.Request) {
	if s.media == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "sem capa"})
		return
	}
	id := r.PathValue("id")
	player, ok := s.media.Player(id)
	if !ok || player.Track.ArtURL == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "sem capa"})
		return
	}

	entry, err := s.loadArt(id, player.Track.ArtURL)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "capa indisponível: " + err.Error()})
		return
	}
	w.Header().Set("Content-Type", entry.mime)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(entry.data)))
	_, _ = w.Write(entry.data)
}

func (s *Server) loadArt(id, rawURL string) (artEntry, error) {
	key := id + "\x00" + rawURL
	s.artMu.Lock()
	if e, ok := s.artCache[key]; ok && time.Now().Before(e.expires) {
		s.artMu.Unlock()
		return e, nil
	}
	s.artMu.Unlock()

	data, err := fetchArt(rawURL)
	if err != nil {
		return artEntry{}, err
	}
	entry := artEntry{
		data:    data,
		mime:    http.DetectContentType(data),
		expires: time.Now().Add(time.Hour),
	}
	s.artMu.Lock()
	if len(s.artCache) >= 64 {
		s.artCache = make(map[string]artEntry)
	}
	s.artCache[key] = entry
	s.artMu.Unlock()
	return entry, nil
}

func fetchArt(rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(u.Scheme) {
	case "file":
		path := u.Path
		if path == "" {
			path = u.Opaque
		}
		if path == "" {
			return nil, errors.New("caminho de arquivo vazio")
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if info, err := f.Stat(); err == nil && info.Size() > maxArtBytes {
			return nil, errors.New("capa maior que 8 MiB")
		}
		return readLimited(f)

	case "http", "https":
		client := &http.Client{Timeout: 5 * time.Second}
		defer client.CloseIdleConnections()
		resp, err := client.Get(rawURL)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("servidor de capa respondeu %d", resp.StatusCode)
		}
		return readLimited(resp.Body)

	case "data":
		return decodeDataURI(rawURL)

	default:
		return nil, fmt.Errorf("esquema de capa não suportado: %q", u.Scheme)
	}
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxArtBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxArtBytes {
		return nil, errors.New("capa maior que 8 MiB")
	}
	if len(data) == 0 {
		return nil, errors.New("capa vazia")
	}
	return data, nil
}

func decodeDataURI(raw string) ([]byte, error) {
	comma := strings.IndexByte(raw, ',')
	if comma < 0 || !strings.HasPrefix(raw, "data:") {
		return nil, errors.New("data URI inválida")
	}
	meta := raw[len("data:"):comma]
	payload := raw[comma+1:]

	var data []byte
	var err error
	if strings.HasSuffix(strings.ToLower(meta), ";base64") {
		data, err = base64.StdEncoding.DecodeString(payload)
		if err != nil {
			data, err = base64.RawStdEncoding.DecodeString(payload)
		}
	} else {
		var decoded string
		decoded, err = url.PathUnescape(payload)
		data = []byte(decoded)
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxArtBytes {
		return nil, errors.New("capa maior que 8 MiB")
	}
	if len(data) == 0 {
		return nil, errors.New("capa vazia")
	}
	return data, nil
}

// hub distribui avisos para todas as conexões SSE sem bloquear nenhuma.
type hub struct {
	mu   sync.Mutex
	subs map[int]chan struct{}
	next int
}

func newHub() *hub {
	return &hub{subs: make(map[int]chan struct{})}
}

func (h *hub) subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	id := h.next
	h.next++
	h.subs[id] = ch
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, id)
		h.mu.Unlock()
	}
}

func (h *hub) notify() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ch := range h.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// count devolve quantas conexões SSE estão inscritas no momento.
func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}
