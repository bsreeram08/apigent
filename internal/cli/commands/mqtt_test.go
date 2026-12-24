package commands

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/eclipse/paho.mqtt.golang/packets"
)

// fakeBroker is a minimal MQTT 3.1.1 broker. It accepts one user, records
// connections and published messages, and sends the messages in backlog to
// each new subscriber, before confirming the subscription.
type fakeBroker struct {
	addr    string
	backlog []*packets.PublishPacket
	refuse  bool // refuse subscriptions
	silent  bool // never confirm a publish
	drop    bool // hang up after confirming a subscription

	mu        sync.Mutex
	connects  []*packets.ConnectPacket
	published []*packets.PublishPacket
	filters   []string
}

const (
	mqttUser = "terminal"
	mqttPass = "sk-test-123"
)

func startBroker(t *testing.T, l net.Listener, b *fakeBroker) *fakeBroker {
	t.Helper()
	if l == nil {
		var err error
		if l, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
	}
	b.addr = l.Addr().String()
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go b.serve(conn)
		}
	}()
	return b
}

func (b *fakeBroker) serve(conn net.Conn) {
	defer conn.Close()
	for {
		p, err := packets.ReadPacket(conn)
		if err != nil {
			return
		}
		var reply packets.ControlPacket
		switch p := p.(type) {
		case *packets.ConnectPacket:
			b.mu.Lock()
			b.connects = append(b.connects, p)
			b.mu.Unlock()
			ack := packets.NewControlPacket(packets.Connack).(*packets.ConnackPacket)
			if p.Username != mqttUser || string(p.Password) != mqttPass {
				ack.ReturnCode = packets.ErrRefusedBadUsernameOrPassword
			}
			reply = ack
		case *packets.PublishPacket:
			b.mu.Lock()
			b.published = append(b.published, p)
			b.mu.Unlock()
			if b.silent {
				continue
			}
			switch p.Qos {
			case 0:
				continue
			case 1:
				ack := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
				ack.MessageID = p.MessageID
				reply = ack
			case 2:
				ack := packets.NewControlPacket(packets.Pubrec).(*packets.PubrecPacket)
				ack.MessageID = p.MessageID
				reply = ack
			}
		case *packets.PubrelPacket:
			ack := packets.NewControlPacket(packets.Pubcomp).(*packets.PubcompPacket)
			ack.MessageID = p.MessageID
			reply = ack
		case *packets.SubscribePacket:
			b.mu.Lock()
			b.filters = append(b.filters, p.Topics...)
			b.mu.Unlock()
			for _, m := range b.backlog {
				if m.Write(conn) != nil {
					return
				}
			}
			ack := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
			ack.MessageID = p.MessageID
			for range p.Topics {
				code := byte(0)
				if b.refuse {
					code = 0x80
				}
				ack.ReturnCodes = append(ack.ReturnCodes, code)
			}
			reply = ack
		case *packets.PingreqPacket:
			reply = packets.NewControlPacket(packets.Pingresp)
		default:
			continue
		}
		if reply.Write(conn) != nil {
			return
		}
		if _, ok := p.(*packets.SubscribePacket); ok && b.drop {
			return
		}
	}
}

func (b *fakeBroker) messages() []*packets.PublishPacket {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.published
}

func brokerMessage(topic, payload string) *packets.PublishPacket {
	p := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
	p.TopicName, p.Payload = topic, []byte(payload)
	return p
}

// mqttEnvs is a store whose active environment holds the broker's address
// and credentials.
func mqttEnvs(t *testing.T, b *fakeBroker, protected bool) env.Store {
	t.Helper()
	envs := env.NewMemoryStore()
	dev := env.NewEnvironment("dev", "")
	dev.SetVariable("HOST", b.addr)
	dev.SetVariable("MQTT_USER", mqttUser)
	dev.SetVariable("MQTT_PASS", mqttPass)
	dev.SecretKeys["MQTT_PASS"] = true
	dev.SetVariable("DEVICE", "42")
	dev.Protected = protected
	if err := envs.SaveEnv(dev); err != nil {
		t.Fatal(err)
	}
	if err := envs.SetActiveEnv("dev"); err != nil {
		t.Fatal(err)
	}
	return envs
}

