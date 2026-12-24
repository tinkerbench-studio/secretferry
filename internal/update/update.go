// Package update finds the latest release of the tool and replaces the running
// binary with it. A download is installed only once it matches the release's
// checksums.txt, as the install scripts require.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

// Releases is where the releases are published.
const Releases = "https://github.com/tinkerbench-studio/secretferry/releases"

const (
	// Interval is how long after one automatic check the next may be made.
	Interval = 24 * time.Hour

	lookupTimeout   = 2 * time.Second
	downloadTimeout = 5 * time.Minute

	maxChecksums = 64 << 10
	maxArchive   = 64 << 20
	maxBinary    = 128 << 20
)

// Client is the releases page and the parts of this machine an upgrade touches.
type Client struct {
	BaseURL string // the releases page, without a trailing slash
	HTTP    *http.Client
	GOOS    string
	GOARCH  string
	// CacheDir is where the time of the last check is kept.
	CacheDir func() (string, error)
	// Executable is the path of the running binary.
	Executable func() (string, error)
	Now        func() time.Time
	// Rename moves a file while the binary is replaced; nil means os.Rename.
	Rename func(from, to string) error
}

// ---- versions ----

var versionRe = regexp.MustCompile(`^v(\d{1,9})\.(\d{1,9})\.(\d{1,9})(-[0-9A-Za-z.-]+)?$`)

func parse(v string) (core []int, prerelease bool, ok bool) {
	m := versionRe.FindStringSubmatch(v)
	if m == nil {
		return nil, false, false
	}
	for _, part := range m[1:4] {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false, false
		}
		core = append(core, n)
	}
	return core, m[4] != "", true
}

// Released says whether v is a version a release was built with. A local build
// ("dev") is not, and is never offered an upgrade.
func Released(v string) bool {
	_, _, ok := parse(v)
	return ok
}

// Newer says whether latest, a full release, comes after current. A full release
// comes after its own prereleases.
func Newer(latest, current string) bool {
	l, lpre, lok := parse(latest)
	c, cpre, cok := parse(current)
	if !lok || !cok || lpre {
		return false
	}
	if d := slices.Compare(l, c); d != 0 {
		return d > 0
	}
	return cpre
}

// ---- the latest release ----

// Latest is the tag of the latest full release. It is read from where
// /releases/latest redirects to, as install.sh reads it, and gives up quickly.
func (c *Client) Latest(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	client := *c.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	unknown := ferry.Errorf("Could not find out what the latest release is.")

	res, err := get(ctx, &client, c.BaseURL+"/latest")
	if err != nil {
		return "", unknown
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 300 || res.StatusCode > 399 {
		return "", unknown
	}
	to, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		return "", unknown
	}
	dir, tag := path.Split(to.Path)
	if _, prerelease, ok := parse(tag); !ok || prerelease || !strings.HasSuffix(dir, "/releases/tag/") {
		return "", unknown
	}
	return tag, nil
}

func get(ctx context.Context, client *http.Client, address string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "secretferry")
	return client.Do(req)
}

// ---- how often ----

func (c *Client) stamp() (string, error) {
	dir, err := c.CacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "secretferry", "update-check"), nil
}

// Due says whether an automatic check may be made now, and if so records that
// one was, so that a machine with no network waits for it once a day at most.
// When that cannot be recorded it says no, or every run would check and ask.
func (c *Client) Due() bool {
	file, err := c.stamp()
	if err != nil {
		return false
	}
	now := c.Now()
	if raw, err := os.ReadFile(file); err == nil { //nolint:gosec // a file of our own in the user's cache directory
		last, err := time.Parse(time.RFC3339, strings.TrimSpace(string(raw)))
		// A time in the future is a clock that was wrong, not a recent check.
		if err == nil && !last.After(now) && now.Sub(last) < Interval {
			return false
		}
	}
	return os.MkdirAll(filepath.Dir(file), 0o700) == nil &&
		os.WriteFile(file, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o600) == nil
}

// ---- the upgrade ----

