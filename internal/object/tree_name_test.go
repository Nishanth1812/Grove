package object

import (
	"math/rand"
	"strings"
	"testing"
)

// Plain names skip the full check, so they have to get the same answer as it.
func TestPlainNamesAgreeWithTheFullCheck(t *testing.T) {
	parts := []string{"a", "A", "c", "o", "n", "m", "u", "x", "l", "p", "t", "g", "i", "con", "Nul", "aux", "com", "lpt", "conin", "conout", "grove", "git", "0", "1", "9", "$", "¹", ".", " ", ":", "~", "/", `\`, "-", "_", "\x00", "\t", "\x7f", "é", "\u200c"}
	rng := rand.New(rand.NewSource(1))
	for range 200000 {
		var b strings.Builder
		for range 1 + rng.Intn(4) {
			b.WriteString(parts[rng.Intn(len(parts))])
		}
		name := b.String()
		if got, want := ValidateEntryName(name), checkName(name); (got == nil) != (want == nil) {
			t.Fatalf("%q: got %v, the full check says %v", name, got, want)
		}
	}
}
