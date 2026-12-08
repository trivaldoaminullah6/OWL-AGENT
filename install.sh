#!/bin/sh
set -eu

REPO="trivaldoaminullah6/OWL-AGENT"
BIN_NAME="owl"
INSTALL_DIR="${HOME}/.local/bin"
VERSION=""
MODIFY_PATH=1
WITH_DEPS=0
FROM_SOURCE=0
UNINSTALL=0
PURGE=0
MARKER_START="# >>> owl installer >>>"
MARKER_END="# <<< owl installer <<<"
TMP_DIR=""

cleanup() {
	if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
		rm -rf "$TMP_DIR"
	fi
}
trap cleanup EXIT INT TERM

log() {
	printf '%s\n' "$*"
}

warn() {
	printf 'warning: %s\n' "$*" >&2
}

die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

usage() {
	cat <<'EOF'
OWL-AGENT Installer (POSIX sh)

Usage:
  install.sh [options]

Options:
  --version <tag>     Install a specific release tag (e.g. v0.1.0). Default: latest
  --dir <path>        Target directory for the owl binary (default: ~/.local/bin)
  --no-modify-path    Do not modify shell rc files
  --with-deps         Install Linux clipboard tool (wl-clipboard/xclip) via package manager (requires TTY & sudo)
  --from-source       Build from source tarball using Go (skips release checksum verification)
  --uninstall         Remove owl binary and installer PATH block (keeps ~/.config/owl)
  --purge             With --uninstall, also remove ~/.config/owl
  -h, --help          Show this help message
EOF
}

while [ "$#" -gt 0 ]; do
	case "$1" in
		--version)
			[ "$#" -ge 2 ] || die "--version requires an argument"
			VERSION="$2"
			shift 2
			;;
		--version=*)
			VERSION="${1#--version=}"
			shift
			;;
		--dir)
			[ "$#" -ge 2 ] || die "--dir requires an argument"
			INSTALL_DIR="$2"
			shift 2
			;;
		--dir=*)
			INSTALL_DIR="${1#--dir=}"
			shift
			;;
		--no-modify-path)
			MODIFY_PATH=0
			shift
			;;
		--with-deps)
			WITH_DEPS=1
			shift
			;;
		--from-source)
			FROM_SOURCE=1
			shift
			;;
		--uninstall)
			UNINSTALL=1
			shift
			;;
		--purge)
			PURGE=1
			shift
			;;
		-h|--help)
			usage
			exit 0
			;;
		*)
			die "unknown option: $1 (use --help)"
			;;
	esac
done

detect_os() {
	uname_s="$(uname -s 2>/dev/null || true)"
	case "$uname_s" in
		Linux) printf 'linux' ;;
		Darwin) printf 'darwin' ;;
		*) die "unsupported OS: ${uname_s:-unknown} (Linux/WSL2 and macOS only)" ;;
	esac
}

detect_arch() {
	uname_m="$(uname -m 2>/dev/null || true)"
	case "$uname_m" in
		x86_64|amd64) printf 'amd64' ;;
		aarch64|arm64) printf 'arm64' ;;
		*) die "unsupported architecture: ${uname_m:-unknown} (amd64 and arm64 only)" ;;
	esac
}

fetch_file() {
	url="$1"
	out="$2"
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$url" -o "$out"
		return 0
	fi
	if command -v wget >/dev/null 2>&1; then
		wget -qO "$out" "$url"
		return 0
	fi
	die "neither curl nor wget is installed"
}

compute_sha256() {
	file="$1"
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$file" | awk '{print $1}'
		return 0
	fi
	if command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$file" | awk '{print $1}'
		return 0
	fi
	die "SHA256 verification tool missing (need sha256sum or shasum); aborting"
}

verify_checksum() {
	archive_path="$1"
	archive_name="$2"
	checksums_file="$3"

	expected="$(awk -v target="$archive_name" '{
		name = $2
		sub(/^\*/, "", name)
		sub(/^\.\//, "", name)
		if (name == target) { print $1; exit }
	}' "$checksums_file")"

	[ -n "$expected" ] || die "checksum entry for ${archive_name} not found in checksums.txt"
	actual="$(compute_sha256 "$archive_path")"
	[ "$actual" = "$expected" ] || die "SHA256 mismatch for ${archive_name} (expected ${expected}, got ${actual})"
}

atomic_install_bin() {
	src="$1"
	dst_dir="$2"
	mkdir -p "$dst_dir"
	tmp_bin="${dst_dir}/.${BIN_NAME}.tmp.$$"
	cp "$src" "$tmp_bin"
	chmod 755 "$tmp_bin"
	mv -f "$tmp_bin" "${dst_dir}/${BIN_NAME}"
}

