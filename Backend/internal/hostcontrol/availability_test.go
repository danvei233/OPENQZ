package hostcontrol

import "testing"

func TestAvailabilityExcludesGaps(t *testing.T) {
	const now = 400 * 86400
	a := summarize([]Hour{{Stamp: now - 86400, Checks: 120, Up: 80, Incidents: 1}, {Stamp: now - 7200, Checks: 120, Up: 119, Incidents: 1}, {Stamp: now, Checks: 1, Up: 1, Last: now + 10, Online: true}}, now)
	if a.Stats[0].Checks != 121 || a.Stats[0].Up != 120 || a.Stats[0].Incidents != 1 || a.Stats[1].Up != 200 || a.Hours[22].Checks != 0 || !a.Online {
		t.Fatal(a)
	}
}
