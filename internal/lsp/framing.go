package lsp

import (
	"fmt"
	"io"
	"strconv"
	"strings"
)

// readAnswer preserves the default-policy test and alternative-transport API.
func readAnswer(reader io.Reader) ([]byte, error) {
	return readAnswerWithOptions(reader, TransportOptions{}.normalized())
}

func readAnswerWithOptions(reader io.Reader, options TransportOptions) ([]byte, error) {
	contentLength := -1
	total, headers := 0, 0
	for {
		line, size, err := readHeaderLine(reader, min(options.MaxHeaderLineBytes, options.MaxHeaderBytes-total))
		if err != nil {
			return nil, err
		}
		total += size
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		headers++
		if headers > options.MaxHeaders {
			return nil, fmt.Errorf("lsp: header count exceeds cap")
		}
		name, value, found := strings.Cut(line, ":")
		if !found {
			return nil, fmt.Errorf("lsp: malformed header")
		}
		if !strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			continue
		}
		if contentLength >= 0 {
			return nil, fmt.Errorf("lsp: duplicate Content-Length")
		}
		length, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || length < 0 {
			return nil, fmt.Errorf("lsp: invalid Content-Length")
		}
		contentLength = length
	}
	if contentLength < 0 {
		return nil, fmt.Errorf("lsp: missing Content-Length")
	}
	if contentLength > options.MaxFrameBytes {
		return nil, fmt.Errorf("lsp: frame exceeds byte cap")
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, err
	}
	return body, nil
}

// The cap includes CR/LF delimiters and is checked before every append.
func readHeaderLine(reader io.Reader, limit int) (string, int, error) {
	var builder strings.Builder
	var buf [1]byte
	for size := 0; ; {
		if size >= limit {
			return "", size, fmt.Errorf("lsp: headers exceed byte cap")
		}
		n, err := reader.Read(buf[:])
		if n > 0 {
			size++
			if buf[0] == '\n' {
				return builder.String(), size, nil
			}
			builder.WriteByte(buf[0])
		}
		if err != nil {
			return "", size, err
		}
	}
}
