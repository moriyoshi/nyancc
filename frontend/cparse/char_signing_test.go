package cparse

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/nyanjit/nyancc/frontend/ctypes"
)

var charDefaults = map[string]bool{ // plain char is unsigned
	"amd64": false, "386": false, "loong64": false,
	"arm64": true, "riscv64": true, "ppc64le": true,
}

func charConfig(t *testing.T, arch string, c ctypes.CharSigning) (Config, bool) {
	t.Helper()
	tg, err := ctypes.TargetFor(arch)
	if err != nil {
		t.Fatal(err)
	}
	unsigned := charDefaults[arch]
	switch c {
	case ctypes.CharSigned:
		unsigned = false
	case ctypes.CharUnsigned:
		unsigned = true
	}
	return Config{Target: tg.WithPlainChar(c), NoStandardHeaders: true}, unsigned
}

func TestPlainCharOverridePerTarget(t *testing.T) {
	const src = `
char c;
signed char sc;
unsigned char uc;
#ifdef __CHAR_UNSIGNED__
_Static_assert((char)-1 > 0 && '\xe9' == 233);
#else
_Static_assert((char)-1 < 0 && '\xe9' == -23);
#endif
_Static_assert(_Generic((char)0, char: 1, signed char: 2, unsigned char: 3) == 1);
`
	for _, arch := range ctypes.Targets() {
		for _, c := range []ctypes.CharSigning{ctypes.CharDefault, ctypes.CharSigned, ctypes.CharUnsigned} {
			cfg, unsigned := charConfig(t, arch, c)
			if cfg.Target.PlainCharSigned() == unsigned {
				t.Errorf("%s/%d: PlainCharSigned() = %v, want %v", arch, c, cfg.Target.PlainCharSigned(), !unsigned)
			}
			u := parse(t, src, cfg)
			if u.HasErrors() {
				t.Fatalf("%s/%d: %v", arch, c, u.Diagnostics)
			}
			get := func(name string) ctypes.Type {
				s, ok := u.Lookup(name)
				if !ok {
					t.Fatalf("%s missing", name)
				}
				return s.Type
			}
			if get("c").Signed() == unsigned || get("sc").Signed() != true || get("uc").Signed() != false {
				t.Errorf("%s/%d: Signed() of char = %v, unsigned char expected %v", arch, c, get("c").Signed(), unsigned)
			}
			p, err := Preprocess(context.Background(), "t.c", []byte("#ifdef __CHAR_UNSIGNED__\nU\n#else\nS\n#endif\n"), cfg)
			if err != nil {
				t.Fatal(err)
			}
			var words []string
			for _, tok := range p.Tokens() {
				words = append(words, tok.Text)
			}
			want := "S"
			if unsigned {
				want = "U"
			}
			if got := strings.Join(words, ""); got != want {
				t.Errorf("%s/%d: __CHAR_UNSIGNED__ gave %q, want %q", arch, c, got, want)
			}
		}
	}
}

func TestPlainCharOverrideDoesNotMutate(t *testing.T) {
	base, _ := ctypes.TargetFor("arm64")
	over := base.WithPlainChar(ctypes.CharSigned)
	if base.PlainCharSigned() || !over.PlainCharSigned() {
		t.Fatal("WithPlainChar changed the receiver or ignored the flag")
	}
	if got := over.WithPlainChar(ctypes.CharDefault); !got.PlainCharSigned() {
		t.Fatal("CharDefault must leave the Target unchanged")
	}
	if got := over.WithPlainChar(ctypes.CharUnsigned); got.PlainCharSigned() {
		t.Fatal("CharUnsigned must win over an earlier CharSigned")
	}
}

// Parse sessions with different char flags run concurrently without sharing
// state (run with -race).
func TestPlainCharConcurrentSessions(t *testing.T) {
	const src = `
#ifdef __CHAR_UNSIGNED__
_Static_assert((char)200 == 200);
#else
_Static_assert((char)200 == -56);
#endif
char buf[4];
`
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	archs := ctypes.Targets()
	for i := 0; i < 72; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg, unsigned := charConfig(t, archs[i%len(archs)], []ctypes.CharSigning{ctypes.CharDefault, ctypes.CharSigned, ctypes.CharUnsigned}[(i/len(archs))%3])
			u, err := Parse(context.Background(), "t.c", []byte(src), cfg)
			if err != nil {
				errs <- err.Error()
				return
			}
			s, _ := u.Lookup("buf")
			if s.Type.Elem().Signed() == unsigned {
				errs <- "wrong char signedness in " + cfg.Target.Arch()
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
