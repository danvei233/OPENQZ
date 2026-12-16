package managednode

import "testing"

func TestHostTemplatesPlatformAndAmbiguity(t *testing.T) {
	image := func(id int64, name string) mediaItem {
		return mediaItem{ID: id, Name: name, GuestOS: "linux", Kind: "image", Generation: 2, VirtualSize: 10 << 30}
	}
	items := []mediaItem{image(1, "debian12-guest.qcow2"), image(2, "ubuntu22-guest.vhdx"), image(3, "other.vhdx"), image(4, "dup-guest.vhdx"), image(5, "DUP-guest.vhdx"), image(0, "unfinished-guest.vhdx")}
	for platform, id := range map[string]string{"hyperv": "media-2", "kvm": "media-1"} {
		rows := hostTemplates(items, platform)
		if len(rows) != 1 || rows[0].ID != id {
			t.Fatal(rows)
		}
	}
}
