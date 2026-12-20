// Package mock exporta um player MPRIS falso no barramento de sessão.
//
// Serve para testar o controlador de ponta a ponta sem tocar no player real do
// usuário (Vivaldi, Spotify etc.). O estado muda de verdade: Play/Pause,
// próxima/anterior, seek e posição que avança enquanto está tocando.
package mock

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"

	"go-pc-remote/internal/mpris"
)

const (
	path        = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	rootIface   = "org.mpris.MediaPlayer2"
	playerIface = "org.mpris.MediaPlayer2.Player"
	propsIface  = "org.freedesktop.DBus.Properties"
	trackLength = int64(180_000_000) // 180 s em microssegundos
)

// Run registra o player, imprime o nome do barramento e bloqueia até receber
// SIGINT/SIGTERM.
func Run(name string) error {
	name = mpris.SanitizeID(name)
	busName := rootIface + "." + name

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("d-bus de sessão: %w", err)
	}
	defer conn.Close()

	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return fmt.Errorf("registrando %s: %w", busName, err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("o nome %s já está em uso (já existe um mock rodando?)", busName)
	}
	defer func() { _, _ = conn.ReleaseName(busName) }()

	p := &player{conn: conn, status: "Stopped", track: 1, posAt: time.Now()}
	if err := conn.Export(&root{}, path, rootIface); err != nil {
		return fmt.Errorf("exportando %s: %w", rootIface, err)
	}
	if err := conn.Export(&props{p}, path, propsIface); err != nil {
		return fmt.Errorf("exportando propriedades: %w", err)
	}
	if err := conn.ExportWithMap(&methods{p}, map[string]string{"SeekOffset": "Seek"}, path, playerIface); err != nil {
		return fmt.Errorf("exportando %s: %w", playerIface, err)
	}

	log.Printf("player MPRIS de teste exportado em %s", busName)
	log.Printf("estado inicial: Stopped · faixa 1 (%s)", "Faixa de Teste 1")

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	<-sigs
	log.Printf("encerrando player de teste %s", busName)
	return nil
}

// root implementa org.mpris.MediaPlayer2 (somente leitura).
type root struct{}

func (r *root) Raise() *dbus.Error { return nil }
func (r *root) Quit() *dbus.Error  { return nil }
func (r *root) Identity() string   { return "Mock Player" }
func (r *root) CanQuit() bool      { return false }
func (r *root) CanRaise() bool     { return false }
func (r *root) HasTrackList() bool { return false }

type player struct {
	conn *dbus.Conn

	mu     sync.Mutex
	status string // Playing, Paused, Stopped
	track  int
	pos    int64 // microssegundos acumulados
	posAt  time.Time
}

func (p *player) positionLocked() int64 {
	if p.status == "Playing" {
		return p.pos + int64(time.Since(p.posAt)/time.Microsecond)
	}
	return p.pos
}

func (p *player) setStatus(status string) {
	p.mu.Lock()
	p.pos = p.positionLocked()
	p.posAt = time.Now()
	p.status = status
	p.mu.Unlock()
	p.emit("PlaybackStatus")
}

func (p *player) metadataLocked() map[string]dbus.Variant {
	return map[string]dbus.Variant{
		"mpris:trackid": dbus.MakeVariant(dbus.ObjectPath(fmt.Sprintf("/org/mpris/MediaPlayer2/Track/%d", p.track))),
		"mpris:length":  dbus.MakeVariant(trackLength),
		"xesam:title":   dbus.MakeVariant(fmt.Sprintf("Faixa de Teste %d", p.track)),
		"xesam:artist":  dbus.MakeVariant([]string{"Artista Mock", "Convidado Mock"}),
		"xesam:album":   dbus.MakeVariant("Álbum Mock"),
	}
}

func (p *player) propsLocked() map[string]dbus.Variant {
	return map[string]dbus.Variant{
		"PlaybackStatus": dbus.MakeVariant(p.status),
		"LoopStatus":     dbus.MakeVariant("None"),
		"Rate":           dbus.MakeVariant(1.0),
		"Shuffle":        dbus.MakeVariant(false),
		"Metadata":       dbus.MakeVariant(p.metadataLocked()),
		"Volume":         dbus.MakeVariant(1.0),
		"Position":       dbus.MakeVariant(p.positionLocked()),
		"MinimumRate":    dbus.MakeVariant(1.0),
		"MaximumRate":    dbus.MakeVariant(1.0),
		"CanGoNext":      dbus.MakeVariant(true),
		"CanGoPrevious":  dbus.MakeVariant(true),
		"CanPlay":        dbus.MakeVariant(true),
		"CanPause":       dbus.MakeVariant(true),
		"CanSeek":        dbus.MakeVariant(true),
		"CanControl":     dbus.MakeVariant(true),
	}
}

