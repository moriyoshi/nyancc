#!/bin/sh
# Builds abi_{m,a,b}.c with nyancc (n) or gcc -m32 (g) per unit, links them with
# ld -m elf_i386 and compares the output of every combination with all-gcc.
set -e
d=$(cd "$(dirname "$0")" && pwd)
S=${SCRATCH:-/tmp/claude-1000/-home-moriyoshi-src-nyancc/5b9dc8ea-66f2-4dc8-bd94-fd424fb7882f/scratchpad}/abi
export PATH=$HOME/.cache/nyancc-i386/ccbin:$PATH
mkdir -p $S
NC=$S/../nyancc.dev
for u in m a b; do
  $NC -c -ffreestanding -target 386 -o $S/$u.n.o $d/abi_$u.c
  cc32 -nostdinc -isystem $(cc32 -print-file-name=include) -isystem $HOME/.cache/nyancc-i386/sysroot/usr/i686-linux-gnu/include -O0 -msse2 -mfpmath=sse -ffreestanding -fno-pic -c -o $S/$u.g.o $d/abi_$u.c
done
cc32 -O0 -ffreestanding -fno-pic -c -o $S/sys.o $d/sys.c
cc32 -O0 -ffreestanding -fno-pic -c -o $S/ref.o $d/refstring.c
for combo in ggg nnn ngg gng ggn nng ngn gnn; do
  m=$(echo $combo | cut -c1); a=$(echo $combo | cut -c2); b=$(echo $combo | cut -c3)
  cc32 -static -no-pie -o $S/$combo $S/m.$m.o $S/a.$a.o $S/b.$b.o $S/sys.o $S/ref.o -lgcc
  qemu-i386 $S/$combo > $S/$combo.out
  if [ $combo = ggg ]; then continue; fi
  cmp $S/ggg.out $S/$combo.out && echo "$combo SAME $(wc -l < $S/$combo.out) lines"
done
