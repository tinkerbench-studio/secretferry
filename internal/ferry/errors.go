// Package ferry holds what every other package shares: the error type whose
// message is safe to print.
package ferry

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Error is a failure whose message is written for the person at the terminal.
// Nothing that builds one may put a secret value in it: that is the rule the
// whole tool is shaped around, so messages are fixed text plus names.
type Error struct{ msg string }

// Errorf makes an Error. Never pass a secret value as an argument.
func Errorf(format string, args ...any) *Error {
	return &Error{msg: fmt.Sprintf(format, args...)}
}

func (e *Error) Error() string { return e.msg }

// Redact takes a secret value out of a message another service wrote, as it is and JSON-escaped.
func Redact(text, value string) string {
	if value == "" {
		return text
	}
	text = strings.ReplaceAll(text, value, "[redacted]")
	if quoted, err := json.Marshal(value); err == nil && len(quoted) > 2 {
		text = strings.ReplaceAll(text, string(quoted[1:len(quoted)-1]), "[redacted]")
	}
	return text
}
