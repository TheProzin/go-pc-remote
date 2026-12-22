#!/usr/bin/env bash
# Gera pacotes distribuíveis para Linux: .deb e .AppImage
set -euo pipefail

APP_NAME="go-pc-remote"
BIN_NAME="go-pc-remote"
APP_ID="br.dev.go-pc-remote"
VERSION="${VERSION:-0.1.0}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DIST="$ROOT/dist"

ARCH_GO="$(go env GOARCH)"
ARCH_DEB="$(dpkg --print-architecture)"
case "$ARCH_GO" in
	amd64) APPIMAGE_ARCH="x86_64" ;;
	arm64) APPIMAGE_ARCH="aarch64" ;;
	*) APPIMAGE_ARCH="$ARCH_GO" ;;
esac

cd "$ROOT"
mkdir -p "$DIST"

echo "Compilando $APP_NAME $VERSION ($ARCH_GO)..."
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$DIST/$BIN_NAME" ./cmd/go-pc-remote

# Launcher usado tanto pelo .deb (em /usr/bin) quanto pelo AppImage (em usr/bin).
# Abre http://127.0.0.1:7090 (ou a porta do config) com o token do arquivo,
# para o navegador gravar o cookie de acesso.
write_launcher() {
	local dest="$1"
	cat > "$dest" <<'EOF'
#!/bin/sh
set -e
# O .desktop de autostart do XDG exporta GO_PC_REMOTE_AUTOSTART=1. No login,
# abrir a aba do navegador para cada app com autostart encheria a sessão de
# abas: nesse modo o launcher só sobe o servidor, em silêncio.
AUTOSTART="${GO_PC_REMOTE_AUTOSTART:-}"
HERE="$(dirname "$(readlink -f "$0")")"

if [ -x "$HERE/go-pc-remote" ]; then
	BIN="$HERE/go-pc-remote"
elif [ -x "$HERE/usr/bin/go-pc-remote" ]; then
	BIN="$HERE/usr/bin/go-pc-remote"
else
	BIN="/usr/bin/go-pc-remote"
fi

CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/go-pc-remote"
CONFIG="$CONFIG_DIR/config.json"
mkdir -p "$CONFIG_DIR"

WINDOW_TITLE="go-pc-remote"
BASE="http://127.0.0.1:7090"

read_base() {
	if [ ! -f "$CONFIG" ]; then
		return
	fi
	addr="$(sed -n 's/.*"addr"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$CONFIG" | head -n1)"
	[ -n "$addr" ] || return
	port="${addr##*:}"
	case "$port" in
	'' | *[!0-9]*) port=7090 ;;
	esac
	BASE="http://127.0.0.1:$port"
}

read_token() {
	[ -f "$CONFIG" ] || return
	sed -n 's/.*"token"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$CONFIG" | head -n1
}

focus_window() {
	[ -n "${DISPLAY:-}" ] || return 1
	if command -v xdotool >/dev/null 2>&1; then
		for id in $(xdotool search --onlyvisible --name "$WINDOW_TITLE" 2>/dev/null || true); do
			xdotool windowactivate --sync "$id" >/dev/null 2>&1 && return 0
		done
	fi
	if command -v wmctrl >/dev/null 2>&1; then
		wmctrl -a "$WINDOW_TITLE" >/dev/null 2>&1 && return 0
	fi
	return 1
}

open_tab() {
	# Em autostart não abre nada: cobre o open_now, o ramo de servidor já
	# rodando e o fallback sem curl.
	[ -z "$AUTOSTART" ] || return 0
	url="$1"
	if command -v xdg-open >/dev/null 2>&1; then
		xdg-open "$url" >/dev/null 2>&1 || true
	elif command -v gio >/dev/null 2>&1; then
		gio open "$url" >/dev/null 2>&1 || true
	fi
}

open_now() {
	read_base
	token="$(read_token || true)"
	if [ -n "${token:-}" ]; then
		open_tab "$BASE/?t=$token"
	else
		open_tab "$BASE/"
	fi
}

if command -v curl >/dev/null 2>&1; then
	read_base
	if curl -sf --max-time 2 "$BASE/api/health" >/dev/null 2>&1; then
		# Já existe uma instância: só abre ou foca, sem iniciar outro processo.
		# Em autostart apenas sai, sem roubar o foco no login.
		if [ -n "$AUTOSTART" ]; then
			exit 0
		fi
		if ! focus_window; then
			open_now
		fi
		exit 0
	fi

	# Servidor ainda não responde: sobe e abre a aba quando ele estiver pronto.
	(
		i=0
		while [ "$i" -lt 80 ]; do
			read_base
			if curl -sf --max-time 2 "$BASE/api/health" >/dev/null 2>&1; then
				open_now
				break
			fi
			i=$((i + 1))
			sleep 0.25
		done
	) &
else
	( sleep 2; open_now ) &
fi

exec "$BIN" serve -config "$CONFIG" "$@"
EOF
	chmod 755 "$dest"
}

compute_deps() {
	local pkgs
	pkgs="$(ldd "$DIST/$BIN_NAME" 2>/dev/null \
		| awk '{for(i=1;i<=NF;i++) if($i ~ /^\//) print $i}' \
		| while IFS= read -r lib; do
			real="$(readlink -f "$lib" 2>/dev/null || echo "$lib")"
			dpkg -S "$real" 2>/dev/null | head -1 | cut -d: -f1
		done | sort -u | paste -sd, -)"
	[ -n "$pkgs" ] || pkgs="libc6"
	echo "$pkgs"
}

