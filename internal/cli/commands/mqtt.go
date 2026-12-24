package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bsreeram08/apigent/internal/core/template"
	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/protocols/mqtt"
	"github.com/bsreeram08/apigent/internal/protocols/websocket"
	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/bsreeram08/apigent/internal/resolve"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

// MQTTCommand publishes and subscribes to MQTT topics. The broker, topics,
// message, client ID and credentials can hold placeholders, filled from the
// environment and --var. Nothing is saved or recorded.
func MQTTCommand(envStorage env.Store) *cli.Command {
	return &cli.Command{
		Name:  "mqtt",
		Usage: "Publish or subscribe to MQTT topics; all values take {{placeholders}}",
		Description: `The broker is mqtt://host[:1883], mqtts://host[:8883], ws:// or wss://.
Keep credentials in an environment and pass them as placeholders:

  apigent mqtt pub mqtts://{{HOST}} -t devices/1/cmd -m '{"op":"ping"}' -u '{{MQTT_USER}}' -P '{{MQTT_PASSWORD}}'
  apigent mqtt sub mqtts://{{HOST}} -t 'devices/+/status' --count 1 --for 30s`,
		// Shared by the subcommands.
		Flags: append([]cli.Flag{
			&cli.StringFlag{Name: "env", Aliases: []string{"e"}, Usage: "Environment (default: the active one)"},
			&cli.StringSliceFlag{Name: "var", Usage: "KEY=VALUE for a placeholder"},
			&cli.StringFlag{Name: "username", Aliases: []string{"u"}},
			&cli.StringFlag{Name: "password", Aliases: []string{"P"}},
			&cli.StringFlag{Name: "client-id", Usage: "Default random; one in use disconnects its owner"},
			&cli.IntFlag{Name: "qos", Aliases: []string{"q"}, Usage: "0, 1 or 2"},
			&cli.IntFlag{Name: "timeout", Aliases: []string{"T"}, Usage: "Seconds to wait for the broker", Value: 30},
			&cli.BoolFlag{Name: "json", Aliases: []string{"j"}, Usage: "JSON output"},
			confirmEnvFlagDef(),
		}, tlsFlags()...),
		Commands: []*cli.Command{mqttPubCommand(envStorage), mqttSubCommand(envStorage)},
	}
}

func mqttPubCommand(envStorage env.Store) *cli.Command {
	return &cli.Command{
		Name:      "pub",
		Usage:     "Publish one message",
		ArgsUsage: "<broker>",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "topic", Aliases: []string{"t"}},
			&cli.StringFlag{Name: "message", Aliases: []string{"m"}},
			&cli.StringFlag{Name: "file", Aliases: []string{"f"}, Usage: "Send a file as is (- for stdin)"},
			&cli.BoolFlag{Name: "retain", Aliases: []string{"r"}},
		},
		Action: jsonAction(func(ctx context.Context, c *cli.Command) error {
			topic := c.String("topic")
			if topic == "" {
				return cli.Exit("--topic is required", 2)
			}
			if c.IsSet("message") == c.IsSet("file") {
				return cli.Exit("pass either --message or --file", 2)
			}
			s, err := newMQTTSession(ctx, c, envStorage, []string{topic}, c.String("message"))
			if err != nil {
				return err
			}
			if topic = s.topics[0]; topic == "" || strings.ContainsAny(topic, "+#") {
				return cli.Exit("--topic must name one topic, without the wildcards + and #", 2)
			}
			if err := newProtectGuard(c, s.env).check(&types.SavedRequest{Method: "PUBLISH", Name: c.String("topic")}); err != nil {
				return err
			}
			payload := []byte(s.message)
			if path := c.String("file"); c.IsSet("file") {
				if path == "-" {
					payload, err = io.ReadAll(commandReader(c))
				} else {
					payload, err = os.ReadFile(path)
				}
				if err != nil {
					return fmt.Errorf("failed to read the message: %w", err)
				}
			}

			client, err := mqtt.Connect(ctx, s.options)
			if err != nil {
				return s.maskError(err)
			}
			defer client.Close()
			if err := client.Publish(ctx, topic, s.qos, c.Bool("retain"), payload); err != nil {
				return s.maskError(err)
			}
			if jsonOutput(c) {
				return writeJSONLine(os.Stdout, struct {
					OK     bool   `json:"ok"`
					Topic  string `json:"topic"`
					QoS    byte   `json:"qos"`
					Retain bool   `json:"retain,omitempty"`
					Size   int    `json:"size_bytes"`
				}{true, s.mask(topic), s.qos, c.Bool("retain"), len(payload)})
			}
			fmt.Printf("Published %d bytes to %s (QoS %d)\n", len(payload), s.mask(topic), s.qos)
			return nil
		}),
	}
}

