#!/bin/sh
# Builds a durable i386 test environment on an arm64 Linux host (Ubuntu 24.04)
# without root: an i386 glibc sysroot for qemu-i386 and wrappers around the
# x86_64 cross gcc installed by scripts/amd64-sysroot.sh (which it runs first
# when the cross gcc is missing). gcc -m32 needs no extra compiler package;
# only the i386 libc development files are downloaded.
#
#   scripts/i386-sysroot.sh [DIR]         # DIR defaults to ~/.cache/nyancc-i386
#   eval "$(scripts/i386-sysroot.sh --env [DIR])"
#
# --env exports QEMU_LD_PREFIX (the usr/i686-linux-gnu directory of
# libc6-i386-cross) and puts cc32 (freestanding -m32 gcc wrapper), gcc32
# (hosted -m32 gcc with the sysroot headers), ld32 (ld -m elf_i386) and
# objdump32 on PATH.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
mode=setup
if [ "${1:-}" = "--env" ]; then
	mode=env
	shift
fi
dir=${1:-${XDG_CACHE_HOME:-$HOME/.cache}/nyancc-i386}
dir=$(mkdir -p "$dir" && cd "$dir" && pwd)
amd=${NYANCC_AMD64_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/nyancc-amd64}
root=$amd/cc/root
sysroot=$dir/sysroot/usr/i686-linux-gnu

if [ "$mode" = env ]; then
	[ -d "$sysroot" ] || { echo "run scripts/i386-sysroot.sh $dir first" >&2; exit 1; }
	echo "export QEMU_LD_PREFIX='$sysroot' PATH='$dir/ccbin':\$PATH"
	exit 0
fi

command -v qemu-i386 >/dev/null || echo "warning: qemu-i386 not found (apt install qemu-user)" >&2
[ "$(uname -m)" = aarch64 ] || echo "warning: the cross packages are arm64 builds" >&2

if [ ! -x "$root/usr/bin/x86_64-linux-gnu-gcc-13" ]; then
	"$here/amd64-sysroot.sh" "$amd"
fi

if [ ! -f "$sysroot/include/stdio.h" ] || [ ! -f "$sysroot/lib/libc.so.6" ]; then
	tmp=$dir/libc
	rm -rf "$tmp"
	mkdir -p "$tmp/debs"
	(cd "$tmp/debs" && apt-get download libc6-i386-cross libc6-dev-i386-cross linux-libc-dev-i386-cross libgcc-s1-i386-cross)
	for deb in "$tmp"/debs/*.deb; do dpkg-deb -x "$deb" "$tmp/root"; done
	rm -rf "$dir/sysroot"
	mv "$tmp/root" "$dir/sysroot"
fi

if [ ! -f "$dir/gcc32/root/usr/lib/gcc-cross/x86_64-linux-gnu/13/32/libgcc.a" ]; then
	rm -rf "$dir/gcc32"
	mkdir -p "$dir/gcc32/debs"
	(cd "$dir/gcc32/debs" && apt-get download lib32gcc-13-dev-amd64-cross)
	for deb in "$dir"/gcc32/debs/*.deb; do dpkg-deb -x "$deb" "$dir/gcc32/root"; done
fi
g32=$dir/gcc32/root/usr/lib/gcc-cross/x86_64-linux-gnu/13

mkdir -p "$dir/ccbin"
cat >"$dir/ccbin/cc32" <<EOT
#!/bin/sh
r=$root/usr
export LD_LIBRARY_PATH="\$r/lib/aarch64-linux-gnu\${LD_LIBRARY_PATH:+:\$LD_LIBRARY_PATH}"
exec "\$r/bin/x86_64-linux-gnu-gcc-13" -B"\$r/x86_64-linux-gnu/bin/" -B$g32/ -m32 -nostdlib -fno-stack-protector -fcf-protection=none "\$@"
EOT
cat >"$dir/ccbin/gcc32" <<EOT
#!/bin/sh
r=$root/usr
export LD_LIBRARY_PATH="\$r/lib/aarch64-linux-gnu\${LD_LIBRARY_PATH:+:\$LD_LIBRARY_PATH}"
exec "\$r/bin/x86_64-linux-gnu-gcc-13" -B"\$r/x86_64-linux-gnu/bin/" -B$g32/ -L$g32/32 -m32 --sysroot=$dir/sysroot -isystem $sysroot/include -B$sysroot/lib -L$sysroot/lib -Wl,-rpath-link,$sysroot/lib -fno-stack-protector -fcf-protection=none "\$@"
EOT
wrap() { # wrap NAME TOOL [FLAGS]: a binutils tool run with its helper libraries
	cat >"$dir/ccbin/$1" <<EOT
#!/bin/sh
r=$root/usr
export LD_LIBRARY_PATH="\$r/lib/aarch64-linux-gnu\${LD_LIBRARY_PATH:+:\$LD_LIBRARY_PATH}"
exec "\$r/bin/x86_64-linux-gnu-$2" ${3:-} "\$@"
EOT
}
wrap ld32 ld "-m elf_i386"
wrap objdump32 objdump
wrap readelf32 readelf
wrap nm32 nm
chmod +x "$dir"/ccbin/*
echo "ready: eval \"\$(scripts/i386-sysroot.sh --env $dir)\""
echo "QEMU_LD_PREFIX=$sysroot"
