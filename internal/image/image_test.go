package image

import "testing"

func TestProvisionPercentOnlyGoesUpThroughABuild(t *testing.T) {
	lines := []string{
		"provisioning alpine 3.24.3",
		"setting the clock",
		"installing packages",
		"installing packages (1 of 345)",
		"installing packages (172 of 345)",
		"installing packages (345 of 345)",
		"creating the bot user",
		"installing the session",
		"retiring cloud-init",
		"done",
	}
	last := pctUnpacked
	for _, l := range lines {
		got := provisionPercent(l)
		if got < last || got >= pctFlatten {
			t.Fatalf("%q is at %d%%, after %d%%", l, got, last)
		}
		last = got
	}
	if got := provisionPercent("installing packages (172 of 345)"); got < 60 || got > 66 {
		t.Fatalf("halfway through the packages is at %d%%", got)
	}
}
