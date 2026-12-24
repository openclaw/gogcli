package cmd

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestDocsFetchPrivateACL(t *testing.T) {
	sid, err := windows.StringToSid("S-1-5-21-1-2-3-1001")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		grants string
		want   bool
	}{
		{"(A;;FA;;;SY)(A;;FA;;;BA)", true},
		{"(A;;FR;;;WD)", false},
		{"(A;;FW;;;BU)", false},
	} {
		sd, parseErr := windows.SecurityDescriptorFromString("O:" + sid.String() + "D:P(A;;FA;;;" + sid.String() + ")" + tc.grants)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		if docsFetchPrivateACL(sd, sid, false) != tc.want {
			t.Errorf("wrong permissions verdict for %s", tc.grants)
		}
	}
	admin, err := windows.SecurityDescriptorFromString("O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	if docsFetchPrivateACL(admin, sid, false) || !docsFetchPrivateACL(admin, sid, true) {
		t.Fatal("administrator ownership should require an elevated token")
	}
}
