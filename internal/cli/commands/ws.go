package commands

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/bsreeram08/apigent/internal/protocols/websocket"
	"github.com/urfave/cli/v3"
)

// WSCommand returns a cli.Command for WebSocket requests
func WSCommand() *cli.Command {
	return &cli.Command{
		Name:    "ws",
		Aliases: []string{"websocket"},
		Usage:   "Execute a WebSocket request",
		Flags: append([]cli.Flag{
			&cli.StringFlag{
				Name:    "header",
				Aliases: []string{"H"},
				Usage:   "Custom headers (key:value format)",
			},
			&cli.StringFlag{
				Name:    "send",
				Aliases: []string{"s"},
				Usage:   "Send one message, print the reply, exit",
			},
			&cli.BoolFlag{
				Name:    "interactive",
				Aliases: []string{"i"},
				Usage:   "Send stdin lines (default without --send)",
				Value:   false,
			},
			&cli.BoolFlag{
				Name:    "pretty",
				Aliases: []string{"p"},
				Usage:   "Pretty print JSON messages",
			},
			&cli.BoolFlag{
				Name:    "color",
				Aliases: []string{"c"},
				Usage:   "Syntax highlighting",
			},
			&cli.BoolFlag{
				Name:    "timestamp",
				Aliases: []string{"t"},
				Usage:   "Show timestamps in output",
			},
			&cli.IntFlag{
				Name:    "timeout",
				Aliases: []string{"T"},
				Usage:   "Connection timeout in seconds",
				Value:   30,
			},
			&cli.BoolFlag{
				Name:    "reconnect",
				Aliases: []string{"r"},
				Usage:   "Retry a failed connection",
			},
			&cli.IntFlag{
				Name:  "max-retries",
				Usage: "Connection attempts with --reconnect",
				Value: 3,
			},
			&cli.BoolFlag{
				Name:    "json",
				Aliases: []string{"j"},
				Usage:   "JSON output",
			},
		}, tlsFlags()...),
		Action: jsonAction(func(ctx context.Context, c *cli.Command) error {
			url := c.Args().Get(0)
			if url == "" {
				return cli.Exit("WebSocket URL is required", 2)
			}

			// Parse headers
			headers := make(http.Header)
			if headerStr := c.String("header"); headerStr != "" {
				headerPairs := strings.Split(headerStr, ",")
				for _, pair := range headerPairs {
					parts := strings.SplitN(strings.TrimSpace(pair), ":", 2)
					if len(parts) == 2 {
						headers.Set(strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
					}
				}
			}

			// Create client
			client := websocket.NewClient()
			tlsConfig, err := tlsOptions(c).Build()
			if err != nil {
				return err
			}
			if tlsConfig != nil {
				client.SetTLSConfig(tlsConfig)
			}

			// Configure reconnect if enabled
			if c.Bool("reconnect") {
				client.SetReconnect(true, c.Int("max-retries"), time.Second)
			}

			// Connect with timeout
			connectCtx, cancel := context.WithTimeout(ctx, time.Duration(c.Int("timeout"))*time.Second)
			defer cancel()

			if err := client.Connect(connectCtx, url, headers); err != nil {
				return fmt.Errorf("failed to connect: %w", err)
			}
			defer client.Close()

			// Handle --send (one-shot mode)
			if c.IsSet("send") {
				return wsOneShot(client, c.String("send"), jsonOutput(c), c.Bool("pretty"))
			}

			// Interactive mode
			cfg := websocket.InteractiveConfig{
				PrettyPrint: c.Bool("pretty"),
				Color:       c.Bool("color"),
				ShowTime:    c.Bool("timestamp"),
			}
			if jsonOutput(c) {
				cfg.OnMessage = func(data []byte, t websocket.MessageType) error {
					return writeJSONLine(os.Stdout, newWSMessage(data, t))
				}
			}
			return websocket.NewInteractiveRunner(client, cfg).Run(ctx)
		}),
	}
}

// wsMessage is one received message in JSON mode: --send prints one,
// interactive mode one per line.
type wsMessage struct {
	OK   bool   `json:"ok"`
	Type string `json:"type"`
	messageBody
}

func newWSMessage(data []byte, t websocket.MessageType) wsMessage {
	m := wsMessage{OK: true, Type: "text", messageBody: newMessageBody(data)}
	if t == websocket.MessageTypeBinary {
		m.Type = "binary"
	}
	return m
}

// wsOneShot sends data as given and prints the first reply.
func wsOneShot(client *websocket.Client, data string, asJSON, pretty bool) error {
	if err := client.SendText(data); err != nil {
		return fmt.Errorf("send failed: %w", err)
	}
	reply, msgType, err := client.Receive()
	if err != nil {
		return fmt.Errorf("receive failed: %w", err)
	}
	switch {
	case asJSON:
		return writeJSONLine(os.Stdout, newWSMessage(reply, msgType))
	case msgType == websocket.MessageTypeBinary:
		fmt.Printf("Binary message (%d bytes):\n%s\n", len(reply), websocket.FormatHex(reply, 16))
	case pretty:
		fmt.Println(string(prettyJSON(reply)))
	default:
		fmt.Println(string(reply))
	}
	return nil
}