func mqttSubCommand(envStorage env.Store) *cli.Command {
	return &cli.Command{
		Name:      "sub",
		Usage:     "Print messages until --count or --for; agent mode needs --for",
		ArgsUsage: "<broker>",
		Flags: []cli.Flag{
			&cli.StringSliceFlag{Name: "topic", Aliases: []string{"t"}, Usage: "Topic or filter, e.g. a/+/b, a/#"},
			&cli.IntFlag{Name: "count", Aliases: []string{"n"}, Usage: "Stop after n messages; fail if fewer came"},
			&cli.DurationFlag{Name: "for", Usage: "Stop after this long, e.g. 30s"},
			&cli.BoolFlag{Name: "pretty", Aliases: []string{"p"}, Usage: "Indent JSON messages"},
		},
		Action: jsonAction(func(ctx context.Context, c *cli.Command) error {
			topics, count, limit := c.StringSlice("topic"), c.Int("count"), c.Duration("for")
			switch {
			case len(topics) == 0:
				return cli.Exit("--topic is required", 2)
			case count < 0 || limit < 0:
				return cli.Exit("--count and --for must not be negative", 2)
			case limit == 0 && agentMode(c):
				return cli.Exit("agent mode needs --for, so that the command ends", 2)
			}
			s, err := newMQTTSession(ctx, c, envStorage, topics, "")
			if err != nil {
				return err
			}
			// Subscribing only reads, except that these two take something
			// away from another client: its messages, or its connection.
			takes := s.options.ClientID != ""
			for _, t := range s.topics {
				takes = takes || strings.HasPrefix(t, "$share/")
			}
			if takes {
				if err := newProtectGuard(c, s.env).check(&types.SavedRequest{Method: "SUBSCRIBE", Name: strings.Join(topics, " ")}); err != nil {
					return err
				}
			}
			return s.maskError(s.subscribe(ctx, count, limit))
		}),
	}
}

// mqttSession is the filled input of one mqtt command.
type mqttSession struct {
	c       *cli.Command
	env     *env.Environment
	options mqtt.Options
	topics  []string
	message string
	qos     byte
	secrets []string
}

// newMQTTSession checks the shared flags of c and fills the placeholders in
// them, in topics and in message. Unfilled ones are asked for on a terminal,
// as run does, and are an error otherwise.
func newMQTTSession(ctx context.Context, c *cli.Command, envStorage env.Store, topics []string, message string) (*mqttSession, error) {
	if c.Args().Len() != 1 {
		return nil, cli.Exit("pass one broker URL, such as mqtts://broker.example.com", 2)
	}
	if qos := c.Int("qos"); qos < 0 || qos > 2 {
		return nil, cli.Exit("--qos must be 0, 1 or 2", 2)
	}
	if c.Int("timeout") <= 0 {
		return nil, cli.Exit("--timeout must be positive", 2)
	}
	if c.String("password") != "" && c.String("username") == "" {
		return nil, cli.Exit("--password needs --username", 2)
	}
	s := &mqttSession{c: c, qos: byte(c.Int("qos"))}

	name := c.String("env")
	if name == "" {
		name, _ = envStorage.GetActiveEnv()
	}
	if name != "" {
		e, err := envStorage.GetEnvByName(name)
		if err != nil || e == nil {
			return nil, cli.Exit(fmt.Sprintf("environment '%s' not found", name), 2)
		}
		s.env = e
	}

	texts := map[string]string{
		"broker":      c.Args().First(),
		"--message":   message,
		"--username":  c.String("username"),
		"--password":  c.String("password"),
		"--client-id": c.String("client-id"),
	}
	for i, t := range topics {
		texts[fmt.Sprintf("--topic %d", i+1)] = t
	}
	filled, scopes, err := fillTexts(ctx, c, s.env, texts)
	if err != nil {
		return nil, err
	}
	for i := range topics {
		s.topics = append(s.topics, filled[fmt.Sprintf("--topic %d", i+1)].Value)
	}
	s.message = filled["--message"].Value
	s.secrets = append(redact.ScopeSecrets(scopes, nil), filled["--password"].Value)

	tlsConfig, err := tlsOptions(c).Build()
	if err != nil {
		return nil, err
	}
	s.options = mqtt.Options{
		Broker:   filled["broker"].Value,
		ClientID: filled["--client-id"].Value,
		Username: filled["--username"].Value,
		Password: filled["--password"].Value,
		TLS:      tlsConfig,
		Timeout:  time.Duration(c.Int("timeout")) * time.Second,
	}
	u, err := mqtt.BrokerURL(s.options.Broker)
	if err != nil {
		return nil, cli.Exit(s.maskError(err).Error(), 2)
	}
	if tlsConfig != nil && !mqtt.Encrypted(u) {
		return nil, cli.Exit(fmt.Sprintf("TLS flags need an mqtts:// or wss:// broker, not %s://", u.Scheme), 2)
	}
	return s, nil
}

