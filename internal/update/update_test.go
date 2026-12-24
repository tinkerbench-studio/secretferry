package update_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tinkerbench-studio/secretferry/internal/testfake"
	"github.com/tinkerbench-studio/secretferry/internal/update"
)

const (
	oldBinary = "the old program"
	newBinary = "the new program"
)

// client is a Client on a fake releases page, with a binary of its own to replace.
func client(t *testing.T, goos string, releases *testfake.Releases) (*update.Client, string) {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "secretferry")
	if err := os.WriteFile(exe, []byte(oldBinary), 0o750); err != nil { //nolint:gosec // a stand-in for a program, which is executable
		t.Fatal(err)
	}
	cache := t.TempDir()
	return &update.Client{
		BaseURL:    releases.URL(),
		HTTP:       &http.Client{},
		GOOS:       goos,
		GOARCH:     "amd64",
		CacheDir:   func() (string, error) { return cache, nil },
		Executable: func() (string, error) { return exe, nil },
		Now:        func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	}, exe
}

func releases(t *testing.T, tag, goos string) *testfake.Releases {
	t.Helper()
	r := testfake.NewReleases(tag)
	t.Cleanup(r.Server.Close)
	r.Publish(tag, goos, "amd64", newBinary)
	return r
}

// unchanged says the old program is still there, with nothing left beside it.
func unchanged(t *testing.T, exe string) {
	t.Helper()
	if got, _ := os.ReadFile(exe); string(got) != oldBinary {
		t.Errorf("the program became %q", got)
	}
	if entries, _ := os.ReadDir(filepath.Dir(exe)); len(entries) != 1 {
		t.Errorf("files left beside it: %v", entries)
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"v0.4.0", "v0.3.1", true},
		{"v0.10.0", "v0.9.0", true},
		{"v1.0.0", "v0.99.99", true},
		{"v0.3.2", "v0.3.1", true},
		{"v0.3.1", "v0.3.1", false},
		{"v0.3.0", "v0.3.1", false},
		{"v0.3.1", "v0.3.1-pre.2", true},
		{"v0.3.1", "v0.3.2-pre.1", false},
		{"v0.4.0-pre.1", "v0.3.1", false},
		{"v0.4.0", "dev", false},
		{"latest", "v0.3.1", false},
	} {
		if got := update.Newer(c.latest, c.current); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.latest, c.current, got)
		}
	}
	if update.Released("dev") || !update.Released("v0.3.1") || !update.Released("v0.3.1-pre.1") {
		t.Error("Released is wrong")
	}
}

func TestLatestReadsTheRedirect(t *testing.T) {
	r := releases(t, "v1.2.3", "linux")
	c, _ := client(t, "linux", r)
	if tag, err := c.Latest(context.Background()); err != nil || tag != "v1.2.3" {
		t.Errorf("Latest = %q, %v", tag, err)
	}
}

func TestLatestGivesUpOnAnythingElse(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"no release yet": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/o/r/releases")
			w.WriteHeader(http.StatusFound)
		},
		"a server error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"a page, not a redirect": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/o/r/releases/tag/v9.9.9")
		},
		"a tag that is no version": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/o/r/releases/tag/nightly")
			w.WriteHeader(http.StatusFound)
		},
		"a prerelease": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/o/r/releases/tag/v9.9.9-pre.1")
			w.WriteHeader(http.StatusFound)
		},
		"somewhere that is not a release": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/login/v9.9.9")
			w.WriteHeader(http.StatusFound)
		},
	} {
		s := httptest.NewServer(handler)
		c := &update.Client{BaseURL: s.URL, HTTP: &http.Client{}}
		if tag, err := c.Latest(context.Background()); err == nil {
			t.Errorf("%s: Latest = %q", name, tag)
		}
		s.Close()
	}
	// Nothing is listening at all.
	s := httptest.NewServer(http.NotFoundHandler())
	s.Close()
	c := &update.Client{BaseURL: s.URL, HTTP: &http.Client{}}
	if _, err := c.Latest(context.Background()); err == nil {
		t.Error("an unreachable server gave a release")
	}
}

func TestLatestDoesNotWaitForAServerThatDoesNotAnswer(t *testing.T) {
	release := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer s.Close()
	defer close(release)
	c := &update.Client{BaseURL: s.URL, HTTP: &http.Client{}}
	done := make(chan error, 1)
	go func() {
		_, err := c.Latest(context.Background())
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("no error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting after 10s")
	}
}

func TestDueOnceADay(t *testing.T) {
	r := releases(t, "v1.0.0", "linux")
	c, _ := client(t, "linux", r)
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	c.Now = func() time.Time { return now }
	for _, step := range []struct {
		after time.Duration
		want  bool
	}{
		{0, true},
		{0, false},
		{update.Interval - time.Second, false},
		{time.Second, true},
		{-time.Hour, true}, // the recorded time is now in the future
	} {
		now = now.Add(step.after)
		if got := c.Due(); got != step.want {
			t.Errorf("at %v: Due = %v", now, got)
		}
	}
}

