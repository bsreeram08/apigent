package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/bsreeram08/apigent/internal/client"
	"github.com/bsreeram08/apigent/internal/extract"
	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/bsreeram08/apigent/internal/runner"
	"github.com/bsreeram08/apigent/internal/sealzip"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

const (
	sealFlag    = "seal"
	sealVarFlag = "seal-var"

	// sealedFileName is the one file inside the archive --seal writes.
	sealedFileName = "credentials.json"
)

// sealVarsValue collects --seal-var pairs. A StringSliceFlag would split a
// value at its commas, and a credential can contain them.
type sealVarsValue struct{ pairs []string }

func (v *sealVarsValue) Set(s string) error { v.pairs = append(v.pairs, s); return nil }
func (v *sealVarsValue) Get() any           { return v }
func (v *sealVarsValue) String() string     { return "" } // never show values

// sealVarsFlag makes help and docs describe the flag as the repeatable
// string flag it is.
type sealVarsFlag struct{ *cli.GenericFlag }

func (sealVarsFlag) TypeName() string       { return "string" }
func (sealVarsFlag) IsMultiValueFlag() bool { return true }

func sealFlagDefs() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:  sealFlag,
			Usage: "On 2xx, write extracted values to a new AES-256 zip",
		},
		sealVarsFlag{&cli.GenericFlag{
			Name:  sealVarFlag,
			Usage: "Also seal KEY=VALUE (repeatable)",
			Value: &sealVarsValue{},
		}},
	}
}

// sealer seals the variables extracted from one response, and the
// --seal-var values, into an encrypted zip.
type sealer struct {
	path   string
	extras map[string]string
	rules  []types.Extract

	// Set by run.
	out *sealedOutput
	err error
	// names are the sealed variables; hide holds their values, and
	// hideRules the redact rules that select them in the response.
	names     map[string]bool
	hide      []string
	hideRules []string
	// hideBody is set when a value cannot be masked inside the body.
	hideBody bool
}

// sealedOutput reports what --seal did: the "sealed" object of run --json.
type sealedOutput struct {
	File      string   `json:"file,omitempty"`
	Variables []string `json:"variables,omitempty"`
	Password  string   `json:"password,omitempty"`
	Error     string   `json:"error,omitempty"`
	// Values holds the values when they could not be sealed after a 2xx
	// response: they may not be obtainable again.
	Values map[string]string `json:"values,omitempty"`
}

// sealerOf returns the sealer --seal asks for, or nil without --seal.
func sealerOf(c *cli.Command) (*sealer, error) {
	if !c.IsSet(sealFlag) && !c.IsSet(sealVarFlag) {
		return nil, nil
	}
	if agentMode(c) {
		// The result holds the password, which an agent must not see.
		return nil, cli.Exit("--seal and --seal-var are not allowed in agent mode", 2)
	}
	if !c.IsSet(sealFlag) {
		return nil, cli.Exit("--seal-var needs --seal FILE", 2)
	}
	s := &sealer{path: c.String(sealFlag), extras: make(map[string]string)}
	if s.path == "" {
		return nil, cli.Exit("--seal needs a file path", 2)
	}
	// --output and --persist would store the values unsealed.
	for _, flag := range []string{"output", "persist", "chain", "data", repeatFlag, "dry-run"} {
		if c.IsSet(flag) {
			return nil, cli.Exit(fmt.Sprintf("--seal cannot be combined with --%s", flag), 2)
		}
	}
	if vars, ok := c.Value(sealVarFlag).(*sealVarsValue); ok {
		for _, pair := range vars.pairs {
			// Messages never quote the pair: it may be a bare secret.
			key, value, found := strings.Cut(pair, "=")
			if !found || key == "" {
				return nil, cli.Exit("--seal-var needs KEY=VALUE", 2)
			}
			if _, dup := s.extras[key]; dup {
				return nil, cli.Exit(fmt.Sprintf("--seal-var %s is given twice", key), 2)
			}
			if len(value) < redact.MinSecretLen {
				return nil, cli.Exit(fmt.Sprintf("--seal-var %s is shorter than %d characters, too short to mask", key, redact.MinSecretLen), 2)
			}
			s.extras[key] = value
		}
	}
	return s, nil
}

