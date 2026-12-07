package nyancc

import (
	"testing"
)

// 6.10.10.2: mandatory macros and their types and values.
func TestAudit6xMandatoryMacrosInProgram(t *testing.T) {
	auditRun(t, `
static_assert(__STDC__ == 1);
static_assert(__STDC_VERSION__ == 202311L);
static_assert(_Generic(__STDC_VERSION__, long: 1, default: 0));
static_assert(__STDC_UTF_16__ == 1 && __STDC_UTF_32__ == 1);
static_assert(__STDC_EMBED_NOT_FOUND__ == 0 && __STDC_EMBED_FOUND__ == 1 && __STDC_EMBED_EMPTY__ == 2);
static_assert(_Generic(__LINE__, int: 1, default: 0));
static_assert(sizeof(__DATE__) == 12 && sizeof(__TIME__) == 9);
#line 42 "renamed.c"
static_assert(__LINE__ == 42);
static_assert(sizeof(__FILE__) == sizeof("renamed.c"));
static_assert(__STDC_HOSTED__ == 0 || __STDC_HOSTED__ == 1);
int f(void) { return __DATE__[3] == ' ' && __DATE__[6] == ' ' && __TIME__[2] == ':' && __TIME__[5] == ':' ? __LINE__ : 0; }
`, 45)
}
