#!/bin/sh
# usage: run.sh NAME   builds testdata/i386/NAME.c with nyancc and gcc -m32 and diffs the output
set -e
d=$(cd "$(dirname "$0")" && pwd)
S=${SCRATCH:-/tmp/claude-1000/-home-moriyoshi-src-nyancc/5b9dc8ea-66f2-4dc8-bd94-fd424fb7882f/scratchpad}
export PATH=$HOME/.cache/nyancc-i386/ccbin:$PATH
n=$1
$S/nyancc.dev -ffreestanding -nostdlib -target 386 -cc cc32 -o $S/$n.nc $d/$n.c $d/start.c
INC=$(cc32 -print-file-name=include)
cc32 -nostdinc -isystem $INC -isystem $HOME/.cache/nyancc-i386/sysroot/usr/i686-linux-gnu/include -O0 -msse2 -mfpmath=sse -ffreestanding -static -nostdlib -fno-pic -no-pie -o $S/$n.gcc $d/$n.c $d/sys.c $d/refstring.c -lgcc
qemu-i386 $S/$n.nc > $S/$n.nc.out && echo "nyancc exit=0" || echo "nyancc exit=$?"
qemu-i386 $S/$n.gcc > $S/$n.gcc.out && echo "gcc exit=0" || echo "gcc exit=$?"
cmp $S/$n.nc.out $S/$n.gcc.out && echo SAME $(wc -l < $S/$n.gcc.out) lines
