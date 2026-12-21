package cmd

import "testing"

func requireUsageError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error")
	}
	if got := ExitCode(err); got != 2 {
		t.Fatalf("ExitCode = %d, want 2 (err=%v)", got, err)
	}
}

type calendarOptionCase struct {
	input, want string
	wantErr     bool
}

func checkCalendarOption(t *testing.T, validate func(string) (string, error), cases []calendarOptionCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			got, err := validate(tc.input)
			if tc.wantErr {
				requireUsageError(t, err)
			} else if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("validate(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestValidateColorID(t *testing.T) {
	checkCalendarOption(t, validateColorId, []calendarOptionCase{
		{"1", "1", false},
		{"3", "3", false},
		{"11", "11", false},
		{"0", "", true},
		{"12", "", true},
		{"", "", false},
		{"abc", "", true},
	})
}

func TestValidateCalendarColorID(t *testing.T) {
	checkCalendarOption(t, validateCalendarColorId, []calendarOptionCase{
		{"", "", false},
		{" 1 ", "1", false},
		{"24", "24", false},
		{"0", "", true},
		{"25", "", true},
		{"nope", "", true},
	})
}

func TestValidateVisibility(t *testing.T) {
	checkCalendarOption(t, validateVisibility, []calendarOptionCase{
		{"default", "default", false},
		{"public", "public", false},
		{"Public", "public", false},
		{"private", "private", false},
		{"confidential", "confidential", false},
		{"DEFAULT", "default", false},
		{"", "", false},
		{"invalid", "", true},
	})
}

func TestValidateTransparency(t *testing.T) {
	checkCalendarOption(t, validateTransparency, []calendarOptionCase{
		{"opaque", "opaque", false},
		{"transparent", "transparent", false},
		{"busy", "opaque", false},
		{"free", "transparent", false},
		{"OPAQUE", "opaque", false},
		{"", "", false},
		{"invalid", "", true},
	})
}

func TestValidateSendUpdates(t *testing.T) {
	checkCalendarOption(t, validateSendUpdates, []calendarOptionCase{
		{"all", "all", false},
		{"externalOnly", "externalOnly", false},
		{"externalonly", "externalOnly", false},
		{"none", "none", false},
		{"ALL", "all", false},
		{"", "", false},
		{"invalid", "", true},
	})
}
