#!/usr/bin/env bash
# Re-fetches the vendored xterm.js files and checks them: each tarball against
# the npm registry's sha512 integrity pinned here, then each committed file
# byte for byte against the tarball. Prints "vendor: ok" or fails.
#
#   ./vendor.sh          check
#   ./vendor.sh --write  overwrite static/vendor/ from the tarballs (after a bump)
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out="$here/static/vendor"
write=${1:-}

# name@version  integrity  file-in-tarball  vendored-as
pins=(
  "@xterm/xterm@6.0.0 sha512-TQwDdQGtwwDt+2cgKDLn0IRaSxYu1tSUjgKarSDkUM0ZNiSRXFpjxEsvc/Zgc5kq5omJ+V0a8/kIM2WD3sMOYg== lib/xterm.mjs xterm.mjs"
  "@xterm/xterm@6.0.0 sha512-TQwDdQGtwwDt+2cgKDLn0IRaSxYu1tSUjgKarSDkUM0ZNiSRXFpjxEsvc/Zgc5kq5omJ+V0a8/kIM2WD3sMOYg== css/xterm.css xterm.css"
  "@xterm/xterm@6.0.0 sha512-TQwDdQGtwwDt+2cgKDLn0IRaSxYu1tSUjgKarSDkUM0ZNiSRXFpjxEsvc/Zgc5kq5omJ+V0a8/kIM2WD3sMOYg== LICENSE xterm-LICENSE"
  "@xterm/addon-webgl@0.19.0 sha512-b3fMOsyLVuCeNJWxolACEUED0vm7qC0cy4wRvf3oURSzDTYVQiGPhTnhWZwIHdvC48Y+oLhvYXnY4XDXPoJo6A== lib/addon-webgl.mjs addon-webgl.mjs"
  "@xterm/addon-webgl@0.19.0 sha512-b3fMOsyLVuCeNJWxolACEUED0vm7qC0cy4wRvf3oURSzDTYVQiGPhTnhWZwIHdvC48Y+oLhvYXnY4XDXPoJo6A== LICENSE addon-webgl-LICENSE"
)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for p in "${pins[@]}"; do
  read -r spec integrity inner as <<<"$p"
  dir="$tmp/$(echo "$spec" | tr '/@' '__')"
  if [[ ! -d $dir ]]; then
    mkdir -p "$dir"
    tgz=$(cd "$dir" && npm pack --silent "$spec")
    got="sha512-$(openssl dgst -sha512 -binary "$dir/$tgz" | base64 -w0)"
    [[ $got == "$integrity" ]] || { echo "vendor: $spec integrity $got, pinned $integrity" >&2; exit 1; }
    tar xzf "$dir/$tgz" -C "$dir"
  fi
  if [[ $write == --write ]]; then
    cp "$dir/package/$inner" "$out/$as"
  else
    cmp -s "$dir/package/$inner" "$out/$as" || { echo "vendor: static/vendor/$as is not $spec's $inner" >&2; exit 1; }
  fi
done
echo "vendor: ok"
