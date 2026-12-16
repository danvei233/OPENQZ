package master

import (
	"crypto/md5" // Compatibility with the old QZ administrator password verifier.
	"encoding/hex"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"openqz/domain"
)

const legacyAdminPasswordPrefix = "qz-admin-v1:"

// WrapLegacyAdminPassword protects the legacy verifier with bcrypt at import.
// Administrators can replace it with a normal password through the UI.
func WrapLegacyAdminPassword(legacy string) (string, error) {
	if _, err := hex.DecodeString(legacy); err != nil || len(legacy) != 26 {
		return "", domain.ErrAdminVerifier
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(strings.ToLower(legacy)), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return legacyAdminPasswordPrefix + string(hash), nil
}

func adminPasswordMatches(password, hash string) bool {
	if encoded, ok := strings.CutPrefix(hash, legacyAdminPasswordPrefix); ok {
		raw := md5.Sum([]byte(strings.Trim(password, " \t\n\r\x00\v")))
		return check(hex.EncodeToString(raw[:])[3:29], encoded)
	}
	return check(password, hash)
}
