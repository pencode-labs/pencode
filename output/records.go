package output

import (
	"strings"
	"time"
)

type Level string

const (
	Debug Level = "DEBUG"
	Info  Level = "INFO"
	Warn  Level = "WARN"
	Error Level = "ERROR"
)

// Record is one physical line. Raw keeps the original line ending for copying.
// ID is the one-based byte position in the stream, stable across ring wraps.
type Record struct {
	Raw, Message string
	Level        Level
	ID           uint64
	Millis       int64
}

type stamp struct {
	offset uint64
	millis int64
}

// Timestamp runs cover writes, not lines. A fragmented line takes the time of
// its first byte, and a whole buffer of lines normally needs just one stamp.
func (c *Channel) recordWrite(n int, millis int64) {
	start := c.written
	c.written += uint64(n)
	if n >= Capacity {
		c.stamps = c.stamps[:0]
		c.firstStamp = 0
	} else if c.written > Capacity {
		for c.firstStamp+1 < len(c.stamps) && c.stamps[c.firstStamp+1].offset <= c.written-Capacity {
			c.firstStamp++
		}
	}
	if count := len(c.stamps); count != 0 && c.stamps[count-1].millis == millis {
		return
	}
	if c.firstStamp > 0 && c.firstStamp*2 >= len(c.stamps) {
		c.stamps = c.stamps[:copy(c.stamps, c.stamps[c.firstStamp:])]
		c.firstStamp = 0
	}
	c.stamps = append(c.stamps, stamp{start, millis})
}

// Stream is a reusable reader snapshot. Parsing and filtering never hold the
// store lock or change the byte stream exposed by Channel.Snapshot.
type Stream struct {
	channel  *Channel
	Text     string
	stamps   []stamp
	start    uint64
	revision uint64
}

func (s *Stream) Read(c *Channel) bool {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	if s.channel == c && s.revision == c.revision {
		return false
	}
	s.channel, s.revision = c, c.revision
	s.Text = c.snapshotLocked()
	s.start = c.written - uint64(len(s.Text))
	s.stamps = append(s.stamps[:0], c.stamps[c.firstStamp:]...)
	return true
}

func (s *Stream) Records(yield func(Record) bool) {
	offset, stamps := s.start, s.stamps
	for raw := range strings.SplitAfterSeq(s.Text, "\n") {
		if raw == "" {
			break
		}
		for len(stamps) > 1 && stamps[1].offset <= offset {
			stamps = stamps[1:]
		}
		r := Record{Raw: raw, ID: offset + 1, Millis: stamps[0].millis}
		r.parse(s.channel.Name)
		if !yield(r) {
			break
		}
		offset += uint64(len(raw))
	}
}

func (r *Record) parse(channel string) {
	text := strings.TrimSuffix(strings.TrimSuffix(r.Raw, "\n"), "\r")
	// The server prefixes each line of the shared stderr stream with the
	// extension ID. Keep that attribution even when it resembles a level.
	var prefix string
	if len(text) > 0 && text[0] == '[' {
		if id, rest, ok := strings.Cut(text[1:], "] "); ok {
			if channel == "extensions" {
				prefix, text = text[:len(id)+3], rest
			} else if len(rest) >= 20 && rest[4] == '/' && rest[7] == '/' && strings.HasPrefix(channel, "Extension: ") && strings.EqualFold(id, strings.TrimPrefix(channel, "Extension: ")) {
				text = rest
			}
		}
	}
	// Go's standard logger may supply its own date and fractional time.
	if len(text) >= 20 && text[4] == '/' && text[7] == '/' && text[10] == ' ' {
		if _, rest, ok := strings.Cut(text[11:], " "); ok {
			if t, err := time.ParseInLocation("2006/01/02 15:04:05", text[:len(text)-len(rest)-1], time.Local); err == nil {
				r.Millis, text = t.UnixMilli(), rest
			}
		}
	}
	r.Level = Info
	if len(text) > 0 && text[0] == '[' {
		if label, rest, ok := strings.Cut(text[1:], "] "); ok {
			switch {
			case strings.EqualFold(label, "debug"), strings.EqualFold(label, "log"):
				r.Level, text = Debug, rest
			case strings.EqualFold(label, "info"):
				text = rest
			case strings.EqualFold(label, "warn"), strings.EqualFold(label, "warning"):
				r.Level, text = Warn, rest
			case strings.EqualFold(label, "error"):
				r.Level, text = Error, rest
			}
		}
	} else if strings.HasPrefix(text, "panic:") || strings.HasPrefix(text, "fatal error:") || strings.HasPrefix(text, "Error:") {
		r.Level = Error
	}
	r.Message = prefix + text
}
