package server

import (
	"strconv"
	"testing"
	"time"
)

// mkStream builds a lokiStream whose Values are [ns, line] pairs. The line is a
// JSON object embedding the msg so we can assert ordering by content.
func mkStream(pairs ...[2]string) lokiStream {
	s := lokiStream{Stream: map[string]string{}}
	for _, p := range pairs {
		s.Values = append(s.Values, []string{p[0], p[1]})
	}
	return s
}

func line(msg string) string { return `{"level":"info","msg":"` + msg + `"}` }

func TestFlattenLokiStreams_MultiStreamTimeOrdered(t *testing.T) {
	// Two streams, each internally ascending, but interleaved across streams.
	a := mkStream(
		[2]string{"1000", line("a1")},
		[2]string{"3000", line("a3")},
		[2]string{"5000", line("a5")},
	)
	b := mkStream(
		[2]string{"2000", line("b2")},
		[2]string{"4000", line("b4")},
		[2]string{"6000", line("b6")},
	)

	entries := flattenLokiStreams([]lokiStream{a, b}, 100)
	if len(entries) != 6 {
		t.Fatalf("want 6 entries, got %d", len(entries))
	}
	var lastNs int64 = -1
	for i, e := range entries {
		ns := e.Time.UnixNano()
		if ns < lastNs {
			t.Fatalf("entries not ascending at index %d: %d after %d", i, ns, lastNs)
		}
		lastNs = ns
	}
	// Expected message order follows global timestamp order.
	want := []string{"a1", "b2", "a3", "b4", "a5", "b6"}
	for i, w := range want {
		if entries[i].Msg != w {
			t.Fatalf("index %d: want msg %q, got %q", i, w, entries[i].Msg)
		}
	}
}

func TestFlattenLokiStreams_CapRespectedAfterSorting(t *testing.T) {
	// The earliest entries live in the second stream. A naive cap that trims
	// before sorting would drop them; after sorting, the cap must keep the
	// globally-earliest entries.
	late := mkStream(
		[2]string{"5000", line("late5")},
		[2]string{"6000", line("late6")},
	)
	early := mkStream(
		[2]string{"1000", line("early1")},
		[2]string{"2000", line("early2")},
	)

	entries := flattenLokiStreams([]lokiStream{late, early}, 2)
	if len(entries) != 2 {
		t.Fatalf("want cap of 2, got %d", len(entries))
	}
	if entries[0].Msg != "early1" || entries[1].Msg != "early2" {
		t.Fatalf("cap kept wrong entries: got %q, %q", entries[0].Msg, entries[1].Msg)
	}
	if !entries[0].Time.Before(entries[1].Time) {
		t.Fatalf("capped entries not ascending")
	}
}

func TestFlattenLokiStreams_SkipsMalformedValues(t *testing.T) {
	s := lokiStream{Stream: map[string]string{}}
	s.Values = append(s.Values, []string{"1000"})                 // too short
	s.Values = append(s.Values, []string{"2000", line("ok")})     // valid
	s.Values = append(s.Values, []string{"3000", "not-json-here"}) // valid, raw line as msg

	entries := flattenLokiStreams([]lokiStream{s}, 100)
	if len(entries) != 2 {
		t.Fatalf("want 2 entries after skipping malformed, got %d", len(entries))
	}
	if entries[0].Msg != "ok" {
		t.Fatalf("want first msg ok, got %q", entries[0].Msg)
	}
	if entries[1].Msg != "not-json-here" {
		t.Fatalf("want raw line as msg, got %q", entries[1].Msg)
	}
}

func TestParseLocalDT_RoundtripNonUTC(t *testing.T) {
	// Force a non-UTC local zone for the duration of the test.
	orig := time.Local
	t.Cleanup(func() { time.Local = orig })
	// UTC-5, deliberately not UTC so a UTC-assuming parser would skew.
	time.Local = time.FixedZone("TEST", -5*3600)

	in := "2025-09-11T14:30"
	got, ok := parseLocalDT(in)
	if !ok {
		t.Fatalf("parseLocalDT(%q) failed", in)
	}
	// The parsed time formatted back in local must equal the input.
	if out := got.Local().Format("2006-01-02T15:04"); out != in {
		t.Fatalf("roundtrip mismatch: in %q, out %q", in, out)
	}
	// And its zone offset must be the local offset (not UTC).
	if _, offset := got.Zone(); offset != -5*3600 {
		t.Fatalf("parsed in wrong zone: offset %d", offset)
	}
}

func TestParseLocalDT_WithSeconds(t *testing.T) {
	orig := time.Local
	t.Cleanup(func() { time.Local = orig })
	time.Local = time.FixedZone("TEST", 2*3600)

	in := "2025-09-11T14:30:45"
	got, ok := parseLocalDT(in)
	if !ok {
		t.Fatalf("parseLocalDT(%q) failed", in)
	}
	if out := got.Local().Format("2006-01-02T15:04:05"); out != in {
		t.Fatalf("roundtrip mismatch: in %q, out %q", in, out)
	}
}

func TestParseLocalDT_EmptyAndInvalid(t *testing.T) {
	if _, ok := parseLocalDT(""); ok {
		t.Fatalf("empty string should not parse")
	}
	if _, ok := parseLocalDT("not-a-date"); ok {
		t.Fatalf("garbage should not parse")
	}
}

// Guard against a regression where the ns->cursor max is computed from an
// unsorted slice: the sorted last entry must carry the largest timestamp.
func TestFlattenLokiStreams_LastEntryIsMaxNs(t *testing.T) {
	s := mkStream(
		[2]string{"9000", line("x9")},
		[2]string{"1000", line("x1")},
		[2]string{"5000", line("x5")},
	)
	entries := flattenLokiStreams([]lokiStream{s}, 100)
	last := entries[len(entries)-1]
	if got := last.Time.UnixNano(); got != 9000 {
		t.Fatalf("last entry ns = %s, want 9000", strconv.FormatInt(got, 10))
	}
}
