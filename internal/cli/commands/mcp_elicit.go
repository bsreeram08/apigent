package commands

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bsreeram08/apigent/internal/brand"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/google/uuid"
)

// elicit asks the user for the values of names, which req needs, through
// MCP URL elicitation: the client shows the user a link to a page this
// process serves on 127.0.0.1, the user types the values there, and they
// come straight back here. It returns the values, or a refusal for the tool
// result when they could not be had. The values never pass through the
// client, so the model never sees them. canAsk is false when the client
// cannot do URL elicitation. Several calls may ask at the same time: each has
// its own page and its own request to the client.
func (s *mcpServer) elicit(ctx context.Context, req *types.SavedRequest, names []string, canAsk bool) (map[string]string, string) {
	list := strings.Join(names, ", ")
	terminal := fmt.Sprintf("%s run %q", brand.Name, req.Name)
	if s.envName != "" {
		terminal += " --env " + s.envName
	}
	if !canAsk {
		return nil, fmt.Sprintf("%q needs %s, which %s asks the user for directly and never takes from tool arguments. "+
			"This MCP client does not support URL elicitation (MCP %s), so it cannot ask. "+
			"Ask the user to run it in a terminal instead: %s", req.Name, list, brand.Name, mcpURLElicitationVersion, terminal)
	}

	form, err := startSecretForm(req.Name, names)
	if err != nil {
		return nil, "could not start the page that asks for " + list + ": " + err.Error()
	}
	defer form.close()

	wait := s.elicitationWait
	if wait <= 0 {
		wait = mcpElicitationWait
	}
	id := uuid.New().String()
	resp, err := s.request(ctx, "elicitation/create", map[string]any{
		"mode":          "url",
		"elicitationId": id,
		"url":           form.url,
		"message": fmt.Sprintf("%s needs %s to run %q. Open the link and type %s there: it goes straight to %s on this computer, not to the assistant.",
			brand.Name, list, req.Name, pronoun(len(names)), brand.Name),
	}, wait)
	if err != nil {
		return nil, fmt.Sprintf("could not ask the user for %s: %v. They can run it in a terminal instead: %s", list, err, terminal)
	}
	var result struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(resp.Result, &result)
	if result.Action != "accept" {
		return nil, fmt.Sprintf("the user did not provide %s (%s); the request was not sent", list, orUnknown(result.Action))
	}

	// accept only means the user agreed to open the page; wait for the form.
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case values := <-form.done:
		_ = s.write(rpcRequest{JSONRPC: "2.0", Method: "notifications/elicitation/complete", Params: map[string]any{"elicitationId": id}})
		return values, ""
	case <-ctx.Done():
		return nil, "cancelled while waiting for the user to enter " + list
	case <-s.closed:
		return nil, "the client closed the connection before the user entered " + list
	case <-timer.C:
		return nil, fmt.Sprintf("the user did not enter %s within %s; the request was not sent", list, wait)
	}
}

func pronoun(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

func orUnknown(s string) string {
	if s == "" {
		return "no answer"
	}
	return s
}

// secretForm is a one-time page on 127.0.0.1 that asks for secret values.
// Its URL carries an unguessable token; it accepts one submission, from a
// browser on this computer, and then stops.
type secretForm struct {
	url    string
	done   chan map[string]string
	server *http.Server
}

var secretFormPage = template.Must(template.New("form").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Brand}}: {{.Request}}</title>
<style>
body{font:16px/1.5 system-ui,sans-serif;max-width:34rem;margin:3rem auto;padding:0 1rem;color:#1a1a1a}
label{display:block;margin:1rem 0 .25rem;font-weight:600;font-family:ui-monospace,monospace}
input{width:100%;box-sizing:border-box;padding:.5rem;font:inherit}
button{margin-top:1.5rem;padding:.5rem 1.25rem;font:inherit}
p.note{color:#555;font-size:.9rem}
</style></head><body>
{{if .Done}}<h1>Sent to {{.Brand}}</h1><p>{{.Brand}} is running <b>{{.Request}}</b>. You can close this tab.</p>
{{else}}<h1>{{.Request}}</h1>
<p>{{.Brand}} needs these values to send this request once. They go to {{.Brand}} on this computer and are not stored or shown to the assistant.</p>
<form method="post" autocomplete="off">
{{range .Names}}<label for="{{.}}">{{.}}</label><input id="{{.}}" name="{{.}}" type="password" required>{{end}}
<button type="submit">Send</button></form>
<p class="note">This page works once and stops when the values are sent.</p>{{end}}
</body></html>`))

// startSecretForm serves the page for request on a free port of 127.0.0.1.
func startSecretForm(request string, names []string) (*secretForm, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		listener.Close()
		return nil, err
	}
	host := listener.Addr().String()
	path := "/ask/" + base64.RawURLEncoding.EncodeToString(token)
	f := &secretForm{url: "http://" + host + path, done: make(chan map[string]string, 1)}

	var once sync.Once
	page := func(w http.ResponseWriter, done bool, status int) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_ = secretFormPage.Execute(w, map[string]any{"Brand": brand.Name, "Request": request, "Names": names, "Done": done})
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
		// Only this exact address: a page on another site that rebinds a
		// DNS name to 127.0.0.1 sends its own Host.
		if r.Host != host || subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte(path)) != 1 {
			http.NotFound(w, r)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodGet:
			page(w, false, http.StatusOK)
		case http.MethodPost:
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			values := make(map[string]string, len(names))
			for _, name := range names {
				value := r.PostForm.Get(name)
				if value == "" {
					http.Error(w, name+" is empty", http.StatusBadRequest)
					return
				}
				values[name] = value
			}
			sent := false
			once.Do(func() {
				f.done <- values
				sent = true
			})
			if !sent {
				http.Error(w, "these values were already sent", http.StatusGone)
				return
			}
			page(w, true, http.StatusOK)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	f.server = &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = f.server.Serve(listener) }()
	return f, nil
}

func (f *secretForm) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if f.server.Shutdown(ctx) != nil {
		_ = f.server.Close() // drop connections that are still open
	}
}
