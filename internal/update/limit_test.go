package update

import (
	"strings"
	"testing"
)

// endless gives zeros for ever, and counts how many were taken.
type endless struct{ read int64 }

func (e *endless) Read(p []byte) (int, error) {
	// Far past any limit here: stop, or a reader with no bound would fill memory.
	if e.read > 1<<20 {
		panic("read on past the limit")
	}
	clear(p)
	e.read += int64(len(p))
	return len(p), nil
}

func TestReadAtMostStopsAtTheLimit(t *testing.T) {
	const limit = 100
	r := &endless{}
	if _, err := readAtMost(r, limit); err == nil {
		t.Error("accepted")
	}
	if r.read != limit+1 {
		t.Errorf("read %d bytes of a stream limited to %d", r.read, limit)
	}
}

func TestReadAtMostTakesExactlyTheLimit(t *testing.T) {
	const content = "as long as the limit"
	got, err := readAtMost(strings.NewReader(content), int64(len(content)))
	if err != nil || string(got) != content {
		t.Errorf("%q, %v", got, err)
	}
}
