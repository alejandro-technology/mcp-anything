#!/bin/sh
set -eu

REPO="alejandro-technology/mcp-anything"
BINARY_NAME="mcp-anything"
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"
REQUESTED_VERSION="${1:-${VERSION:-}}"

log() {
  printf '%s\n' "$*"
}

err() {
  printf 'Error: %s\n' "$*" >&2
  exit 1
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || err "Se requiere '$1' para ejecutar el instalador."
}

detect_os() {
  case "$(uname -s)" in
    Linux*)  printf 'linux' ;;
    Darwin*) printf 'darwin' ;;
    *)       err "Sistema operativo no soportado: $(uname -s). Usa install.ps1 en Windows." ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64)  printf 'amd64' ;;
    arm64|aarch64) printf 'arm64' ;;
    *)             err "Arquitectura no soportada: $(uname -m)" ;;
  esac
}

fetch_latest_tag() {
  api_url="https://api.github.com/repos/${REPO}/releases/latest"
  tag=$(curl -fsSL "$api_url" | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
  [ -n "$tag" ] || err "No se pudo obtener la última release desde GitHub ($api_url)."
  printf '%s' "$tag"
}

verify_checksum() {
  file_path="$1"
  checksums_path="$2"
  file_name="$(basename "$file_path")"

  expected=$(awk -v f="$file_name" '$2 == f || $2 == ("*" f) { print $1; exit }' "$checksums_path")
  [ -n "$expected" ] || err "No se encontró checksum para $file_name en checksums.txt"

  if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "$file_path" | awk '{print $1}')
  elif command -v shasum >/dev/null 2>&1; then
    actual=$(shasum -a 256 "$file_path" | awk '{print $1}')
  else
    log "Aviso: no se encontró sha256sum ni shasum; omitiendo verificación de integridad."
    return 0
  fi

  [ "$expected" = "$actual" ] || err "Checksum inválido para $file_name (esperado: $expected, obtenido: $actual)"
}

print_manual_path_instructions() {
  dir="$1"
  log ""
  log "No se pudo configurar PATH automáticamente. Añade manualmente esta línea a la configuración de tu shell:"
  log "  export PATH=\"${dir}:\$PATH\""
  log ""
  log "Por ejemplo:"
  log "  echo 'export PATH=\"${dir}:\$PATH\"' >> ~/.zshrc   # macOS (zsh)"
  log "  echo 'export PATH=\"${dir}:\$PATH\"' >> ~/.bashrc  # Linux (bash)"
  log "Luego recarga tu terminal o ejecuta: source ~/.zshrc (o ~/.bashrc)"
}

ensure_in_path() {
  dir="$1"
  case ":$PATH:" in
    *":${dir}:"*)
      return 0
      ;;
  esac

  shell_name="$(basename "${SHELL:-sh}")"
  rc_file=""
  line_to_add="export PATH=\"${dir}:\$PATH\""

  case "$shell_name" in
    zsh)
      rc_file="$HOME/.zshrc"
      ;;
    bash)
      if [ -f "$HOME/.bashrc" ] || [ "$(uname -s)" = "Linux" ]; then
        rc_file="$HOME/.bashrc"
      else
        rc_file="$HOME/.bash_profile"
      fi
      ;;
    fish)
      rc_file="$HOME/.config/fish/config.fish"
      line_to_add="fish_add_path \"${dir}\""
      ;;
    *)
      rc_file="$HOME/.profile"
      ;;
  esac

  if [ -z "$rc_file" ]; then
    print_manual_path_instructions "$dir"
    return 0
  fi

  if [ -f "$rc_file" ] && grep -Fq "$dir" "$rc_file" 2>/dev/null; then
    log "PATH ya estaba configurado en $rc_file. Abre una nueva terminal o ejecuta: source $rc_file"
    return 0
  fi

  rc_parent="$(dirname "$rc_file")"
  if mkdir -p "$rc_parent" 2>/dev/null && {
    printf '\n# Added by mcp-anything installer\n%s\n' "$line_to_add" >> "$rc_file"
  } 2>/dev/null; then
    log "Se añadió '${dir}' a PATH en ${rc_file}."
    log "Abre una nueva terminal o ejecuta: source ${rc_file}"
  else
    print_manual_path_instructions "$dir"
  fi
}

main() {
  need_cmd curl
  need_cmd tar
  need_cmd awk

  os="$(detect_os)"
  arch="$(detect_arch)"

  if [ -n "$REQUESTED_VERSION" ]; then
    case "$REQUESTED_VERSION" in
      v*) tag="$REQUESTED_VERSION" ;;
      *)  tag="v${REQUESTED_VERSION}" ;;
    esac
  else
    tag="$(fetch_latest_tag)"
  fi

  version="${tag#v}"
  archive="${BINARY_NAME}_${version}_${os}_${arch}.tar.gz"
  base_url="https://github.com/${REPO}/releases/download/${tag}"

  tmp_dir="$(mktemp -d)"
  trap 'rm -rf "$tmp_dir"' EXIT INT TERM

  log "Descargando ${BINARY_NAME} ${tag} (${os}/${arch})..."
  curl -fsSL "${base_url}/${archive}" -o "${tmp_dir}/${archive}" \
    || err "No se pudo descargar ${base_url}/${archive}"
  curl -fsSL "${base_url}/checksums.txt" -o "${tmp_dir}/checksums.txt" \
    || err "No se pudo descargar ${base_url}/checksums.txt"

  verify_checksum "${tmp_dir}/${archive}" "${tmp_dir}/checksums.txt"

  tar -C "$tmp_dir" -xzf "${tmp_dir}/${archive}" "$BINARY_NAME" \
    || err "No se pudo extraer ${BINARY_NAME} de ${archive}"

  mkdir -p "$INSTALL_DIR"
  cp "${tmp_dir}/${BINARY_NAME}" "${INSTALL_DIR}/${BINARY_NAME}"
  chmod 755 "${INSTALL_DIR}/${BINARY_NAME}"

  if [ "$os" = "darwin" ] && command -v xattr >/dev/null 2>&1; then
    xattr -d com.apple.quarantine "${INSTALL_DIR}/${BINARY_NAME}" 2>/dev/null || true
  fi

  log "Instalado en ${INSTALL_DIR}/${BINARY_NAME}"
  "${INSTALL_DIR}/${BINARY_NAME}" version || true

  ensure_in_path "$INSTALL_DIR"
}

main
