package update_test

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tinkerbench-studio/secretferry/internal/testfake"
)

var errHeld = errors.New("held")

func read(t *testing.T, file string) string {
	t.Helper()
	got, err := os.ReadFile(file) //nolint:gosec // a file the test made
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestUpgradeRemovesWhatTheLastOneLeft(t *testing.T) {
	r := releases(t, "v1.2.3", "windows")
	c, exe := client(t, "windows", r)
	// An empty directory can be removed but not renamed over, so the upgrade
	// gets past it only by removing it first.
	if err := os.Mkdir(exe+".old", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Upgrade(context.Background(), "v1.2.3"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, exe); got != newBinary {
		t.Errorf("the program is %q", got)
	}
}

func TestUpgradeElsewhereLeavesAFileNamedOld(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		r := releases(t, "v1.2.3", goos)
		c, exe := client(t, goos, r)
		if err := os.WriteFile(exe+".old", []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Upgrade(context.Background(), "v1.2.3"); err != nil {
			t.Fatalf("%s: %v", goos, err)
		}
		if got := read(t, exe+".old"); got != "mine" {
			t.Errorf("%s: the file became %q", goos, got)
		}
	}
}

func TestUpgradeOnWindowsPutsTheOldProgramBack(t *testing.T) {
	r := releases(t, "v1.2.3", "windows")
	c, exe := client(t, "windows", r)
	calls := 0
	c.Rename = func(from, to string) error {
		if calls++; calls == 2 { // the new program into place
			return errHeld
		}
		return os.Rename(from, to)
	}
	_, err := c.Upgrade(context.Background(), "v1.2.3")
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("%v", err)
	}
	unchanged(t, exe)
}

func TestUpgradeOnWindowsSaysWhereTheOldProgramIsWhenItCannotPutItBack(t *testing.T) {
	r := releases(t, "v1.2.3", "windows")
	c, exe := client(t, "windows", r)
	calls := 0
	c.Rename = func(from, to string) error {
		if calls++; calls > 1 {
			return errHeld
		}
		return os.Rename(from, to)
	}
	_, err := c.Upgrade(context.Background(), "v1.2.3")
	if err == nil || !strings.Contains(err.Error(), "the old program is at") || !strings.Contains(err.Error(), ".old; rename it back") {
		t.Errorf("%v", err)
	}
	if got := read(t, exe+".old"); got != oldBinary {
		t.Errorf("the old program is %q", got)
	}
}

// Another upgrade has moved the old program aside, and it cannot be moved again.
func TestUpgradeOnWindowsBesideAnotherUpgrade(t *testing.T) {
	for name, c := range map[string]struct {
		there   string // what the other upgrade has put in place so far
		refused bool
	}{
		"which has installed the same release": {there: newBinary},
		"which has not finished":               {there: oldBinary, refused: true},
	} {
		r := releases(t, "v1.2.3", "windows")
		u, exe := client(t, "windows", r)
		u.Rename = func(string, string) error {
			for file, content := range map[string]string{exe + ".old": oldBinary, exe: c.there} {
				if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			return errHeld
		}
		_, err := u.Upgrade(context.Background(), "v1.2.3")
		switch {
		case !c.refused && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.refused && (err == nil || !strings.Contains(err.Error(), "secretferry version") || strings.Contains(err.Error(), "may write") || strings.Contains(err.Error(), "nothing was changed")):
			t.Errorf("%s: %v", name, err)
		}
		if got := read(t, exe); got != c.there {
			t.Errorf("%s: the program became %q", name, got)
		}
	}
}

func TestUpgradeOnWindowsThatCannotMoveTheProgram(t *testing.T) {
	r := releases(t, "v1.2.3", "windows")
	c, exe := client(t, "windows", r)
	c.Rename = func(string, string) error { return errHeld }
	_, err := c.Upgrade(context.Background(), "v1.2.3")
	if err == nil || !strings.Contains(err.Error(), "may write to its directory") {
		t.Errorf("%v", err)
	}
	unchanged(t, exe)
}

// Each download here is good in every way but its size.
func TestUpgradeRefusesADownloadThatIsTooLarge(t *testing.T) {
	const tag, archive = "v1.2.3", "secretferry_v1.2.3_linux_amd64.tar.gz"
	const binary = "secretferry_v1.2.3_linux_amd64/secretferry"
	for name, c := range map[string]struct {
		spoil func(r *testfake.Releases)
		says  string
		goos  string // linux when empty
	}{
		"checksums.txt over 64 KiB": {
			func(r *testfake.Releases) {
				r.Files[tag+"/checksums.txt"] = append(r.Files[tag+"/checksums.txt"], bytes.Repeat([]byte("\n"), 64<<10)...)
			},
			"Could not download checksums.txt", "",
		},
		"an archive over 64 MiB": {
			// What follows the binary's entry is never unpacked.
			func(r *testfake.Releases) {
				r.Put(tag, archive, append(testfake.TarGz(binary, newBinary), make([]byte, 64<<20)...))
			},
			"Could not download " + archive, "",
		},
		"a binary over 128 MiB": {
			func(r *testfake.Releases) { r.Put(tag, archive, zeros(t, binary, 128<<20+1)) },
			"does not hold the binary", "",
		},
		"a binary in a zip over 128 MiB": {
			func(r *testfake.Releases) {
				r.Put(tag, "secretferry_v1.2.3_windows_amd64.zip",
					testfake.Zip("secretferry_v1.2.3_windows_amd64/secretferry.exe", string(make([]byte, 128<<20+1))))
			},
			"does not hold the binary", "windows",
		},
	} {
		goos := cmp.Or(c.goos, "linux")
		r := releases(t, tag, goos)
		c.spoil(r)
		u, exe := client(t, goos, r)
		_, err := u.Upgrade(context.Background(), tag)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
		unchanged(t, exe)
	}
}

// zeros is a gzipped tar archive holding one file of size zero bytes.
func zeros(t *testing.T, name string, size int64) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: size, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 1<<20)
	for left := size; left > 0; left -= int64(len(chunk)) {
		if _, err := w.Write(chunk[:min(left, int64(len(chunk)))]); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestUpgradeRefusesABinaryThatIsNoRegularFile(t *testing.T) {
	const tag = "v1.2.3"
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	header := &tar.Header{Name: "secretferry_v1.2.3_linux_amd64/secretferry", Typeflag: tar.TypeSymlink, Linkname: "elsewhere"}
	if err := errors.Join(w.WriteHeader(header), w.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	r := releases(t, tag, "linux")
	r.Put(tag, "secretferry_v1.2.3_linux_amd64.tar.gz", b.Bytes())
	c, exe := client(t, "linux", r)
	_, err := c.Upgrade(context.Background(), tag)
	if err == nil || !strings.Contains(err.Error(), "does not hold the binary") {
		t.Errorf("%v", err)
	}
	unchanged(t, exe)
}

func TestUpgradeFollowsAtMostNineRedirects(t *testing.T) {
	for redirects, followed := range map[int]bool{9: true, 10: false} {
		r := releases(t, "v1.2.3", "linux")
		hops := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			n, _ := strconv.Atoi(req.URL.Query().Get("hop"))
			to := r.Server.URL + req.URL.Path
			if n+1 < redirects {
				to = req.URL.Path + "?hop=" + strconv.Itoa(n+1)
			}
			http.Redirect(w, req, to, http.StatusFound) //nolint:gosec // the redirect the test is about
		}))
		t.Cleanup(hops.Close)
		c, exe := client(t, "linux", r)
		c.BaseURL = hops.URL + "/releases"
		_, err := c.Upgrade(context.Background(), "v1.2.3")
		if followed {
			if err != nil {
				t.Errorf("%d redirects: %v", redirects, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "Could not download checksums.txt") {
			t.Errorf("%d redirects: %v", redirects, err)
		}
		unchanged(t, exe)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestUpgradeGivesADownloadFiveMinutes(t *testing.T) {
	r := releases(t, "v1.2.3", "linux")
	c, _ := client(t, "linux", r)
	var left []time.Duration
	c.HTTP = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		deadline, ok := req.Context().Deadline()
		if !ok {
			t.Errorf("%s has no deadline", req.URL.Path)
		}
		left = append(left, time.Until(deadline))
		return http.DefaultTransport.RoundTrip(req)
	})}
	if _, err := c.Upgrade(context.Background(), "v1.2.3"); err != nil {
		t.Fatal(err)
	}
	if len(left) != 2 {
		t.Fatalf("%d downloads", len(left))
	}
	for _, d := range left {
		if d > 5*time.Minute || d < 4*time.Minute {
			t.Errorf("a download had %v left", d)
		}
	}
}
