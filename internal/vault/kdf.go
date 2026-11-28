package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
	"io"

	"golang.org/x/crypto/argon2"
)

const (
	rhkMagic   = "RHK1"
	rhkSaltLen = 16
	rhkNonce   = 12
	rhkTime    = 3
	rhkMemory  = 64 * 1024
	rhkThreads = 2
	rhkKeyLen  = 32
)

var rhkAAD = []byte("routehelm-rhk1")

// SealWithPassphrase encrypts plaintext with Argon2id + AES-256-GCM using the RHK1 envelope.
func SealWithPassphrase(plain []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, fmt.Errorf("%w: passphrase cannot be empty", ErrInvalidBackup)
	}
	salt := make([]byte, rhkSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate kdf salt: %w", err)
	}
	key := argon2.IDKey([]byte(passphrase), salt, rhkTime, rhkMemory, rhkThreads, rhkKeyLen)
	defer zeroBytes(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	ct := gcm.Seal(nil, nonce, plain, rhkAAD)

	out := make([]byte, 0, len(rhkMagic)+len(salt)+len(nonce)+len(ct))
	out = append(out, []byte(rhkMagic)...)
	out = append(out, salt...)
	out = append(out, nonce...)
	out = append(out, ct...)
	return out, nil
}

// OpenWithPassphrase decrypts an RHK1 Argon2id + AES-256-GCM envelope.
func OpenWithPassphrase(blob []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, fmt.Errorf("%w: passphrase cannot be empty", ErrInvalidBackup)
	}
	headerLen := len(rhkMagic) + rhkSaltLen + rhkNonce
	if len(blob) <= headerLen {
		return nil, fmt.Errorf("%w: invalid RHK1 payload: too short", ErrInvalidBackup)
	}
	if string(blob[:len(rhkMagic)]) != rhkMagic {
		return nil, fmt.Errorf("%w: invalid RHK1 magic header", ErrInvalidBackup)
	}
	salt := blob[len(rhkMagic) : len(rhkMagic)+rhkSaltLen]
	nonce := blob[len(rhkMagic)+rhkSaltLen : headerLen]
	ct := blob[headerLen:]

	key := argon2.IDKey([]byte(passphrase), salt, rhkTime, rhkMemory, rhkThreads, rhkKeyLen)
	defer zeroBytes(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, ct, rhkAAD)
	if err != nil {
		return nil, fmt.Errorf("%w: decrypt RHK1 payload: %v", ErrInvalidBackup, err)
	}
	return plain, nil
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