detect_rc_files() {
	os_name="$1"
	shell_name="$(basename "${SHELL:-sh}")"
	case "$shell_name" in
		bash)
			if [ "$os_name" = "darwin" ]; then
				printf '%s\n' "${HOME}/.bashrc" "${HOME}/.bash_profile"
			else
				printf '%s\n' "${HOME}/.bashrc"
			fi
			;;
		zsh)
			printf '%s\n' "${HOME}/.zshrc"
			;;
		fish)
			printf '%s\n' "${HOME}/.config/fish/conf.d/owl.fish"
			;;
		*)
			printf '%s\n' "${HOME}/.profile"
			;;
	esac
}

ensure_path_in_rc() {
	os_name="$1"
	dir="$2"

	if [ "$MODIFY_PATH" -eq 0 ]; then
		return 0
	fi

	case ":${PATH:-}:" in
		*":${dir}:"*)
			return 0
			;;
	esac

	shell_name="$(basename "${SHELL:-sh}")"
	rc_list="$(detect_rc_files "$os_name")"
	updated_rc=""

	for rc in $rc_list; do
		if [ -f "$rc" ] && grep -F "$MARKER_START" "$rc" >/dev/null 2>&1; then
			continue
		fi
		mkdir -p "$(dirname "$rc")"
		if [ "$shell_name" = "fish" ]; then
			{
				printf '\n%s\n' "$MARKER_START"
				printf 'if not contains "%s" $PATH\n' "$dir"
				printf '    set -gx PATH "%s" $PATH\n' "$dir"
				printf 'end\n'
				printf '%s\n' "$MARKER_END"
			} >> "$rc"
		else
			{
				printf '\n%s\n' "$MARKER_START"
				printf 'case ":$PATH:" in\n'
				printf '  *":%s:"*) ;;\n' "$dir"
				printf '  *) export PATH="%s:$PATH" ;;\n' "$dir"
				printf 'esac\n'
				printf '%s\n' "$MARKER_END"
			} >> "$rc"
		fi
		if [ -n "$updated_rc" ]; then
			updated_rc="${updated_rc}, ${rc}"
		else
			updated_rc="$rc"
		fi
	done

	if [ -n "$updated_rc" ]; then
		log "Added ${dir} to PATH in ${updated_rc}"
		log "Run: . \"${updated_rc}\" (or open a new terminal)"
	fi
}

strip_marker_block() {
	rc="$1"
	[ -f "$rc" ] || return 0
	if ! grep -F "$MARKER_START" "$rc" >/dev/null 2>&1; then
		return 0
	fi
	rc_tmp="${rc}.owl-uninstall.$$"
	awk -v start="$MARKER_START" -v end="$MARKER_END" '
		$0 == start { skip = 1; next }
		$0 == end { skip = 0; next }
		!skip { print }
	' "$rc" > "$rc_tmp"
	mv -f "$rc_tmp" "$rc"
	log "Removed PATH block from ${rc}"
}

run_uninstall() {
	bin_target="${INSTALL_DIR}/${BIN_NAME}"
	if [ -e "$bin_target" ]; then
		rm -f "$bin_target"
		log "Removed ${bin_target}"
	else
		log "Binary not found at ${bin_target}"
	fi

	for rc in "${HOME}/.bashrc" "${HOME}/.bash_profile" "${HOME}/.zshrc" "${HOME}/.profile" "${HOME}/.config/fish/conf.d/owl.fish"; do
		strip_marker_block "$rc"
	done

	if [ "$PURGE" -eq 1 ]; then
		cfg_dir="${HOME}/.config/owl"
		if [ -d "$cfg_dir" ]; then
			rm -rf "$cfg_dir"
			log "Purged ${cfg_dir}"
		fi
	else
		log "Kept ${HOME}/.config/owl (pass --purge to remove)"
	fi
	log "Uninstall complete."
	exit 0
}

check_clipboard_linux() {
	if command -v wl-copy >/dev/null 2>&1 || command -v xclip >/dev/null 2>&1 || command -v xsel >/dev/null 2>&1; then
		return 0
	fi

	pkg="xclip"
	if [ -n "${WAYLAND_DISPLAY:-}" ]; then
		pkg="wl-clipboard"
	fi

	if [ "$WITH_DEPS" -eq 0 ]; then
		log "Optional clipboard tool not found (${pkg} recommended for Ctrl+V / /copy)."
		if command -v apt-get >/dev/null 2>&1; then
			log "  Install manually: sudo apt-get install -y ${pkg}"
		elif command -v dnf >/dev/null 2>&1; then
			log "  Install manually: sudo dnf install -y ${pkg}"
		elif command -v pacman >/dev/null 2>&1; then
			log "  Install manually: sudo pacman -S --noconfirm ${pkg}"
		fi
		return 0
	fi

	if [ ! -t 0 ] && [ ! -r /dev/tty ]; then
		warn "--with-deps skipped: interactive TTY required for package installation"
		return 0
	fi

	sudo_cmd=""
	if [ "$(id -u)" -ne 0 ]; then
		if command -v sudo >/dev/null 2>&1; then
			sudo_cmd="sudo"
		else
			warn "--with-deps skipped: sudo not available"
			return 0
		fi
	fi

	if command -v apt-get >/dev/null 2>&1; then
		log "Installing ${pkg} via apt-get..."
		if [ -t 0 ]; then
			$sudo_cmd apt-get update && $sudo_cmd apt-get install -y "$pkg" || warn "failed to install ${pkg}"
		else
			$sudo_cmd apt-get update </dev/tty && $sudo_cmd apt-get install -y "$pkg" </dev/tty || warn "failed to install ${pkg}"
		fi
	elif command -v dnf >/dev/null 2>&1; then
		log "Installing ${pkg} via dnf..."
		if [ -t 0 ]; then
			$sudo_cmd dnf install -y "$pkg" || warn "failed to install ${pkg}"
		else
			$sudo_cmd dnf install -y "$pkg" </dev/tty || warn "failed to install ${pkg}"
		fi
	elif command -v pacman >/dev/null 2>&1; then
		log "Installing ${pkg} via pacman..."
		if [ -t 0 ]; then
			$sudo_cmd pacman -S --noconfirm "$pkg" || warn "failed to install ${pkg}"
		else
			$sudo_cmd pacman -S --noconfirm "$pkg" </dev/tty || warn "failed to install ${pkg}"
		fi
	else
		warn "no supported package manager found for --with-deps (${pkg})"
	fi
}

