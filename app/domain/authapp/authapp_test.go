package authapp

import "testing"

func TestSafeReturnToKeepsSignInOnThisSite(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		"//evil.example", `/\evil.example`, "/\t/evil.example", "/\t\\evil.example", "/\n/evil.example", "/\r/evil.example",
		"/\x00/evil.example", "/\x7f/evil.example", "/x\\..\\..\\/evil.example", "https://evil.example", "javascript:alert(1)",
		"evil.example", " /x", "",
	} {
		if got := safeReturnTo(s); got != "/" {
			t.Errorf("safeReturnTo(%q) = %q, want /", s, got)
		}
	}
	for _, s := range []string{"/", "/projects", "/projects/01a2?tab=runs#top", "/a/b%2F%2Fc"} {
		if got := safeReturnTo(s); got != s {
			t.Errorf("safeReturnTo(%q) = %q, want it kept", s, got)
		}
	}
}