// fillTexts fills the placeholders in texts, keyed by where each came from,
// from e and --var. It asks for the missing ones when c may prompt. Ask
// variables follow the rules of run.
func fillTexts(ctx context.Context, c *cli.Command, e *env.Environment, texts map[string]string) (map[string]resolve.Var, resolve.Scopes, error) {
	in, err := newRunInput(ctx, c)
	if err != nil {
		return nil, resolve.Scopes{}, err
	}
	req := &types.SavedRequest{Name: c.FullName()}
	for _, text := range texts {
		req.Ask = append(req.Ask, template.AskNames(text)...)
	}
	if err := in.check(c, req); err != nil {
		return nil, resolve.Scopes{}, err
	}
	fill := func() (map[string]resolve.Var, resolve.Scopes, resolve.Problems) {
		scopes := resolve.WithAsk(in.scopes(nil, e, ""), req)
		filled, problems := resolve.FillValues(texts, scopes, nil)
		return filled, scopes, problems
	}
	filled, scopes, problems := fill()
	if missing := problems.Missing(); in.prompt != nil && len(missing) > 0 {
		for _, name := range missing {
			ask := scopes.Ask[name]
			if err := in.ask(ctx, name, ask || scopes.EnvSecrets[name] || redact.SensitiveName(name), ask); err != nil {
				return nil, scopes, err
			}
		}
		filled, scopes, problems = fill()
	}
	if len(problems) > 0 {
		msgs := make([]string, len(problems))
		for i, p := range problems {
			msgs[i] = strings.TrimPrefix(p.Location, "var ") + ": " + p.Message
		}
		return nil, scopes, errors.New(strings.Join(msgs, "; "))
	}
	return filled, scopes, nil
}

// mask masks the session's secrets in text. Topics are always shown masked.
func (s *mqttSession) mask(text string) string {
	return redact.Replace(text, s.secrets)
}

// maskError masks the session's secrets in the message of err.
func (s *mqttSession) maskError(err error) error {
	if err == nil {
		return nil
	}
	if masked := s.mask(err.Error()); masked != err.Error() {
		return errors.New(masked)
	}
	return err
}

// subscribe prints messages until count of them came (0 for no limit),
// limit passed (0 for none) or ctx is cancelled.
func (s *mqttSession) subscribe(ctx context.Context, count int, limit time.Duration) error {
	client, err := mqtt.Connect(ctx, s.options)
	if err != nil {
		return err
	}
	defer client.Close()

	subscribed := make(chan error, 1)
	go func() { subscribed <- client.Subscribe(ctx, s.topics, s.qos) }()
	var expired <-chan time.Time // starts once subscribed
	confirmed, received := false, 0
	// Messages can come before the confirmation, which may still refuse a
	// topic: enough messages are not a success until it came.
	enough := func() bool { return count > 0 && received >= count }
	end := func() error {
		if received < count {
			return fmt.Errorf("received %d of %d messages", received, count)
		}
		return nil
	}
	for {
		select {
		case err := <-subscribed:
			if err != nil {
				return err
			}
			if confirmed = true; enough() {
				return nil
			}
			if limit > 0 {
				expired = time.After(limit)
			}
			if !jsonOutput(s.c) {
				fmt.Fprintf(os.Stderr, "Subscribed to %s\n", s.mask(strings.Join(s.topics, ", ")))
			}
		case m := <-client.Messages():
			if enough() {
				continue
			}
			if err := s.print(m); err != nil {
				return err
			}
			if received++; confirmed && enough() {
				return nil
			}
		case err := <-client.Lost():
			return fmt.Errorf("connection lost after %d messages: %w", received, err)
		case <-expired:
			return end()
		case <-ctx.Done():
			return end()
		}
	}
}

// print writes one message: a JSON object per line in JSON mode, else the
// topic and the payload.
func (s *mqttSession) print(m mqtt.Message) error {
	topic, payload := s.mask(m.Topic), m.Payload
	if agentMode(s.c) { // as the body of a run
		payload = []byte(s.mask(string(payload)))
	}
	if jsonOutput(s.c) {
		return writeJSONLine(os.Stdout, struct {
			OK       bool   `json:"ok"`
			Topic    string `json:"topic"`
			QoS      byte   `json:"qos"`
			Retained bool   `json:"retained,omitempty"`
			messageBody
		}{true, topic, m.QoS, m.Retained, newMessageBody(payload)})
	}
	if !utf8.Valid(payload) {
		_, err := fmt.Printf("%s (binary, %d bytes)\n%s", topic, len(payload), websocket.FormatHex(payload, 16))
		return err
	}
	if s.c.Bool("pretty") {
		payload = prettyJSON(payload)
	}
	_, err := fmt.Printf("%s %s\n", topic, payload)
	return err
}
