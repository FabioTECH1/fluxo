package nginx

import "testing"

func TestServiceStatus(t *testing.T) {
	for _, tc := range []struct{ active, sub, job, want string }{
		{"inactive", "dead", "", "stopped"}, {"failed", "failed", "", "failed"}, {"active", "running", "", "running"},
		{"inactive", "dead", "97", "busy"}, {"failed", "failed", "12", "busy"}, {"active", "dead", "", "unknown"},
	} {
		raw := "LoadState=loaded\nActiveState=" + tc.active + "\nSubState=" + tc.sub + "\nJob=" + tc.job + "\n"
		if got := serviceStatus(raw); got != tc.want {
			t.Errorf("%q: got %s, want %s", raw, got, tc.want)
		}
	}
	for _, raw := range []string{"", "LoadState=loaded\nActiveState=inactive\nSubState=dead", "LoadState=masked\nActiveState=inactive\nSubState=dead\nJob=", "LoadState=loaded\nActiveState=inactive\nSubState=dead\nJob=3\nJob="} {
		if serviceStatus(raw) != "unknown" {
			t.Errorf("accepted invalid state %q", raw)
		}
	}
}
