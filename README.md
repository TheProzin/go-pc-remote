# go-pc-remote

<p align="center">
  <img src="assets/icon.png" width="180" alt="Gopher controlando o PC pelo celular">
</p>

Controlador remoto do PC pelo celular. **Um único binário** roda na sessão X11
do usuário, mostra um ícone na bandeja e serve uma **PWA instalável** em
`http://IP_DA_LAN:7090` — com mídia dos players MPRIS, volume e mute do
sistema, além do toggle de autostart.

O escopo da v1 é intencionalmente pequeno: **não** há fullscreen, teclado,
mouse ou `xdotool`. Só mídia, volume/mute, autostart, bandeja e a PWA.

## Como funciona

```
Celular (PWA standalone)
        │  HTTP + SSE na LAN, autenticado por token
        ▼
  go-pc-remote serve
        ├── D-Bus de sessão (MPRIS: Vivaldi, Firefox, Spotify, VLC, …)
        ├── pactl (fallback wpctl) para volume/mute
        ├── ícone StatusNotifierItem na bandeja
        └── PWA embutida com go:embed
```

Não usa `playerctl`: o cliente MPRIS fala direto com
`org.mpris.MediaPlayer2.*` via `github.com/godbus/dbus/v5`. O estado fica em
cache, é invalidado por `PropertiesChanged`/`NameOwnerChanged`/`Seeked` e
enquanto houver clientes SSE o servidor revalida a posição a cada 2 segundos
(sem conexões SSE o polling fica desligado para não executar `pactl`/D-Bus à
toa). A PWA recebe as mudanças por Server-Sent Events e cai para polling de 3 s
se a conexão SSE cair. O stream manda `retry: 2000`, um evento `ping` a cada
10 s (que também detecta socket meio-morto) e, ao voltar para a aba, a PWA
reconecta na hora em vez de esperar o backoff.

## Rodando

```bash
cd /var/www/html/go-pc-remote
make build
./bin/go-pc-remote serve
```

No primeiro uso é criado `~/.config/go-pc-remote/config.json`:

```json
{
  "addr": "0.0.0.0:7090",
  "token": "<32 caracteres hexadecimais gerados com crypto/rand>"
}
```

O token é gerado uma única vez e persistido, para o atalho do celular
continuar válido depois de reiniciar. O arquivo é gravado com permissão `0600` —
ele é uma credencial.

