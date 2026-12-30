package app

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	runName  = "acme-access-token"
	runValue = `cf_"SECRET"\value-456`
)

const runEntry = `{"kind": "access-token", "name": "acme-access-token", "value": {"rule": "printable"},
  "target": {"type": "env", "variable": "CLOUDFLARE_API_TOKEN"}}`

// runOnly has no cloudflare settings and writes nothing anywhere.
const runOnly = `{"onePassword": {"vault": "Acme"}, "secrets": [` + runEntry + `]}`

type ran struct {
	argv, variables []string
	times           int
}

// runHarness is a harness whose commands are recorded, not run, and end with status.
func runHarness(t *testing.T, configuration string, status int) (*harness, *ran) {
	t.Helper()
	h, _ := targetHarness(t, configuration)
	r := &ran{}
	h.env.Environ = func() []string { return []string{"HOME=/home/a"} }
	h.env.Exec = func(_ context.Context, argv, variables []string) (int, error) {
		r.argv, r.variables, r.times = argv, variables, r.times+1
		return status, nil
	}
	h.env.StdinIsTerminal = func() bool { return true }
	return h, r
}

// run puts --config before --, after which it would be the command's.
func (h *harness) runCommand(args ...string) int {
	h.t.Helper()
	return h.run(append([]string{"run", "--config", h.config}, args...)...)
}

func TestRunGivesTheItemsValueToTheCommandAndNothingElse(t *testing.T) {
	h, r := runHarness(t, runOnly, 0)
	h.items["secretferry - "+runName] = runValue
	if code := h.runCommand("--name", runName, "--", "terraform", "plan", "--help", "-out=a.tfplan"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	if !slices.Equal(r.argv, []string{"terraform", "plan", "--help", "-out=a.tfplan"}) {
		t.Errorf("argv %v", r.argv)
	}
	if !slices.Equal(r.variables, []string{"HOME=/home/a", "CLOUDFLARE_API_TOKEN=" + runValue}) {
		t.Errorf("%d variables", len(r.variables))
	}
	if h.stdout.Len() != 0 {
		t.Errorf("stdout is the command's, and has %q", h.stdout.String())
	}
	if !strings.Contains(h.stderr.String(), "as CLOUDFLARE_API_TOKEN") {
		t.Errorf("stderr %q", h.stderr.String())
	}
	if h.asked != 0 || len(h.api.Requests()) != 0 {
		t.Error("it asked for a value or asked Cloudflare")
	}
	h.assertNeverShown(runValue)
}

func TestRunSavesAValueThatIsNotIn1PasswordYet(t *testing.T) {
	h, r := runHarness(t, runOnly, 0)
	h.answer = runValue + "\n"
	if code := h.runCommand("--name", runName, "--", "terraform"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	if h.items["secretferry - "+runName] != runValue || r.times != 1 {
		t.Error("the value was not saved and then given to the command")
	}
	if !strings.Contains(h.stderr.String(), "Saved the value as") {
		t.Errorf("stderr %q", h.stderr.String())
	}
	// The item's note names the command that uses it: set refuses this secret.
	if !strings.Contains(strings.Join(h.opStdin, ""), "secretferry run --name "+runName+" -- ") {
		t.Error("the item's note does not name run")
	}
	h.assertNeverShown(runValue)
}

func TestRunExitsWithTheCommandsStatusAndAddsNothing(t *testing.T) {
	h, _ := runHarness(t, runOnly, 2)
	h.items["secretferry - "+runName] = runValue
	if code := h.runCommand("--name", runName, "--", "terraform"); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(h.stderr.String(), "status") {
		t.Errorf("stderr %q", h.stderr.String())
	}
}

func TestRunDoesNotStartTheCommandWithoutEveryValue(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(*harness)
		says  string
	}{
		"not a terminal":  {func(h *harness) { h.env.StdinIsTerminal = func() bool { return false } }, "Run this at a terminal"},
		"nothing typed":   {func(*harness) {}, "nothing was saved"},
		"signed out":      {func(h *harness) { h.opSignedOut = true }, "not signed in"},
		"breaks the rule": {func(h *harness) { h.items["secretferry - "+runName] = "two words" }, "printable"},
	} {
		t.Run(name, func(t *testing.T) {
			h, r := runHarness(t, runOnly, 0)
			tc.setup(h)
			if code := h.runCommand("--name", runName, "--", "terraform"); code != 1 {
				t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
			}
			if r.times != 0 || !strings.Contains(h.stderr.String(), tc.says) {
				t.Errorf("ran %d times, stderr %q", r.times, h.stderr.String())
			}
		})
	}
}

func TestRunRefusesWhatItCannotDo(t *testing.T) {
	const second = `{"kind": "other-token", "name": "acme-other-token", "value": {"rule": "printable"},
	  "target": {"type": "env", "variable": "cloudflare_api_token"}}`
	configuration := `{"onePassword": {"vault": "Acme"}, "secrets": [` + runEntry + `,` + second + `,` + depEntry + `]}`
	for name, tc := range map[string]struct {
		args []string
		says string
	}{
		"no command":            {[]string{"--name", runName}, "after --"},
		"nothing after --":      {[]string{"--name", runName, "--"}, "after --"},
		"no name":               {[]string{"--", "terraform"}, "needs --name"},
		"an unknown name":       {[]string{"--name", "nope", "--", "terraform"}, "not a name"},
		"a GitHub secret":       {[]string{"--name", depName, "--", "terraform"}, "not for a command"},
		"one variable twice":    {[]string{"--name", runName, "--name", "acme-other-token", "--", "terraform"}, "Two of those"},
		"the command before --": {[]string{"--name", runName, "terraform"}, "Unexpected word"},
	} {
		t.Run(name, func(t *testing.T) {
			h, r := runHarness(t, configuration, 0)
			if code := h.runCommand(tc.args...); code != 1 {
				t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
			}
			if r.times != 0 || len(h.opCalls) != 0 || !strings.Contains(h.stderr.String(), tc.says) {
				t.Errorf("ran %d times, %d op calls, stderr %q", r.times, len(h.opCalls), h.stderr.String())
			}
		})
	}
}

func TestRunDoesNotQuoteACommandItCannotStart(t *testing.T) {
	h, _ := runHarness(t, runOnly, 0)
	h.items["secretferry - "+runName] = runValue
	h.env.Exec = func(context.Context, []string, []string) (int, error) { return 0, errors.New("no " + runValue) }
	if code := h.runCommand("--name", runName, "--", runValue); code != 1 {
		t.Fatalf("exit %d", code)
	}
	h.assertNeverShown(runValue)
}

func TestSetAndRotateDoNotWriteASecretForACommand(t *testing.T) {
	h, _ := runHarness(t, runOnly, 0)
	for _, args := range [][]string{
		{"set", "--name", runName},
		{"rotate", "--name", runName, "--confirm", runName},
		{"provision", "--name", runName},
	} {
		h.refused([]string{"written nowhere", "secretferry run"}, args...)
	}
	if h.asked != 0 || len(h.items) != 0 {
		t.Error("it asked for a value or saved one")
	}
}

func TestListAndCheckLeaveASecretForACommandAlone(t *testing.T) {
	h, _ := runHarness(t, `{"onePassword": {"vault": "Acme"}, "secrets": [`+runEntry+`,`+depEntry+`]}`, 0)
	for _, command := range []string{"list", "check"} {
		out := h.ok(command)
		if strings.Contains(out, "CLOUDFLARE") || len(h.api.Requests()) != 0 {
			t.Errorf("%s: %q", command, out)
		}
	}
}

func TestATargetForACommandIsCheckedOnLoad(t *testing.T) {
	for name, tc := range map[string]struct{ entry, says string }{
		"no variable":    {`"target": {"type": "env"}`, "target.variable"},
		"leading digit":  {`"target": {"type": "env", "variable": "1TOKEN"}`, "target.variable"},
		"an equals sign": {`"target": {"type": "env", "variable": "A=B"}`, "target.variable"},
		"a GitHub field": {
			`"target": {"type": "env", "variable": "TOKEN", "repository": "acme/widgets"}`, "only a variable",
		},
		"generate": {`"generate": "base64-32", "target": {"type": "env", "variable": "TOKEN"}`, "no generate"},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := runHarness(t, `{"secrets": [{"kind": "a", "name": "a", "value": {"rule": "any"}, `+tc.entry+`}]}`, 0)
			h.refused([]string{tc.says}, "config", "validate")
		})
	}
}

