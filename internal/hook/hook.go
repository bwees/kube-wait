package hook

import (
	"encoding/json"
	"fmt"
	"io"
)

const advice = `Use kube-wait. It stops on ready, on failure, or after 60 seconds without a change, and it prints the events and logs.
  kube-wait <ssh-host> -n <namespace> deploy/<name> hr/<name>
  kube-wait <ssh-host> -n <namespace> --reconcile ks/<name>    (after a push: syncs the Flux sources, then waits)
Omit <ssh-host> to use kubectl on this machine. For a long job, add --idle 15m --timeout 1h and run it in the background.
Do not put kube-wait in a loop. Run "kube-wait --help" for the exit codes.`

const (
	problemWait      = "This command can block after the resource failed.\n" + advice
	problemLoop      = "This loop polls the cluster, and it can miss a failure.\n" + advice
	problemReconcile = "`flux reconcile` blocks for 5 minutes when the resource fails.\n" + advice
	problemHelm      = "`helm --wait` can block after a pod failed. Remove --wait, then wait for the workloads.\n" + advice
	problemDrain     = "`kubectl drain` can block on one pod. Run it in the background, and read the pods of the node."
	problemEndless   = "This command does not end. Read one time, for example `kubectl logs --tail=100`, or run it in the background."
)

// Antigravity tells the agent to use this wait for a command that must run in the background.
const antigravityBackgroundWaitMs = 500

type antigravityDecision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

type decision struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
}

// Run reads one PreToolUse event of Claude Code, Codex or Antigravity and denies a command that can block.
func Run(input io.Reader, output io.Writer) error {
	var event struct {
		ToolInput struct {
			Command         string `json:"command"`
			RunInBackground bool   `json:"run_in_background"`
		} `json:"tool_input"`
		AntigravityCall *struct {
			Args struct {
				CommandLine       string
				IsDaemon          bool
				WaitMsBeforeAsync int
			} `json:"args"`
		} `json:"toolCall"`
	}
	if err := json.NewDecoder(input).Decode(&event); err != nil {
		return fmt.Errorf("decode the hook event: %w", err)
	}
	command, background := event.ToolInput.Command, event.ToolInput.RunInBackground
	if event.AntigravityCall != nil {
		args := event.AntigravityCall.Args
		command = args.CommandLine
		background = args.IsDaemon || args.WaitMsBeforeAsync <= antigravityBackgroundWaitMs
	}
	if background {
		return nil
	}
	problem := findProblem(command)
	if problem == "" {
		return nil
	}
	if event.AntigravityCall != nil {
		return json.NewEncoder(output).Encode(antigravityDecision{Decision: "deny", Reason: problem})
	}
	return json.NewEncoder(output).Encode(map[string]decision{"hookSpecificOutput": {
		HookEventName:            "PreToolUse",
		PermissionDecision:       "deny",
		PermissionDecisionReason: problem,
	}})
}
