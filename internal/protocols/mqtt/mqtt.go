// Package mqtt publishes to and subscribes on an MQTT 3.1.1 broker.
package mqtt

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/bsreeram08/apigent/internal/brand"
	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/google/uuid"
)

// maxPacketSize bounds one incoming packet, which the client holds in memory.
const maxPacketSize = 64 << 20

// Options describe one connection to a broker.
type Options struct {
	// Broker is mqtt://, mqtts://, ws:// or wss://host[:port]; mqtt:// when
	// no scheme is given.
	Broker   string
	ClientID string // random when empty
	Username string
	Password string
	TLS      *tls.Config   // nil for the defaults
	Timeout  time.Duration // for the connection and each acknowledgement
}

// Message is a received message.
type Message struct {
	Topic    string
	QoS      byte
	Retained bool
	Payload  []byte
}

// Client is a connection to a broker. It does not reconnect: a lost
// connection is reported on Lost, because messages may have been missed.
type Client struct {
	conn     paho.Client
	timeout  time.Duration
	messages chan Message
	lost     chan error
	closed   chan struct{}
	close    sync.Once
}

// BrokerURL checks broker and adds the default scheme and port.
func BrokerURL(broker string) (*url.URL, error) {
	if !strings.Contains(broker, "://") {
		broker = "mqtt://" + broker
	}
	u, err := url.Parse(broker)
	if err != nil {
		return nil, fmt.Errorf("invalid broker URL: %w", err)
	}
	port := ""
	switch u.Scheme {
	case "mqtt", "tcp":
		u.Scheme, port = "mqtt", "1883"
	case "mqtts", "ssl", "tls":
		u.Scheme, port = "mqtts", "8883"
	case "ws", "wss":
	default:
		return nil, fmt.Errorf("unsupported broker scheme %q: use mqtt, mqtts, ws or wss", u.Scheme)
	}
	if u.Hostname() == "" {
		return nil, errors.New("the broker URL has no host")
	}
	if u.User != nil {
		return nil, errors.New("the broker URL must not contain credentials: use --username and --password")
	}
	if u.Port() == "" && port != "" {
		u.Host = strings.TrimSuffix(u.Host, ":") + ":" + port
	}
	return u, nil
}

// Encrypted reports whether a connection to u uses TLS.
func Encrypted(u *url.URL) bool {
	return u.Scheme == "mqtts" || u.Scheme == "wss"
}

// Connect connects to the broker with a clean session.
func Connect(ctx context.Context, o Options) (*Client, error) {
	u, err := BrokerURL(o.Broker)
	if err != nil {
		return nil, err
	}
	if o.ClientID == "" {
		// Brokers need only accept IDs of up to 23 letters and digits.
		o.ClientID = brand.Name + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	}
	c := &Client{timeout: o.Timeout, messages: make(chan Message), lost: make(chan error, 1), closed: make(chan struct{})}
	opts := paho.NewClientOptions().
		AddBroker(u.String()).
		SetClientID(o.ClientID).
		SetUsername(o.Username).
		SetPassword(o.Password).
		SetProtocolVersion(4). // 3.1.1, without a second attempt as 3.1
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectTimeout(o.Timeout).
		SetWriteTimeout(o.Timeout).
		SetMaxIncomingPacketSize(maxPacketSize).
		SetConnectionLostHandler(func(_ paho.Client, err error) { c.lost <- err }).
		// One handler for everything received. A handler per topic filter
		// would get a message once for each filter that matches it.
		SetDefaultPublishHandler(func(_ paho.Client, m paho.Message) {
			select {
			case c.messages <- Message{Topic: m.Topic(), QoS: m.Qos(), Retained: m.Retained(), Payload: m.Payload()}:
			case <-c.closed:
			}
		})
	if o.TLS != nil {
		opts.SetTLSConfig(o.TLS)
	}
	c.conn = paho.NewClient(opts)
	if err := c.wait(ctx, c.conn.Connect(), "the connection"); err != nil {
		c.Close()
		return nil, fmt.Errorf("failed to connect to %s: %w", u.Host, err)
	}
	return c, nil
}

// wait waits for the broker to complete token.
func (c *Client) wait(ctx context.Context, token paho.Token, what string) error {
	timer := time.NewTimer(c.timeout)
	defer timer.Stop()
	select {
	case <-token.Done():
		return token.Error()
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return fmt.Errorf("the broker did not confirm %s within %s", what, c.timeout)
	}
}

// Publish sends one message. With QoS 1 or 2 it returns once the broker has
// confirmed it.
func (c *Client) Publish(ctx context.Context, topic string, qos byte, retain bool, payload []byte) error {
	if err := c.wait(ctx, c.conn.Publish(topic, qos, retain, payload), "the message"); err != nil {
		return fmt.Errorf("publish failed: %w", err)
	}
	return nil
}

// Subscribe subscribes to topics. Their messages can arrive before it
// returns, and hold up the confirmation until they are read from Messages.
func (c *Client) Subscribe(ctx context.Context, topics []string, qos byte) error {
	filters := make(map[string]byte, len(topics))
	for _, t := range topics {
		filters[t] = qos
	}
	token := c.conn.SubscribeMultiple(filters, nil)
	if err := c.wait(ctx, token, "the subscription"); err != nil {
		return fmt.Errorf("subscribe failed: %w", err)
	}
	for topic, code := range token.(*paho.SubscribeToken).Result() {
		if code > 2 {
			return fmt.Errorf("the broker refused the subscription to %q", topic)
		}
	}
	return nil
}

// Messages receives the messages of the subscribed topics.
func (c *Client) Messages() <-chan Message { return c.messages }

// Lost receives the error when the connection is lost.
func (c *Client) Lost() <-chan error { return c.lost }

// Close disconnects, giving messages being sent a moment to leave.
func (c *Client) Close() {
	c.close.Do(func() {
		close(c.closed)
		c.conn.Disconnect(250)
	})
}
