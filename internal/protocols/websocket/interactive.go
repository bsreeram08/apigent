package websocket

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// InteractiveConfig holds configuration for interactive mode
type InteractiveConfig struct {
	PrettyPrint bool
	Color       bool
	ShowTime    bool
	// OnMessage, when set, gets each received message instead of the text
	// output; sent messages are then not shown.
	OnMessage func(data []byte, t MessageType) error
}

// InteractiveRunner manages the interactive WebSocket session
type InteractiveRunner struct {
	client *Client
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	config InteractiveConfig
}

// NewInteractiveRunner creates a new interactive runner
func NewInteractiveRunner(client *Client, cfg InteractiveConfig) *InteractiveRunner {
	return &InteractiveRunner{
		client: client,
		stdin:  os.Stdin,
		stdout: os.Stdout,
		stderr: os.Stderr,
		config: cfg,
	}
}

// received is a message or the error that ended receiving.
type received struct {
	data []byte
	kind MessageType
	err  error
}

// Run sends each line of stdin as one message and prints the messages
// received, until either side closes the connection or ctx is cancelled. At
// the end of stdin it closes the connection, after printing the messages the
// server sent before it saw that.
func (r *InteractiveRunner) Run(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	in := make(chan received)
	go r.receiveLoop(ctx, in)
	// A blocked read of stdin can't be interrupted; that goroutine ends with
	// the process.
	lines := make(chan string)
	stdinErr := make(chan error, 1)
	go r.stdinLoop(ctx, lines, stdinErr)

	closing := false
	for {
		select {
		case <-ctx.Done():
			stop() // a second Ctrl-C quits at once
			fmt.Fprintf(r.stderr, "\nInterrupted, closing connection...\n")
			return r.client.Close()

		case line, ok := <-lines:
			if !ok {
				lines = nil
				if err := <-stdinErr; err != nil {
					return fmt.Errorf("reading stdin: %w", err)
				}
				closing = true
				if err := r.client.StartClose(); err != nil {
					return err
				}
				continue
			}
			if err := r.client.SendText(line); err != nil {
				return fmt.Errorf("send error: %w", err)
			}
			if r.config.OnMessage == nil {
				fmt.Fprintln(r.stdout, r.formatMessage([]byte(line), "SENT"))
			}

		case msg := <-in:
			if msg.err != nil {
				if closing {
					return nil
				}
				if IsClosed(msg.err) {
					fmt.Fprintln(r.stderr, "Connection closed by server")
					return nil
				}
				return fmt.Errorf("receive error: %w", msg.err)
			}
			switch {
			case r.config.OnMessage != nil:
				if err := r.config.OnMessage(msg.data, msg.kind); err != nil {
					return err
				}
			case msg.kind == MessageTypeBinary:
				fmt.Fprintln(r.stdout, r.formatBinaryMessage(msg.data, "RECV"))
			default:
				fmt.Fprintln(r.stdout, r.formatMessage(msg.data, "RECV"))
			}
		}
	}
}

// receiveLoop passes received messages to out, up to and including the
// first error. Pings are answered by the connection itself.
func (r *InteractiveRunner) receiveLoop(ctx context.Context, out chan<- received) {
	for {
		kind, data, err := r.client.NextReader()
		select {
		case out <- received{data, kind, err}:
		case <-ctx.Done():
			return
		}
		if err != nil {
			return
		}
	}
}

// stdinLoop passes each line of stdin to lines without its line ending, and
// closes lines at the end of input, after storing the read error, if any.
func (r *InteractiveRunner) stdinLoop(ctx context.Context, lines chan<- string, readErr chan<- error) {
	defer close(lines)
	in := bufio.NewReader(r.stdin)
	for {
		line, err := in.ReadString('\n')
		if line != "" {
			select {
			case lines <- strings.TrimRight(line, "\r\n"):
			case <-ctx.Done():
				return
			}
		}
		if err != nil {
			if err == io.EOF {
				err = nil
			}
			readErr <- err
			return
		}
	}
}

// formatMessage formats a text message for display
func (r *InteractiveRunner) formatMessage(data []byte, prefix string) string {
	if r.config.ShowTime {
		timestamp := time.Now().Format("15:04:05.000")
		if r.config.PrettyPrint {
			var jsonData interface{}
			if err := json.Unmarshal(data, &jsonData); err == nil {
				prettyJSON, _ := json.MarshalIndent(jsonData, "", "  ")
				return fmt.Sprintf("[%s] %s:\n%s", timestamp, prefix, string(prettyJSON))
			}
		}
		return fmt.Sprintf("[%s] %s: %s", timestamp, prefix, string(data))
	}

	if r.config.PrettyPrint {
		var jsonData interface{}
		if err := json.Unmarshal(data, &jsonData); err == nil {
			prettyJSON, _ := json.MarshalIndent(jsonData, "", "  ")
			return fmt.Sprintf("%s:\n%s", prefix, string(prettyJSON))
		}
	}
	return fmt.Sprintf("%s: %s", prefix, string(data))
}

// formatBinaryMessage formats binary data for display
func (r *InteractiveRunner) formatBinaryMessage(data []byte, prefix string) string {
	timestamp := ""
	if r.config.ShowTime {
		timestamp = time.Now().Format("15:04:05.000")
	}

	// Show as hex dump for binary
	hexStr := FormatHex(data, 16)
	if timestamp != "" {
		return fmt.Sprintf("[%s] %s (binary %d bytes):\n%s", timestamp, prefix, len(data), hexStr)
	}
	return fmt.Sprintf("%s (binary %d bytes):\n%s", prefix, len(data), hexStr)
}

// FormatHex creates a hex dump string
func FormatHex(data []byte, bytesPerLine int) string {
	var result strings.Builder
	result.Grow(len(data) * 4) // Pre-allocate

	for i := 0; i < len(data); i += bytesPerLine {
		end := i + bytesPerLine
		if end > len(data) {
			end = len(data)
		}
		line := data[i:end]

		// Build hex and ascii parts
		var hexBuilder, asciiBuilder strings.Builder
		hexBuilder.Grow(bytesPerLine * 3)
		asciiBuilder.Grow(bytesPerLine)

		for _, b := range line {
			hexBuilder.WriteString(fmt.Sprintf("%02x ", b))
			if b >= 32 && b <= 126 {
				asciiBuilder.WriteByte(b)
			} else {
				asciiBuilder.WriteByte('.')
			}
		}
		hex := hexBuilder.String()
		ascii := asciiBuilder.String()

		result.WriteString(fmt.Sprintf("  %04x: %-*s|%s|\n", i, bytesPerLine*3, hex, ascii))
	}
	return result.String()
}