build_deb() {
	local root="$DIST/.deb-root"
	rm -rf "$root"
	install -d -m 755 "$root/DEBIAN" \
		"$root/usr" \
		"$root/usr/bin" \
		"$root/usr/share" \
		"$root/usr/share/applications" \
		"$root/usr/share/icons" \
		"$root/usr/share/icons/hicolor" \
		"$root/usr/share/icons/hicolor/512x512" \
		"$root/usr/share/icons/hicolor/512x512/apps"

	install -m 755 "$DIST/$BIN_NAME" "$root/usr/bin/$BIN_NAME"
	write_launcher "$root/usr/bin/${BIN_NAME}-app"
	install -m 644 "$ROOT/assets/icon.png" "$root/usr/share/icons/hicolor/512x512/apps/$APP_ID.png"

	cat > "$root/usr/share/applications/$APP_ID.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=$APP_NAME
Comment=Remote control of this PC from the phone
Comment[pt_BR]=Controle remoto do PC pelo celular
Exec=/usr/bin/${BIN_NAME}-app
Icon=$APP_ID
Terminal=false
Categories=Utility;Network;
Keywords=remote;media;mpris;volume;pwa;phone;
StartupWMClass=$BIN_NAME
EOF

	local size deps
	size="$(du -sk "$root/usr" | cut -f1)"
	deps="$(compute_deps)"

	cat > "$root/DEBIAN/control" <<EOF
Package: $BIN_NAME
Version: $VERSION
Section: utils
Priority: optional
Architecture: $ARCH_DEB
Installed-Size: $size
Maintainer: go-pc-remote <noreply@localhost>
Depends: $deps
Recommends: pulseaudio-utils | pipewire-bin
Description: Controle remoto do PC pelo celular
 Binario unico que serve uma PWA na LAN, controla players MPRIS via D-Bus
 e ajusta o volume do sistema com pactl/wpctl. A autenticacao e por token.
EOF

	cat > "$root/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
	update-desktop-database -q /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
	gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
exit 0
EOF

	cat > "$root/DEBIAN/postrm" <<'EOF'
#!/bin/sh
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
	update-desktop-database -q /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
	gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
exit 0
EOF

	chmod 644 "$root/usr/share/applications/$APP_ID.desktop" "$root/DEBIAN/control"
	chmod 755 "$root/DEBIAN/postinst" "$root/DEBIAN/postrm"
	(cd "$root" && find usr -type f -print0 | sort -z | xargs -0 md5sum > DEBIAN/md5sums)
	chmod 644 "$root/DEBIAN/md5sums"

	dpkg-deb --root-owner-group --build "$root" "$DIST/${BIN_NAME}_${VERSION}_${ARCH_DEB}.deb" >/dev/null
	echo "DEB:     $DIST/${BIN_NAME}_${VERSION}_${ARCH_DEB}.deb"
}

build_appimage() {
	local appdir="$DIST/$APP_NAME.AppDir"
	rm -rf "$appdir"
	mkdir -p "$appdir/usr/bin" \
		"$appdir/usr/share/applications" \
		"$appdir/usr/share/icons/hicolor/512x512/apps"

	install -m 755 "$DIST/$BIN_NAME" "$appdir/usr/bin/$BIN_NAME"
	write_launcher "$appdir/usr/bin/${BIN_NAME}-app"
	install -m 644 "$ROOT/assets/icon.png" "$appdir/usr/share/icons/hicolor/512x512/apps/$BIN_NAME.png"
	install -m 644 "$ROOT/assets/icon.png" "$appdir/$BIN_NAME.png"
	ln -sf "$BIN_NAME.png" "$appdir/.DirIcon"

	cat > "$appdir/$BIN_NAME.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=$APP_NAME
Comment=Remote control of this PC from the phone
Comment[pt_BR]=Controle remoto do PC pelo celular
Exec=${BIN_NAME}-app
Icon=$BIN_NAME
Terminal=false
Categories=Utility;Network;
Keywords=remote;media;mpris;volume;pwa;phone;
StartupWMClass=$BIN_NAME
EOF
	cp "$appdir/$BIN_NAME.desktop" "$appdir/usr/share/applications/$APP_ID.desktop"

	cat > "$appdir/AppRun" <<EOF
#!/bin/sh
HERE="\$(dirname "\$(readlink -f "\$0")")"
exec "\$HERE/usr/bin/${BIN_NAME}-app" "\$@"
EOF
	chmod +x "$appdir/AppRun"

	local tool="$HOME/.cache/appimagetool/appimagetool-${APPIMAGE_ARCH}.AppImage"
	if [ ! -x "$tool" ]; then
		mkdir -p "$(dirname "$tool")"
		echo "Baixando appimagetool..."
		curl -fL -o "$tool" \
			"https://github.com/AppImage/AppImageKit/releases/download/continuous/appimagetool-${APPIMAGE_ARCH}.AppImage"
		chmod +x "$tool"
	fi

	APPIMAGE_EXTRACT_AND_RUN=1 ARCH="$APPIMAGE_ARCH" "$tool" "$appdir" \
		"$DIST/${BIN_NAME}-${VERSION}-${ARCH_GO}.AppImage" >/dev/null
	echo "AppImage: $DIST/${BIN_NAME}-${VERSION}-${ARCH_GO}.AppImage"
}

case "${1:-all}" in
	deb)
		build_deb
		;;
	appimage)
		build_appimage
		;;
	all | "")
		build_deb
		build_appimage
		;;
	*)
		echo "uso: $0 [deb|appimage|all]" >&2
		exit 2
		;;
esac

rm -rf "$DIST/.deb-root" "$DIST/$APP_NAME.AppDir" "$DIST/$BIN_NAME"

echo "Concluído. Pacotes em: $DIST"
