package clientproto

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
)

// Request authentication headers and clock skew limit for device requests.
const (
	HeaderDevice    = "X-Weir-Device"
	HeaderTimestamp = "X-Weir-Timestamp"
	HeaderNonce     = "X-Weir-Nonce"
	HeaderSignature = "X-Weir-Signature"
	MaxClockSkew    = 120 // 秒
)

// ValidNonce checks whether nonce has length 16..64 and contains only [A-Za-z0-9_-].
func ValidNonce(nonce string) bool {
	if len(nonce) < 16 || len(nonce) > 64 {
		return false
	}
	for i := 0; i < len(nonce); i++ {
		c := nonce[i]
		ok := (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// PairSigningString builds the canonical bytes signed during device pairing.
func PairSigningString(code, publicKey string) []byte {
	return []byte("weir-client-pair-v1\n" + code + "\n" + publicKey)
}

// RequestSigningString builds the canonical bytes signed for authenticated device requests.
// path must exclude the query string.
func RequestSigningString(method, path string, deviceID, timestamp int64, nonce string, body []byte) []byte {
	sum := sha256.Sum256(body)
	return []byte("weir-client-v1\n" +
		method + "\n" +
		path + "\n" +
		strconv.FormatInt(deviceID, 10) + "\n" +
		strconv.FormatInt(timestamp, 10) + "\n" +
		nonce + "\n" +
		hex.EncodeToString(sum[:]))
}

// SignRequest signs an authenticated device request and returns the base64(std) signature.
func SignRequest(priv ed25519.PrivateKey, method, path string, deviceID, timestamp int64, nonce string, body []byte) string {
	msg := RequestSigningString(method, path, deviceID, timestamp, nonce, body)
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, msg))
}
