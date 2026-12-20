// go-pc-remote é um controlador remoto do PC pelo celular.
//
// Um único binário serve uma PWA, controla players MPRIS via D-Bus, ajusta o
// volume do sistema e mostra um ícone na bandeja.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"go-pc-remote/internal/config"
	"go-pc-remote/internal/mock"
	"go-pc-remote/internal/mpris"
	"go-pc-remote/internal/server"
	"go-pc-remote/internal/system"
	"go-pc-remote/internal/tray"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		cmdServe(os.Args[2:])
	case "mock":
		cmdMock(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Println("go-pc-remote " + version)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "comando desconhecido: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Print(`go-pc-remote — controle remoto do PC pelo celular

Uso:
  go-pc-remote serve [-config CAMINHO] [-addr ENDEREÇO] [-tray=false]
  go-pc-remote mock  [-nome mock]
  go-pc-remote version

O serve lê ~/.config/go-pc-remote/config.json (criado com um token aleatório
no primeiro uso) e escuta em 0.0.0.0:7090 por padrão. A PWA fica disponível
para a LAN em http://IP_DA_MAQUINA:7090/?t=<token>.

O mock exporta um player MPRIS falso no D-Bus de sessão, útil para testes sem
interferir no player real.
`)
}

func cmdServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	configPath := fs.String("config", config.DefaultPath(), "arquivo de configuração JSON")
	addr := fs.String("addr", "", "endereço HTTP (sobrepõe config)")
	useTray := fs.Bool("tray", true, "ícone na bandeja do sistema (use -tray=false para desligar)")
	_ = fs.Parse(args)

	cfg, err := config.LoadOrCreate(*configPath)
	if err != nil {
		log.Fatalf("configuração: %v", err)
	}
	addrValue := cfg.Addr
	if *addr != "" {
		addrValue = *addr
	}

	media, err := mpris.NewClient()
	if err != nil {
		log.Printf("controle de mídia indisponível: %v", err)
		media = nil
	} else {
		defer media.Close()
	}
	volume := system.NewVolume()
	if !volume.Available() {
		log.Printf("controle de volume indisponível (instale pactl ou wpctl)")
	}

	srv := server.New(server.Options{
		Version:   version,
		Token:     cfg.Token,
		Media:     media,
		Volume:    volume,
		PhoneBase: config.DisplayBase(addrValue),
	})
	httpSrv := &http.Server{
		Addr:              addrValue,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Instância única: se a porta já está ocupada, não derruba o processo que
	// está rodando nem tenta abrir outra.
	ln, err := net.Listen("tcp", addrValue)
	if err != nil {
		if isAddrInUse(err) {
			log.Printf("go-pc-remote já está rodando em %s — nada a fazer", config.LocalBase(addrValue))
			return
		}
		log.Fatalf("servidor: %v", err)
	}

	srv.Start()
	defer srv.Close()

	go func() {
		log.Printf("go-pc-remote %s ouvindo em %s", version, config.LocalBase(addrValue))
		log.Printf("celular: %s (QR no menu da bandeja)", config.DisplayBase(addrValue))
		log.Printf("configuração: %s", *configPath)
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("servidor: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	quitCh := make(chan struct{})
	var quitOnce sync.Once
	quit := func() { quitOnce.Do(func() { close(quitCh) }) }

	localURL := config.LocalBase(addrValue)
	phoneURL := config.DisplayBase(addrValue)
	localLink := localURL + "/?t=" + cfg.Token
	qrLink := localURL + "/qr?t=" + cfg.Token

	if *useTray {
		tr, err := tray.Start(tray.Options{
			ID:      "go-pc-remote",
			Title:   "go-pc-remote",
			Tooltip: "Controle remoto — " + phoneURL,
			Menu: []tray.MenuItem{
				{ID: 1, Label: "Abrir no navegador"},
				{ID: 2, Label: "Parear celular (QR)"},
				{ID: 3, Separator: true},
				{ID: 4, Label: "Fechar go-pc-remote"},
			},
			OnActivate: func() { focusOrOpen("go-pc-remote", localLink) },
			OnClick: func(id int32) {
				switch id {
				case 1:
					focusOrOpen("go-pc-remote", localLink)
				case 2:
					focusOrOpen("Parear celular", qrLink)
				case 4:
					log.Println("fechando pelo ícone da bandeja")
					quit()
				}
			},
		})
		if err != nil {
			log.Printf("bandeja: %v (use -tray=false para silenciar)", err)
		} else {
			defer tr.Stop()
		}
	}

	select {
	case <-stop:
	case <-quitCh:
	}

	// Fecha na hora: um Shutdown gracioso ficaria esperando as conexões SSE
	// abertas pelo celular e o "Fechar" da bandeja pareceria travado.
	_ = httpSrv.Close()
	log.Println("encerrado")
}

func cmdMock(args []string) {
	fs := flag.NewFlagSet("mock", flag.ExitOnError)
	name := "mock"
	fs.StringVar(&name, "nome", "mock", "nome do player MPRIS de teste")
	fs.StringVar(&name, "name", "mock", "alias de -nome")
	_ = fs.Parse(args)

	if err := mock.Run(name); err != nil {
		log.Fatalf("mock: %v", err)
	}
}

// focusOrOpen tenta trazer a janela cujo título contém title para frente; se
// não achar, abre o link (com token) no navegador padrão.
func focusOrOpen(title, link string) {
	if tray.FocusWindow(title) {
		return
	}
	if err := tray.OpenURL(link); err != nil {
		log.Printf("não foi possível abrir o navegador: %v", err)
	}
}

func isAddrInUse(err error) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "address already in use")
}
