package sig

import (
	"testing"
	"time"
)

// TestRoundTrip proves Format and Parse are inverses across the cases that make
// the right-to-left parse necessary: plain names, names with spaces, and - the
// discriminating case - names containing '<' and '>', which a left-to-right
// split would misattribute to the email.
func TestRoundTrip(t *testing.T) {
	cases := []struct {
		desc  string
		name  string
		email string
	}{
		{"plain", "Ada Lovelace", "ada@example.com"},
		{"single word", "Ada", "ada@example.com"},
		{"multiple spaces", "Ada  Byron  Lovelace", "ada@example.com"},
		{"angle brackets in name", "Foo <bar>", "e@x"},
		{"trailing angle in name", "Ada>", "ada@example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			// A non-UTC offset also confirms the timezone survives numerically.
			when := time.Unix(1700000000, 0).In(time.FixedZone("+0530", 5*3600+30*60))
			original := Signature{Name: tc.name, Email: tc.email, When: when}

			got, err := Parse(original.Format())
			if err != nil {
				t.Fatalf("Parse(%q) error: %v", original.Format(), err)
			}
			if got.Name != tc.name {
				t.Errorf("Name = %q, want %q", got.Name, tc.name)
			}
			if got.Email != tc.email {
				t.Errorf("Email = %q, want %q", got.Email, tc.email)
			}
			if got.When.Unix() != when.Unix() {
				t.Errorf("When.Unix() = %d, want %d", got.When.Unix(), when.Unix())
			}
			_, gotOffset := got.When.Zone()
			if gotOffset != 5*3600+30*60 {
				t.Errorf("offset = %d, want %d", gotOffset, 5*3600+30*60)
			}
		})
	}
}

// TestFormatCanonical pins the exact canonical string, which is the byte form
// stored inside a commit. This is the format the pinned commit-id test relies
// on, so any drift here would surface as a changed commit id elsewhere.
func TestFormatCanonical(t *testing.T) {
	s := Signature{
		Name:  "Test User",
		Email: "test@kit.example",
		When:  time.Unix(1700000000, 0).UTC(),
	}
	const want = "Test User <test@kit.example> 1700000000 +0000"
	if got := s.Format(); got != want {
		t.Errorf("Format() = %q, want %q", got, want)
	}
}

// TestParseNumericOffset confirms a fixed-offset zone renders back numerically
// (e.g. "+0530"), not as an abbreviation, so offsets survive a Format round trip.
func TestParseNumericOffset(t *testing.T) {
	s, err := Parse("Ada <ada@example.com> 1700000000 +0530")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Format(); got != "Ada <ada@example.com> 1700000000 +0530" {
		t.Errorf("Format() = %q, want the +0530 offset preserved", got)
	}
}

// TestParseRejectsMalformed verifies malformed signatures are rejected rather
// than yielding a silently wrong identity.
func TestParseRejectsMalformed(t *testing.T) {
	cases := []struct {
		desc string
		in   string
	}{
		{"empty", ""},
		{"missing timezone and time", "Ada <ada@example.com>"},
		{"missing email", "Ada 1700000000 +0000"},
		{"non-numeric timestamp", "Ada <ada@example.com> notanumber +0000"},
		{"bad timezone", "Ada <ada@example.com> 1700000000 ZZZZ"},
		{"missing name", "<ada@example.com> 1700000000 +0000"},
	}
	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			if _, err := Parse(tc.in); err == nil {
				t.Errorf("Parse(%q) = nil error, want an error", tc.in)
			}
		})
	}
}
