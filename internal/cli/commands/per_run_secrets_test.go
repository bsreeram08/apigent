package commands

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

// promptCall is one question run asked.
type promptCall struct {
	label  string
	hidden bool
}

// fakeRunPrompt makes run believe stdin is a terminal and answers each
// question from answers, keyed by variable name.
func fakeRunPrompt(t *testing.T, answers map[string]string) *[]promptCall {
	t.Helper()
	var calls []promptCall
	prevTerm, prevPrompt := runStdinIsTerminal, runPrompt
	runStdinIsTerminal = func() bool { return true }
	runPrompt = func(ctx context.Context, label string, hidden bool) (string, error) {
		calls = append(calls, promptCall{label, hidden})
		name, _, _ := strings.Cut(label, " ")
		return answers[name], nil
	}
	t.Cleanup(func() { runStdinIsTerminal, runPrompt = prevTerm, prevPrompt })
	return &calls
}

const (
	fakeCallerToken = "typed-token-123"
	fakeOneTimePass = "otp-pw-98765"
)

// serviceAccountFixture is the "cg create service account" request of the
// feature request: an ask variable for the caller token and a one-time
// password in the response. The server echoes the Authorization header it
// received in the body. The dev environment also defines CG_TOKEN, which an
// ask variable must ignore.
func serviceAccountFixture(t *testing.T) (*memstore.DB, *env.MemoryStore, *[]string) {
	t.Helper()
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"user": "sa-1", "password": fakeOneTimePass},
			"echo": r.Header.Get("Authorization"),
		})
	}))
	t.Cleanup(server.Close)

	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{
		Name:           "cg create service account",
		Method:         "POST",
		URL:            "{{BASE_URL}}/merchants/{{MERCHANT_ID}}/service-accounts",
		Headers:        []types.Header{{Key: "Authorization", Value: "Bearer {{CG_TOKEN}}"}},
		Ask:            []string{"CG_TOKEN"},
		RedactResponse: []string{"jsonpath:$.data.password"},
	})
	envs := env.NewMemoryStore()
	dev := env.NewEnvironment("dev", "")
	dev.SetVariable("BASE_URL", server.URL)
	dev.SetVariable("CG_TOKEN", "env-value-must-be-ignored")
	if err := envs.SaveEnv(dev); err != nil {
		t.Fatal(err)
	}
	return db, envs, &seen
}

// assertRecordsClean fails when any stored execution record, or diag --full
// of the latest one, contains one of secrets.
func assertRecordsClean(t *testing.T, db storage.DB, envs env.Store, secrets ...string) *types.ExecutionHistory {
	t.Helper()
	req, err := db.GetRequestByName("cg create service account")
	if err != nil {
		t.Fatal(err)
	}
	records, err := db.GetHistory(req.ID, 0)
	if err != nil || len(records) == 0 {
		t.Fatalf("want an execution record, got %v (%v)", records, err)
	}
	raw, _ := json.Marshal(records)
	diagOut, _ := captureStreams(t, func() {
		if err := DiagCommand(db, envs).Run(context.Background(), []string{"diag", records[0].ID, "--full"}); err != nil {
			t.Errorf("diag: %v", err)
		}
	})
	for _, secret := range secrets {
		if strings.Contains(string(raw), secret) {
			t.Errorf("execution record holds %q:\n%s", secret, raw)
		}
		if strings.Contains(diagOut, secret) {
			t.Errorf("diag --full shows %q:\n%s", secret, diagOut)
		}
	}
	return records[0]
}

func TestRunAsksForAskVariableHiddenAndKeepsItOutOfRecords(t *testing.T) {
	db, envs, seen := serviceAccountFixture(t)
	calls := fakeRunPrompt(t, map[string]string{"CG_TOKEN": fakeCallerToken})

	var runErr error
	stdout, _ := captureStreams(t, func() {
		runErr = RunCommand(db, envs).Run(context.Background(), []string{"run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m-1"})
	})
	if runErr != nil {
		t.Fatalf("run: %v", runErr)
	}
	if len(*calls) != 1 || !(*calls)[0].hidden || !strings.HasPrefix((*calls)[0].label, "CG_TOKEN") {
		t.Fatalf("want one hidden question for CG_TOKEN, got %+v", *calls)
	}
	if len(*seen) != 1 || (*seen)[0] != "Bearer "+fakeCallerToken {
		t.Fatalf("the typed token must be sent, not the environment's: %v", *seen)
	}
	if !strings.Contains(stdout, fakeOneTimePass) {
		t.Fatalf("the one-time password must be printed once on stdout, got:\n%s", stdout)
	}

	rec := assertRecordsClean(t, db, envs, fakeCallerToken, fakeOneTimePass, "env-value-must-be-ignored")
	if !strings.Contains(rec.Response, `"password":"*****"`) || !strings.Contains(rec.Response, `"user":"sa-1"`) {
		t.Fatalf("record body should keep other fields and mask the password: %s", rec.Response)
	}
	dev, _ := envs.GetEnvByName("dev")
	if dev.Variables["CG_TOKEN"] != "env-value-must-be-ignored" || len(dev.Variables) != 2 {
		t.Fatalf("the environment must not change: %v", dev.Variables)
	}
}

