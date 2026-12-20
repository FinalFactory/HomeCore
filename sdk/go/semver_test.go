package sdk

import "testing"

func TestCheckCoreVersion(t *testing.T) {
	cases := []struct {
		core       string
		constraint string
		want       CoreCompatibility
	}{
		{"0.2.1", "", CoreCompatOK},
		{"0.2.1", ">=0.2.0 <0.3.0", CoreCompatOK},
		{"v0.2.0", ">=0.2.0 <0.3.0", CoreCompatOK},
		{"0.1.9", ">=0.2.0 <0.3.0", CoreCompatTooLow},
		{"0.2.0-rc.1", ">=0.2.0 <0.3.0", CoreCompatTooLow},
		{"0.3.0", ">=0.2.0 <0.3.0", CoreCompatTooHigh},
		{"0.3.0", ">=0.2.0, <=0.2.9", CoreCompatTooHigh},
		{"0.2.5", "^0.2.0", CoreCompatOK},
		{"0.3.0", "^0.2.0", CoreCompatTooHigh},
		{"0.1.5", "^0.2.0", CoreCompatTooLow},
		{"0.2.1", "=0.2.1", CoreCompatOK},
		{"0.2.0", "=0.2.1", CoreCompatTooLow},
		{"0.2.2", "=0.2.1", CoreCompatTooHigh},
	}
	for _, tc := range cases {
		got, err := CheckCoreVersion(tc.core, tc.constraint)
		if err != nil {
			t.Fatalf("CheckCoreVersion(%q, %q) unexpected err: %v", tc.core, tc.constraint, err)
		}
		if got != tc.want {
			t.Errorf("CheckCoreVersion(%q, %q) = %q, want %q", tc.core, tc.constraint, got, tc.want)
		}
	}
	if err := ValidateCoreVersionConstraint("not-a-range"); err == nil {
		t.Fatal("expected invalid constraint to fail")
	}
}
