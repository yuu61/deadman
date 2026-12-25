package logfile

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
)

// Fixed identities and names ensure later versions keep appending to existing logs.
func TestLogUsesStableFileNames(t *testing.T) {
	for _, c := range []struct {
		id   string
		file string
	}{
		{`"direct":"192.0.2.1":"":"1":#1`, "target-5ddf138c33c3fe23e146cb26.log"},
		{`"direct":"192.0.2.1":"":"1":#2`, "target-69e540da5ded8eee468a73bd.log"},
		{`"direct":"2001:db8::1":"":"2":#1`, "target-44de757c4d4f347cfd17e81d.log"},
	} {
		t.Run(c.id, func(t *testing.T) {
			dir := t.TempDir()
			target := monitor.NewTarget(c.id, "web", "example.com")

			// Reopen the store like a restart, and require both records in the fixed file.
			for _, rtt := range []float64{1, 2} {
				store := newLogStore(dir)
				err := store.write(target.Consume(probe.SuccessResult(rtt)), testTime)
				closeStore(t, store)

				if err != nil {
					t.Fatal(err)
				}
			}

			lines := readLogLines(t, dir, c.file)
			if len(lines) != 2 || len(lines[0]) != 6 || len(lines[1]) != 6 ||
				lines[0][3] != "1.000" || lines[1][3] != "2.000" {
				t.Fatalf("records after restart = %v", lines)
			}
		})
	}
}

// Rows of one name and address are told apart in the index by the identity of the path each
// monitors, which stays one field whatever its values hold and hashes to the file's name.
func TestIndexTellsPathsApart(t *testing.T) {
	dir := t.TempDir()
	store := newLogStore(dir)

	t.Cleanup(func() { closeStore(t, store) })

	var ids monitor.Numbering

	for _, params := range []probe.Params{
		probe.Direct{},
		probe.TCP{Port: probe.PortNumber(443)},
		probe.SSH{Host: "jump", OS: probe.OSLinux, User: "secret-user", Key: "/secret/key"},
		probe.QUIC{ALPN: "a\tb\r\nc"},
		probe.Direct{},
	} {
		plan, err := probe.Compile(probe.Spec{Addr: "192.0.2.1", Params: params})
		if err != nil {
			t.Fatal(err)
		}

		target := ids.Next(plan, "web", "192.0.2.1")

		err = store.write(target.Consume(probe.SuccessResult(1)), testTime)
		if err != nil {
			t.Fatal(err)
		}
	}

	index, err := fs.ReadFile(os.DirFS(dir), indexFile)
	if err != nil {
		t.Fatal(err)
	}

	const shown = "web\t192.0.2.1\t"

	wantIDs := []string{
		`"direct":"192.0.2.1":"":"1":#1`,
		`"tcp":"192.0.2.1":"443":"1":#1`,
		`"ssh":"192.0.2.1":"jump":"":"Linux":"1":#1`,
		`"quic":"192.0.2.1":"443":"1":"a\tb\r\nc":"":"noverify":#1`,
		`"direct":"192.0.2.1":"":"1":#2`,
	}

	lines := strings.Split(strings.TrimSuffix(string(index), "\n"), "\n")
	if len(lines) != len(wantIDs) {
		t.Fatalf("index =\n%s\nwant %d lines", index, len(wantIDs))
	}

	for i, id := range wantIDs {
		sum := sha256.Sum256([]byte(id))
		if want := fmt.Sprintf("target-%x.log\t", sum[:12]) + shown + id; lines[i] != want {
			t.Errorf("index line %d = %q, want %q", i, lines[i], want)
		}
	}
}
