package rt

import (
	"testing"

	"connectrpc.com/connect/v2"
	icebath "github.com/lotekrelay/icebath-server/v2"
)

func TestDescribeErrorConsentCleaning(t *testing.T) {
	consentErr := func(msg string) error {
		return connect.NewError(connect.CodeFailedPrecondition, msg).
			WithDetail(&connect.ErrorDetail{Type: icebath.DetailConfigConsent})
	}

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "approvals mode consent",
			raw:  "Fewer risky commands are put to you. With Smart a helper model approves some of them, and with Never the agent runs them without asking. Confirm to save it.",
			want: "Lowers command approval checks. Smart auto-approves safe commands; Never runs commands without prompting.",
		},
		{
			name: "strip confirm to enable it",
			raw:  "Other services can then start runs of the agent. Confirm to enable it.",
			want: "Other services can start runs of the agent.",
		},
		{
			name: "strip confirm to save it",
			raw:  "A secret store can then replace the value you set for this variable. Confirm to save it.",
			want: "A secret store can replace the value you set for this variable.",
		},
		{
			name: "cron without review and starts automatically",
			raw:  "The agent can then set up work that starts by itself later. Jobs the agent sets up then start without you having looked at them. Confirm to save it.",
			want: "The agent can set up work that runs automatically later. Jobs the agent sets up start without review.",
		},
		{
			name: "runs this command automatically",
			raw:  "icebath runs this command by itself for every recording. Confirm to save it.",
			want: "icebath runs this command automatically for every recording.",
		},
		{
			name: "destructive confirm",
			raw:  "Commands that destroy something then run at once, without a last question to you. Confirm to save it.",
			want: "Destructive commands run immediately without asking.",
		},
		{
			name: "is then and are then",
			raw:  "Everything this store holds is then loaded into the agent's environment. Installed programs are then replaced without asking. Confirm to enable it.",
			want: "Everything this store holds is loaded into the agent's environment. Installed programs are replaced without asking.",
		},
		{
			name: "subject then verb",
			raw:  "Commands in the sandbox then run as root. A sandbox then starts without the proxy when it is not ready. Confirm to save it.",
			want: "Commands in the sandbox run as root. A sandbox starts without the proxy when it is not ready.",
		},
		{
			name: "shell hooks without approval",
			raw:  "These shell commands run by themselves while the agent works. Shell commands set as hooks then run without you having approved them. Confirm to enable it.",
			want: "These shell commands run automatically while the agent works. Shell commands set as hooks run without approval.",
		},
		{
			name: "preserve legitimate conditionals and temporal then",
			raw:  "If you enable this then commands run. Save first and then restart. Valid until then and safe. Check logs, then retry.",
			want: "If you enable this then commands run. Save first and then restart. Valid until then and safe. Check logs, then retry.",
		},
		{
			name: "sentence boundary isolates conditional from next sentence",
			raw:  "If active, keep logs. Subagents then run risky commands without asking you. Confirm to save it.",
			want: "If active, keep logs. Subagents run risky commands without asking you.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := DescribeError(consentErr(tc.raw))
			if !info.NeedsConsent {
				t.Fatalf("NeedsConsent = false, want true")
			}
			if info.Message != tc.want {
				t.Fatalf("Message =\n  %q\nwant:\n  %q", info.Message, tc.want)
			}
		})
	}
}

func TestDescribeErrorNonConsentUnmodified(t *testing.T) {
	raw := "A secret store can then replace the value. Confirm to save it."
	err := connect.NewError(connect.CodeFailedPrecondition, raw)
	info := DescribeError(err)
	if info.NeedsConsent {
		t.Fatal("NeedsConsent = true, want false")
	}
	if info.Message != raw {
		t.Fatalf("non-consent Message = %q, want %q", info.Message, raw)
	}
}
