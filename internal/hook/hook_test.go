package hook

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestFindProblem(t *testing.T) {
	tests := map[string]struct {
		script string
		want   string
	}{
		"wait":                 {`kubectl -n immich wait pod/x --for=condition=Ready --timeout=150s`, problemWait},
		"rollout status":       {`kubectl rollout status deploy/x | tail -1`, problemWait},
		"watch flag":           {`kubectl get pods -w`, problemWait},
		"watch command":        {`watch -n 5 kubectl get pods`, problemEndless},
		"follow logs":          {`kubectl logs -f deploy/x`, problemEndless},
		"tail":                 {`ssh grace 'tail -F /var/log/x'`, problemEndless},
		"stern":                {`stern -n immich server`, problemEndless},
		"helm wait":            {`helm upgrade x ./chart --wait --timeout 5m`, problemHelm},
		"drain":                {`kubectl drain rocky --ignore-daemonsets`, problemDrain},
		"flux reconcile":       {`flux reconcile hr immich -n immich`, problemReconcile},
		"in ssh":               {`ssh eridani 'sudo -n flux $K reconcile hr immich -n immich 2>&1 | tail -2'`, problemReconcile},
		"in ssh, double quote": {`ssh eridani "p=\$(kubectl get x); kubectl wait \"\$p\""`, problemWait},
		"ssh without quotes":   {`timeout 60 ssh eridani sudo k3s kubectl wait pod/x`, problemWait},
		"function":             {`ssh grace 'k() { sudo -n k3s kubectl "$@"; }; k -n immich rollout status deploy/x'`, problemWait},
		"variable":             {`F="sudo -n flux"; $F reconcile ks x`, problemReconcile},
		"heredoc":              {"ssh grace 'bash -s' <<'R'\nkubectl wait pod/x\nR", problemWait},
		"loop":                 {`until kubectl get pod x | grep -q Running; do sleep 5; done`, problemLoop},
		"loop around ssh":      {`for i in $(seq 30); do ssh grace 'kubectl get pods'; sleep 10; done`, problemLoop},
		"loop in ssh function": {`ssh a 'k() { kubectl "$@"; }; for i in 1 2; do k get pods; sleep 20; done'`, problemLoop},

		"reconcile with timeout": {`flux reconcile ks x --timeout=30s`, ""},
		"bounded tail":           {`tail -n 5 x.log | grep -f patterns`, ""},
		"plain get":              {`kubectl -n wait get pods -o wide`, ""},
		"loop without sleep":     {`for h in a b; do ssh $h 'kubectl get pods'; done`, ""},
		"loop without cluster":   {`until curl -s localhost; do sleep 1; done`, ""},
		"flag of inner command":  {`kubectl exec db -- pg_ctl status -w`, ""},
		"text only":              {`git commit -m "fix: remove kubectl wait"`, ""},
		"kube-wait":              {`kube-wait eridani -n immich hr/immich`, ""},
		"not shell":              {`if then (`, ""},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := findProblem(test.script); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestRunAllowsBackgroundCommands(t *testing.T) {
	events := map[string]string{
		"Claude Code":        `{"tool_input":{"command":"kubectl wait pod/x","run_in_background":true}}`,
		"Antigravity":        `{"toolCall":{"args":{"CommandLine":"kubectl wait pod/x","WaitMsBeforeAsync":500}}}`,
		"Antigravity daemon": `{"toolCall":{"args":{"CommandLine":"kubectl logs -f x","WaitMsBeforeAsync":5000,"IsDaemon":true}}}`,
	}
	for name, event := range events {
		t.Run(name, func(t *testing.T) {
			var output bytes.Buffer
			if err := Run(strings.NewReader(event), &output); err != nil || output.Len() > 0 {
				t.Fatalf("got %s, %v", &output, err)
			}
		})
	}
}

func TestRunDeniesAntigravity(t *testing.T) {
	var output bytes.Buffer
	event := `{"toolCall":{"name":"run_command","args":{"CommandLine":"kubectl wait pod/x","WaitMsBeforeAsync":5000}}}`
	if err := Run(strings.NewReader(event), &output); err != nil {
		t.Fatal(err)
	}
	var result antigravityDecision
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result != (antigravityDecision{Decision: "deny", Reason: problemWait}) {
		t.Fatalf("got %+v", result)
	}
}

func TestRunDenies(t *testing.T) {
	var output bytes.Buffer
	if err := Run(strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"kubectl wait pod/x"}}`), &output); err != nil {
		t.Fatal(err)
	}
	var result map[string]map[string]string
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["hookSpecificOutput"]["permissionDecision"] != "deny" {
		t.Fatalf("got %s", &output)
	}
}
