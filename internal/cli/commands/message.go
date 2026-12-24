package commands

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/bsreeram08/apigent/internal/tlsconf"
	"github.com/urfave/cli/v3"
)

// messageBody is the content of a WebSocket or MQTT message in JSON output:
// body is the JSON value the message holds, else its text; content that is
// not UTF-8 is in body_base64 instead.
type messageBody struct {
	Body       any    `json:"body,omitempty"`
	BodyBase64 []byte `json:"body_base64,omitempty"`
}

func newMessageBody(data []byte) messageBody {
	switch {
	case !utf8.Valid(data):
		return messageBody{BodyBase64: data}
	case json.Valid(data):
		return messageBody{Body: json.RawMessage(data)}
	}
	return messageBody{Body: string(data)}
}

// prettyJSON indents data when it is JSON and returns it as is otherwise.
func prettyJSON(data []byte) []byte {
	var out bytes.Buffer
	if json.Indent(&out, data, "", "  ") != nil {
		return data
	}
	return out.Bytes()
}

// tlsFlags are the TLS flags of the commands that open a connection
// themselves; tlsOptions reads them.
func tlsFlags() []cli.Flag {
	return []cli.Flag{
		&cli.BoolFlag{Name: "insecure", Aliases: []string{"k"}, Usage: "Skip TLS verification (testing only)"},
		&cli.StringFlag{Name: "cacert", Usage: "CA certificate file"},
		&cli.StringFlag{Name: "cert", Usage: "Client certificate file"},
		&cli.StringFlag{Name: "key", Usage: "Client key file"},
		&cli.StringFlag{Name: "server-name", Usage: "Server name for SNI"},
	}
}

func tlsOptions(c *cli.Command) tlsconf.Options {
	return tlsconf.Options{
		Insecure:   c.Bool("insecure"),
		CAFile:     c.String("cacert"),
		CertFile:   c.String("cert"),
		KeyFile:    c.String("key"),
		ServerName: c.String("server-name"),
	}
}
