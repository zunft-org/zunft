package core

import "crypto/rand"

// RandomBytes returns n cryptographically random bytes. Callers format them as they see fit
// (a token's letters, an OIDC state's base64); this one place checks that the source worked.
func RandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	return b, err
}