func TestNotDueWhenTheTimeCannotBeKept(t *testing.T) {
	// A file where the cache directory should be: nothing can be written under it.
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]func() (string, error){
		"no cache directory":   func() (string, error) { return "", os.ErrNotExist },
		"a cache it can't use": func() (string, error) { return blocked, nil },
	} {
		c := &update.Client{CacheDir: dir, Now: time.Now}
		if c.Due() {
			t.Errorf("%s: Due", name)
		}
	}
	// The directory is fine and the time itself cannot be written.
	cache := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cache, "secretferry", "update-check"), 0o700); err != nil {
		t.Fatal(err)
	}
	c := &update.Client{CacheDir: func() (string, error) { return cache, nil }, Now: time.Now}
	if c.Due() {
		t.Error("an unwritable time: Due")
	}
}

func TestUpgradeSaysWhenTheOldProgramIsStillInUse(t *testing.T) {
	r := releases(t, "v1.2.3", "windows")
	c, exe := client(t, "windows", r)
	// Stands for a running program, which cannot be removed or renamed over.
	if err := os.MkdirAll(filepath.Join(exe+".old", "held"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := c.Upgrade(context.Background(), "v1.2.3")
	if err == nil || !strings.Contains(err.Error(), "still in use") {
		t.Errorf("%v", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != oldBinary {
		t.Errorf("the program became %q", got)
	}
}

func TestUpgradeReplacesTheProgram(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		r := releases(t, "v1.2.3", goos)
		c, exe := client(t, goos, r)
		path, err := c.Upgrade(context.Background(), "v1.2.3")
		if err != nil {
			t.Fatalf("%s: %v", goos, err)
		}
		if got, _ := os.ReadFile(path); string(got) != newBinary {
			t.Errorf("%s: the program is %q", goos, got)
		}
		if info, _ := os.Stat(exe); info.Mode().Perm() != 0o750 {
			t.Errorf("%s: mode %v", goos, info.Mode())
		}
		if entries, _ := os.ReadDir(filepath.Dir(exe)); len(entries) != 1 {
			t.Errorf("%s: files left beside it: %v", goos, entries)
		}
	}
}

func TestUpgradeFollowsALinkToTheProgram(t *testing.T) {
	r := releases(t, "v1.2.3", "linux")
	c, exe := client(t, "linux", r)
	link := filepath.Join(t.TempDir(), "secretferry")
	if err := os.Symlink(exe, link); err != nil {
		t.Skip("no symbolic links here")
	}
	c.Executable = func() (string, error) { return link, nil }
	if _, err := c.Upgrade(context.Background(), "v1.2.3"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if got, _ := os.ReadFile(exe); string(got) != newBinary {
		t.Errorf("the program is %q", got)
	}
}

func TestUpgradeRefusesAndChangesNothing(t *testing.T) {
	const tag, archive = "v1.2.3", "secretferry_v1.2.3_linux_amd64.tar.gz"
	for name, c := range map[string]struct {
		spoil func(r *testfake.Releases)
		says  string
	}{
		"a download that does not match its checksum": {
			func(r *testfake.Releases) { r.Files[tag+"/"+archive] = append(r.Files[tag+"/"+archive], 0) },
			"does not match its checksum",
		},
		"no checksums.txt": {
			func(r *testfake.Releases) { delete(r.Files, tag+"/checksums.txt") },
			"Could not download checksums.txt",
		},
		"no checksum for the archive": {
			func(r *testfake.Releases) { r.Files[tag+"/checksums.txt"] = []byte("abc  other.tar.gz\n") },
			"has no checksum for",
		},
		"no archive": {
			func(r *testfake.Releases) { delete(r.Files, tag+"/"+archive) },
			"Could not download " + archive,
		},
		"an archive without the binary": {
			func(r *testfake.Releases) { r.Put(tag, archive, testfake.TarGz("elsewhere/secretferry", newBinary)) },
			"does not hold the binary",
		},
	} {
		r := releases(t, tag, "linux")
		c.spoil(r)
		u, exe := client(t, "linux", r)
		_, err := u.Upgrade(context.Background(), tag)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
		unchanged(t, exe)
	}
}

func TestUpgradeRefusesATagThatIsNoVersion(t *testing.T) {
	r := releases(t, "v1.2.3", "linux")
	c, exe := client(t, "linux", r)
	if _, err := c.Upgrade(context.Background(), "../../v1.2.3"); err == nil {
		t.Error("accepted")
	}
	if len(r.Requests()) != 0 {
		t.Errorf("requested %v", r.Requests())
	}
	unchanged(t, exe)
}

func TestUpgradeDoesNotFollowARedirectOffHTTPS(t *testing.T) {
	r := releases(t, "v1.2.3", "linux") // plain http
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, r.URL()+req.URL.Path, http.StatusFound) //nolint:gosec // the redirect the test is about
	}))
	defer secure.Close()
	c, exe := client(t, "linux", r)
	c.BaseURL, c.HTTP = secure.URL, secure.Client()
	if _, err := c.Upgrade(context.Background(), "v1.2.3"); err == nil {
		t.Error("followed")
	}
	if len(r.Requests()) != 0 {
		t.Errorf("requested %v", r.Requests())
	}
	unchanged(t, exe)
}
