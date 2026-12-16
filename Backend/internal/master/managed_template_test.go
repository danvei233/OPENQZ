package master

import "testing"

func TestManagedTemplatePlatform(t *testing.T) {
	for _, v := range []struct {
		platform, name string
		ok             bool
	}{
		{"kvm", "debian13-guest.qcow2", true}, {"hyperv", "WIN-guest.VHDX", true}, {"kvm", "win-guest.vhdx", false}, {"hyperv", "debian-guest.qcow2", false}, {"kvm", "debian13.qcow2", false}, {"", "debian13-guest.qcow2", false},
	} {
		if ManagedTemplate(v.platform, v.name) != v.ok {
			t.Errorf("unexpected template selection: %+v", v)
		}
	}
}
