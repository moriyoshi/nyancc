#!/bin/sh
# Compares the objects and Go assembly two nyancc binaries write for a corpus of
# C files on amd64 and arm64: a change that must not alter the output of the
# existing targets (the 386 work, for one) keeps every byte.
#
#   scripts/object-identity.sh BASE-NYANCC NEW-NYANCC [EXTRA-DIR-OF-C-FILES]
#
# The corpus is library/*.c, testdata/unwind_safe/*.c and testdata/i386/*.c
# (freestanding, with and without -ffreestanding), plus any C files of the
# extra directory. Prints the number of outputs compared and the first
# differences; exits 1 on a difference. Scratch files go under
# ./.agents-workspace/tmp.
#
# Objects carry .eh_frame since call frame information was added. Compare a
# binary from before it with NEW_FLAGS=-fno-asynchronous-unwind-tables (the
# flag-off object is the old object), or two binaries of this version with
# the same flags in BASE_FLAGS and NEW_FLAGS. The Go test
# TestEHFrameFlagAndOtherSections checks the same thing without a baseline:
# an object with and without .eh_frame has equal other sections, symbols and
# relocations.
set -eu
base=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
new=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
extra=${3:-}
root=$(cd "$(dirname "$0")/.." && pwd)
work=$root/.agents-workspace/tmp/object-identity
rm -rf "$work"
mkdir -p "$work/base" "$work/new"
cd "$root"
emit() { # emit BINARY OUTDIR FLAGS
	bin=$1 out=$2 extra_flags=$3
	for t in amd64 arm64; do
		for f in library/*.c testdata/unwind_safe/*.c testdata/i386/*.c $( [ -n "$extra" ] && ls "$extra"/*.c ); do
			b=$(echo "$f" | tr / _)
			for fl in "" "-ffreestanding"; do
				tag=$(echo "$fl" | tr -d ' -')
				"$bin" -c $fl $extra_flags -I testdata/i386 -target $t -o "$out/$b.$t.$tag.o" "$f" >"$out/$b.$t.$tag.log" 2>&1 || true
			done
			"$bin" -emit-go-asm pkg -ffreestanding -I testdata/i386 -target $t "$f" >"$out/$b.$t.goasm" 2>&1 || true
		done
	done
}
emit "$base" "$work/base" "${BASE_FLAGS:-}"
emit "$new" "$work/new" "${NEW_FLAGS:-}"
n=$(ls "$work/base" | wc -l)
if diff -rq "$work/base" "$work/new"; then
	echo "identical: $n outputs"
else
	exit 1
fi
