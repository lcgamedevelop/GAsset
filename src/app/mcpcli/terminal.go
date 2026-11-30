package mcpcli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type terminalOutput struct{ io.Writer }

func (w terminalOutput) Write(bytes []byte) (int, error) {
	_, err := io.WriteString(w.Writer, strings.ReplaceAll(string(bytes), "\n", "\r\n"))
	if err != nil {
		return 0, err
	}
	return len(bytes), nil
}

// ServeTerminal runs the MCP command line on an in-process MyGo terminal connection.
func (r *Runner) ServeTerminal(ctx context.Context, connection io.ReadWriteCloser) {
	defer r.Close()
	defer connection.Close()
	input := bufio.NewReader(connection)
	output := terminalOutput{connection}
	if _, err := fmt.Fprintln(output, help); err != nil {
		return
	}
	for ctx.Err() == nil {
		if _, err := io.WriteString(output, "MCP> "); err != nil {
			return
		}
		line, err := terminalLine(input, output)
		if err != nil || strings.TrimSpace(line) == "exit" {
			return
		}
		if line == "" {
			continue
		}
		call, cancel := context.WithTimeout(ctx, 85*time.Second)
		err = r.Execute(call, line, output)
		cancel()
		if err != nil {
			if _, err := fmt.Fprintln(output, err); err != nil {
				return
			}
		}
	}
}

func terminalLine(input *bufio.Reader, output io.Writer) (string, error) {
	line := make([]byte, 0, 256)
	for {
		r, _, err := input.ReadRune()
		if err != nil {
			return "", err
		}
		var echo string
		switch r {
		case '\r', '\n':
			_, err := io.WriteString(output, "\n")
			return string(line), err
		case 3:
			_, err := io.WriteString(output, "^C\n")
			return "", err
		case 4:
			return "", io.EOF
		case 8, 127:
			if len(line) > 0 {
				_, size := utf8.DecodeLastRune(line)
				line = line[:len(line)-size]
				echo = "\b \b"
			}
		case 27:
			skipTerminalEscape(input)
		default:
			if unicode.IsPrint(r) && len(line)+utf8.RuneLen(r) <= 32<<10 {
				line = utf8.AppendRune(line, r)
				echo = string(r)
			}
		}
		if echo != "" {
			if _, err := io.WriteString(output, echo); err != nil {
				return "", err
			}
		}
	}
}

func skipTerminalEscape(input *bufio.Reader) {
	if input.Buffered() == 0 {
		return
	}
	prefix, err := input.ReadByte()
	if err != nil || prefix != '[' && prefix != 'O' {
		return
	}
	for input.Buffered() > 0 {
		part, err := input.ReadByte()
		if err != nil || part >= 0x40 && part <= 0x7e {
			return
		}
	}
}
