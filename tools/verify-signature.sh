#!/usr/bin/env bash
# Check each package's pinned tarball against the signature upstream published for it:
#
#     ./tools/verify-signature.sh              # every package that sets SIG_URL
#     ./tools/verify-signature.sh curl bash    # just these
#
# A SHA256 in env.sh holds every later download to the bytes the bump saw; it says
# nothing about whether those bytes were upstream's. tools/bump-version.sh pins whatever
# the URL served (trust on first use), and update PRs merge unattended, so a compromised
# release server or mirror would otherwise reach main within hours. Where upstream signs
# its releases, env.sh says where the signature is (SIG_URL, derived from URL) and
# packages/<pkg>/upstream-key.asc holds the keys allowed to have made it, pinned in git —
# the same file tools/sync-patches.sh verifies a patch series against. The signature must
# verify against those keys only, never against whatever a keyserver offers.
#
# bump-version.sh runs this before a bump can become a pull request; CI's sources job runs
# it on every pin. A release signed by a key that is not pinned fails here: that is a
# person's decision (a new maintainer, a rotated key), made with
# tools/pin-upstream-key.sh and reviewed as its own commit.
#
# A package that FOLLOWS another (linux-tools) has that one's tarball and SIG_URL, so it is
# checked against that one's key: there is no second copy to pin.
#
# Without SIG_URL a package is listed as unsigned and passes: not every upstream signs.
# MIRRORS are not tried for the signature; it comes from beside $URL, as the bump did.
#
# A signature that verified is kept in downloads/signatures/, named by the SHA256 of its
# tarball, and used from there next time (CI caches the directory): a server that is down
# then fails only the pins never checked before. Being kept proves nothing: it is verified
# against the pinned key on every run, and fetched again if that fails.
#
# kernel.org signs the uncompressed tar: a SIG_URL ending in .tar.sign is checked against
# the tarball decompressed (signed_bytes in tools/lib.sh), whose compressed bytes the
# SHA256 already pins.
set -euo pipefail

cd "$(dirname "$0")/.."
source tools/lib.sh

for tool in gpg gpgv; do
    command -v "$tool" >/dev/null || { echo "error: $tool is needed to check signatures" >&2; exit 1; }
done

packages=("$@")
[ ${#packages[@]} -gt 0 ] || mapfile -t packages < <(all_packages)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# A host that is down is given up on in seconds per attempt, not the kernel's two minutes.
CURL=("${CURL_DOWNLOAD[@]}" --connect-timeout 20)

kept=downloads/signatures
mkdir -p "$kept"

# check <sig-url> <tarball> <signature> — gpgv's verdict against $tmp/keyring.gpg.
check() {
    signed_bytes "$1" "$2" | gpgv --keyring "$tmp/keyring.gpg" "$3" - 2>&1
}

failed=() unsigned=() good=0
declare -A used=()
for pkg in "${packages[@]}"; do
    pkg=$(package_name "$pkg")
    mapfile -t v < <(env_get "$pkg" SIG_URL TARBALL FOLLOWS SHA256)
    sig_url=${v[0]} tarball=${v[1]} owner=${v[2]:-$pkg} sha=${v[3]}
    if [ -z "$sig_url" ]; then
        unsigned+=("$pkg")
        continue
    fi
    key="packages/$owner/upstream-key.asc"
    if [ ! -f "$key" ]; then
        echo "error: $pkg sets SIG_URL but has no $key to verify it against" >&2
        failed+=("$pkg")
        continue
    fi
    # The pinned bytes, checksum verified, from downloads/ or fetched.
    if ! ./tools/fetch-sources.sh "$pkg" >/dev/null; then
        echo "error: $pkg: could not fetch its pinned tarball" >&2
        failed+=("$pkg")
        continue
    fi
    rm -f "$tmp/sig" "$tmp/keyring.gpg"
    gpg --batch --quiet --dearmor < "$key" > "$tmp/keyring.gpg"
    sig="$kept/$sha-${sig_url##*/}"
    used[$sig]=1
    if [ -f "$sig" ] && check "$sig_url" "downloads/$tarball" "$sig" >/dev/null; then
        echo "  $pkg: $tarball: good signature from a key in $key (kept from an earlier run)"
        good=$((good + 1))
        continue
    fi
    rm -f "$sig"
    if ! "${CURL[@]}" -o "$tmp/sig" "$sig_url"; then
        echo "error: $pkg: no signature at $sig_url" >&2
        failed+=("$pkg")
        continue
    fi
    if out=$(check "$sig_url" "downloads/$tarball" "$tmp/sig"); then
        cp "$tmp/sig" "$sig"
        echo "  $pkg: $tarball: good signature from a key in $key"
        good=$((good + 1))
    else
        echo "error: $pkg: $tarball does not verify against $key:" >&2
        sed 's/^/    /' <<< "$out" >&2
        echo "    A new signing key is pinned by hand, after checking it is upstream's:" >&2
        echo "    ./tools/pin-upstream-key.sh $owner" >&2
        failed+=("$pkg")
    fi
done

# With every package checked, what no pin used is an earlier version's.
if [ $# -eq 0 ]; then
    for sig in "$kept"/*; do
        [ -n "${used[$sig]:-}" ] || rm -f "$sig"
    done
fi

echo "$good signed and verified; ${#unsigned[@]} without SIG_URL${unsigned:+: ${unsigned[*]}}"
if [ ${#failed[@]} -gt 0 ]; then
    echo "error: signature check failed for: ${failed[*]}" >&2
    exit 1
fi
