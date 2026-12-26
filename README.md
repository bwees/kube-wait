# kube-wait

`kube-wait` waits for Kubernetes resources and stops on the first real problem. It is for AI agents and scripts.

```sh
kube-wait eridani -n immich hr/immich
kube-wait eridani -n immich --reconcile ks/immich
```

- It reads the cluster through `ssh <host> kubectl`. Without a host, it runs `kubectl` on this machine. Use `--kubectl 'sudo -n k3s kubectl'` when the host needs `sudo`.
- It follows a Flux Kustomization or HelmRelease to its workloads and pods in the same namespace.
- It prints one line for each change.
- When the resources are not ready, it prints warning events, logs, and the open problems.

| Exit code | Meaning |
| --- | --- |
| 0 | All resources are ready |
| 1 | A resource failed, and the failure stayed for 10 seconds |
| 2 | Bad arguments, or no access to the cluster |
| 3 | Not ready: no change for `--idle` (60s), or the `--timeout` (100s) ended |

For a long job, increase both limits: `--idle 15m --timeout 1h`.

## Sync Flux

After a push, a resource can stay ready for the old version. `--reconcile` syncs the sources first, from the Git repository to the Kustomization, and waits for each one.

Use a Kustomization as the target, because it applies the changes in Git. A HelmRelease target syncs only that release.

## Agent hook

`kube-wait hook` is a `PreToolUse` hook for Claude Code and Codex. It denies `kubectl wait`, `kubectl rollout status`, `kubectl get -w`, `kubectl logs -f`, `kubectl drain`, `flux reconcile` without `--timeout`, `helm --wait`, `watch`, `stern`, `tail -f`, and `sleep` loops that read the cluster. It allows background commands. It also reads commands inside `ssh '...'`. It does not read script files.

Claude Code reads this from `~/.claude/settings.json`, and Codex from `~/.codex/hooks.json` or `/etc/codex/hooks.json`:

```json
{
  "hooks": {
    "PreToolUse": [
      { "matcher": "Bash", "hooks": [{ "type": "command", "command": "kube-wait hook" }] }
    ]
  }
}
```

## Development

```sh
mise run build
mise run test
mise run lint
```