var mqttLogin = []string{"-u", "{{MQTT_USER}}", "-P", "{{MQTT_PASS}}", "-T", "2"}

func runMQTT(t *testing.T, envs env.Store, args ...string) (string, error) {
	t.Helper()
	return runProtocol(t, MQTTCommand(envs), append(args, mqttLogin...)...)
}

func TestMQTTPubFillsPlaceholdersAndConfirms(t *testing.T) {
	for qos, flag := range []string{"0", "1", "2"} {
		b := startBroker(t, nil, &fakeBroker{})
		out, err := runMQTT(t, mqttEnvs(t, b, false), "--agent", "mqtt", "pub", "mqtt://{{HOST}}",
			"-t", "devices/{{DEVICE}}/cmd", "-m", `{"op":"{{OP}}"}`, "--var", "OP=ping", "--qos", flag, "--retain")
		if err != nil {
			t.Fatalf("QoS %d: %v", qos, err)
		}
		want := `{"ok":true,"topic":"devices/42/cmd","qos":` + flag + `,"retain":true,"size_bytes":13}`
		if strings.TrimSpace(out) != want {
			t.Errorf("output = %s, want %s", out, want)
		}
		deadline := time.Now().Add(2 * time.Second) // QoS 0 is not confirmed
		for len(b.messages()) == 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		got := b.messages()
		if len(got) != 1 || got[0].TopicName != "devices/42/cmd" || string(got[0].Payload) != `{"op":"ping"}` || int(got[0].Qos) != qos || !got[0].Retain {
			t.Errorf("QoS %d: broker got %v", qos, got)
		}
		if id := b.connects[0].ClientIdentifier; len(id) == 0 || len(id) > 23 {
			t.Errorf("client ID %q must have 1 to 23 characters", id)
		}
	}
}

