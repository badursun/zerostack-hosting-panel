package forms

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"hash"
)

func hmacNew(key []byte) hash.Hash { return hmac.New(sha256.New, key) }
func hexEncode(b []byte) string    { return hex.EncodeToString(b) }
