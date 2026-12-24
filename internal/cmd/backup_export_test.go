package cmd

import (
	"bytes"
	"testing"
)

func TestPrettyJSONL(t *testing.T) {
	input := []byte(" \r\n  {\"id\":1}\r\n\n [true, null]  ")
	want := "{\n  \"id\": 1\n}\n[\n  true,\n  null\n]\n"
	got, err := prettyJSONL(input)
	if err != nil || string(got) != want {
		t.Fatalf("prettyJSONL = %q, %v, want %q, nil", got, err, want)
	}

	got, err = prettyJSONL([]byte("{}\n{"))
	if err == nil || got != nil {
		t.Fatalf("malformed second row returned %q, %v", got, err)
	}
}

func BenchmarkPrettyJSONL(b *testing.B) {
	data := bytes.Repeat([]byte("{\"id\":42,\"labels\":[\"INBOX\",\"UNREAD\"]}\n"), 10000)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		if _, err := prettyJSONL(data); err != nil {
			b.Fatal(err)
		}
	}
}
