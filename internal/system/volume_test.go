package system

import "testing"

func TestParsePactlVolume(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want int
	}{
		{
			name: "saída real com vírgula no dB",
			out:  "Volume: front-left: 32768 /  50% / -18,06 dB,   front-right: 32768 /  50% / -18,06 dB\n        balance 0.00\n",
			want: 50,
		},
		{
			name: "canais diferentes",
			out:  "Volume: front-left: 29490 /  45% / -20.81 dB\n",
			want: 45,
		},
		{
			name: "zero",
			out:  "Volume: mono: 0 /   0% / -inf dB\n",
			want: 0,
		},
		{
			name: "cem",
			out:  "Volume: front-left: 65536 / 100% / 0.00 dB\n",
			want: 100,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePactlVolume(tc.out)
			if err != nil {
				t.Fatalf("erro inesperado: %v", err)
			}
			if got != tc.want {
				t.Fatalf("volume = %d, quer %d", got, tc.want)
			}
		})
	}
}

func TestParsePactlVolumeInvalido(t *testing.T) {
	if _, err := parsePactlVolume("sem volume aqui"); err == nil {
		t.Fatal("esperava erro para saída sem percentual")
	}
}

func TestParsePactlMute(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want bool
	}{
		{name: "inglês desligado", out: "Mute: no\n", want: false},
		{name: "inglês ligado", out: "Mute: yes\n", want: true},
		{name: "português desligado", out: "Mute: não\n", want: false},
		{name: "português ligado", out: "Mute: sim\n", want: true},
		{name: "numérico", out: "Mute: 1\n", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePactlMute(tc.out)
			if err != nil {
				t.Fatalf("erro inesperado: %v", err)
			}
			if got != tc.want {
				t.Fatalf("muted = %v, quer %v", got, tc.want)
			}
		})
	}
}

func TestParseWpctl(t *testing.T) {
	cases := []struct {
		name      string
		out       string
		wantLevel int
		wantMuted bool
	}{
		{name: "normal", out: "Volume: 0.50\n", wantLevel: 50, wantMuted: false},
		{name: "mudo", out: "Volume: 0.42 [MUTED]\n", wantLevel: 42, wantMuted: true},
		{name: "vírgula", out: "Volume: 0,35\n", wantLevel: 35, wantMuted: false},
		{name: "acima de 1", out: "Volume: 1.00\n", wantLevel: 100, wantMuted: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			level, muted, err := parseWpctl(tc.out)
			if err != nil {
				t.Fatalf("erro inesperado: %v", err)
			}
			if level != tc.wantLevel || muted != tc.wantMuted {
				t.Fatalf("obtido (%d, %v), quer (%d, %v)", level, muted, tc.wantLevel, tc.wantMuted)
			}
		})
	}
}

func TestClamp(t *testing.T) {
	for _, tc := range []struct{ in, want int }{{-10, 0}, {0, 0}, {42, 42}, {100, 100}, {101, 100}} {
		if got := clamp(tc.in); got != tc.want {
			t.Fatalf("clamp(%d) = %d, quer %d", tc.in, got, tc.want)
		}
	}
}
