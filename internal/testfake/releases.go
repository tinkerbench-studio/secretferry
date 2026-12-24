package testfake

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// Releases is a fake of the GitHub releases page: /latest redirects to the
// latest tag, and /download/<tag>/<file> serves a file.
type Releases struct {
	Server *httptest.Server
	Latest string
	Files  map[string][]byte // "<tag>/<file>"

	mu       sync.Mutex
	requests []string
}

// NewReleases is a releases page whose latest release is latest, with no files.
func NewReleases(latest string) *Releases {
	r := &Releases{Latest: latest, Files: map[string][]byte{}}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.requests = append(r.requests, req.URL.Path)
		r.mu.Unlock()
		if req.URL.Path == "/releases/latest" {
			http.Redirect(w, req, "/releases/tag/"+r.Latest, http.StatusFound)
			return
		}
		data, ok := r.Files[strings.TrimPrefix(req.URL.Path, "/releases/download/")]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(data)
	}))
	return r
}

// URL is the releases page.
func (r *Releases) URL() string { return r.Server.URL + "/releases" }

// Requests are the paths asked for so far.
func (r *Releases) Requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests...)
}

// Publish adds one platform's archive of a release, and its checksums.txt, named
// as the Release workflow names them.
func (r *Releases) Publish(tag, goos, goarch, binary string) {
	name := "secretferry_" + tag + "_" + goos + "_" + goarch
	if goos == "windows" {
		r.Put(tag, name+".zip", Zip(name+"/secretferry.exe", binary))
		return
	}
	r.Put(tag, name+".tar.gz", TarGz(name+"/secretferry", binary))
}

// Put adds a file to a release and lists it in the release's checksums.txt.
func (r *Releases) Put(tag, file string, data []byte) {
	r.Files[tag+"/"+file] = data
	r.Files[tag+"/checksums.txt"] = fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(data), file)
}

// TarGz is a gzipped tar archive holding one file.
func TarGz(name, content string) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	_ = w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg})
	_, _ = w.Write([]byte(content))
	_ = w.Close()
	_ = gz.Close()
	return b.Bytes()
}

// Zip is a zip archive holding one file.
func Zip(name, content string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, _ := w.Create(name)
	_, _ = f.Write([]byte(content))
	_ = w.Close()
	return b.Bytes()
}
