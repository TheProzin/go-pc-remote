package mpris

import (
	"reflect"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestParseMetadata(t *testing.T) {
	md := map[string]dbus.Variant{
		"xesam:title":   dbus.MakeVariant("Faixa Exemplo"),
		"xesam:artist":  dbus.MakeVariant([]string{"Artista A", "Artista B"}),
		"xesam:album":   dbus.MakeVariant("Álbum Exemplo"),
		"mpris:length":  dbus.MakeVariant(int64(215_500_000)),
		"mpris:artUrl":  dbus.MakeVariant("file:///tmp/capa.png"),
		"mpris:trackid": dbus.MakeVariant(dbus.ObjectPath("/org/mpris/MediaPlayer2/Track/7")),
	}

	got := parseMetadata(md)
	if got.Title != "Faixa Exemplo" {
		t.Errorf("título = %q", got.Title)
	}
	if !reflect.DeepEqual(got.Artist, []string{"Artista A", "Artista B"}) {
		t.Errorf("artistas = %#v", got.Artist)
	}
	if got.Album != "Álbum Exemplo" {
		t.Errorf("álbum = %q", got.Album)
	}
	if got.LengthMs != 215_500 {
		t.Errorf("lengthMs = %d, quer 215500 (µs → ms)", got.LengthMs)
	}
	if got.ArtURL != "file:///tmp/capa.png" {
		t.Errorf("artUrl = %q", got.ArtURL)
	}
	if got.TrackID != "/org/mpris/MediaPlayer2/Track/7" {
		t.Errorf("trackid = %q", got.TrackID)
	}
}

func TestParseMetadataArtistaStringEVlcArt(t *testing.T) {
	md := map[string]dbus.Variant{
		"xesam:artist": dbus.MakeVariant("Artista Único"),
		"vlc:artUrl":   dbus.MakeVariant("https://example.invalid/capa.jpg"),
		"mpris:length": dbus.MakeVariant(int32(1_000)),
	}
	got := parseMetadata(md)
	if !reflect.DeepEqual(got.Artist, []string{"Artista Único"}) {
		t.Errorf("artist string deve virar []string, obtido %#v", got.Artist)
	}
	if got.ArtURL != "https://example.invalid/capa.jpg" {
		t.Errorf("artUrl = %q", got.ArtURL)
	}
	if got.LengthMs != 1 {
		t.Errorf("lengthMs = %d, quer 1", got.LengthMs)
	}
}

func TestParseMetadataVazio(t *testing.T) {
	got := parseMetadata(nil)
	if got.Title != "" || len(got.Artist) != 0 || got.LengthMs != 0 || got.TrackID != "" {
		t.Fatalf("metadata vazia deveria gerar Track vazia: %#v", got)
	}
}

func TestSanitizeID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"vivaldi.instance2510", "vivaldi.instance2510"},
		{"firefox", "firefox"},
		{"org.mpris.MediaPlayer2.vlc", "vlc"},
		{"player com espaço", "player_com_espaço"},
		{"foo/bar?baz", "foo_bar_baz"},
		{"", "player"},
		{"...", "..."},
	}
	for _, tc := range cases {
		if got := SanitizeID(tc.in); got != tc.want {
			t.Errorf("SanitizeID(%q) = %q, quer %q", tc.in, got, tc.want)
		}
	}
}

func TestBusName(t *testing.T) {
	if got := busName("vivaldi.instance2510"); got != "org.mpris.MediaPlayer2.vivaldi.instance2510" {
		t.Fatalf("busName = %q", got)
	}
	if got := busName("org.mpris.MediaPlayer2.mock"); got != "org.mpris.MediaPlayer2.mock" {
		t.Fatalf("busName não deve duplicar o prefixo: %q", got)
	}
}

func TestUSParaMs(t *testing.T) {
	for _, tc := range []struct{ in, want int64 }{{0, 0}, {-5, 0}, {999, 0}, {1000, 1}, {1_500_999, 1500}} {
		if got := usToMs(tc.in); got != tc.want {
			t.Errorf("usToMs(%d) = %d, quer %d", tc.in, got, tc.want)
		}
	}
}
