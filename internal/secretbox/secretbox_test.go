package secretbox

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"testing"
)

func key() string {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return base64.StdEncoding.EncodeToString(k)
}

func TestBox(t *testing.T) {
	b, err := New(key())
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := b.Seal([]byte("glpat-secret"))
	if err != nil || bytes.Contains(sealed, []byte("glpat-secret")) {
		t.Fatalf("seal: %v", err)
	}
	if plain, err := b.Open(sealed); err != nil || string(plain) != "glpat-secret" {
		t.Errorf("open: %q, %v", plain, err)
	}
	again, _ := b.Seal([]byte("glpat-secret"))
	if bytes.Equal(sealed, again) {
		t.Error("each seal needs its own nonce")
	}
	other, _ := New(key())
	if _, err := other.Open(sealed); err == nil {
		t.Error("another key must not open it")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := b.Open(sealed); err == nil {
		t.Error("a changed secret must not open")
	}
	none, _ := New("")
	if _, err := none.Seal([]byte("x")); !errors.Is(err, ErrNoKey) {
		t.Errorf("without a key: %v", err)
	}
	if _, err := New("c2hvcnQ="); err == nil {
		t.Error("a short key must be refused")
	}
}

func TestDerive(t *testing.T) {
	key := []byte("test-secret-key-0123456789abcdef")
	if a, b := Derive(key, "zunft code reads"), Derive(key, "zunft code reads"); !bytes.Equal(a, b) {
		t.Error("the same key and purpose must give the same token")
	}
	if bytes.Equal(Derive(key, "zunft code reads"), Derive(key, "zunft worker model calls")) {
		t.Error("a different purpose must give a different token")
	}
	if bytes.Equal(Derive(key, "x"), Derive([]byte("y"), "x")) {
		t.Error("a different key must give a different token")
	}
	// The tokens the two hand-rolled derivations made: a reader learns nothing without the
	// key, but a change to Derive must not silently invalidate what is out.
	if got := hex.EncodeToString(Derive(key, "zunft worker model calls")); got != "0d2e5816ed1d2f4ac7e146746ceca520f62a58bf4c654d2be457e35a8836b739" {
		t.Errorf("worker token = %s", got)
	}
	if got := hex.EncodeToString(Derive(key, "zunft code reads")); got != "79f5f6900af2b796474e2e259fb5f30fe9f36b2f74c89f8aaf8c8b20e56c4988" {
		t.Errorf("code-read token = %s", got)
	}
}
