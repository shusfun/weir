package xray

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/crypto/curve25519"
)

// GenerateRealityKey creates a fresh X25519 key pair encoded with unpadded
// URL-safe base64 for REALITY configuration.
func GenerateRealityKey() (privateKey, publicKey string, err error) {
	var scalar [curve25519.ScalarSize]byte
	if _, err := rand.Read(scalar[:]); err != nil {
		return "", "", fmt.Errorf("reality key: random scalar: %w", err)
	}
	pub, err := curve25519.X25519(scalar[:], curve25519.Basepoint)
	if err != nil {
		return "", "", fmt.Errorf("reality key: derive public: %w", err)
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(scalar[:]), enc.EncodeToString(pub), nil
}

// DeriveRealityPublicKey computes the unpadded URL-safe base64 X25519 public
// key corresponding to the given private key string.
func DeriveRealityPublicKey(privateKey string) (string, error) {
	enc := base64.RawURLEncoding
	scalar, err := enc.DecodeString(privateKey)
	if err != nil {
		return "", fmt.Errorf("reality key: decode private key: %w", err)
	}
	if len(scalar) != curve25519.ScalarSize {
		return "", fmt.Errorf("reality key: expected %d-byte scalar, got %d", curve25519.ScalarSize, len(scalar))
	}
	pub, err := curve25519.X25519(scalar, curve25519.Basepoint)
	if err != nil {
		return "", errors.New("reality key: x25519 derivation failed")
	}
	return enc.EncodeToString(pub), nil
}
