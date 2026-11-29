package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Cheap parameters keep the tests fast; the format is identical.
var testParams = Params{Time: 1, MemoryKiB: 64, Threads: 1}

func TestRoundTrip(t *testing.T) {
	plain := []byte("# Secret notes\n\nThe treasure is buried under the **old oak**.\n")
	pw := []byte("correct horse battery staple")

	enc, err := EncryptWithParams(plain, pw, testParams)
	if err != nil {
		t.Fatal(err)
	}
	if !IsEncrypted(enc) {
		t.Fatal("output is not recognised as encrypted")
	}
	if bytes.Contains(enc, []byte("treasure")) {
		t.Fatal("ciphertext contains plaintext")
	}

	got, err := Decrypt(enc, pw)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip mismatch: %q", got)
	}
}

func TestDefaultParamsRoundTrip(t *testing.T) {
	enc, err := Encrypt([]byte("hello"), []byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decrypt(enc, []byte("pw"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestEmptyPlaintext(t *testing.T) {
	enc, err := EncryptWithParams(nil, []byte("pw"), testParams)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decrypt(enc, []byte("pw"))
	if err != nil || len(got) != 0 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestWrongPassword(t *testing.T) {
	enc, _ := EncryptWithParams([]byte("data"), []byte("right"), testParams)
	if _, err := Decrypt(enc, []byte("wrong")); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("expected ErrDecrypt, got %v", err)
	}
}

func TestTamperingIsDetected(t *testing.T) {
	enc, _ := EncryptWithParams([]byte("data that matters"), []byte("pw"), testParams)
	for _, i := range []int{
		10,             // KDF time cost (header is authenticated)
		20,             // salt
		40,             // nonce
		headerSize + 1, // ciphertext
		len(enc) - 1,   // tag
	} {
		bad := bytes.Clone(enc)
		bad[i] ^= 0x01
		if _, err := Decrypt(bad, []byte("pw")); err == nil {
			t.Errorf("flipping byte %d was not detected", i)
		}
	}
}

func TestFreshSaltAndNonce(t *testing.T) {
	a, _ := EncryptWithParams([]byte("same"), []byte("pw"), testParams)
	b, _ := EncryptWithParams([]byte("same"), []byte("pw"), testParams)
	if bytes.Equal(a, b) {
		t.Fatal("two encryptions of the same input are identical")
	}
}

func TestRejectsBadInput(t *testing.T) {
	if _, err := Decrypt([]byte("# just markdown"), []byte("pw")); !errors.Is(err, ErrNotEncrypted) {
		t.Errorf("plain markdown: got %v", err)
	}
	if _, err := Decrypt([]byte(Magic+"\x01"), []byte("pw")); !errors.Is(err, ErrCorrupt) {
		t.Errorf("truncated: got %v", err)
	}
	enc, _ := EncryptWithParams([]byte("x"), []byte("pw"), testParams)
	bad := bytes.Clone(enc)
	bad[len(Magic)] = 99
	if _, err := Decrypt(bad, []byte("pw")); !errors.Is(err, ErrUnsupported) {
		t.Errorf("unknown version: got %v", err)
	}
	bad = bytes.Clone(enc)
	bad[14], bad[15], bad[16], bad[17] = 0xff, 0xff, 0xff, 0xff // absurd memory cost
	if _, err := Decrypt(bad, []byte("pw")); !errors.Is(err, ErrCorrupt) {
		t.Errorf("absurd params: got %v", err)
	}
	if _, err := Encrypt([]byte("x"), nil); !errors.Is(err, ErrEmptyPassword) {
		t.Errorf("empty password: got %v", err)
	}
}

func TestNames(t *testing.T) {
	cases := []struct{ in, enc, dec string }{
		{"notes.md", "notes.md.enc", "notes.decrypted.md"},
		{"notes.md.enc", "notes.md.enc.enc", "notes.md"},
		{"secret", "secret.enc", "secret.md"},
	}
	for _, c := range cases {
		if got := EncryptedName(c.in); got != c.enc {
			t.Errorf("EncryptedName(%q) = %q, want %q", c.in, got, c.enc)
		}
		if got := DecryptedName(c.in); got != c.dec {
			t.Errorf("DecryptedName(%q) = %q, want %q", c.in, got, c.dec)
		}
	}
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "doc.md")
	if err := WriteFileAtomic(p, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(p, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "two" {
		t.Fatalf("got %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}
