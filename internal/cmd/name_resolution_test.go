package cmd

import (
	"io"
	"net/http"
	"testing"

	"google.golang.org/api/tasks/v1"
)

func TestResolveTasklistID_WithoutLookup(t *testing.T) {
	svc, closeServer := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected task list lookup: %s", r.URL.Path)
		http.NotFound(w, r)
	}), tasks.NewService)
	defer closeServer()
	const opaque = "MDQ2NTI3MjEwMzA0NjUyOTM1NzA6MDow"
	const sixteen = "abcdefghij012345"
	for _, tc := range []struct{ input, want string }{
		{"", ""},
		{"   ", ""},
		{"default", "@default"},
		{"Default", "@default"},
		{"DEFAULT", "@default"},
		{"@default", "@default"},
		{"  default  ", "@default"},
		{opaque, opaque},
		{sixteen, sixteen},
	} {
		got, err := resolveTasklistID(t.Context(), svc, tc.input)
		if err != nil || got != tc.want {
			t.Errorf("resolveTasklistID(%q) = %q, %v, want %q", tc.input, got, err, tc.want)
		}
	}
}

func TestResolveTasklistID_LongStringWithSpacesNotBypassed(t *testing.T) {
	svc, closeServer := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/tasks/v1/users/@me/lists" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"items":[{"id":"list-1","title":"My Very Long Tasklist Name Here"}]}`)
	}), tasks.NewService)
	defer closeServer()

	got, err := resolveTasklistID(t.Context(), svc, "my very long tasklist name here")
	if err != nil || got != "list-1" {
		t.Fatalf("got %q, %v, want list-1", got, err)
	}
}

func TestResolveCalendarID_WithoutLookup(t *testing.T) {
	svc, closeServer := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected calendar lookup: %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	defer closeServer()
	const email = "user@example.com"
	const group = "company.com_abcdef1234@group.calendar.google.com"
	for _, tc := range []struct{ input, want string }{
		{"", ""},
		{"   ", ""},
		{"primary", "primary"},
		{"Primary", "primary"},
		{"PRIMARY", "primary"},
		{"  primary  ", "primary"},
		{email, email},
		{group, group},
	} {
		got, err := resolveCalendarID(t.Context(), svc, tc.input)
		if err != nil || got != tc.want {
			t.Errorf("resolveCalendarID(%q) = %q, %v, want %q", tc.input, got, err, tc.want)
		}
	}
}

func TestResolveCalendarID_NameWithoutAt(t *testing.T) {
	svc, closeServer := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/users/me/calendarList" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"items":[{"id":"work@example.com","summary":"Work Calendar"}]}`)
	}))
	defer closeServer()

	got, err := resolveCalendarID(t.Context(), svc, "Work Calendar")
	if err != nil || got != "work@example.com" {
		t.Fatalf("got %q, %v, want work@example.com", got, err)
	}
}
