// Package ids tạo ID ngẫu nhiên dạng text, đủ dài để không đoán được và không cần extension UUID.
package ids

import (
	"crypto/rand"
	"encoding/hex"
)

// New trả về "<prefix>_<32 hex>" (16 byte ngẫu nhiên từ crypto/rand).
func New(prefix string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("ids: crypto/rand failed: " + err.Error())
	}
	if prefix == "" {
		return hex.EncodeToString(b[:])
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}
