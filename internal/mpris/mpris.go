// Package mpris conversa com players MPRIS pelo D-Bus de sessão.
//
// Não usa o binário playerctl: fala diretamente com org.mpris.MediaPlayer2.*
// via github.com/godbus/dbus/v5. O estado fica em cache e é invalidado por
// PropertiesChanged/NameOwnerChanged/Seeked; o servidor revalida a posição a
// cada 2 segundos.
package mpris

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/godbus/dbus/v5"
)

const (
	busPrefix   = "org.mpris.MediaPlayer2."
	playerPath  = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	rootIface   = "org.mpris.MediaPlayer2"
	playerIface = "org.mpris.MediaPlayer2.Player"
	propsIface  = "org.freedesktop.DBus.Properties"
)

var (
	// ErrPlayerNotFound indica que o player sumiu do barramento.
	ErrPlayerNotFound = errors.New("player não encontrado")
	// ErrBadAction indica uma ação desconhecida ou sem dados suficientes.
	ErrBadAction = errors.New("ação inválida")
)

// Track reúne os metadados da faixa atual, já em milissegundos.
type Track struct {
	Title      string
	Artist     []string
	Album      string
	LengthMs   int64
	PositionMs int64
	ArtURL     string
	TrackID    string
}

// Player é um player MPRIS visível no momento.
type Player struct {
	ID       string
	Name     string
	Identity string
	Status   string
	CanPlay  bool
	CanPause bool
	CanNext  bool
	CanPrev  bool
	CanSeek  bool
	Track    Track
}

// Client mantém a conexão D-Bus e um cache curto do estado dos players.
type Client struct {
	conn *dbus.Conn
	sig  chan *dbus.Signal
	done chan struct{}

	closeOnce sync.Once

	mu      sync.Mutex
	cache   []Player
	cacheAt time.Time
	dirty   bool

	subMu   sync.Mutex
	subs    map[int]chan struct{}
	nextSub int
}

// NewClient abre o barramento de sessão e assina os sinais relevantes.
func NewClient() (*Client, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("d-bus de sessão: %w", err)
	}

	c := &Client{
		conn: conn,
		sig:  make(chan *dbus.Signal, 64),
		done: make(chan struct{}),
		subs: make(map[int]chan struct{}),
	}

	// PropertiesChanged e Seeked vêm do player; NameOwnerChanged avisa quando
	// um player abre ou fecha.
	_ = conn.AddMatchSignal(
		dbus.WithMatchInterface(propsIface),
		dbus.WithMatchMember("PropertiesChanged"),
	)
	_ = conn.AddMatchSignal(
		dbus.WithMatchInterface(playerIface),
	)
	_ = conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
	)
	conn.Signal(c.sig)
	go c.loop()
	return c, nil
}

// Close encerra a conexão e a goroutine de sinais.
func (c *Client) Close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.conn.Close()
	})
}

func (c *Client) loop() {
	for {
		select {
		case <-c.done:
			return
		case sig, ok := <-c.sig:
			if !ok {
				return
			}
			if sig == nil {
				continue
			}
			switch sig.Name {
			case propsIface + ".PropertiesChanged":
				if sig.Path == playerPath {
					c.invalidate()
				}
			case playerIface + ".Seeked":
				c.invalidate()
			case "org.freedesktop.DBus.NameOwnerChanged":
				if len(sig.Body) > 0 {
					if name, ok := sig.Body[0].(string); ok && strings.HasPrefix(name, busPrefix) {
						c.invalidate()
					}
				}
			}
		}
	}
}

func (c *Client) invalidate() {
	c.mu.Lock()
	c.dirty = true
	c.mu.Unlock()
	c.notify()
}

func (c *Client) notify() {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	for _, ch := range c.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Subscribe devolve um canal sinalizado quando o estado pode ter mudado.
func (c *Client) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	c.subMu.Lock()
	id := c.nextSub
	c.nextSub++
	c.subs[id] = ch
	c.subMu.Unlock()
	return ch, func() {
		c.subMu.Lock()
		delete(c.subs, id)
		c.subMu.Unlock()
	}
}

// Players devolve a lista atual. O cache vale por 1 segundo (o ticker do
// servidor roda a cada 2 s, então sempre revalida a posição); sinais do D-Bus
// o invalidam na hora.
func (c *Client) Players() []Player {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	if !c.dirty && time.Since(c.cacheAt) < time.Second {
		out := clonePlayers(c.cache)
		c.mu.Unlock()
		return out
	}
	c.mu.Unlock()

	players := c.fetch()

	c.mu.Lock()
	c.cache = players
	c.cacheAt = time.Now()
	c.dirty = false
	c.mu.Unlock()
	return clonePlayers(players)
}

// Player devolve um player pelo ID já sanitizado.
func (c *Client) Player(id string) (Player, bool) {
	for _, p := range c.Players() {
		if p.ID == id {
			return p, true
		}
	}
	return Player{}, false
}

func (c *Client) fetch() []Player {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var names []string
	if err := c.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.ListNames", 0).Store(&names); err != nil {
		return nil
	}

	players := make([]Player, 0, len(names))
	for _, name := range names {
		if !strings.HasPrefix(name, busPrefix) {
			continue
		}
		// O próprio controlador não exporta MPRIS, mas evita listar um player
		// homônimo caso isso mude no futuro.
		if name == busPrefix+"go-pc-remote" {
			continue
		}
		p, err := c.fetchPlayer(ctx, name)
		if err != nil {
			continue // player sumiu entre ListNames e GetAll
		}
		players = append(players, p)
	}
	sort.Slice(players, func(i, j int) bool { return players[i].ID < players[j].ID })
	return players
}