func TestMQTTPubSendsAFileAsIs(t *testing.T) {
	b := startBroker(t, nil, &fakeBroker{})
	path := filepath.Join(t.TempDir(), "payload")
	if err := os.WriteFile(path, []byte("\xff{{NOT_FILLED}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runMQTT(t, mqttEnvs(t, b, false), "mqtt", "pub", "{{HOST}}", "-t", "a", "-f", path, "-q", "1"); err != nil {
		t.Fatal(err)
	}
	if got := b.messages(); len(got) != 1 || string(got[0].Payload) != "\xff{{NOT_FILLED}}\n" {
		t.Errorf("broker got %v", got)
	}
}

func TestMQTTUsageErrorsSendNothing(t *testing.T) {
	b := startBroker(t, nil, &fakeBroker{})
	envs := mqttEnvs(t, b, false)
	for want, args := range map[string][]string{
		"--topic is required":       {"mqtt", "pub", "{{HOST}}", "-m", "x"},
		"either --message":          {"mqtt", "pub", "{{HOST}}", "-t", "a"},
		"wildcards":                 {"mqtt", "pub", "{{HOST}}", "-t", "a/#", "-m", "x"},
		"one broker":                {"mqtt", "pub", "-t", "a", "-m", "x"},
		"--qos":                     {"mqtt", "pub", "{{HOST}}", "-t", "a", "-m", "x", "-q", "3"},
		"TLS flags need":            {"mqtt", "pub", "{{HOST}}", "-t", "a", "-m", "x", "-k"},
		"unsupported broker scheme": {"mqtt", "pub", "http://{{HOST}}", "-t", "a", "-m", "x"},
		"must not contain":          {"mqtt", "pub", "mqtt://u:{{MQTT_PASS}}@{{HOST}}", "-t", "a", "-m", "x"},
		`--message: missing required variable "NOPE"`: {"--no-input", "mqtt", "pub", "{{HOST}}", "-t", "a", "-m", "{{NOPE}}"},
		"cannot be set by an agent":                   {"--agent", "mqtt", "pub", "{{HOST}}", "-t", "a", "-m", "{{CODE:ask}}", "--var", "CODE=123456"},
		"needs --for":                                 {"--agent", "mqtt", "sub", "{{HOST}}", "-t", "a", "-n", "1"},
	} {
		out, err := runMQTT(t, envs, args...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want an error with %q, got %v", args, want, err)
		}
		if strings.Contains(out, mqttPass) || (err != nil && strings.Contains(err.Error(), mqttPass)) {
			t.Errorf("%q: password shown: %s %v", args, out, err)
		}
	}
	if len(b.connects) != 0 {
		t.Errorf("%d connections, want none", len(b.connects))
	}
}

func TestMQTTProtectedEnvironment(t *testing.T) {
	b := startBroker(t, nil, &fakeBroker{backlog: []*packets.PublishPacket{brokerMessage("a", "1")}})
	envs := mqttEnvs(t, b, true)
	for _, args := range [][]string{
		{"--agent", "mqtt", "pub", "{{HOST}}", "-t", "a", "-m", "x"},
		{"--agent", "mqtt", "pub", "{{HOST}}", "-t", "a", "-m", "x", "--confirm-env", "dev"},
		{"--no-input", "mqtt", "pub", "{{HOST}}", "-t", "a", "-m", "x"},
		{"--agent", "mqtt", "sub", "{{HOST}}", "-t", "$share/g/a", "--for", "1s"},
		{"--agent", "mqtt", "sub", "{{HOST}}", "-t", "a", "--client-id", "pos-1", "--for", "1s"},
	} {
		if _, err := runMQTT(t, envs, args...); err == nil || !strings.Contains(err.Error(), "protected") {
			t.Errorf("%q: want a refusal, got %v", args, err)
		}
	}
	if len(b.connects) != 0 {
		t.Fatalf("%d connections, want none", len(b.connects))
	}
	if _, err := runMQTT(t, envs, "mqtt", "pub", "{{HOST}}", "-t", "a", "-m", "x", "-q", "1", "--confirm-env", "dev"); err != nil {
		t.Errorf("confirmed publish: %v", err)
	}
	if _, err := runMQTT(t, envs, "--agent", "mqtt", "sub", "{{HOST}}", "-t", "a", "-n", "1", "--for", "2s"); err != nil {
		t.Errorf("subscribing only reads: %v", err)
	}
}

func TestMQTTSubPrintsMessages(t *testing.T) {
	b := startBroker(t, nil, &fakeBroker{backlog: []*packets.PublishPacket{
		brokerMessage("a/1", `{"n":12345678901234567890}`),
		brokerMessage("a/2", "secret is "+mqttPass),
		brokerMessage("a/3", "\xff\x00"),
	}})
	envs := mqttEnvs(t, b, false)

	// Both filters match every topic; each message must appear once.
	out, err := runMQTT(t, envs, "--agent", "mqtt", "sub", "{{HOST}}", "-t", "a/#", "-t", "a/+", "-n", "3", "--for", "3s")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"ok":true,"topic":"a/1","qos":0,"body":{"n":12345678901234567890}}
{"ok":true,"topic":"a/2","qos":0,"body":"secret is ` + redact.Mask + `"}
{"ok":true,"topic":"a/3","qos":0,"body_base64":"/wA="}
`
	if out != want {
		t.Errorf("got:\n%swant:\n%s", out, want)
	}
	if len(b.filters) != 2 {
		t.Errorf("filters = %q", b.filters)
	}

	out, err = runMQTT(t, envs, "mqtt", "sub", "{{HOST}}", "-t", "a/#", "-n", "1")
	if err != nil || out != "a/1 {\"n\":12345678901234567890}\n" {
		t.Errorf("text output = %q, %v", out, err)
	}
}

func TestMQTTMasksSecretsInTopics(t *testing.T) {
	b := startBroker(t, nil, &fakeBroker{backlog: []*packets.PublishPacket{brokerMessage("d/"+mqttPass, "hi")}})
	envs := mqttEnvs(t, b, false)
	for _, args := range [][]string{
		{"mqtt", "pub", "{{HOST}}", "-t", "d/{{MQTT_PASS}}", "-m", "x", "-q", "1"},
		{"mqtt", "pub", "{{HOST}}", "-t", "d/{{MQTT_PASS}}", "-m", "x", "-q", "1", "--json"},
		{"mqtt", "sub", "{{HOST}}", "-t", "d/{{MQTT_PASS}}", "-n", "1"},
	} {
		var err error
		out := captureStdoutAndStderr(t, func() {
			var stdout string
			stdout, err = runMQTT(t, envs, args...)
			os.Stdout.WriteString(stdout)
		})
		if err != nil || strings.Contains(out, mqttPass) || !strings.Contains(out, "d/"+redact.Mask) {
			t.Errorf("%q: %v\n%s", args, err, out)
		}
	}
	if got := b.messages(); len(got) != 2 || got[0].TopicName != "d/"+mqttPass {
		t.Errorf("the broker must get the real topic, got %v", got)
	}
}

func TestMQTTSubEnds(t *testing.T) {
	one := []*packets.PublishPacket{brokerMessage("a", "1")}
	for _, c := range []struct {
		name   string
		broker *fakeBroker
		args   []string
		fails  string
	}{
		{"--for passes", &fakeBroker{backlog: one}, []string{"--for", "100ms"}, ""},
		{"too few messages", &fakeBroker{backlog: one}, []string{"--for", "100ms", "-n", "2"}, "received 1 of 2 messages"},
		{"refused", &fakeBroker{refuse: true}, []string{"--for", "5s"}, "refused the subscription"},
		{"refused after enough messages", &fakeBroker{refuse: true, backlog: one}, []string{"--for", "5s", "-n", "1"}, "refused the subscription"},
		{"connection lost", &fakeBroker{drop: true}, []string{"--for", "5s"}, "connection lost"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := startBroker(t, nil, c.broker)
			start := time.Now()
			_, err := runMQTT(t, mqttEnvs(t, b, false), append([]string{"--agent", "mqtt", "sub", "{{HOST}}", "-t", "a"}, c.args...)...)
			if c.fails == "" && err != nil || c.fails != "" && (err == nil || !strings.Contains(err.Error(), c.fails)) {
				t.Errorf("error = %v, want %q", err, c.fails)
			}
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
}

func TestMQTTBrokerFailures(t *testing.T) {
	b := startBroker(t, nil, &fakeBroker{silent: true})
	envs := mqttEnvs(t, b, false)
	pub := []string{"--agent", "mqtt", "pub", "{{HOST}}", "-t", "a", "-m", "x", "-q", "1"}

	out, err := runMQTT(t, envs, pub...)
	var got jsonError
	if err == nil || json.Unmarshal([]byte(out), &got) != nil || got.OK || !strings.Contains(got.Error, "did not confirm") {
		t.Errorf("unconfirmed publish: %q, %v", out, err)
	}

	_, err = runProtocol(t, MQTTCommand(envs), append(pub, "-u", "someone", "-P", "literal-pass")...)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "user name or password") {
		t.Errorf("wrong login: %v", err)
	}
}

func TestMQTTOverTLS(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.StartTLS() // only for its certificate
	defer srv.Close()
	ca := writeServerCA(t, srv)

	plain := startBroker(t, nil, &fakeBroker{})
	// A TLS front that hands the decrypted stream to the broker.
	l := tlsListener(t, srv)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				up, err := net.Dial("tcp", plain.addr)
				if err != nil {
					return
				}
				defer up.Close()
				go io.Copy(up, conn)
				io.Copy(conn, up)
			}()
		}
	}()
	envs := mqttEnvs(t, plain, false)
	args := []string{"mqtt", "pub", "mqtts://" + l.Addr().String(), "-t", "a", "-m", "x", "-q", "1"}
	if _, err := runMQTT(t, envs, args...); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("an unknown certificate must be refused, got %v", err)
	}
	if _, err := runMQTT(t, envs, append(args, "--cacert", ca)...); err != nil {
		t.Errorf("with --cacert: %v", err)
	}
	if got := plain.messages(); len(got) != 1 {
		t.Errorf("broker got %d messages, want 1", len(got))
	}
}