// Upgrade downloads the release for this platform, checks it against the
// release's checksums.txt and puts its binary where the running one is. It
// returns that path. Until the last step the old binary is untouched.
func (c *Client) Upgrade(ctx context.Context, tag string) (string, error) {
	if _, _, ok := parse(tag); !ok {
		return "", ferry.Errorf("That is not a release version.")
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	name := "secretferry_" + tag + "_" + c.GOOS + "_" + c.GOARCH
	archive, binary := name+".tar.gz", name+"/secretferry"
	if c.GOOS == "windows" {
		archive, binary = name+".zip", name+"/secretferry.exe"
	}
	from := c.BaseURL + "/download/" + tag + "/"

	sums, err := c.download(ctx, from+"checksums.txt", maxChecksums)
	if err != nil {
		return "", ferry.Errorf("Could not download checksums.txt from release %s; nothing was changed.", tag)
	}
	want := checksumFor(string(sums), archive)
	if want == "" {
		return "", ferry.Errorf("Release %s has no checksum for %s; nothing was changed.", tag, archive)
	}
	data, err := c.download(ctx, from+archive, maxArchive)
	if err != nil {
		return "", ferry.Errorf("Could not download %s from release %s; nothing was changed.", archive, tag)
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), want) {
		return "", ferry.Errorf("The download does not match its checksum; nothing was changed.")
	}
	var exe []byte
	if c.GOOS == "windows" {
		exe, err = fromZip(data, binary)
	} else {
		exe, err = fromTarGz(data, binary)
	}
	if err != nil {
		return "", ferry.Errorf("%s does not hold the binary; nothing was changed.", archive)
	}
	return c.replace(exe)
}

// download reads an address, refusing more than limit bytes and a redirect that
// leaves https.
func (c *Client) download(ctx context.Context, address string, limit int64) ([]byte, error) {
	client := *c.HTTP
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || (via[0].URL.Scheme == "https" && req.URL.Scheme != "https") {
			return errors.New("refused redirect")
		}
		return nil
	}
	res, err := get(ctx, &client, address)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("not found")
	}
	return readAtMost(res.Body, limit)
}

func readAtMost(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("too large")
	}
	return data, nil
}

func checksumFor(sums, file string) string {
	for _, line := range strings.Split(sums, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[1] == file {
			return fields[0]
		}
	}
	return ""
}

// Only the one entry with the expected name is read, and nothing is written
// where an archive says to.
func fromTarGz(data []byte, want string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	archive := tar.NewReader(gz)
	for {
		header, err := archive.Next()
		if err != nil {
			return nil, err
		}
		if header.Name == want && header.Typeflag == tar.TypeReg {
			return readAtMost(archive, maxBinary)
		}
	}
}

func fromZip(data []byte, want string) ([]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	file, err := archive.Open(want)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return readAtMost(file, maxBinary)
}

// replace writes the new binary beside the running one and renames it into
// place. Windows will not overwrite a running program but will rename it, so
// there the old one is moved aside first.
func (c *Client) replace(exe []byte) (string, error) {
	target, err := c.Executable()
	if err == nil {
		target, err = filepath.EvalSymlinks(target)
	}
	if err != nil {
		return "", ferry.Errorf("Could not find the running program; nothing was changed.")
	}
	refused := ferry.Errorf("Could not replace %s; nothing was changed. Check that you may write to its directory, or run the install script again.", target)

	info, err := os.Stat(target)
	if err != nil {
		return "", refused
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".secretferry-upgrade-*")
	if err != nil {
		return "", refused
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone already once renamed
	_, werr := tmp.Write(exe)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Chmod(tmp.Name(), info.Mode().Perm()) != nil {
		return "", refused
	}

	rename := c.Rename
	if rename == nil {
		rename = os.Rename
	}
	if c.GOOS != "windows" {
		if err := rename(tmp.Name(), target); err != nil {
			return "", refused
		}
		return target, nil
	}
	old := target + ".old"
	_ = os.Remove(old) // left by the last upgrade, which could not delete itself
	if err := rename(target, old); err != nil {
		// Another upgrade running at the same time may have done the work.
		if installed, rerr := os.ReadFile(target); rerr == nil && bytes.Equal(installed, exe) { //nolint:gosec // the running program
			return target, nil
		}
		if _, serr := os.Stat(old); serr == nil {
			return "", ferry.Errorf("Could not replace %s: %s is still in use. Close any other secretferry that is running and try again. If another upgrade was running, `secretferry version` shows which release you have now.", target, old)
		}
		return "", refused
	}
	if err := rename(tmp.Name(), target); err != nil {
		if rename(old, target) != nil {
			return "", ferry.Errorf("The upgrade failed and the old program is at %s; rename it back to %s.", old, target)
		}
		return "", refused
	}
	_ = os.Remove(old) // fails while it is still running
	return target, nil
}