install_from_release() {
	os_name="$1"
	arch_name="$2"
	archive_name="${BIN_NAME}-${os_name}-${arch_name}.tar.gz"
	base_url="${OWL_RELEASE_BASE_URL:-}"
	if [ -z "$base_url" ]; then
		if [ -n "$VERSION" ]; then
			base_url="https://github.com/${REPO}/releases/download/${VERSION}"
		else
			base_url="https://github.com/${REPO}/releases/latest/download"
		fi
	fi

	archive_path="${TMP_DIR}/${archive_name}"
	checksums_path="${TMP_DIR}/checksums.txt"

	log "Downloading ${archive_name}..."
	fetch_file "${base_url}/${archive_name}" "$archive_path" || die "failed to download ${base_url}/${archive_name}"
	fetch_file "${base_url}/checksums.txt" "$checksums_path" || die "failed to download ${base_url}/checksums.txt"

	verify_checksum "$archive_path" "$archive_name" "$checksums_path"
	log "SHA256 verified."

	tar -xzf "$archive_path" -C "$TMP_DIR"
	[ -f "${TMP_DIR}/${BIN_NAME}" ] || die "archive ${archive_name} did not contain ${BIN_NAME} binary"
	atomic_install_bin "${TMP_DIR}/${BIN_NAME}" "$INSTALL_DIR"
}

install_from_source() {
	command -v go >/dev/null 2>&1 || die "--from-source requires Go (go) in PATH"
	warn "--from-source skips release SHA256 verification and compiles locally from GitHub source tarball."

	ref="${VERSION:-main}"
	if [ -n "$VERSION" ]; then
		src_url="https://github.com/${REPO}/archive/refs/tags/${VERSION}.tar.gz"
	else
		src_url="https://github.com/${REPO}/archive/refs/heads/main.tar.gz"
	fi
	src_tar="${TMP_DIR}/src.tar.gz"
	src_dir="${TMP_DIR}/src"
	mkdir -p "$src_dir"

	log "Downloading source archive (${ref})..."
	fetch_file "$src_url" "$src_tar" || die "failed to download ${src_url}"
	tar -xzf "$src_tar" -C "$src_dir"

	repo_root=""
	for candidate in "$src_dir"/*; do
		if [ -d "$candidate" ] && [ -f "${candidate}/go.mod" ]; then
			repo_root="$candidate"
			break
		fi
	done
	[ -n "$repo_root" ] || die "could not locate go.mod in source archive"

	built_bin="${TMP_DIR}/${BIN_NAME}"
	(
		cd "$repo_root"
		go build -trimpath -ldflags="-s -w -X main.version=${ref}" -o "$built_bin" ./cmd/owl
	)
	atomic_install_bin "$built_bin" "$INSTALL_DIR"
}

if [ "$UNINSTALL" -eq 1 ]; then
	run_uninstall
fi

OS_NAME="$(detect_os)"
ARCH_NAME="$(detect_arch)"
TMP_DIR="$(mktemp -d)"

if [ "$FROM_SOURCE" -eq 1 ]; then
	install_from_source
else
	install_from_release "$OS_NAME" "$ARCH_NAME"
fi

chmod 755 "${INSTALL_DIR}/${BIN_NAME}"
ensure_path_in_rc "$OS_NAME" "$INSTALL_DIR"

if [ "$OS_NAME" = "linux" ]; then
	check_clipboard_linux
fi

installed_ver="$("${INSTALL_DIR}/${BIN_NAME}" --version 2>/dev/null || printf 'unknown')"
log "Installed ${installed_ver} to ${INSTALL_DIR}/${BIN_NAME}"
log "Run '${BIN_NAME}' to start."