Flags do `serve` (maior precedência; ver [Configuração](#configuração)):

| flag       | padrão                              | descrição                                  |
|------------|-------------------------------------|--------------------------------------------|
| `-config`  | `~/.config/go-pc-remote/config.json`| arquivo de configuração                    |
| `-addr`    | valor de `addr` (`0.0.0.0:7090`)    | endereço HTTP (vence `PCR_ADDR` e o config) |
| `-tray`    | `true`                              | ícone na bandeja (`-tray=false` desliga; vence `PCR_TRAY`) |

O bind padrão em `0.0.0.0` é proposital: o app existe para ser acessado pelo
celular. **Use somente em LAN confiável ou Tailscale/WireGuard.** Não exponha
a porta 7090 na internet. A proteção é por token de 128 bits (query, cookie
`HttpOnly` e `localStorage`), não por TLS.

### Acesso pelo celular

1. No computador, clique no ícone da bandeja → **Parear celular (QR)**. O
   navegador abre a página `/qr` com um QR code grande e o link copiável.
2. Aponte a câmera do celular para o QR e abra o link (ou use **Copiar link**).
3. `GET /?t=<token>` serve a PWA **direto (HTTP 200)**, sem redirect. O `app.js`
   guarda o token em `localStorage` (`pcr_token`), tira o `t` da barra de
   endereço e usa `?t=` em todas as chamadas `/api/*`. O celular entra mesmo se
   o navegador não honrar o cookie. O servidor ainda grava o cookie `pcrt`
   (HttpOnly, SameSite=Lax, Path=/, 1 ano) como conveniência.
4. No navegador do celular, use **Adicionar à tela inicial** para instalar a PWA.

A página `/qr` e o PNG `/api/qr` exigem token/cookie, como o resto do app. O
conteúdo do QR é `PhoneBase + "/?t=" + token`, onde `PhoneBase` vem de
`PCR_PHONE_BASE` quando definido; sem ele, é o IPv4 da LAN detectado pelo
servidor. Sem token, `/api/*` e `/qr` respondem `401` e a página
`/` mostra instruções em vez da interface. O token é comparado com
`subtle.ConstantTimeCompare` e nunca é gravado em log.

## Configuração

A configuração vem de camadas, da maior para a menor prioridade:

| precedência | origem |
|-------------|--------|
| 1 | flags de linha de comando (`-addr`, `-config`, `-tray`) |
| 2 | variáveis de ambiente do processo |
| 3 | arquivo `.env` |
| 4 | `~/.config/go-pc-remote/config.json` (ou `$XDG_CONFIG_HOME/go-pc-remote/config.json`) |
| 5 | defaults (`0.0.0.0:7090`, bandeja ligada) |

As variáveis aceitas têm todas o prefixo `PCR_`:

| variável | efeito |
|----------|--------|
| `PCR_ADDR` | substitui o `addr` do config (ex.: `0.0.0.0:7090`) |
| `PCR_TOKEN` | substitui o token (útil em container); se ausente ou vazio, mantém o do config |
| `PCR_PHONE_BASE` | URL que o celular abre, usada no QR (ex.: `http://fabio-pc.local:7090`, `https://host.tailnet.ts.net`). Sem barra no final; vazio detecta o IP da LAN |
| `PCR_TRAY` | `true`/`false` liga/desliga a bandeja |
| `PCR_ENV_FILE` | caminho de um `.env` específico |

O `.env` é procurado, na ordem, no primeiro caminho que existir:

1. `$PCR_ENV_FILE`
2. `./.env`
3. `${XDG_CONFIG_HOME:-~/.config}/go-pc-remote/.env`

O formato é `CHAVE=VALOR`, uma por linha. Linhas em branco e comentários `#`
são ignorados; aceita `export ` antes da chave; remove aspas simples ou duplas
em volta do valor; não faz interpolação de variáveis; e ignora linhas
malformadas (sem `=`) sem falhar. Só chaves `PCR_` são aplicadas, e variáveis já
presentes no ambiente do processo nunca são sobrescritas — por isso
`PCR_TOKEN=... ./bin/go-pc-remote serve` vence o arquivo. Arquivo ausente é
silêncio; erros de leitura viram um aviso no log. O boot registra apenas
`config: .env carregado (<caminho>) — N variáveis`, nunca os valores.

Há um exemplo comentado em [`.env.example`](.env.example). Um `.env` mínimo:

```dotenv
PCR_ADDR=0.0.0.0:7090
PCR_PHONE_BASE=http://192.0.2.50:7090
PCR_TRAY=false
```

Como o app não abre TLS nem muda o endereço do QR sozinho, `PCR_PHONE_BASE` é o
jeito de apontar o celular para um hostname `.local` ou para um nó
Tailscale/WireGuard mesmo quando o bind e a porta vistos pelo PC são outros.

## Segurança

- **Auth**: `?t=<token>`, cookie `pcrt` ou `Authorization: Bearer <token>`.
  `GET /?t=<token>` válido serve o `index.html` com HTTP 200 e grava o cookie
  Lax; `GET /qr?t=<token>` válido serve a página de pareamento e grava o cookie;
  inválido → `401`.
- **Anti-DNS-rebinding**: o `Host` precisa ser `localhost`, `127.0.0.1`,
  `[::1]`, o hostname da máquina ou um IP local das interfaces; caso contrário
  → `403`.
- **Origin**: se vier, o host do `Origin` tem de bater com o `Host` → senão `403`.
- **Sem CORS permissivo**. Mutações só por `POST` com
  `Content-Type: application/json` (senão `415`).
- `GET /api/health` é público, sem dados sensíveis, e serve ao launcher.
- A PWA, os ícones estáticos e `/favicon.ico` são públicos (não carregam dados);
  o `index.html`, a página `/qr` e a imagem `/api/qr` só são servidos com
  token/cookie válido. Os ícones do shell usam `?v=` para invalidar o cache do
  service worker quando os bytes mudam.
- O conteúdo do QR (que inclui o token) não é logado; a resposta `/api/qr` usa
  `Cache-Control: no-store` e `X-Content-Type-Options: nosniff`.
- Rejeições `401` geram uma linha curta de diagnóstico (método, rota, Host e
  presença de query/cookie/bearer), sem o valor do token.

## API

A PWA usa `?t=<token>` em todas as chamadas `/api/*` (token guardado em
`localStorage`), então a API funciona mesmo quando o navegador não envia o
cookie. O cookie `pcrt` e o header `Authorization: Bearer` continuam aceitos.

| método | rota                          | descrição |
|--------|-------------------------------|-----------|
| GET    | `/api/health`                 | `{"ok":true,"app":"go-pc-remote","version":...}` (sem auth) |
| GET    | `/qr`                         | página de pareamento com QR, link copiável e instruções (exige token/cookie) |
| GET    | `/favicon.ico`                | ícone 192×192 em PNG (sem auth; `Cache-Control: public, max-age=86400`) |
| GET    | `/api/qr`                     | PNG 512×512 do link do celular (exige token/cookie) |
| GET    | `/api/state`                  | versão, capabilities, volume e players |
| GET    | `/api/events`                 | `text/event-stream`, evento `state` com o mesmo JSON |
| POST   | `/api/players/{id}/action`    | `{"action":"play\|pause\|playpause\|stop\|next\|prev\|seek\|setpos","offsetMs":-10000,"positionMs":12345}` |
| GET    | `/api/art/{id}`               | capa da faixa (proxy `file://`, `http(s)://` ou `data:`) |
| POST   | `/api/volume`                 | `{"level":42}` (clampado em 0..100) |
| POST   | `/api/mute`                   | `{"muted":true}` ou `{"toggle":true}` |
| GET    | `/api/autostart`              | `{"enabled":false,"available":true,"path":"~/.config/autostart/go-pc-remote.desktop","exec":"/caminho/real"}` |
| POST   | `/api/autostart`              | `{"enabled":true}` ou `{"enabled":false}`; devolve o estado atualizado |

Exemplo de `/api/state`:

```json
{
  "version": "0.1.0",
  "capabilities": { "media": true, "volume": true },
  "volume": { "level": 45, "muted": false },
  "players": [
    {
      "id": "vivaldi.instance2510",
      "name": "org.mpris.MediaPlayer2.vivaldi.instance2510",
      "identity": "Vivaldi",
      "status": "Playing",
      "canPlay": true,
      "canPause": true,
      "canNext": true,
      "canPrev": true,
      "canSeek": true,
      "track": {
        "title": "Faixa",
        "artist": "Artista",
        "album": "Álbum",
        "lengthMs": 215500,
        "positionMs": 41200,
        "artUrl": "file:///..."
      }
    }
  ]
}
```

`Position` e `mpris:length` chegam em microssegundos do MPRIS e são expostos em
**milissegundos** no JSON. Se `pactl`/`wpctl` não existirem,
`capabilities.volume` é `false` e a UI esconde o bloco de volume. Erros de
D-Bus (player sumiu, `NoReply`) viram `404`/`409` com `{"error":"..."}` e não
derrubam o servidor. O ID do player é o nome do barramento sem o prefixo,
sanitizado para uso em path; `org.mpris.MediaPlayer2.<id>` é reconstruído na
hora de cada ação.

### Volume

`pactl get-sink-volume @DEFAULT_SINK@` + `get-sink-mute`, com
`set-sink-volume`/`set-sink-mute`. Se o `pactl` falhar, o fallback é
`wpctl get-volume @DEFAULT_AUDIO_SINK@` / `set-volume` / `set-mute`. A leitura
aceita saída localizada (`Mute: no`, `Mute: não`, `Volume: 0.42 [MUTED]`).

### Autostart

O cartão **Configurações** da PWA controla o arquivo
`${XDG_CONFIG_HOME:-$HOME/.config}/autostart/go-pc-remote.desktop`. É um
ajuste de desktop: em telas com menos de 860px ou ponteiro grosso (toque) o
cartão fica oculto pelo CSS e o app nem consulta `/api/autostart`. O arquivo
gerado é:

```ini
[Desktop Entry]
Type=Application
Name=go-pc-remote
Comment=Controle remoto do PC pelo celular
Exec=env GO_PC_REMOTE_AUTOSTART=1 /caminho/absoluto/go-pc-remote
Terminal=false
X-GNOME-Autostart-enabled=true
X-GNOME-Autostart-Delay=3
```

Iniciado pelo sistema, o launcher `go-pc-remote-app` não abre a aba do
navegador: a variável `GO_PC_REMOTE_AUTOSTART=1` faz o script só subir o
servidor (e sair se já houver instância), evitando várias abas no login.

O `Exec=` usa `$APPIMAGE` quando a variável existe (caminho estável do
AppImage integrado); senão usa `os.Executable()` com symlinks resolvidos. Se o
caminho final estiver numa montagem temporária (`/tmp/.mount_*` ou
`/tmp/appimage_extracted_*`), a API responde `available:false` com erro e não
grava um atalho que quebraria no próximo login. Habilitar cria o diretório e
grava com `0644` sem reescrever conteúdo idêntico; desabilitar remove o
arquivo, e a ausência dele não é erro. `enabled` só é verdadeiro quando o
arquivo existe e o `Exec=` aponta para o binário atual. Um arquivo no formato
antigo (sem a variável) continua contando como habilitado e é migrado para o
formato novo na primeira consulta de status.

## Bandeja

O `serve` publica um StatusNotifierItem (D-Bus) com o menu:

- **Abrir no navegador** — abre/foca `http://127.0.0.1:7090/?t=<token>`.
- **Parear celular (QR)** — abre/foca
  `http://127.0.0.1:7090/qr?t=<token>`, uma página com QR code grande, link
  copiável e instruções para instalar a PWA no celular.
- **Fechar go-pc-remote** — encerra na hora (as conexões SSE são fechadas com
  `httpSrv.Close()`).

Se a porta já estiver em uso, o `serve` apenas avisa que o app já está rodando e
sai, sem derrubar a instância viva.

## Mock de player MPRIS

Para testar sem mexer no player real do usuário:

```bash
./bin/go-pc-remote mock &
./bin/go-pc-remote serve -addr 127.0.0.1:7091 -tray=false &
```

O mock registra `org.mpris.MediaPlayer2.mock` e implementa
`org.mpris.MediaPlayer2.Player` de verdade: `Play`, `Pause`, `PlayPause`,
`Stop`, `Next`, `Previous`, `Seek`, `SetPosition`, `Position` que avança,
metadados e `PropertiesChanged`/`Seeked`. Use `-nome outro` para trocar o nome.

> **Atenção nos testes**: nunca dispare ações no player real (por exemplo
> `org.mpris.MediaPlayer2.vivaldi`) — isso pausaria o áudio do usuário. Listar e
> ler o estado é seguro.

## Testes

```bash
go build ./...
go vet ./...
go test ./...
```

Cobrem o parse de `pactl`/`wpctl`, a conversão de Metadata (µs → ms, artist
string → `[]string`, `trackid`), a sanitização do ID de player, o middleware
de auth (sem token, token correto por query/Bearer/cookie, Host estranho,
Origin cruzado, Content-Type de POST, index sem cookie, `/?t=` servindo a PWA
direto com 200, cookie Lax, página `/qr` com QR/ícone e `/favicon.ico` público
em PNG), o carregador de `.env` (comentários, `export`, aspas, chave fora do
prefixo, ambiente já definido e arquivo ausente) e a precedência flag > ambiente
> `.env` > `config.json`. O autostart é coberto por GET inicial, criação com
`0644`, idempotência de mtime, remoção idempotente, `$APPIMAGE`, recusa de
caminho efêmero e `Exec=` apontando para outro binário.

## Pacotes (.deb + AppImage)

```bash
make package    # .deb + AppImage
make deb        # apenas o .deb
make appimage   # apenas o AppImage
```

Os artefatos ficam em `dist/`. A versão vem de `VERSION` (padrão `0.1.0`):
`make package VERSION=0.2.0`.

O AppImage baixa o `appimagetool` na primeira vez (fica em
`~/.cache/appimagetool/`). O `.deb` depende de `dpkg-deb`. O launcher dos dois
pacotes:

1. lê a porta e o token de `~/.config/go-pc-remote/config.json`;
2. se `curl -sf http://127.0.0.1:PORT/api/health` responde, só foca/abre a aba;
3. senão inicia o binário e espera o health responder para abrir
   `http://127.0.0.1:PORT/?t=<token>`.

A configuração fica em `~/.config/go-pc-remote/config.json`. O app não cria
banco nem biblioteca.

## Estrutura

```
cmd/go-pc-remote/main.go     subcomandos serve/mock/version, tray, shutdown
internal/config/             config JSON XDG + token + IP da LAN
internal/envfile/            carregador de .env (somente chaves PCR_)
internal/autostart/          atalho XDG autostart (GET/POST da PWA)
internal/tray/               StatusNotifierItem (copiado do go-music-player)
internal/mpris/              cliente MPRIS via godbus
internal/system/             volume/mute com pactl e fallback wpctl
internal/server/             HTTP, auth, SSE, proxy de capa
internal/server/web/         PWA (HTML/CSS/JS puro, manifest, service worker)
internal/mock/               player MPRIS falso para testes
assets/icon.png              ícone dos pacotes
package.sh / Makefile        .deb e AppImage
```

## Limitações conhecidas

- Sem TLS: use LAN/Tailscale. O token protege o acesso, mas o tráfego não é
  criptografado.
- MPRIS depende do D-Bus de sessão e de uma sessão gráfica para a bandeja.
- A capa é limitada a 8 MiB e a URLs `http(s)` têm timeout de 5 s; o cache em
  memória dura 1 hora por player+URL.
- Sem fullscreen, teclado, mouse ou atalhos globais nesta versão.
