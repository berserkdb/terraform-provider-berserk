package provider

import (
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

const day = 24 * time.Hour

func TestParseRetention(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
	}{
		{"30d", 30 * day},
		{"12h", 12 * time.Hour},
		{"7d 12h", 7*day + 12*time.Hour},
		{"7d12h", 7*day + 12*time.Hour},
		{" 7d  12h ", 7*day + 12*time.Hour},
		{"1w", 7 * day},
		{"1m 30s", 90 * time.Second},
		{"1s", time.Second},
		{"15250w", 15250 * 7 * day},
	}
	for _, c := range cases {
		got, err := parseRetention(c.in)
		if err != nil {
			t.Errorf("parseRetention(%q): %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("parseRetention(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestParseRetentionRefuses(t *testing.T) {
	for _, in := range []string{
		"", " ", "d", "30", "30 d", "1.5d", "-1d", "0s", "0d",
		"1M", "1y", "30days", "500ms", "1d\t1h", "15251w",
		"99999999999999999999s",
	} {
		if got, err := parseRetention(in); err == nil {
			t.Errorf("parseRetention(%q) = %v, want an error", in, got)
		}
	}
}

func TestFormatRetention(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{30 * day, "30d"},
		{7 * day, "7d"},
		{7*day + 12*time.Hour, "7d 12h"},
		{90 * time.Second, "1m 30s"},
		{day + time.Second, "1d 1s"},
		{0, "0s"},
		{1500 * time.Millisecond, "1.5s"},
	}
	for _, c := range cases {
		if got := formatRetention(c.in); got != c.want {
			t.Errorf("formatRetention(%v) = %q, want %q", c.in, got, c.want)
		}
		if c.in%time.Second == 0 && c.in > 0 {
			back, err := parseRetention(formatRetention(c.in))
			if err != nil || back != c.in {
				t.Errorf("parseRetention(formatRetention(%v)) = %v, %v", c.in, back, err)
			}
		}
	}
}

func TestReadRetention(t *testing.T) {
	ns := func(d time.Duration) *int64 {
		n := d.Nanoseconds()
		return &n
	}
	cases := []struct {
		current types.String
		stored  *int64
		want    types.String
	}{
		{types.StringValue("1w"), ns(7 * day), types.StringValue("1w")},
		{types.StringValue("30d"), ns(31 * day), types.StringValue("31d")},
		{types.StringNull(), ns(36 * time.Hour), types.StringValue("1d 12h")},
		{types.StringValue("30d"), nil, types.StringNull()},
		{types.StringNull(), nil, types.StringNull()},
	}
	for _, c := range cases {
		if got := readRetention(c.current, c.stored); !got.Equal(c.want) {
			t.Errorf("readRetention(%v, %v) = %v, want %v", c.current, c.stored, got, c.want)
		}
	}
}

func TestSameRetention(t *testing.T) {
	cases := []struct {
		a, b types.String
		want bool
	}{
		{types.StringValue("1w"), types.StringValue("7d"), true},
		{types.StringValue("7d 12h"), types.StringValue("180h"), true},
		{types.StringValue("7d"), types.StringValue("8d"), false},
		{types.StringNull(), types.StringValue("7d"), false},
		{types.StringNull(), types.StringNull(), true},
	}
	for _, c := range cases {
		if got := sameRetention(c.a, c.b); got != c.want {
			t.Errorf("sameRetention(%v, %v) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