func TestRunAsksForEveryUnfilledPlaceholderOnTerminal(t *testing.T) {
	db, envs, seen := serviceAccountFixture(t)
	calls := fakeRunPrompt(t, map[string]string{"CG_TOKEN": fakeCallerToken, "MERCHANT_ID": "m-2"})

	var runErr error
	captureStreams(t, func() {
		runErr = RunCommand(db, envs).Run(context.Background(), []string{"run", "cg create service account", "--env", "dev"})
	})
	if runErr != nil {
		t.Fatalf("run: %v", runErr)
	}
	want := map[string]bool{"MERCHANT_ID": false, "CG_TOKEN": true}
	if len(*calls) != len(want) {
		t.Fatalf("want %d questions, got %+v", len(want), *calls)
	}
	for _, call := range *calls {
		name, _, _ := strings.Cut(call.label, " ")
		if hidden, ok := want[name]; !ok || hidden != call.hidden {
			t.Errorf("question %+v: want hidden=%v", call, hidden)
		}
	}
	if len(*seen) != 1 {
		t.Fatalf("want one request sent, got %d", len(*seen))
	}
}

func TestRunDoesNotPromptWhenNotInteractive(t *testing.T) {
	for _, extra := range [][]string{{"--no-input"}, {"--json"}} {
		t.Run(extra[0], func(t *testing.T) {
			db, envs, seen := serviceAccountFixture(t)
			calls := fakeRunPrompt(t, map[string]string{"CG_TOKEN": fakeCallerToken})
			root := &cli.Command{Name: "apigent", Flags: GlobalFlags(), Commands: []*cli.Command{RunCommand(db, envs)}}
			var runErr error
			captureStreams(t, func() {
				args := append([]string{"apigent", "run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m"}, extra...)
				if extra[0] == "--no-input" {
					args = []string{"apigent", "--no-input", "run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m"}
				}
				runErr = root.Run(context.Background(), args)
			})
			if runErr == nil || !strings.Contains(runErr.Error(), "missing required variables: CG_TOKEN") {
				t.Fatalf("want missing CG_TOKEN, got %v", runErr)
			}
			if len(*calls) != 0 || len(*seen) != 0 {
				t.Fatalf("nothing may be asked or sent: asked %v, sent %v", *calls, *seen)
			}
		})
	}
}

func TestRunWithoutTerminalFailsAsBefore(t *testing.T) {
	db, envs, seen := serviceAccountFixture(t) // TestMain: stdin is not a terminal
	err := RunCommand(db, envs).Run(context.Background(), []string{"run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m"})
	if err == nil || !strings.Contains(err.Error(), "missing required variables: CG_TOKEN") {
		t.Fatalf("want missing CG_TOKEN, got %v", err)
	}
	if len(*seen) != 0 {
		t.Fatal("nothing may be sent")
	}
}

func TestAgentModeRefusesAskVariableFromVar(t *testing.T) {
	db, envs, seen := serviceAccountFixture(t)
	root := &cli.Command{Name: "apigent", Flags: GlobalFlags(), Commands: []*cli.Command{RunCommand(db, envs)}}
	root.ExitErrHandler = func(context.Context, *cli.Command, error) {}
	var err error
	stdout, _ := captureStreams(t, func() {
		err = root.Run(context.Background(), []string{"apigent", "--agent", "run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m", "--var", "CG_TOKEN=" + fakeCallerToken})
	})
	var exit cli.ExitCoder
	if err == nil || !strings.Contains(err.Error(), "asked every run") {
		t.Fatalf("want refusal, got %v", err)
	}
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("want exit 2, got %v", err)
	}
	if len(*seen) != 0 || strings.Contains(stdout, fakeCallerToken) {
		t.Fatalf("nothing may be sent or echoed: %v %s", *seen, stdout)
	}
}

