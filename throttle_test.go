package main

import "testing"

func TestThrottleKinds(t *testing.T) {
	cases := []struct {
		reasons []string
		want    throttleKind
	}{
		{[]string{"SW_POWER_CAP"}, throttlePower},
		{[]string{"HW_SLOWDOWN", "HW_THERMAL_SLOWDOWN"}, throttleThermal},
		{[]string{"HW_SLOWDOWN", "HW_THERMAL_SLOWDOWN", "SW_POWER_CAP"}, throttlePower | throttleThermal},
		{[]string{"HW_SLOWDOWN", "HW_POWER_BRAKE_SLOWDOWN"}, throttlePower},
		{[]string{"HW_SLOWDOWN", "SW_POWER_CAP"}, throttlePower | throttleOther},
		{[]string{"HW_SLOWDOWN"}, throttleOther},
	}
	for _, c := range cases {
		if got := throttleKinds(c.reasons); got != c.want {
			t.Errorf("throttleKinds(%v) = %d, want %d", c.reasons, got, c.want)
		}
	}
	if got := shadeColorFor(throttlePower | throttleThermal); got != "#3f253b" {
		t.Errorf("shadeColorFor(power|thermal) = %q, want #3f253b", got)
	}
}
