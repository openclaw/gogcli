package caldav

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	return &Client{HTTP: srv.Client(), BaseURL: srv.URL + "/caldav/v2"}
}

func TestGetAndPutEventUseUIDResourceName(t *testing.T) {
	var putBody, putType string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/caldav/v2/cal@group.calendar.google.com/events/uid-1@google.com.ics" {
			t.Errorf("path = %q", r.URL.Path)
		}

		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, seriesICS)
		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			putBody, putType = string(data), r.Header.Get("Content-Type")

			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	})

	ics, err := client.GetEvent(context.Background(), "cal@group.calendar.google.com", "uid-1@google.com")
	if err != nil || ics != seriesICS {
		t.Fatalf("GetEvent = %q, %v", ics, err)
	}

	if err := client.PutEvent(context.Background(), "cal@group.calendar.google.com", "uid-1@google.com", "BODY"); err != nil {
		t.Fatal(err)
	}

	if putBody != "BODY" || !strings.HasPrefix(putType, "text/calendar") {
		t.Fatalf("PUT body %q type %q", putBody, putType)
	}
}

func TestStatusErrors(t *testing.T) {
	status := http.StatusForbidden

	client := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `<D:error xmlns:D="DAV:"/>`)
	})
	if _, err := client.GetEvent(context.Background(), "c", "u"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("403 error = %v", err)
	}

	if err := client.Check(context.Background(), "c"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Check 403 error = %v", err)
	}
	status = http.StatusNotFound

	if _, err := client.GetEvent(context.Background(), "c", "u"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404 error = %v", err)
	}
	status = http.StatusPreconditionFailed

	if err := client.PutEvent(context.Background(), "c", "u", "x"); err == nil || !strings.Contains(err.Error(), "412") {
		t.Fatalf("412 error = %v", err)
	}
}

func TestCheckSendsPropfindDepthZero(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" || r.Header.Get("Depth") != "0" || r.URL.Path != "/caldav/v2/c/events/" {
			t.Errorf("request = %s %s depth %q", r.Method, r.URL.Path, r.Header.Get("Depth"))
		}

		w.WriteHeader(http.StatusMultiStatus)
	})
	if err := client.Check(context.Background(), "c"); err != nil {
		t.Fatal(err)
	}
}

func TestQueryParsesMultistatus(t *testing.T) {
	var body string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "REPORT" || r.Header.Get("Depth") != "1" {
			t.Errorf("request = %s depth %q", r.Method, r.Header.Get("Depth"))
		}
		data, _ := io.ReadAll(r.Body)
		body = string(data)

		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:caldav="urn:ietf:params:xml:ns:caldav">
 <D:response><D:href>/caldav/v2/c/events/a.ics</D:href>
  <D:propstat><D:status>HTTP/1.1 200 OK</D:status><D:prop>
   <caldav:calendar-data>BEGIN:VCALENDAR
BEGIN:VEVENT
UID:a@google.com
SUMMARY:Tom &amp; Jerry
END:VEVENT
END:VCALENDAR
</caldav:calendar-data></D:prop></D:propstat></D:response>
 <D:response><D:href>/caldav/v2/c/events/b.ics</D:href>
  <D:propstat><D:status>HTTP/1.1 200 OK</D:status><D:prop>
   <caldav:calendar-data>BEGIN:VCALENDAR
BEGIN:VEVENT
UID:b@google.com
END:VEVENT
END:VCALENDAR
</caldav:calendar-data></D:prop></D:propstat></D:response>
</D:multistatus>`)
	})

	start := time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)

	objects, err := client.Query(context.Background(), "c", start, start.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	if len(objects) != 2 || UID(objects[0]) != "a@google.com" || UID(objects[1]) != "b@google.com" {
		t.Fatalf("objects = %q", objects)
	}

	if !strings.Contains(objects[0], "SUMMARY:Tom & Jerry") {
		t.Fatalf("entities not decoded: %q", objects[0])
	}

	if !strings.Contains(body, `start="20270601T000000Z" end="20270603T000000Z"`) {
		t.Fatalf("time-range missing from body: %s", body)
	}
}