func TestAgentRunTakesSecretsFromStdinAndMasksThem(t *testing.T) {
	db, envs, seen := serviceAccountFixture(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.WriteString(`{"CG_TOKEN":"` + fakeCallerToken + `"}`)
	w.Close()
	oldStdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = oldStdin }()

	root := &cli.Command{Name: "apigent", Flags: GlobalFlags(), Commands: []*cli.Command{RunCommand(db, envs)}}
	var runErr error
	stdout, _ := captureStreams(t, func() {
		runErr = root.Run(context.Background(), []string{"apigent", "--agent", "run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m", "--" + varsStdinFlag})
	})
	if runErr != nil {
		t.Fatalf("run: %v\n%s", runErr, stdout)
	}
	if len(*seen) != 1 || (*seen)[0] != "Bearer "+fakeCallerToken {
		t.Fatalf("token from stdin must be sent: %v", *seen)
	}
	for _, secret := range []string{fakeCallerToken, fakeOneTimePass} {
		if strings.Contains(stdout, secret) {
			t.Errorf("agent output shows %q:\n%s", secret, stdout)
		}
	}
	assertRecordsClean(t, db, envs, fakeCallerToken, fakeOneTimePass)
}

func TestRunJSONPrintsRedactedValueOnceButNotInAgentMode(t *testing.T) {
	db, envs, _ := serviceAccountFixture(t)
	req, _ := db.GetRequestByName("cg create service account")
	req.Ask = nil
	req.Headers = nil
	if err := db.UpdateRequest(req); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"--json", "--agent"} {
		root := &cli.Command{Name: "apigent", Flags: GlobalFlags(), Commands: []*cli.Command{RunCommand(db, envs)}}
		args := []string{"apigent", "run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m", "--json"}
		if mode == "--agent" {
			args = []string{"apigent", "--agent", "run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m"}
		}
		var runErr error
		stdout, _ := captureStreams(t, func() { runErr = root.Run(context.Background(), args) })
		if runErr != nil {
			t.Fatalf("%s: %v", mode, runErr)
		}
		if got := strings.Contains(stdout, fakeOneTimePass); got != (mode == "--json") {
			t.Errorf("%s: password shown = %v:\n%s", mode, got, stdout)
		}
	}
	assertRecordsClean(t, db, envs, fakeOneTimePass)
}

func TestNoRecordBodyKeepsBodyOutOfRecord(t *testing.T) {
	db, envs, _ := serviceAccountFixture(t)
	req, _ := db.GetRequestByName("cg create service account")
	req.Ask, req.Headers, req.RedactResponse, req.NoRecordBody = nil, nil, nil, true
	if err := db.UpdateRequest(req); err != nil {
		t.Fatal(err)
	}
	var runErr error
	stdout, _ := captureStreams(t, func() {
		runErr = RunCommand(db, envs).Run(context.Background(), []string{"run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m"})
	})
	if runErr != nil || !strings.Contains(stdout, fakeOneTimePass) {
		t.Fatalf("body must print once: %v\n%s", runErr, stdout)
	}
	rec := assertRecordsClean(t, db, envs, fakeOneTimePass, "sa-1")
	if !rec.BodyNotRecorded || rec.Response != "" {
		t.Fatalf("want body_not_recorded, got %+v", rec)
	}
}

func TestSaveAndEditRecordFlags(t *testing.T) {
	db := memstore.New()
	run := func(cmd *cli.Command, args ...string) error {
		cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}
		var err error
		captureStreams(t, func() { err = cmd.Run(context.Background(), args) })
		return err
	}
	if err := run(SaveCommand(db), "save", "sa", "https://x.test/{{CG_TOKEN}}", "--ask", "CG_TOKEN", "--redact", "jsonpath:$.data.password", "--no-record-body"); err != nil {
		t.Fatal(err)
	}
	req, _ := db.GetRequestByName("sa")
	if strings.Join(req.Ask, ",") != "CG_TOKEN" || strings.Join(req.RedactResponse, ",") != "jsonpath:$.data.password" || !req.NoRecordBody {
		t.Fatalf("flags not saved: %+v", req)
	}
	if err := run(SaveCommand(db), "save", "bad", "https://x.test", "--redact", "jsonpath:data"); err == nil {
		t.Fatal("an invalid redact rule must be refused")
	}
	if err := run(EditCommand(db), "edit", "sa", "--remove-ask", "CG_TOKEN", "--remove-redact", "jsonpath:$.data.password", "--record-body", "--redact", "header:Set-Cookie"); err != nil {
		t.Fatal(err)
	}
	req, _ = db.GetRequestByName("sa")
	if len(req.Ask) != 0 || strings.Join(req.RedactResponse, ",") != "header:Set-Cookie" || req.NoRecordBody {
		t.Fatalf("edit not applied: %+v", req)
	}
}

