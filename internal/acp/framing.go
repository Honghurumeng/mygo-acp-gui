package acp

import (
	"bufio"
	"errors"
	"fmt"
	"io"
)

// maxLineBytes bounds the content of a single newline-delimited message,
// excluding its terminator. The limit is enforced while reading: a
// misbehaving agent that streams a huge unterminated line fails the read
// instead of exhausting the GUI's memory.
const maxLineBytes = 64 << 20

// errLineTooLong is returned (wrapped with the actual limit) when a line
// exceeds the reader's limit. readLoop treats it like any other read error and
// shuts the client down, so every pending call receives it.
var errLineTooLong = errors.New("acp: line too long")

// lineReader splits an ACP stream into newline-delimited messages.
//
// Only '\n' terminates a line. A trailing '\r' is stripped for CRLF streams.
// The reader never splits on U+2028 / U+2029: those are valid JSON string
// content and some agents emit them in message text.
type lineReader struct {
	br         *bufio.Reader
	max        int
	pendingErr error
	eof        bool
}

func newLineReader(r io.Reader) *lineReader {
	return &lineReader{br: bufio.NewReaderSize(r, 64*1024), max: maxLineBytes}
}

// next returns the next line without its terminator. A final line without a
// trailing newline is returned once, followed by io.EOF.
func (l *lineReader) next() ([]byte, error) {
	if l.pendingErr != nil {
		err := l.pendingErr
		l.pendingErr = nil
		return nil, err
	}
	if l.eof {
		return nil, io.EOF
	}

	// ReadSlice keeps memory bounded to the bufio buffer; chunks are copied
	// into line, and the limit is checked before another chunk is appended.
	var line []byte
	for {
		chunk, err := l.br.ReadSlice('\n')
		line = append(line, chunk...)
		if err == nil {
			line = line[:len(line)-1] // drop '\n'
			if len(line) > l.max {
				return nil, l.tooLong()
			}
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			return line, nil
		}
		if err == bufio.ErrBufferFull {
			if len(line) > l.max {
				return nil, l.tooLong()
			}
			continue
		}

		// No terminator: the final line (or a broken stream) ends here.
		if len(line) > l.max {
			return nil, l.tooLong()
		}
		if err == io.EOF {
			l.eof = true
		} else {
			l.pendingErr = err
		}
		if len(line) == 0 {
			return nil, err
		}
		if line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		return line, nil
	}
}

func (l *lineReader) tooLong() error {
	return fmt.Errorf("%w: limit %d bytes", errLineTooLong, l.max)
}
