package pack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// normalize never decodes JSON values: number spelling, duplicate body keys,
// object ordering and string escapes survive lexical whitespace removal.
func normalize(content string, depth int) (string, bool, bool) {
	if jsonDepth(content) > depth {
		return content, false, true
	}
	var out bytes.Buffer
	if err := json.Compact(&out, []byte(content)); err != nil {
		return content, false, false
	}
	normalized := out.String()
	return normalized, normalized != content, false
}

func jsonDepth(content string) int {
	level, maxLevel := 0, 0
	quoted, escape := false, false
	for _, c := range content {
		if quoted {
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '{', '[':
			level++
			if level > maxLevel {
				maxLevel = level
			}
		case '}', ']':
			level--
		}
	}
	return maxLevel
}

var errOutputLimitExceeded = errors.New("pack output limit exceeded")

type limitedJSONWriter struct {
	buf   bytes.Buffer
	limit int64
}

func (w *limitedJSONWriter) Write(p []byte) (int, error) {
	if int64(w.buf.Len())+int64(len(p)) > w.limit {
		return 0, errOutputLimitExceeded
	}
	return w.buf.Write(p)
}

type countingJSONWriter struct {
	n     int64
	limit int64
}

func (w *countingJSONWriter) Write(p []byte) (int, error) {
	w.n += int64(len(p))
	if w.n > w.limit {
		return 0, errOutputLimitExceeded
	}
	return len(p), nil
}

func encodeBoundedJSON(v any, limit int64) ([]byte, error) {
	w := limitedJSONWriter{limit: limit}
	if err := json.NewEncoder(&w).Encode(v); err != nil {
		return nil, err
	}
	return w.buf.Bytes(), nil
}

func encodedJSONLen(s string, limit int64) (int, error) {
	w := countingJSONWriter{limit: limit + 1}
	if err := json.NewEncoder(&w).Encode(s); err != nil {
		return 0, err
	}
	// json.Encoder.Encode appends one trailing newline.
	return int(w.n - 1), nil
}

// render compares complete encoded candidates without allocating past maxOutputBytes.
// Sharing must pay for its array, indices and field names; an exact dictionary never
// aliases content by hash.
func render(doc Document, maxOutputBytes int64) ([]byte, error) {
	counts := make(map[string]int)
	for _, f := range doc.Files {
		counts[*f.Content]++
	}
	refs := make(map[string]int)
	var shared []string
	for i := range doc.Files {
		content := *doc.Files[i].Content
		if _, ok := refs[content]; ok {
			continue
		}
		count := counts[content]
		if count < 2 {
			continue
		}
		encodedLen, err := encodedJSONLen(content, maxOutputBytes)
		if err != nil {
			if errors.Is(err, errOutputLimitExceeded) {
				continue
			}
			return nil, err
		}
		// Content field versus ref field plus one shared entry and delimiter.
		inlineCost := count * (len(`"content":`) + encodedLen)
		sharedCost := count*(len(`"ref":`)+len(strconv.Itoa(len(shared)))) + encodedLen + 1
		if sharedCost >= inlineCost {
			continue
		}
		refs[content] = len(shared)
		shared = append(shared, content)
	}

	var sharedOut []byte
	if len(shared) > 0 {
		sharedDoc := doc
		sharedDoc.Shared = shared
		sharedDoc.Files = make([]File, len(doc.Files))
		for i, f := range doc.Files {
			if ref, ok := refs[*f.Content]; ok {
				r := ref
				sharedDoc.Files[i] = File{Path: f.Path, Ref: &r}
			} else {
				sharedDoc.Files[i] = f
			}
		}
		var err error
		sharedOut, err = encodeBoundedJSON(sharedDoc, maxOutputBytes)
		if err != nil && !errors.Is(err, errOutputLimitExceeded) {
			return nil, err
		}
	}

	inlineLimit := maxOutputBytes
	if sharedOut != nil {
		inlineLimit = int64(len(sharedOut))
	}
	inlineOut, err := encodeBoundedJSON(doc, inlineLimit)
	if err != nil {
		if errors.Is(err, errOutputLimitExceeded) {
			if sharedOut != nil {
				return sharedOut, nil
			}
			return nil, fmt.Errorf("pack output exceeds byte limit %d", maxOutputBytes)
		}
		return nil, err
	}
	if sharedOut != nil && len(sharedOut) < len(inlineOut) {
		return sharedOut, nil
	}
	return inlineOut, nil
}

var _ io.Writer = (*limitedJSONWriter)(nil)
var _ io.Writer = (*countingJSONWriter)(nil)