func TestHistoryDeleteAndClear(t *testing.T) {
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "a", URL: "https://x.test"})
	saveTestRequest(t, db, &types.SavedRequest{Name: "b", URL: "https://x.test"})
	reqA, _ := db.GetRequestByName("a")
	reqB, _ := db.GetRequestByName("b")
	for _, rec := range []*types.ExecutionHistory{
		{ID: "aaaa1111-0000", RequestID: reqA.ID, RequestName: "a"},
		{ID: "aaaa2222-0000", RequestID: reqA.ID, RequestName: "a"},
		{ID: "bbbb1111-0000", RequestID: reqB.ID, RequestName: "b"},
	} {
		if err := db.SaveHistory(rec); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) error {
		cmd := HistoryCommand(db)
		cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}
		var err error
		captureStreams(t, func() { err = cmd.Run(context.Background(), args) })
		return err
	}
	if err := run("history", "delete", "aaaa1", "nope"); err == nil {
		t.Fatal("an unknown id must fail before anything is deleted")
	}
	if got, _ := db.GetHistory(reqA.ID, 0); len(got) != 2 {
		t.Fatalf("nothing may be deleted on error, have %d", len(got))
	}
	if err := run("history", "delete", "aaaa1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.GetHistory(reqA.ID, 0); len(got) != 1 || got[0].ID != "aaaa2222-0000" {
		t.Fatalf("want only aaaa2222 left, got %+v", got)
	}
	if err := run("history", "clear", "a"); err == nil {
		t.Fatal("clear without --yes off a terminal must refuse")
	}
	if err := run("history", "clear", "a", "--yes"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.GetHistory(reqA.ID, 0); len(got) != 0 {
		t.Fatalf("want a's history empty, got %d", len(got))
	}
	if got, _ := db.GetHistory(reqB.ID, 0); len(got) != 1 {
		t.Fatalf("b's history must stay, got %d", len(got))
	}
}

func TestEnvUnsetTakesPositionalKeysAndDeleteTakesYes(t *testing.T) {
	envs := env.NewMemoryStore()
	dev := env.NewEnvironment("dev", "")
	dev.SetVariable("A", "1")
	dev.SetSecretVariable("B", "sk-test-123")
	dev.SetVariable("C", "3")
	if err := envs.SaveEnv(dev); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) error {
		var err error
		captureStreams(t, func() { err = EnvCommand(envs).Run(context.Background(), args) })
		return err
	}
	if err := run("env", "unset", "dev", "A", "B"); err != nil {
		t.Fatal(err)
	}
	got, _ := envs.GetEnvByName("dev")
	if len(got.Variables) != 1 || got.Variables["C"] != "3" || got.SecretKeys["B"] {
		t.Fatalf("want only C left, got %v %v", got.Variables, got.SecretKeys)
	}
	if err := run("env", "unset", "dev"); err == nil {
		t.Fatal("unset without a key must fail")
	}
	if err := run("env", "delete", "dev", "--yes"); err != nil {
		t.Fatal(err)
	}
	if e, _ := envs.GetEnvByName("dev"); e != nil {
		t.Fatal("dev should be deleted")
	}
}

func TestAskValueTooShortToMaskIsRefused(t *testing.T) {
	db, envs, seen := serviceAccountFixture(t)
	fakeRunPrompt(t, map[string]string{"CG_TOKEN": "123"})
	var err error
	captureStreams(t, func() {
		err = RunCommand(db, envs).Run(context.Background(), []string{"run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m"})
	})
	if err == nil || !strings.Contains(err.Error(), "too short") {
		t.Fatalf("want a refusal, got %v", err)
	}
	captureStreams(t, func() {
		err = RunCommand(db, envs).Run(context.Background(), []string{"run", "cg create service account", "--env", "dev", "--var", "MERCHANT_ID=m", "--var", "CG_TOKEN=123"})
	})
	if err == nil || !strings.Contains(err.Error(), "too short") {
		t.Fatalf("want a refusal for --var, got %v", err)
	}
	if len(*seen) != 0 {
		t.Fatal("nothing may be sent")
	}
}
