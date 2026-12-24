package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigTimeoutAppliesToEveryWayToSend(t *testing.T) {
	t.Parallel()
	url, _ := slowServer(t, 3*time.Second)
	c := newTestCLI(t)
	c.save(t, get("slow", url, ""))
	c.writeFile(t, "config.toml", "[general]\ntimeout = \"150ms\"\n")
	data := c.writeFile(t, "rows.csv", "x\n1\n")
	flow := c.writeFile(t, "flow.yaml", "name: f\nsteps:\n  - id: one\n    request: slow\n")
	for _, name := range []string{"a", "b"} {
		if _, stderr, code := c.run(t, "", "env", "create", name); code != 0 {
			t.Fatalf("env create: %s", stderr)
		}
	}
	mcp := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slow","arguments":{}}}
`
	tests := []struct {
		name  string
		stdin string
		args  []string
	}{
		{"run", "", []string{"run", "slow", "--json"}},
		{"run chain", "", []string{"run", "slow", "--chain", "--json"}},
		{"run data", "", []string{"run", "slow", "--data", data, "--json"}},
		{"run repeat", "", []string{"run", "slow", "--repeat", "2", "--concurrency", "2", "--json"}},
		{"collection run", "", []string{"collection", "run", "col", "--json"}},
		{"flow", "", []string{"flow", "run", flow, "--json"}},
		{"compare", "", []string{"compare", "slow", "--env", "a", "--env", "b", "--json"}},
		{"shell", "open slow\nsend\nquit\n", []string{"shell"}},
		{"mcp", mcp, []string{"mcp"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, _ := c.run(t, tt.stdin, tt.args...)
			if !strings.Contains(stdout, "timed out after 150ms") {
				t.Fatalf("config timeout not applied\nstdout: %s\nstderr: %s", stdout, stderr)
			}
		})
	}
}

func TestTimeoutPrecedence(t *testing.T) {
	t.Parallel()
	url, _ := slowServer(t, 3*time.Second)
	c := newTestCLI(t)
	c.save(t, get("own", url, "200ms"), get("none", url, ""), get("zero", url, "0s"), get("negative", url, "-1s"))
	c.writeFile(t, "config.toml", "[general]\ntimeout = \"300ms\"\n")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"flag beats saved", []string{"own", "--timeout", "100ms"}, "100ms"},
		{"flag beats config", []string{"none", "--timeout", "100ms"}, "100ms"},
		{"saved beats config", []string{"own"}, "200ms"},
		{"config", []string{"none"}, "300ms"},
		{"saved 0s means the default", []string{"zero"}, "300ms"},
		{"saved negative means the default", []string{"negative"}, "300ms"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, _ := c.run(t, "", append([]string{"--agent", "run"}, tt.args...)...)
			if !strings.Contains(stdout, "timed out after "+tt.want) {
				t.Fatalf("want a timeout of %s\nstdout: %s\nstderr: %s", tt.want, stdout, stderr)
			}
		})
	}
}

func TestUnusableConfigWarnsAndCommandsStillWork(t *testing.T) {
	t.Parallel()
	url, _ := slowServer(t, 0)
	c := newTestCLI(t)
	c.save(t, get("fast", url, ""), get("zero", url, "0s"))
	config := filepath.Join(c.dir, "config.toml")

	check := func(t *testing.T, name string, warnings int) {
		t.Helper()
		stdout, stderr, code := c.run(t, "", "--agent", "run", name)
		var out struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal([]byte(stdout), &out); err != nil || !out.OK || code != 0 {
			t.Fatalf("run: code %d, %v\nstdout: %s\nstderr: %s", code, err, stdout, stderr)
		}
		if got := strings.Count(stderr, "default request timeout of 30s"); got != warnings {
			t.Fatalf("want %d warnings, got %d: %q", warnings, got, stderr)
		}
	}

	t.Run("missing file", func(t *testing.T) {
		check(t, "fast", 0)
		check(t, "zero", 0)
	})
	for name, content := range map[string]string{
		"zero":      "[general]\ntimeout = \"0s\"\n",
		"negative":  "[general]\ntimeout = \"-5s\"\n",
		"malformed": "[general]\ntimeout = \"soon\"\n",
		"number":    "[general]\ntimeout = 30\n",
		"not toml":  "[general\n",
	} {
		t.Run(name, func(t *testing.T) {
			c.writeFile(t, "config.toml", content)
			check(t, "fast", 1)
			if _, stderr, code := c.run(t, "", "list"); code != 0 || stderr != "" {
				t.Fatalf("list sends nothing and should not warn: code %d, %q", code, stderr)
			}
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		if err := os.Remove(config); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(config, 0o700); err != nil {
			t.Fatal(err)
		}
		check(t, "fast", 1)
	})
}

func TestBadTimeoutFlagIsAUsageErrorBeforeSending(t *testing.T) {
	t.Parallel()
	url, hits := slowServer(t, 0)
	c := newTestCLI(t)
	c.save(t, get("fast", url, ""))
	data := c.writeFile(t, "rows.csv", "x\n1\n")
	flow := c.writeFile(t, "flow.yaml", "name: f\nsteps:\n  - id: one\n    request: fast\n")
	for _, name := range []string{"a", "b"} {
		if _, stderr, code := c.run(t, "", "env", "create", name); code != 0 {
			t.Fatalf("env create: %s", stderr)
		}
	}
	commands := map[string][]string{
		"run":     {"run", "fast"},
		"repeat":  {"run", "fast", "--repeat", "2"},
		"chain":   {"run", "fast", "--chain"},
		"data":    {"run", "fast", "--data", data},
		"flow":    {"flow", "run", flow},
		"compare": {"compare", "fast", "--env", "a", "--env", "b"},
	}
	for name, args := range commands {
		for _, value := range []string{"0s", "-5s", "soon", "5", ""} {
			t.Run(fmt.Sprintf("%s %q", name, value), func(t *testing.T) {
				stdout, stderr, code := c.run(t, "", append(append([]string{"--agent"}, args...), "--timeout="+value)...)
				if code != 2 {
					t.Errorf("exit code %d, want 2\nstdout: %s\nstderr: %s", code, stdout, stderr)
				}
				var out struct {
					OK    *bool  `json:"ok"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal([]byte(stdout), &out); err != nil {
					t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
				}
				if out.OK == nil || *out.OK || out.Error != "--timeout must be a positive duration, e.g. 5s" {
					t.Errorf("unexpected error object: %s", stdout)
				}
			})
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

func TestMalformedSavedTimeoutIsAnError(t *testing.T) {
	t.Parallel()
	url, hits := slowServer(t, 0)
	c := newTestCLI(t)
	c.save(t, get("bad", url, "soon"))
	for _, args := range [][]string{{"run", "bad"}, {"run", "bad", "--chain"}, {"run", "bad", "--repeat", "1"}, {"collection", "run", "col"}} {
		stdout, stderr, code := c.run(t, "", append([]string{"--agent"}, args...)...)
		if code != 1 || !strings.Contains(stdout, "invalid timeout format 'soon'") {
			t.Errorf("%v: code %d\nstdout: %s\nstderr: %s", args, code, stdout, stderr)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
	if stdout, _, code := c.run(t, "", "--agent", "run", "bad", "--timeout", "5s"); code != 0 {
		t.Errorf("--timeout should override the saved value: %s", stdout)
	}
}