func (c *Client) fetchPlayer(ctx context.Context, name string) (Player, error) {
	obj := c.conn.Object(name, playerPath)
	var props map[string]dbus.Variant
	if err := obj.CallWithContext(ctx, propsIface+".GetAll", 0, playerIface).Store(&props); err != nil {
		return Player{}, err
	}

	p := Player{
		ID:       SanitizeID(strings.TrimPrefix(name, busPrefix)),
		Name:     name,
		Status:   variantString(props["PlaybackStatus"]),
		CanPlay:  variantBool(props["CanPlay"]),
		CanPause: variantBool(props["CanPause"]),
		CanNext:  variantBool(props["CanGoNext"]),
		CanPrev:  variantBool(props["CanGoPrevious"]),
		CanSeek:  variantBool(props["CanSeek"]),
	}
	if md, ok := props["Metadata"].Value().(map[string]dbus.Variant); ok {
		p.Track = parseMetadata(md)
	}
	p.Track.PositionMs = usToMs(variantInt(props["Position"]))

	var identity string
	if err := obj.CallWithContext(ctx, propsIface+".Get", 0, rootIface, "Identity").Store(&identity); err == nil {
		p.Identity = identity
	}
	if p.Identity == "" {
		p.Identity = p.ID
	}
	return p, nil
}

// Action executa uma ação no player. offsetMs/positionMs são usados apenas por
// "seek" e "setpos".
func (c *Client) Action(id, action string, offsetMs, positionMs int64) error {
	if c == nil {
		return ErrPlayerNotFound
	}
	p, ok := c.Player(id)
	if !ok {
		return ErrPlayerNotFound
	}

	obj := c.conn.Object(busName(p.ID), playerPath)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	call := func(method string, args ...any) error {
		err := obj.CallWithContext(ctx, playerIface+"."+method, 0, args...).Err
		if err == nil {
			return nil
		}
		if dbusErr, ok := err.(dbus.Error); ok {
			switch dbusErr.Name {
			case "org.freedesktop.DBus.Error.ServiceUnknown",
				"org.freedesktop.DBus.Error.NameHasNoOwner":
				return ErrPlayerNotFound
			}
		}
		return fmt.Errorf("%s: %w", method, err)
	}

	var err error
	switch action {
	case "play":
		err = call("Play")
	case "pause":
		err = call("Pause")
	case "playpause":
		err = call("PlayPause")
	case "stop":
		err = call("Stop")
	case "next":
		err = call("Next")
	case "prev":
		err = call("Previous")
	case "seek":
		err = call("Seek", clampAbs(offsetMs)*1000)
	case "setpos":
		if p.Track.TrackID == "" {
			return fmt.Errorf("%w: player sem mpris:trackid para SetPosition", ErrBadAction)
		}
		err = call("SetPosition", dbus.ObjectPath(p.Track.TrackID), clampPos(positionMs)*1000)
	default:
		return fmt.Errorf("%w: %q", ErrBadAction, action)
	}

	c.invalidate()
	return err
}

// SanitizeID deixa o nome do player seguro para usar como segmento de URL. Os
// nomes usuais (ex.: vivaldi.instance2510) passam sem alteração.
func SanitizeID(id string) string {
	id = strings.TrimSpace(strings.TrimPrefix(id, busPrefix))
	var b strings.Builder
	for _, r := range id {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "player"
	}
	return out
}

func busName(id string) string {
	return busPrefix + strings.TrimPrefix(id, busPrefix)
}

// parseMetadata converte o a{sv} de Metadata em Track. Valores vêm em
// microssegundos e são expostos em milissegundos.
func parseMetadata(md map[string]dbus.Variant) Track {
	var t Track
	t.Title = variantString(md["xesam:title"])
	t.Album = variantString(md["xesam:album"])
	t.Artist = variantStrings(md["xesam:artist"])
	t.LengthMs = usToMs(variantInt(md["mpris:length"]))

	if v := variantString(md["mpris:artUrl"]); v != "" {
		t.ArtURL = v
	} else if v := variantString(md["vlc:artUrl"]); v != "" {
		t.ArtURL = v
	}

	switch v := md["mpris:trackid"].Value().(type) {
	case dbus.ObjectPath:
		t.TrackID = string(v)
	case string:
		t.TrackID = v
	}
	return t
}

func variantString(v dbus.Variant) string {
	if s, ok := v.Value().(string); ok {
		return s
	}
	return ""
}

func variantBool(v dbus.Variant) bool {
	b, _ := v.Value().(bool)
	return b
}

func variantInt(v dbus.Variant) int64 {
	switch n := v.Value().(type) {
	case int64:
		return n
	case int32:
		return int64(n)
	case uint64:
		return int64(n)
	case uint32:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}

func variantStrings(v dbus.Variant) []string {
	switch a := v.Value().(type) {
	case []string:
		return a
	case string:
		if a == "" {
			return nil
		}
		return []string{a}
	case []any:
		out := make([]string, 0, len(a))
		for _, item := range a {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func usToMs(us int64) int64 {
	if us <= 0 {
		return 0
	}
	return us / 1000
}

func clampAbs(v int64) int64 {
	const max = 24 * 60 * 60 * 1000
	if v > max {
		return max
	}
	if v < -max {
		return -max
	}
	return v
}

func clampPos(v int64) int64 {
	const max = 7 * 24 * 60 * 60 * 1000
	if v < 0 {
		return 0
	}
	if v > max {
		return max
	}
	return v
}

func clonePlayers(in []Player) []Player {
	out := make([]Player, len(in))
	copy(out, in)
	for i := range out {
		out[i].Track.Artist = append([]string(nil), in[i].Track.Artist...)
	}
	return out
}