// emit publica PropertiesChanged com as propriedades indicadas.
func (p *player) emit(names ...string) {
	p.mu.Lock()
	all := p.propsLocked()
	changed := make(map[string]dbus.Variant, len(names))
	for _, name := range names {
		if v, ok := all[name]; ok {
			changed[name] = v
		}
	}
	p.mu.Unlock()

	if len(changed) == 0 {
		return
	}
	if err := p.conn.Emit(path, propsIface+".PropertiesChanged", playerIface, changed, []string{}); err != nil {
		log.Printf("aviso: não foi possível emitir PropertiesChanged: %v", err)
	}
}

func (p *player) emitSeeked() {
	p.mu.Lock()
	pos := p.positionLocked()
	p.mu.Unlock()
	if err := p.conn.Emit(path, playerIface+".Seeked", pos); err != nil {
		log.Printf("aviso: não foi possível emitir Seeked: %v", err)
	}
}

// props implementa org.freedesktop.DBus.Properties.
type props struct{ p *player }

func (pr *props) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	pr.p.mu.Lock()
	defer pr.p.mu.Unlock()
	var all map[string]dbus.Variant
	switch iface {
	case rootIface:
		all = rootProps()
	case playerIface:
		all = pr.p.propsLocked()
	default:
		err := dbus.MakeUnknownInterfaceError(iface)
		return dbus.Variant{}, &err
	}
	if v, ok := all[name]; ok {
		return v, nil
	}
	return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("propriedade desconhecida: %s", name))
}

func (pr *props) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	pr.p.mu.Lock()
	defer pr.p.mu.Unlock()
	switch iface {
	case rootIface:
		return rootProps(), nil
	case playerIface:
		return pr.p.propsLocked(), nil
	}
	err := dbus.MakeUnknownInterfaceError(iface)
	return nil, &err
}

func rootProps() map[string]dbus.Variant {
	return map[string]dbus.Variant{
		"Identity":            dbus.MakeVariant("Mock Player"),
		"DesktopEntry":        dbus.MakeVariant("mock"),
		"SupportedUriSchemes": dbus.MakeVariant([]string{"file"}),
		"SupportedMimeTypes":  dbus.MakeVariant([]string{"audio/mpeg"}),
		"CanQuit":             dbus.MakeVariant(false),
		"CanRaise":            dbus.MakeVariant(false),
		"HasTrackList":        dbus.MakeVariant(false),
	}
}

// methods implementa org.mpris.MediaPlayer2.Player.
type methods struct{ p *player }

func (m *methods) Play() *dbus.Error {
	m.p.setStatus("Playing")
	return nil
}

func (m *methods) Pause() *dbus.Error {
	m.p.setStatus("Paused")
	return nil
}

func (m *methods) PlayPause() *dbus.Error {
	m.p.mu.Lock()
	next := "Playing"
	if m.p.status == "Playing" {
		next = "Paused"
	}
	m.p.mu.Unlock()
	m.p.setStatus(next)
	return nil
}

func (m *methods) Stop() *dbus.Error {
	m.p.mu.Lock()
	m.p.pos = 0
	m.p.posAt = time.Now()
	m.p.status = "Stopped"
	m.p.mu.Unlock()
	m.p.emit("PlaybackStatus")
	return nil
}

func (m *methods) Next() *dbus.Error {
	m.changeTrack(1)
	return nil
}

func (m *methods) Previous() *dbus.Error {
	m.changeTrack(-1)
	return nil
}

func (m *methods) changeTrack(delta int) {
	m.p.mu.Lock()
	m.p.track += delta
	if m.p.track < 1 {
		m.p.track = 1
	}
	m.p.pos = 0
	m.p.posAt = time.Now()
	m.p.status = "Playing"
	m.p.mu.Unlock()
	m.p.emit("Metadata", "PlaybackStatus")
}

// SeekOffset implementa Seek no D-Bus. O nome Go evita a checagem
// stdmethods do vet para io.Seeker.
func (m *methods) SeekOffset(offset int64) *dbus.Error {
	m.p.mu.Lock()
	pos := m.p.positionLocked() + offset
	if pos < 0 {
		pos = 0
	}
	if pos > trackLength {
		pos = trackLength
	}
	m.p.pos = pos
	m.p.posAt = time.Now()
	m.p.mu.Unlock()
	m.p.emitSeeked()
	return nil
}

func (m *methods) SetPosition(trackID dbus.ObjectPath, position int64) *dbus.Error {
	m.p.mu.Lock()
	want := fmt.Sprintf("/org/mpris/MediaPlayer2/Track/%d", m.p.track)
	// Aceita o trackid atual; se o cliente mandou outro, ignora como um player
	// real faria (a faixa já mudou).
	if string(trackID) == want || trackID == "/org/mpris/MediaPlayer2/Track/1" {
		if position < 0 {
			position = 0
		}
		if position > trackLength {
			position = trackLength
		}
		m.p.pos = position
		m.p.posAt = time.Now()
	}
	m.p.mu.Unlock()
	m.p.emitSeeked()
	return nil
}