func TestATargetForACommandTakesALowerCaseVariable(t *testing.T) {
	h, _ := runHarness(t, `{"secrets": [{"kind": "a", "name": "a", "value": {"rule": "any"},
	  "target": {"type": "env", "variable": "TF_VAR_api_token"}}]}`, 0)
	h.ok("config", "validate")
}

func TestCheckLeavesASecretForACommandAloneInSecretsStore(t *testing.T) {
	const cloud = `{"kind": "cloud", "name": "acme-cloud-key", "value": {"rule": "any"}}`
	h, _ := runHarness(t, `{"cloudflare": {"accountId": "`+strings.Repeat("a", 32)+`"}, "secrets": [`+runEntry+`,`+cloud+`]}`, 0)
	h.envVars["CLOUDFLARE_API_TOKEN"] = "tok"
	h.api.Seed(runName, "x")
	if out := h.ok("check"); strings.Contains(out, runName) {
		t.Errorf("stdout %q", out)
	}
}

func TestRunGivesEachSecretInItsOwnVariable(t *testing.T) {
	const other = `{"kind": "other-token", "name": "acme-other-token", "value": {"rule": "printable"},
	  "target": {"type": "env", "variable": "TF_VAR_other"}}`
	h, r := runHarness(t, `{"onePassword": {"vault": "Acme"}, "secrets": [`+runEntry+`,`+other+`]}`, 0)
	const otherValue = "OTHER-SECRET-789"
	h.items["secretferry - "+runName] = runValue
	h.items["secretferry - acme-other-token"] = otherValue
	if code := h.runCommand("--name", runName, "--name", "acme-other-token", "--", "terraform"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
	}
	if !slices.Equal(r.variables, []string{"HOME=/home/a", "CLOUDFLARE_API_TOKEN=" + runValue, "TF_VAR_other=" + otherValue}) {
		t.Errorf("%d variables", len(r.variables))
	}
	h.assertNeverShown(runValue)
	h.assertNeverShown(otherValue)
}

// The real runner, with this test binary as the command.
func TestExecCommandGivesVariablesAndReturnsTheStatus(t *testing.T) {
	if os.Getenv("SECRETFERRY_TEST_CHILD") == "1" {
		if os.Getenv("SECRETFERRY_TEST_VALUE") == runValue {
			os.Exit(7)
		}
		os.Exit(1)
	}
	variables := append(os.Environ(), "SECRETFERRY_TEST_CHILD=1", "SECRETFERRY_TEST_VALUE="+runValue)
	status, err := execCommand(context.Background(), []string{os.Args[0], "-test.run=TestExecCommandGivesVariablesAndReturnsTheStatus"}, variables)
	if err != nil || status != 7 {
		t.Errorf("status %d, err %v", status, err)
	}
	if _, err := execCommand(context.Background(), []string{"secretferry-no-such-program"}, nil); err == nil {
		t.Error("a program that is not there was run")
	}
}
