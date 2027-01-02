package configfile

import (
	"bufio"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yuu61/deadman/internal/application/config"
)

func TestFormat(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"empty", "", ""},
		{"blank lines", "\n \t \r\n\n", "\n\n\n"},
		{
			"display blanks",
			"\ufeff  #blank\r\n\n　#BlAnK　\nblank\t192.0.2.1\n#blank\n#blank\n",
			"#blank\n\n#BlAnK\nblank  192.0.2.1\n#blank\n#blank\n",
		},
		{
			"commented blank markers",
			"　#blank ;# \u8aac\u660e\n\t　#BlAnK ; # \u8aac\u660e\n　#blank explanation\n",
			"#blank ;# \u8aac\u660e\n#BlAnK ; # \u8aac\u660e\n#blank explanation\n",
		},
		{"quoted blank marker", " \"#blank\" \n", "\"#blank\"\n"},
		{
			"automatic separator blanks",
			" separator_blank\t on \n--- First\nh 192.0.2.1\n--- Second\n",
			"separator_blank on\n--- First\nh  192.0.2.1\n--- Second\n",
		},
		{"BOM and CRLF", "\ufeff  Scale\t 5\r\nhost　 192.0.2.1", "Scale 5\nhost  192.0.2.1\n"},
		{
			"comments", "  # header  \n h  192.0.2.1  ; # keep  this\tcomment  \n",
			"# header\nh  192.0.2.1 ; # keep  this\tcomment\n",
		},
		{
			"quotes",
			"  \"my\t host\" \t192.0.2.1 probe=ssh relay=jump os=Linux key=\"/a  b;# c\"  \n",
			"\"my\t host\"  192.0.2.1  probe=ssh relay=jump os=Linux key=\"/a  b;# c\"\n",
		},
		{
			"separator",
			"  ---   Servers  /  \"Web  nodes\"  ;# hidden\n",
			"--- Servers / \"Web  nodes\" ;# hidden\n",
		},
		{"quoted hash", "\"#host\"   192.0.2.1\n", "\"#host\"  192.0.2.1\n"},
		{"empty quoted name", "\"\"   192.0.2.1\n", "\"\"  192.0.2.1\n"},
		{
			"literal single quotes", "h  192.0.2.1 probe=ssh relay=jump os=Linux user=a'b\n",
			"h  192.0.2.1  probe=ssh relay=jump os=Linux user=a'b\n",
		},
		{"Unicode before hash", "　#host 192.0.2.1\n", "#host 192.0.2.1\n"},
		{"Unicode in marker", "--- label ;　# visible\n", "--- label ;　# visible\n"},
		{
			"Unicode in marker before a comment",
			"--- a;　#b ;# c\n  --- a;　#b　 ;# c\n",
			"--- a;　#b ;# c\n  --- a;　#b ;# c\n",
		},
		{"Unicode in marker before a stray CR", "--- a;　#b \r\r\n", "--- a;　#b\n"},
		{
			"Unicode in marker before an open quote",
			"--- a;　#b \"c  \n",
			"--- a;　#b \"c  \n",
		},
		{
			"Unicode in marker of a target",
			"a;　#b ;# c\nh 192.0.2.1\n",
			"a;　#b ;# c\nh  192.0.2.1\n",
		},
		{"two BOMs and Unicode in marker", "\ufeff\ufeffa;　#b\n", "\"\"\ufeffa;　#b\n"},
		{"indented BOM and Unicode in marker", "  \ufeffa;　#b ;# c\n", "  \ufeffa;　#b ;# c\n"},
		{
			"bytes that are not UTF-8",
			"\"\x93\x8c\x8b\x9e\"  192.0.2.1 ;# \x93\x8c\x8b\x9e\ncaf\xe9 192.0.2.2\n---  \xe9 \ufffd\n",
			"\"\x93\x8c\x8b\x9e\"  192.0.2.1 ;# \x93\x8c\x8b\x9e\ncaf\xe9    192.0.2.2\n--- \xe9 \ufffd\n",
		},
		{"two BOMs", "\ufeff\ufeffhost 192.0.2.1\n", "\"\"\ufeffhost  192.0.2.1\n"},
		{"literal BOM", "  \ufeffhost 192.0.2.1\n", "\"\"\ufeffhost  192.0.2.1\n"},
		{
			"target columns across sections",
			"# hosts\nscale  1\na 192.0.2.1 probe=tcp port=80\n" +
				"long-host\t2001:db8::1\tprobe=quic sni=\"a b\"\n\n" +
				"--- A very long section label\n\"web 2\" example.com ;# note\nh 192.0.2.22\n",
			"# hosts\nscale 1\na          192.0.2.1    probe=tcp port=80\n" +
				"long-host  2001:db8::1  probe=quic sni=\"a b\"\n\n" +
				"--- A very long section label\n\"web 2\"    example.com ;# note\nh          192.0.2.22\n",
		},
		{
			"display widths",
			"\"\u6771\u4eac \u62e0\u70b9\" 192.0.2.1 probe=quic\n" +
				"abc 2001:db8::1 probe=tcp port=443\ne\u0301 198.51.100.10 probe=tcp port=80\n",
			"\"\u6771\u4eac \u62e0\u70b9\"  192.0.2.1      probe=quic\n" +
				"abc          2001:db8::1    probe=tcp port=443\ne\u0301            198.51.100.10  probe=tcp port=80\n",
		},
		{
			"mid-token quotes and quoted address",
			"web\" 2\" \"example.com\" probe=ssh relay=jump os=Linux key=\"/a  b;# c\"\n" +
				"h 192.0.2.1 probe=quic\n",
			"web\" 2\"  \"example.com\"  probe=ssh relay=jump os=Linux key=\"/a  b;# c\"\n" +
				"h        192.0.2.1      probe=quic\n",
		},
		{
			"directive attribute order",
			"columns MAX=off MIN=on MAX=on\n--- port=443 probe=tcp\n",
			"columns MAX=off MIN=on MAX=on\n--- port=443 probe=tcp\n",
		},
		{
			"duplicate attributes retain diagnostics",
			"h 192.0.2.1 port=80 probe=tcp port=443\n",
			"h  192.0.2.1  port=80 probe=tcp port=443\n",
		},
		{
			"empty attributes retain diagnostics",
			"h 192.0.2.1 user= probe=ssh relay=jump os=Linux\n",
			"h  192.0.2.1  user= probe=ssh relay=jump os=Linux\n",
		},
		{
			"bare words retain diagnostics",
			"h 192.0.2.1 words source=eth0 more probe=direct\n",
			"h  192.0.2.1  words source=eth0 more probe=direct\n",
		},
		{
			"duplicate keys with normalized tabs",
			"h 192.0.2.1 \"a\tb\"=1 \"a b\"=2 probe=direct\n",
			"h  192.0.2.1  \"a\tb\"=1 \"a b\"=2 probe=direct\n",
		},
		{
			"unknown attributes follow known attributes alphabetically",
			"h 192.0.2.1 zeta=3 source=eth0 beta=2 probe=direct alpha=1\n",
			"h  192.0.2.1  probe=direct source=eth0 alpha=1 beta=2 zeta=3\n",
		},
		{
			"quoted unknown attribute keys and values",
			"h 192.0.2.1 zeta=\"a;# b=c\" \"beta=2\" al\"pha\"=1 probe=direct\n",
			"h  192.0.2.1  probe=direct al\"pha\"=1 \"beta=2\" zeta=\"a;# b=c\"\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Format(strings.NewReader(tc.input))
			if err != nil || got != tc.want {
				t.Fatalf("Format = %q, %v; want %q", got, err, tc.want)
			}

			again, err := Format(strings.NewReader(got))
			if err != nil || again != got {
				t.Errorf("second Format = %q, %v; want %q", again, err, got)
			}

			assertSameConfig(t, tc.input, got)
		})
	}
}