// prepare checks, before anything is sent, that req has something to seal
// and that the file can be created.
func (s *sealer) prepare(req *types.SavedRequest) error {
	s.rules = req.Extracts
	if len(s.rules) == 0 && len(s.extras) == 0 {
		return cli.Exit(fmt.Sprintf("nothing to seal: %q extracts no variables; add some with edit --extract, or pass --seal-var KEY=VALUE", req.Name), 2)
	}
	for _, rule := range s.rules {
		if _, clash := s.extras[rule.Name]; clash {
			return cli.Exit(fmt.Sprintf("--seal-var %s is also extracted by the request", rule.Name), 2)
		}
	}
	f, err := s.create()
	if err != nil {
		return fmt.Errorf("%w; nothing was sent", err)
	}
	// Only a check: an interrupted request must not leave an empty file
	// behind. The real write refuses an existing file again.
	_ = f.Close()
	if err := os.Remove(s.path); err != nil {
		return fmt.Errorf("--seal: %w; nothing was sent", err)
	}
	return nil
}

func (s *sealer) create() (*os.File, error) {
	f, err := os.OpenFile(s.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("--seal: %s already exists", s.path)
	}
	if err != nil {
		return nil, fmt.Errorf("--seal: %w", err)
	}
	return f, nil
}

// run seals the values of execution when its response is 2xx, and makes
// execution keep them out of its record. Call it before the record is
// built. Afterwards s.out and s.err hold the outcome; both are nil when
// there was no response.
func (s *sealer) run(execution *runner.SingleRequestExecution) {
	resp := execution.Response
	ok := resp != nil && resp.StatusCode >= 200 && resp.StatusCode < 300
	values, missing := s.parse(resp)
	for name, value := range values {
		s.names[name] = true
		s.hide = append(s.hide, value)
	}
	// A 2xx body without an expected value may hold it somewhere else, so
	// it is not recorded.
	execution.Conceal(s.hideRules, s.hide, s.hideBody || (ok && len(missing) > 0))

	switch {
	case execution.Result.Skipped:
		s.fail(errors.New("the request was skipped"), nil)
	case resp == nil:
		// The run fails with its own error.
	case !ok:
		s.fail(fmt.Errorf("HTTP %d", resp.StatusCode), nil)
	case len(missing) > 0:
		s.fail(fmt.Errorf("the response has no value for %s", strings.Join(missing, ", ")), values)
	default:
		password, err := s.write(values)
		if err != nil {
			s.fail(err, values)
			return
		}
		s.out = &sealedOutput{File: s.path, Variables: sortedStringKeys(values), Password: password}
	}
}

func (s *sealer) fail(err error, values map[string]string) {
	s.err = fmt.Errorf("not sealed: %w", err)
	s.out = &sealedOutput{Error: s.err.Error(), Values: values}
}

// parse applies each extract rule to resp by itself, so one rule that does
// not fit cannot hide the values of the others. It returns the values found
// with the --seal-var ones, and the names of those not found, and notes how
// to mask them in the response.
func (s *sealer) parse(resp *client.Response) (values map[string]string, missing []string) {
	s.names = make(map[string]bool)
	values = make(map[string]string, len(s.rules)+len(s.extras))
	for name, value := range s.extras {
		values[name] = value
	}
	if resp == nil {
		return values, nil
	}
	extractor := extract.NewExtractor()
	for _, rule := range s.rules {
		found, err := extractor.Extract(resp.Body, resp.Headers, []types.Extract{rule})
		if err != nil || found[rule.Name] == "" {
			missing = append(missing, rule.Name)
			continue
		}
		value := found[rule.Name]
		values[rule.Name] = value
		if r, ok := redactRuleFor(rule.Source); ok {
			s.hideRules = append(s.hideRules, r)
			continue
		}
		// A regex value, or the whole body: only masked by value.
		s.hide = append(s.hide, value)
		var unescaped string // as it reads once the JSON around it is parsed
		if json.Unmarshal([]byte(`"`+value+`"`), &unescaped) == nil {
			s.hide = append(s.hide, unescaped)
		}
		if len(value) < redact.MinSecretLen || !strings.HasPrefix(strings.TrimSpace(rule.Source), "regex:") {
			s.hideBody = true
		}
	}
	return values, missing
}

