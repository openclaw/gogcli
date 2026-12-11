package caldav

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is Google Calendar's CalDAV v2 endpoint.
	DefaultBaseURL = "https://apidata.googleusercontent.com/caldav/v2"

	maxResponseBytes = 64 << 20
)

// ErrForbidden is returned for HTTP 403. Google answers every CalDAV request
// that way when the CalDAV API is not enabled in the OAuth client's project.
var ErrForbidden = errors.New("caldav: request forbidden")

// ErrNotFound is returned for HTTP 404.
var ErrNotFound = errors.New("caldav: not found")

var errUnexpectedStatus = errors.New("caldav: unexpected HTTP status")

type Client struct {
	HTTP    *http.Client
	BaseURL string
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}

	return DefaultBaseURL
}

func (c *Client) collectionURL(calendarID string) string {
	return c.base() + "/" + url.PathEscape(calendarID) + "/events/"
}

// Google names every calendar object <iCalUID>.ics, imported events included.
func (c *Client) eventURL(calendarID, uid string) string {
	return c.collectionURL(calendarID) + url.PathEscape(uid) + ".ics"
}

func (c *Client) do(ctx context.Context, method, target, contentType, depth, body string) (string, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return "", fmt.Errorf("caldav: build request: %w", err)
	}

	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	if depth != "" {
		req.Header.Set("Depth", depth)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("caldav: %s: %w", method, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return "", fmt.Errorf("caldav: read %s response: %w", method, err)
	}

	switch {
	case resp.StatusCode == http.StatusForbidden:
		return "", ErrForbidden
	case resp.StatusCode == http.StatusNotFound:
		return "", ErrNotFound
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return "", fmt.Errorf("%w: %s returned %d", errUnexpectedStatus, method, resp.StatusCode)
	}

	return string(data), nil
}

// Check confirms the calendar's CalDAV collection is reachable.
func (c *Client) Check(ctx context.Context, calendarID string) error {
	const body = `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/></d:prop></d:propfind>`
	_, err := c.do(ctx, "PROPFIND", c.collectionURL(calendarID), "application/xml; charset=utf-8", "0", body)

	return err
}

// GetEvent returns the iCalendar object holding the event with this iCalUID.
// A recurring series and its edited instances share one object.
func (c *Client) GetEvent(ctx context.Context, calendarID, uid string) (string, error) {
	return c.do(ctx, http.MethodGet, c.eventURL(calendarID, uid), "", "", "")
}

func (c *Client) PutEvent(ctx context.Context, calendarID, uid, ics string) error {
	_, err := c.do(ctx, http.MethodPut, c.eventURL(calendarID, uid), "text/calendar; charset=utf-8", "", ics)
	return err
}

type multistatus struct {
	Responses []struct {
		Data string `xml:"propstat>prop>calendar-data"`
	} `xml:"response"`
}

// Query returns the iCalendar objects with an event overlapping [start, end).
func (c *Client) Query(ctx context.Context, calendarID string, start, end time.Time) ([]string, error) {
	const layout = "20060102T150405Z"
	body := `<?xml version="1.0" encoding="utf-8"?>` +
		`<c:calendar-query xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">` +
		`<d:prop><c:calendar-data/></d:prop>` +
		`<c:filter><c:comp-filter name="VCALENDAR"><c:comp-filter name="VEVENT">` +
		`<c:time-range start="` + start.UTC().Format(layout) + `" end="` + end.UTC().Format(layout) + `"/>` +
		`</c:comp-filter></c:comp-filter></c:filter></c:calendar-query>`

	data, err := c.do(ctx, "REPORT", c.collectionURL(calendarID), "application/xml; charset=utf-8", "1", body)
	if err != nil {
		return nil, err
	}

	var parsed multistatus
	if err := xml.Unmarshal([]byte(data), &parsed); err != nil {
		return nil, fmt.Errorf("caldav: parse REPORT response: %w", err)
	}

	objects := make([]string, 0, len(parsed.Responses))
	for _, r := range parsed.Responses {
		if strings.TrimSpace(r.Data) != "" {
			objects = append(objects, r.Data)
		}
	}

	return objects, nil
}

// UID returns the UID of the first VEVENT in an iCalendar object.
func UID(ics string) string {
	lines := splitLines(ics)
	for _, b := range eventBlocks(lines) {
		for _, line := range lines[b.start:b.end] {
			if name, _, value := lineName(line); name == "UID" {
				return strings.TrimSpace(value)
			}
		}
	}

	return ""
}
