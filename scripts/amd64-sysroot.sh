#!/bin/sh
# Builds a durable amd64 test environment on an arm64 Linux host (Debian or
# Ubuntu 24.04) without root: an x86_64 glibc sysroot for qemu-user and an
# x86_64 cross `cc` for the tests that link ELF output.
#
#   scripts/amd64-sysroot.sh [DIR]        # DIR defaults to ~/.cache/nyancc-amd64
#   eval "$(scripts/amd64-sysroot.sh --env [DIR])"
#   go test -exec qemu-x86_64 ./...       # GOARCH, QEMU_LD_PREFIX and PATH set
#
# Needs: apt-get download (arm64 ports sources with the amd64 cross
# packages), dpkg-deb, qemu-x86_64 (package qemu-user).
#
# Notes (from the audit rounds; see .agents/docs/JOURNAL.md):
# - QEMU_LD_PREFIX must be the usr/x86_64-linux-gnu subdirectory of the
#   extracted libc6-amd64-cross package, not the sysroot root.
# - The same directory is the `-sysroot` to give nyancc for -target amd64
#   cross compilation; libatomic.so.1 comes from libatomic1-amd64-cross.
# - The cross cc is the Ubuntu gcc-13-x86-64-linux-gnu package (arm64 build)
#   run with -nostdlib; tests that link supply their own start files, so no
#   x86_64 libc headers or crt files are installed. Its helper libraries are
#   found through LD_LIBRARY_PATH set by the wrapper.
# - Without the cross cc about 20 amd64 tests that link ELF output fail with
#   "file in wrong format" (the host cc is arm64); JIT tests do not need it.
# - Tests that are timing-sensitive (for example TestAudit5ManyMembersLinear)
#   can fail under QEMU on slowness alone.
set -eu

mode=setup
if [ "${1:-}" = "--env" ]; then
	mode=env
	shift
fi
dir=${1:-${XDG_CACHE_HOME:-$HOME/.cache}/nyancc-amd64}
dir=$(mkdir -p "$dir" && cd "$dir" && pwd)
sysroot=$dir/sysroot/usr/x86_64-linux-gnu
root=$dir/cc/root

if [ "$mode" = env ]; then
	[ -d "$sysroot" ] || { echo "run scripts/amd64-sysroot.sh $dir first" >&2; exit 1; }
	echo "export GOARCH=amd64 QEMU_LD_PREFIX='$sysroot' PATH='$dir/ccbin':\$PATH"
	echo "# use: go test -exec qemu-x86_64 ./..."
	exit 0
fi

command -v qemu-x86_64 >/dev/null || echo "warning: qemu-x86_64 not found (apt install qemu-user)" >&2
[ "$(uname -m)" = aarch64 ] || echo "warning: the cross cc packages are arm64 builds; on another host install an x86_64 gcc instead" >&2

fetch() { # fetch DESTDIR PACKAGE...
	d=$1
	shift
	mkdir -p "$d/debs"
	(cd "$d/debs" && apt-get download "$@")
	for deb in "$d"/debs/*.deb; do dpkg-deb -x "$deb" "$d/root"; done
}

if [ ! -d "$sysroot" ] || [ ! -f "$sysroot/include/stdio.h" ] || [ ! -f "$sysroot/lib/libgcc_s.so.1" ]; then
	tmp=$dir/libc
	rm -rf "$tmp"
	fetch "$tmp" libc6-amd64-cross libatomic1-amd64-cross libc6-dev-amd64-cross linux-libc-dev-amd64-cross libgcc-s1-amd64-cross
	mkdir -p "$dir/sysroot"
	mv "$tmp/root" "$dir/sysroot.new"
	rm -rf "$dir/sysroot"
	mv "$dir/sysroot.new" "$dir/sysroot"
fi

if [ ! -x "$root/usr/bin/x86_64-linux-gnu-gcc-13" ] || [ ! -f "$root/usr/lib/gcc-cross/x86_64-linux-gnu/13/crtbegin.o" ]; then
	rm -rf "$dir/cc"
	fetch "$dir/cc" binutils-x86-64-linux-gnu cpp-13-x86-64-linux-gnu gcc-13-x86-64-linux-gnu libgcc-13-dev-amd64-cross
fi

mkdir -p "$dir/ccbin"
cat >"$dir/ccbin/cc" <<EOF
#!/bin/sh
root=$root/usr
export LD_LIBRARY_PATH="\$root/lib/aarch64-linux-gnu\${LD_LIBRARY_PATH:+:\$LD_LIBRARY_PATH}"
exec "\$root/bin/x86_64-linux-gnu-gcc-13" -B"\$root/x86_64-linux-gnu/bin/" -nostdlib -fno-stack-protector "\$@"
EOF
chmod +x "$dir/ccbin/cc"
# `gcc` is a full hosted x86_64 gcc (headers and libs from the sysroot) so the
# differential fuzzers use an amd64 oracle instead of the host's arm64 gcc.
cat >"$dir/ccbin/gcc" <<EOF
#!/bin/sh
root=$root/usr
export LD_LIBRARY_PATH="\$root/lib/aarch64-linux-gnu\${LD_LIBRARY_PATH:+:\$LD_LIBRARY_PATH}"
exec "\$root/bin/x86_64-linux-gnu-gcc-13" -B"\$root/x86_64-linux-gnu/bin/" --sysroot=$dir/sysroot -isystem $sysroot/include -B$sysroot/lib -L$sysroot/lib -Wl,-rpath-link,$sysroot/lib -fno-stack-protector "\$@"
EOF
chmod +x "$dir/ccbin/gcc"

echo "ready: eval \"\$(scripts/amd64-sysroot.sh --env $dir)\""
echo "QEMU_LD_PREFIX=$sysroot"
