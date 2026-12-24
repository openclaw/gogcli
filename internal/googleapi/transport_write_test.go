package googleapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestRetryTransportServerErrorRequestCounts(t *testing.T) {
	for _, tc := range []struct {
		method string
		url    string
		want   int
	}{
		{http.MethodPost, "https://gmail.googleapis.com/gmail/v1/users/me/messages/send", 1},
		{http.MethodPost, "https://chat.googleapis.com/v1/spaces/id/messages", 1},
		{http.MethodPost, "https://www.googleapis.com/drive/v3/files", 1},
		{http.MethodPost, "https://sheets.googleapis.com/v4/spreadsheets/id:batchUpdate", 1},
		{http.MethodPost, "https://docs.googleapis.com/v1/documents/id:batchUpdate", 1},
		{http.MethodPatch, "https://www.googleapis.com/calendar/v3/calendars/id/events/id", 1},
		{http.MethodGet, "https://www.googleapis.com/drive/v3/files", 2},
		{http.MethodHead, "https://www.googleapis.com/drive/v3/files/id", 2},
		{http.MethodPost, "https://www.googleapis.com/calendar/v3/freeBusy", 2},
		{http.MethodPost, "https://gmail.googleapis.com/gmail/v1/users/me/messages/batchModify", 2},
		{http.MethodPost, "https://example.org/gmail/v1/users/me/messages/batchModify", 1},
		{http.MethodPost, "https://chat.googleapis.com/v1/spaces/id/messages?requestId=abc", 2},
		{http.MethodPost, "https://chat.googleapis.com/v1/spaces/id/messages?requestId=", 1},
		{http.MethodPost, "https://sheets.googleapis.com/v4/spreadsheets/id/developerMetadata:search", 2},
		{http.MethodPost, "https://sheets.googleapis.com/v4/spreadsheets/id:batchUpdate?requestId=abc", 1},
		{http.MethodPost, "https://places.googleapis.com/v1/places:searchText", 2},
		{http.MethodPost, "https://logging.googleapis.com/v2/entries:list", 2},
		{http.MethodPost, "https://logging.googleapis.com/v2/entries:write", 1},
		{http.MethodPost, "https://analyticsdata.googleapis.com/v1beta/properties/42:checkCompatibility", 2},
		{http.MethodPut, "https://sheets.googleapis.com/v4/spreadsheets/id/values/A1", 2},
		{http.MethodDelete, "https://www.googleapis.com/drive/v3/files/id", 2},
	} {
		t.Run(tc.method+" "+tc.url, func(t *testing.T) {
			calls := 0
			rt := NewRetryTransport(roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					return newTestResponse(http.StatusServiceUnavailable, "unavailable"), nil
				}

				return newTestResponse(http.StatusOK, "ok"), nil
			}))
			recordBackoff(rt)

			req, err := http.NewRequestWithContext(t.Context(), tc.method, tc.url, strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}

			resp, err := rt.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}

			defer resp.Body.Close()

			if calls != tc.want || (resp.StatusCode == http.StatusOK) != (tc.want == 2) {
				t.Fatalf("got %d calls and HTTP %d, want %d calls", calls, resp.StatusCode, tc.want)
			}
		})
	}
}
