# Rust, from upstream's stable release rather than sid's rustc and cargo, for netavark and
# aardvark-dns (docs/proposals/own-toolchain.md, phase 1). Three components, not the
# combined installer: the compiler, cargo and the standard library are all a build needs,
# and the combined tarball adds documentation, clippy, rustfmt and rust-analyzer.
#
# Pinned like go.sh: VERSION and one SHA-256 per component and architecture, written by
# tools/bump-toolchain.sh after each tarball verified against rust-key.asc (the Rust
# release signing key, which signs the .asc beside every file in /dist).
VERSION="1.101.0"
LICENSE="MIT OR Apache-2.0"
URL_BASE="https://static.rust-lang.org/dist"
COMPONENTS="rustc cargo rust-std"

# toolchain_file <component> <arch>: the file name under URL_BASE.
toolchain_file() {
    local triple
    case "$2" in
        amd64) triple=x86_64-unknown-linux-gnu ;;
        arm64) triple=aarch64-unknown-linux-gnu ;;
        *) echo "error: no Rust triple for $2" >&2; return 1 ;;
    esac
    echo "$1-${VERSION}-${triple}.tar.gz"
}

SHA256_rustc_amd64="497c0839ffd7eefce34383e5f49b4eaed0d5b628f07dbf2d83949973210fae56"
SHA256_rustc_arm64="2a86197efb0e64a15d660a7ac3b0cd9692ce587dde46b312fa382ced6e815a80"
SHA256_cargo_amd64="ce12b77796b5b23e6acde90bf349c5b60784eafedbcbfbcf49c45de8b8335cdc"
SHA256_cargo_arm64="c7dba92f269b2f21f8fb0d3448c1eb2dbc09c00e898c4eada52cf97b3fe965db"
SHA256_rust_std_amd64="fe004d41e7f51c02ab140c5f1e0ce0fbed7a35d616a5161db7d412411ac8e639"
SHA256_rust_std_arm64="d6bdb326c46870974f3fdadc990a6ee6aeba72214a9c640d9a4b1025a5f8d9ee"
