package config

import (
	"net"
	"os"
	"strings"
)

// LANIP devolve o primeiro IPv4 de uma interface ativa, não-loopback e que não
// pareça um túnel/bridge de contêiner. Se não houver nenhum, devolve "".
func LANIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		if strings.HasPrefix(name, "docker") ||
			strings.HasPrefix(name, "br-") ||
			strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "virbr") ||
			strings.HasPrefix(name, "podman") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if strings.HasPrefix(ip.String(), "172.17.") {
				continue
			}
			return ip.String()
		}
	}
	return ""
}

// IsLocalIP informa se o IP pertence a alguma interface local (incluindo
// loopback e bridges, porque a checagem de Host não deve depender de qual
// interface o usuário usa).
func IsLocalIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		if ipnet.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// Hostname devolve o nome da máquina, sem o domínio quando houver.
func Hostname() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}

// DisplayBase monta a URL que o celular deve abrir. Um bind em 0.0.0.0 ou ::
// vira o IPv4 da LAN; se não houver LAN, cai em 127.0.0.1.
func DisplayBase(addr string) string {
	host, port := splitAddr(addr)
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = LANIP()
		if host == "" {
			host = "127.0.0.1"
		}
	}
	return "http://" + net.JoinHostPort(host, port)
}

// LocalBase monta a URL para abrir no próprio computador. Nesse caso 0.0.0.0
// vira 127.0.0.1.
func LocalBase(addr string) string {
	host, port := splitAddr(addr)
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func splitAddr(addr string) (host, port string) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		// Sem porta explícita: usa o endereço inteiro como host e a porta padrão.
		host = strings.Trim(addr, "[]")
		port = "7090"
	}
	if port == "" {
		port = "7090"
	}
	return host, port
}
