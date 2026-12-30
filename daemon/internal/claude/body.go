package claude

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
)

const (
	// The most of one field of a hook's call that is kept. A file that was
	// written or read can be much larger, and is dropped while it comes in.
	maxField = 256 << 10
	maxName  = 100
	// The most a call may weigh. Nothing that Claude does comes near this.
	maxCall = 256 << 20
)

var errCall = errors.New("malformed call")

// readFields reads a JSON object and returns the fields that are wanted, by
// their names. What is not wanted, or is too large, takes no memory. The value
// is nil for a field that was too large.
func readFields(r io.Reader, wanted map[string]bool) (map[string]json.RawMessage, error) {
	limited := &io.LimitedReader{R: r, N: maxCall}
	in := bufio.NewReaderSize(limited, 8<<10)
	out := make(map[string]json.RawMessage)
	next := func() (byte, error) {
		for {
			c, err := in.ReadByte()
			if err != nil {
				return 0, errCall
			}
			if c != ' ' && c != '\n' && c != '\r' && c != '\t' {
				return c, nil
			}
		}
	}
	if c, err := next(); err != nil || c != '{' {
		return nil, errCall
	}
	for first := true; ; first = false {
		c, err := next()
		if err != nil {
			return nil, err
		}
		if c == '}' {
			// To the end, or Claude would see its call cut off.
			_, _ = io.Copy(io.Discard, in)
			return out, nil
		}
		if !first {
			if c != ',' {
				return nil, errCall
			}
			if c, err = next(); err != nil {
				return nil, err
			}
		}
		if c != '"' {
			return nil, errCall
		}
		raw, err := value(in, c, maxName)
		if err != nil {
			return nil, err
		}
		var name string
		if raw != nil && json.Unmarshal(raw, &name) != nil {
			return nil, errCall
		}
		if c, err = next(); err != nil || c != ':' {
			return nil, errCall
		}
		if c, err = next(); err != nil {
			return nil, err
		}
		limit := 0
		if wanted[name] {
			limit = maxField
		}
		raw, err = value(in, c, limit)
		if err != nil {
			return nil, err
		}
		if wanted[name] {
			if raw != nil && !json.Valid(raw) {
				return nil, errCall
			}
			out[name] = raw
		}
	}
}

// value reads a value that begins with c. It returns nil when that is longer
// than limit.
func value(in *bufio.Reader, c byte, limit int) (raw json.RawMessage, err error) {
	keep := limit > 0
	depth, quoted, escaped := 0, false, false
	for {
		if keep {
			if len(raw) >= limit {
				keep, raw = false, nil
			} else {
				raw = append(raw, c)
			}
		}
		switch {
		case escaped:
			escaped = false
		case quoted:
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
		case c == '"':
			quoted = true
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
		}
		if depth < 0 {
			return nil, errCall
		}
		if depth == 0 && !quoted {
			// A string and a bracket end by themselves. A number or a word ends
			// before what follows it.
			if c == '"' || c == '}' || c == ']' {
				return raw, nil
			}
			after, err := in.Peek(1)
			if err != nil {
				return nil, errCall
			}
			switch after[0] {
			case ',', '}', ']', ' ', '\n', '\r', '\t':
				return raw, nil
			}
		}
		if c, err = in.ReadByte(); err != nil {
			return nil, errCall
		}
	}
}
