# gcc for its runtime only: libgcc_s.so.1 (glibc dlopens it for pthread_cancel and
# backtrace; nearly every prebuilt Rust binary needs it) and libstdc++.so.6 (any prebuilt
# binary with C++ in it). The compiler is thrown away; the builder's stays the toolchain.
#
# Coupled to the builder's gcc: same major, and every GCC_*/GLIBCXX_* version node its
# own runtime defines, checked at the end. Bump this when the builder snapshot moves gcc.
#
# One pass (no bootstrap), C++ for libstdc++, every other target library and optional
# compiler feature off.
mkdir -p build
cd build

# Two compilers: the builder's gcc builds cc1 from CFLAGS, and the new xgcc builds the
# target libraries from the _FOR_TARGET variables, which do not inherit LDFLAGS — so the
# sysroot is passed by hand, or the libraries would link the builder's glibc.
../configure \
    --prefix=/usr \
    --libdir=/usr/lib \
    --enable-languages=c,c++ \
    --enable-shared \
    --disable-bootstrap \
    --disable-multilib \
    --disable-nls \
    --disable-lto \
    --disable-plugin \
    --without-isl \
    --disable-libsanitizer \
    --disable-libgomp \
    --disable-libquadmath \
    --disable-libssp \
    --disable-libatomic \
    --disable-libitm \
    --disable-libvtv \
    --disable-libstdcxx-pch \
    CFLAGS="-O2 $CFLAGS" \
    CXXFLAGS="-O2 $CXXFLAGS" \
    CFLAGS_FOR_TARGET="-g -O2 $CPPFLAGS" \
    CXXFLAGS_FOR_TARGET="-g -O2 $CPPFLAGS" \
    LDFLAGS_FOR_TARGET="$LDFLAGS"

make all-gcc
make all-target-libgcc all-target-libstdc++-v3

# Just the shared libraries: install-target-* adds compiler inputs and a python gdb
# script (constraint 5).
triplet=$(./gcc/xgcc -dumpmachine)
install -D -m 755 "$triplet/libgcc/libgcc_s.so.1" "$ROOTFS/usr/lib/libgcc_s.so.1"
libstdcxx=$(cd "$triplet/libstdc++-v3/src/.libs" && ls libstdc++.so.6.*[0-9])
install -m 755 "$triplet/libstdc++-v3/src/.libs/$libstdcxx" "$ROOTFS/usr/lib/$libstdcxx"
ln -sf "$libstdcxx" "$ROOTFS/usr/lib/libstdc++.so.6"

# Ours must cover every binary the builder's compiler emits, so its major is ours. Its
# runtime need not be: sid builds libgcc-s1 and libstdc++6 from the newest gcc, a
# development snapshot well before a release (gcc-17 under gcc-16 in 20261218), whose
# version nodes the compiler never references. Where compiler and runtime share a major,
# every node the builder's runtime defines, ours must too, or a binary it compiled fails
# at exec. Otherwise check-symbol-versions.py (the image) and test/prebuilt.sh (host
# toolchains) judge the binaries themselves.
builder_major=$(gcc -dumpversion)
builder_major=${builder_major%%.*}
our_major=$(./gcc/xgcc -dumpversion)
our_major=${our_major%%.*}
if [ "$builder_major" != "$our_major" ]; then
    echo "error: the builder compiles with gcc $builder_major, packages/gcc is gcc $our_major" >&2
    echo "       bump packages/gcc to builder/Containerfile's gcc (tools/bump-version.sh gcc)" >&2
    exit 1
fi
version_nodes() {
    readelf -V --wide "$1" | sed -n '/Version definition/,/Version needs/s/.*Name: \([^ ]*\).*/\1/p' | sort -u
}
multiarch=$(gcc -print-multiarch)
for lib in libgcc_s.so.1 libstdc++.so.6; do
    builder_lib=/usr/lib/$multiarch/$lib
    # e.g. "gcc-16": the source package of the binary package that owns the file.
    owner=$(dpkg-query -S "$builder_lib" | cut -d: -f1-2)
    source=$(dpkg-query -W -f='${source:Package}' "$owner")
    if [ "$source" != "gcc-$builder_major" ]; then
        echo "note: the builder's $lib is $source's, not gcc-$builder_major's: version nodes not compared"
        continue
    fi
    missing=$(comm -23 <(version_nodes "$builder_lib") \
                       <(version_nodes "$ROOTFS/usr/lib/$lib"))
    if [ -n "$missing" ]; then
        echo "error: our $lib lacks version nodes the builder's gcc defines:" $missing >&2
        echo "       packages/gcc has fallen behind builder/Containerfile's gcc" >&2
        exit 1
    fi
done
