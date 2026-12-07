#!/bin/sh
# Run nyancc's test binaries on a real x86-64 Linux machine (for example WSL2
# behind an SSH server) instead of QEMU.
#
#   scripts/remote-amd64-test.sh HOST [WINDOWS_HOME_DIR_FOR_SCP]
#
# HOST is an ssh destination. If it is a Windows machine whose ssh shell is
# PowerShell, files are copied to its home directory and run through
# `wsl.exe -e sh script`; the script files avoid PowerShell quoting. The remote
# Linux needs gcc (hosted -o and -emit-object link tests use `cc`); tests that
# run `go build` need a Go toolchain at the same path the test binary was built
# with (go env GOROOT on the build host), or they fail with "fork/exec ...: no
# such file or directory", which is environmental. run.sh points GOROOT at ~/.local/share/mise/installs/go/1.27.4
# on the remote when that directory exists (runtime.GOROOT honors $GOROOT).
# Build side: GOARCH=amd64 CGO_ENABLED=0 go test -c, from the real tree (the
# go.mod replace of ../nyanjit must resolve), then tar the source tree (tests
# read files relative to their package directory) next to the binaries.
set -eu
host=${1:?usage: remote-amd64-test.sh HOST [WINDOWS_HOME]}
winhome=${2:-}
work=$(mktemp -d)
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$work/bin" "$work/tree"
(cd "$root" && GOARCH=amd64 CGO_ENABLED=0 go test -c -o "$work/bin/root.test" .)
(cd "$root/cmd/nyancc" && GOARCH=amd64 CGO_ENABLED=0 go test -c -o "$work/bin/cmdnyancc.test" .)
(cd "$root" && tar --exclude='*.test' -cf - .) | tar -xf - -C "$work/tree"
(cd "$work" && tar -cf amd64run.tar bin tree)
cat > "$work/run.sh" <<'RUN'
#!/bin/sh
cd ~/nyanccrun/tree || exit 1
if [ -d "$HOME/.local/share/mise/installs/go/1.27.4" ]; then
	GOROOT=$HOME/.local/share/mise/installs/go/1.27.4
	export GOROOT
	PATH=$GOROOT/bin:$PATH
	export PATH
fi
../bin/root.test -test.count=1 -test.timeout 40m > ~/nyanccrun/root.log 2>&1
echo "root exit: $?"
grep -E '^(--- FAIL|FAIL|ok|PASS)' ~/nyanccrun/root.log | head -60
cd cmd/nyancc || exit 1
../../../bin/cmdnyancc.test -test.count=1 -test.v -test.timeout 30m > ~/nyanccrun/cmd.log 2>&1
echo "cmd exit: $?"
grep -E '^(--- FAIL|FAIL|ok|PASS)' ~/nyanccrun/cmd.log | head -30
echo "cmd pass: $(grep -c '^--- PASS' ~/nyanccrun/cmd.log)"
RUN
if [ -n "$winhome" ]; then
	scp -q "$work/amd64run.tar" "$work/run.sh" "$host:"
	ssh "$host" "wsl.exe -e sh -c \"rm -rf ~/nyanccrun; mkdir -p ~/nyanccrun; cd ~/nyanccrun; tar -xf $winhome/amd64run.tar\""
	ssh "$host" "wsl.exe -e sh $winhome/run.sh"
else
	scp -q "$work/amd64run.tar" "$work/run.sh" "$host:"
	ssh "$host" 'rm -rf ~/nyanccrun; mkdir -p ~/nyanccrun; cd ~/nyanccrun; tar -xf ~/amd64run.tar; sh ~/run.sh'
fi
echo "work dir: $work"