func TestFormatSortsAttributes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{"default direct", "resolve_family=ipv4 source=192.0.2.2", "source=192.0.2.2 resolve_family=ipv4"},
		{"direct", "resolve_family=ipv4 probe=direct source=eth0", "probe=direct source=eth0 resolve_family=ipv4"},
		{"tcp", "port=443 resolve_family=ipv4 probe=tcp", "probe=tcp resolve_family=ipv4 port=443"},
		{
			"quic", "verify=YES sni=\"example.com\" alpn=h3 port=443 resolve_family=ipv4 probe=quic",
			"probe=quic resolve_family=ipv4 port=443 alpn=h3 sni=\"example.com\" verify=YES",
		},
		{
			"ssh", "key=\"/a  b\" user=ops os=Linux resolve_family=ipv4 source=eth0 probe=ssh relay=jump",
			"probe=ssh relay=jump source=eth0 resolve_family=ipv4 os=Linux user=ops key=\"/a  b\"",
		},
		{
			"routeros",
			"password=\"a;# b=c\" verify=off username=ops scheme=https probe=routeros relay=[2001:db8::1]:8443",
			"probe=routeros relay=[2001:db8::1]:8443 scheme=https verify=off username=ops password=\"a;# b=c\"",
		},
		{
			"snmp", "community=\"a b\" relay=192.0.2.2 probe=snmp",
			"probe=snmp relay=192.0.2.2 community=\"a b\"",
		},
		{"nexthop", "source=eth0 nexthop=192.0.2.2 probe=nexthop", "probe=nexthop nexthop=192.0.2.2 source=eth0"},
		{
			"netns", "resolve_family=ipv4 source=eth0 relay=blue probe=netns",
			"probe=netns relay=blue source=eth0 resolve_family=ipv4",
		},
		{"vrf", "source=eth0 relay=blue probe=vrf", "probe=vrf relay=blue source=eth0"},
		{
			"quoted attribute keys", "\"port=443\" resolve_family=\"ipv4\" pro\"be\"=tcp",
			"pro\"be\"=tcp resolve_family=\"ipv4\" \"port=443\"",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := "h 192.0.2.1 " + tc.input + " ;# keep probe=word\n"
			want := "h  192.0.2.1  " + tc.want + " ;# keep probe=word\n"

			diagnostics, err := Check(strings.NewReader(input), acceptSetting)
			if err != nil || len(diagnostics) > 0 {
				t.Fatalf("invalid input: %v, %v", diagnostics, err)
			}

			got, err := Format(strings.NewReader(input))
			if err != nil || got != want {
				t.Fatalf("Format = %q, %v; want %q", got, err, want)
			}

			assertSameConfig(t, input, got)

			again, err := Format(strings.NewReader(got))
			if err != nil || again != got {
				t.Errorf("second Format = %q, %v; want %q", again, err, got)
			}
		})
	}
}

