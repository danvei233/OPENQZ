package master

import (
	"strings"
	"testing"
)

func TestImportedAdminPassword(t *testing.T) {
	// PHP's substr(md5('password'), 3, -3).
	const legacy = "dcc3b5aa765d61d8327deb882c"
	hash, err := WrapLegacyAdminPassword(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, legacy) || !adminPasswordMatches(" password ", hash) ||
		adminPasswordMatches("different", hash) || check("password", hash) {
		t.Fatal("legacy verifier is not isolated or does not preserve old login")
	}
	if _, err := WrapLegacyAdminPassword("abc"); err == nil {
		t.Fatal("accepted an invalid source hash")
	}
}