// redactRuleFor is the response redact rule that masks what the extract
// source selects; ok is false when there is none.
func redactRuleFor(source string) (rule string, ok bool) {
	source = strings.TrimSpace(source)
	method, expr, _ := strings.Cut(source, ":")
	switch method {
	case "header":
		rule = source
	case "jsonpath", "jq":
		// Extract also accepts a path without the leading "$.".
		if !strings.HasPrefix(expr, "$") {
			if !strings.HasPrefix(expr, ".") && !strings.HasPrefix(expr, "[") {
				expr = "." + expr
			}
			expr = "$" + expr
		}
		rule = "jsonpath:" + expr
	default:
		return "", false
	}
	return rule, redact.ValidResponseRule(rule) == nil
}

// write seals values and returns the password. The plaintext only exists
// in memory; what is written is already encrypted.
func (s *sealer) write(values map[string]string) (password string, err error) {
	var plain bytes.Buffer
	if err := writeJSON(&plain, values); err != nil {
		return "", err
	}
	password = sealzip.NewPassword()
	archive, err := sealzip.Seal(sealedFileName, plain.Bytes(), password)
	if err != nil {
		return "", err
	}
	// The values may be gone after this run, so check they can be read back.
	if got, err := sealzip.Open(archive, sealedFileName, password); err != nil || !bytes.Equal(got, plain.Bytes()) {
		return "", errors.New("the archive could not be read back")
	}
	f, err := s.create()
	if err != nil {
		return "", err
	}
	_, err = f.Write(archive)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(s.path)
		return "", fmt.Errorf("--seal: %w", err)
	}
	return password, nil
}

// print reports the outcome as text: the password, or the values that could
// not be sealed. A failure without values is only in s.err.
func (s *sealer) print(w io.Writer) {
	switch {
	case s.out == nil:
	case s.err == nil:
		fmt.Fprintf(w, "Sealed %s in %s\nZip password (shown once): %s\n", strings.Join(s.out.Variables, ", "), s.out.File, s.out.Password)
	case len(s.out.Values) > 0:
		fmt.Fprintf(w, "%v\nValues (shown once, stored nowhere):\n", s.err)
		_ = writeJSON(w, s.out.Values)
	}
}

// maskResponse returns resp with the sealed values masked, for printing.
func (s *sealer) maskResponse(resp client.Response) client.Response {
	body, headers, _ := redact.Response(string(resp.Body), resp.Headers, s.hideRules)
	body = redact.Replace(body, s.hide)
	if s.hideBody {
		body = redact.Mask
	}
	resp.Body = []byte(body)
	resp.Headers = make(http.Header, len(headers))
	for key, vals := range headers {
		vals = slices.Clone(vals)
		for i := range vals {
			vals[i] = redact.Replace(vals[i], s.hide)
		}
		resp.Headers[key] = vals
	}
	return resp
}

// apply adds the outcome to out, the output of an execution, and masks the
// sealed values in it.
func (s *sealer) apply(out runOutput, resp *client.Response) runOutput {
	if resp != nil {
		out.Body = jsonBody(string(s.maskResponse(*resp).Body))
	}
	for name := range out.Extracted {
		if s.names[name] {
			out.Extracted[name] = redact.Mask
		}
	}
	out.Sealed = s.out
	if s.err != nil {
		out.OK = false
		if out.Error == "" {
			out.Error = s.err.Error()
		}
	}
	return out
}