func TestFormatAlignedLineSizeBoundary(t *testing.T) {
	const (
		inputPrefix = "h 192.0.2.1 probe=ssh relay=jump os=Linux key="
		wantPrefix  = "h  192.0.2.1  probe=ssh relay=jump os=Linux key="
	)

	for _, tc := range []struct {
		name string
		size int
	}{
		{"below limit", bufio.MaxScanTokenSize - 1},
		{"at limit", bufio.MaxScanTokenSize},
		{"above limit", bufio.MaxScanTokenSize + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Count the final newline too. The input is two bytes shorter, so all
			// cases are readable; only alignment can make the output too large.
			key := strings.Repeat("a", tc.size-len(wantPrefix)-1)
			input := inputPrefix + key + "\n"

			diagnostics, err := Check(strings.NewReader(input), acceptSetting)
			if err != nil || len(diagnostics) > 0 {
				t.Fatalf("invalid input: %v, %v", diagnostics, err)
			}

			formatted, err := Format(strings.NewReader(input))
			if tc.size > bufio.MaxScanTokenSize {
				if err == nil || !strings.Contains(err.Error(), "line 1:") || formatted != "" {
					t.Fatalf("oversized Format: length=%d, error=%v", len(formatted), err)
				}

				return
			}

			if err != nil || formatted != wantPrefix+key+"\n" {
				t.Fatalf(
					"Format: length=%d, error=%v; want length=%d",
					len(formatted),
					err,
					tc.size,
				)
			}

			assertSameConfig(t, input, formatted)

			again, err := Format(strings.NewReader(formatted))
			if err != nil || again != formatted {
				t.Errorf(
					"second Format: length=%d, error=%v; want length=%d",
					len(again),
					err,
					tc.size,
				)
			}
		})
	}
}

