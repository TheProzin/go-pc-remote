// Package system controla recursos do sistema operacional usados pelo
// controlador remoto. Por enquanto: volume e mute do sink padrão.
package system

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrUnavailable é devolvido quando nem pactl nem wpctl estão instalados.
var ErrUnavailable = errors.New("controle de volume indisponível (instale pactl ou wpctl)")

// Volume controla o volume do sink padrão via pactl, com fallback para wpctl.
type Volume struct {
	pactl string
	wpctl string
	mu    sync.Mutex
}

var percentRe = regexp.MustCompile(`([0-9]{1,3})%`)
var wpctlRe = regexp.MustCompile(`Volume:\s*([0-9]+(?:[.,][0-9]+)?)`)

// NewVolume localiza os comandos disponíveis. Não executa nada ainda.
func NewVolume() *Volume {
	pactl, _ := exec.LookPath("pactl")
	wpctl, _ := exec.LookPath("wpctl")
	return &Volume{pactl: pactl, wpctl: wpctl}
}

// Available informa se existe alguma ferramenta de volume.
func (v *Volume) Available() bool {
	return v != nil && (v.pactl != "" || v.wpctl != "")
}

// Get devolve o volume (0..100) e se está mudo.
func (v *Volume) Get() (int, bool, error) {
	if !v.Available() {
		return 0, false, ErrUnavailable
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.pactl != "" {
		volOut, errVol := run(v.pactl, "get-sink-volume", "@DEFAULT_SINK@")
		muteOut, errMute := run(v.pactl, "get-sink-mute", "@DEFAULT_SINK@")
		if errVol == nil && errMute == nil {
			level, err := parsePactlVolume(volOut)
			if err == nil {
				muted, merr := parsePactlMute(muteOut)
				if merr == nil {
					return clamp(level), muted, nil
				}
			}
		}
	}

	if v.wpctl != "" {
		out, err := run(v.wpctl, "get-volume", "@DEFAULT_AUDIO_SINK@")
		if err != nil {
			return 0, false, fmt.Errorf("lendo volume: %w", err)
		}
		level, muted, err := parseWpctl(out)
		if err != nil {
			return 0, false, err
		}
		return clamp(level), muted, nil
	}
	return 0, false, ErrUnavailable
}

// SetLevel ajusta o volume para 0..100.
func (v *Volume) SetLevel(level int) error {
	if !v.Available() {
		return ErrUnavailable
	}
	level = clamp(level)
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.pactl != "" {
		if err := runOK(v.pactl, "set-sink-volume", "@DEFAULT_SINK@", fmt.Sprintf("%d%%", level)); err == nil {
			return nil
		}
	}
	if v.wpctl != "" {
		value := fmt.Sprintf("%.2f", float64(level)/100)
		if err := runOK(v.wpctl, "set-volume", "@DEFAULT_AUDIO_SINK@", value); err == nil {
			return nil
		}
		return fmt.Errorf("ajustando volume com wpctl")
	}
	return fmt.Errorf("ajustando volume com pactl")
}

// SetMute liga ou desliga o mudo.
func (v *Volume) SetMute(muted bool) error {
	if !v.Available() {
		return ErrUnavailable
	}
	value := "0"
	if muted {
		value = "1"
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.pactl != "" {
		if err := runOK(v.pactl, "set-sink-mute", "@DEFAULT_SINK@", value); err == nil {
			return nil
		}
	}
	if v.wpctl != "" {
		if err := runOK(v.wpctl, "set-mute", "@DEFAULT_AUDIO_SINK@", value); err == nil {
			return nil
		}
		return fmt.Errorf("alternando mudo com wpctl")
	}
	return fmt.Errorf("alternando mudo com pactl")
}

// ToggleMute inverte o estado de mudo.
func (v *Volume) ToggleMute() error {
	if !v.Available() {
		return ErrUnavailable
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.pactl != "" {
		if err := runOK(v.pactl, "set-sink-mute", "@DEFAULT_SINK@", "toggle"); err == nil {
			return nil
		}
	}
	if v.wpctl != "" {
		if err := runOK(v.wpctl, "set-mute", "@DEFAULT_AUDIO_SINK@", "toggle"); err == nil {
			return nil
		}
		return fmt.Errorf("alternando mudo com wpctl")
	}
	return fmt.Errorf("alternando mudo com pactl")
}

func run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func runOK(name string, args ...string) error {
	_, err := run(name, args...)
	return err
}

func clamp(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// parsePactlVolume extrai o primeiro percentual de uma saída como:
//
//	Volume: front-left: 32768 /  50% / -18,06 dB,   front-right: ...
func parsePactlVolume(out string) (int, error) {
	m := percentRe.FindStringSubmatch(out)
	if len(m) != 2 {
		return 0, fmt.Errorf("volume não encontrado na saída do pactl")
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, err
	}
	return n, nil
}

// parsePactlMute aceita a saída localizada (yes/no, sim/não, 1/0).
func parsePactlMute(out string) (bool, error) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		if !strings.HasPrefix(lower, "mute:") {
			continue
		}
		value := strings.TrimSpace(lower[len("mute:"):])
		switch {
		case strings.HasPrefix(value, "yes"),
			strings.HasPrefix(value, "sim"),
			strings.HasPrefix(value, "true"),
			value == "1":
			return true, nil
		case strings.HasPrefix(value, "no"),
			strings.HasPrefix(value, "não"),
			strings.HasPrefix(value, "nao"),
			strings.HasPrefix(value, "false"),
			value == "0":
			return false, nil
		}
		return false, fmt.Errorf("estado de mudo desconhecido: %q", value)
	}
	return false, errors.New("estado de mudo não encontrado na saída do pactl")
}

// parseWpctl entende "Volume: 0.42 [MUTED]" e variantes com vírgula.
func parseWpctl(out string) (int, bool, error) {
	m := wpctlRe.FindStringSubmatch(out)
	if len(m) != 2 {
		return 0, false, fmt.Errorf("volume não encontrado na saída do wpctl")
	}
	raw := strings.Replace(m[1], ",", ".", 1)
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false, err
	}
	level := int(math.Round(f * 100))
	if level < 0 {
		level = 0
	}
	if level > 100 {
		level = 100
	}
	muted := strings.Contains(strings.ToUpper(out), "[MUTED]")
	return level, muted, nil
}
