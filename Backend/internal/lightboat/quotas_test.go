package lightboat

import (
	"net/url"
	"testing"
)

func TestCreateQuotaAliases(t *testing.T) {
	for _, pair := range [][2]string{{"snapshot", "snapshot_num"}, {"backups", "backup_num"}, {"port_num", "nat_port_num"}} {
		primary, alias := pair[0], pair[1]
		for _, key := range pair {
			f := url.Values{key: {"0"}}
			if err := normalizeCreateQuotas(f); err != nil {
				t.Fatal(err)
			}
			if n, err := integer(f, primary, 30, 0, 1000); err != nil || n != 0 || f.Has(alias) {
				t.Fatalf("%s: explicit zero lost: %v, %v", key, f, err)
			}
		}
		if err := normalizeCreateQuotas(url.Values{primary: {"0"}, alias: {"3"}}); err == nil {
			t.Fatalf("accepted conflicting %s and %s", primary, alias)
		}
	}
	f := url.Values{"snapshot_num": {"4"}, "backup_num": {"2"}}
	if err := normalizeCreateQuotas(f); err != nil || f.Encode() != "backups=2&snapshot=4" {
		t.Fatalf("noncanonical quotas or changed absent port: %s, %v", f.Encode(), err)
	}
}