func TestFormatRejectsOversizedAlignedLine(t *testing.T) {
	longField := strings.Repeat("a", bufio.MaxScanTokenSize/2)
	input := longField + " 192.0.2.1 probe=quic\nh " + longField + "\n"

	_, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}

	formatted, err := Format(strings.NewReader(input))
	if err == nil || !strings.Contains(err.Error(), "line 1:") || formatted != "" {
		t.Fatalf(
			"Format returned unreadable or partial output: length=%d, error=%v",
			len(formatted),
			err,
		)
	}
}

func assertSameConfig(t *testing.T, before, after string) {
	t.Helper()

	original, err := Parse(strings.NewReader(before))
	if err != nil {
		t.Fatal(err)
	}

	formatted, err := Parse(strings.NewReader(after))
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(original.Lines, formatted.Lines) ||
		!slices.EqualFunc(original.Display, formatted.Display, sameSetting) {
		t.Errorf("formatting changed config: before=%+v after=%+v", original, formatted)
	}
}

// sameSetting reports whether two settings read the same. A scale of NaN, which the parser
// records for the frontend to reject, is not equal to itself.
func sameSetting(a, b config.Setting) bool {
	x, xScale := a.(config.Scale)
	y, yScale := b.(config.Scale)

	return a == b || xScale && yScale && math.IsNaN(float64(x)) && math.IsNaN(float64(y))
}

// replaced counts the U+FFFD written in s, not the bytes that merely decode to it.
func replaced(s string) int { return strings.Count(s, string(utf8.RuneError)) }

func FuzzFormatPreservesConfig(f *testing.F) {
	for _, seed := range []string{
		"h 192.0.2.1\n", "--- ;　# label\n", "  # comment\n", "scale NaN\n",
		"　#blank ;# \u8aac\u660e\n", "　#BlAnK　\n", "\"#blank\"\n",
		"\ufeff\ufeffh 192.0.2.1\n", "　#host 192.0.2.1\n", "\"quoted host\" 192.0.2.1 ;# comment\n",
		"a 192.0.2.1 probe=tcp port=443\n\"\u6771\u4eac \u62e0\u70b9\" 2001:db8::1 probe=quic\n",
		"h 192.0.2.1 port=443 resolve_family=ipv4 probe=tcp\n",
		"h 192.0.2.1 password=\"a;# b=c\" username=ops relay=jump probe=routeros\n",
		"h 192.0.2.1 \"a\tb\"=1 \"a b\"=2 probe=direct\n",
		"--- a;　#b ;# c\n", "--- a;　#b\r\r\n", "\ufeff\ufeffa;　#b\n", "  \ufeffa;　#b ;# c\n",
		"\"\x93\x8c\x8b\x9e\" 192.0.2.1 ;# \x93\x8c\x8b\x9e\ncaf\xe9 192.0.2.2\n",
		"\"split\" 192.0.2.1 port=80 probe=tcp\n", "　\"---\" 192.0.2.1\n", "sp\"lit\" 3\n",
		"\ufeff\ufeffsplit 3\n",
		"\"h 192.0.2.1\r\r\n", "--- \"a\r\r\n",
		"h 192.0.2.1 #=0 key=;\n", "h a; zz=1 #=0\n",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input string) {
		formatted, err := Format(strings.NewReader(input))
		if err != nil {
			t.Skip("input exceeds the parser's line limit")
		}

		assertSameConfig(t, input, formatted)

		// The parser reads a byte that is not UTF-8 as U+FFFD, so the comparison above
		// cannot tell the two apart. Formatting writes no U+FFFD of its own.
		if replaced(input) != replaced(formatted) {
			t.Fatalf("formatting changed bytes that are not UTF-8: %q -> %q", input, formatted)
		}

		again, err := Format(strings.NewReader(formatted))
		if err != nil || again != formatted {
			t.Fatalf("formatting is not idempotent: %q -> %q (%v)", formatted, again, err)
		}
	})
}
