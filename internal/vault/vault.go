// Package vault encrypts and decrypts markdown documents with a password.
//
// Encrypted files use a small self-describing binary format:
//
//	offset  size  field
//	0       8     magic "CRYPTELL"
//	8       1     format version (currently 1)
//	9       1     KDF id (1 = Argon2id)
//	10      4     Argon2 time cost (iterations), big endian
//	14      4     Argon2 memory cost in KiB, big endian
//	18      1     Argon2 parallelism (threads)
//	19      16    random salt
//	35      12    random AES-GCM nonce
//	47      ...   AES-256-GCM ciphertext followed by the 16-byte tag
//
// The 47-byte header is authenticated as additional data, so tampering with
// the KDF parameters, salt or nonce makes decryption fail. A fresh salt and
// nonce are generated on every encryption, so saving the same document twice
// never produces the same ciphertext.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	// Magic identifies an encrypted Cryptelligence file.
	Magic = "CRYPTELL"
	// Extension is appended to a markdown file name when it is encrypted.
	Extension = ".enc"

	formatVersion = 1
	kdfArgon2id   = 1

	saltSize   = 16
	nonceSize  = 12
	keySize    = 32 // AES-256
	headerSize = len(Magic) + 1 + 1 + 4 + 4 + 1 + saltSize + nonceSize
	tagSize    = 16

	// Upper bounds for KDF parameters read from a file. They protect against
	// a crafted header asking for absurd amounts of memory or time.
	maxTime      = 64
	maxMemoryKiB = 4 * 1024 * 1024 // 4 GiB
)

// Params are the Argon2id cost parameters.
type Params struct {
	Time      uint32 // number of passes over memory
	MemoryKiB uint32 // memory in KiB
	Threads   uint8  // degree of parallelism
}

// DefaultParams follows the RFC 9106 "second recommended" option:
// 3 passes over 64 MiB with 4 lanes.
var DefaultParams = Params{Time: 3, MemoryKiB: 64 * 1024, Threads: 4}

var (
	// ErrNotEncrypted is returned when data does not start with the magic header.
	ErrNotEncrypted = errors.New("not an encrypted Cryptelligence file")
	// ErrUnsupported is returned for unknown format versions or KDFs.
	ErrUnsupported = errors.New("unsupported encrypted file version")
	// ErrCorrupt is returned when the file is truncated or its header is invalid.
	ErrCorrupt = errors.New("encrypted file is corrupted")
	// ErrDecrypt is returned when authentication fails. With AES-GCM a wrong
	// password and a modified file are indistinguishable by design.
	ErrDecrypt = errors.New("wrong password or file has been modified")
	// ErrEmptyPassword is returned when encrypting with an empty password.
	ErrEmptyPassword = errors.New("password must not be empty")
)

// IsEncrypted reports whether data starts with the Cryptelligence magic header.
func IsEncrypted(data []byte) bool {
	return len(data) >= len(Magic) && string(data[:len(Magic)]) == Magic
}

// Encrypt encrypts plaintext with a key derived from password using DefaultParams.
func Encrypt(plaintext, password []byte) ([]byte, error) {
	return EncryptWithParams(plaintext, password, DefaultParams)
}

// EncryptWithParams encrypts plaintext with explicit Argon2id parameters.
func EncryptWithParams(plaintext, password []byte, p Params) ([]byte, error) {
	if len(password) == 0 {
		return nil, ErrEmptyPassword
	}
	if err := p.validate(); err != nil {
		return nil, err
	}

	header := make([]byte, headerSize)
	off := copy(header, Magic)
	header[off] = formatVersion
	header[off+1] = kdfArgon2id
	binary.BigEndian.PutUint32(header[off+2:], p.Time)
	binary.BigEndian.PutUint32(header[off+6:], p.MemoryKiB)
	header[off+10] = p.Threads
	salt := header[off+11 : off+11+saltSize]
	nonce := header[off+11+saltSize : off+11+saltSize+nonceSize]
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generating salt: %w", err)
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generating nonce: %w", err)
	}

	key := deriveKey(password, salt, p)
	defer Wipe(key)
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}

	out := make([]byte, headerSize, headerSize+len(plaintext)+tagSize)
	copy(out, header)
	return aead.Seal(out, nonce, plaintext, header), nil
}

// Decrypt authenticates and decrypts data produced by Encrypt.
func Decrypt(data, password []byte) ([]byte, error) {
	if !IsEncrypted(data) {
		return nil, ErrNotEncrypted
	}
	if len(data) < headerSize+tagSize {
		return nil, ErrCorrupt
	}
	off := len(Magic)
	if data[off] != formatVersion || data[off+1] != kdfArgon2id {
		return nil, ErrUnsupported
	}
	p := Params{
		Time:      binary.BigEndian.Uint32(data[off+2:]),
		MemoryKiB: binary.BigEndian.Uint32(data[off+6:]),
		Threads:   data[off+10],
	}
	if err := p.validate(); err != nil {
		return nil, ErrCorrupt
	}
	header := data[:headerSize]
	salt := header[off+11 : off+11+saltSize]
	nonce := header[off+11+saltSize:]

	key := deriveKey(password, salt, p)
	defer Wipe(key)
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	plaintext, err := aead.Open(nil, nonce, data[headerSize:], header)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

func (p Params) validate() error {
	switch {
	case p.Time < 1 || p.Time > maxTime:
		return fmt.Errorf("argon2 time cost %d out of range", p.Time)
	case p.MemoryKiB < 8*uint32(p.Threads) || p.MemoryKiB > maxMemoryKiB:
		return fmt.Errorf("argon2 memory cost %d KiB out of range", p.MemoryKiB)
	case p.Threads < 1:
		return errors.New("argon2 parallelism must be at least 1")
	}
	return nil
}

func deriveKey(password, salt []byte, p Params) []byte {
	return argon2.IDKey(password, salt, p.Time, p.MemoryKiB, p.Threads, keySize)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Wipe overwrites b with zeros. Go cannot guarantee that no other copies of
// secret material exist in memory, but this limits how long they linger.
func Wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// EncryptedName returns the file name used for the encrypted copy of path,
// e.g. "notes.md" -> "notes.md.enc".
func EncryptedName(path string) string {
	return path + Extension
}

// DecryptedName returns the file name used for a decrypted copy of path:
// "notes.md.enc" -> "notes.md". An encrypted file without the .enc extension
// gets a name that cannot collide with itself: "notes.md" -> "notes.decrypted.md",
// "secret" -> "secret.md".
func DecryptedName(path string) string {
	if base, ok := strings.CutSuffix(path, Extension); ok && filepath.Base(path) != Extension {
		return base
	}
	if base, ok := strings.CutSuffix(path, ".md"); ok {
		return base + ".decrypted.md"
	}
	return path + ".md"
}

// WriteFileAtomic writes data to a temporary file in the same directory and
// renames it over path, so a crash or full disk never leaves a half-written
// document behind. An existing file's permissions are preserved; new files
// get perm.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
