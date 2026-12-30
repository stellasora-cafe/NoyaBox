// SPDX-License-Identifier: MIT
package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
)

// Capture is transparent to errors.Is/As. Only the bounded projection below
// may leave the business layer. No arbitrary object serialization.
type captured struct {
	error
	stack  []string
	file   *File
	status int
}

func (e *captured) Unwrap() error      { return e.error }
func Capture(err error) error          { return capture(err, nil, 0) }
func WithFile(err error, f File) error { return capture(err, &f, 0) }
func Status(err error, code int) error { return capture(err, nil, code) }
func StatusCode(err error) int {
	var c *captured
	for errors.As(err, &c) {
		if c.status != 0 {
			return c.status
		}
		err = c.error
	}
	return 0
}
func capture(err error, f *File, status int) error {
	if err == nil {
		return nil
	}
	if f == nil && status == 0 {
		var c *captured
		if errors.As(err, &c) {
			return err
		}
	}
	var pcs [32]uintptr
	n := runtime.Callers(3, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	c := &captured{err, nil, f, status}
	for {
		a, more := frames.Next()
		name := strings.TrimPrefix(a.Function, "github.com/stellasora-cafe/noyabox/")
		fn := filepath.Base(name)
		dir := filepath.Base(filepath.Dir(a.File))
		if dir == "noyabox" {
			dir = "root"
		}
		s := fmt.Sprintf("%s/%s:%d %s", dir, filepath.Base(a.File), a.Line, fn)
		if frameRE.MatchString(s) && !strings.HasPrefix(s, "diagnostics/journal.go:") && !strings.HasPrefix(s, "evidence/") {
			c.stack = append(c.stack, s)
		}
		if !more || len(c.stack) >= 16 {
			break
		}
	}
	return c
}

type File struct {
	Path          string `json:"path,omitempty"`
	Algorithm     string `json:"algorithm,omitempty"`
	Expected      string `json:"expected,omitempty"`
	Actual        string `json:"actual,omitempty"`
	ExpectedBytes *int64 `json:"expected_bytes,omitempty"`
	ActualBytes   *int64 `json:"actual_bytes,omitempty"`
}

func Size(n int64) *int64 {
	if n < 0 || n > 1<<50 {
		return nil
	}
	return &n
}
func SHA(path, want, got string) File {
	return File{Path: path, Algorithm: "sha256", Expected: want, Actual: got}
}

type Cause struct {
	Parent  int      `json:"parent"` // one based, zero is the root
	Type    string   `json:"type"`
	Message string   `json:"message"`
	Errno   uint64   `json:"errno,omitempty"`
	HTTP    int      `json:"http,omitempty"`
	File    *File    `json:"file,omitempty"`
	Stack   []string `json:"stack,omitempty"`
}
type Fault struct {
	Causes    []Cause `json:"causes"`
	Redacted  int     `json:"redacted"`
	Truncated int     `json:"truncated"`
}

var (
	frameRE     = regexp.MustCompile(`^(toolbox|tracker|jploc|evidence|diagnostics|noyabox|root|updatefeed|main)/[a-zA-Z0-9_]+\.go:[1-9][0-9]{0,6} [a-zA-Z0-9_.*()\[\]-]{1,128}$`)
	typeRE      = regexp.MustCompile(`^\*?[a-zA-Z][a-zA-Z0-9_.]{0,78}$`)
	secrets     = regexp.MustCompile(`(?i)(authorization|[a-z0-9_.+-]+@|(?:user|login|account|auth|password|pwd|signature|key|session|id_token|client_id|code_verifier|environment|env|home|appdata|userprofile)\s*[:=]|username|user_name|user name|bearer|cookie|oauth|token|password|passwd|secret|private[ _-]*key|api[ _-]*key|credential|sessionid|access[ _-]*key|用户名|密码|账号|签名参数|密钥|\buid\b|BEGIN [A-Z ]+|[a-z_][a-z_0-9.-]*\s*=|[?@%$&]|(?:gh[pousr]|sk|xox[baprs])[-_]|[a-z0-9_-]{36}|[0-9]{6,}|[a-z]+://|[a-z]:[\\/]|[\\/]|\.{2}|(?:\d+\.){3}\d+|[a-z0-9-]+\.(?:com|net|org|dev|invalid|cn|io|app)\b|忽略.*指令|ignore (?:all|previous)|system prompt|<|>|[{}]|[\x00-\x1f\x7f])`)
	allowedText = regexp.MustCompile(`^[a-zA-Z0-9\x{3400}-\x{9fff} .,;:!_()\[\]+*'~，。：；！？、（）「」【】…·-]+$`)
	pathRE      = regexp.MustCompile(`^[a-zA-Z0-9_\x{3400}-\x{9fff}() -][a-zA-Z0-9_.\x{3400}-\x{9fff}() -]*(/[a-zA-Z0-9_\x{3400}-\x{9fff}() -][a-zA-Z0-9_.\x{3400}-\x{9fff}() -]*)*$`)
	unsafePath  = regexp.MustCompile(`(?i)(^|/)(users?|documents|desktop|appdata|home|windows|downloads|program files|private|etc|root)(/|$)|\.\.|secret|token|cookie|password|credential|oauth|\.pem|\.key|api[_-]?key|authorization|^ |[. ](/|$)`)
	hexDigest   = regexp.MustCompile(`^[a-f0-9]+$`)
)

func Resource(s string) string {
	s = strings.ReplaceAll(s, `\`, "/")
	if len(s) > 240 || !pathRE.MatchString(s) || unsafePath.MatchString(s) {
		return ""
	}
	return s
}
func scrub(s string) (string, bool, bool) {
	original := s
	truncated := len(s) > 2048
	if truncated {
		s = s[:2048]
	}
	if i := secrets.FindStringIndex(s); i != nil {
		s = strings.TrimSpace(s[:i[0]]) + " [redacted]"
	}
	s = strings.TrimSpace(s)
	if !allowedText.MatchString(s) {
		s = "[redacted]"
	}
	if utf8.RuneCountInString(s) > 256 {
		s = string([]rune(s)[:255]) + "…"
		truncated = true
	}
	return s, s != original, truncated
}
func Clean(s string) string { v, _, _ := scrub(s); return v }
func (f File) clean() File {
	f.Path = Resource(f.Path)
	f.Algorithm = strings.ToLower(f.Algorithm)
	if !one(f.Algorithm, "sha256 crc64 md5") {
		f.Algorithm = ""
	}
	digest := func(v string) string {
		v = strings.ToLower(v)
		if f.Algorithm == "crc64" {
			if n, err := strconv.ParseUint(v, 10, 64); err == nil && strconv.FormatUint(n, 10) == v {
				return v
			}
		}
		if (f.Algorithm == "sha256" && len(v) == 64 || f.Algorithm == "md5" && len(v) == 32) && hexDigest.MatchString(v) {
			return v
		}
		return ""
	}
	f.Expected = digest(f.Expected)
	f.Actual = digest(f.Actual)
	if f.ExpectedBytes != nil && Size(*f.ExpectedBytes) == nil {
		f.ExpectedBytes = nil
	}
	if f.ActualBytes != nil && Size(*f.ActualBytes) == nil {
		f.ActualBytes = nil
	}
	return f
}
func message(err error) (out string) {
	defer func() {
		if recover() != nil {
			out = "[redacted]"
		}
	}()
	switch v := err.(type) {
	case *os.PathError:
		return v.Op + " [path]"
	case *os.LinkError:
		return v.Op + " [path]"
	case *url.Error:
		return v.Op + " [url]"
	case *net.OpError:
		return v.Op + " " + v.Net
	case *net.DNSError:
		return v.Err
	case interface{ Unwrap() []error }:
		if g, ok := err.(*fileGroup); ok {
			return g.error.Error()
		}
		if fmt.Sprintf("%T", err) == "*errors.joinError" {
			return "errors.Join"
		}
	}
	text := err.Error()
	// Keep wrapper context, never reintroduce a child path/URL through %w.
	if child := errors.Unwrap(err); child != nil {
		if raw := child.Error(); raw != "" && strings.Contains(text, raw) {
			text = strings.TrimSpace(strings.ReplaceAll(text, raw, "[cause]"))
		}
	} else if many, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range many.Unwrap() {
			if child != nil && child.Error() != "" {
				text = strings.ReplaceAll(text, child.Error(), "[cause]")
			}
		}
	}
	return text
}

type fileGroup struct {
	error
	children []error
}

func (e *fileGroup) Error() string {
	var s strings.Builder
	s.WriteString(e.error.Error())
	for _, ch := range e.children {
		if ch == nil {
			continue
		}
		s.WriteByte('\n')
		var c *captured
		if errors.As(ch, &c) && c.file != nil {
			if path := Resource(c.file.Path); path != "" {
				s.WriteString(path + " ")
			}
		}
		s.WriteString(ch.Error())
	}
	return s.String()
}
func (e *fileGroup) Unwrap() []error { return e.children }

// Group keeps the authored summary while retaining each original cause.
func Group(summary string, children ...error) error { return &fileGroup{errors.New(summary), children} }
func Describe(err error) (f Fault) {
	var visit func(error, int, int)
	visit = func(e error, parent, depth int) {
		if e == nil {
			return
		}
		if depth > 12 || len(f.Causes) >= 24 {
			f.Truncated++
			return
		}
		c := Cause{Parent: parent}
		for {
			w, ok := e.(*captured)
			if !ok {
				break
			}
			if len(w.stack) > 0 {
				c.Stack = w.stack
			}
			if w.status >= 100 && w.status <= 599 {
				c.HTTP = w.status
			}
			if w.file != nil {
				file := w.file.clean()
				if file != *w.file {
					f.Redacted++
				}
				if file != (File{}) {
					if c.File != nil {
						if file.Path == "" {
							file.Path = c.File.Path
						}
						if file.Algorithm == "" {
							file.Algorithm = c.File.Algorithm
							file.Expected = c.File.Expected
							file.Actual = c.File.Actual
						}
						if file.ExpectedBytes == nil {
							file.ExpectedBytes = c.File.ExpectedBytes
						}
						if file.ActualBytes == nil {
							file.ActualBytes = c.File.ActualBytes
						}
					}
					c.File = &file
				}
			}
			e = w.error
		}
		c.Type = fmt.Sprintf("%T", e)
		if !typeRE.MatchString(c.Type) {
			c.Type = "error"
			f.Redacted++
		}
		if n, ok := e.(syscall.Errno); ok && uint64(n) <= 4294967295 {
			c.Errno = uint64(n)
		}
		var red, cut bool
		c.Message, red, cut = scrub(message(e))
		if red || c.Message == "[redacted]" {
			f.Redacted++
		}
		switch e.(type) {
		case *os.PathError, *os.LinkError, *url.Error, *net.DNSError, *net.OpError:
			f.Redacted++
		}
		if cut {
			f.Truncated++
		}
		f.Causes = append(f.Causes, c)
		id := len(f.Causes)
		switch u := e.(type) {
		case interface{ Unwrap() []error }:
			for i, ch := range u.Unwrap() {
				if len(f.Causes) >= 24 || i >= 24 {
					f.Truncated++
					break
				}
				visit(ch, id, depth+1)
			}
		case interface{ Unwrap() error }:
			visit(u.Unwrap(), id, depth+1)
		}
	}
	visit(err, 0, 0)
	for {
		b, _ := json.Marshal(f)
		if len(b) <= 22528 {
			break
		}
		shortened := false
		for i := range f.Causes {
			c := &f.Causes[i]
			if len(c.Stack) > 2 {
				c.Stack = c.Stack[:2]
				f.Truncated++
				shortened = true
			}
		}
		if !shortened {
			f.Causes = f.Causes[:len(f.Causes)-1]
			f.Truncated++
		}
	}
	return
}
func (f Fault) Valid() bool {
	if len(f.Causes) < 1 || len(f.Causes) > 24 || f.Redacted < 0 || f.Truncated < 0 {
		return false
	}
	for i, c := range f.Causes {
		if c.Parent < 0 || i > 0 && (c.Parent == 0 || c.Parent > i) || i == 0 && c.Parent != 0 || !typeRE.MatchString(c.Type) || Clean(c.Message) != c.Message || len(c.Stack) > 16 || c.Errno > 4294967295 || c.HTTP != 0 && (c.HTTP < 100 || c.HTTP > 599) {
			return false
		}
		for _, s := range c.Stack {
			if !frameRE.MatchString(s) {
				return false
			}
		}
		if c.File != nil && (*c.File != c.File.clean() || *c.File == (File{})) {
			return false
		}
	}
	b, _ := json.Marshal(f)
	return len(b) <= 22528
}

// IsCanceled keeps a real sibling failure even when another worker was cancelled.
func IsCanceled(err error) bool {
	if err == nil {
		return false
	}
	if m, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range m.Unwrap() {
			if !IsCanceled(e) {
				return false
			}
		}
		return len(m.Unwrap()) > 0
	}
	if u := errors.Unwrap(err); u != nil {
		return IsCanceled(u)
	}
	return errors.Is(err, context.Canceled)
}
