#!/usr/bin/env bash
# The launcher (go/cmd/kaetzli) from this checkout: machines in qemu, on Linux and macOS.
#
#     ./tools/kaetzli.sh start dev --image output --ext podman   # tools/build-image.sh's build
#     ./tools/kaetzli.sh start dev                               # or the latest snapshot
#     ./tools/kaetzli.sh ssh dev
#     ./tools/kaetzli.sh run --rm --image output                 # once, console here, nothing kept
#     ./tools/kaetzli.sh help                                    # every command
#
# The same launcher as a release's, with the same machines (~/.local/share/kaetzli, or
# KAETZLI_HOME). Built into output/launcher/ when go/ is newer: with the host's Go if there
# is one, otherwise in tools/build-launcher.sh's container.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
bin="$root/output/launcher/kaetzli-$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m)"
if [ ! -x "$bin" ] || [ -n "$(find "$root/go" -type f -newer "$bin" -print | head -1)" ]; then
    "$root/tools/build-launcher.sh" --host >&2
fi
exec "$bin" "$@"
